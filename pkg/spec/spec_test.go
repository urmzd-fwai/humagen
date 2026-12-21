package spec

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/checkouts"
	"github.com/urmzd/humagen/pkg/readaudit"
	"github.com/urmzd/humagen/pkg/toolprovider"
)

// The reference's own examples load, so docs/reference/spec.md cannot drift from the
// language it describes.
func TestTheReferenceExamplesLoad(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", "spec.md"))
	if err != nil {
		t.Fatal(err)
	}
	blocks := regexp.MustCompile("(?s)```yaml\n(.*?)```").FindAllStringSubmatch(string(doc), -1)
	if len(blocks) < 2 {
		t.Fatalf("found %d yaml examples", len(blocks))
	}
	var all []string
	for _, b := range blocks {
		all = append(all, b[1])
	}
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	writeFile(t, path, strings.Join(all, "---\n"))
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.System.Spec.Server.Role != "all" {
		t.Fatalf("server.role = %q", cfg.System.Spec.Server.Role)
	}
	if cfg.System.Spec.Server.GitHubLinks != GitHubLinksAuto {
		t.Fatalf("server.github_links = %q", cfg.System.Spec.Server.GitHubLinks)
	}
	if cfg.System.Spec.Stores.Kind != "postgres" || len(cfg.Platforms) != 1 || len(cfg.Platforms[0].Spec.Models) != 4 {
		t.Fatalf("config = %+v", cfg)
	}
	if sp, err := Block[GroqSpeech](cfg.System.Spec.Speech); err != nil || cfg.System.Spec.Speech.Kind != "groq" || sp.KeyRef() != GroqKey ||
		sp.Model != "whisper-large-v3-turbo" || sp.MaxBytes != 25<<20 || sp.TimeoutOr(0) != time.Minute {
		t.Fatalf("the example's speech = %+v %+v %v", cfg.System.Spec.Speech, sp, err)
	}
	if rt, err := Block[RealtimeVoice](cfg.System.Spec.Realtime); err != nil || cfg.System.Spec.Realtime.Kind != "openai" || rt.KeyRef() != OpenAIRealtimeKey ||
		rt.Duration() != 10*time.Minute || rt.CostMicros() != DefaultRealtimeCostMicros || rt.Live() != DefaultRealtimeLive || rt.Voice != "marin" {
		t.Fatalf("the example's realtime = %+v %+v %v", cfg.System.Spec.Realtime, rt, err)
	}
	if g := cfg.Platforms[0].Spec.Models[3]; g.Kind != "groq" {
		t.Fatalf("the example's groq model = %+v", g)
	} else if b, err := Block[ModelBlock](g.Slot); err != nil || ModelDefaults(g.Kind, b).BaseURL != GroqBaseURL || ModelDefaults(g.Kind, b).Key.Ref != GroqKey {
		t.Fatalf("the example's groq model takes Groq's defaults: %+v %v", b, err)
	}
	oidc, err := Block[OIDC](cfg.System.Spec.Auth.Slot)
	if err != nil || oidc.ClientSecret.Ref != "env:HUMAGEN_OIDC_CLIENT_SECRET" || cfg.System.Spec.Auth.Groups.Roles["admin"][0] != "platform-admins" {
		t.Fatalf("auth = %+v %+v %v", cfg.System.Spec.Auth, oidc, err)
	}
	if err := cfg.Check(Kinds{}); err != nil {
		t.Fatalf("strict check: %v", err)
	}
	if c := cfg.System.Spec.Connections; c == nil || c.EncryptionKey.Ref != "env:HUMAGEN_CONNECTION_KEY" || c.Redirect(cfg.System.Spec.Server.PublicURL) != "http://localhost:8080/connections/callback" {
		t.Fatalf("the example's connections = %+v", c)
	}
	if r := cfg.Platforms[0].Spec.Workspace.Router; r == nil || !r.Enabled || r.Provider != "anthropic" || r.Model != "claude-haiku-4-5" {
		t.Fatalf("the example's router = %+v", r)
	}
	if r := cfg.Platforms[0].Spec.Workspace.Run; r == nil || !r.PersonalAccounts || r.Ceilings.Depth(5) != 2 {
		t.Fatalf("the example's workspace run = %+v", r)
	}
	if sl := cfg.Platforms[0].Spec.Surfaces.Slack; sl.Machine != "humagen-slack" || len(sl.People) != 1 || sl.People["U0123456"] != "issuer|person-subject" {
		t.Fatalf("the example's Slack app acts for %v as %q", sl.People, sl.Machine)
	}
	if sb, err := Block[DockerSandbox](cfg.System.Spec.Sandbox); err != nil || cfg.System.Spec.Sandbox.Kind != "docker" || sb.Runtime != RuntimeGVisor || sb.Image != DefaultSandboxImage || sb.Max != 64 {
		t.Fatalf("the example's sandbox = %+v %+v %v", cfg.System.Spec.Sandbox, sb, err)
	} else if len(sb.ComputerClasses) != 1 || sb.ComputerClasses[0] != (ComputerClass{Name: "development", CPUMillis: 2000, MemoryMiB: 4096, DiskMiB: 1024, PIDs: 512}) {
		t.Fatalf("the example's computer classes = %+v", sb.ComputerClasses)
	}
	if cfg.System.Spec.Execution.IsolatedWorkingFiles {
		t.Fatal("the example should keep the default isolated working file transport")
	}
	if d, err := cfg.System.Spec.Execution.CatchUp(); err != nil || d != time.Hour {
		t.Fatalf("the example's schedule_catch_up = %s %v", d, err)
	}
	if g, err := Block[EgressGate](cfg.System.Spec.Egress); err != nil || cfg.System.Spec.Egress.Kind != "gate" || g.Network != "humagen-egress" || g.Address != "10.0.9.2:3128" || g.Listen != "10.0.9.2:3128" {
		t.Fatalf("the example's egress = %+v %+v %v", cfg.System.Spec.Egress, g, err)
	}
	if r, err := cfg.System.Spec.Rooms.Config(); err != nil || r.CoalesceAbove != 200 || r.TailInterval != 3*time.Second || r.RoomRunsPerMinute != 600 || r.PersonRuns != 25 ||
		r.PersonPostsPerMinute != 30 || r.ProjectPostsPerMinute != 120 {
		t.Fatalf("rooms = %+v %v", r, err)
	}
	if c, err := cfg.System.Spec.Checkouts.Limits(); err != nil || c.CacheBytes != 32<<30 || c.Fills != 8 || c.RepoTimeout != 2*time.Minute || c.WithDefaults().RunBytes != 1<<30 {
		t.Fatalf("the example's checkouts = %+v %v", c, err)
	}
	if g := cfg.System.Spec.DataGuard; g.MaxConns != 16 {
		t.Fatalf("the example's data guard = %+v", g)
	}
	if pg, err := Block[URLBlock](cfg.System.Spec.Stores); err != nil || pg.URL.Ref != "env:HUMAGEN_POSTGRES_URL" || pg.MaxConns != 10 || pg.MinConns != 2 {
		t.Fatalf("the example's postgres stores = %+v %v", pg, err)
	}
	if a := cfg.System.Spec.Audit; a.MaxRecords != 500000 || a.MaxReadRecords != 200000 {
		t.Fatalf("the example's audit = %+v", a)
	}
	if a := cfg.Platforms[0].Spec.Agents; !slices.ContainsFunc(a, func(a Agent) bool {
		return a.Spec != nil && a.Spec.Name == "pr-reviewer" && a.Spec.Review == wire.Review{Approve: wire.ReviewApproveWhenClean, BlockOn: "warning"} && a.Spec.Validate() == nil
	}) {
		t.Fatalf("the example's review policy did not load: %+v", a)
	}
	w := cfg.Platforms[0].Spec.Workspace
	if w.Instructions == nil || len(w.Projects) != 3 || !w.ReleaseNotes || w.Retention() != 180*24*time.Hour {
		t.Fatalf("workspace = %+v", w)
	}
	if w.TriageAgent == nil || *w.TriageAgent != "humagen-analyst" {
		t.Fatalf("the example's triage agent = %v", w.TriageAgent)
	}
	if s := w.Suggestions; s == nil || !s.On() || s.Enabled == nil || len(s.Off) != 0 {
		t.Fatalf("the example's suggestions = %+v", s)
	}
	if l := w.Limits; l == nil || l.People != DefaultPeople || l.Projects != DefaultProjects || l.Alerts != DefaultAlerts || w.Limit().Corpora != DefaultCorpora {
		t.Fatalf("the example's limits = %+v", l)
	}
	if h := w.Housekeeping; h == nil || h.Runs() != DefaultHousekeepingRuns || h.Spend() != DefaultHousekeepingSpend || h.DailyRuns == nil || h.DailySpendMicros == nil {
		t.Fatalf("the example's housekeeping = %+v", h)
	}
	if g := w.Projects[2]; g.Parent != "Field" || g.Kind != ProjectAccount || g.Account == nil || g.Account.URL != "https://crm.example.com/globex" {
		t.Fatalf("the example's account project = %+v", g)
	}
	if g := w.Projects[2]; len(w.Channels) != 1 || len(w.Experts) != 1 || len(g.Channels) != 3 || g.Channels[0].Purpose != "Renewal work" || g.Channels[1].Slack == nil || !g.Channels[2].Members.Set || len(g.Channels[2].Members.List) != 2 || len(g.Experts) != 1 {
		t.Fatalf("the example's channels and experts = %+v %+v %+v", w.Channels, w.Experts, g)
	}
	if f := w.Projects[1]; len(w.Knowledge) != 1 || len(f.Knowledge) != 1 || f.Knowledge[0] != "field-playbook" {
		t.Fatalf("the example's knowledge = %v %v", w.Knowledge, f.Knowledge)
	}
	if f := w.Projects[1]; w.Run == nil || f.Run == nil || w.Run.Ceilings.Depth(5) != 2 || len(w.Run.Ceilings.ToolServers) != 1 || !w.Run.Ceilings.AllowsEgress("api.github.com") ||
		w.Run.Preferences.Model != "anthropic/claude-sonnet-4-5" || f.Run.Ceilings.Depth(5) != 1 || len(f.Run.Ceilings.Tools) != 3 || f.Run.Preferences.CompactionTokens != 120000 {
		t.Fatalf("the example's run settings = %+v %+v", w.Run, f.Run)
	}
	if lead := cfg.Platforms[0].Spec.Agents[0].Spec; lead == nil || lead.Name != "lead" || !lead.Loads("secure-review") || lead.Loads("other") || lead.MaxSteps != 32 {
		t.Fatalf("the example's lead loads %+v", lead)
	}
	if f := w.Projects[1]; len(w.Skills) != 1 || len(f.Skills) != 1 || f.Skills[0].Name != "review" || f.Skills[0].ArgumentHint != "[account]" ||
		len(w.MentionKinds) != 1 || w.MentionKinds[0].Resolves != "role" {
		t.Fatalf("the example's skills and mention kinds = %+v %+v %+v", w.Skills, f.Skills, w.MentionKinds)
	}
}

