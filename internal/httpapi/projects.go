package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/memory"
	"github.com/urmzd/humagen/pkg/policy"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
)

// A workspace is a tree of projects. The workspace itself is the root, written
// "~" in a path, and every other project sits under it, at most four levels
// down. A project gathers what belongs together: conversations, the schedules
// that feed it, instructions and notes every agent working in it is sent, and
// limits that hold everything below it.
//
// Reading needs projects:read and changing projects:write. Then the caller's
// role on the project the route names decides, and only narrows: a viewer
// reads it, a member creates projects under it and proposes notes, an owner
// changes it and everything below it. A project the caller has no role in is
// not found. The workspace and company projects are changed only with
// projects:govern as well.
func (s *Server) projectRoutes(mux *routes) {
	mux.HandleFunc("GET /api/v1/help-suggestions", s.authed(auth.ProjectsRead, s.findHelp))
	mux.HandleFunc("GET /api/v1/projects", s.authed(auth.ProjectsRead, s.listProjects))
	mux.HandleFunc("POST /api/v1/projects", s.authed(auth.ProjectsWrite, s.createProject))
	mux.HandleFunc("GET /api/v1/projects/{name}", s.authed(auth.ProjectsRead, s.seenProject(s.getProject)))
	mux.HandleFunc("PATCH /api/v1/projects/{name}", s.authed(auth.ProjectsWrite, s.seenProject(s.updateProject)))
	mux.HandleFunc("DELETE /api/v1/projects/{name}", s.authed(auth.ProjectsWrite, s.seenProject(s.deleteProject)))
	mux.HandleFunc("GET /api/v1/projects/{name}/action-items", s.authed(auth.RunsRead, s.seenProject(s.projectActionItems)))
	mux.HandleFunc("POST /api/v1/projects/{name}/action-items/{run}/close", s.authed(auth.RunsWrite, s.seenProject(s.closeProjectBug)))
	mux.HandleFunc("POST /api/v1/projects/{name}/action-items/{run}/assign", s.authed(auth.RunsWrite, s.seenProject(s.startProjectAction)))
	mux.HandleFunc("GET /api/v1/projects/{name}/rollup", s.authed(auth.ProjectsRead, s.seenProject(s.projectRollup)))
	mux.HandleFunc("GET /api/v1/projects/{name}/history", s.authed(auth.ProjectsRead, s.seenProject(s.projectHistory)))
	mux.HandleFunc("GET /api/v1/projects/{name}/memory", s.authed(auth.ProjectsRead, s.seenProject(s.projectMemory)))
	mux.HandleFunc("POST /api/v1/projects/{name}/memory", s.authed(auth.ProjectsWrite, s.seenProject(s.addProjectMemory)))
	mux.HandleFunc("POST /api/v1/projects/{name}/memory/approve", s.authed(auth.ProjectsWrite, s.seenProject(s.approveProjectMemory)))
	mux.HandleFunc("DELETE /api/v1/projects/{name}/memory/{id}", s.authed(auth.ProjectsWrite, s.seenProject(s.removeProjectMemory)))
	mux.HandleFunc("GET /api/v1/projects/{name}/members", s.authed(auth.ProjectsRead, s.seenProject(s.projectMembers)))
	mux.HandleFunc("PUT /api/v1/projects/{name}/members", s.authed(auth.ProjectsWrite, s.seenProject(s.putProjectMembers)))
	mux.HandleFunc("POST /api/v1/projects/{name}/move", s.authed(auth.ProjectsWrite, s.seenProject(s.moveProject)))
	mux.HandleFunc("PUT /api/v1/projects/{name}/limits", s.authed(auth.ProjectsWrite, s.seenProject(s.putProjectLimit)))
	mux.HandleFunc("DELETE /api/v1/projects/{name}/limits", s.authed(auth.ProjectsWrite, s.seenProject(s.deleteProjectLimit)))
	mux.HandleFunc("GET /api/v1/projects/{name}/inbox", s.authed(auth.ProjectsRead, s.seenProject(s.projectInbox)))
	mux.HandleFunc("POST /api/v1/projects/{name}/announcements", s.authed(auth.ProjectsWrite, s.seenProject(s.postAnnouncement)))
	mux.HandleFunc("DELETE /api/v1/projects/{name}/announcements/{id}", s.authed(auth.ProjectsWrite, s.seenProject(s.withdrawAnnouncement)))
	mux.HandleFunc("GET /api/v1/projects/{name}/agents", s.authed(auth.ProjectsRead, s.seenProject(s.getProjectAgents)))
	mux.HandleFunc("PUT /api/v1/projects/{name}/agents", s.authed(auth.ProjectsWrite, s.seenProject(s.putProjectAgents)))
	mux.HandleFunc("GET /api/v1/projects/{name}/context", s.authed(auth.ProjectsRead, s.seenProject(s.getProjectContext)))
	mux.HandleFunc("GET /api/v1/projects/{name}/knowledge", s.authed(auth.ProjectsRead, s.seenProject(s.getProjectKnowledge)))
	mux.HandleFunc("PUT /api/v1/projects/{name}/knowledge", s.authed(auth.ProjectsWrite, s.seenProject(s.putProjectKnowledge)))
	mux.HandleFunc("GET /api/v1/projects/{name}/corpora", s.authed(auth.ProjectsRead, s.seenProject(s.getProjectCorpora)))
	mux.HandleFunc("PUT /api/v1/projects/{name}/corpora", s.authed(auth.ProjectsWrite, s.seenProject(s.putProjectCorpora)))
	mux.HandleFunc("GET /api/v1/projects/{name}/skills", s.authed(auth.ProjectsRead, s.seenProject(s.getProjectSkills)))
	mux.HandleFunc("PUT /api/v1/projects/{name}/skills", s.authed(auth.ProjectsWrite, s.seenProject(s.putProjectSkills)))
	mux.HandleFunc("GET /api/v1/skills", s.authed(auth.ProjectsRead, s.listSkills))
	mux.HandleFunc("POST /api/v1/skills/suggestions", s.authed(auth.ProjectsRead, s.suggestSkills))
	mux.HandleFunc("GET /api/v1/mentions", s.authed(auth.ProjectsRead, s.listMentions))
}

