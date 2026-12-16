package spec

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/urmzd/humagen/pkg/toolprovider"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/evals"
	"github.com/urmzd/humagen/pkg/inbox"
	"github.com/urmzd/humagen/pkg/prompts"
	"github.com/urmzd/humagen/pkg/reposettings"
	"github.com/urmzd/humagen/pkg/settings"
)

// Platform is what one workspace offers. Metadata.Name is its tenant.
type Platform struct {
	Metadata Metadata     `json:"metadata"`
	Spec     PlatformSpec `json:"spec"`
}

// PlatformSpec is a Platform document's spec.
type PlatformSpec struct {
	Workspace     Workspace     `json:"workspace,omitzero"`
	Models        []Model       `json:"models,omitempty"`
	ModelPolicies []ModelPolicy `json:"model_policies,omitempty"`
	Tools         []Tool        `json:"tools,omitempty"`
	// Connectors are the systems the catalog lists (RFC 0005).
	Connectors []Connector `json:"connectors,omitempty"`
	Agents     []Agent     `json:"agents,omitempty"`
	Surfaces   Surfaces    `json:"surfaces,omitzero"`
	// Branding is the workspace's look and name in the console, over the
	// deployment's.
	Branding Branding `json:"branding,omitzero"`
}

// SessionAccess requires a session's creator or a named governor for reads.
type SessionAccess struct {
	// Admins lists exact, stable user subjects that may read by exception.
	Admins []string `json:"admins,omitempty"`
}

// Workspace is the workspace's settings and its project tree. A field left
// out is left to the console; a field set here is applied at every start.
type Workspace struct {
	// Prompts configures the stable platform and workspace instruction prefix.
	EvalLimits *evals.Limits   `json:"eval_limits,omitempty"`
	Prompts    *prompts.Config `json:"prompts,omitempty"`
	// Baseline is gone: workspace.agents.default replaces it. It is read
	// only so that a file still setting it is refused with where it went.
	Baseline    *string  `json:"baseline,omitempty"`
	History     *History `json:"history,omitempty"`
	TitleAgent  *string  `json:"title_agent,omitempty"`
	MemoryAgent *string  `json:"memory_agent,omitempty"`
	// TriageAgent labels each alert as it opens, as a suggestion only. Left
	// out, the console decides; empty, the rules label alerts alone.
	TriageAgent *string `json:"triage_agent,omitempty"`
	// Suggestions is whether workspace maintenance suggests, and which kinds
	// it leaves out (suggestions.go). Left out, the console decides.
	Suggestions *Suggestions `json:"suggestions,omitempty"`
	// Housekeeping is the daily ceiling on the model work the platform does
	// on its own (housekeeping.go). Left out, 2,000 runs and $5 a day.
	Housekeeping *Housekeeping `json:"housekeeping,omitempty"`
	// Limits is how much the workspace holds: people, projects, members,
	// agents in projects, corpora, knowledge sources, alerts and background
	// tasks and sessions (limits.go). Left out, each is its default.
	Limits *Limits `json:"limits,omitempty"`
	// RetentionPolicy is workspace.retention: when sessions nobody touched
	// are archived or deleted, and how long a session's runs stay in the run
	// index (retention.go). Left out, everything is kept.
	RetentionPolicy *Retention `json:"retention,omitempty"`
	// Router is the model that asks the workspace's agents whether to take
	// a message that names none, and reads follow-ups. Set here, it is
	// applied at every start, as title_agent is. Left out, it is the
	// console's, which starts off.
	Router *Router `json:"router,omitempty"`
	// Instructions are the workspace's own, the root project's: sent first
	// to every agent answering anywhere in it. Set here, the console cannot
	// change them.
	Instructions *string `json:"instructions,omitempty"`
	// Agents are the workspace's own, the root project's: which agents are
	// available everywhere, and the workspace default, which answers a
	// message that tags no agent. Set here, the console cannot change them.
	Agents *Agents `json:"agents,omitempty"`
	// Members are who holds a role in the workspace itself, the root
	// project. Set here, the console cannot change them. Left out, everyone
	// is a member, and projects:govern owns it.
	Members []Member `json:"members,omitempty"`
	// ProjectKinds are the workspace's own kinds, each a name over team or
	// account. Set here, the console cannot change them.
	ProjectKinds []ProjectKind `json:"project_kinds,omitempty"`
	// Projects are merged into the tree at every start, parents first.
	Projects []Project `json:"projects,omitempty"`
	// Channels are the workspace's own, the root project's, besides
	// general, which every project has.
	Channels []Channel `json:"channels,omitempty"`
	// Experts are who answers for some topics anywhere in the workspace,
	// unless a project nearer names someone for the topic. Set here, even
	// as [], the console cannot change them.
	Experts []Expert `json:"experts,omitempty"`
	// AgentPosts is what becomes of what an agent scheduled in the
	// workspace itself posts: publish, or review (the default) by its
	// owners. Set here, the console cannot change it.
	AgentPosts *string `json:"agent_posts,omitempty"`
	// Knowledge is the knowledge sources every run in the workspace is
	// grounded in, besides its agent's own. Set here, even as [], the
	// console cannot change them.
	Knowledge []string `json:"knowledge,omitempty"`
	// Skills are named instructions a message posted anywhere in the
	// workspace can tell an agent to use, $<name>, unless a project nearer
	// declares one of the same name. Set here, even as [], the console
	// cannot change them.
	Skills []Skill `json:"skills,omitempty"`
	// MentionKinds are the kinds of @<kind>:<name> the workspace has
	// besides the built-in sme (experts) and skill (skills), each resolving
	// its items to experts, skills, the people holding a role, or a person.
	// Only the file declares them.
	MentionKinds []MentionKind `json:"mention_kinds,omitempty"`
	// PersonCredentials is what people may give for the tools that take
	// their own credential.
	PersonCredentials *PersonCredentials `json:"person_credentials,omitempty"`
	// SessionAccess limits application reads of sessions in this workspace.
	SessionAccess *SessionAccess `json:"session_access,omitempty"`
	// ReleaseNotes posts what each release of humagen brings in the
	// workspace's own inbox, from humagen: the breaking changes and features
	// the changelog lists for the release this process runs, once a
	// release. Off by default.
	ReleaseNotes bool `json:"release_notes,omitempty"`
	// InboxRetention is how long the workspace's inbox keeps what was
	// settled for everyone, resolved, dismissed or withdrawn, before it is
	// dropped: whole days, such as "90d", or a Go duration, such as
	// "2160h". At least 7 days. Left out, 90 days.
	InboxRetention string `json:"inbox_retention,omitempty"`
	// Run is the workspace's level of the run settings: ceilings every run
	// is held to, and preferences a project or a person may override
	// (docs/reference/spec.md#run-settings). Left out, it narrows nothing
	// and lets no person's own tool server into a run.
	Run *WorkspaceRun `json:"run,omitempty"`
}

// WorkspaceRun is the workspace's level of the run settings, and the one
// grant only the workspace makes.
type WorkspaceRun struct {
	settings.Layer
	// PersonalAccounts lets a run filed in a person's own Personal project,
	// acting for that person, use the accounts that person connected, as if
	// the project listed their IDs in ceilings.credentials. With primary
	// sign-in only, and never another person's account, a shared project,
	// or a run acting for anyone else. Each level's credentials still
	// narrow it. Off by default.
	PersonalAccounts bool `json:"personal_accounts,omitempty"`
}