func TestComputerClassLimits(t *testing.T) {
	valid := ComputerClass{Name: "dev", CPUMillis: 2000, MemoryMiB: 2048, DiskMiB: 256, PIDs: 512}
	if err := checkComputerClasses(nil); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range [][]ComputerClass{
		{valid, valid},
		{{Name: "default", CPUMillis: 2000, MemoryMiB: 2048, DiskMiB: 256, PIDs: 512}},
		{{Name: "not valid", CPUMillis: 2000, MemoryMiB: 2048, DiskMiB: 256, PIDs: 512}},
		{{Name: "dev", CPUMillis: 64001, MemoryMiB: 2048, DiskMiB: 256, PIDs: 512}},
		{{Name: "dev", CPUMillis: 2000, MemoryMiB: -1, DiskMiB: 256, PIDs: 512}},
		{{Name: "dev", CPUMillis: 2000, MemoryMiB: 2048, DiskMiB: 65537, PIDs: 512}},
		{{Name: "dev", CPUMillis: 2000, MemoryMiB: 2048, DiskMiB: 256}},
		make([]ComputerClass, 17),
	} {
		if err := checkComputerClasses(invalid); err == nil {
			t.Errorf("accepted %+v", invalid)
		}
	}
}

func TestNoFileIsAWorkingDefault(t *testing.T) {
	var s System
	s.Defaults()
	if s.Spec.Auth.Kind != "dev" || s.Spec.Server.Addr != "127.0.0.1:8080" || s.Spec.Stores.Kind != "memory" || s.Tenant() != "default" || s.Spec.Knowledge.Embedder.Kind != "none" || s.Spec.Egress.Kind != "none" {
		t.Fatalf("defaults = %+v", s)
	}
}

