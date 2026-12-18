package httpapi

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/threads"
)

// threadRoutes are shared threads and the channels they live in. A thread's
// routes take runs:*, as conversations do; a project's channels and experts
// take projects:*, as the rest of the project does. Each then holds the
// caller's role on the project: seeing it reads its channels and experts,
// owning it changes them, and posting in a thread takes a member.
func (s *Server) threadRoutes(mux *routes) {
	mux.HandleFunc("GET /api/v1/projects/{name}/channels", s.authed(auth.ProjectsRead, s.seenProject(s.listChannels)))
	mux.HandleFunc("POST /api/v1/projects/{name}/channels", s.authed(auth.ProjectsWrite, s.seenProject(s.createChannel)))
	mux.HandleFunc("PATCH /api/v1/projects/{name}/channels/{channel}", s.authed(auth.ProjectsWrite, s.seenProject(s.updateChannel)))
	mux.HandleFunc("DELETE /api/v1/projects/{name}/channels/{channel}", s.authed(auth.ProjectsWrite, s.seenProject(s.archiveChannel)))
	mux.HandleFunc("GET /api/v1/projects/{name}/experts", s.authed(auth.ProjectsRead, s.seenProject(s.getExperts)))
	mux.HandleFunc("PUT /api/v1/projects/{name}/experts", s.authed(auth.ProjectsWrite, s.seenProject(s.putExperts)))
	mux.HandleFunc("POST /api/v1/sessions/{id}/forks", s.authed(auth.RunsWrite, s.seenThread(s.forkThread)))
	mux.HandleFunc("GET /api/v1/sessions/{id}/forks", s.authed(auth.RunsRead, s.seenThread(s.listForks)))
	mux.HandleFunc("GET /api/v1/sessions/{id}/usage", s.authed(auth.RunsRead, s.seenThread(s.threadUsage)))
	mux.HandleFunc("POST /api/v1/sessions/{id}/bring-back", s.authed(auth.RunsWrite, s.seenThread(s.bringBackResult)))
	mux.HandleFunc("PATCH /api/v1/sessions/{id}", s.authed(auth.RunsWrite, s.seenThread(s.updateThread)))
	mux.HandleFunc("PATCH /api/v1/sessions/{id}/participants", s.authed(auth.RunsWrite, s.seenThread(s.putParticipants)))
	mux.HandleFunc("GET /api/v1/sessions/{id}/placement", s.authed(auth.ProjectsRead, s.seenThread(s.previewPlacement)))
	mux.HandleFunc("POST /api/v1/sessions/{id}/publication", s.authed(auth.RunsWrite, s.seenThread(s.publishSummary)))
	mux.HandleFunc("POST /api/v1/sessions/{id}/share", s.authed(auth.RunsWrite, s.seenThread(s.shareThread)))
	mux.HandleFunc("PUT /api/v1/sessions/{id}/approval", s.authed(auth.RunsWrite, s.putApprovalMode))
	mux.HandleFunc("PUT /api/v1/sessions/{id}/who-answers", s.authed(auth.RunsWrite, s.seenThread(s.putWhoAnswers)))
	mux.HandleFunc("GET /api/v1/sessions/{id}/reactions", s.authed(auth.RunsRead, s.seenThread(s.getMessageReactions)))
	mux.HandleFunc("PUT /api/v1/sessions/{id}/reactions", s.authed(auth.RunsWrite, s.reactToTurn))
	s.archiveRoutes(mux)
}

func (s *Server) getMessageReactions(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	out, err := s.P.MessageReactions(who, r.PathValue("id"), r.URL.Query()["turn"])
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, out)
}

