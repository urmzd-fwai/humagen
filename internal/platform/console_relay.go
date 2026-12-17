package platform

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/integrations/github"
	"github.com/urmzd/humagen/pkg/integrations/slack"
	"github.com/urmzd/humagen/pkg/threads"
)

// ConsoleRelay is the destination in the session header and the text before the
// console adds workbench activity. A client cannot select a different target.
type ConsoleRelay struct {
	Retry       string          `json:"retry,omitempty"`
	Destination threads.Surface `json:"destination"`
	Text        string          `json:"text"`
	Key         string          `json:"key"`
}

func (r *ConsoleRelay) prepare(who auth.Principal, in *MessageInput) error {
	if who.Kind != auth.User || who.Subject == "" || !who.Can(auth.RunsRead) || !who.Can(auth.RunsWrite) || in.Surface != nil || in.ActAs != nil || in.Command || in.Spoken || in.Answers != nil || in.reply || in.messageKey != "" {
		return ErrForbidden
	}
	if r.Destination.Validate() != nil || strings.TrimSpace(r.Text) == "" || r.Key == "" || len(r.Key) > 128 || (r.Text != in.Text && !strings.HasPrefix(in.Text, r.Text+"\n\n[Done by hand since my last message: ")) {
		return threads.ErrInvalid
	}
	// Retrying one queued send must not start a second run or repost the text.
	in.messageKey = fmt.Sprintf("console-%x", sha256.Sum256([]byte(who.Subject+"\x00"+r.Key)))[:56]
	return nil
}

// Keep only an opaque fingerprint and a receipt. A crashed write is ambiguous
// and must never be replayed just because the provider acknowledgement was lost.
type relayReceipt struct {
	Digest, Status string
	At             time.Time
}

func relayKey(who auth.Principal, id, mid string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(who.Subject+"\x00"+id+"\x00"+mid)))
}

func (p *Platform) RelayStatus(who auth.Principal, id, mid string) string {
	it, err := p.relayReceipts.Lookup(who.Tenant, relayKey(who, id, mid))
	if err != nil || it.Value.Status == "pending" && p.now().Sub(it.Value.At) > time.Minute {
		return "unconfirmed"
	}
	return it.Value.Status
}

func (p *Platform) queueRelay(who auth.Principal, id string, r ConsoleRelay, posted Posted) string {
	m := posted.Message
	if m.By != who.Subject || m.Via != threads.ViaConsole || m.ID == "" || m.Thread != id {
		return "blocked"
	}
	if posted.Repeated {
		return p.RelayStatus(who, id, m.ID)
	}
	key := relayKey(who, id, m.ID)
	r.Retry = ""
	receipt := relayReceipt{Digest: relayDigest(r), Status: "pending", At: p.now()}
	_, err := p.relayReceipts.Update(who.Tenant, key, func(old relayReceipt, exists bool) (relayReceipt, error) {
		if exists && (old.Digest != receipt.Digest || old.Status != "blocked" && old.Status != "connect") {
			return old, ErrForbidden
		}
		return receipt, nil
	})
	if err != nil {
		return p.RelayStatus(who, id, m.ID)
	}
	finish := func(status string) string {
		receipt.Status = status
		if err := p.relayReceipts.Put(who.Tenant, key, receipt); err != nil {
			return "unconfirmed"
		}
		return status
	}
	select {
	case p.relaySlots <- struct{}{}:
	default:
		return finish("blocked")
	}
	p.relayWork.Add(1)
	go func() {
		defer p.relayWork.Done()
		defer func() { <-p.relaySlots }()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		finish(p.relayConsole(ctx, who, id, r, posted))
	}()
	return "pending"
}

var repoPath = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]*/[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)
var issuePath = regexp.MustCompile(`^(pull|issues)/[1-9][0-9]*$`)