func TestMistakesAreRefusedWithTheirPlace(t *testing.T) {
	sys := "api_version: humagen/v1\nkind: System\nspec:\n"
	plat := "api_version: humagen/v1\nkind: Platform\nmetadata: {name: default}\nspec:\n"
	for name, tc := range map[string]struct{ body, want string }{
		"a typo":                   {sys + "  stores: {kind: memory}\n  storse: {}\n", `unknown field "storse"`},
		"a secret as a value":      {sys + "  stores: {kind: postgres, postgres: {url: postgres://u:p@h/db}}\n", "a secret is a reference"},
		"a pasted key":             {plat + "  models: [{name: a, kind: anthropic, anthropic: {key: {ref: sk-ant-123}}}]\n", "use env:NAME"},
		"a block for another kind": {sys + "  blobs: {kind: disk, s3: {bucket: b}}\n", `unknown field "s3"`},
		"a field in a block":       {sys + "  blobs: {kind: s3, s3: {bucket: b, bukket: c}}\n", `unknown field "bukket"`},
		"no url":                   {sys + "  stores: {kind: postgres}\n", "url is required"},
		"a gcs bucket missing":     {sys + "  blobs: {kind: gcs, gcs: {prefix: p}}\n", "bucket is required"},
		"half the s3 keys":         {sys + "  blobs: {kind: s3, s3: {bucket: b, access_key: {ref: env:A}}}\n", "go together"},
		"an old version":           {"api_version: humagen/v0\nkind: System\n", "api_version"},
		"an unknown document":      {"api_version: humagen/v1\nkind: Cluster\n", "kind is System or Platform"},
		"an unpinned tool":         {plat + "  tools: [{name: d, kind: mcp, mcp: {transport: http, endpoint: 'https://a', accept: [{name: s}]}}]\n", "schema_hash"},
		"slack without tokens":     {plat + "  surfaces: {slack: {enabled: true, team: T1}}\n", "bot_token"},
		"an unreachable tenant":    {plat[:len(plat)-len("metadata: {name: default}\nspec:\n")] + "metadata: {name: other}\n", "cannot be reached"},
		"two systems":              {sys + "---\n" + sys, "second System"},
		"a person-scoped tool with a credential": {plat + "  tools: [{name: d, kind: mcp, mcp: {transport: http, endpoint: 'https://a', credential_scope: person, credential: {ref: env:X}}}]\n",
			"names no credential"},
		"an unknown credential scope": {plat + "  tools: [{name: d, kind: mcp, mcp: {transport: http, endpoint: 'https://a', credential_scope: team}}]\n", "shared or person"},
		"a router with no model":      {plat + "  workspace: {router: {enabled: true, provider: anthropic}}\n", "workspace.router needs a provider and a model"},
		"a router on a model policy":  {plat + "  workspace: {router: {enabled: true, provider: policy, model: default}}\n", "not a model policy"},
		"a router's key":              {plat + "  workspace: {router: {enabled: true, provider: anthropic, model: m, key: {ref: env:K}}}\n", `unknown field "key"`},
		"a person-scoped stdio tool with nowhere to send it": {plat + "  tools: [{name: d, kind: mcp, mcp: {transport: stdio, endpoint: srv, credential_scope: person}}]\n",
			"credential_as"},
		"a person-scoped tool without its form": {plat + "  tools: [{name: d, kind: mcp, mcp: {transport: http, endpoint: 'https://a', credential_scope: person, accept: [{name: s, schema_hash: abc}]}}]\n",
			"tools[0] \"d\": accept[0] \"s\""},
		"a person reference the server cannot confine": {sys + "  person_refs: {default: ['env:ANTHROPIC_']}\n", "person_refs.default"},
		"a person reference that is nobody's own":      {sys + "  person_refs: {default: ['op://People/']}\n", "person_refs.default"},
		"two workspaces' people in one place": {sys + "  person_refs: {default: ['op://People/{subject}/'], globex: ['op://People/{subject}/']}\n",
			"could name one reference for two people"},
		"an inbox kept less than a week":                  {plat + "  workspace: {inbox_retention: 6d}\n", "workspace.inbox_retention: \"6d\" is less than the least retention, 7d"},
		"a call depth past the hop limit":                 {sys + "  execution: {max_depth: 8}\n", "execution.max_depth: 8"},
		"more event partitions than the cap":              {sys + "  execution: {event_partitions: 65}\n", "execution.event_partitions: 65"},
		"an inbox kept for no time":                       {plat + "  workspace: {inbox_retention: forever}\n", "workspace.inbox_retention: \"forever\" is whole days"},
		"a suggestion kind there is not":                  {plat + "  workspace: {suggestions: {off: [agent.bored]}}\n", "workspace.suggestions.off: \"agent.bored\" is not a kind of suggestion"},
		"a suggestion kind turned off twice":              {plat + "  workspace: {suggestions: {off: [agent.flagged, agent.flagged]}}\n", "workspace.suggestions.off: \"agent.flagged\" is named twice"},
		"a housekeeping ceiling below zero":               {plat + "  workspace: {housekeeping: {daily_runs: -1}}\n", "workspace.housekeeping.daily_runs: -1 is below zero"},
		"a housekeeping spend below zero":                 {plat + "  workspace: {housekeeping: {daily_spend_micros: -5}}\n", "workspace.housekeeping.daily_spend_micros: -5 is below zero"},
		"a vertex embedder with no project":               {sys + "  knowledge: {embedder: {kind: vertex, vertex: {location: us-central1}}}\n", "vertex needs project"},
		"an openai embedder with no width":                {sys + "  knowledge: {embedder: {kind: openai, openai: {model: m}}}\n", "openai needs model and dimensions"},
		"an egress gate on every address with no address": {sys + "  egress: {kind: gate, gate: {listen: ':3128'}}\n", "address must say which one"},
		"an egress address with no port":                  {sys + "  egress: {kind: gate, gate: {address: 10.0.9.2}}\n", `address "10.0.9.2" is not host:port`},
		"an egress network that is no name":               {sys + "  egress: {kind: gate, gate: {network: 'a b'}}\n", "is not a Docker network's name"},
		"an egress host with a port":                      {plat + "  workspace: {run: {ceilings: {egress: ['api.github.com:443']}}}\n", "egress"},
		"an embedder key as a value":                      {sys + "  knowledge: {embedder: {kind: openai, openai: {model: m, dimensions: 8, key: {ref: sk-123}}}}\n", "use env:NAME"},
		"a connector with no owner":                       {plat + "  connectors: [{name: wh, kind: bigquery, bigquery: {project: p}}]\n", "kind and owner are required"},
		"a connector with a bad name":                     {plat + "  connectors: [{name: Big WH, kind: bigquery, owner: ana, bigquery: {project: p}}]\n", "lower case letters"},
		"two connectors of one name": {plat + "  connectors: [{name: wh, kind: bigquery, owner: ana, bigquery: {project: p}}, {name: wh, kind: bigquery, owner: ana, bigquery: {project: p}}]\n",
			"a unique name"},
		"a connector crawled too often": {plat + "  connectors: [{name: wh, kind: bigquery, owner: ana, refresh: 5m, bigquery: {project: p}}]\n", "at least 1h0m0s"},
		"bigquery with no project":      {plat + "  connectors: [{name: wh, kind: bigquery, owner: ana, bigquery: {datasets: [a]}}]\n", "project is required"},
		"bigquery with a bad timeout":   {plat + "  connectors: [{name: wh, kind: bigquery, owner: ana, bigquery: {project: p, timeout: soon}}]\n", "timeout is a duration"},
		"a bigquery key as a value":     {plat + "  connectors: [{name: wh, kind: bigquery, owner: ana, bigquery: {project: p, credential: {ref: '{\"type\": 1}'}}}]\n", "use env:NAME"},
	} {
		path := filepath.Join(t.TempDir(), "humagen.yaml")
		writeFile(t, path, tc.body)
		_, err := Load(path)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}

func TestAKindIsOneTheBinaryHas(t *testing.T) {
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	writeFile(t, path, "api_version: humagen/v1\nkind: System\nspec:\n  blobs: {kind: azure, azure: {container: b}}\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load cannot know the binary's kinds, so it lets one through: %v", err)
	}
	if err := cfg.Check(Kinds{}); err == nil || !strings.Contains(err.Error(), "disk, gcs, memory, s3") {
		t.Fatalf("an unregistered kind: %v", err)
	}
	if err := cfg.Check(Kinds{SlotBlobs: {"azure"}}); err != nil {
		t.Fatalf("a registered kind: %v", err)
	}
	var blk struct{ Container string }
	if err := cfg.System.Spec.Blobs.Decode(&blk); err != nil || blk.Container != "b" {
		t.Fatalf("its block: %+v %v", blk, err)
	}
}

func TestAnEgressIsOneTheBinaryHas(t *testing.T) {
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	writeFile(t, path, "api_version: humagen/v1\nkind: System\nspec:\n  egress: {kind: squid}\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Check(Kinds{}); err == nil || !strings.Contains(err.Error(), "none, gate") {
		t.Fatalf("an unknown egress: %v", err)
	}
}

func TestAnEmbedderIsOneTheBinaryHas(t *testing.T) {
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	writeFile(t, path, "api_version: humagen/v1\nkind: System\nspec:\n  knowledge: {embedder: {kind: pinecone}}\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Check(Kinds{}); err == nil || !strings.Contains(err.Error(), "none, hashing, openai, vertex") {
		t.Fatalf("an unregistered embedder: %v", err)
	}
	if err := cfg.Check(Kinds{SlotEmbedder: {"pinecone"}}); err != nil {
		t.Fatalf("a registered embedder: %v", err)
	}
}