// Limit is the workspace's limits, each one the file leaves out at its
// default.
func (w Workspace) Limit() Limits {
	if w.Limits == nil {
		return DefaultLimits()
	}
	return w.Limits.Resolved()
}

// Retention is how long the workspace's inbox keeps what was settled
// (InboxRetention), 90 days when the file leaves it out. A document that
// passed its check never sets one it cannot read.
func (w Workspace) Retention() time.Duration {
	d, err := ParseRetention(w.InboxRetention)
	if err != nil {
		return inbox.DefaultRetention
	}
	return d
}

// ParseRetention reads an inbox retention: whole days written like "90d", or
// a Go duration like "2160h". Empty is inbox.DefaultRetention, and less than
// inbox.MinRetention is refused.
func ParseRetention(s string) (time.Duration, error) {
	if s == "" {
		return inbox.DefaultRetention, nil
	}
	bad := fmt.Errorf("%q is whole days, like 90d, or a duration, like 2160h, of at most 100 years", s)
	var d time.Duration
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil || n < 1 || n > maxRetentionDays || days[0] < '0' || days[0] > '9' {
			return 0, bad
		}
		d = time.Duration(n) * 24 * time.Hour
	} else {
		var err error
		if d, err = time.ParseDuration(s); err != nil || d > maxRetentionDays*24*time.Hour {
			return 0, bad
		}
	}
	if d < inbox.MinRetention {
		return 0, fmt.Errorf("%q is less than the least retention, 7d", s)
	}
	return d, nil
}

// maxRetentionDays bounds a retention, 100 years, so it fits a duration.
const maxRetentionDays = 100 * 365

// PersonCredentials is what a workspace's people may give for a
// person-scoped tool. A reference is always theirs to give, from where the
// operator allows (System person_refs). Values are off by default.
type PersonCredentials struct {
	// Values lets a person store the credential itself with humagen, kept as a
	// client's secret is. Off, they may only give a reference to where it
	// is kept, and nothing of theirs is stored but that name.
	Values bool `json:"values,omitempty"`
}

// Member is one entry of a project's members: who, "*" for everyone,
// "role:<name>" for the holders of a policy role, or a subject; and the role
// it grants, viewer, member or owner.
type Member struct {
	Who  string `json:"who"`
	Role string `json:"role"`
}

// ProjectKind is a workspace's own kind: a name, what people see, and the
// built-in kind it behaves as, team or account.
type ProjectKind struct {
	Name  string `json:"name"`
	Title string `json:"title,omitempty"`
	Like  string `json:"like"`
}

// Agents is what a project turns on: which agents are available there and
// below, and which answers a message that tags none (docs/architecture/projects.md).
type Agents struct {
	// Enable is platform agents available here and below: agents in this
	// file or the platform's own. "*" alone is every platform agent. It
	// adds to what the projects above enable.
	Enable []string `json:"enable,omitempty"`
	// Allow, when set, is the only agents that may run here and below. A
	// project below can only narrow it. Left out, it narrows nothing.
	Allow []string `json:"allow,omitempty"`
	// Default answers a message that tags no agent, here and below: an
	// agent available here, or "*" to let every agent decide. Left out, it inherits.
	Default string `json:"default,omitempty"`
}