// The console already accepted this turn. An unavailable integration must
// never turn it into a retry of the agent run.
func (p *Platform) relayConsole(ctx context.Context, who auth.Principal, id string, r ConsoleRelay, posted Posted) string {
	if posted.Repeated {
		return "unconfirmed"
	}
	if posted.Message.By != who.Subject || posted.Message.Via != threads.ViaConsole || posted.Message.ID == "" {
		return "blocked"
	}
	th, err := p.SessionRecord(ctx, who, id)
	if err != nil || th.Surface == nil || *th.Surface != r.Destination || th.Session == nil || th.ReadOnly || th.Archive != nil || th.Fork != nil || !sessionOf(th, who.Subject) || p.MayPost(who, Place{Project: th.Project, Thread: id}) != nil {
		return "blocked"
	}
	sf := *th.Surface
	c, err := p.Clients.Get(who.Tenant, sf.Client)
	if err != nil || !c.Enabled || !c.AllowsOutcomes() {
		return "blocked"
	}
	provider, team := GitHubAccount, ""
	switch c.Surface {
	case clients.Slack:
		if c.Slack == nil || c.Identity.Team == "" || sf.TS == "" || th.Session.Parent != surfacePlace(c.Identity.Team, sf.Channel, sf.TS) ||
			!c.AllowsAction("slack_post_message") || !slices.Contains(c.Slack.ActionChannels, sf.Channel) {
			return "blocked"
		}
		if d, bound := p.bridgeDirection(c, sf.Channel); bound {
			ch, ok := p.Projects.BoundTo(c.Tenant, c.ID, sf.Channel)
			if !d.AllowsOutcomes() || !ok || ch.Project != th.Project {
				return "blocked"
			}
		}
		provider, team = SlackAccount, c.Identity.Team
	case clients.GitHub:
		if c.GitHub == nil || !c.AllowsAction("github_comment") || !slices.ContainsFunc(c.GitHub.ActionRepositories, func(repo string) bool { return strings.EqualFold(repo, sf.Channel) }) ||
			(!strings.HasPrefix(sf.TS, "issues/") && !strings.HasPrefix(sf.TS, "pull/")) || th.Session.Parent != "github://"+sf.Channel+"/"+sf.TS {
			return "blocked"
		}
		if !repoPath.MatchString(sf.Channel) || !issuePath.MatchString(sf.TS) {
			return "blocked"
		}
	default:
		return "blocked"
	}

	surface, _ := accountSurface(provider)
	account, err := p.Accounts.Of(who.Tenant, surface, who.Subject)
	if err != nil || account.Team != team || p.ConnectionAuth == nil {
		return "connect"
	}
	grant := postingID(account)
	token, err := p.ConnectionAuth.PostingToken(ctx, who.Tenant, who.Subject, provider, grant)
	if err != nil || token == "" {
		return "connect"
	}
	current, err := p.Accounts.Of(who.Tenant, surface, who.Subject)
	if err != nil || postingID(current) != grant {
		return "blocked"
	}
	live, err := p.Clients.Get(who.Tenant, c.ID)
	if err != nil || live.Version != c.Version || !live.Enabled {
		return "blocked"
	}
	attempt, err := p.BeginAudit(who, audit.Change{Action: "session.relay", Resource: "session", ID: id, Subject: who.Subject, Route: "POST /api/v1/sessions/{id}/messages", Rule: string(auth.RunsWrite)})
	if err != nil {
		return "blocked"
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	err = p.postAsPerson(ctx, c, sf, r.Text, token)
	if completion := attempt.Finish(err); completion != nil {
		p.LogAuditCompletionFailure(completion)
	}
	if err != nil {
		return "unconfirmed"
	}
	return "sent"
}

func (p *Platform) postAsPerson(ctx context.Context, c clients.Client, sf threads.Surface, text, token string) error {
	var endpoint string
	var payload map[string]any
	var httpClient *http.Client
	status := http.StatusOK
	if c.Surface == clients.Slack {
		endpoint = "https://slack.com/api/chat.postMessage"
		text = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(text)
		payload = map[string]any{"channel": sf.Channel, "thread_ts": sf.TS, "text": text, "unfurl_links": false, "unfurl_media": false, "metadata": map[string]any{"event_type": "humagen_console_reply", "event_payload": map[string]string{"origin": "console"}}}
		httpClient = guarded(p.clientHTTP(), p.guardFor(c), slack.Classifier{})
	} else {
		_, number, _ := strings.Cut(sf.TS, "/")
		endpoint = "https://api.github.com/repos/" + sf.Channel + "/issues/" + number + "/comments"
		payload = map[string]any{"body": text}
		status = http.StatusCreated
		httpClient = guarded(p.clientHTTP(), p.guardFor(c), github.Classifier{})
	}
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	raw, err := json.Marshal(payload)
	if err != nil {
		return ErrForbidden
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return ErrForbidden
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := httpClient.Do(req)
	if err != nil {
		return ErrForbidden
	}
	defer resp.Body.Close()
	var result struct {
		OK          bool
		TS, Channel string
		ID          int64
	}
	if resp.StatusCode != status || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result) != nil {
		return ErrForbidden
	}
	if c.Surface == clients.Slack {
		if !result.OK || result.TS == "" || result.Channel != sf.Channel {
			return ErrForbidden
		}
	} else if result.ID <= 0 {
		return ErrForbidden
	}
	return nil
}

func relayDigest(r ConsoleRelay) string {
	raw, _ := json.Marshal(r)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}
