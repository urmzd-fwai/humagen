// Package projects keeps a workspace's tree of projects.
//
// A workspace is the root project, written "~" in addresses and "" here.
// Every other project has a parent fixed when it is created, at most Depth
// levels below the root. A project's name is its identity: it never changes,
// and everything filed under a project (runs, usage, policies, memory,
// schedules, alert rules) is keyed by it, so nothing moves when the tree
// grows. A title is what people see.
//
// # One consistent tree
//
// Every write replaces an immutable Tree, so admission, Converse and the API
// each read one consistent tree with no lock held while they do their own
// work. A write and its history entry are one state.Write: both are kept or
// neither is.
//
// # Per request
//
// The store reads and writes per request and does not need the database's
// lock: two processes on one database agree. A tenant's records are a capped
// collection, and every write moves the tenant's head record in the same
// state.Write, at the version it read. So a write checks the tree's shape (no
// cycle, one name ignoring case, depth and size caps, kinds and openness)
// against the tree as it lands, and one that lost to another process reads
// again and checks again. A process keeps the last tree it read of each
// tenant only while the head has not moved.
//
// # Default deny
//
// A Writer with no Govern changes no company project and not the root, and
// cannot reuse the name of a deleted project. A project the platform file
// declares cannot be deleted through the API, and the fields the file sets
// cannot be changed there.
//
// # Roles
//
// A project's members hold viewer, member or owner, through an entry for
// everyone ("*"), a role ("role:<name>") or a subject. Resolve reads a
// reader's role along the chain, root first: an owner above owns everything
// below, and no role at one level means no role below it. A role only
// narrows what a tenant permission allows; it never grants one. Until reads
// are confined, every project keeps an entry for everyone of at least viewer,
// so every project stays visible.
package projects

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Errors a caller can match.
var (
	// ErrNotFound reports a project the tenant does not have.
	ErrNotFound = errors.New("projects: not found")
	// ErrExists reports a name already taken, ignoring case.
	ErrExists = errors.New("projects: already exists")
	// ErrInvalid reports a record, a kind rule or a depth the tree refuses.
	ErrInvalid = errors.New("projects: invalid")
	// ErrLimit reports a workspace that has as many projects, or company
	// projects, as it may.
	ErrLimit = errors.New("projects: limit reached")
	// ErrManaged reports a change through the API to what the platform file
	// owns.
	ErrManaged = errors.New("projects: managed by the platform file")
	// ErrInUse reports a project something still points at.
	ErrInUse = errors.New("projects: in use")
	// ErrVersion reports a write that names a version that is not the
	// current one.
	ErrVersion = errors.New("projects: changed since it was read")
	// ErrForbidden reports a change that needs projects:govern.
	ErrForbidden = errors.New("projects: forbidden")
	// ErrConfinement reports a project nobody but its members could see.
	// Reads are not confined to members yet, so such a project is refused
	// rather than shown to everyone.
	ErrConfinement = errors.New("projects: members-only projects need read confinement, not built")
)

// Root is the root project's name: the workspace itself.
const Root = ""

// RootAddress is how the root is written in an address, such as
// /api/projects/~. No project's name can start with it.
const RootAddress = "~"

// NameOf is the project an address segment names: "~" is the root.
func NameOf(segment string) string {
	if segment == RootAddress {
		return Root
	}
	return segment
}

// Kind is what a project is for: a built-in kind, or a name the workspace
// defines over one (see KindSpec).
type Kind string

const (
	// Company is company-wide: under the root or another company project.
	// It is created and changed only with projects:govern.
	Company Kind = "company"
	// Team is the default kind, and sits anywhere.
	Team Kind = "team"
	// Account is a customer account, never under another account.
	Account Kind = "account"
)

// ManagedFile marks a project the platform file declares.
const ManagedFile = "file"

// Fields the platform file can own. A field it owns is changed only by the
// file, and a change through the API answers ErrManaged.
const (
	FieldTitle        = "title"
	FieldDescription  = "description"
	FieldKind         = "kind"
	FieldParent       = "parent"
	FieldAccount      = "account"
	FieldInstructions = "instructions"
	FieldAgentPosts   = "agent_posts"
	FieldMembers      = "members"
	// FieldKinds is the root's own kinds.
	FieldKinds = "kinds"
)