// writer is who a change to the tree is made by, and whether they may change
// the workspace and company projects.
func writer(who auth.Principal) projects.Writer { return platform.WriterOf(who) }

// pathStep is one project on the way down to another.
type pathStep struct {
	Name  string        `json:"name"`
	Title string        `json:"title,omitempty"`
	Kind  projects.Kind `json:"kind"`
}

// projectView is a project, where it sits, and what is in it.
type projectView struct {
	projects.Project
	// Depth is how many levels below the workspace it sits: 0 for the
	// workspace itself.
	Depth int `json:"depth"`
	// Unread is the reader's own inbox updates filed directly here.
	Unread int `json:"unread"`
	// RowAgents names at most eight agents that live here, for tree rows.
	RowAgents []string `json:"row_agents"`
	// Path is the projects from the top level down to this one, the
	// workspace left out, so it is as long as Depth.
	Path []pathStep `json:"path"`
	// Children is how many sub-projects it has.
	Children int `json:"children"`
	// Conversations is how many conversations are filed in it, its
	// sub-projects' not counted, and Active how many of their runs are in
	// flight. ActiveAt is when one of them last changed.
	Conversations int       `json:"conversations"`
	Active        int       `json:"active"`
	ActiveAt      time.Time `json:"active_at,omitzero"`
	Schedules     int       `json:"schedules"`
	// Notes is how many shared notes are in use, and Proposed how many wait
	// for someone to approve them.
	Notes    int `json:"notes"`
	Proposed int `json:"proposed"`
	// Access is the caller's role here, the project it comes from, and the
	// entry or rule that gave it.
	Access projects.Access `json:"access"`
	// Actions are what the caller may do here: their permission and their
	// role together.
	Actions []string `json:"actions"`
	// Mine says the project names the caller: they are a member or an owner
	// through an entry for their subject or a role they hold, here or as
	// an owner above. Everyone's entry and projects:govern name nobody.
	Mine bool `json:"mine"`
	// Visibility is how widely it is read by its own entries: private,
	// shared or workspace (projects.VisibilityOf).
	Visibility projects.Visibility `json:"visibility"`
}

