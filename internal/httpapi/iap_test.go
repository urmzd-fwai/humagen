package httpapi

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/urmzd/humagen/pkg/auth"
)

const (
	iapOrigin   = "https://platform.example.com"
	iapAudience = "/projects/123/global/backendServices/456"
	iapSub      = "accounts.google.com:1234"
)

var iapNow = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

// testClock is a clock a test moves.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *testClock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// iapStandIn is a stand-in for Google's IAP key endpoint: it serves the
// public halves of the keys it holds, by id, and counts its reads.
type iapStandIn struct {
	key, stranger *ecdsa.PrivateKey
	url           string
	reads         atomic.Int32
	down          atomic.Bool

	mu     sync.Mutex
	served map[string]*ecdsa.PrivateKey
}

func newIAPStandIn(t *testing.T) *iapStandIn {
	t.Helper()
	s := &iapStandIn{key: newP256(t), stranger: newP256(t)}
	s.served = map[string]*ecdsa.PrivateKey{"k1": s.key}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.reads.Add(1)
		if s.down.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		s.mu.Lock()
		var set jose.JSONWebKeySet
		for kid, k := range s.served {
			set.Keys = append(set.Keys, jose.JSONWebKey{Key: &k.PublicKey, KeyID: kid, Algorithm: "ES256", Use: "sig"})
		}
		s.mu.Unlock()
		_ = json.NewEncoder(w).Encode(set)
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

func (s *iapStandIn) serve(kid string, k *ecdsa.PrivateKey) {
	s.mu.Lock()
	s.served[kid] = k
	s.mu.Unlock()
}

func newP256(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// iapClaims are IAP's claims for hello@urmzd.com at iapNow.
func iapClaims() map[string]any {
	return map[string]any{
		"iss":   IAPIssuer,
		"aud":   iapAudience,
		"sub":   iapSub,
		"email": "hello@urmzd.com",
		"hd":    "urmzd.com",
		"iat":   iapNow.Add(-time.Minute).Unix(),
		"exp":   iapNow.Add(9 * time.Minute).Unix(),
	}
}

// signWith signs claims, changed by edit, with key under alg and kid. An
// empty kid leaves the header out.
func signWith(t *testing.T, alg jose.SignatureAlgorithm, key any, kid string, edit func(map[string]any)) string {
	t.Helper()
	claims := iapClaims()
	if edit != nil {
		edit(claims)
	}
	opts := (&jose.SignerOptions{}).WithType("JWT")
	if kid != "" {
		opts = opts.WithHeader("kid", kid)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: alg, Key: key}, opts)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := jwt.Signed(signer).Claims(claims).Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func (s *iapStandIn) sign(t *testing.T, edit func(map[string]any)) string {
	t.Helper()
	return signWith(t, jose.ES256, s.key, "k1", edit)
}

func newIAPAt(t *testing.T, s *iapStandIn, clock *testClock, domain string, pol *auth.Policy) *Authn {
	t.Helper()
	a, err := NewIAPAuthn(t.Context(), IAPConfig{
		Addr: "127.0.0.1:8080", PublicURL: iapOrigin, Tenant: "acme", Policy: pol,
		Audience: iapAudience, Domain: domain, KeysURL: s.url, FetchTimeout: time.Second,
		Now: clock.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func newIAP(t *testing.T, s *iapStandIn, domain string, pol *auth.Policy) *Authn {
	t.Helper()
	return newIAPAt(t, s, &testClock{t: iapNow}, domain, pol)
}

func iapRequest(assertions ...string) *http.Request {
	r := httptest.NewRequest("GET", iapOrigin+"/api/me", nil)
	r.RemoteAddr = "127.0.0.1:12345"
	for _, a := range assertions {
		r.Header.Add("X-Goog-Iap-Jwt-Assertion", a)
	}
	return r
}

func refused(t *testing.T, a *Authn, cases map[string]*http.Request) {
	t.Helper()
	for name, r := range cases {
		if who, err := a.Authenticate(r); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Errorf("%s: let in %+v, %v", name, who, err)
		}
	}
}

func TestIAPVerifiesTheAssertion(t *testing.T) {
	pol, err := auth.ParsePolicy("iap", `
role viewer { allow read on * }
grant viewer to subject "iap:accounts.google.com:1234"
`)
	if err != nil {
		t.Fatal(err)
	}
	s := newIAPStandIn(t)
	a := newIAP(t, s, "urmzd.com", pol)
	good := s.sign(t, nil)

	who, err := a.Authenticate(iapRequest(good))
	if err != nil || who.Subject != "iap:accounts.google.com:1234" || who.Email != "hello@urmzd.com" || who.Name != "" ||
		who.Tenant != "acme" || who.Kind != auth.User || !who.Can(auth.RunsRead) || who.Can(auth.RunsWrite) {
		t.Fatalf("identity: %+v, %v", who, err)
	}

	edit := func(f func(map[string]any)) string { return s.sign(t, f) }
	notLoopback := iapRequest(good)
	notLoopback.RemoteAddr = "10.0.0.7:4444"
	otherHost := iapRequest(good)
	otherHost.Host = "evil.example.com"
	unsignedOnly := iapRequest()
	unsignedOnly.Header.Set("X-Goog-Authenticated-User-Email", "accounts.google.com:hello@urmzd.com")
	refused(t, a, map[string]*http.Request{
		"no assertion":       iapRequest(),
		"empty assertion":    iapRequest(""),
		"two assertions":     iapRequest(good, good),
		"unsigned headers":   unsignedOnly,
		"not a jwt":          iapRequest("not.a.jwt"),
		"wrong key":          iapRequest(signWith(t, jose.ES256, s.stranger, "k1", nil)),
		"wrong audience":     iapRequest(edit(func(c map[string]any) { c["aud"] = "/projects/123/global/backendServices/999" })),
		"wrong issuer":       iapRequest(edit(func(c map[string]any) { c["iss"] = "https://accounts.google.com" })),
		"no issued at":       iapRequest(edit(func(c map[string]any) { delete(c, "iat") })),
		"no expiry":          iapRequest(edit(func(c map[string]any) { delete(c, "exp") })),
		"wrong domain":       iapRequest(edit(func(c map[string]any) { c["hd"] = "gmail.com" })),
		"no domain":          iapRequest(edit(func(c map[string]any) { delete(c, "hd") })),
		"no email":           iapRequest(edit(func(c map[string]any) { delete(c, "email") })),
		"no subject":         iapRequest(edit(func(c map[string]any) { delete(c, "sub") })),
		"email with a space": iapRequest(edit(func(c map[string]any) { c["email"] = "a b@urmzd.com" })),
		"not loopback":       notLoopback,
		"other host":         otherHost,
	})
}

// Second review, finding 1: an email-domain grant matches only an account
// Google signs hd for, with hd naming the email's domain. IAP also signs for
// personal accounts and external identities, whose address may end anywhere.
func TestIAPDomainGrantsNeedSignedHD(t *testing.T) {
	pol, err := auth.ParsePolicy("iap", `
role viewer { allow read on * }
grant viewer to email domain "urmzd.com"
`)
	if err != nil {
		t.Fatal(err)
	}
	s := newIAPStandIn(t)
	a := newIAP(t, s, "", pol)
	member, err := a.Authenticate(iapRequest(s.sign(t, nil)))
	if err != nil || !member.Can(auth.RunsRead) || member.Email != "hello@urmzd.com" {
		t.Fatalf("a urmzd.com Workspace account: %+v, %v", member, err)
	}
	for name, edit := range map[string]func(map[string]any){
		"no hd":         func(c map[string]any) { delete(c, "hd") },
		"another hd":    func(c map[string]any) { c["hd"] = "other.com" },
		"hd, not email": func(c map[string]any) { c["email"] = "hello@other.com" },
	} {
		who, err := a.Authenticate(iapRequest(s.sign(t, edit)))
		if err != nil || who.Can(auth.RunsRead) {
			t.Errorf("%s: %+v, %v", name, who, err)
		}
	}
}

// Finding 1: a person is their signed sub. Another account that later holds
// the same address does not get the first one's grants, and a grant can name
// a whole domain by verified email but never one address.
func TestIAPKeysPeopleBySubNotEmail(t *testing.T) {
	pol, err := auth.ParsePolicy("iap", `
role viewer { allow read on * }
role admin { allow * on * }
grant admin to subject "iap:accounts.google.com:1234"
grant viewer to email domain "urmzd.com"
`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := auth.ParsePolicy("iap", `role admin { allow * on * }
grant admin to email "hello@urmzd.com"
`); err == nil {
		t.Fatal("a grant to one email address parsed: it would pass to whoever holds the address next")
	}
	s := newIAPStandIn(t)
	a := newIAP(t, s, "urmzd.com", pol)
	first, err := a.Authenticate(iapRequest(s.sign(t, nil)))
	if err != nil || !first.Can(auth.AgentsWrite) {
		t.Fatalf("the granted sub: %+v, %v", first, err)
	}
	next, err := a.Authenticate(iapRequest(s.sign(t, func(c map[string]any) { c["sub"] = "accounts.google.com:5678" })))
	if err != nil || next.Subject != "iap:accounts.google.com:5678" || next.Email != "hello@urmzd.com" || next.Can(auth.AgentsWrite) || !next.Can(auth.RunsRead) {
		t.Fatalf("a new account with the same address: %+v, %v", next, err)
	}
	renamed, err := a.Authenticate(iapRequest(s.sign(t, func(c map[string]any) { c["email"] = "renamed@urmzd.com" })))
	if err != nil || renamed.Subject != first.Subject || !renamed.Can(auth.AgentsWrite) {
		t.Fatalf("the same account renamed: %+v, %v", renamed, err)
	}
}

// Finding 3: Google's 30-second skew and 11-minute lifetime.
func TestIAPTimeLimits(t *testing.T) {
	s := newIAPStandIn(t)
	a := newIAP(t, s, "", nil)
	at := func(iat, exp time.Duration) *http.Request {
		return iapRequest(s.sign(t, func(c map[string]any) {
			c["iat"], c["exp"] = iapNow.Add(iat).Unix(), iapNow.Add(exp).Unix()
		}))
	}
	for name, r := range map[string]*http.Request{
		"issued 29s ahead":       at(29*time.Second, 10*time.Minute),
		"expired 29s ago":        at(-10*time.Minute, -29*time.Second),
		"an 11-minute lifetime":  at(-time.Minute, 10*time.Minute),
		"issued now, expires 10": at(0, 10*time.Minute),
	} {
		if _, err := a.Authenticate(r); err != nil {
			t.Errorf("%s: refused: %v", name, err)
		}
	}
	refused(t, a, map[string]*http.Request{
		"issued 31s ahead":          at(31*time.Second, 10*time.Minute),
		"expired 31s ago":           at(-10*time.Minute, -31*time.Second),
		"lifetime 11 minutes and 1": at(-time.Minute, 10*time.Minute+time.Second),
		"a day long":                at(-time.Minute, 24*time.Hour),
		"expires before issued":     at(0, -time.Second),
	})
}

// Finding 4: one exact audience, a key id the keys hold, and ES256 only.
func TestIAPHeaderAndAudience(t *testing.T) {
	s := newIAPStandIn(t)
	a := newIAP(t, s, "", nil)
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	refused(t, a, map[string]*http.Request{
		"audience array":  iapRequest(s.sign(t, func(c map[string]any) { c["aud"] = []string{iapAudience} })),
		"audience prefix": iapRequest(s.sign(t, func(c map[string]any) { c["aud"] = iapAudience + "7" })),
		"no kid":          iapRequest(signWith(t, jose.ES256, s.key, "", nil)),
		"unknown kid":     iapRequest(signWith(t, jose.ES256, s.key, "k9", nil)),
		"HS256":           iapRequest(signWith(t, jose.HS256, []byte(strings.Repeat("k", 32)), "k1", nil)),
		"RS256":           iapRequest(signWith(t, jose.RS256, rsaKey, "k1", nil)),
		"ES384":           iapRequest(signWith(t, jose.ES384, p384, "k1", nil)),
	})
}

// Finding 2: the keys are read with a bounded wait, expire, are read again
// when Google rotates them, and a failed read backs off and lets nobody in.
func TestIAPKeys(t *testing.T) {
	t.Run("a stalled read ends", func(t *testing.T) {
		release := make(chan struct{})
		stall := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}))
		t.Cleanup(func() { close(release); stall.Close() })
		s := newIAPStandIn(t)
		a, err := NewIAPAuthn(t.Context(), IAPConfig{
			Addr: "127.0.0.1:8080", PublicURL: iapOrigin, Tenant: "acme", Audience: iapAudience,
			KeysURL: stall.URL, FetchTimeout: 100 * time.Millisecond, Now: func() time.Time { return iapNow },
		})
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		refused(t, a, map[string]*http.Request{"keys stalled": iapRequest(s.sign(t, nil))})
		if took := time.Since(start); took > 5*time.Second {
			t.Fatalf("waited %s for stalled keys", took)
		}
	})

	t.Run("expired keys are not used", func(t *testing.T) {
		s := newIAPStandIn(t)
		clock := &testClock{t: iapNow}
		a := newIAPAt(t, s, clock, "", nil)
		if _, err := a.Authenticate(iapRequest(s.sign(t, nil))); err != nil {
			t.Fatal(err)
		}
		s.down.Store(true)
		clock.Add(iapKeysTTL + time.Second)
		late := s.sign(t, func(c map[string]any) {
			c["iat"], c["exp"] = clock.Now().Unix(), clock.Now().Add(5*time.Minute).Unix()
		})
		refused(t, a, map[string]*http.Request{"keys expired, Google down": iapRequest(late)})
		s.down.Store(false)
		clock.Add(iapMaxBackoff)
		if _, err := a.Authenticate(iapRequest(late)); err != nil {
			t.Fatalf("after Google is back: %v", err)
		}
	})

	t.Run("a rotated key is read", func(t *testing.T) {
		s := newIAPStandIn(t)
		clock := &testClock{t: iapNow}
		a := newIAPAt(t, s, clock, "", nil)
		if _, err := a.Authenticate(iapRequest(s.sign(t, nil))); err != nil {
			t.Fatal(err)
		}
		k2 := newP256(t)
		s.serve("k2", k2)
		clock.Add(iapUnknownKidEvery)
		if _, err := a.Authenticate(iapRequest(signWith(t, jose.ES256, k2, "k2", nil))); err != nil {
			t.Fatalf("a key Google added: %v", err)
		}
	})

	t.Run("unknown ids and failures do not hammer Google", func(t *testing.T) {
		s := newIAPStandIn(t)
		clock := &testClock{t: iapNow}
		a := newIAPAt(t, s, clock, "", nil)
		if _, err := a.Authenticate(iapRequest(s.sign(t, nil))); err != nil {
			t.Fatal(err)
		}
		before := s.reads.Load()
		for i := range 20 {
			_, _ = a.Authenticate(iapRequest(signWith(t, jose.ES256, s.key, "made-up-"+string(rune('a'+i)), nil)))
		}
		if got := s.reads.Load() - before; got > 1 {
			t.Fatalf("20 unknown key ids made %d reads", got)
		}
		// Expired keys and Google down: one read, then a wait.
		s.down.Store(true)
		clock.Add(iapKeysTTL + time.Second)
		before = s.reads.Load()
		late := s.sign(t, func(c map[string]any) {
			c["iat"], c["exp"] = clock.Now().Unix(), clock.Now().Add(5*time.Minute).Unix()
		})
		for range 10 {
			_, _ = a.Authenticate(iapRequest(late))
		}
		if got := s.reads.Load() - before; got != 1 {
			t.Fatalf("10 requests while Google is down made %d reads, want 1", got)
		}
	})

}

// Second review, finding 4: freshness is max-age less Age, never raised, and
// kept apart from retry timing.
func TestIAPKeysFreshness(t *testing.T) {
	h := func(cc, age string) http.Header {
		out := http.Header{}
		if cc != "" {
			out.Set("Cache-Control", cc)
		}
		if age != "" {
			out.Set("Age", age)
		}
		return out
	}
	for _, c := range []struct {
		cc, age string
		want    time.Duration
	}{
		{"public, max-age=22118, must-revalidate", "", 22118 * time.Second},
		{"public, max-age=22118", "118", 22000 * time.Second},
		{"max-age=1", "", time.Second},
		{"max-age=60", "30", 30 * time.Second},
		{"max-age=9999999", "", iapKeysMaxTTL},
		{"", "", iapKeysTTL},
		{"", "600", iapKeysTTL - 10*time.Minute},
	} {
		got, err := freshness(h(c.cc, c.age))
		if err != nil || got != c.want {
			t.Errorf("Cache-Control %q Age %q: %s, %v; want %s", c.cc, c.age, got, err, c.want)
		}
	}
	for _, c := range [][2]string{{"max-age=60", "60"}, {"max-age=60", "90"}, {"max-age=0", ""}, {"max-age=x", ""}, {"max-age=60", "soon"}, {"max-age=60", "-1"}} {
		if got, err := freshness(h(c[0], c[1])); err == nil {
			t.Errorf("Cache-Control %q Age %q: fresh for %s", c[0], c[1], got)
		}
	}

	// A one-second max-age is one second: keys read then are not used ten
	// seconds later, and a read is due then.
	s := newIAPStandIn(t)
	short := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.reads.Add(1)
		w.Header().Set("Cache-Control", "public, max-age=1")
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &s.key.PublicKey, KeyID: "k1", Algorithm: "ES256"}}})
	}))
	t.Cleanup(short.Close)
	clock := &testClock{t: iapNow}
	a, err := NewIAPAuthn(t.Context(), IAPConfig{Addr: "127.0.0.1:8080", PublicURL: iapOrigin, Tenant: "acme",
		Audience: iapAudience, KeysURL: short.URL, FetchTimeout: time.Second, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Authenticate(iapRequest(s.sign(t, nil))); err != nil {
		t.Fatal(err)
	}
	before := s.reads.Load()
	clock.Add(10 * time.Second)
	if _, err := a.Authenticate(iapRequest(s.sign(t, nil))); err != nil {
		t.Fatal(err)
	}
	if s.reads.Load() == before {
		t.Fatal("keys past a one-second max-age were used without a read")
	}
}

// Second review, finding 3: one read at a time under the server's context. A
// request that gives up stops waiting, and neither stops the read nor counts
// as a failure; a scheduled read passes the same gate as one on demand.
func TestIAPKeysReadIsShared(t *testing.T) {
	s := newIAPStandIn(t)
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.reads.Add(1)
		<-release
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &s.key.PublicKey, KeyID: "k1", Algorithm: "ES256"}}})
	}))
	t.Cleanup(slow.Close)
	k := newIAPKeys(t.Context(), IAPConfig{KeysURL: slow.URL, FetchTimeout: 5 * time.Second, Now: func() time.Time { return iapNow }})

	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := k.key(gone, "k1"); !errors.Is(err, context.Canceled) {
		t.Fatalf("a request that gave up: %v", err)
	}
	waiting := make(chan error, 3)
	for range 3 {
		go func() { _, err := k.key(t.Context(), "k1"); waiting <- err }()
	}
	close(release)
	for range 3 {
		if err := <-waiting; err != nil {
			t.Fatalf("a request waiting on the shared read: %v", err)
		}
	}
	k.mu.Lock()
	failures := k.failures
	k.mu.Unlock()
	if got := s.reads.Load(); got != 1 || failures != 0 {
		t.Fatalf("4 requests, one gone: %d reads and %d failures, want 1 and 0", got, failures)
	}

	// The gate: right after a failed read, neither a scheduled read nor one on
	// demand starts until the backoff passes.
	clock := &testClock{t: iapNow}
	s.down.Store(true)
	k = newIAPKeys(t.Context(), IAPConfig{KeysURL: s.url, FetchTimeout: time.Second, Now: clock.Now})
	if _, err := k.key(t.Context(), "k1"); err == nil {
		t.Fatal("keys read while Google is down")
	}
	k.mu.Lock()
	scheduled, onDemand := k.start(false), k.start(true)
	k.mu.Unlock()
	if scheduled != nil || onDemand != nil {
		t.Fatal("a read started inside the backoff")
	}
	clock.Add(backoff(1))
	k.mu.Lock()
	again := k.start(false)
	k.mu.Unlock()
	if again == nil {
		t.Fatal("the scheduled read did not start after the backoff")
	}
	<-again
}