// Bounds.
const (
	MaxTitle        = 80
	MaxDescription  = 500
	MaxInstructions = 4000
	MaxCustomer     = 120
	MaxExternalID   = 120
	MaxURL          = 500
	// MaxHistory is how many changes a tenant keeps. The oldest are
	// dropped first, in the same write as the newest.
	MaxHistory = 1000
	// MaxTombstones is how many deleted names a tenant remembers. Past it,
	// one is forgotten only when nothing is filed under its name, and a
	// delete that would need to forget one that has something is refused.
	MaxTombstones = 1000
	// MaxPage bounds one page of history.
	MaxPage = 200
	// DefaultPage is a page of history when none is asked for.
	DefaultPage = 50
	// MaxMembers bounds a project's entries by default (Caps.Members).
	MaxMembers = 100
	// MaxList bounds one page of projects, and DefaultList is a page when
	// none is asked for.
	MaxList     = 200
	DefaultList = 100
	// MaxQuery bounds what a listing searches for, in characters.
	MaxQuery = 200
)

// Caps bound a tenant's tree.
type Caps struct {
	// Projects is the most projects a tenant may have, the root and personal
	// projects aside.
	Projects int
	// Depth is how many levels below the root a project may sit.
	Depth int
	// Children is the most projects one parent may have, personal projects
	// aside.
	Children int
	// Company is the most company projects a tenant may have.
	Company int
	// Personal is the most personal projects a tenant may have: one per
	// person, so it follows how many people a workspace holds, not how many
	// projects people make. Personal projects count toward neither Projects
	// nor the root's Children.
	Personal int
	// Homes is the most agents that live in projects (MaxHomes).
	Homes int
	// Members is the most entries one project lists (MaxMembers). It is
	// held on a write, not when a tenant is read, so a tree written under a
	// higher one still reads.
	Members int
	// ChannelMembers is the most entries one restricted channel lists
	// (MaxChannelMembers), held as Members is.
	ChannelMembers int
}

// DefaultPersonal is the most personal projects a tenant has by default: as
// many as the people a workspace holds (people.MaxPeople), so a person is
// never refused a personal project while the workspace still takes people.
const DefaultPersonal = 5000

// DefaultCaps are 500 projects, 4 levels, 100 children, 10 company projects,
// 5,000 personal projects, 2,000 agents in projects, and 100 members a
// project or a restricted channel lists. A listing of projects is paged
// (Tree.Page).
func DefaultCaps() Caps {
	return Caps{
		Projects: 500, Depth: 4, Children: 100, Company: 10, Personal: DefaultPersonal,
		Homes: MaxHomes, Members: MaxMembers, ChannelMembers: MaxChannelMembers,
	}
}

// AccountInfo is what an account project records about its customer.
type AccountInfo struct {
	Customer   string `json:"customer,omitempty"`
	ExternalID string `json:"external_id,omitempty"`
	URL        string `json:"url,omitempty"`
}