// Router is the workspace's router: off, or on a provider the deployment
// declares or the workspace set up, and one of its models. Its key is the
// provider's, never set here.
type Router struct {
	Enabled  bool   `json:"enabled,omitempty"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
}

// History is how much of a conversation the next turn sees.
type History struct {
	Mode  string `json:"mode,omitempty"`
	Limit int    `json:"limit,omitempty"`
}

// Project is one project in the workspace's tree. A field set here is the
// file's, and the console cannot change it; a field left out is the
// console's.
type Project struct {
	// Name is the project's identity and never changes: letters, digits,
	// spaces, dashes and underscores, unique ignoring case.
	Name string `json:"name"`
	// Title is what people see. Empty shows the name.
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	// Kind is company, team or account. Left out, a new project is a team.
	Kind string `json:"kind,omitempty"`
	// Parent is another project in this file. Left out, a new project sits
	// at the top, under the workspace.
	Parent string `json:"parent,omitempty"`
	// Account is what an account project records about its customer.
	Account *Account `json:"account,omitempty"`
	// Instructions are sent to every agent answering here and below.
	Instructions string `json:"instructions,omitempty"`
	// Members are who holds a role here. Left out, they are the console's:
	// a new project has everyone as a member (a viewer of an account) and
	// projects:govern as its owner. Until reads are confined to members,
	// they hold an entry for everyone ("*") of at least viewer.
	Members []Member `json:"members,omitempty"`
	// Agents is what the project turns on. Set here, the console cannot
	// change them.
	Agents *Agents `json:"agents,omitempty"`
	// Channels are the project's, besides general.
	Channels []Channel `json:"channels,omitempty"`
	// Experts are who answers for some topics here and below. Set here,
	// even as [], the console cannot change them.
	Experts []Expert `json:"experts,omitempty"`
	// Knowledge is the knowledge sources every run filed here and below is
	// grounded in, besides its agent's own. Set here, even as [], the
	// console cannot change them.
	Knowledge []string `json:"knowledge,omitempty"`
	// Skills are named instructions a message posted here and below can
	// tell an agent to use, $<name>. Set here, even as [], the console
	// cannot change them.
	Skills []Skill `json:"skills,omitempty"`
	// AgentPosts is what becomes of what an agent scheduled here posts:
	// publish, or review by the project's owners. Left out, it is the
	// console's, and a new project takes its kind's default.
	AgentPosts string `json:"agent_posts,omitempty"`
	// Run is the project's level of the run settings, for every run filed
	// here and below: ceilings that tighten the levels above, and
	// preferences that override theirs. It is the file's alone: the
	// console cannot change it.
	Run *settings.Layer `json:"run,omitempty"`
	// Schedules are agents scheduled here, filed in the project. They are
	// the file's: the console cannot change or delete them, only pause,
	// resume and run them.
	Schedules []Schedule `json:"schedules,omitempty"`
}

// Schedule is an agent scheduled in a project: a recap is one that posts
// its answer to the project.
type Schedule struct {
	// Name is letters, digits, dashes and underscores, unique across the
	// deployment, since every run it raises carries it.
	Name string `json:"name"`
	// Cron is a 5-field cron expression, in UTC.
	Cron  string `json:"cron"`
	Agent string `json:"agent"`
	// Text is what the agent is asked each time.
	Text string `json:"text"`
	// Description says what the schedule is for. The agent is not shown it.
	Description string `json:"description,omitempty"`
	// Deliver is where each answer goes: project, posted in the project
	// (or held for its owners, as agent_posts says). Left out, it stays on
	// the run.
	Deliver string `json:"deliver,omitempty"`
}

// Channel is one place in a project where threads live. Its title, purpose
// and default are the file's; general may be declared to set them.
type Channel struct {
	// Name is lower case letters, digits and dashes, at most 40, and never
	// changes.
	Name  string `json:"name"`
	Title string `json:"title,omitempty"`
	// Purpose is sent to every agent answering in the channel.
	Purpose string `json:"purpose,omitempty"`
	// Default answers untagged messages in the channel: an agent, or auto.
	// Left out, the project's default answers.
	Default string `json:"default,omitempty"`
	// Slack binds the channel to a Slack channel of a Slack client: a Slack
	// thread there is a shared thread here. The client is named by its id
	// and need not exist yet; until it does the binding binds nothing.
	Slack *ChannelSlack `json:"slack,omitempty"`
	// Members restricts the channel to the project's readers it names, by
	// subject or role:<name>. Left out, the channel inherits the project's
	// audience; [] closes it to everyone but projects:govern. null is
	// refused, so a list written wrong never opens a channel.
	Members ChannelMembers `json:"members,omitzero"`
}

// ChannelMembers is a channel's members as the file declares them: Set
// when the file writes the field at all.
type ChannelMembers struct {
	Set  bool
	List []string
}

// UnmarshalJSON reads a list, and refuses null.
func (m *ChannelMembers) UnmarshalJSON(raw []byte) error {
	if string(raw) == "null" {
		return fmt.Errorf("members: null is not a list: leave members out for the project's audience, or write [] to close the channel")
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err != nil {
		return fmt.Errorf("members: a list of subjects and role:<name> entries: %w", err)
	}
	if list == nil {
		list = []string{}
	}
	m.Set, m.List = true, list
	return nil
}

// MarshalJSON writes the list the file declared.
func (m ChannelMembers) MarshalJSON() ([]byte, error) {
	if !m.Set {
		return []byte("null"), nil
	}
	return json.Marshal(m.List)
}

// IsZero reports a channel whose members the file leaves out.
func (m ChannelMembers) IsZero() bool { return !m.Set }

// Ptr is the members as a channel record keeps them: nil to inherit.
func (m ChannelMembers) Ptr() *[]string {
	if !m.Set {
		return nil
	}
	list := append([]string{}, m.List...)
	return &list
}

// ChannelSlack is the Slack channel a channel is bound to.
type ChannelSlack struct {
	Client  string `json:"client"`
	Channel string `json:"channel"`
}

// Expert is who answers for some topics: a person by subject, or
// role:<name>.
type Expert struct {
	Who    string   `json:"who"`
	Topics []string `json:"topics"`
}

// Skill is named instructions an agent can be told to use: a SKILL.md's
// name and description, what it takes after its name, and its body.
type Skill struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	ArgumentHint string `json:"argument_hint,omitempty"`
	Instructions string `json:"instructions"`
}

// MentionKind is a kind of @<kind>:<name>: its name, what the console calls
// it, and what its items resolve to: experts, skills, role or people.
type MentionKind struct {
	Kind     string `json:"kind"`
	Title    string `json:"title"`
	Resolves string `json:"resolves"`
}

// Account is an account project's customer.
type Account struct {
	Customer   string `json:"customer,omitempty"`
	ExternalID string `json:"external_id,omitempty"`
	// URL is an https link, such as the customer's record in a CRM.
	URL string `json:"url,omitempty"`
}

// Project kinds.
const (
	ProjectCompany = "company"
	ProjectTeam    = "team"
	ProjectAccount = "account"
)

// RootParent is how a project names the workspace as its parent, the same
// as leaving parent out.
const RootParent = "~"

// ParentOf is the project a declared project sits under: "" is the
// workspace.
func ParentOf(p Project) string {
	if p.Parent == RootParent {
		return ""
	}
	return p.Parent
}

// Member roles.
const (
	RoleViewer = "viewer"
	RoleMember = "member"
	RoleOwner  = "owner"
)

// KindOf is a declared project's kind, with its default.
func KindOf(p Project) string {
	if p.Kind == "" {
		return ProjectTeam
	}
	return p.Kind
}

// Model is a model provider agents name as their provider: a slot
// (anthropic, openai, google, groq, fireworks) with its name. A local server that
// speaks the OpenAI API is openai with its base_url.
// groq is openai with Groq's base URL and GROQ_API_KEY filled in.
type Model struct {
	Slot
	ModelShared
}

// ModelShared is what every model kind has.
type ModelShared struct {
	Name string `json:"name"`
}

func (m *Model) UnmarshalJSON(b []byte) error { return unmarshalSlot(b, &m.Slot, &m.ModelShared) }
func (m Model) MarshalJSON() ([]byte, error)  { return marshalSlot(m.Slot, m.ModelShared) }

// ModelBlock is the built-in model kinds' block.
type ModelBlock struct {
	BaseURL string `json:"base_url,omitempty"`
	Key     *Ref   `json:"key,omitempty"`
	// Vertex sends google's calls to Vertex AI in a project and location,
	// with Application Default Credentials when no key is given.
	Vertex *Vertex `json:"vertex,omitempty"`
	// MaxOutputTokens caps the output tokens of one model call, for every
	// model the block serves. It is at least 1, and a model whose own limit
	// is lower is sent that limit. Left out, Anthropic is sent the model's
	// own limit, since it takes a cap on every request, and the other kinds
	// are sent none.
	MaxOutputTokens *int `json:"max_output_tokens,omitempty"`
	// NativeTools are the tools the block's provider may run itself for
	// an agent granted the tool of the same name, such as web_search
	// (NativeToolNames). Each runs only on a model whose catalog entry
	// lists it. Left out, none: every tool runs in Humagen.
	NativeTools []string `json:"native_tools,omitempty"`
	// WorkloadIdentity authenticates kind anthropic, fireworks or openai with workload
	// identity federation in place of a key: the process proves who it is
	// with an identity token, and the provider's SDK exchanges it for a
	// short-lived access token. Left out, the block needs a key.
	WorkloadIdentity *WorkloadIdentity `json:"workload_identity,omitempty"`
}

// NativeWebSearch is the native tool that searches the web inside the
// provider's own call, in place of Humagen's web_search tool.
const NativeWebSearch = "web_search"

// NativeToolNames lists the native tools a model block may allow.
func NativeToolNames() []string { return []string{NativeWebSearch} }

// CheckNativeTools refuses a list of native tools that names one Humagen
// cannot run, or names one twice.
func CheckNativeTools(list []string) error {
	seen := map[string]bool{}
	for _, name := range list {
		switch {
		case !slices.Contains(NativeToolNames(), name):
			return fmt.Errorf("native_tools: %q is not one of %s", name, strings.Join(NativeToolNames(), ", "))
		case seen[name]:
			return fmt.Errorf("native_tools: %q is named twice", name)
		}
		seen[name] = true
	}
	return nil
}

// The identity token sources a workload_identity block names.
const (
	// WorkloadSourceGCP is the Google metadata server's ID token for the
	// process's service account, such as a GKE pod's with Workload
	// Identity.
	WorkloadSourceGCP = "gcp"
	// WorkloadSourceFile is a JWT read from a file on every exchange, such
	// as a projected Kubernetes service account token.
	WorkloadSourceFile = "file"
)

// The audience a gcp source asks for when the block names none: the
// provider's own API address, as its workload identity guide registers it.
const (
	AnthropicAudience = "https://api.anthropic.com"
	OpenAIAudience    = "https://api.openai.com/v1"
)

// WorkloadIdentity is where a model's identity token comes from and who the
// provider maps it to. The IDs are the ones the provider's console shows:
// Anthropic's federation rule, organization, service account and workspace,
// OpenAI's identity provider and service account, or a Fireworks binding.
type WorkloadIdentity struct {
	// Source is gcp or file. Required.
	Source string `json:"source"`
	// Audience is the aud a gcp source asks the metadata server for. Left
	// out: AudienceDefault(kind). A file's token carries its
	// own.
	Audience string `json:"audience,omitempty"`
	// TokenFile is the absolute path a file source reads. Required for
	// file.
	TokenFile string `json:"token_file,omitempty"`
	// FederationRule ("fdrl_...") and Organization (a UUID) are required
	// for anthropic.
	FederationRule string `json:"federation_rule,omitempty"`
	Organization   string `json:"organization,omitempty"`
	// ServiceAccount is the provider's service account: optional for
	// anthropic ("svac_..."), required for openai.
	ServiceAccount string `json:"service_account,omitempty"`
	// Workspace is an Anthropic workspace ("wrkspc_..." or "default").
	// Left out, the federation rule decides.
	Workspace string `json:"workspace,omitempty"`
	// IdentityProvider names an OpenAI identity provider or Fireworks binding.
	IdentityProvider string `json:"identity_provider,omitempty"`
}

// AudienceFor is the audience a gcp source asks for on behalf of kind.
func (w WorkloadIdentity) AudienceFor(kind string) string {
	if w.Audience != "" {
		return w.Audience
	}
	return AudienceDefault(kind)
}

// AudienceDefault is the audience a gcp source asks for on behalf of kind
// when the block names none.
func AudienceDefault(kind string) string {
	if kind == "openai" {
		return OpenAIAudience
	}
	if kind == "fireworks" {
		return "https://api.fireworks.ai"
	}
	return AnthropicAudience
}

var fireworksBinding = regexp.MustCompile(`^accounts/[a-zA-Z0-9_-]+/workloadIdentityBindings/[a-zA-Z0-9_-]+$`)

// uuidPattern is a UUID in its canonical form, as an Anthropic organization
// ID is written.
var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func (w WorkloadIdentity) check(kind string, b ModelBlock) error {
	switch {
	case kind != "anthropic" && kind != "openai" && kind != "fireworks":
		return fmt.Errorf("workload_identity is for kind anthropic, fireworks or openai")
	case b.Key.Set():
		return fmt.Errorf("set key or workload_identity, not both")
	case b.BaseURL != "":
		return fmt.Errorf("workload_identity sends its token only to the provider's own address; leave base_url out")
	}
	switch w.Source {
	case WorkloadSourceGCP:
		if w.TokenFile != "" {
			return fmt.Errorf("workload_identity: token_file is for source file")
		}
		if w.Audience != "" {
			if u, err := url.Parse(w.Audience); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
				return fmt.Errorf("workload_identity: audience is an https URL, such as %s", AudienceDefault(kind))
			}
		}
	case WorkloadSourceFile:
		if !filepath.IsAbs(w.TokenFile) {
			return fmt.Errorf("workload_identity: source file needs token_file, an absolute path")
		}
		if w.Audience != "" {
			return fmt.Errorf("workload_identity: audience is for source gcp; a file's token carries its own")
		}
	default:
		return fmt.Errorf("workload_identity: source is gcp or file")
	}
	if kind == "fireworks" {
		if !fireworksBinding.MatchString(w.IdentityProvider) || w.ServiceAccount != "" || w.FederationRule != "" || w.Organization != "" || w.Workspace != "" {
			return fmt.Errorf("workload_identity: fireworks requires only identity_provider accounts/<account>/workloadIdentityBindings/<binding> alongside the token source")
		}
		return nil
	}
	if kind == "anthropic" {
		switch {
		case w.IdentityProvider != "":
			return fmt.Errorf("workload_identity: identity_provider is for kind openai")
		case !strings.HasPrefix(w.FederationRule, "fdrl_") || w.Organization == "":
			return fmt.Errorf("workload_identity: anthropic needs federation_rule (fdrl_...) and organization")
		case !uuidPattern.MatchString(w.Organization):
			return fmt.Errorf("workload_identity: organization is the Anthropic organization's UUID")
		case w.ServiceAccount != "" && !strings.HasPrefix(w.ServiceAccount, "svac_"):
			return fmt.Errorf("workload_identity: an anthropic service_account starts with svac_")
		case w.Workspace != "" && w.Workspace != "default" && !strings.HasPrefix(w.Workspace, "wrkspc_"):
			return fmt.Errorf("workload_identity: an anthropic workspace is wrkspc_... or default")
		}
		return nil
	}
	switch {
	case w.FederationRule != "" || w.Organization != "" || w.Workspace != "":
		return fmt.Errorf("workload_identity: federation_rule, organization and workspace are for kind anthropic")
	case w.IdentityProvider == "" || w.ServiceAccount == "":
		return fmt.Errorf("workload_identity: openai needs identity_provider and service_account")
	}
	return nil
}

// Vertex is where google's calls go on Vertex AI.
type Vertex struct {
	Project  string `json:"project"`
	Location string `json:"location"`
}

// ModelPolicy is a named, ordered list of models and when a call moves on.
type ModelPolicy struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Models      []wire.ModelRef `json:"models"`
	FallbackOn  []string        `json:"fallback_on,omitempty"`
}

// Tool is a tool provider agents reach with an "mcp:<name>" grant: a slot
// (mcp) with its name.
type Tool struct {
	Slot
	ToolShared
}

// ToolShared is what every tool kind has.
type ToolShared struct {
	Name string `json:"name"`
}

func (t *Tool) UnmarshalJSON(b []byte) error { return unmarshalSlot(b, &t.Slot, &t.ToolShared) }
func (t Tool) MarshalJSON() ([]byte, error)  { return marshalSlot(t.Slot, t.ToolShared) }

// Connector is one system the catalog lists, and agents query in place.
type Connector struct {
	Slot
	ConnectorShared
}

// ConnectorShared is what every connector kind has.
type ConnectorShared struct {
	Name string `json:"name"`
	// Owner is the person whose credential the connector uses. They see
	// its catalog entries and may query it.
	Owner string `json:"owner"`
	// Project is whose members see its entries once the owner publishes
	// them. Left out, the workspace.
	Project string `json:"project,omitempty"`
	// Refresh is how often it is crawled, such as 24h (the default). At
	// least 1h.
	Refresh string `json:"refresh,omitempty"`
}

func (c *Connector) UnmarshalJSON(b []byte) error {
	return unmarshalSlot(b, &c.Slot, &c.ConnectorShared)
}
func (c Connector) MarshalJSON() ([]byte, error) { return marshalSlot(c.Slot, c.ConnectorShared) }

// BigQueryConnector is the bigquery connector kind's block. Every query is
// a single SELECT, dry-run first, and refused when it would read more than
// max_bytes_billed.
type BigQueryConnector struct {
	// Project is the project listed and billed for queries.
	Project string `json:"project"`
	// Datasets limits the catalog and every query to these. Left out,
	// every dataset the credential lists.
	Datasets []string `json:"datasets,omitempty"`
	Location string   `json:"location,omitempty"`
	// Credential is a service account key in JSON. Left out, Application
	// Default Credentials: the VM's service account on GCE.
	Credential *Ref `json:"credential,omitempty"`
	// MaxBytesBilled caps one query; 1 GiB when left out.
	MaxBytesBilled int64 `json:"max_bytes_billed,omitempty"`
	// MaxRows caps one answer's rows; 200 when left out, at most 10000.
	MaxRows int `json:"max_rows,omitempty"`
	// Timeout bounds one query, such as 60s (the default), at most 10m.
	Timeout string `json:"timeout,omitempty"`
}

// SnowflakeConnector is the Snowflake SQL API connector block.
type SnowflakeConnector struct {
	Account    string `json:"account"`
	Database   string `json:"database"`
	Warehouse  string `json:"warehouse"`
	Role       string `json:"role"`
	Credential *Ref   `json:"credential"`
	MaxRows    int    `json:"max_rows,omitempty"`
	Timeout    string `json:"timeout,omitempty"`
}

// StorageConnector scopes GCS or S3 metadata to a bucket and prefix.
type StorageConnector struct {
	Bucket     string `json:"bucket"`
	Prefix     string `json:"prefix,omitempty"`
	Region     string `json:"region,omitempty"`
	Credential *Ref   `json:"credential"`
}

// MinRefresh is the shortest crawl cadence a connector may ask for.
const MinRefresh = time.Hour

// MCP is the mcp tool kind's block.
type MCP struct {
	Transport string   `json:"transport"`
	Endpoint  string   `json:"endpoint"`
	Args      []string `json:"args,omitempty"`
	// CredentialScope is whose credential the server is reached with:
	// shared, the default, is Credential for every run; person is the
	// credential of the person a run acts for, which each person gives
	// themselves, and nothing for a person who has given none. A
	// person-scoped tool names no Credential, so there is none to fall
	// back to.
	CredentialScope string `json:"credential_scope,omitempty"`
	Credential      *Ref   `json:"credential,omitempty"`
	// CredentialAs is the variable (stdio) or header (http) the credential
	// is sent as. Empty on http is a bearer token. A person-scoped stdio
	// tool needs it.
	CredentialAs string `json:"credential_as,omitempty"`
	// Accept pins the tools taken from the server by schema hash. A tool
	// left out, or changed, stays pending.
	Accept []AcceptTool `json:"accept,omitempty"`
}

// Credential scopes.
const (
	ScopeShared = "shared"
	ScopePerson = "person"
)

// AcceptTool is one pinned tool.
type AcceptTool struct {
	Name       string `json:"name"`
	SchemaHash string `json:"schema_hash"`
	Class      string `json:"class,omitempty"`
	// Description and InputSchema are the tool's whole form as the server
	// offers it. A person-scoped tool's server is not reached at start, as
	// there is no credential to reach it with, so the tool is accepted in
	// this form, which SchemaHash must be the hash of. A shared tool takes
	// its form from the server and leaves these out.
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema,omitempty"`
}

