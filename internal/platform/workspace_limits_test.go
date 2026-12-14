package platform_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/background"
	"github.com/urmzd/humagen/pkg/corpora"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/spec"
)

// A workspace's limits reach its stores: the workspace whose Platform
// document raises them holds more, and another keeps the defaults.
func TestAWorkspacesLimitsReachItsStores(t *testing.T) {
	raised := spec.Limits{Projects: spec.DefaultProjects + 1, Waiting: spec.DefaultWaiting + 1, Corpora: spec.DefaultCorpora + 1,
		BackgroundTasksPerPerson: spec.DefaultBackgroundTasksPerPerson + 1}
	p, err := platform.New(platform.Config{Workspace: t.TempDir(), WorkspaceLimits: map[string]spec.Limits{"big": raised}})
	if err != nil {
		t.Fatal(err)
	}
	if got := p.WorkspaceLimits("big"); got.Projects != raised.Projects || got.People != spec.DefaultPeople {
		t.Fatalf("big's limits = %+v", got)
	}
	if got := p.WorkspaceLimits("small"); got != spec.DefaultLimits() {
		t.Fatalf("small's limits = %+v", got)
	}
	at := time.Now()
	for tenant, l := range map[string]spec.Limits{"big": raised.Resolved(), "small": spec.DefaultLimits()} {
		for i := range l.Projects {
			// Ten at the top and the rest under them, as a parent holds at
			// most 100.
			parent := ""
			if i >= 10 {
				parent = fmt.Sprintf("P%03d", i%10)
			}
			if _, err := p.Projects.Create(tenant, projects.Project{Name: fmt.Sprintf("P%03d", i), Parent: parent}, projects.Writer{By: "ada"}, at); err != nil {
				t.Fatalf("%s: project %d: %v", tenant, i, err)
			}
		}
		if _, err := p.Projects.Create(tenant, projects.Project{Name: "Over"}, projects.Writer{By: "ada"}, at); !errors.Is(err, projects.ErrLimit) {
			t.Errorf("%s: a project past %d = %v", tenant, l.Projects, err)
		}
		for i := range l.Waiting + 1 {
			if err := p.People.Wait(tenant, fmt.Sprintf("person:%03d", i), "", at.Add(time.Duration(i)*time.Second)); err != nil {
				t.Fatal(err)
			}
		}
		if _, _, total, err := p.People.WaitingPage(tenant, at.Add(time.Hour), 0, ""); err != nil || total != l.Waiting {
			t.Errorf("%s: %d waiting, %v; want %d", tenant, total, err, l.Waiting)
		}
		for i := range l.Corpora {
			if _, err := p.Corpora.Create(tenant, corpora.Corpus{Name: fmt.Sprintf("c-%03d", i), Owner: "ada"}, at); err != nil {
				t.Fatalf("%s: corpus %d: %v", tenant, i, err)
			}
		}
		if _, err := p.Corpora.Create(tenant, corpora.Corpus{Name: "over", Owner: "ada"}, at); !errors.Is(err, corpora.ErrLimit) {
			t.Errorf("%s: a corpus past %d = %v", tenant, l.Corpora, err)
		}
		task := background.Spec{Kind: background.Task, Owner: "okta|dana", Agent: "ops", Session: "s1", Text: "find every caller of Open"}
		for i := range l.BackgroundTasksPerPerson {
			if _, err := p.Background.Create(tenant, task, at); err != nil {
				t.Fatalf("%s: task %d: %v", tenant, i, err)
			}
		}
		if _, err := p.Background.Create(tenant, task, at); !errors.Is(err, background.ErrLimit) {
			t.Errorf("%s: a task past %d for one person = %v", tenant, l.BackgroundTasksPerPerson, err)
		}
	}
}