// Project is one place in the tree.
type Project struct {
	// Name is the identity: immutable, unique ignoring case. "" is the root.
	Name string `json:"name"`
	// Title is what people see. The root shows the workspace's name
	// instead, so it has none.
	Title string `json:"title,omitempty"`
	// PersonalOwner is the immutable human subject whose private workspace this is.
	PersonalOwner string `json:"personal_owner,omitempty"`
	Description   string `json:"description,omitempty"`
	// Kind defaults to team. The root is company.
	Kind Kind `json:"kind"`
	// Parent is fixed at creation. "" is the root.
	Parent string `json:"parent,omitempty"`
	// Account is set on account projects only.
	Account *AccountInfo `json:"account,omitempty"`
	// Instructions are sent to every agent answering here and below.
	Instructions string `json:"instructions,omitempty"`
	// AgentPosts says what becomes of a post an agent scheduled here
	// writes: AgentPostsPublish or AgentPostsReview. Empty takes the
	// default for the project's kind; see EffectiveAgentPosts.
	AgentPosts string `json:"agent_posts,omitempty"`
	// Experts are who answers for some topics here and below. Never nil.
	Experts []Expert `json:"experts"`
	// Members are who holds a role here. A stored project always lists
	// them; a record from before roles reads as everyone owning it, the root
	// as everyone a member.
	Members []Entry `json:"members"`
	// Kinds are the workspace's own kinds. Only the root carries them.
	Kinds []KindSpec `json:"kinds,omitempty"`
	// Archived projects take no new projects under them, and nothing moves
	// under them. The root is never archived.
	Archived bool `json:"archived,omitempty"`
	// Announce is the lowest role that may post an announcement here. ""
	// reads as owner.
	Announce Role `json:"announce,omitempty"`
	// Agents is the project's agent policy: its allow list, and on the root
	// the workspace default. Any agent answers in any project the allow
	// lists permit.
	Agents Agents `json:"agents"`
	// Knowledge is the knowledge sources every run filed here and below is
	// grounded in, besides its agent's own (Tree.Knowledge).
	Knowledge []string `json:"knowledge,omitempty"`
	// Skills are named instructions a message posted here and below can
	// tell an agent to use (Tree.Skills).
	Skills []Skill `json:"skills,omitempty"`
	// Context is what every session filed here and below is given besides
	// its instructions: the corpora it searches (Tree.Corpora).
	Context Context `json:"context,omitzero"`

	Template   string `json:"template,omitempty"`
	Initiative bool   `json:"initiative,omitempty"`
	// Fork records lineage and gates unpublished multi-store copies.
	Fork *ForkOrigin `json:"fork,omitempty"`
	// Managed is ManagedFile when the platform file declares the project.
	Managed string `json:"managed,omitempty"`
	// FileOwns is the fields the platform file sets.
	FileOwns []string `json:"-"`
	// Version counts writes, from 1. Every write names the one it read.
	// The root reads 0 until it is first written.
	Version   int       `json:"version"`
	CreatedBy string    `json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedBy string    `json:"updated_by,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// IsRoot reports whether the project is the workspace itself.
func (p Project) IsRoot() bool { return p.Name == Root }

func (p Project) clone() Project {
	if p.Fork != nil {
		cp := *p.Fork
		p.Fork = &cp
	}
	if p.Account != nil {
		a := *p.Account
		p.Account = &a
	}
	p.FileOwns = slices.Clone(p.FileOwns)
	p.Experts = cloneExperts(p.Experts)
	p.Members = slices.Clone(p.Members)
	p.Kinds = slices.Clone(p.Kinds)
	p.Agents = p.Agents.clone()
	p.Knowledge = slices.Clone(p.Knowledge)
	p.Skills = slices.Clone(p.Skills)
	p.Context = p.Context.clone()
	return p
}

// Writer is who makes a change: the subject the change records, and whether
// they hold projects:govern, which the root, company projects and a deleted
// name need.
type Writer struct {
	By     string
	Govern bool
}

// What a change was.
const (
	Created = "created"
	Updated = "updated"
	Deleted = "deleted"
	// Managed is the platform file taking a project over or letting it go.
	Managed = "managed"
	// Moved is a project put under another parent.
	Moved = "moved"
	// Archived is a project archived, or brought back.
	Archived = "archived"
	// Members is a change to who holds a role, and nothing else.
	Members = "members"
)

// AdoptsNote is recorded on a project created under a deleted name.
const AdoptsNote = "adopts its old conversations"

// KeptNote is recorded on a project an Import keeps because something outside
// the tree still names it.
const KeptNote = "kept because a schedule, an alert rule or a limit still names it"

// Change is one entry of the record of what changed.
type Change struct {
	Seq     int64     `json:"seq"`
	At      time.Time `json:"at"`
	By      string    `json:"by"`
	Project string    `json:"project"`
	What    string    `json:"what"`
	// Agent is the agent a home change is about.
	Agent string `json:"agent,omitempty"`
	// Note says more, such as that a project adopts its old conversations.
	Note   string   `json:"note,omitempty"`
	Before *Project `json:"before,omitempty"`
	After  *Project `json:"after,omitempty"`
	// Channel is set on a change to one of the project's channels.
	Channel *ChannelChange `json:"channel,omitempty"`
}

// Tombstone is a deleted name. It is reused only with projects:govern.
type Tombstone struct {
	Name string    `json:"name"`
	By   string    `json:"by,omitempty"`
	At   time.Time `json:"at"`
	// Parent and Members are where the project stood and who held a role in
	// it when it was deleted, so what it held is read by whom it was read
	// by then, under its parent as the parent stands now (DeletedRole). A
	// tombstone written before they were kept has neither, and what it held
	// is read only with projects:govern.
	PersonalOwner string  `json:"personal_owner,omitempty"`
	Parent        string  `json:"parent,omitempty"`
	Members       []Entry `json:"members,omitempty"`
	Kept          bool    `json:"kept,omitempty"`
	// Channels is each restricted channel's members when the project was
	// deleted, by channel name, so what such a channel held is read by them
	// alone (channelAudience). A channel not named inherited the project's.
	Channels map[string][]string `json:"channels,omitempty"`
}

var validName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _-]{0,62}$`)

// ValidName reports whether a name can name a project. The root's "" is not
// one: the root is never created.
func ValidName(name string) bool { return validName.MatchString(name) }

// builtIn reports whether a kind is one humagen defines.
func builtIn(k Kind) bool { return k == Company || k == Team || k == Account }

// retiredField names fields projects no longer have. A stored project may still
// list one as the file's; reading it drops the name. approve_reviews went when
// agents stopped approving pull requests.
var retiredField = map[string]bool{"approve_reviews": true}

var validField = map[string]bool{
	FieldTitle: true, FieldDescription: true, FieldKind: true, FieldParent: true, FieldAccount: true, FieldInstructions: true,
	FieldAgentPosts: true, FieldExperts: true, FieldMembers: true, FieldKinds: true, FieldAgents: true, FieldKnowledge: true, FieldSkills: true,
}

// validate checks a project on its own: its fields and bounds, not its place.
// Whether its kind is one the workspace defines, and whether an account fits
// that kind, depend on the root, so the tree checks them (kindRules).
func (p Project) validate() error {
	if p.Template != "" && !validKindName(Kind(p.Template)) || p.Initiative && p.Kind != Team {
		return fmt.Errorf("%w: invalid template or initiative configuration", ErrInvalid)
	}
	if p.Fork != nil && (p.Fork.Operation == "" || p.Fork.By == "" || p.Fork.At.IsZero() || p.Fork.Source == p.Name || !ValidName(p.Fork.Source)) {
		return fmt.Errorf("%w: invalid project fork lineage", ErrInvalid)
	}
	chars := utf8.RuneCountInString
	switch {
	case p.PersonalOwner != "" && (p.IsRoot() || p.Parent != Root || p.Kind != Team || p.Managed != "" || p.Archived || len(p.Members) != 1 || p.Members[0] != (Entry{Who: p.PersonalOwner, Role: Owner})):
		return fmt.Errorf("%w: a personal project has one human owner and stays under Company", ErrInvalid)
	case p.IsRoot() && p.Kind != Company:
		return fmt.Errorf("%w: the workspace is a company project", ErrInvalid)
	case p.IsRoot() && (p.Title != "" || p.Parent != "" || p.Account != nil):
		return fmt.Errorf("%w: the workspace has no title, parent or account of its own", ErrInvalid)
	case !p.IsRoot() && !ValidName(p.Name):
		return fmt.Errorf("%w: a project's name is letters, digits, spaces, dashes and underscores, starting with a letter or digit, at most 63", ErrInvalid)
	case !builtIn(p.Kind) && !validKindName(p.Kind):
		return fmt.Errorf("%w: a project's kind is company, team, account or one the workspace defines", ErrInvalid)
	case p.Parent != Root && !ValidName(p.Parent):
		return fmt.Errorf("%w: no project can be called %q", ErrInvalid, p.Parent)
	case strings.EqualFold(p.Parent, p.Name) && !p.IsRoot():
		return fmt.Errorf("%w: a project cannot be its own parent", ErrInvalid)
	case chars(p.Title) > MaxTitle || !oneLine(p.Title):
		return fmt.Errorf("%w: a title is one line of at most %d characters", ErrInvalid, MaxTitle)
	case chars(p.Description) > MaxDescription || !plain(p.Description):
		return fmt.Errorf("%w: a description is at most %d characters", ErrInvalid, MaxDescription)
	case chars(p.Instructions) > MaxInstructions || !plain(p.Instructions):
		return fmt.Errorf("%w: instructions are at most %d characters", ErrInvalid, MaxInstructions)
	case p.Managed != "" && p.Managed != ManagedFile:
		return fmt.Errorf("%w: a project is managed by the file or not at all", ErrInvalid)
	case !validAgentPosts(p.AgentPosts):
		return fmt.Errorf("%w: agent posts are published or reviewed", ErrInvalid)
	case p.IsRoot() && p.Archived:
		return fmt.Errorf("%w: the workspace cannot be archived", ErrInvalid)
	case !p.IsRoot() && len(p.Kinds) > 0:
		return fmt.Errorf("%w: only the workspace defines kinds", ErrInvalid)
	case p.Announce != None && !p.Announce.valid():
		return fmt.Errorf("%w: who may announce is viewer, member or owner", ErrInvalid)
	}
	if err := validMembers(p.Members); err != nil {
		return err
	}
	if err := validKinds(p.Kinds); err != nil {
		return err
	}
	if a := p.Account; a != nil {
		switch {
		case chars(a.Customer) > MaxCustomer || !oneLine(a.Customer):
			return fmt.Errorf("%w: a customer is one line of at most %d characters", ErrInvalid, MaxCustomer)
		case chars(a.ExternalID) > MaxExternalID || !oneLine(a.ExternalID):
			return fmt.Errorf("%w: an external id is one line of at most %d characters", ErrInvalid, MaxExternalID)
		case a.URL != "" && !httpsURL(a.URL):
			return fmt.Errorf("%w: an account's link is an https URL of at most %d characters", ErrInvalid, MaxURL)
		}
	}
	for _, f := range p.FileOwns {
		if !validField[f] {
			return fmt.Errorf("%w: the file cannot own %q", ErrInvalid, f)
		}
	}
	if err := validExperts(p.Experts); err != nil {
		return err
	}
	if err := validKnowledge(p.Knowledge); err != nil {
		return err
	}
	if err := validSkills(p.Skills); err != nil {
		return err
	}
	if err := validContext(p.Context); err != nil {
		return err
	}
	return p.Agents.validate()
}

func oneLine(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	return !strings.ContainsFunc(s, unicode.IsControl)
}

// plain is text of several lines with no other control characters.
func plain(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' && r != '\r' })
}

func httpsURL(s string) bool {
	if len(s) > MaxURL {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil
}

// Tree is one tenant's projects at one moment. It is never changed: a write
// replaces it, so a reader holds a consistent tree for as long as it likes.
type Tree struct {
	nodes map[string]*node
	// order is every name in tree order, the root first: each project
	// before its children, siblings by name ignoring case.
	order []string
	// homes is where each agent with a home lives, and lives the agents
	// each project is home to, by name.
	homes map[string]string
	lives map[string][]string
	// version is the version of the tenant's head the tree was read at, or
	// 0 for a tree that was not read from one.
	version int64
	// personal is how many personal projects the tree holds.
	personal int
}

type node struct {
	p        Project
	depth    int
	children []string
}

// virtualRoot is the root of a tenant that has written nothing yet. It reads
// as what the upgrade writes on a workspace's root: everyone a member, every
// platform agent available, and the built-in router answering a message that
// tags no agent.
func virtualRoot() Project {
	return Project{Name: Root, Kind: Company, Members: legacyMembers(Root), Agents: Agents{Enable: []string{Everyone}, Default: OpenDefault}}
}

// build makes a tree. Every parent and every home must be in projects; build
// does not check.
func build(projects map[string]Project, homes map[string]string) *Tree {
	t := &Tree{nodes: make(map[string]*node, len(projects)+1), homes: homes, lives: map[string][]string{}}
	if t.homes == nil {
		t.homes = map[string]string{}
	}
	for agent, project := range t.homes {
		t.lives[project] = append(t.lives[project], agent)
	}
	for _, agents := range t.lives {
		slices.Sort(agents)
	}
	root, ok := projects[Root]
	if !ok {
		root = virtualRoot()
	}
	t.nodes[Root] = &node{p: root}
	for name, p := range projects {
		if name != Root {
			t.nodes[name] = &node{p: p}
			if p.PersonalOwner != "" {
				t.personal++
			}
		}
	}
	for name, n := range t.nodes {
		if name == Root {
			continue
		}
		if parent, ok := t.nodes[n.p.Parent]; ok {
			parent.children = append(parent.children, name)
		}
	}
	for _, n := range t.nodes {
		slices.SortFunc(n.children, compareNames)
	}
	var walk func(name string, depth int)
	walk = func(name string, depth int) {
		n := t.nodes[name]
		n.depth = depth
		t.order = append(t.order, name)
		for _, c := range n.children {
			walk(c, depth+1)
		}
	}
	walk(Root, 0)
	return t
}

func compareNames(a, b string) int {
	if c := strings.Compare(strings.ToLower(a), strings.ToLower(b)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

// Has reports whether the tree holds a project by this exact name. The root
// is always there.
func (t *Tree) Has(name string) bool {
	_, ok := t.nodes[name]
	return ok
}

// Get returns a project by its exact name.
func (t *Tree) Get(name string) (Project, bool) {
	n, ok := t.nodes[name]
	if !ok {
		return Project{}, false
	}
	return n.p.clone(), true
}

// Root returns the workspace's own record.
func (t *Tree) Root() Project { return t.nodes[Root].p.clone() }

// Len is how many projects the tree holds, the root aside.
func (t *Tree) Len() int { return len(t.nodes) - 1 }

// Shared is how many projects the tree holds that Caps.Projects bounds: the
// root and personal projects aside.
func (t *Tree) Shared() int { return t.Len() - t.personal }

// Personal is how many personal projects the tree holds.
func (t *Tree) Personal() int { return t.personal }

// sharedChildren is how many of a project's children Caps.Children bounds:
// personal projects, which all sit under the root, aside.
func (t *Tree) sharedChildren(name string) int {
	n, ok := t.nodes[name]
	if !ok {
		return 0
	}
	count := 0
	for _, c := range n.children {
		if t.nodes[c].p.PersonalOwner == "" {
			count++
		}
	}
	return count
}

// Projects returns every project but the root, in tree order.
func (t *Tree) Projects() []Project {
	out := make([]Project, 0, len(t.order)-1)
	for _, name := range t.order[1:] {
		out = append(out, t.nodes[name].p.clone())
	}
	return out
}

// Chain returns the project, then its ancestors nearest first, then the
// root. It is nil for a name the tree does not hold.
func (t *Tree) Chain(name string) []Project {
	n, ok := t.nodes[name]
	if !ok {
		return nil
	}
	out := []Project{n.p.clone()}
	for !n.p.IsRoot() {
		n = t.nodes[n.p.Parent]
		out = append(out, n.p.clone())
	}
	return out
}

// Ancestors returns the names of a project's ancestors nearest first, the root
// left out: what a run filed in the project also counts toward. It is nil for
// the root and for a name the tree does not hold.
func (t *Tree) Ancestors(name string) []string {
	n, ok := t.nodes[name]
	if !ok || n.p.IsRoot() {
		return nil
	}
	var out []string
	for n.p.Parent != Root {
		out = append(out, n.p.Parent)
		n = t.nodes[n.p.Parent]
	}
	return out
}

// Subtree returns the project and every project below it, in tree order. For
// the root it is every name, the root's "" first. It is nil for a name the
// tree does not hold.
func (t *Tree) Subtree(name string) []string {
	if _, ok := t.nodes[name]; !ok {
		return nil
	}
	var out []string
	var walk func(string)
	walk = func(n string) {
		out = append(out, n)
		for _, c := range t.nodes[n].children {
			walk(c)
		}
	}
	walk(name)
	return out
}

// Depth is how many levels below the root a project sits: 0 for the root, -1
// for a name the tree does not hold.
func (t *Tree) Depth(name string) int {
	n, ok := t.nodes[name]
	if !ok {
		return -1
	}
	return n.depth
}

// Children returns a project's children, by name ignoring case.
func (t *Tree) Children(name string) []Project {
	n, ok := t.nodes[name]
	if !ok {
		return nil
	}
	out := make([]Project, 0, len(n.children))
	for _, c := range n.children {
		out = append(out, t.nodes[c].p.clone())
	}
	return out
}

// Find returns the project whose name equals this one ignoring case.
func (t *Tree) Find(name string) (Project, bool) {
	for n, node := range t.nodes {
		if n != Root && strings.EqualFold(n, name) {
			return node.p.clone(), true
		}
	}
	return Project{}, false
}