func TestTheReferenceConnectorLoads(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", "spec.md"))
	if err != nil {
		t.Fatal(err)
	}
	blocks := regexp.MustCompile("(?s)```yaml\n(.*?)```").FindAllStringSubmatch(string(doc), -1)
	var all []string
	for _, b := range blocks {
		all = append(all, b[1])
	}
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	writeFile(t, path, strings.Join(all, "---\n"))
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	cs := cfg.Platforms[0].Spec.Connectors
	if len(cs) != 1 || cs[0].Kind != "bigquery" || cs[0].Owner == "" || cs[0].Refresh != "24h" {
		t.Fatalf("connectors = %+v", cs)
	}
	b, err := Block[BigQueryConnector](cs[0].Slot)
	if err != nil || b.Project != "acme-analytics" || len(b.Datasets) != 2 || b.MaxRows != 200 || b.Credential.Set() {
		t.Fatalf("bigquery = %+v, %v", b, err)
	}
	if err := cfg.Check(Kinds{}); err != nil {
		t.Fatal(err)
	}
}

func TestWhatHumagenWritesItReads(t *testing.T) {
	cfg := Config{Platforms: []Platform{{Metadata: Metadata{Name: "default"}, Spec: PlatformSpec{
		Workspace: Workspace{Agents: &Agents{Enable: []string{EveryAgent}, Default: "lead"}},
		Agents:    []Agent{{Spec: &wire.AgentSpec{Name: "lead", Provider: "anthropic", Model: "m", SystemPrompt: "Lead."}}},
		Models:    []Model{{Slot: Slot{Kind: "anthropic", Block: MustJSON(ModelBlock{Key: &Ref{Ref: "env:ANTHROPIC_API_KEY"}})}, ModelShared: ModelShared{Name: "anthropic"}}},
		Surfaces:  Surfaces{Slack: &Slack{Enabled: true, Team: "T1", BotToken: &Ref{Ref: "env:B"}, AppToken: &Ref{Ref: "keychain:humagen/slack"}}},
	}}}}
	cfg.System.Defaults()
	b, err := Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	writeFile(t, path, string(b))
	got, err := Load(path)
	if err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	if got.Platforms[0].Spec.Workspace.Agents.Default != "lead" || got.Platforms[0].Spec.Surfaces.Slack.AppToken.Ref != "keychain:humagen/slack" || got.System.Spec.Auth.Kind != "dev" {
		t.Fatalf("round trip lost something:\n%s", b)
	}
	if !strings.HasPrefix(string(b), "api_version: humagen/v1\nkind: System\n") {
		t.Errorf("not in declaration order:\n%s", b)
	}
}