// Agent is one agent, from a file or written inline in the agent JSON orchestration
// reads (docs/agents.md).
type Agent struct {
	// File is a spec as JSON or YAML, or the Humagen SDK's own format when it ends in
	// .agent.md.
	File string          `json:"file,omitempty"`
	Spec *wire.AgentSpec `json:"spec,omitempty"`
	// Policy is what an .agent.md file is read with. Left out, it grants
	// nothing beyond the file. Only an .agent.md file takes one.
	Policy *wire.DefinitionPolicy `json:"policy,omitempty"`
	// Project is where the agent lives: a project in this file. It is
	// available there and below, and nowhere else. Left out, it is a
	// platform agent, available wherever it is enabled.
	Project string `json:"project,omitempty"`
	// retired are notes for the fields its spec held that are no longer
	// read (wire.DropRetiredAgentFields).
	retired []string
}

// UnmarshalJSON reads an agent entry as strictly as the rest of the file,
// except that its spec loads without the fields it no longer reads, each
// noted.
func (a *Agent) UnmarshalJSON(b []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		return err
	}
	var notes []string
	if spec, ok := fields["spec"]; ok {
		kept, dropped, err := wire.DropRetiredAgentFields(spec)
		if err != nil {
			return err
		}
		fields["spec"], notes = kept, dropped
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	type plain Agent
	var out plain
	if err := strictJSON(raw, &out); err != nil {
		return err
	}
	*a = Agent(out)
	a.retired = notes
	return nil
}