// What a caller may do on a project, as a view lists it.
const (
	// actCreate is creating a project under it.
	actCreate = "create"
	// actEdit is changing its record: title, description, instructions,
	// account, kind, members and who may announce.
	actEdit = "edit"
	// actMove, actArchive and actDelete are what they say.
	actMove    = "move"
	actArchive = "archive"
	actDelete  = "delete"
	// actPropose is proposing a note, which its owners keep or discard.
	actPropose = "propose"
	// actNotes is adding, keeping and removing notes.
	actNotes = "notes"
	// actLimits is setting a tighten-only limit on it, as an owner above.
	actLimits = "limits"
	// actAnnounce is posting an announcement in its inbox.
	actAnnounce = "announce"
)

// projectFacts is what a tenant's project views are made of, read once for a
// whole answer: the tree, the caller's role in every project of it, the ones
// that name them, what they may read, and the counts of it.
type projectFacts struct {
	tenant    string
	who       auth.Principal
	seer      *platform.Seer
	tree      *projects.Tree
	access    map[string]projects.Access
	named     map[string]bool
	counts    map[string]runs.ProjectCount
	schedules map[string]int
	// corpora remembers, for this one read, whether the caller may read
	// each corpus a project attaches.
	corpora map[string]bool
	// unread is how many unread messages and announcements each project
	// holds in the caller's inbox, read once for every project.
	unread func() map[string]int
}

func (s *Server) projectFacts(who auth.Principal) projectFacts {
	tenant := who.Tenant
	f := projectFacts{tenant: tenant, who: who, seer: s.P.Seer(who), tree: s.P.ProjectTree(tenant), named: map[string]bool{}, counts: s.P.ProjectCounts(who), schedules: map[string]int{}, corpora: map[string]bool{}}
	// Read the first time a view asks, and once for every project after.
	f.unread = sync.OnceValue(func() map[string]int { return s.P.ProjectUnreads(who) })
	f.access = f.tree.Roles(platform.ReaderOf(who))
	for _, name := range f.tree.Named(platform.ReaderOf(who)) {
		f.named[name] = true
	}
	// A count that cannot be read is left out: the facts are what is shown,
	// and nothing is decided on them.
	scheds, _ := s.P.Schedules.List(tenant)
	for _, sc := range scheds {
		f.schedules[sc.Context[runs.MetaProject]]++
	}
	return f
}

// sees reports whether the caller has any role in a project.
func (f projectFacts) sees(name string) bool { return f.seer.Project(name) }

// actionsOf is what the caller may do on a project: projects:write and the
// role each action needs, and projects:govern for the workspace and company
// projects, which every agent in a wide part of the tree answers under.
func actionsOf(f projectFacts, p projects.Project) []string {
	out := []string{}
	if !f.who.Can(auth.ProjectsWrite) {
		return out
	}
	role := f.access[p.Name].Role
	wide := (p.IsRoot() || p.Kind == projects.Company) && !f.who.Can(auth.ProjectsGovern)
	_, archived := f.tree.ArchivedOn(p.Name)
	if role.AtLeast(projects.Member) && !archived && f.tree.Depth(p.Name) < projects.DefaultCaps().Depth {
		out = append(out, actCreate)
	}
	if role.AtLeast(projects.Member) {
		out = append(out, actPropose)
	}
	// The notes of a wide project are changed with projects:govern too,
	// as the project is (platform.MayChangeNotes).
	if role == projects.Owner && !wide {
		out = append(out, actNotes, actEdit)
		if !p.IsRoot() {
			if !slices.Contains(p.FileOwns, projects.FieldParent) {
				out = append(out, actMove)
			}
			out = append(out, actArchive)
			if p.Managed == "" {
				out = append(out, actDelete)
			}
		}
	}
	if !p.IsRoot() && f.access[p.Parent].Role == projects.Owner {
		out = append(out, actLimits)
	}
	if role.AtLeast(platform.Announcer(p)) {
		out = append(out, actAnnounce)
	}
	return out
}