// A person-scoped tool is declared with each tool's whole form, and what
// humagen writes it reads back.
func TestAPersonScopedToolDeclaresItsWholeForm(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}}}`)
	full, err := toolprovider.NewTool("search", "Search issues", schema)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Platforms: []Platform{{Metadata: Metadata{Name: "default"}, Spec: PlatformSpec{
		Workspace: Workspace{PersonCredentials: &PersonCredentials{Values: true}},
		Tools: []Tool{{ToolShared: ToolShared{Name: "issues"}, Slot: Slot{Kind: "mcp", Block: MustJSON(MCP{
			Transport: "http", Endpoint: "https://issues.example.com/mcp", CredentialScope: ScopePerson,
			Accept: []AcceptTool{{Name: "search", Description: "Search issues", InputSchema: schema, SchemaHash: full.SchemaHash, Class: "read"}},
		})}}},
	}}}}
	cfg.System.Defaults()
	cfg.System.Spec.PersonRefs = map[string][]string{"default": {"op://People/{subject}/"}}
	b, err := Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	writeFile(t, path, string(b))
	got, err := Load(path)
	if err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	tool, err := Block[MCP](got.Platforms[0].Spec.Tools[0].Slot)
	if err != nil || tool.CredentialScope != ScopePerson || len(tool.Accept) != 1 || tool.Accept[0].Description != "Search issues" {
		t.Fatalf("the tool came back as %+v, %v\n%s", tool, err, b)
	}
	again, err := toolprovider.NewTool("search", tool.Accept[0].Description, tool.Accept[0].InputSchema)
	if err != nil || again.SchemaHash != full.SchemaHash {
		t.Fatalf("the schema came back differently: %s", tool.Accept[0].InputSchema)
	}
	if !got.Platforms[0].Spec.Workspace.PersonCredentials.Values || got.System.Spec.PersonRefs["default"][0] != "op://People/{subject}/" {
		t.Fatalf("round trip lost something:\n%s", b)
	}
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// An inbox's retention is whole days or a duration, 90 days when left out,
// and never less than a week.
func TestAnInboxRetentionIsDaysOrADuration(t *testing.T) {
	day := 24 * time.Hour
	for in, want := range map[string]time.Duration{"": 90 * day, "90d": 90 * day, "2160h": 90 * day, "7d": 7 * day, "168h": 7 * day, "365d": 365 * day} {
		if got, err := ParseRetention(in); err != nil || got != want {
			t.Errorf("%q = %v, %v, want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"6d", "167h", "0d", "-30d", "1.5d", "d", "90", "90days", "36501d", "forever", "+30d", " 30d", "876001h"} {
		if got, err := ParseRetention(in); err == nil {
			t.Errorf("%q = %v, want it refused", in, got)
		}
	}
	if got := (Workspace{InboxRetention: "30d"}).Retention(); got != 30*day {
		t.Errorf("a workspace's retention = %v", got)
	}
}

// Postgres first: stores on Postgres put the bus on the same database, so
// replicas share one event stream with nothing else to run.
func TestTheBusFollowsTheStores(t *testing.T) {
	var mem System
	mem.Defaults()
	if mem.Spec.Bus.Kind != "memory" {
		t.Fatalf("memory stores: bus = %q, want memory", mem.Spec.Bus.Kind)
	}
	var pg System
	pg.Spec.Stores.Kind = "postgres"
	pg.Defaults()
	if pg.Spec.Bus.Kind != "postgres" {
		t.Fatalf("postgres stores: bus = %q, want postgres", pg.Spec.Bus.Kind)
	}
	var pinned System
	pinned.Spec.Stores.Kind = "postgres"
	pinned.Spec.Bus.Kind = "memory"
	pinned.Defaults()
	if pinned.Spec.Bus.Kind != "memory" {
		t.Fatalf("an explicit bus is kept: %q", pinned.Spec.Bus.Kind)
	}
}

func TestABusTheStoresCannotCarryIsRefused(t *testing.T) {
	sys := "api_version: humagen/v1\nkind: System\nspec:\n"
	pgStores := "  stores: {kind: postgres, postgres: {url: {ref: env:HUMAGEN_POSTGRES_URL}}}\n"
	for name, tc := range map[string]struct{ body, want string }{
		"the removed redis bus":       {sys + pgStores + "  bus: {kind: redis, redis: {url: {ref: env:R}}}\n", "redis bus was removed"},
		"postgres without its stores": {sys + "  bus: {kind: postgres}\n", "set stores.kind: postgres"},
	} {
		path := filepath.Join(t.TempDir(), "humagen.yaml")
		writeFile(t, path, tc.body)
		cfg, err := Load(path)
		if err == nil {
			err = cfg.Check(Kinds{})
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	writeFile(t, path, sys+pgStores+"  bus: {kind: postgres}\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Check(Kinds{}); err != nil {
		t.Fatalf("postgres bus on postgres stores: %v", err)
	}
}

// A split role hands turns over through the run queue, so it needs the
// stores on Postgres; all runs anywhere.
func TestAServerRoleIsCheckedAgainstTheStores(t *testing.T) {
	sys := "api_version: humagen/v1\nkind: System\nspec:\n"
	pgStores := "  stores: {kind: postgres, postgres: {url: {ref: env:HUMAGEN_POSTGRES_URL}}}\n"
	for body, want := range map[string]string{
		sys + "  server: {role: scheduler}\n":         "not all, api or worker",
		sys + "  server: {role: worker}\n":            "set stores.kind: postgres",
		sys + "  server: {role: api}\n":               "set stores.kind: postgres",
		sys + "  server: {role: all}\n":               "",
		sys + pgStores + "  server: {role: worker}\n": "",
		sys + pgStores + "  server: {role: api}\n":    "",
	} {
		path := filepath.Join(t.TempDir(), "humagen.yaml")
		writeFile(t, path, body)
		cfg, err := Load(path)
		if err == nil {
			err = cfg.Check(Kinds{})
		}
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%q: err = %v, want %q", body, err, want)
		}
	}
}

// Each process has its own in-memory bus, so more than one replica on it is
// refused, and the message says what to set. A bus left out follows the
// stores the file declares. One replica, and any number on the Postgres bus,
// pass.
func TestMoreThanOneReplicaOnTheMemoryBusIsRefused(t *testing.T) {
	sys := "api_version: humagen/v1\nkind: System\nspec:\n"
	pgStores := "  stores: {kind: postgres, postgres: {url: {ref: env:HUMAGEN_POSTGRES_URL}}}\n"
	refused := "bus: the in-memory bus reaches one process only, so 2 replicas would each miss the other's events; set stores.kind: postgres and bus.kind: postgres (or leave bus out), or set server.replicas: 1"
	// What else several processes share: blobs in a bucket and a session's
	// files as versioned files.
	shared := "  blobs: {kind: gcs, gcs: {bucket: humagen}}\n  execution: {isolated_working_files: true}\n"
	for body, want := range map[string]string{
		sys + "  server: {replicas: 2}\n  bus: {kind: memory}\n":                       refused,
		sys + "  server: {replicas: 2}\n  stores: {kind: memory}\n":                    refused,
		sys + pgStores + "  server: {replicas: 2}\n  bus: {kind: memory}\n":            refused,
		sys + "  server: {replicas: -1}\n":                                             "replicas -1 is negative",
		sys + "  server: {replicas: 1}\n  bus: {kind: memory}\n":                       "",
		sys + "  bus: {kind: memory}\n":                                                "",
		sys + "  server: {replicas: 2}\n":                                              refused,
		sys + pgStores + shared + "  server: {replicas: 2}\n":                          "",
		sys + pgStores + shared + "  server: {replicas: 4}\n  bus: {kind: postgres}\n": "",
	} {
		path := filepath.Join(t.TempDir(), "humagen.yaml")
		writeFile(t, path, body)
		cfg, err := Load(path)
		if err == nil {
			err = cfg.Check(Kinds{})
		}
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%q: err = %v, want %q", body, err, want)
		}
	}
	var s System
	s.Defaults()
	if s.Spec.Server.Replicas != 1 {
		t.Errorf("server.replicas defaults to %d, want 1", s.Spec.Server.Replicas)
	}
}

// More than one process is refused on anything else one process keeps to
// itself: blobs on its disk or in its memory, and a session's files in an
// isolated sandbox's instance. The refusal names what to set. A sandbox left
// out is docker, which isolates; an unisolated one, or isolated working
// files, keep a session's files where every process reads them.
func TestMoreThanOneProcessIsRefusedOnWhatOneProcessKeeps(t *testing.T) {
	sys := "api_version: humagen/v1\nkind: System\nspec:\n  server: {replicas: 3}\n" +
		"  stores: {kind: postgres, postgres: {url: {ref: env:HUMAGEN_POSTGRES_URL}}}\n"
	gcs := "  blobs: {kind: gcs, gcs: {bucket: humagen}}\n"
	files := "  execution: {isolated_working_files: true}\n"
	for body, want := range map[string]string{
		sys + files:                               "blobs: disk blobs keep each process's published files to itself, so 3 replicas would each miss the other's; set blobs.kind: s3 or gcs, or set server.replicas: 1",
		sys + files + "  blobs: {kind: disk}\n":   "blobs: disk blobs",
		sys + files + "  blobs: {kind: memory}\n": "blobs: memory blobs",
		sys + gcs: "execution: an isolated sandbox keeps a session's working files with the process that ran its turn, so 3 replicas would each miss the other's; set execution.isolated_working_files: true, or sandbox.kind: unisolated, or set server.replicas: 1",
		sys + gcs + "  sandbox: {kind: docker}\n":     "execution.isolated_working_files: true",
		sys + gcs + "  sandbox: {kind: local}\n":      "execution.isolated_working_files: true",
		sys + gcs + "  sandbox: {kind: unisolated}\n": "",
		sys + gcs + files:                             "",
	} {
		path := filepath.Join(t.TempDir(), "humagen.yaml")
		writeFile(t, path, body)
		cfg, err := Load(path)
		if err == nil {
			err = cfg.Check(Kinds{})
		}
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%q: err = %v, want %q", body, err, want)
		}
	}
}

// A policy goes only with an .agent.md file, and never says what wakes the
// agent.
func TestAnAgentPolicyNeedsAnAgentMdFile(t *testing.T) {
	plat := "api_version: humagen/v1\nkind: Platform\nmetadata: {name: default}\nspec:\n"
	for body, want := range map[string]string{
		"  agents: [{file: a.json, policy: {tagged_only: true}}]\n":                                   "policy goes with an .agent.md file",
		"  agents: [{file: a.agent.md, policy: {subscriptions: [{channel: x, types: [message]}]}}]\n": "the platform decides what wakes an agent",
	} {
		path := filepath.Join(t.TempDir(), "humagen.yaml")
		writeFile(t, path, plat+body)
		cfg, err := Load(path)
		if err == nil {
			err = cfg.Check(Kinds{})
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s= %v, want %q", body, err, want)
		}
	}
}

// The reference's other blobs, written in comments as alternatives to its s3
// on AWS (native gcs, and GCS through s3 with an HMAC key), load once
// uncommented, so they cannot drift either.
func TestTheReferenceAlternativeBlobsLoad(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", "spec.md"))
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile(`(?m)^    # kind: (?:gcs|s3)\n(?:^    #  .*\n|^    # \w+:.*\n)+`).FindAllString(string(doc), -1)
	if len(found) != 2 {
		t.Fatalf("docs/reference/spec.md has %d alternative blobs, want gcs and s3 on GCS", len(found))
	}
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	load := func(m string) Config {
		t.Helper()
		block := regexp.MustCompile(`(?m)^    # `).ReplaceAllString(m, "    ")
		writeFile(t, path, "api_version: humagen/v1\nkind: System\nspec:\n  blobs:\n"+block)
		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("%v in\n%s", err, block)
		}
		if err := cfg.Check(Kinds{}); err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	cfg := load(found[0])
	g, err := Block[GCS](cfg.System.Spec.Blobs)
	if err != nil || cfg.System.Spec.Blobs.Kind != "gcs" || g.Bucket != "humagen-files" {
		t.Fatalf("gcs = %+v, %v", g, err)
	}
	cfg = load(found[1])
	s, err := Block[S3](cfg.System.Spec.Blobs)
	if err != nil || s.Endpoint != "https://storage.googleapis.com" || s.Region != "auto" || !s.PathStyle || !s.AccessKey.Set() || !s.SecretKey.Set() {
		t.Fatalf("s3 on GCS = %+v, %v", s, err)
	}
}

