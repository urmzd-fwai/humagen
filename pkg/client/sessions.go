package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// apiTimeout bounds one API request that is not a stream.
const apiTimeout = 60 * time.Second

// maxAnswer bounds an API answer the client decodes, in bytes.
const maxAnswer = 32 << 20

// Me reads who the client's credential acts as.
func (c *Client) Me(ctx context.Context) (Me, error) {
	var me Me
	return me, c.call(ctx, "read the caller", http.MethodGet, "/api/v1/me", nil, nil, &me)
}

// Agents lists the agents the caller may see, each with its hue, look, job
// and where it lives.
func (c *Client) Agents(ctx context.Context) ([]Agent, error) {
	var out struct {
		Agents    []Agent             `json:"agents"`
		Builtin   []string            `json:"builtin"`
		Homes     map[string]string   `json:"homes"`
		EnabledIn map[string][]string `json:"enabled_in"`
		Hues      map[string]float64  `json:"hues"`
		Looks     map[string]Look     `json:"looks"`
		Protected []string            `json:"protected"`
		Jobs      map[string]string   `json:"jobs"`
	}
	if err := c.call(ctx, "list agents", http.MethodGet, "/api/v1/agents", nil, nil, &out); err != nil {
		return nil, err
	}
	builtin := set(out.Builtin)
	protected := set(out.Protected)
	for i := range out.Agents {
		a := &out.Agents[i]
		name := a.Spec.Name
		a.Builtin, a.Protected = builtin[name], protected[name]
		a.Job, a.Home, a.EnabledIn, a.Hue = out.Jobs[name], out.Homes[name], out.EnabledIn[name], out.Hues[name]
		if look, ok := out.Looks[name]; ok {
			a.Look = &look
		}
	}
	return out.Agents, nil
}

func set(names []string) map[string]bool {
	out := make(map[string]bool, len(names))
	for _, n := range names {
		out[n] = true
	}
	return out
}

// AgentMarks reads how the named agents are drawn: each one's hue and look.
// An agent the caller may not see is left out. No names reads nothing.
func (c *Client) AgentMarks(ctx context.Context, names ...string) (AgentMarks, error) {
	marks := AgentMarks{Hues: map[string]float64{}, Looks: map[string]Look{}}
	if len(names) == 0 {
		return marks, nil
	}
	for _, n := range names {
		if n == "" || strings.Contains(n, ",") {
			return AgentMarks{}, fmt.Errorf("invalid agent name %q", n)
		}
	}
	q := url.Values{"names": {strings.Join(names, ",")}}
	if err := c.call(ctx, "read agent marks", http.MethodGet, "/api/v1/agent-hues", q, nil, &marks); err != nil {
		return AgentMarks{}, err
	}
	return marks, nil
}

// SessionOptions reads what the caller may choose when starting a session.
func (c *Client) SessionOptions(ctx context.Context) (SessionOptions, error) {
	var opts SessionOptions
	return opts, c.call(ctx, "read session options", http.MethodGet, "/api/v1/sessions/options", nil, nil, &opts)
}

// Sessions lists one page of the sessions the caller may read, latest first.
func (c *Client) Sessions(ctx context.Context, q SessionQuery) (SessionPage, error) {
	v := url.Values{}
	if q.Roots {
		v.Set("roots", "true")
	}
	if q.Mine {
		v.Set("mine", "true")
	}
	for key, value := range map[string]string{"status": q.Status, "agent": q.Agent, "project": q.Project, "parent": q.Parent, "after": q.After} {
		if value != "" {
			v.Set(key, value)
		}
	}
	if q.Limit != 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	var page SessionPage
	return page, c.call(ctx, "list sessions", http.MethodGet, "/api/v1/sessions", v, nil, &page)
}

// CreateSession starts a session, or a child session under in.Parent, with
// its first message.
func (c *Client) CreateSession(ctx context.Context, in SessionInput) (SessionView, error) {
	var v SessionView
	return v, c.call(ctx, "start a session", http.MethodPost, "/api/v1/sessions", nil, in, &v)
}

// Session reads a session and a page of its messages.
func (c *Client) Session(ctx context.Context, id string, r SessionRead) (SessionView, error) {
	path, err := sessionPath(id, "")
	if err != nil {
		return SessionView{}, err
	}
	q := url.Values{}
	if r.Since != "" {
		q.Set("since", r.Since)
	}
	if r.Before != "" {
		q.Set("before", r.Before)
	}
	var v SessionView
	return v, c.call(ctx, "read the session", http.MethodGet, path, q, nil, &v)
}

