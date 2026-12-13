package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/urmzd/humagen/pkg/auth"
)

// proxyAuth trusts a proxy on this host that signs people in: Tailscale Serve
// or Google Cloud Identity-Aware Proxy, reached through a proxy in the same
// pod. Local processes must be trusted: loopback prevents remote callers from
// reaching the listener, but does not authenticate the local process making
// the request. A process the server starts itself is the one caller that is
// not a person: it presents the token MintMachine made for it.
type proxyAuth struct {
	// name is the proxy as people know it, and hint what a person refused
	// is told to do. reason names the refusal to the console, which shows a
	// browser its own line for it (signInProblem).
	name   string
	hint   string
	reason string
	tenant string
	host   string
	policy *auth.Policy
	// person identifies the person the proxy vouched for. The peer is already
	// known to be loopback and the Host to be the public one.
	person func(*http.Request) (auth.Principal, error)
	// ready reports whether people can sign in now; nil is always.
	ready func(context.Context) error
}

// proxyMarks are the header prefixes, lower case, that only a signing-in
// proxy sets: Tailscale Serve's and IAP's. A request carrying one came
// through a proxy, so it is never a process this server started, whichever
// proxy this server trusts.
var proxyMarks = []string{"tailscale-", "x-goog-iap-", "x-goog-authenticated-"}

// localMachines holds credentials for child processes.
type localMachines struct {
	mu     sync.RWMutex
	tokens []localMachine
}

// localMachine holds a principal and the hash of its token.
type localMachine struct {
	hash [sha256.Size]byte
	who  auth.Principal
}

// newProxyAuth checks what every proxied sign-in needs: a loopback listener,
// an HTTPS public origin and a tenant. flag names the mode in errors.
func newProxyAuth(flag, addr, publicURL, tenant string) (*proxyAuth, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || (host != "localhost" && !net.ParseIP(host).IsLoopback()) {
		return nil, fmt.Errorf("-auth=%s requires a loopback listener, not %q", flag, addr)
	}
	u, err := url.Parse(publicURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, fmt.Errorf("-auth=%s requires an HTTPS origin as -public-url", flag)
	}
	if tenant == "" {
		return nil, fmt.Errorf("-auth=%s requires a tenant", flag)
	}
	return &proxyAuth{tenant: tenant, host: normalHost(u.Host)}, nil
}

// MintMachine makes a credential for a process this server starts itself,
// such as the Slack app, which cannot sign in through the proxy. It returns a
// new random token that authenticates as a machine with exactly these scopes
// and no role, for as long as this process lives. The token is accepted only
// from a loopback peer that did not come through the proxy (see machine). The
// caller hands it to its child and writes it nowhere.
func (a *Authn) MintMachine(tenant, subject, name string, scopes []auth.Permission) (string, error) {
	var policy *auth.Policy
	switch {
	case a.proxy != nil:
		policy = a.proxy.policy
	case a.Verifier != nil && a.Dev == nil:
		policy = a.Verifier.Policy()
	default:
		return "", errors.New("httpapi: local machine credentials require an authenticated server")
	}
	if tenant == "" || subject == "" {
		return "", errors.New("httpapi: a machine needs a tenant and a subject")
	}
	who := auth.Principal{Subject: subject, Tenant: tenant, Kind: auth.Machine, Name: name,
		Scopes: append([]auth.Permission(nil), scopes...)}.WithPolicy(policy)
	t := &a.localMachines
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, m := range t.tokens {
		if m.who.Tenant == tenant && m.who.Subject == subject {
			return "", fmt.Errorf("httpapi: machine %q of %q already has a credential", subject, tenant)
		}
	}
	tok := token()
	t.tokens = append(t.tokens, localMachine{hash: sha256.Sum256([]byte(tok)), who: who})
	return tok, nil
}