// The reference's workload identity example loads and checks, so it cannot
// drift from the block it describes.
func TestTheReferenceWorkloadIdentityExampleLoads(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", "spec.md"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile("(?s)```yaml title=\"Models with workload identity\"\n(.*?)```").FindStringSubmatch(string(doc))
	if m == nil {
		t.Fatal("docs/reference/spec.md has no workload identity example")
	}
	block := regexp.MustCompile(`(?m)^`).ReplaceAllString(strings.TrimRight(m[1], "\n"), "  ")
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	writeFile(t, path, "api_version: humagen/v1\nkind: System\n---\napi_version: humagen/v1\nkind: Platform\nmetadata: {name: default}\nspec:\n"+block+"\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Check(Kinds{}); err != nil {
		t.Fatal(err)
	}
	models := cfg.Platforms[0].Spec.Models
	if len(models) != 3 {
		t.Fatalf("models = %+v", models)
	}
	fw, err := Block[ModelBlock](models[2].Slot)
	if w := fw.WorkloadIdentity; err != nil || w == nil || w.IdentityProvider != "accounts/example/workloadIdentityBindings/inference" || w.AudienceFor(models[2].Kind) != "https://api.fireworks.ai" {
		t.Fatalf("fireworks = %+v %v", w, err)
	}
	claude, err := Block[ModelBlock](models[0].Slot)
	if w := claude.WorkloadIdentity; err != nil || w == nil || w.Source != WorkloadSourceGCP || w.FederationRule != "fdrl_YOUR_RULE" ||
		w.Organization != "00000000-0000-0000-0000-000000000000" || w.ServiceAccount != "svac_YOUR_ACCOUNT" || w.Workspace != "wrkspc_YOUR_WORKSPACE" || w.AudienceFor(models[0].Kind) != AnthropicAudience {
		t.Fatalf("anthropic = %+v %v", w, err)
	}
	gpt, err := Block[ModelBlock](models[1].Slot)
	if w := gpt.WorkloadIdentity; err != nil || w == nil || w.IdentityProvider == "" || w.ServiceAccount == "" || w.AudienceFor(models[1].Kind) != OpenAIAudience {
		t.Fatalf("openai = %+v %v", w, err)
	}
}

// The reference's kubernetes sandbox example loads and checks, so it cannot
// drift from the block it describes.
func TestTheReferenceKubernetesSandboxExampleLoads(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", "spec.md"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile("(?s)```yaml title=\"Kubernetes sandbox\"\n(.*?)```").FindStringSubmatch(string(doc))
	if m == nil {
		t.Fatal("docs/reference/spec.md has no kubernetes sandbox example")
	}
	block := regexp.MustCompile(`(?m)^`).ReplaceAllString(strings.TrimRight(m[1], "\n"), "  ")
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	writeFile(t, path, "api_version: humagen/v1\nkind: System\nspec:\n"+block+"\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Check(Kinds{}); err != nil {
		t.Fatal(err)
	}
	b, err := Block[KubernetesSandbox](cfg.System.Spec.Sandbox)
	if err != nil || cfg.System.Spec.Sandbox.Kind != "kubernetes" || b.Namespace != DefaultSandboxNamespace || b.Image != DefaultSandboxImage ||
		b.RuntimeClass != "gvisor" || b.ServiceAccount != "sandbox" || !b.UnenforcedPIDs || b.Resources.MemoryBytes != 1<<30 || b.Max != DefaultKubernetesSandboxMax {
		t.Fatalf("the example's sandbox = %+v, %v", b, err)
	}
	if start, lifetime, err := b.Durations(); err != nil || start != 5*time.Minute || lifetime != 24*time.Hour {
		t.Fatalf("durations %s %s, %v", start, lifetime, err)
	}
}