// projectView is a project as the caller reads it. Its lists of agents leave
// out every agent that lives in a project the caller may not read, and its
// knowledge sources are shown only to a caller who may read knowledge.
func (s *Server) projectView(f projectFacts, p projects.Project) projectView {
	p = f.seer.ProjectForkOrigin(p)
	chain := f.tree.Chain(p.Name)
	p.Agents = f.seer.ProjectAgents(p.Agents)
	p.Knowledge = f.seer.Sources(p.Knowledge)
	p.Context.Corpora = slices.DeleteFunc(slices.Clone(p.Context.Corpora), func(n string) bool {
		readable, known := f.corpora[n]
		if !known {
			readable = s.P.CorpusReadable(f.who, n)
			f.corpora[n] = readable
		}
		return !readable
	})
	if len(p.Context.Corpora) == 0 {
		p.Context.Corpora = nil
	}
	// A skill's instructions are read on the skills route alone.
	p.Skills = projects.BriefSkills(p.Skills)
	v := projectView{Project: p, Depth: max(len(chain)-1, 0), Path: []pathStep{}, Schedules: f.schedules[p.Name]}
	// A sub-project the caller may not see is not counted, as it is not
	// listed.
	for _, c := range f.tree.Children(p.Name) {
		if f.sees(c.Name) {
			v.Children++
		}
	}
	v.Unread = f.unread()[p.Name]
	v.RowAgents = []string{}
	for _, name := range s.P.CurrentAgentHomes(f.who.Tenant, p.Name) {
		if f.seer.Agent(name) {
			v.RowAgents = append(v.RowAgents, name)
			if len(v.RowAgents) == 8 {
				break
			}
		}
	}
	v.Access, v.Actions, v.Mine = f.access[p.Name], actionsOf(f, p), f.named[p.Name]
	v.Visibility = projects.VisibilityOf(p)
	// The chain is nearest first and ends at the workspace, which a path
	// leaves out.
	for i := len(chain) - 2; i >= 0; i-- {
		v.Path = append(v.Path, pathStep{Name: chain[i].Name, Title: chain[i].Title, Kind: chain[i].Kind})
	}
	c := f.counts[p.Name]
	v.Conversations, v.Active, v.ActiveAt = c.Threads, c.Active, c.ActiveAt
	notes, err := s.P.Memory.List(f.tenant, memory.ProjectOwner(p.Name))
	if err != nil {
		// The counts are a summary beside the project: it is shown without
		// them rather than not at all.
		s.Log.Error("httpapi: project notes could not be read", "project", p.Name, "error", err)
	}
	for _, n := range notes {
		if n.Status == memory.Approved {
			v.Notes++
		} else {
			v.Proposed++
		}
	}
	return v
}

// visible resolves a project an address names, "~" for the workspace, and
// holds the caller's role there to need, or answers 404 for one they cannot
// see and 403 for too low a role.
func (s *Server) visible(w http.ResponseWriter, who auth.Principal, address string, need projects.Role) (projects.Project, projects.Access, bool) {
	p, a, err := s.P.ProjectRole(who, address, need)
	if err != nil {
		s.problem(w, err)
		return projects.Project{}, projects.Access{}, false
	}
	return p, a, true
}

// named resolves a project an address names, "~" for the workspace, or
// answers 404.
func (s *Server) named(w http.ResponseWriter, tree *projects.Tree, address string) (string, bool) {
	name := projects.NameOf(address)
	if !tree.Has(name) {
		s.problem(w, fmt.Errorf("%w: %q", projects.ErrNotFound, address))
		return "", false
	}
	return name, true
}