func (t *proxyAuth) authenticate(r *http.Request) (auth.Principal, error) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	// The listener the proxy forwards to takes people only.
	if _, ok := r.Header["Authorization"]; ok {
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	if normalHost(r.Host) != t.host {
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	return t.person(r)
}

// SignInReady reports whether sign-in can let anyone in now: under IAP,
// whether a fresh key set is held. It is a readiness check, never a liveness
// one: a server waiting for Google's keys is alive. Nil in every other mode.
func (a *Authn) SignInReady(ctx context.Context) error {
	if a.proxy == nil || a.proxy.ready == nil {
		return nil
	}
	return a.proxy.ready(ctx)
}

// machineRoutes are the API patterns, exactly as the server registers them,
// that the Slack app calls (apps/slack/src/humagen.ts and the adapter's inbox
// transport, packages/adapter/src/mail.ts), and the only ones the machine
// listener serves: a route its token's scopes would allow but the app never
// calls is not served there.
var machineRoutes = []string{
	"GET /api/me",
	"GET /api/me/credentials",
	"PUT /api/me/credentials/{provider}",
	"DELETE /api/me/credentials/{provider}",
	"GET /api/agents",
	"GET /api/clients/{id}",
	"GET /api/clients/{id}/accounts/{account}",
	"GET /api/clients/{id}/bindings",
	"GET /api/clients/{id}/delivery",
	"POST /api/runs",
	"GET /api/runs/{id}",
	"POST /api/runs/{id}/stop",
	"PUT /api/runs/{id}/feedback",
	"POST /api/runs/{id}/questions/{question}/answer",
	"POST /api/runs/{id}/answers",
	"POST /api/threads",
	"GET /api/threads/{id}",
	"PUT /api/threads/{id}/approval",
	"POST /api/sessions",
	"GET /api/inbox",
	"POST /api/inbox/marks",
	"POST /api/inbox/read-all",
	"GET /api/inbox/{id}",
	"POST /api/inbox/{id}/read",
	"POST /api/inbox/{id}/dismiss",
	"POST /api/inbox/{id}/unhide",
	"POST /api/inbox/{id}/snooze",
	"POST /api/inbox/{id}/parts/{part}/resolve",
	"PUT /api/inbox/{id}/deliveries/{client}",
	"GET /api/projects",
	"GET /api/projects/{name}/inbox",
	"GET /api/events",
}

// machineServer is the machine listener's handler over the server's routes:
// a request is served only when the pattern routes picks for it, as the
// server itself would, is one of machineRoutes, and only for a process this
// server started, authenticated by the token MintMachine made before anything
// else runs. The console, the probes, the sign-in routes, the signed webhooks
// and every other API route are not served there.
func (a *Authn) machineServer(routes *http.ServeMux, api http.Handler) http.Handler {
	return MachineListener(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := routes.Handler(r); !slices.Contains(machineRoutes, pattern) {
			failCode(w, http.StatusNotFound, codeNoSuchRoute, "no such route")
			return
		}
		if who, err := a.Authenticate(r); err != nil || who.Kind != auth.Machine {
			fail(w, http.StatusUnauthorized, "a process this server started signs in here with its token")
			return
		}
		api.ServeHTTP(w, r)
	}))
}

// machineListenerKey marks a request that came in on the machine listener.
type machineListenerKey struct{}

// MachineListener serves h as the machine listener: the loopback listener,
// apart from the one the signing-in proxy forwards to, where processes this
// server started call it with the token MintMachine made. Serve it on a
// loopback address the proxy is never pointed at.
func MachineListener(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), machineListenerKey{}, true)))
	})
}

func onMachineListener(ctx context.Context) bool {
	on, _ := ctx.Value(machineListenerKey{}).(bool)
	return on
}

// authenticate identifies a process this server started by the token
// MintMachine gave it. The peer must be loopback. A request
// that came through the proxy is refused whatever it carries: it has one of
// the proxy's headers, or it names the public host, where the child calls this
// server at its loopback address. Every other credential is refused as it
// always was.
func (t *localMachines) authenticate(r *http.Request) (auth.Principal, error) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	for key := range r.Header {
		k := strings.ToLower(key)
		for _, mark := range proxyMarks {
			if strings.HasPrefix(k, mark) {
				return auth.Principal{}, auth.ErrUnauthenticated
			}
		}
	}
	values := r.Header.Values("Authorization")
	if len(values) != 1 || !loopbackHost(r.Host) {
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	raw, ok := strings.CutPrefix(values[0], "Bearer ")
	if !ok || raw == "" {
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	// Hashes are compared, each in constant time and all of them, so neither
	// a token's bytes nor which machine it is shows in how long this takes.
	sum := sha256.Sum256([]byte(raw))
	var who auth.Principal
	found := 0
	t.mu.RLock()
	defer t.mu.RUnlock()
	for _, m := range t.tokens {
		if subtle.ConstantTimeCompare(sum[:], m.hash[:]) == 1 {
			who, found = m.who, 1
		}
	}
	if found != 1 {
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	return who, nil
}

// normalHost is a Host as compared with the public URL's: the hostname in
// lower case without a trailing dot, and the port unless it is HTTPS's 443.
// The hostname and port are split first, so "host.:8443" is "host:8443".
func normalHost(hostport string) string {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		host, port = hostport, ""
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if port == "" || port == "443" {
		if strings.Contains(host, ":") {
			return "[" + strings.Trim(host, "[]") + "]"
		}
		return host
	}
	return net.JoinHostPort(strings.Trim(host, "[]"), port)
}

// loopbackHost reports whether a request's Host names this machine's loopback
// address, with or without a port.
func loopbackHost(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = strings.TrimSuffix(strings.TrimPrefix(hostport, "["), "]")
	}
	return host == "localhost" || net.ParseIP(host).IsLoopback()
}

// proxyLogin has nothing to start: the proxy already signed the person in.
func (a *Authn) proxyLogin(w http.ResponseWriter, r *http.Request) {
	if _, err := a.Authenticate(r); err != nil {
		a.signInProblem(w, r, a.proxy.reason, a.proxy.hint, http.StatusUnauthorized)
		return
	}
	http.Redirect(w, r, safeReturn(r.URL.Query().Get("return_to")), http.StatusFound)
}