func (s *Server) reactToTurn(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	id := r.PathValue("id")
	if !s.P.SeesThread(who, id) {
		notFound(w)
		return
	}
	var input struct {
		Turn    string `json:"turn"`
		Emoji   string `json:"emoji"`
		Present *bool  `json:"present"`
	}
	if !decode(w, r, &input) {
		return
	}
	if input.Present == nil {
		fail(w, http.StatusBadRequest, "present is required")
		return
	}
	if err := s.P.SetMessageReaction(who, id, input.Turn, input.Emoji, "", *input.Present); err != nil {
		s.problem(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// answers is who answers an untagged message in a place, and where that is
// set. Unavailable says why it cannot, when it has stopped being available.
type answers struct {
	Agent       string `json:"agent"`
	From        string `json:"from"`
	Unavailable string `json:"unavailable,omitempty"`
}

// channelView is a channel and who answers untagged messages in it.
type channelView struct {
	projects.Channel
	Answers answers `json:"answers"`
}

// channelView is a channel as the caller is shown it: its default and who
// answers there name no agent they may not read (platform.Seer.Channel,
// platform.DefaultForAs).
func (s *Server) channelView(who auth.Principal, c projects.Channel) channelView {
	d, why, _ := s.P.DefaultForAs(who, "", c.Project, c.Name)
	return channelView{Channel: s.P.Seer(who).Channel(c), Answers: answers{Agent: d.Agent, From: d.From, Unavailable: why}}
}

func (s *Server) listChannels(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	pr, _, found := s.visible(w, who, r.PathValue("name"), projects.Viewer)
	if !found {
		return
	}
	name := pr.Name
	list, err := s.P.Channels(who.Tenant, name)
	if err != nil {
		s.problem(w, err)
		return
	}
	seer := s.P.Seer(who)
	out := make([]channelView, 0, len(list))
	for _, c := range list {
		// A restricted channel the caller is not in is not listed at all.
		if seer.ChannelVisible(c) {
			out = append(out, s.channelView(who, c))
		}
	}
	ok(w, http.StatusOK, map[string]any{"channels": out})
}

func (s *Server) createChannel(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in platform.ChannelInput
	if !decode(w, r, &in) {
		return
	}
	pr, _, found := s.visible(w, who, r.PathValue("name"), projects.Owner)
	if !found {
		return
	}
	name := pr.Name
	if err := s.P.MayBind(who, name, "", in.Slack); err != nil {
		s.problem(w, err)
		return
	}
	c, err := s.P.CreateChannelAs(r.Context(), who, name, writer(who), in)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusCreated, s.channelView(who, c))
}

func (s *Server) updateChannel(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in platform.ChannelUpdate
	if !decode(w, r, &in) {
		return
	}
	pr, _, found := s.visible(w, who, r.PathValue("name"), projects.Owner)
	if !found {
		return
	}
	name := pr.Name
	if err := s.P.MayBind(who, name, r.PathValue("channel"), in.Slack); err != nil {
		s.problem(w, err)
		return
	}
	c, err := s.P.UpdateChannelAs(r.Context(), who, name, r.PathValue("channel"), writer(who), in)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, s.channelView(who, c))
}

// archiveChannel archives a channel. It and its threads stay, and general
// is never archived.
func (s *Server) archiveChannel(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	pr, _, found := s.visible(w, who, r.PathValue("name"), projects.Owner)
	if !found {
		return
	}
	name := pr.Name
	if _, err := s.P.ArchiveChannelAs(who, name, r.PathValue("channel"), writer(who)); err != nil {
		s.problem(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) getExperts(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	pr, _, found := s.visible(w, who, r.PathValue("name"), projects.Viewer)
	if !found {
		return
	}
	name := pr.Name
	got, err := s.P.ProjectExperts(who.Tenant, name)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, got)
}

func (s *Server) putExperts(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	// Retired on 2026-10-26. A deprecated route says so with all three of
	// RFC 0022's headers, on v1 as on its legacy alias, which already links
	// the deprecation. Warning stays for clients that read it until the
	// route goes.
	h := w.Header()
	h.Set("Deprecation", "@1792972800")
	h.Set("Sunset", legacySunset.Format(http.TimeFormat))
	if !slices.ContainsFunc(h.Values("Link"), func(v string) bool { return strings.Contains(v, `rel="deprecation"`) }) {
		h.Add("Link", "<"+legacyDocs+`>; rel="deprecation"`)
	}
	h.Set("Warning", `299 Humagen "Expert routing is retired; use Find Help"`)
	var in platform.Experts
	if !decode(w, r, &in) {
		return
	}
	pr, _, found := s.visible(w, who, r.PathValue("name"), projects.Owner)
	if !found {
		return
	}
	name := pr.Name
	if in.Experts == nil {
		fail(w, http.StatusBadRequest, "experts is a list, [] for none")
		return
	}
	got, err := s.P.SetProjectExperts(who.Tenant, name, writer(who), in)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, got)
}

// startThread starts a shared thread with its first message. The person
// posting is the caller, or the person a surface's credential acts for: no
// field names an author. Every thread route names people by handle
// (platform.ShowThread), never by a subject, which can hold an address.
func (s *Server) startThread(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in platform.ThreadInput
	if !decode(w, r, &in) {
		return
	}
	got, err := s.P.StartThread(r.Context(), who, in)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusCreated, s.P.Seer(who).Posted(s.P.ShowPosted(who.Tenant, got)))
}