// Surfaces are where the workspace answers besides the console.
type Surfaces struct {
	Slack  *Slack  `json:"slack,omitempty"`
	GitHub *GitHub `json:"github,omitempty"`
}

// Slack runs the Slack app, a client of the server over Socket Mode.
type Slack struct {
	Enabled   bool     `json:"enabled"`
	Team      string   `json:"team"`
	BotToken  *Ref     `json:"bot_token"`
	AppToken  *Ref     `json:"app_token"`
	Operators []string `json:"operators,omitempty"`
	// AppName is the app's name in Slack. Empty is the workspace's or the
	// deployment's display name.
	AppName string `json:"app_name,omitempty"`
	Command string `json:"command,omitempty"`
	// Description is the app's short description in Slack. Left out,
	// Humagen's.
	Description string `json:"description,omitempty"`
	// BackgroundColor is the app's background color in Slack, a hex color.
	// Left out, Humagen's.
	BackgroundColor Color `json:"background_color,omitempty"`
	// CommandDescription and CommandUsageHint are what Slack shows for the
	// slash command. Left out, Humagen's.
	CommandDescription string `json:"command_description,omitempty"`
	CommandUsageHint   string `json:"command_usage_hint,omitempty"`
	// CodeChannels lets a person move a conversation into a Slack code channel
	// of its own, with a button on the answer. Off unless set: it needs the
	// code channels feature and scopes in the app's manifest, which
	// `humagenctl slack manifest -f` writes only when this is on, so turning it
	// on means pushing the manifest and reinstalling the app.
	CodeChannels bool `json:"code_channels,omitempty"`
	// HumagenClient is how the app signs in to humagen's API: a machine client of
	// the identity provider, whose tokens it gets and renews with client
	// credentials. Sign-in other than dev needs it or HumagenToken.
	HumagenClient *ClientCredentials `json:"humagen_client,omitempty"`
	// HumagenToken is a bearer token the app calls humagen's API with, given to it
	// as HUMAGEN_TOKEN. It is not renewed, so it suits a token that does not
	// expire; an identity provider's access tokens do, so use HumagenClient.
	HumagenToken *Ref `json:"humagen_token,omitempty"`
	// LocalMachine gives the embedded Slack app an in-memory credential for
	// the loopback machine listener when the server uses OIDC.
	LocalMachine bool `json:"local_machine,omitempty"`
	// People maps a Slack user id in Team to the principal it is in this
	// workspace, by subject. The server keeps a client record for the app
	// with this map and tells the app which client it is, so the app acts
	// for these people, and for the people who linked their Slack account in
	// Team. It is optional: with none, the record is kept when Team is a
	// team id and the credential's subject is known, and the app acts for
	// linked people alone.
	People map[string]string `json:"people,omitempty"`
	// Machine is the subject the app's own credential signs in as, the only
	// credential that may act for People and linked people. Under tailscale
	// sign-in the server makes that credential and knows its subject, so it
	// is left empty. Under any other sign-in it is required with People, and
	// without People it is what lets the app act for linked people.
	Machine string `json:"machine,omitempty"`
}