// listProjects pages a workspace's projects in tree order: each project
// before its sub-projects, siblings by name, the ones the caller can see. The
// workspace itself is not one of them; GET /api/projects/~ reads it. parent
// keeps one project's sub-projects, within keeps a project and everything
// below it, q searches name, title, description and customer, and kind keeps
// one kind. limit is at most 200, and before is the next of the page before.
// A client's machine lists one of its people's projects with act_as_client
// and act_as_user: the projects that person may see, each as they see it,
// with mine on the ones that name them, which Home lists as theirs. The
// person must hold projects:read themselves.
func (s *Server) listProjects(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	who, acting := s.actingFor(w, r, who, auth.ProjectsRead, "projects")
	if !acting {
		return
	}
	f := s.projectFacts(who)
	q := r.URL.Query()
	page := projects.Query{Q: q.Get("q"), Kind: projects.Kind(q.Get("kind")), After: q.Get("before")}
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > projects.MaxList {
			fail(w, http.StatusBadRequest, fmt.Sprintf("limit is a number from 1 to %d", projects.MaxList))
			return
		}
		page.Limit = n
	}
	parent, byParent := "", q.Get("parent") != ""
	if byParent {
		var found bool
		if parent, found = s.named(w, f.tree, q.Get("parent")); !found {
			return
		}
		if !f.sees(parent) {
			notFound(w)
			return
		}
	}
	var within map[string]bool
	if q.Get("within") != "" {
		name, found := s.named(w, f.tree, q.Get("within"))
		if !found {
			return
		}
		if !f.sees(name) {
			notFound(w)
			return
		}
		within = map[string]bool{}
		for _, n := range f.tree.Subtree(name) {
			within[n] = true
		}
	}
	page.Keep = func(p projects.Project) bool {
		return (!byParent || p.Parent == parent) && (within == nil || within[p.Name]) && f.sees(p.Name)
	}
	rows, next, err := f.tree.Page(page)
	if err != nil {
		s.problem(w, err)
		return
	}
	out := make([]projectView, 0, len(rows))
	for _, p := range rows {
		out = append(out, s.projectView(f, p))
	}
	var cursor *string
	if next != "" {
		cursor = &next
	}
	ok(w, http.StatusOK, map[string]any{"projects": out, "next": cursor})
}

// projectLimit is a limit a run filed in a project falls under for being
// there, and the project it is set on: the project itself, an ancestor, or
// "" for the workspace's own. What the limit allows is read with billing:read.
type projectLimit struct {
	Scope policy.Scope `json:"scope"`
	From  string       `json:"from"`
}

// projectDetail is one project, where it sits, what is directly below it, and
// which limits hold it.
type projectDetail struct {
	Project projectView `json:"project"`
	// Ancestors are the projects above it, the workspace first, so they read
	// as a breadcrumb. The workspace has none.
	Ancestors []projectView `json:"ancestors"`
	// Children are its sub-projects, by name.
	Children []projectView `json:"children"`
	// Limits are the project's own, each ancestor's nearest first, then the
	// workspace's. The strictest of them refuses a run.
	Limits []projectLimit `json:"limits"`
}

func (s *Server) detailOf(who auth.Principal, name string) (projectDetail, error) {
	tenant := who.Tenant
	f := s.projectFacts(who)
	chain := f.tree.Chain(name)
	if chain == nil || !f.sees(name) {
		return projectDetail{}, fmt.Errorf("%w: %q", projects.ErrNotFound, name)
	}
	d := projectDetail{Project: s.projectView(f, chain[0]), Ancestors: []projectView{}, Children: []projectView{}, Limits: []projectLimit{}}
	for i := len(chain) - 1; i >= 1; i-- {
		d.Ancestors = append(d.Ancestors, s.projectView(f, chain[i]))
	}
	for _, c := range f.tree.Children(name) {
		if f.sees(c.Name) {
			d.Children = append(d.Children, s.projectView(f, c))
		}
	}
	limits, err := s.P.ProjectLimits(tenant, name)
	if err != nil {
		return projectDetail{}, err
	}
	for _, pol := range limits {
		d.Limits = append(d.Limits, projectLimit{Scope: pol.Scope, From: pol.Scope.Name})
	}
	return d, nil
}

