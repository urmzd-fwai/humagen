package connectionauth

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/urmzd/humagen/pkg/state"
	"golang.org/x/oauth2"
)

// PostingIdentity binds a grant to one specific link, including its generation.
type PostingIdentity struct{ User, Team, Linked string }

func postingKey(person, provider string) string {
	return recordKey("account", person, "posting-"+provider)
}

func (m *Manager) BeginPosting(ctx context.Context, tenant, person, provider, binding string, id PostingIdentity) (Authorization, error) {
	if m == nil || !identity(tenant, person) || binding == "" || len(binding) > 512 || id.User == "" || id.Linked == "" {
		return Authorization{}, ErrInvalid
	}
	p, ok := m.providers[provider]
	if !ok {
		return Authorization{}, ErrUnavailable
	}
	switch provider {
	case "slack-account":
		if p.Revoke != RevokeSlack || p.Resource != "https://slack.com/api/" || id.Team == "" {
			return Authorization{}, ErrInvalid
		}
		p.AuthorizationURL = "https://slack.com/oauth/v2/authorize"
		p.TokenURL = "https://slack.com/api/oauth.v2.access"
		p.Scopes = nil
	case "github-account":
		if p.Revoke != RevokeGitHubApp || p.Resource != "https://api.github.com/" || id.Team != "" {
			return Authorization{}, ErrInvalid
		}
	default:
		return Authorization{}, ErrInvalid
	}
	if err := m.limitPending(tenant, person, provider); err != nil {
		return Authorization{}, err
	}
	return m.begin(ctx, tenant, person, person, provider, p, binding, nil, &id)
}

// Only the nested user token belongs to the person. Ignore installation credentials.
func (m *Manager) slackPostingToken(ctx context.Context, tx transaction, code string) (*oauth2.Token, error) {
	form := url.Values{"client_id": {tx.ClientID}, "client_secret": {tx.ClientSecret}, "redirect_uri": {m.cfg.RedirectURL}, "code": {code}, "code_verifier": {tx.Verifier}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tx.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, ErrInvalid
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := m.client.Do(req)
	if err != nil {
		return nil, ErrReconnect
	}
	defer resp.Body.Close()
	var out struct {
		OK   bool
		Team struct{ ID string }
		User struct {
			ID, Scope string
			Token     string `json:"access_token"`
			Kind      string `json:"token_type"`
			Expires   int64  `json:"expires_in"`
			Refresh   string `json:"refresh_token"`
		} `json:"authed_user"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, MaxIdentity)).Decode(&out) != nil || !out.OK || out.User.Token == "" {
		return nil, ErrReconnect
	}
	u := out.User
	if u.Kind != "user" || out.Team.ID != tx.Posting.Team || u.ID != tx.Posting.User || !strings.Contains(","+u.Scope+",", ",chat:write,") {
		m.revoke(ctx, tx, u.Token)
		return nil, ErrReconnect
	}
	tok := &oauth2.Token{AccessToken: u.Token, TokenType: "Bearer", RefreshToken: u.Refresh}
	if u.Expires > 0 {
		tok.Expiry = m.now().Add(time.Duration(u.Expires) * time.Second)
	}
	return tok, nil
}

// CompletePosting handles only a posting transaction. Ordinary sign-ins still
// revoke their identity token without saving it.
func (m *Manager) CompletePosting(ctx context.Context, tenant, person, provider, nonce, code, binding string, linked func(PostingIdentity) bool) (bool, error) {
	if m == nil || binding == "" || len(nonce) > maxState {
		return false, ErrInvalid
	}
	_, pending, ok, err := m.boundByState(tenant, nonce)
	if err != nil || !ok || pending.Transaction.Posting == nil {
		return false, err
	}
	tx, tok, _, err := m.exchange(ctx, tenant, person, person, provider, nonce, code, binding)
	if err != nil {
		return true, err
	}
	saved := false
	defer func() {
		if !saved {
			m.revoke(ctx, tx, tok.AccessToken)
		}
	}()
	if tx.Posting == nil || !linked(*tx.Posting) {
		return true, ErrReconnect
	}
	if provider == "github-account" {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/user", nil)
		if err != nil {
			return true, ErrInvalid
		}
		req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
		resp, err := m.client.Do(req)
		if err != nil {
			return true, ErrReconnect
		}
		defer resp.Body.Close()
		var user struct {
			ID   int64
			Type string
		}
		if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, MaxIdentity)).Decode(&user) != nil || user.Type != "User" || user.ID < 1 || strconv.FormatInt(user.ID, 10) != tx.Posting.User {
			return true, ErrReconnect
		}
	}
	key := postingKey(person, provider)
	encoded, err := m.seal(tenant, key, account{Transaction: tx, Token: *tok})
	if err != nil {
		return true, err
	}
	err = state.Retry(func() error {
		b := m.records.Batch()
		if err := m.changeAccount(b, tenant, key, &encoded); err != nil {
			return err
		}
		if !linked(*tx.Posting) {
			return ErrReconnect
		}
		return b.Commit()
	})
	saved = err == nil
	return true, err
}

func (m *Manager) PostingEnabled(tenant, person, provider string, id PostingIdentity) bool {
	if m == nil {
		return false
	}
	key := postingKey(person, provider)
	item, err := m.records.Lookup(tenant, key)
	var a account
	return err == nil && m.open(tenant, key, item.Value, &a) == nil && a.Transaction.Posting != nil && *a.Transaction.Posting == id && !a.Rejected && (a.Token.Expiry.IsZero() || a.Token.Expiry.After(m.now()) || a.Token.RefreshToken != "")
}

// PostingToken is separate from generic tool credentials. Recheck the link
// after the refresh lease in case a different account replaced the grant.
func (m *Manager) PostingToken(ctx context.Context, tenant, person, provider string, id PostingIdentity) (string, error) {
	if !m.PostingEnabled(tenant, person, provider, id) {
		return "", ErrReconnect
	}
	key := postingKey(person, provider)
	token, err := m.waitToken(ctx, tenant, person, provider, key, false)
	if err != nil {
		return "", err
	}
	item, err := m.records.Lookup(tenant, key)
	var a account
	if err != nil || m.open(tenant, key, item.Value, &a) != nil || a.Transaction.Posting == nil || *a.Transaction.Posting != id || a.Token.AccessToken != token || a.Rejected {
		return "", ErrReconnect
	}
	return token, nil
}