// checkCopy checks what the app says about itself in Slack, against
// Slack's own limits for its manifest.
func (s *Slack) checkCopy() error {
	if s == nil {
		return nil
	}
	for _, f := range []struct {
		name  string
		v     string
		limit int
	}{{"description", s.Description, 140}, {"command_description", s.CommandDescription, 2000}, {"command_usage_hint", s.CommandUsageHint, 1000}} {
		if err := checkText(f.v, f.limit, false); err != nil {
			return fmt.Errorf("%s: %w", f.name, err)
		}
	}
	if err := checkColor(s.BackgroundColor); err != nil {
		return fmt.Errorf("background_color: %w", err)
	}
	return nil
}

// Bounds on who a Slack app acts for, the same as a client record's
// (pkg/clients). A team id is short enough that the client's id, made from
// it, is an id.
const (
	maxSlackPeople  = 500
	maxSlackSubject = 200
)

var (
	slackPerson = regexp.MustCompile(`^[UW][A-Z0-9]{2,31}$`)
	slackTeam   = regexp.MustCompile(`^[A-Z][A-Z0-9]{2,29}$`)
)

// SlackTeamID reports whether s is a Slack team id, such as T0123ABCD.
func SlackTeamID(s string) bool { return slackTeam.MatchString(s) }

// checkPeople checks who the app acts for: Slack user ids mapped to
// subjects, for a team whose id is one.
func (s *Slack) checkPeople() error {
	if s == nil {
		return nil
	}
	subject := func(v string) bool {
		return strings.TrimSpace(v) != "" && len(v) <= maxSlackSubject && !strings.ContainsFunc(v, unicode.IsControl)
	}
	if s.Machine != "" && !subject(s.Machine) {
		return fmt.Errorf("machine is a credential's subject of at most %d characters", maxSlackSubject)
	}
	if len(s.People) == 0 {
		return nil
	}
	if len(s.People) > maxSlackPeople {
		return fmt.Errorf("people maps at most %d Slack users", maxSlackPeople)
	}
	if !slackTeam.MatchString(s.Team) {
		return fmt.Errorf("people are mapped in a Slack team: team %q is not a team id, such as T0123ABCD", s.Team)
	}
	for user, who := range s.People {
		if !slackPerson.MatchString(user) {
			return fmt.Errorf("people: %q is not a Slack user id, such as U0123ABCD", user)
		}
		if !subject(who) {
			return fmt.Errorf("people: Slack user %s maps to a subject of 1 to %d characters", user, maxSlackSubject)
		}
	}
	return nil
}

// ClientCredentials is a machine client of an identity provider: where it
// gets a token, and its id and secret.
type ClientCredentials struct {
	TokenURL     string   `json:"token_url"`
	ClientID     string   `json:"client_id"`
	ClientSecret *Ref     `json:"client_secret"`
	Scopes       []string `json:"scopes,omitempty"`
	Audience     string   `json:"audience,omitempty"`
}

// UsesLocalMachine reports whether Humagen supplies the embedded app's credential.
func (s Slack) UsesLocalMachine(auth string) bool {
	return ProxiedSignIn(auth) || auth == "oidc" && s.LocalMachine
}

// CheckSignIn reports whether the app can call humagen's API under the sign-in
// kind auth, where empty is dev, the default, and whether the server can know
// which credential acts for People. Dev needs no credential. Under tailscale
// and iap, or oidc with local_machine enabled, the server mints the embedded
// app a new credential at every start. Other authenticated modes need
// humagen_client or humagen_token.
//
// The machine follows the credential. Under those the server made it and
// knows its subject, so a machine in the file is refused. Under every other
// kind the subject is the identity provider's to choose, so people need a
// machine written beside them.
func (s Slack) CheckSignIn(auth string) error {
	if s.LocalMachine && auth != "oidc" {
		return fmt.Errorf("local_machine requires oidc sign-in")
	}
	if s.UsesLocalMachine(auth) {
		if s.HumagenClient != nil || s.HumagenToken.Set() {
			return fmt.Errorf("under %s sign-in the server gives the Slack app it starts its own credential, and nothing could verify another; remove humagen_client and humagen_token", auth)
		}
		if s.Machine != "" {
			return fmt.Errorf("under %s sign-in the server makes the Slack app's credential and knows its subject, slack-app:<team>; remove machine", auth)
		}
		return nil
	}
	if auth != "" && auth != "dev" && s.HumagenClient == nil && !s.HumagenToken.Set() {
		return fmt.Errorf("under %s sign-in the Slack app needs a credential for humagen's API: humagen_client (client credentials) or humagen_token", auth)
	}
	if len(s.People) > 0 && s.Machine == "" {
		kind := auth
		if kind == "" {
			kind = "dev"
		}
		return fmt.Errorf("people need machine: under %s sign-in the server cannot know the subject the Slack app's credential signs in as, so write it", kind)
	}
	return nil
}

// GitHub is a GitHub App installation answering through signed webhooks.
type GitHub struct {
	Enabled       bool                      `json:"enabled"`
	Owners        []string                  `json:"owners"`
	App           string                    `json:"app,omitempty"`
	Installation  string                    `json:"installation,omitempty"`
	Token         *Ref                      `json:"token"`
	WebhookSecret *Ref                      `json:"webhook_secret"`
	ReadRepos     []string                  `json:"read_repositories,omitempty"`
	Checks        bool                      `json:"checks,omitempty"`
	Guides        bool                      `json:"guides,omitempty"`
	Mutations     bool                      `json:"mutations,omitempty"`
	RepoContext   *reposettings.RepoContext `json:"repo_context,omitempty"`
	// Login is the app's own login, such as "humagen[bot]". A comment that
	// mentions it and names no agent is answered by the client's default,
	// then by the default chain of the client's home. Left empty, only a
	// comment that names an agent, or an auto label, starts a run.
	Login string `json:"login,omitempty"`
}

var providerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// connectorName is pkg/catalog's rule for a connector's name.
var connectorName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