func (s *Server) getProject(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	d, err := s.detailOf(who, projects.NameOf(r.PathValue("name")))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, d)
}

// createProject adds a project under one the caller is a member of, the
// workspace when it names no parent. A parent the caller cannot see is not
// found, as a project named anywhere else in a body is.
func (s *Server) createProject(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body platform.ProjectInput
	if !decode(w, r, &body) {
		return
	}
	if _, _, found := s.visible(w, who, body.Parent, projects.Member); !found {
		return
	}
	p, err := s.P.CreateProject(r.Context(), who.Tenant, writer(who), body)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusCreated, s.projectView(s.projectFacts(who), p))
}

// projectUpdateBody is a project's new title, description, account and
// instructions, and, when given, its kind, archiving, who may announce and,
// on the workspace, its own kinds. Its name is fixed when it is created and
// its parent changes by moving, so both are read here only to say so.
type projectUpdateBody struct {
	platform.ProjectUpdate
	Name   json.RawMessage `json:"name"`
	Parent json.RawMessage `json:"parent"`
}

// updateProject replaces what an owner may change on a project: title,
// description, account and instructions as a whole, so one left out is
// cleared, and kind, archived, announce and kinds when they are given. The
// version is the one the caller read, so a change made since answers 409
// instead of being overwritten.
func (s *Server) updateProject(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body projectUpdateBody
	if !decode(w, r, &body) {
		return
	}
	switch {
	case body.Name != nil:
		fail(w, http.StatusBadRequest, "a project's name is fixed when it is created")
		return
	case body.Parent != nil:
		fail(w, http.StatusBadRequest, "a project changes parent by moving: POST /api/v1/projects/{name}/move")
		return
	}
	if _, _, found := s.visible(w, who, r.PathValue("name"), projects.Owner); !found {
		return
	}
	p, err := s.P.UpdateProject(r.Context(), who.Tenant, r.PathValue("name"), writer(who), body.ProjectUpdate)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, s.projectView(s.projectFacts(who), p))
}