func TestIAPWithoutADomainLetsInWhomIAPLetsIn(t *testing.T) {
	s := newIAPStandIn(t)
	a := newIAP(t, s, "", nil)
	who, err := a.Authenticate(iapRequest(s.sign(t, func(c map[string]any) {
		delete(c, "hd")
		c["email"] = "someone@gmail.com"
	})))
	if err != nil || who.Subject != "iap:"+iapSub || len(who.Granted()) != 0 {
		t.Fatalf("identity: %+v, %v", who, err)
	}
}

func TestIAPFailsClosedWhenKeysCannotBeRead(t *testing.T) {
	s := newIAPStandIn(t)
	s.down.Store(true)
	a := newIAP(t, s, "urmzd.com", nil)
	refused(t, a, map[string]*http.Request{"keys down": iapRequest(s.sign(t, nil))})
}

// Finding 7: the Host is compared as HTTPS compares it.
func TestIAPHostIsNormalized(t *testing.T) {
	s := newIAPStandIn(t)
	a := newIAP(t, s, "", nil)
	for _, host := range []string{"PLATFORM.Example.com", "platform.example.com:443", "platform.example.com."} {
		r := iapRequest(s.sign(t, nil))
		r.Host = host
		if _, err := a.Authenticate(r); err != nil {
			t.Errorf("Host %q: %v", host, err)
		}
	}
	r := iapRequest(s.sign(t, nil))
	r.Host = "platform.example.com:8443"
	refused(t, a, map[string]*http.Request{"another port": r})

	// Second review, finding 5: the hostname and port are split first.
	for in, want := range map[string]string{
		"Platform.Example.com.:8443": "platform.example.com:8443",
		"platform.example.com.:443":  "platform.example.com",
		"platform.example.com.":      "platform.example.com",
		"[::1]:443":                  "[::1]",
		"[::1]:8443":                 "[::1]:8443",
		"[::1]":                      "[::1]",
	} {
		if got := normalHost(in); got != want {
			t.Errorf("normalHost(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIAPMintedMachine(t *testing.T) {
	pol, err := auth.ParsePolicy("iap", `
role admin { allow * on * }
grant admin to anyone
`)
	if err != nil {
		t.Fatal(err)
	}
	s := newIAPStandIn(t)
	a := newIAP(t, s, "urmzd.com", pol)
	tok, err := a.MintMachine("acme", "slack-app:T1", "Slack app", []auth.Permission{auth.RunsRead})
	if err != nil {
		t.Fatal(err)
	}
	child := func() *http.Request {
		r := httptest.NewRequest("GET", "http://127.0.0.1:8080/api/runs", nil)
		r.RemoteAddr = "127.0.0.1:5555"
		r.Header.Set("Authorization", "Bearer "+tok)
		return onMachines(r)
	}
	who, err := a.Authenticate(child())
	if err != nil || who.Subject != "slack-app:T1" || who.Kind != auth.Machine || !who.Can(auth.RunsRead) || who.Can(auth.RunsWrite) {
		t.Fatalf("machine: %+v, %v", who, err)
	}

	with := func(key, value string) *http.Request {
		r := child()
		r.Header.Set(key, value)
		return r
	}
	publicHost := child()
	publicHost.Host = strings.TrimPrefix(iapOrigin, "https://")
	remote := child()
	remote.RemoteAddr = "10.0.0.7:4444"
	wrong := child()
	wrong.Header.Set("Authorization", "Bearer "+tok+"x")
	twice := child()
	twice.Header.Add("Authorization", "Bearer "+tok)
	refused(t, a, map[string]*http.Request{
		"through iap":         with("X-Goog-Iap-Jwt-Assertion", s.sign(t, nil)),
		"iap identity header": with("X-Goog-Authenticated-User-Email", "accounts.google.com:hello@urmzd.com"),
		// Finding 5: a Tailscale header marks a proxied request in IAP mode too.
		"tailscale header": with("Tailscale-User-Login", "ana@github"),
		"public host":      publicHost,
		"not loopback":     remote,
		"wrong token":      wrong,
		"two credentials":  twice,
		// Second review, finding 6: the listener the proxy forwards to takes
		// no token, even the right one from loopback.
		"off the machine listener": offMachines(child()),
	})
	// And the machine listener takes no person.
	refused(t, a, map[string]*http.Request{"a person on the machine listener": onMachines(iapRequest(s.sign(t, nil)))})
}

// Finding 5: an Authorization header, even empty or repeated, never falls
// through to a person's sign-in.
func TestIAPAuthorizationNeverFallsThroughToAPerson(t *testing.T) {
	s := newIAPStandIn(t)
	a := newIAP(t, s, "", nil)
	empty := iapRequest(s.sign(t, nil))
	empty.Header["Authorization"] = []string{""}
	emptyThenToken := iapRequest(s.sign(t, nil))
	emptyThenToken.Header["Authorization"] = []string{"", "Bearer x"}
	refused(t, a, map[string]*http.Request{"empty credential": empty, "empty then a token": emptyThenToken})
}

func TestIAPRoutes(t *testing.T) {
	s := newIAPStandIn(t)
	a := newIAP(t, s, "urmzd.com", nil)

	w := httptest.NewRecorder()
	r := iapRequest(s.sign(t, nil))
	r.URL.Path, r.URL.RawQuery = "/auth/login", "return_to=/sessions/1"
	a.handleLogin(w, r)
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/sessions/1" {
		t.Fatalf("signed-in login: %d %q", w.Code, w.Header().Get("Location"))
	}

	w = httptest.NewRecorder()
	a.handleLogin(w, iapRequest())
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "Identity-Aware Proxy") {
		t.Fatalf("signed-out login: %d %q", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	a.handleCallback(w, iapRequest())
	if w.Code != http.StatusBadRequest {
		t.Fatalf("callback: %d", w.Code)
	}
}

func TestIAPConfiguration(t *testing.T) {
	s := newIAPStandIn(t)
	good := IAPConfig{Addr: "127.0.0.1:8080", PublicURL: iapOrigin, Tenant: "acme", Audience: iapAudience, KeysURL: s.url}
	for name, edit := range map[string]func(*IAPConfig){
		"public listener":  func(c *IAPConfig) { c.Addr = "0.0.0.0:8080" },
		"http origin":      func(c *IAPConfig) { c.PublicURL = "http://platform.example.com" },
		"origin path":      func(c *IAPConfig) { c.PublicURL = iapOrigin + "/app" },
		"no tenant":        func(c *IAPConfig) { c.Tenant = "" },
		"no audience":      func(c *IAPConfig) { c.Audience = "" },
		"client id":        func(c *IAPConfig) { c.Audience = "123456.apps.googleusercontent.com" },
		"projects only":    func(c *IAPConfig) { c.Audience = "/projects/" },
		"project name":     func(c *IAPConfig) { c.Audience = "/projects/my-proj/global/backendServices/456" },
		"service name":     func(c *IAPConfig) { c.Audience = "/projects/123/global/backendServices/web" },
		"trailing slash":   func(c *IAPConfig) { c.Audience = iapAudience + "/" },
		"app engine":       func(c *IAPConfig) { c.Audience = "/projects/123/apps/my-app" },
		"leading space":    func(c *IAPConfig) { c.Audience = " " + iapAudience },
		"regional service": func(c *IAPConfig) { c.Audience = "/projects/123/regions/us/backendServices/456" },
	} {
		c := good
		edit(&c)
		if _, err := NewIAPAuthn(t.Context(), c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := NewIAPAuthn(t.Context(), good); err != nil {
		t.Fatal(err)
	}
}

// Finding 5, the other way: under Tailscale an IAP header marks a proxied
// request, and an empty credential does not fall through to the login header.
func TestTailscaleRefusesEveryProxyMark(t *testing.T) {
	a, err := NewTailscaleAuthn("127.0.0.1:8080", serveOrigin, "acme", nil)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := a.MintMachine("acme", "slack-app:T1", "Slack app", []auth.Permission{auth.RunsRead})
	if err != nil {
		t.Fatal(err)
	}
	child := func(key, value string) *http.Request {
		r := httptest.NewRequest("GET", "http://127.0.0.1:8080/api/runs", nil)
		r.RemoteAddr = "127.0.0.1:5555"
		r.Header.Set("Authorization", "Bearer "+tok)
		r.Header.Set(key, value)
		return onMachines(r)
	}
	if who, err := a.Authenticate(child("X-Unrelated", "1")); err != nil || who.Subject != "slack-app:T1" {
		t.Fatalf("machine: %+v, %v", who, err)
	}
	empty := tailnetRequest("/api/me", "alice@example.com")
	empty.Header["Authorization"] = []string{""}
	refused(t, a, map[string]*http.Request{
		"iap assertion":       child("X-Goog-Iap-Jwt-Assertion", "x"),
		"iap identity header": child("X-Goog-Authenticated-User-Id", "x"),
		"empty credential":    empty,
	})
}

// Third review: readiness waits for a fresh key set; the scheduler is woken by
// every read; keys expire from the request's time, and keys expired on
// arrival are refused.
func TestIAPKeysReadinessWakeAndAbsoluteExpiry(t *testing.T) {
	s := newIAPStandIn(t)
	clock := &testClock{t: iapNow}
	s.down.Store(true)
	a := newIAPAt(t, s, clock, "", nil)
	// A sign-in waits for the read in flight, or starts one, so the failed
	// read is recorded before the clock moves.
	refused(t, a, map[string]*http.Request{"keys down": iapRequest(s.sign(t, nil))})
	if err := a.SignInReady(t.Context()); err == nil {
		t.Fatal("ready with no keys")
	}
	s.down.Store(false)
	clock.Add(iapMaxBackoff)
	if _, err := a.Authenticate(iapRequest(s.sign(t, func(c map[string]any) {
		c["iat"], c["exp"] = clock.Now().Unix(), clock.Now().Add(5*time.Minute).Unix()
	}))); err != nil {
		t.Fatal(err)
	}
	if err := a.SignInReady(t.Context()); err != nil {
		t.Fatalf("not ready with fresh keys: %v", err)
	}
	clock.Add(iapKeysTTL + time.Second)
	if err := a.SignInReady(t.Context()); err == nil {
		t.Fatal("ready with expired keys")
	}
	if err := (&Authn{}).SignInReady(t.Context()); err != nil {
		t.Fatalf("OIDC readiness: %v", err)
	}

	// A slow response: the clock moves while Google answers.
	slowClock := &testClock{t: iapNow}
	var maxAge atomic.Value
	maxAge.Store("60")
	var slowBy atomic.Int64
	slowBy.Store(int64(2 * time.Second))
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		slowClock.Add(time.Duration(slowBy.Load()))
		w.Header().Set("Cache-Control", "max-age="+maxAge.Load().(string))
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &s.key.PublicKey, KeyID: "k1", Algorithm: "ES256"}}})
	}))
	t.Cleanup(slow.Close)
	k := newIAPKeys(t.Context(), IAPConfig{KeysURL: slow.URL, FetchTimeout: time.Second, Now: slowClock.Now})
	if _, err := k.key(t.Context(), "k1"); err != nil {
		t.Fatal(err)
	}
	k.mu.Lock()
	expires, woken := k.expires, len(k.wake)
	k.mu.Unlock()
	if !expires.Equal(iapNow.Add(time.Minute)) {
		t.Fatalf("keys expire at %s, want the request's time plus max-age, %s", expires, iapNow.Add(time.Minute))
	}
	if woken != 1 {
		t.Fatal("a read did not wake the scheduler")
	}

	// Fourth review: a read that ends past the request's midpoint does not
	// make the next one due at once; it is due halfway through what is left.
	maxAge.Store("60")
	slowBy.Store(int64(40 * time.Second))
	k = newIAPKeys(t.Context(), IAPConfig{KeysURL: slow.URL, FetchTimeout: time.Second, Now: slowClock.Now})
	asked := slowClock.Now()
	if _, err := k.key(t.Context(), "k1"); err != nil {
		t.Fatal(err)
	}
	k.mu.Lock()
	again := k.start(false)
	expires, half := k.expires, k.halfLife()
	k.mu.Unlock()
	if again != nil {
		t.Fatal("a read was due again the moment a slow one ended")
	}
	if !expires.Equal(asked.Add(time.Minute)) || !half.Equal(asked.Add(50*time.Second)) {
		t.Fatalf("expires %s and next read %s, want %s and %s", expires, half, asked.Add(time.Minute), asked.Add(50*time.Second))
	}
	slowBy.Store(int64(2 * time.Second))
	maxAge.Store("1")
	k = newIAPKeys(t.Context(), IAPConfig{KeysURL: slow.URL, FetchTimeout: time.Second, Now: slowClock.Now})
	if _, err := k.key(t.Context(), "k1"); err == nil {
		t.Fatal("keys that expired on the way were used")
	}
	k.mu.Lock()
	failures := k.failures
	k.mu.Unlock()
	if failures != 1 {
		t.Fatalf("keys expired on arrival: %d failures, want 1", failures)
	}
}

