package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/authz"
	"github.com/urmzd/humagen/pkg/people"
	"github.com/urmzd/humagen/pkg/prefs"
	"github.com/urmzd/humagen/pkg/projects"
)

// The directory: who is in the workspace, readable by everyone in it with
// people:read. A person is listed by the name they go by, their handle, the
// picture they uploaded themselves and the roles they held when last seen.
// No email address is shown: a subject that holds one is left out, and
// subjects are not searched. No picture is fetched from anywhere else.
func (s *Server) peopleRoutes(mux *routes) {
	mux.HandleFunc("GET /api/v1/people", s.authed(auth.PeopleRead, s.listPeople))
	mux.HandleFunc("GET /api/v1/people/{handle}/photo", s.authed(auth.PeopleRead, s.personPhoto))
}

// personView is one person as the directory shows them.
type personView struct {
	// Subject is left out when it holds an address (people.ShownSubject).
	Subject string `json:"subject,omitempty"`
	// Name is the name they chose for themselves, or the one they signed in
	// with. Empty until one is known.
	Name   string   `json:"name,omitempty"`
	Handle string   `json:"handle"`
	Roles  []string `json:"roles"`
	// Picture is where their own photo is served, or null without one.
	Picture *string   `json:"picture"`
	SeenAt  time.Time `json:"seen_at,omitzero"`
	// Projects is their own projects the reader may see, in tree order, at
	// most MaxPersonProjects; ProjectsMore counts the rest the reader may
	// see. A project the reader cannot see is never named or counted. Both
	// are left out when there are none.
	Projects     []personProject `json:"projects,omitempty"`
	ProjectsMore int             `json:"projects_more,omitempty"`
}

// personProject is one of a person's own projects.
type personProject struct {
	Name  string        `json:"name"`
	Title string        `json:"title,omitempty"`
	Role  projects.Role `json:"role"`
}

// MaxPersonProjects bounds the projects one person in the directory lists.
const MaxPersonProjects = 20

// projectsOf is a person's own projects (projects.Tree.Named: a member or an
// owner through an entry naming their subject or a role they held when last
// seen, never through everyone) that the reader may see. The workspace is no
// project, and a reader without projects:read is shown none. A personal
// project is left out: everyone has one and only its owner reads it, so it
// says nothing about the person to whoever reads the directory.
func projectsOf(who auth.Principal, seer *platform.Seer, tree *projects.Tree, p people.Person) ([]personProject, int) {
	out, more := []personProject{}, 0
	if !who.Can(auth.ProjectsRead) {
		return out, 0
	}
	r := projects.Reader{Subject: p.Subject, Roles: p.Roles}
	for _, name := range tree.Named(r) {
		if name == projects.Root || !seer.Project(name) {
			continue
		}
		pr, _ := tree.Get(name)
		if pr.PersonalOwner != "" {
			continue
		}
		if len(out) == MaxPersonProjects {
			more++
			continue
		}
		out = append(out, personProject{Name: name, Title: pr.Title, Role: tree.Resolve(name, r).Role})
	}
	return out, more
}

// A saved recipient without a usable directory handle is represented by
// its position in this particular version of the parent record. A write
// can preserve it only in the same field of the record being edited.
const unavailableRecipient = "@unavailable:"

type ruleRecipients struct {
	stored  []string
	version int64
}

func (rr ruleRecipients) shown(names platform.Names) []string {
	shown := slices.Clone(rr.stored)
	for i, entry := range shown {
		switch {
		case strings.HasPrefix(entry, projects.RolePrefix):
		case names.Handle(entry) != "":
			shown[i] = "@" + names.Handle(entry)
		case strings.Contains(entry, "@"):
			shown[i] = fmt.Sprintf("%s%d:%d", unavailableRecipient, rr.version, i)
		}
	}
	return shown
}

func hasSavedRecipient(entries []string) bool {
	return slices.ContainsFunc(entries, func(e string) bool { return strings.HasPrefix(e, unavailableRecipient) })
}

func (rr ruleRecipients) resolve(s *Server, w http.ResponseWriter, tenant string, entries []string) bool {
	for i, entry := range entries {
		if ref, keep := strings.CutPrefix(entry, unavailableRecipient); keep {
			stamp, pos, _ := strings.Cut(ref, ":")
			index, err := strconv.Atoi(pos)
			if stamp != strconv.FormatInt(rr.version, 10) || err != nil || index < 0 || index >= len(rr.stored) || !strings.Contains(rr.stored[index], "@") {
				fail(w, http.StatusConflict, "The recipients changed. Reload the list.")
				return false
			}
			entries[i] = rr.stored[index]
			continue
		}
		handle, picked := strings.CutPrefix(entry, "@")
		if !picked {
			continue
		}
		person, err := s.P.People.ByHandle(tenant, handle)
		if errors.Is(err, people.ErrNotFound) {
			fail(w, http.StatusBadRequest, "Choose a person from the workspace directory.")
			return false
		}
		if err != nil {
			s.problem(w, err)
			return false
		}
		entries[i] = person.Subject
	}
	return true
}

