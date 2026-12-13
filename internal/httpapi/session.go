package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/authz"
	"github.com/urmzd/humagen/pkg/people"
	"github.com/urmzd/humagen/pkg/state"
)

const (
	loginTTL = 10 * time.Minute
	// maxReturn bounds the page a sign-in comes back to, which a sign-in in
	// flight keeps: anyone may start one, and a longer one goes to "/".
	maxReturn = 2 << 10
)

// Authn authenticates requests using OIDC, Tailscale Serve, Identity-Aware
// Proxy or development auth.
//
// A browser never holds a token. Sign-in runs the authorization code flow with
// PKCE on the server, and the browser gets an opaque, HttpOnly session cookie.
// Machines, and people using a CLI, send an access token as a bearer.
type Authn struct {
	// Dev, when set, is who every request is. It exists so the platform can
	// be previewed before an identity provider is configured, and the server
	// refuses to start with it on anything but a loopback address.
	Dev *auth.Principal
	// DevName is the name `git config user.name` gives where a server with
	// Dev runs, read once at start. Set up offers it to the developer as the
	// display name to keep (GET /api/me suggested_name). Empty when git
	// has none, and unused without Dev.
	DevName       string
	proxy         *proxyAuth
	primary       *primarySignIn
	localMachines localMachines

	Verifier *auth.Verifier
	OAuth    *oauth2.Config
	// Secure marks cookies Secure and gives them the __Host- prefix. It is
	// true whenever the public URL is https.
	Secure bool
	// console is whether this server serves the web console, so a browser
	// whose sign-in did not finish is shown why on the console's sign-in card
	// (signInProblem) rather than on a page of plain text.
	console bool

	now func() time.Time

	mu sync.Mutex
	// kept holds browser sessions and sign-ins in flight (signins.go): in
	// this process's memory until KeepSignInsIn names the shared store.
	kept *signIns
}

// KeepSignInsIn keeps browser sessions and sign-ins in flight in st, which
// every server process shares, so a person stays signed in across deploys,
// restarts and replicas. A nil st keeps them in this process's memory. Call
// it before the server serves.
func (a *Authn) KeepSignInsIn(st state.Store) {
	if st == nil {
		st = state.NewMemory()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.kept = newSignIns(st)
}

func (a *Authn) signIns() *signIns {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.kept == nil {
		a.kept = newSignIns(state.NewMemory())
	}
	return a.kept
}

// login is one sign-in in flight, kept under its state parameter.
type login struct {
	Credential *credentialChallenge `json:"credential,omitempty"`
	Started    time.Time            `json:"started"`
	Nonce      string               `json:"nonce"`
	Verifier   string               `json:"verifier"`
	ReturnTo   string               `json:"return_to"`
	Expires    time.Time            `json:"expires"`
}

// NewAuthn returns an authenticator for a verified identity provider.
// publicURL is where browsers reach this server, and scopes are what sign-in
// asks the provider for.
func NewAuthn(v *auth.Verifier, clientID, clientSecret, publicURL string, scopes []string) (*Authn, error) {
	u, err := url.Parse(publicURL)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("httpapi: public url %q is not a url", publicURL)
	}
	loopback := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"
	if u.Scheme != "https" && !loopback {
		return nil, fmt.Errorf("httpapi: public url %q must be https, or sessions would cross the network in the clear", publicURL)
	}
	if clientSecret == "" {
		return nil, errors.New("httpapi: sign-in needs a client secret")
	}
	return &Authn{
		Verifier: v,
		OAuth: &oauth2.Config{
			ClientID:     clientID,
			ClientSecret: clientSecret,
			Endpoint:     v.Provider().Endpoint(),
			RedirectURL:  strings.TrimSuffix(publicURL, "/") + "/auth/callback",
			Scopes:       scopes,
		},
		Secure: u.Scheme == "https",
	}, nil
}

func (a *Authn) clock() time.Time {
	if a.now != nil {
		return a.now()
	}
	return time.Now()
}