func (p Platform) check(kinds Kinds) error {
	if p.Spec.Workspace.EvalLimits != nil {
		if err := p.Spec.Workspace.EvalLimits.Validate(); err != nil {
			return err
		}
	}
	if p.Spec.Workspace.Prompts != nil {
		if err := p.Spec.Workspace.Prompts.Validate(); err != nil {
			return err
		}
	}
	where := fmt.Sprintf("platform %q", p.Metadata.Name)
	if !identifier.MatchString(p.Metadata.Name) {
		return fmt.Errorf("%s: metadata.name is the tenant: lowercase letters, digits and dashes", where)
	}
	sp := p.Spec
	if access := sp.Workspace.SessionAccess; access != nil {
		seen := map[string]bool{}
		for _, subject := range access.Admins {
			if subject == "" || subject != strings.TrimSpace(subject) || subject == "*" || seen[subject] {
				return fmt.Errorf("%s: workspace.session_access.admins needs unique, exact user subjects", where)
			}
			seen[subject] = true
		}
	}
	if h := sp.Workspace.History; h != nil && h.Mode != "" && h.Mode != "recent" && h.Mode != "none" {
		return fmt.Errorf("%s: workspace.history.mode is recent or none", where)
	}
	if r := sp.Workspace.Router; r != nil && r.Enabled {
		switch {
		case strings.TrimSpace(r.Provider) == "" || strings.TrimSpace(r.Model) == "":
			return fmt.Errorf("%s: workspace.router needs a provider and a model when it is enabled", where)
		case r.Provider == "policy":
			return fmt.Errorf("%s: workspace.router runs on one model, not a model policy", where)
		}
	}
	if _, err := ParseRetention(sp.Workspace.InboxRetention); err != nil {
		return fmt.Errorf("%s: workspace.inbox_retention: %w", where, err)
	}
	if s := sp.Workspace.Suggestions; s != nil {
		if err := CheckSuggestionKinds(s.Off); err != nil {
			return fmt.Errorf("%s: workspace.suggestions.%w", where, err)
		}
	}
	if h := sp.Workspace.Housekeeping; h != nil {
		if err := h.check(); err != nil {
			return fmt.Errorf("%s: workspace.housekeeping.%w", where, err)
		}
	}
	if l := sp.Workspace.Limits; l != nil {
		if err := l.check(); err != nil {
			return fmt.Errorf("%s: workspace.limits.%w", where, err)
		}
	}
	if r := sp.Workspace.RetentionPolicy; r != nil {
		if err := r.check(); err != nil {
			return fmt.Errorf("%s: workspace.retention.%w", where, err)
		}
	}
	if err := checkProjects(sp.Workspace); err != nil {
		return fmt.Errorf("%s: %w", where, err)
	}
	if err := checkAgents(sp); err != nil {
		return fmt.Errorf("%s: %w", where, err)
	}
	if err := checkSchedules(sp); err != nil {
		return fmt.Errorf("%s: %w", where, err)
	}
	if err := sp.Branding.check(false); err != nil {
		return fmt.Errorf("%s: %w", where, err)
	}
	if err := sp.Surfaces.Slack.checkCopy(); err != nil {
		return fmt.Errorf("%s: surfaces.slack.%w", where, err)
	}
	seen := map[string]bool{}
	for i, m := range sp.Models {
		if !providerName.MatchString(m.Name) || seen["m/"+m.Name] {
			return fmt.Errorf("%s: models[%d]: a unique name of letters, digits, dots, dashes and underscores", where, i)
		}
		seen["m/"+m.Name] = true
		if m.Kind == "" {
			return fmt.Errorf("%s: models[%d] %q: kind is required", where, i, m.Name)
		}
		if err := kinds.check(SlotModels, m.Slot); err != nil {
			return fmt.Errorf("%s: models[%d] %q: %w", where, i, m.Name, err)
		}
		if blk, ok := builtinBlock(SlotModels, m.Kind); ok {
			_ = m.Decode(blk)
			if err := checkModel(m.Kind, *blk.(*ModelBlock)); err != nil {
				return fmt.Errorf("%s: models[%d] %q: %w", where, i, m.Name, err)
			}
		}
	}
	for i, t := range sp.Tools {
		if !providerName.MatchString(t.Name) || seen["t/"+t.Name] {
			return fmt.Errorf("%s: tools[%d]: a unique name of letters, digits, dots, dashes and underscores", where, i)
		}
		seen["t/"+t.Name] = true
		if t.Kind == "" {
			return fmt.Errorf("%s: tools[%d] %q: kind is required", where, i, t.Name)
		}
		if err := kinds.check(SlotTools, t.Slot); err != nil {
			return fmt.Errorf("%s: tools[%d] %q: %w", where, i, t.Name, err)
		}
		if t.Kind == "mcp" {
			var b MCP
			_ = t.Decode(&b)
			for _, a := range b.Accept {
				if a.Name == "" || a.SchemaHash == "" {
					return fmt.Errorf("%s: tools[%d] %q: every accepted tool needs a name and a schema_hash; pending tools are logged with theirs", where, i, t.Name)
				}
			}
			if err := checkScope(b); err != nil {
				return fmt.Errorf("%s: tools[%d] %q: %w", where, i, t.Name, err)
			}
		}
	}
	for i, c := range sp.Connectors {
		if !connectorName.MatchString(c.Name) || seen["c/"+c.Name] {
			return fmt.Errorf("%s: connectors[%d]: a unique name of lower case letters, digits and dashes", where, i)
		}
		seen["c/"+c.Name] = true
		if c.Kind == "" || c.Owner == "" {
			return fmt.Errorf("%s: connectors[%d] %q: kind and owner are required", where, i, c.Name)
		}
		if c.Refresh != "" {
			if d, err := time.ParseDuration(c.Refresh); err != nil || d < MinRefresh {
				return fmt.Errorf("%s: connectors[%d] %q: refresh is a duration of at least %s", where, i, c.Name, MinRefresh)
			}
		}
		if err := kinds.check(SlotConnectors, c.Slot); err != nil {
			return fmt.Errorf("%s: connectors[%d] %q: %w", where, i, c.Name, err)
		}
	}
	for i, a := range sp.Agents {
		if (a.File == "") == (a.Spec == nil) {
			return fmt.Errorf("%s: agents[%d]: file or spec, exactly one", where, i)
		}
		if a.Policy != nil && !strings.HasSuffix(a.File, wire.AgentFileSuffix) {
			return fmt.Errorf("%s: agents[%d]: policy goes with an %s file", where, i, wire.AgentFileSuffix)
		}
		if a.Policy != nil && len(a.Policy.Subscriptions) > 0 {
			return fmt.Errorf("%s: agents[%d].policy.subscriptions: the platform decides what wakes an agent", where, i)
		}
		if a.Policy != nil {
			if err := a.Policy.Validate(); err != nil {
				return fmt.Errorf("%s: agents[%d].policy: %w", where, i, err)
			}
		}
		if a.Spec != nil && slices.Contains(ReservedNames, wire.NormalizeName(a.Spec.Name)) {
			return fmt.Errorf("%s: agents[%d].spec.name: @%s is reserved: it is never an agent's name", where, i, wire.NormalizeName(a.Spec.Name))
		}
		// The rest of a spec is checked at start, against the deployment's
		// providers; its output schema stands on its own, so it is checked
		// here too, the approval agent's core with it.
		if a.Spec != nil {
			if err := a.Spec.ValidateOutput(); err != nil {
				return fmt.Errorf("%s: agents[%d].spec.output: %w", where, i, err)
			}
			if err := a.Spec.ValidateWorkflows(); err != nil {
				return fmt.Errorf("%s: agents[%d].spec.workflows: %w", where, i, err)
			}
		}
	}
	if s := sp.Surfaces.Slack; s != nil && s.Enabled {
		if s.Team == "" || !s.BotToken.Set() || !s.AppToken.Set() {
			return fmt.Errorf("%s: surfaces.slack: team, bot_token and app_token are required", where)
		}
		if s.Command != "" && !strings.HasPrefix(s.Command, "/") {
			return fmt.Errorf("%s: surfaces.slack.command starts with /", where)
		}
		if s.HumagenClient != nil && s.HumagenToken.Set() {
			return fmt.Errorf("%s: surfaces.slack: humagen_client or humagen_token, not both", where)
		}
		if err := s.checkPeople(); err != nil {
			return fmt.Errorf("%s: surfaces.slack: %w", where, err)
		}
		if c := s.HumagenClient; c != nil {
			u, err := url.Parse(c.TokenURL)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
				return fmt.Errorf("%s: surfaces.slack.humagen_client.token_url must be an http or https URL", where)
			}
			if c.ClientID == "" || !c.ClientSecret.Set() {
				return fmt.Errorf("%s: surfaces.slack.humagen_client: client_id and client_secret are required", where)
			}
		}
	}
	if g := sp.Surfaces.GitHub; g != nil {
		if err := g.RepoContext.Validate(); err != nil {
			return fmt.Errorf("%s: surfaces.github: %w", where, err)
		}
		if g.Enabled && (len(g.Owners) == 0 || !g.Token.Set() || !g.WebhookSecret.Set()) {
			return fmt.Errorf("%s: surfaces.github: owners, token and webhook_secret are required", where)
		}
	}
	return nil
}