// Send posts a message in a session. It answers with the session as it
// stands once the message is posted; the runs it starts go on after.
func (c *Client) Send(ctx context.Context, id string, in MessageInput) (SessionView, error) {
	path, err := sessionPath(id, "/messages")
	if err != nil {
		return SessionView{}, err
	}
	var v SessionView
	return v, c.call(ctx, "send the message", http.MethodPost, path, nil, in, &v)
}

// Stop stops the session's work, and with children its child sessions' too.
func (c *Client) Stop(ctx context.Context, id string, children bool) error {
	path, err := sessionPath(id, "/stop")
	if err != nil {
		return err
	}
	in := struct {
		Children bool `json:"children"`
	}{children}
	return c.call(ctx, "stop the session", http.MethodPost, path, nil, in, nil)
}

// Handoff hands the session to another agent, which answers its untagged
// messages from then on.
func (c *Client) Handoff(ctx context.Context, id, agent string) (SessionView, error) {
	path, err := sessionPath(id, "/handoff")
	if err != nil {
		return SessionView{}, err
	}
	in := struct {
		Agent string `json:"agent"`
	}{agent}
	var v SessionView
	return v, c.call(ctx, "hand the session off", http.MethodPost, path, nil, in, &v)
}

// Answer answers a question a run waits on: runID is the run's ID and
// questionID the question's (Question.ID, or Ask.Question).
func (c *Client) Answer(ctx context.Context, runID, questionID string, a Answer) error {
	run, err := segment("run ID", runID)
	if err != nil {
		return err
	}
	question, err := segment("question ID", questionID)
	if err != nil {
		return err
	}
	return c.call(ctx, "answer the question", http.MethodPost, "/api/v1/runs/"+run+"/questions/"+question+"/answer", nil, a, nil)
}

// SetApproval sets how the session's gated tool calls are approved: ask, a
// person approves each, or auto, the approval agent approves for the caller
// what they may approve themselves.
func (c *Client) SetApproval(ctx context.Context, sessionID, mode string) error {
	// A session's ID is its thread's.
	id, err := segment("session ID", sessionID)
	if err != nil {
		return err
	}
	in := struct {
		Mode string `json:"mode"`
	}{mode}
	return c.call(ctx, "set the approval mode", http.MethodPut, "/api/v1/sessions/"+id+"/approval", nil, in, nil)
}

// Watch opens a session's stream of events. lastEventID, the ID of the last
// event read, resumes after it; "" starts with the session as it stands.
// The stream lasts until ctx ends, the server ends it, or it is closed.
func (c *Client) Watch(ctx context.Context, id, lastEventID string) (*SessionStream, error) {
	path, err := sessionPath(id, "/stream")
	if err != nil {
		return nil, err
	}
	if strings.ContainsAny(lastEventID, "\r\n") {
		return nil, fmt.Errorf("invalid last event ID")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base.String()+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/event-stream")
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
	c.authorize(req)
	resp, err := c.stream.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer func() { _ = resp.Body.Close() }()
		return nil, fmt.Errorf("watch the session: %w", apiError(resp))
	}
	if mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); mediaType != "text/event-stream" {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("watch the session: the server answered %s, not an event stream", resp.Header.Get("Content-Type"))
	}
	return newSessionStream(resp.Body), nil
}

// sessionPath is the path of a session's route: /api/v1/sessions/{id} and rest.
func sessionPath(id, rest string) (string, error) {
	s, err := segment("session ID", id)
	if err != nil {
		return "", err
	}
	return "/api/v1/sessions/" + s + rest, nil
}

// segment is an ID escaped as one path segment. An ID that is empty, a dot
// segment, or holds a slash is refused: no ID the server makes is one.
func segment(what, id string) (string, error) {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\") {
		return "", fmt.Errorf("invalid %s %q", what, id)
	}
	return url.PathEscape(id), nil
}

func (c *Client) authorize(req *http.Request) {
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
}

// call sends one API request with the client's credential: in, when not
// nil, as its JSON body. A success is decoded into out when out is not nil.
// A refusal is ErrSignInRequired when the server sends the caller to sign
// in, else a *StatusError; what names the request in the error.
func (c *Client) call(ctx context.Context, what, method, path string, query url.Values, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		body = bytes.NewReader(data)
	}
	target := c.base.String() + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.authorize(req)
	resp, err := c.api.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%s: %w", what, apiError(resp))
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxAnswer)).Decode(out); err != nil {
		return fmt.Errorf("%s: the server's answer is not the expected JSON: %w", what, err)
	}
	return nil
}