// deleteProject removes a project and its shared notes. It needs ownership,
// and is refused, naming them, while sub-projects, schedules, alert rules,
// connections homed in it or limits point at it; a connection is named only
// to a caller who may read connections. Its conversations keep its name.
func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	if _, _, found := s.visible(w, who, r.PathValue("name"), projects.Owner); !found {
		return
	}
	if err := s.P.DeleteProjectAs(r.Context(), who, r.PathValue("name")); err != nil {
		s.problem(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// A history cursor is the sequence number of the last change on a page. It is
// opaque to callers.
func (s *Server) projectHistory(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	q := r.URL.Query()
	limit := projects.DefaultPage
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > projects.MaxPage {
			fail(w, http.StatusBadRequest, fmt.Sprintf("limit is a number from 1 to %d", projects.MaxPage))
			return
		}
		limit = n
	}
	before := q.Get("before")
	if _, _, found := s.visible(w, who, r.PathValue("name"), projects.Viewer); !found {
		return
	}
	changes, next, err := s.P.Projects.OpaqueHistory(who.Tenant, projects.NameOf(r.PathValue("name")), limit, before)
	if err != nil {
		s.problem(w, err)
		return
	}
	seer := s.P.Seer(who)
	// A change to a channel the reader is not in, before or after, is not
	// theirs to read at all: not its old members, nor its new ones.
	changes = slices.DeleteFunc(changes, func(c projects.HistoryEntry) bool { return !seer.ChangeVisible(c.Change) })
	for i, c := range changes {
		changes[i].Change = seer.Change(c.Change)
	}
	var cursor *string
	if next != "" {
		cursor = &next
	}
	names := s.P.Names(who.Tenant)
	out := make([]projectChangeView, len(changes))
	for i, c := range changes {
		out[i] = projectChangeView{HistoryEntry: c, ByName: names.Of(c.By)}
	}
	ok(w, http.StatusOK, map[string]any{"changes": out, "next": cursor})
}

// projectChangeView is one change to a project and what whoever made it is
// called. The change names them by subject; the console shows the name.
type projectChangeView struct {
	projects.HistoryEntry
	ByName string `json:"by_name,omitempty"`
}

// projectOwner resolves the project in the path to its memory owner, or
// answers 404 for a project the caller cannot see. Changing its notes, which
// every agent in the project and below it is sent, takes what
// platform.MayChangeNotes says: ownership, and projects:govern as well for the
// workspace and company projects, as changing the project does; else 403.
func (s *Server) projectOwner(w http.ResponseWriter, r *http.Request, who auth.Principal, change bool) (string, bool) {
	p, _, found := s.visible(w, who, r.PathValue("name"), projects.Viewer)
	if !found {
		return "", false
	}
	if change {
		if err := s.P.MayChangeNotes(who, p.Name); err != nil {
			s.problem(w, err)
			return "", false
		}
	}
	owner, err := s.P.ProjectMemoryOwner(who.Tenant, p.Name)
	if err != nil {
		s.problem(w, err)
		return "", false
	}
	return owner, true
}

func (s *Server) projectMemory(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	owner, found := s.projectOwner(w, r, who, false)
	if !found {
		return
	}
	notes, err := s.P.Memory.List(who.Tenant, owner)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, map[string]any{"notes": s.viewNotesAs(who, notes)})
}

// addProjectMemory adds a note. An owner's is in use at once; a member's is
// a proposal, kept or discarded by the project's owners in their inbox.
func (s *Server) addProjectMemory(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body struct {
		Text string `json:"text"`
		memory.Details
	}
	if !decode(w, r, &body) {
		return
	}
	note, err := s.P.AddProjectNote(who, r.PathValue("name"), body.Text, body.Details)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusCreated, s.viewNoteAs(who, note))
}

func (s *Server) approveProjectMemory(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if !decode(w, r, &body) {
		return
	}
	owner, found := s.projectOwner(w, r, who, true)
	if !found {
		return
	}
	n, err := s.P.ApproveMemory(who.Tenant, owner, body.IDs)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, map[string]int{"approved": n})
}

func (s *Server) removeProjectMemory(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	owner, found := s.projectOwner(w, r, who, true)
	if !found {
		return
	}
	s.forgetOwnedMemory(w, r, who, owner, "DELETE /api/projects/{name}/memory/{id}", string(auth.ProjectsWrite))
}

// filed runs fn while a project, when one is named, exists and cannot be
// deleted, so a delete that checks what points at a project cannot miss what
// fn files under it. The workspace is always there.
func (s *Server) filed(tenant, project string, fn func() error) error {
	if project == projects.Root {
		return fn()
	}
	return s.P.InProject(tenant, project, fn)
}

// projectsWithin is the projects a conversation filter names: project= keeps
// one project, within= a project and everything below it, and both keep what
// both allow. Nil keeps every conversation, which is what within=~ is. A name
// the tenant does not have answers 404.
func (s *Server) projectsWithin(w http.ResponseWriter, who auth.Principal, project, within string) ([]string, bool) {
	if project == "" && within == "" {
		return nil, true
	}
	tree := s.P.ProjectTree(who.Tenant)
	seer := s.P.Seer(who)
	var keep []string
	if project != "" {
		name, found := s.named(w, tree, project)
		if !found {
			return nil, false
		}
		if !seer.Project(name) {
			notFound(w)
			return nil, false
		}
		keep = []string{name}
	}
	if within != "" {
		name, found := s.named(w, tree, within)
		if !found {
			return nil, false
		}
		if !seer.Project(name) {
			notFound(w)
			return nil, false
		}
		if name == projects.Root {
			return keep, true
		}
		sub := tree.Subtree(name)
		if keep == nil {
			return sub, true
		}
		if !slices.Contains(sub, keep[0]) {
			return []string{}, true
		}
	}
	return keep, true
}