// The machine listener serves exactly the routes the Slack app calls, chosen
// by the pattern the server's own mux picks, and only to a minted token,
// checked before anything runs.
func TestIAPMachineServer(t *testing.T) {
	s := newIAPStandIn(t)
	a := newIAP(t, s, "", nil)
	tok, err := a.MintMachine("acme", "slack-app:T1", "Slack app", []auth.Permission{auth.RunsRead, auth.RunsWrite, auth.AgentsRead, auth.ClientsRead, auth.ProjectsRead})
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t)
	_, h := (&Server{P: f.p, Authn: a, Log: slog.New(slog.DiscardHandler)}).Handlers()
	const notServed = "404 page not found\n"
	call := func(method, path, bearer string, assertion bool) (int, string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		defer cancel()
		r := httptest.NewRequestWithContext(ctx, method, "http://127.0.0.1:9999"+path, strings.NewReader("{}"))
		r.RemoteAddr = "127.0.0.1:5555"
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		if assertion {
			r.Host = "platform.example.com"
			r.Header.Set("X-Goog-Iap-Jwt-Assertion", s.sign(t, nil))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	// Every route the app calls is served to its token: an answer from the
	// route itself, never the listener's plain 404 or a 401.
	fill := strings.NewReplacer("{id}", "x1", "{provider}", "github", "{account}", "U1", "{question}", "q1",
		"{part}", "p1", "{client}", "c1", "{name}", "~")
	for _, route := range machineRoutes {
		method, pattern, _ := strings.Cut(route, " ")
		path := fill.Replace(pattern)
		// A merged route is served there only in the views it merged.
		if views, merged := machineViews[route]; merged {
			path += "?view=" + views[0]
		}
		if code, body := call(method, path, tok, false); body == notServed || code == http.StatusUnauthorized {
			t.Errorf("%s: %d %q", route, code, body)
		}
	}
	// An id holding an encoded slash is one segment, as the server routes it.
	if _, body := call("GET", "/api/threads/slack%3A%2F%2FT1%2FC1", tok, false); body == notServed {
		t.Error("an id holding an encoded slash was not served")
	}
	type answer struct {
		code int
		body string
	}
	ask := func(method, path, bearer string, assertion bool) answer {
		code, body := call(method, path, bearer, assertion)
		return answer{code, body}
	}
	for name, got := range map[string]answer{
		"no token":      ask("GET", "/api/runs/x1", "", false),
		"a wrong token": ask("GET", "/api/runs/x1", tok+"x", false),
		"a person":      ask("GET", "/api/me", "", true),
		// Routes the token's scopes would allow, which the app never calls,
		// among them the literal route a {id} pattern would also match.
		"the inbox count": ask("GET", "/api/inbox/count", tok, false),
		// The app reads a conversation as a thread; the session view of the
		// route v1 merged is not served there, as the session route was not.
		"the session view":         ask("GET", "/api/v1/sessions/x1", tok, false),
		"the legacy session route": ask("GET", "/api/sessions/x1", tok, false),
		"listing runs":             ask("GET", "/api/runs", tok, false),
		"assignments":              ask("GET", "/api/assignments", tok, false),
		"another method":           ask("DELETE", "/api/runs/x1", tok, false),
		"the console":              ask("GET", "/", tok, false),
		"the probe":                ask("GET", "/readyz", tok, false),
		"a signed webhook":         ask("POST", "/connectors/slack", tok, false),
		"sign-in":                  ask("GET", "/auth/login", tok, false),
	} {
		if got.code != http.StatusNotFound && got.code != http.StatusUnauthorized {
			t.Errorf("%s: %d %q", name, got.code, got.body)
		}
	}
}

// Final review: only a person's Google account signs in, with -iap-domain or
// without it. A service account, an external identity (Identity Platform) and
// a workforce identity IAP signs for are refused before any principal is
// made, so none of them gets a grant to anyone.
func TestIAPLetsInPeopleOnly(t *testing.T) {
	pol, err := auth.ParsePolicy("iap", "role viewer { allow read on * }\ngrant viewer to anyone\n")
	if err != nil {
		t.Fatal(err)
	}
	s := newIAPStandIn(t)
	notPeople := map[string]func(map[string]any){
		"a service account": func(c map[string]any) {
			c["email"], c["sub"] = "bot@proj.iam.gserviceaccount.com", "accounts.google.com:777"
			delete(c, "hd")
		},
		"a service account, upper case": func(c map[string]any) {
			c["email"] = "Bot@Proj.IAM.GServiceAccount.com"
		},
		"an external identity": func(c map[string]any) {
			c["sub"] = "securetoken.google.com/proj:uid1"
			c["gcip"] = map[string]any{"firebase": map[string]any{"sign_in_provider": "password"}}
		},
		"external-identity claims on a Google sub": func(c map[string]any) {
			c["gcip"] = map[string]any{"name": "x"}
		},
		"a workforce identity": func(c map[string]any) {
			c["sub"] = "principal://iam.googleapis.com/locations/global/workforcePools/p/subject/u"
		},
		"an empty Google id": func(c map[string]any) { c["sub"] = "accounts.google.com:" },
	}
	for _, domain := range []string{"", "urmzd.com"} {
		a := newIAP(t, s, domain, pol)
		if who, err := a.Authenticate(iapRequest(s.sign(t, nil))); err != nil || !who.Can(auth.RunsRead) {
			t.Fatalf("domain %q: a person: %+v, %v", domain, who, err)
		}
		cases := map[string]*http.Request{}
		for name, edit := range notPeople {
			cases[name+", domain "+domain] = iapRequest(s.sign(t, edit))
		}
		refused(t, a, cases)
	}
}