func (s *Server) personOf(tenant string, p people.Person) personView {
	v := personView{Subject: p.ShownSubject(), Name: p.Name, Handle: p.Handle, Roles: orEmpty(p.Roles), SeenAt: p.SeenAt}
	own := s.P.PreferencesOf(tenant, p.Subject)
	if own.DisplayName != "" {
		v.Name = own.DisplayName
	}
	if own.HasPhoto {
		// The version changes with every upload, so a browser never shows
		// an old one.
		at := fmt.Sprintf("/api/v1/people/%s/photo?v=%d", url.PathEscape(p.Handle), own.PhotoVersion)
		v.Picture = &at
	}
	return v
}

// listPeople pages the directory by handle. q searches names and handles;
// limit is at most 50, and before is the next of the page before. With
// view=waiting it pages the people waiting instead (listWaiting).
func (s *Server) listPeople(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	q := r.URL.Query()
	limit := 0
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > people.MaxPage {
			fail(w, http.StatusBadRequest, fmt.Sprintf("limit is a number from 1 to %d", people.MaxPage))
			return
		}
		limit = n
	}
	switch q.Get("view") {
	case "":
	case "waiting":
		s.listWaiting(w, who, limit, q.Get("before"))
		return
	default:
		fail(w, http.StatusBadRequest, "view is waiting, or left out")
		return
	}
	query := people.Query{Q: q.Get("q"), Before: q.Get("before"), Limit: limit}
	page, next, err := s.P.People.List(who.Tenant, query)
	if err != nil {
		s.problem(w, err)
		return
	}
	seer, tree := s.P.Seer(who), s.P.ProjectTree(who.Tenant)
	out := make([]personView, len(page))
	for i, p := range page {
		out[i] = s.personOf(who.Tenant, p)
		out[i].Projects, out[i].ProjectsMore = projectsOf(who, seer, tree, p)
	}
	var cursor *string
	if next != "" {
		cursor = &next
	}
	ok(w, http.StatusOK, map[string]any{"people": out, "next": cursor})
}

// personPhoto serves the photo a person uploaded for themselves.
func (s *Server) personPhoto(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	p, err := s.P.People.ByHandle(who.Tenant, r.PathValue("handle"))
	if err != nil {
		s.problem(w, err)
		return
	}
	data, mime, err := s.P.Prefs.Photo(who.Tenant, p.Subject)
	if errors.Is(err, prefs.ErrNoPhoto) {
		fail(w, http.StatusNotFound, "not found")
		return
	}
	h := w.Header()
	h.Set("Content-Type", mime)
	h.Set("Content-Length", strconv.Itoa(len(data)))
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Content-Disposition", "inline")
	h.Set("Cache-Control", "private, no-cache")
	_, _ = w.Write(data)
}

// waitingView is someone waiting as People shows them. Subject is left out
// when it holds an address, as in the directory; under primary sign-in it is
// the person ID a policy grants roles to.
type waitingView struct {
	Subject   string    `json:"subject,omitempty"`
	Name      string    `json:"name,omitempty"`
	FirstSeen time.Time `json:"first_seen"`
	SeenAt    time.Time `json:"seen_at"`
}

// roleGrant is one of the policy's roles and the identity provider groups
// whose members it grants: what an admin adds someone waiting to. Groups is
// empty where no group grants the role, as under primary sign-in, where the
// policy grants roles to person IDs alone.
type roleGrant struct {
	Role   string   `json:"role"`
	Groups []string `json:"groups"`
}

// Bounds on the roles listed with the people waiting, and on each one's
// groups.
const (
	maxRoleGrants = 32
	maxRoleGroups = 8
)

// roleGrants is each role pol declares, in its order, with the groups it
// grants that role to.
func roleGrants(pol *auth.Policy) []roleGrant {
	c := pol.Compiled()
	out := []roleGrant{}
	for _, role := range c.RoleNames() {
		if len(out) == maxRoleGrants {
			break
		}
		g := roleGrant{Role: role, Groups: []string{}}
		for _, grant := range c.Grants() {
			if grant.Subject.Kind != authz.SubjectGroup || len(g.Groups) == maxRoleGroups || slices.Contains(g.Groups, grant.Subject.Value) {
				continue
			}
			if slices.ContainsFunc(grant.Roles, func(n authz.Name) bool { return n.Text == role }) {
				g.Groups = append(g.Groups, grant.Subject.Value)
			}
		}
		slices.Sort(g.Groups)
		out = append(out, g)
	}
	return out
}

// listWaiting pages the people who signed in holding no role, whoever
// signed in most recently first, with how many wait in all and the group
// that would grant each role. next is the cursor of the page after, null at
// the end. The directory's page is empty beside them.
func (s *Server) listWaiting(w http.ResponseWriter, who auth.Principal, limit int, before string) {
	list, next, total, err := s.P.PeopleWaiting(who.Tenant, limit, before)
	if err != nil {
		s.problem(w, err)
		return
	}
	out := make([]waitingView, len(list))
	for i, p := range list {
		out[i] = waitingView{Subject: p.ShownSubject(), Name: p.Name, FirstSeen: p.FirstSeen, SeenAt: p.SeenAt}
	}
	var cursor *string
	if next != "" {
		cursor = &next
	}
	ok(w, http.StatusOK, map[string]any{"people": []personView{}, "next": cursor, "waiting": out, "total": total, "grants": roleGrants(who.Policy())})
}