// getProjectKnowledge reads the knowledge sources a project names and what a
// run filed in it is given, its ancestors' included. A caller who may not
// read knowledge is shown no source.
func (s *Server) getProjectKnowledge(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	pr, _, found := s.visible(w, who, r.PathValue("name"), projects.Viewer)
	if !found {
		return
	}
	got, err := s.P.ProjectKnowledgeAs(who, pr.Name)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, got)
}

// putProjectKnowledge replaces the knowledge sources a project names, as a
// whole. It needs ownership of the project, and knowledge:read, as naming a
// source grounds every run here and below in it; the workspace and company
// projects need projects:govern as well.
func (s *Server) putProjectKnowledge(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in platform.KnowledgeInput
	if !decode(w, r, &in) {
		return
	}
	pr, _, found := s.visible(w, who, r.PathValue("name"), projects.Owner)
	if !found {
		return
	}
	if in.Knowledge == nil {
		fail(w, http.StatusBadRequest, "knowledge is a list, [] for none")
		return
	}
	got, err := s.P.SetProjectKnowledge(who, pr.Name, writer(who), in)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, got)
}

// getProjectCorpora reads the corpora a project attaches, its context, and
// what a session filed there searches, each one the caller may read.
func (s *Server) getProjectCorpora(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	pr, _, found := s.visible(w, who, r.PathValue("name"), projects.Viewer)
	if !found {
		return
	}
	got, err := s.P.ProjectCorporaAs(who, pr.Name)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, got)
}

// putProjectCorpora replaces the corpora a project attaches, as a whole. It
// needs ownership of the project, and each corpus newly attached must be one
// the caller may read; the workspace and company projects need
// projects:govern as well.
func (s *Server) putProjectCorpora(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in platform.CorporaInput
	if !decode(w, r, &in) {
		return
	}
	pr, _, found := s.visible(w, who, r.PathValue("name"), projects.Owner)
	if !found {
		return
	}
	if in.Corpora == nil {
		fail(w, http.StatusBadRequest, "corpora is a list, [] for none")
		return
	}
	got, err := s.P.SetProjectCorpora(who, pr.Name, writer(who), in)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, got)
}

// getProjectContext previews the same bounded composition used for real turns.
func (s *Server) getProjectContext(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	pr, _, found := s.visible(w, who, r.PathValue("name"), projects.Viewer)
	if !found {
		return
	}
	got, err := s.P.ProjectContextAs(r.Context(), who, pr.Name, r.URL.Query().Get("channel"), r.URL.Query().Get("agent"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, got)
}

func (s *Server) projectRollup(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	result, err := s.P.RollupProject(who, r.PathValue("name"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, result)
}

func (s *Server) projectActionItems(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	items, err := s.P.ProjectActions(who, r.PathValue("name"), r.URL.Query().Get("before"))
	if errors.Is(err, runs.ErrCursor) {
		fail(w, http.StatusBadRequest, "before is not a cursor this server issued")
		return
	}
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, items)
}

func (s *Server) startProjectAction(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body struct {
		Agent string `json:"agent"`
		// Item names which of the run's action items; empty is its next action.
		Item string `json:"item"`
	}
	if !decode(w, r, &body) {
		return
	}
	item, err := s.P.StartProjectAction(r.Context(), who, r.PathValue("name"), r.PathValue("run"), body.Item, body.Agent)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, item)
}

func (s *Server) closeProjectBug(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	if err := s.P.CloseProjectBug(who, r.PathValue("name"), r.PathValue("run")); err != nil {
		s.problem(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