// The reference's .agent.md example reads as the agent it describes.
func TestTheReferenceAgentFileReads(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", "spec.md"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile("(?s)```markdown\n(---\napiVersion: humagen/v1.*?)```").FindStringSubmatch(string(doc))
	if m == nil {
		t.Fatal("docs/reference/spec.md has no .agent.md example")
	}
	s, err := wire.SpecOfAgentFile(m[1], wire.DefinitionPolicy{TaggedOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "reviewer" || s.Provider != "anthropic" || s.SystemPrompt == "" || !s.TaggedOnly {
		t.Fatalf("the example reads as %+v", s)
	}
}

func TestModelKinds(t *testing.T) {
	key := &Ref{Ref: "env:K"}
	tokens := func(n int) *int { return &n }
	for name, c := range map[string]struct {
		kind string
		b    ModelBlock
		ok   bool
	}{
		"gemini":              {"google", ModelBlock{Key: key}, true},
		"vertex":              {"google", ModelBlock{Vertex: &Vertex{Project: "p", Location: "us-central1"}}, true},
		"vertex half":         {"google", ModelBlock{Vertex: &Vertex{Project: "p"}}, false},
		"vertex not google":   {"openai", ModelBlock{Vertex: &Vertex{Project: "p", Location: "l"}}, false},
		"local openai server": {"openai", ModelBlock{BaseURL: "http://127.0.0.1:8000/v1"}, true},
		"hosted with no key":  {"anthropic", ModelBlock{}, false},
		"an output cap":       {"anthropic", ModelBlock{Key: key, MaxOutputTokens: tokens(8192)}, true},
		"an openai cap":       {"openai", ModelBlock{Key: key, MaxOutputTokens: tokens(8192)}, true},
		"a google cap":        {"google", ModelBlock{Key: key, MaxOutputTokens: tokens(8192)}, true},
		"a groq cap":          {"groq", ModelBlock{MaxOutputTokens: tokens(1)}, true},
		"a cap of zero":       {"anthropic", ModelBlock{Key: key, MaxOutputTokens: tokens(0)}, false},
		"a negative cap":      {"openai", ModelBlock{Key: key, MaxOutputTokens: tokens(-1)}, false},
	} {
		if err := checkModel(c.kind, c.b); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A hosted anthropic or openai model authenticates with a key or with
// workload identity, never both and never neither, and the identity names
// what its provider needs and nothing for the other one.
func TestModelWorkloadIdentity(t *testing.T) {
	key := &Ref{Ref: "env:K"}
	claude := func(f func(*WorkloadIdentity)) ModelBlock {
		w := WorkloadIdentity{Source: "gcp", FederationRule: "fdrl_x", Organization: "00000000-0000-0000-0000-000000000000"}
		if f != nil {
			f(&w)
		}
		return ModelBlock{WorkloadIdentity: &w}
	}
	gpt := func(f func(*WorkloadIdentity)) ModelBlock {
		w := WorkloadIdentity{Source: "gcp", IdentityProvider: "idp_x", ServiceAccount: "sa_x"}
		if f != nil {
			f(&w)
		}
		return ModelBlock{WorkloadIdentity: &w}
	}
	withVertex := func(b ModelBlock) ModelBlock {
		b.Vertex = &Vertex{Project: "p", Location: "us-central1"}
		return b
	}
	both := claude(nil)
	both.Key = key
	gateway := claude(nil)
	gateway.BaseURL = "https://gateway.example.com"
	for name, c := range map[string]struct {
		kind string
		b    ModelBlock
		ok   bool
	}{
		"neither key nor identity": {"anthropic", ModelBlock{}, false},
		"neither for openai":       {"openai", ModelBlock{}, false},
		"anthropic on gcp":         {"anthropic", claude(nil), true},
		"anthropic, every id": {"anthropic", claude(func(w *WorkloadIdentity) {
			w.ServiceAccount, w.Workspace, w.Audience = "svac_x", "wrkspc_x", "https://api.anthropic.com"
		}), true},
		"anthropic default workspace": {"anthropic", claude(func(w *WorkloadIdentity) { w.Workspace = "default" }), true},
		"anthropic from a file": {"anthropic", claude(func(w *WorkloadIdentity) {
			w.Source, w.TokenFile = "file", "/var/run/secrets/tokens/anthropic"
		}), true},
		"openai on gcp":                {"openai", gpt(nil), true},
		"key and identity":             {"anthropic", both, false},
		"identity with base_url":       {"anthropic", gateway, false},
		"identity on google":           {"google", claude(nil), false},
		"identity on groq":             {"groq", gpt(nil), false},
		"fireworks binding":            {"fireworks", ModelBlock{WorkloadIdentity: &WorkloadIdentity{Source: "gcp", IdentityProvider: "accounts/example/workloadIdentityBindings/inference"}}, true},
		"fireworks key and binding":    {"fireworks", ModelBlock{Key: key, WorkloadIdentity: &WorkloadIdentity{Source: "gcp", IdentityProvider: "accounts/example/workloadIdentityBindings/inference"}}, false},
		"openai identity on fireworks": {"fireworks", gpt(nil), false},
		"no source":                    {"anthropic", claude(func(w *WorkloadIdentity) { w.Source = "" }), false},
		"an unknown source":            {"anthropic", claude(func(w *WorkloadIdentity) { w.Source = "aws" }), false},
		"file with no path":            {"anthropic", claude(func(w *WorkloadIdentity) { w.Source = "file" }), false},
		"file with a relative path":    {"anthropic", claude(func(w *WorkloadIdentity) { w.Source, w.TokenFile = "file", "token" }), false},
		"file with an audience": {"anthropic", claude(func(w *WorkloadIdentity) {
			w.Source, w.TokenFile, w.Audience = "file", "/t", "https://api.anthropic.com"
		}), false},
		"gcp with a path":                 {"anthropic", claude(func(w *WorkloadIdentity) { w.TokenFile = "/t" }), false},
		"anthropic, no rule":              {"anthropic", claude(func(w *WorkloadIdentity) { w.FederationRule = "" }), false},
		"anthropic, a malformed rule":     {"anthropic", claude(func(w *WorkloadIdentity) { w.FederationRule = "rule" }), false},
		"anthropic, no organization":      {"anthropic", claude(func(w *WorkloadIdentity) { w.Organization = "" }), false},
		"anthropic, a malformed account":  {"anthropic", claude(func(w *WorkloadIdentity) { w.ServiceAccount = "sa" }), false},
		"anthropic, a malformed space":    {"anthropic", claude(func(w *WorkloadIdentity) { w.Workspace = "ws" }), false},
		"anthropic with openai's field":   {"anthropic", claude(func(w *WorkloadIdentity) { w.IdentityProvider = "idp" }), false},
		"openai, no identity provider":    {"openai", gpt(func(w *WorkloadIdentity) { w.IdentityProvider = "" }), false},
		"openai, no service account":      {"openai", gpt(func(w *WorkloadIdentity) { w.ServiceAccount = "" }), false},
		"openai with anthropic's field":   {"openai", gpt(func(w *WorkloadIdentity) { w.FederationRule = "fdrl_x" }), false},
		"anthropic with vertex":           {"anthropic", withVertex(claude(nil)), false},
		"google with vertex and identity": {"google", withVertex(claude(nil)), false},
		"an http audience":                {"anthropic", claude(func(w *WorkloadIdentity) { w.Audience = "http://api.anthropic.com" }), false},
		"an audience with no host":        {"anthropic", claude(func(w *WorkloadIdentity) { w.Audience = "https://" }), false},
		"an audience that is no URL":      {"openai", gpt(func(w *WorkloadIdentity) { w.Audience = "anthropic" }), false},
		"an audience with credentials":    {"openai", gpt(func(w *WorkloadIdentity) { w.Audience = "https://u:p@api.openai.com/v1" }), false},
		"another https audience":          {"openai", gpt(func(w *WorkloadIdentity) { w.Audience = "https://wif.example.com/openai" }), true},
		"an organization that is no UUID": {"anthropic", claude(func(w *WorkloadIdentity) { w.Organization = "org-acme" }), false},
		"an organization in upper case":   {"anthropic", claude(func(w *WorkloadIdentity) { w.Organization = "ABCDEF00-0000-0000-0000-000000000000" }), true},
	} {
		if err := checkModel(c.kind, c.b); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got := (WorkloadIdentity{}).AudienceFor("anthropic"); got != AnthropicAudience {
		t.Errorf("anthropic audience = %q", got)
	}
	if got := (WorkloadIdentity{}).AudienceFor("openai"); got != OpenAIAudience {
		t.Errorf("openai audience = %q", got)
	}
}

// A model block's output cap is read from the file as written: a zero is a
// mistake, not a block that sets none.
func TestAModelBlocksOutputCapIsReadFromTheFile(t *testing.T) {
	doc := func(block string) string {
		return "api_version: humagen/v1\nkind: System\n---\napi_version: humagen/v1\nkind: Platform\nmetadata: {name: default}\nspec:\n  models:\n    - name: anthropic\n      kind: anthropic\n      anthropic: " + block + "\n"
	}
	load := func(block string) (Config, error) {
		path := filepath.Join(t.TempDir(), "humagen.yaml")
		writeFile(t, path, doc(block))
		cfg, err := Load(path)
		if err != nil {
			return cfg, err
		}
		cfg.System.Defaults()
		return cfg, cfg.Check(Kinds{})
	}
	cfg, err := load("{key: {ref: env:K}, max_output_tokens: 16000}")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Block[ModelBlock](cfg.Platforms[0].Spec.Models[0].Slot)
	if err != nil || b.MaxOutputTokens == nil || *b.MaxOutputTokens != 16000 {
		t.Fatalf("the cap read as %+v, %v", b, err)
	}
	if cfg, err = load("{key: {ref: env:K}}"); err != nil {
		t.Fatal(err)
	} else if b, _ := Block[ModelBlock](cfg.Platforms[0].Spec.Models[0].Slot); b.MaxOutputTokens != nil {
		t.Fatalf("a block that sets no cap read as %d", *b.MaxOutputTokens)
	}
	for _, bad := range []string{"0", "-5", "many", "1.5"} {
		if _, err := load("{key: {ref: env:K}, max_output_tokens: " + bad + "}"); err == nil {
			t.Errorf("max_output_tokens: %s was taken", bad)
		} else if !strings.Contains(err.Error(), "max_output_tokens") && bad != "many" && bad != "1.5" {
			t.Errorf("max_output_tokens: %s is refused without naming the field: %v", bad, err)
		}
	}
}

// A model block allows no native tool unless it names one, and names only
// the ones Humagen can run.
func TestAModelBlocksNativeToolsAreReadFromTheFile(t *testing.T) {
	load := func(block string) (ModelBlock, error) {
		path := filepath.Join(t.TempDir(), "humagen.yaml")
		writeFile(t, path, "api_version: humagen/v1\nkind: System\n---\napi_version: humagen/v1\nkind: Platform\nmetadata: {name: default}\nspec:\n  models:\n    - name: gemini\n      kind: google\n      google: "+block+"\n")
		cfg, err := Load(path)
		if err == nil {
			err = cfg.Check(Kinds{})
		}
		if err != nil {
			return ModelBlock{}, err
		}
		return Block[ModelBlock](cfg.Platforms[0].Spec.Models[0].Slot)
	}
	b, err := load("{key: {ref: env:K}}")
	if err != nil || len(b.NativeTools) != 0 {
		t.Fatalf("a block that names no native tool read as %v, %v", b.NativeTools, err)
	}
	if b, err = load("{key: {ref: env:K}, native_tools: [web_search]}"); err != nil || !slices.Equal(b.NativeTools, []string{NativeWebSearch}) {
		t.Fatalf("native_tools read as %v, %v", b.NativeTools, err)
	}
	for _, bad := range []string{"[code_execution]", "[web_search, web_search]", "[shell]"} {
		if _, err := load("{key: {ref: env:K}, native_tools: " + bad + "}"); err == nil || !strings.Contains(err.Error(), "native_tools") {
			t.Errorf("native_tools: %s: %v", bad, err)
		}
	}
}

// An audit log's cap is a setting: left out it is today's 100000, and one
// set outside its bounds is refused when the file is checked.
func TestAuditCapsAreSettingsWithBounds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	load := func(block string) (Config, error) {
		writeFile(t, path, "api_version: humagen/v1\nkind: System\nspec:\n"+block)
		cfg, err := Load(path)
		if err != nil {
			return cfg, err
		}
		cfg.System.Defaults()
		return cfg, cfg.Check(Kinds{})
	}
	cfg, err := load("  server: {addr: 127.0.0.1:8080}\n")
	if err != nil || cfg.System.Spec.Audit.MaxRecords != audit.DefaultMaxRecords || cfg.System.Spec.Audit.MaxReadRecords != readaudit.DefaultMaxRecords {
		t.Fatalf("left out = %+v, %v", cfg.System.Spec.Audit, err)
	}
	cfg, err = load("  audit: {max_records: 2500000}\n")
	if err != nil || cfg.System.Spec.Audit.MaxRecords != 2500000 || cfg.System.Spec.Audit.MaxReadRecords != readaudit.DefaultMaxRecords {
		t.Fatalf("set = %+v, %v", cfg.System.Spec.Audit, err)
	}
	for _, bad := range []string{"{max_records: 999}", "{max_read_records: 100000001}", "{max_records: -5}"} {
		if _, err := load("  audit: " + bad + "\n"); err == nil || !strings.Contains(err.Error(), "audit:") {
			t.Errorf("audit %s = %v", bad, err)
		}
	}
}

func TestRoomsAreBounded(t *testing.T) {
	for _, bad := range []Rooms{{TailInterval: "soon"}, {TailInterval: "10ms"}, {CoalesceAbove: -1}, {MaxRunsPerPerson: 5000},
		{MaxMessagesPerPerson: -1}, {MaxMessagesPerProject: 100_001}} {
		if _, err := bad.Config(); err == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
	if c, err := (Rooms{}).Config(); err != nil || c.CoalesceAbove != 200 || c.PersonPostsPerMinute != 30 || c.ProjectPostsPerMinute != 120 {
		t.Fatalf("left out = %+v %v", c, err)
	}
	if c, err := (Rooms{MaxMessagesPerPerson: 300, MaxMessagesPerProject: 5000}).Config(); err != nil || c.PersonPostsPerMinute != 300 || c.ProjectPostsPerMinute != 5000 {
		t.Fatalf("raised = %+v %v", c, err)
	}
}

// The checkouts block reads as pkg/checkouts' limits, and is refused at
// load when a checkout could never fit in it.
func TestCheckoutsAreSettingsWithinBounds(t *testing.T) {
	l, err := (Checkouts{}).Limits()
	if err != nil || l != (checkouts.Limits{}) {
		t.Fatalf("left out = %+v %v", l, err)
	}
	l, err = (Checkouts{CacheBytes: 100 << 30, WorkspaceBytes: 20 << 30, Fills: 12, RepoBytes: 1 << 30, RepoFiles: 100_000, RunBytes: 4 << 30, RepoTimeout: "10m", RunTimeout: "15m"}).Limits()
	if err != nil || l.Fills != 12 || l.TenantBytes != 20<<30 || l.RepoTimeout != 10*time.Minute || l.RunTimeout != 15*time.Minute {
		t.Fatalf("raised = %+v %v", l, err)
	}
	for _, bad := range []Checkouts{{RepoTimeout: "soon"}, {RunTimeout: "-1m"}, {Fills: 100}, {WorkspaceBytes: 1 << 20}, {RepoBytes: 2 << 30}} {
		if _, err := bad.Limits(); err == nil || !strings.Contains(err.Error(), "checkouts:") {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	if err := (DataGuard{MaxConns: 2000}).check(); err == nil {
		t.Error("data_guard.max_conns 2000 was accepted")
	}
}

// The postgres store's pool is sized within bounds, its minimum at most its
// maximum.
func TestThePostgresPoolIsBounded(t *testing.T) {
	check := func(block string) error {
		path := filepath.Join(t.TempDir(), "humagen.yaml")
		writeFile(t, path, "api_version: humagen/v1\nkind: System\nmetadata: {name: humagen}\nspec:\n  stores:\n    kind: postgres\n    postgres: "+block+"\n")
		cfg, err := Load(path)
		if err != nil {
			return err
		}
		return cfg.Check(Kinds{})
	}
	for _, ok := range []string{
		"{url: {ref: env:U}}",
		"{url: {ref: env:U}, max_conns: 40}",
		"{url: {ref: env:U}, max_conns: 40, min_conns: 40}",
		"{url: {ref: env:U}, min_conns: 2}",
	} {
		if err := check(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"{url: {ref: env:U}, max_conns: -1}",
		"{url: {ref: env:U}, max_conns: 10001}",
		"{url: {ref: env:U}, min_conns: -1}",
		"{url: {ref: env:U}, max_conns: 4, min_conns: 5}",
	} {
		if err := check(bad); err == nil || !strings.Contains(err.Error(), "conns") {
			t.Errorf("%s was accepted: %v", bad, err)
		}
	}
}

// How far back a new leader catches schedules up is a duration from 0 to
// 24h, an hour when left out.
func TestScheduleCatchUpIsBounded(t *testing.T) {
	load := func(line string) (System, error) {
		path := filepath.Join(t.TempDir(), "humagen.yaml")
		writeFile(t, path, "api_version: humagen/v1\nkind: System\nmetadata: {name: humagen}\nspec:\n  execution: {"+line+"}\n")
		cfg, err := Load(path)
		if err != nil {
			return System{}, err
		}
		return cfg.System, cfg.Check(Kinds{})
	}
	for line, want := range map[string]time.Duration{"": time.Hour, "schedule_catch_up: 0s": 0, "schedule_catch_up: 30m": 30 * time.Minute, "schedule_catch_up: 24h": 24 * time.Hour} {
		sys, err := load(line)
		if err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		if got, err := sys.Spec.Execution.CatchUp(); err != nil || got != want {
			t.Errorf("%q reads as %s %v, want %s", line, got, err, want)
		}
	}
	for _, bad := range []string{"schedule_catch_up: -1m", "schedule_catch_up: 25h", "schedule_catch_up: soon"} {
		if _, err := load(bad); err == nil || !strings.Contains(err.Error(), "schedule_catch_up") {
			t.Errorf("%q was accepted: %v", bad, err)
		}
	}
}