func (s *Server) postMessage(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in platform.MessageInput
	if !decode(w, r, &in) {
		return
	}
	got, err := s.P.PostMessage(r.Context(), who, r.PathValue("id"), in)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusCreated, s.P.Seer(who).Posted(s.P.ShowPosted(who.Tenant, got)))
}

func (s *Server) updateThread(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in platform.ThreadUpdate
	if !decode(w, r, &in) {
		return
	}
	got, err := s.P.UpdateThread(r.Context(), who, r.PathValue("id"), in)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, s.P.Seer(who).Thread(s.P.ShowThread(who.Tenant, got)))
}

// putApprovalMode sets how the conversation's gated tool actions are
// approved: ask, or auto or decide for the caller (DES-057, DES-079). A
// surface that authenticated a person itself sets it for them with act_as:
// every check is then the person's, as on the console, and the conversation
// approves as them.
func (s *Server) putApprovalMode(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in struct {
		Run   string          `json:"run,omitempty"`
		Mode  string          `json:"mode"`
		ActAs *platform.ActAs `json:"act_as"`
	}
	if !decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	th, err := s.P.ThreadRecord(who.Tenant, id)
	relay := err == nil && !s.P.Seer(who).Conversation(id, th.Project)
	if relay {
		in.ActAs, err = s.P.SlackDMAction(who, in.Run, id, in.ActAs)
		if err != nil {
			notFound(w)
			return
		}
	}
	if in.ActAs != nil {
		person, err := s.P.Acting(who, *in.ActAs)
		if err != nil {
			s.problem(w, err)
			return
		}
		who = person
	}
	got, err := s.P.SetApprovalMode(who, id, in.Mode)
	if relay && err == nil {
		// The app can relay the click, never read the private conversation.
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, s.P.Seer(who).Thread(s.P.ShowThread(who.Tenant, got)))
}

// putWhoAnswers sets who answers the conversation's messages that tag no
// agent: agent, decide or named, or "" for the conversation's default.
func (s *Server) putWhoAnswers(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in struct {
		Mode string `json:"mode"`
	}
	if !decode(w, r, &in) {
		return
	}
	got, err := s.P.SetWhoAnswers(who, r.PathValue("id"), in.Mode)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, s.P.Seer(who).Thread(s.P.ShowThread(who.Tenant, got)))
}

func (s *Server) putParticipants(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in platform.ParticipantsUpdate
	if !decode(w, r, &in) {
		return
	}
	got, err := s.P.SetParticipants(r.Context(), who, r.PathValue("id"), in)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, s.P.Seer(who).Thread(s.P.ShowThread(who.Tenant, got)))
}

// getThread reads a thread: its record, who answers untagged messages in
// it, and one page of its turns, its people's messages and its agents' runs
// in the order they were made. The first page is the newest; next is the
// cursor for the turns before it, null at the start.
func (s *Server) getThread(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	q := r.URL.Query()
	limit := 0
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > platform.MaxTurnPage {
			fail(w, http.StatusBadRequest, "limit is a number from 1 to 200")
			return
		}
		limit = n
	}
	s.threadView(w, r, who, r.PathValue("id"), q.Get("before"), limit, http.StatusOK, nil)
}

// threadView answers a thread as getThread reads it: its record, who answers
// untagged messages in it, and one page of its turns.
// extra adds fields to the view, as a share's not_added.
func (s *Server) threadView(w http.ResponseWriter, r *http.Request, who auth.Principal, id, before string, limit, status int, extra map[string]any) {
	th, turns, next, err := s.P.ThreadTurns(who.Tenant, id, before, limit)
	if err != nil {
		s.problem(w, err)
		return
	}
	// What it names of agents is what the caller may read.
	seer := s.P.Seer(who)
	d, why, _ := s.P.DefaultForAs(who, id, "", "")
	turns = seer.Turns(th, turns)
	th, turns = s.P.ShowTurns(who.Tenant, seer.Thread(th), turns)
	turns = s.P.AsksIn(r.Context(), who, turns)
	var cursor *string
	if next != "" {
		cursor = &next
	}
	view := map[string]any{
		"thread": th, "turns": turns, "next": cursor,
		"answers": answers{Agent: d.Agent, From: d.From, Unavailable: why},
	}
	for k, v := range extra {
		view[k] = v
	}
	ok(w, status, view)
}

