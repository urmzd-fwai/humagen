package spec

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/urmzd/humagen/pkg/alerts"
	"github.com/urmzd/humagen/pkg/background"
	"github.com/urmzd/humagen/pkg/corpora"
	"github.com/urmzd/humagen/pkg/knowledge"
	"github.com/urmzd/humagen/pkg/people"
	"github.com/urmzd/humagen/pkg/projects"
)

// Each limit's default is the bound its store keeps when no limit is given,
// so a workspace that sets none holds what it held before limits were
// settings.
func TestLimitDefaultsAreTheStores(t *testing.T) {
	caps := projects.DefaultCaps()
	d := DefaultLimits()
	for name, pair := range map[string][2]int{
		"people":                      {d.People, people.MaxPeople},
		"personal projects":           {d.People, caps.Personal},
		"waiting":                     {d.Waiting, people.MaxWaiting},
		"projects":                    {d.Projects, caps.Projects},
		"project_members":             {d.ProjectMembers, caps.Members},
		"channel_members":             {d.ChannelMembers, caps.ChannelMembers},
		"project_agents":              {d.ProjectAgents, caps.Homes},
		"corpora":                     {d.Corpora, corpora.MaxCorpora},
		"knowledge_sources":           {d.KnowledgeSources, knowledge.MaxSources},
		"alerts":                      {d.Alerts, alerts.MaxAlerts},
		"background_tasks":            {d.BackgroundTasks, background.MaxActive},
		"background_tasks_per_person": {d.BackgroundTasksPerPerson, background.MaxPerPerson},
	} {
		if pair[0] != pair[1] {
			t.Errorf("%s: the default is %d, and the store's %d", name, pair[0], pair[1])
		}
	}
}

// A limit left out is its default; one set is kept.
func TestALimitLeftOutIsItsDefault(t *testing.T) {
	if got := (Workspace{}).Limit(); got != DefaultLimits() {
		t.Fatalf("no limits = %+v", got)
	}
	got := Workspace{Limits: &Limits{People: 20000, Alerts: 5000}}.Limit()
	want := DefaultLimits()
	want.People, want.Alerts = 20000, 5000
	if got != want {
		t.Fatalf("limits = %+v, want %+v", got, want)
	}
}

// workspace.limits loads, and a limit below its default, above MaxLimit, or
// a per-person limit above the workspace's fails the check with its path.
func TestWorkspaceLimitsAreChecked(t *testing.T) {
	plat := "api_version: humagen/v1\nkind: Platform\nmetadata: {name: default}\nspec:\n"
	cfg, err := loadBody(t, plat+"  workspace: {limits: {people: 20000, waiting: 500, projects: 2000, alerts: 4000, background_tasks: 2000}}\n")
	if err != nil {
		t.Fatal(err)
	}
	if l := cfg.Platforms[0].Spec.Workspace.Limit(); l.People != 20000 || l.Waiting != 500 || l.Projects != 2000 || l.Alerts != 4000 ||
		l.BackgroundTasks != 2000 || l.BackgroundTasksPerPerson != DefaultBackgroundTasksPerPerson || l.Corpora != DefaultCorpora {
		t.Fatalf("limits = %+v", l)
	}
	for name, tc := range map[string]struct{ body, want string }{
		"a limit below its default": {"{limits: {people: 100}}", "workspace.limits.people: 100 is below the default, 5000"},
		"a limit below zero":        {"{limits: {corpora: -1}}", "workspace.limits.corpora: -1 is below the default, 200"},
		"a limit past the most":     {"{limits: {alerts: 2000000}}", "workspace.limits.alerts: 2000000 is above 1000000"},
		"more for a person than for the workspace": {"{limits: {background_tasks_per_person: 600}}",
			"workspace.limits.background_tasks_per_person: 600 is above background_tasks, 500"},
		"a limit there is not": {"{limits: {threads: 20000}}", `unknown field "threads"`},
	} {
		_, err := loadBody(t, plat+"  workspace: "+tc.body+"\n")
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}

// The file's own checks of its project tree follow its limits: more
// projects, members and channel members pass once the limits allow them.
func TestTheFilesProjectChecksFollowItsLimits(t *testing.T) {
	plat := "api_version: humagen/v1\nkind: Platform\nmetadata: {name: default}\nspec:\n  workspace:\n"
	many := make([]string, 501)
	for i := range many {
		many[i] = fmt.Sprintf("{name: P%d}", i)
	}
	members := make([]string, 101)
	for i := range members {
		members[i] = fmt.Sprintf("{who: person-%d, role: member}", i)
	}
	channel := make([]string, 101)
	for i := range channel {
		channel[i] = fmt.Sprintf("person-%d", i)
	}
	body := tree(append(many[:500:500],
		"{name: Big, members: ["+strings.Join(members, ", ")+"], channels: [{name: inner, members: ["+strings.Join(channel, ", ")+"]}]}")...)
	if _, err := loadBody(t, plat+body); err == nil || !strings.Contains(err.Error(), "workspace.limits.projects") {
		t.Fatalf("501 projects with the default limits = %v", err)
	}
	raised := plat + "    limits: {projects: 501, project_members: 101, channel_members: 101}\n" + body
	if _, err := loadBody(t, raised); err != nil {
		t.Fatalf("with the limits raised: %v", err)
	}
	for name, limits := range map[string]string{
		"project_members": "{projects: 501, channel_members: 101}",
		"channel_members": "{projects: 501, project_members: 101}",
	} {
		_, err := loadBody(t, plat+"    limits: "+limits+"\n"+body)
		if err == nil || !strings.Contains(err.Error(), "workspace.limits."+name) {
			t.Errorf("without %s raised: %v", name, err)
		}
	}
}

// The reference's Workspace limits section loads inside a Platform
// document, and its table names every limit with its default.
func TestTheReferenceLimitsAreTheLanguages(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", "spec.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	start := strings.Index(doc, "### Workspace limits")
	if start < 0 {
		t.Fatal("docs/reference/spec.md has no Workspace limits section")
	}
	section := doc[start:]
	section = section[:strings.Index(section, "\n## ")]
	example := regexp.MustCompile("(?s)```text\n(.*?)```").FindStringSubmatch(section)
	if example == nil {
		t.Fatal("the Workspace limits section has no example")
	}
	body := "api_version: humagen/v1\nkind: Platform\nmetadata: {name: default}\nspec:\n" + regexp.MustCompile(`(?m)^`).ReplaceAllString(strings.TrimRight(example[1], "\n"), "  ") + "\n"
	cfg, err := loadBody(t, body)
	if err != nil {
		t.Fatalf("the example: %v\n%s", err, body)
	}
	if l := cfg.Platforms[0].Spec.Workspace.Limit(); l.People != 20000 || l.Waiting != 500 || l.Projects != 2000 || l.Alerts != 5000 || l.Sessions != 50000 || l.ProjectSessions != 10000 {
		t.Fatalf("the example's limits = %+v", l)
	}
	d := DefaultLimits()
	rows := map[string]string{}
	for _, m := range regexp.MustCompile("(?m)^\\| `([a-z_]+)` \\| ([0-9,]+) \\|").FindAllStringSubmatch(section, -1) {
		rows[m[1]] = strings.ReplaceAll(m[2], ",", "")
	}
	for _, f := range d.fields() {
		if rows[f.name] != strconv.Itoa(*f.v) {
			t.Errorf("the table gives %s %q, and its default is %d", f.name, rows[f.name], *f.v)
		}
	}
	if len(rows) != len(d.fields()) {
		t.Errorf("the table has %d limits, the language %d", len(rows), len(d.fields()))
	}
}