// checkScope holds an mcp tool to its credential scope. A person-scoped one
// names no credential, so a person with none is never given the shared one,
// and declares each tool's whole form, since its server is not reached at
// start.
func checkScope(b MCP) error {
	switch b.CredentialScope {
	case "", ScopeShared:
		return nil
	case ScopePerson:
	default:
		return fmt.Errorf("credential_scope is shared or person")
	}
	if b.Credential.Set() {
		return fmt.Errorf("a person-scoped tool takes each person's own credential, so it names no credential")
	}
	if b.Transport == "stdio" && b.CredentialAs == "" {
		return fmt.Errorf("a person-scoped stdio tool needs credential_as, the variable each person's credential is sent in")
	}
	for j, a := range b.Accept {
		full, err := toolprovider.NewTool(a.Name, a.Description, a.InputSchema)
		if err != nil {
			return fmt.Errorf("accept[%d] %q: input_schema: %w", j, a.Name, err)
		}
		if full.SchemaHash != a.SchemaHash {
			return fmt.Errorf("accept[%d] %q: a person-scoped tool is declared with the description and input_schema its server offers, "+
				"and schema_hash %s is not the hash of this input_schema (%s)", j, a.Name, a.SchemaHash, full.SchemaHash)
		}
	}
	return nil
}

// checkBaseURL refuses a base URL that is not http or https, or that
// carries credentials.
func checkBaseURL(base string) error {
	if base == "" {
		return nil
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("base_url must be an http or https URL")
	}
	if u.User != nil {
		return fmt.Errorf("base_url carries credentials; use key")
	}
	return nil
}

// FireworksBaseURL is the Fireworks inference API.
const FireworksBaseURL = "https://api.fireworks.ai/inference/v1"

// ModelDefaults fills in the hosted endpoint and credential reference.
func ModelDefaults(kind string, b ModelBlock) ModelBlock {
	if kind == "fireworks" && b.WorkloadIdentity == nil {
		b.BaseURL = FireworksBaseURL
		if !b.Key.Set() {
			b.Key = &Ref{Ref: "env:FIREWORKS_API_KEY"}
		}
		return b
	}
	if kind != "groq" {
		return b
	}
	if b.BaseURL == "" {
		b.BaseURL = GroqBaseURL
	}
	if !b.Key.Set() {
		b.Key = &Ref{Ref: GroqKey}
	}
	return b
}

func checkModel(kind string, b ModelBlock) error {
	if kind == "fireworks" && b.BaseURL != "" && b.BaseURL != FireworksBaseURL {
		return fmt.Errorf("fireworks uses its own inference endpoint")
	}
	if err := checkBaseURL(b.BaseURL); err != nil {
		return err
	}
	if b.MaxOutputTokens != nil && *b.MaxOutputTokens < 1 {
		return fmt.Errorf("max_output_tokens is at least 1; leave it out for the model's own limit")
	}
	if err := CheckNativeTools(b.NativeTools); err != nil {
		return err
	}
	// Every field is checked whatever else the block sets: a field this kind
	// does not read is an error, never ignored.
	b = ModelDefaults(kind, b)
	if b.Vertex != nil {
		switch {
		case kind != "google":
			return fmt.Errorf("vertex is for kind google")
		case b.Vertex.Project == "" || b.Vertex.Location == "":
			return fmt.Errorf("vertex needs project and location")
		}
	}
	if w := b.WorkloadIdentity; w != nil {
		return w.check(kind, b)
	}
	if b.Vertex == nil && b.BaseURL == "" && !b.Key.Set() {
		return fmt.Errorf("a hosted API needs key, as {ref: env:NAME}, or for anthropic and openai workload_identity; a local server that speaks the OpenAI API is kind openai with its base_url")
	}
	return nil
}

// Check validates a config against the kinds a binary registered, without
// building anything. Nil kinds lets through any kind that is not built in.
func (c Config) Check(kinds Kinds) error {
	if err := c.System.check(kinds); err != nil {
		return err
	}
	models := map[string]string{}
	for _, p := range c.Platforms {
		if err := p.check(kinds); err != nil {
			return err
		}
		if p.Spec.Branding.Palette != nil {
			merged := MergeBranding(c.System.Spec.Branding, p.Spec.Branding)
			if err := merged.Palette.checkContrast(); err != nil {
				return fmt.Errorf("platform %q: branding.palette.%w, over the System document's", p.Metadata.Name, err)
			}
		}
		if s := p.Spec.Surfaces.Slack; s != nil && s.Enabled {
			if err := s.CheckSignIn(c.System.Spec.Auth.Kind); err != nil {
				return fmt.Errorf("platform %q: surfaces.slack: %w", p.Metadata.Name, err)
			}
		}
		// Model providers are named process-wide: two workspaces may share
		// one, but not declare it two ways.
		for _, m := range p.Spec.Models {
			raw, _ := json.Marshal(m)
			if prev, ok := models[m.Name]; ok && prev != string(raw) {
				return fmt.Errorf("platform %q: model %q is declared differently by another workspace; model names are shared across workspaces", p.Metadata.Name, m.Name)
			}
			models[m.Name] = string(raw)
		}
	}
	if t := c.System.Tenant(); t != "" {
		for _, p := range c.Platforms {
			if p.Metadata.Name != t {
				return fmt.Errorf("platform %q: sign-in confines every caller to %q, so this workspace cannot be reached; use auth.tenant.claim for more than one", p.Metadata.Name, t)
			}
		}
	}
	return nil
}

// check is Load's check, on a copy with the defaults applied. Load cannot
// know which kinds a binary registered, so it lets any kind that is not built
// in through; the binary checks again with its own.
func (c Config) check() error {
	c.System.Defaults()
	return c.Check(nil)
}