func (a *Authn) cookieName(base string) string {
	if a.Secure {
		return "__Host-" + base
	}
	return base
}

func (a *Authn) setCookie(w http.ResponseWriter, base, value string, ttl time.Duration) {
	c := &http.Cookie{
		Name:     a.cookieName(base),
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   a.Secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(ttl.Seconds()),
	}
	if ttl <= 0 {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func token() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("httpapi: no randomness: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// UsePrimarySignIn binds verified people to persistent IDs before they reach a route.
func (a *Authn) UsePrimarySignIn(store *people.Store) {
	issuer := ""
	switch {
	case a.Verifier != nil:
		issuer = a.Verifier.Issuer()
	case a.proxy != nil && a.proxy.reason == "iap":
		issuer = googleOIDCIssuer
	}
	a.primary = &primarySignIn{issuer: issuer, store: store}
}

type primarySignIn struct {
	issuer string
	store  *people.Store
}

func (a *Authn) bindPerson(ctx context.Context, who auth.Principal) (auth.Principal, error) {
	if a.primary == nil {
		return who, nil
	}
	if who.Kind == auth.Machine && !strings.HasPrefix(who.Subject, "person:") {
		return who, nil
	}
	if who.Kind != auth.User || a.primary.store == nil {
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	issuer, subject := a.primary.issuer, who.Subject
	if a.proxy != nil {
		var ok bool
		subject, ok = strings.CutPrefix(subject, "iap:accounts.google.com:")
		if !ok {
			return auth.Principal{}, auth.ErrUnauthenticated
		}
	}
	id, err := a.primary.store.SignIn(ctx, who.Tenant, issuer, subject)
	if err != nil {
		return auth.Principal{}, err
	}
	policy := who.Policy()
	person := auth.Principal{Subject: id, Tenant: who.Tenant, Kind: auth.User, Name: who.Name, Email: who.Email,
		Roles: policy.Roles(authz.Identity{Tenant: who.Tenant, Subject: id})}
	return person.WithPolicy(policy), nil
}

// Authenticate identifies the caller, or returns auth.ErrUnauthenticated.
func (a *Authn) Authenticate(r *http.Request) (auth.Principal, error) {
	who, err := a.verified(r)
	if err != nil {
		return auth.Principal{}, err
	}
	return a.bindPerson(r.Context(), who)
}

func (a *Authn) verified(r *http.Request) (auth.Principal, error) {
	if onMachineListener(r.Context()) {
		return a.localMachines.authenticate(r)
	}
	if a.Dev != nil {
		return *a.Dev, nil
	}
	if a.proxy != nil {
		return a.proxy.authenticate(r)
	}
	if h := r.Header.Get("Authorization"); h != "" {
		raw, ok := strings.CutPrefix(h, "Bearer ")
		if !ok {
			return auth.Principal{}, fmt.Errorf("%w: unsupported authorization scheme", auth.ErrUnauthenticated)
		}
		if a.Verifier == nil {
			return auth.Principal{}, auth.ErrUnauthenticated
		}
		who, err := a.Verifier.Bearer(r.Context(), raw)
		if err != nil {
			return auth.Principal{}, err
		}
		if a.primary != nil && (who.Kind != auth.Machine || len(who.Scopes) == 0) {
			return auth.Principal{}, auth.ErrUnauthenticated
		}
		return who, nil
	}
	c, err := r.Cookie(a.cookieName("humagen_session"))
	if err != nil || a.Verifier == nil {
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	s, err := a.signIns().session(c.Value, a.clock())
	if err != nil {
		return auth.Principal{}, err
	}
	return a.Verifier.Recall(s.Who)
}

// handleLogin starts a sign-in and redirects to the identity provider.
func (a *Authn) handleLogin(w http.ResponseWriter, r *http.Request) {
	if a.proxy != nil {
		a.proxyLogin(w, r)
		return
	}
	if a.Dev != nil {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	to, err := a.loginURL(w, login{ReturnTo: safeReturn(r.URL.Query().Get("return_to"))})
	if err != nil {
		a.signInProblem(w, r, "unavailable", "sign-in is unavailable, try again", http.StatusServiceUnavailable)
		return
	}
	http.Redirect(w, r, to, http.StatusFound)
}

// loginURL records the challenge before returning the configured issuer URL.
func (a *Authn) loginURL(w http.ResponseWriter, l login) (string, error) {
	l.Nonce, l.Verifier = token(), oauth2.GenerateVerifier()
	l.Started = a.clock()
	l.Expires = l.Started.Add(loginTTL)
	state, err := a.signIns().begin(l)
	if err != nil {
		return "", err
	}
	a.setCookie(w, "humagen_login", state, loginTTL)
	opts := []oauth2.AuthCodeOption{oauth2.SetAuthURLParam("nonce", l.Nonce), oauth2.S256ChallengeOption(l.Verifier)}
	if l.Credential != nil {
		opts = append(opts, credentialLoginOptions(a.Verifier.Issuer())...)
	}
	return a.OAuth.AuthCodeURL(state, opts...), nil
}

// handleCallback finishes a sign-in.
func (a *Authn) handleCallback(w http.ResponseWriter, r *http.Request) {
	if a.proxy != nil {
		pageProblem(w, r, http.StatusBadRequest, "no_callback", a.proxy.name+" sign-in has no callback")
		return
	}
	if a.Dev != nil {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	q := r.URL.Query()
	state := q.Get("state")
	c, err := r.Cookie(a.cookieName("humagen_login"))
	a.setCookie(w, "humagen_login", "", 0)
	if err != nil || state == "" || subtle.ConstantTimeCompare([]byte(c.Value), []byte(state)) != 1 {
		a.signInProblem(w, r, "elsewhere", "sign-in was not started from this browser", http.StatusBadRequest)
		return
	}
	l, ok, err := a.signIns().finish(state)
	if err != nil {
		a.signInProblem(w, r, "unavailable", "sign-in is unavailable, try again", http.StatusServiceUnavailable)
		return
	}
	if !ok || a.clock().After(l.Expires) {
		a.signInProblem(w, r, "expired", "sign-in expired, start again", http.StatusBadRequest)
		return
	}
	if q.Get("error") != "" {
		// The provider's description is not echoed: it is attacker-reachable
		// through a crafted link.
		a.signInProblem(w, r, "refused", "the identity provider refused the sign-in", http.StatusForbidden)
		return
	}

	who, kept, err := a.exchange(r.Context(), q.Get("code"), l)
	if err != nil {
		if l.Credential != nil && a.Verifier.Issuer() == googleOIDCIssuer &&
			a.console && strings.Contains(r.Header.Get("Accept"), "text/html") {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			http.Redirect(w, r, "/settings/plugins?connection_signin=google", http.StatusSeeOther)
			return
		}
		a.signInProblem(w, r, "unverified", "sign-in could not be verified", http.StatusForbidden)
		return
	}
	if l.Credential != nil {
		a.finishCredentialChallenge(w, r, who, l.Credential)
		return
	}
	if _, err := a.bindPerson(r.Context(), who); err != nil {
		pageProblem(w, r, http.StatusServiceUnavailable, "sign_in_unavailable", "sign-in could not be recorded")
		return
	}
	id, err := a.signIns().start(kept, a.clock())
	if err != nil {
		a.signInProblem(w, r, "unavailable", "sign-in could not be recorded", http.StatusServiceUnavailable)
		return
	}
	a.setCookie(w, "humagen_session", id, sessionMost)
	http.Redirect(w, r, l.ReturnTo, http.StatusFound)
}

// exchange redeems a sign-in's code for the person, and what a session
// keeps of them. A credential's fresh sign-in makes no session and keeps
// nothing.
func (a *Authn) exchange(ctx context.Context, code string, l login) (auth.Principal, auth.Kept, error) {
	tok, err := a.OAuth.Exchange(ctx, code, oauth2.VerifierOption(l.Verifier))
	if err != nil {
		return auth.Principal{}, auth.Kept{}, err
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return auth.Principal{}, auth.Kept{}, errors.New("httpapi: provider returned no id token")
	}
	if l.Credential != nil {
		who, err := a.Verifier.FreshIDToken(ctx, raw, l.Nonce, l.Started, a.clock())
		return who, auth.Kept{}, err
	}
	return a.Verifier.SignIn(ctx, raw, l.Nonce)
}

// handleLogout ends the session. The browser forgets its cookie whatever
// the store answers; a session the store could not remove is refused with
// 503, and ends at its time.
func (a *Authn) handleLogout(w http.ResponseWriter, r *http.Request) {
	a.setCookie(w, "humagen_session", "", 0)
	if c, err := r.Cookie(a.cookieName("humagen_session")); err == nil {
		if err := a.signIns().end(c.Value); err != nil {
			pageProblem(w, r, http.StatusServiceUnavailable, "session_not_removed", "the session could not be removed; this browser is signed out")
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// signInProblem tells a person why their sign-in did not finish. A browser
// goes to the console's root, where the console shows the sign-in card with
// the reason and the way to start again (apps/console: SignedOut). Never back to
// the page it came from: that page may be one that sends a person who is not
// signed in to sign-in again (a session or alert link), and a refusal there
// would go round for ever. Any other caller, and a server that serves no
// console, gets the reason with the status (pageProblem), under the code
// sign_in_ and the reason. code names the reason to the console; it says
// nothing a crafted link could not already say.
func (a *Authn) signInProblem(w http.ResponseWriter, r *http.Request, code, text string, status int) {
	if !a.console || r.Method != http.MethodGet || !strings.Contains(r.Header.Get("Accept"), "text/html") {
		pageProblem(w, r, status, "sign_in_"+code, text)
		return
	}
	http.Redirect(w, r, "/?signin="+url.QueryEscape(code), http.StatusSeeOther)
}

// safeReturn keeps a post-sign-in redirect on this site. Anything that is not a
// plain local path becomes "/", so sign-in cannot be used to bounce a person to
// another origin, and so does a path longer than maxReturn.
//
// It checks what the browser will read, not only what was asked: a browser
// drops tabs and newlines from an address and reads a backslash as a slash,
// so "/\t/evil.test" would leave as "//evil.test". Any control character or
// backslash is refused, the path must parse as a path on this site alone, and
// it must not start with two slashes once an encoded slash or backslash in it
// is decoded. The value returned is the one that was checked, unchanged.
func safeReturn(p string) string {
	if len(p) > maxReturn || !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") ||
		strings.ContainsFunc(p, func(c rune) bool { return c < 0x20 || c == 0x7f || c == '\\' }) {
		return "/"
	}
	u, err := url.Parse(p)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" {
		return "/"
	}
	// http.Redirect sends the path cleaned of dot segments, so that is
	// checked too: "/a/../%2F/evil.test" leaves as "/%2F/evil.test".
	for _, sent := range []string{u.EscapedPath(), path.Clean(u.EscapedPath())} {
		d, err := url.PathUnescape(sent)
		if err != nil || strings.HasPrefix(d, "//") || strings.HasPrefix(d, "/\\") ||
			strings.ContainsFunc(d, func(c rune) bool { return c < 0x20 || c == 0x7f }) {
			return "/"
		}
	}
	return p
}

// pageProblem answers a failure of a sign-in route. A browser that asked for
// a page shows a person the words, so it gets them as plain text; any other
// caller gets problem details with code.
func pageProblem(w http.ResponseWriter, r *http.Request, status int, code, text string) {
	if strings.Contains(r.Header.Get("Accept"), "text/html") {
		http.Error(w, text, status)
		return
	}
	failCode(w, status, code, text)
}
