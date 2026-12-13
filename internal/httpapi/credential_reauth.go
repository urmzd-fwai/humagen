package httpapi

import (
	"crypto/subtle"
	"net/http"
	"net/url"
	"time"

	"golang.org/x/oauth2"

	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/connectionauth"
)

const googleOIDCIssuer = "https://accounts.google.com"

func credentialLoginOptions(issuer string) []oauth2.AuthCodeOption {
	if issuer == googleOIDCIssuer {
		// Google reports when the user last authenticated if the app requests
		// the claim. It cannot force reauthentication from an OIDC request.
		return []oauth2.AuthCodeOption{
			oauth2.SetAuthURLParam("prompt", "select_account"),
			oauth2.SetAuthURLParam("claims", googleAuthTimeClaim),
		}
	}
	return []oauth2.AuthCodeOption{
		oauth2.SetAuthURLParam("max_age", "0"),
		oauth2.SetAuthURLParam("prompt", "login"),
	}
}

const googleAuthTimeClaim = `{"id_token":{"auth_time":{"essential":true}}}`

// credentialConsent authorizes exactly one downstream callback in its
// original session. The state and destination came from the provider manager.
type credentialConsent struct {
	State   string    `json:"state"`
	Expires time.Time `json:"expires"`
}

// credentialChallenge is a credential's fresh sign-in in flight. Session is
// the key of the session it was started from (keyOf), never its cookie.
type credentialChallenge struct {
	Session     string            `json:"session"`
	Provider    string            `json:"provider"`
	Destination string            `json:"destination"`
	Consent     credentialConsent `json:"consent"`
}

func (a *Authn) credentialLoginURL(w http.ResponseWriter, r *http.Request, out connectionauth.Authorization) (string, error) {
	c, err := r.Cookie(a.cookieName("humagen_session"))
	if err != nil || c.Value == "" {
		return "", auth.ErrForbidden
	}
	u, err := url.Parse(out.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Query().Get("state") == "" || out.Provider == "" || !a.clock().Before(out.ExpiresAt) {
		return "", connectionauth.ErrInvalid
	}
	session, ok := keyOf(c.Value)
	if !ok {
		return "", auth.ErrForbidden
	}
	challenge := &credentialChallenge{Session: session, Provider: out.Provider, Destination: out.URL,
		Consent: credentialConsent{State: u.Query().Get("state"), Expires: out.ExpiresAt}}
	return a.loginURL(w, login{Credential: challenge})
}

func (a *Authn) finishCredentialChallenge(w http.ResponseWriter, r *http.Request, who auth.Principal, challenge *credentialChallenge) {
	// Authenticate the freshly verified identity against the original session
	// before resolving a person: switching accounts cannot create a binding.
	c, err := r.Cookie(a.cookieName("humagen_session"))
	if session, ok := keyOf(valueOf(c, err)); !ok || subtle.ConstantTimeCompare([]byte(session), []byte(challenge.Session)) != 1 {
		pageProblem(w, r, http.StatusForbidden, "original_session_required", "The original sign-in session is required.")
		return
	}
	current, err := a.verified(r)
	if err != nil || who.Kind != auth.User || current.Kind != auth.User || who.Subject != current.Subject || who.Tenant != current.Tenant {
		pageProblem(w, r, http.StatusForbidden, "same_account_required", "Use the same account to add this credential.")
		return
	}
	if _, err := a.bindPerson(r.Context(), who); err != nil {
		pageProblem(w, r, http.StatusForbidden, "credential_sign_in_unavailable", "Sign-in is unavailable.")
		return
	}
	if err := a.signIns().grant(c.Value, challenge.Provider, challenge.Consent, a.clock()); err != nil {
		pageProblem(w, r, http.StatusForbidden, "credential_consent_expired", "Credential consent expired.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, challenge.Destination, http.StatusFound)
}

func (a *Authn) spendCredentialConsent(r *http.Request, provider, state string) bool {
	c, err := r.Cookie(a.cookieName("humagen_session"))
	if err != nil {
		return false
	}
	return a.signIns().spend(c.Value, provider, state, a.clock())
}

// valueOf is a cookie's value, or "" when the request has none.
func valueOf(c *http.Cookie, err error) string {
	if err != nil {
		return ""
	}
	return c.Value
}