// shareThread makes a conversation shared in a project's channel and adds
// people to it, then answers the thread as getThread reads it.
func (s *Server) shareThread(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in platform.ThreadShare
	if !decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	got, err := s.P.Share(r.Context(), who, id, in)
	if err != nil {
		s.problem(w, err)
		return
	}
	s.threadView(w, r, who, id, "", 0, http.StatusOK, map[string]any{"not_added": got.NotAdded})
}

// threadProblem answers the errors of threads, and reports whether err was
// one.
func threadProblem(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, threads.ErrNotFound):
		fail(w, http.StatusNotFound, "not found")
	case errors.Is(err, platform.ErrSurfaceThreadBeforeSessions):
		failCode(w, http.StatusConflict, codeThreadBeforeSessions, detail(err, threads.ErrExists))
	case errors.Is(err, threads.ErrExists):
		failCode(w, http.StatusConflict, "already_exists", "already exists")
	case errors.Is(err, threads.ErrFull):
		failCode(w, http.StatusConflict, "thread_full", "this thread is full; start a new thread")
	case errors.Is(err, threads.ErrVersion):
		failCode(w, http.StatusConflict, codeVersionConflict, detail(err, threads.ErrVersion)+"; reload and try again")
	case errors.Is(err, threads.ErrInvalid):
		failCode(w, http.StatusBadRequest, "thread_invalid", detail(err, threads.ErrInvalid))
	case errors.Is(err, threads.ErrCursor), errors.Is(err, platform.ErrTurnCursor):
		failCode(w, http.StatusBadRequest, "cursor_invalid", "before is not a cursor this server issued")
	case errors.Is(err, platform.ErrThreadAuthor):
		failCode(w, http.StatusForbidden, "posted_by_person", detail(err, platform.ErrThreadAuthor))
	case errors.Is(err, platform.ErrAnswered):
		failCode(w, http.StatusConflict, "already_answered", detail(err, platform.ErrAnswered))
	case errors.Is(err, platform.ErrStaysInProject), errors.Is(err, platform.ErrStaysInChannel):
		failCode(w, http.StatusConflict, "conversation_stays", strings.TrimPrefix(err.Error(), "platform: "))
	case errors.Is(err, platform.ErrNotListening):
		failCode(w, http.StatusConflict, "not_listening", strings.TrimPrefix(err.Error(), "platform: "))
	case errors.Is(err, platform.ErrAnnouncementGone):
		failCode(w, http.StatusGone, "announcement_gone", strings.TrimPrefix(err.Error(), "platform: "))
	case errors.Is(err, threads.ErrLimit):
		failCode(w, http.StatusTooManyRequests, "thread_limit", detail(err, threads.ErrLimit))
	case errors.Is(err, platform.ErrPostRate):
		failCode(w, http.StatusTooManyRequests, "post_rate_limit", detail(err, platform.ErrPostRate))
	default:
		return false
	}
	return true
}

func (s *Server) previewPlacement(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	if _, err := s.P.ThreadRecord(who.Tenant, r.PathValue("id")); err != nil {
		s.problem(w, err)
		return
	}
	project := r.URL.Query().Get("project")
	if project == "" {
		fail(w, http.StatusBadRequest, "project is required; ~ names Company")
		return
	}
	preview, err := s.P.PreviewPlacement(r.Context(), who, r.PathValue("id"), project, r.URL.Query().Get("channel"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, preview)
}

func (s *Server) publishSummary(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	if _, err := s.P.ThreadRecord(who.Tenant, r.PathValue("id")); err != nil {
		s.problem(w, err)
		return
	}
	var in platform.SummaryPublication
	if !decode(w, r, &in) {
		return
	}
	th, err := s.P.PublishSummary(r.Context(), who, r.PathValue("id"), in)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusCreated, s.P.Seer(who).Thread(s.P.ShowThread(who.Tenant, th)))
}

func (s *Server) threadUsage(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	out, err := s.P.SessionUsage(r.Context(), who, r.PathValue("id"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, out)
}
