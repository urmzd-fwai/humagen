package httpapi

import (
	"bytes"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/urmzd/humagen/internal/branding"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/spec"
)

// brandingRoutes serves the branding a person's workspace has: what the
// console shows once they sign in. The deployment's logo is public, like
// its icons, since the sign-in page shows it.
func (s *Server) brandingRoutes(mux *routes) {
	mux.HandleFunc("GET /api/v1/branding", s.authed("", s.getBranding))
	mux.HandleFunc("GET /api/v1/branding/logo", s.authed("", s.getBrandingLogo))
	mux.HandleFunc("GET /api/v1/branding/logo/dark", s.authed("", s.getBrandingLogoDark))
	mux.HandleFunc("GET /api/v1/branding/style.css", s.authed("", s.getBrandingStyle))
	mux.HandleFunc("GET /api/v1/branding/fonts/{name}", s.authed("", s.getBrandingFont))
	mux.HandleFunc("GET /branding/logo", func(w http.ResponseWriter, r *http.Request) {
		serveAsset(w, r, s.Branding.For("").Logo)
	})
	mux.HandleFunc("GET /branding/logo/dark", func(w http.ResponseWriter, r *http.Request) {
		serveAsset(w, r, s.Branding.For("").LogoDark)
	})
	mux.HandleFunc("GET /branding/fonts/{name}", func(w http.ResponseWriter, r *http.Request) {
		serveFont(w, r, s.Branding.For(""))
	})
}

// brandingView is what the console reads to brand itself.
type brandingView struct {
	Name     string  `json:"name"`
	Wordmark string  `json:"wordmark"`
	Title    string  `json:"title"`
	Logo     *string `json:"logo"`
	// LogoDark is null to draw Logo in both themes.
	LogoDark *string `json:"logo_dark"`
	LogoAlt  string  `json:"logo_alt"`
	// LogoVector and LogoDarkVector are whether each logo is an SVG, drawn at
	// any size; a raster logo is never drawn larger than its pixels.
	LogoVector     bool    `json:"logo_vector"`
	LogoDarkVector bool    `json:"logo_dark_vector"`
	Style          *string `json:"style"`
	// Starters are null for the console's own.
	Starters []spec.Starter    `json:"starters"`
	Copy     map[string]string `json:"copy"`
	// EntryAgent is the entry agent's agent name, which people see as Name.
	EntryAgent string `json:"entry_agent"`
	// TermsURL is null when the branding names no page of terms.
	TermsURL *string `json:"terms_url"`
}

func (s *Server) getBranding(w http.ResponseWriter, _ *http.Request, who auth.Principal) {
	b := s.Branding.For(who.Tenant)
	v := brandingView{Name: b.Name, Wordmark: b.Wordmark, Title: b.Title, LogoAlt: b.LogoAlt, Starters: b.Spec.Starters, Copy: b.Spec.Copy}
	v.EntryAgent, _ = s.P.EntryAgent(who.Tenant)
	if v.Copy == nil {
		v.Copy = map[string]string{}
	}
	if b.Logo != nil {
		u := "/api/v1/branding/logo"
		v.Logo, v.LogoVector = &u, b.Logo.Type == spec.LogoTypes[".svg"]
	}
	if b.LogoDark != nil {
		u := "/api/v1/branding/logo/dark"
		v.LogoDark, v.LogoDarkVector = &u, b.LogoDark.Type == spec.LogoTypes[".svg"]
	}
	if b.CSS != "" {
		u := "/api/v1/branding/style.css"
		v.Style = &u
	}
	if u := b.Spec.TermsURL; u != "" {
		v.TermsURL = &u
	}
	ok(w, http.StatusOK, v)
}

func (s *Server) getBrandingLogo(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	serveAsset(w, r, s.Branding.For(who.Tenant).Logo)
}

func (s *Server) getBrandingLogoDark(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	serveAsset(w, r, s.Branding.For(who.Tenant).LogoDark)
}

func (s *Server) getBrandingStyle(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	css := s.Branding.For(who.Tenant).CSS
	serveAsset(w, r, &branding.Asset{Type: "text/css; charset=utf-8", Body: []byte(css)})
}

func (s *Server) getBrandingFont(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	serveFont(w, r, s.Branding.For(who.Tenant))
}

// serveFont answers one of a brand's font files by the name it is served
// under, cached for a day: a change of file is a restart, which a
// stylesheet read again picks up.
func serveFont(w http.ResponseWriter, r *http.Request, b branding.Brand) {
	a, ok := b.Fonts[r.PathValue("name")]
	if !ok {
		fail(w, http.StatusNotFound, "no font of that name")
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	serveAsset(w, r, &a)
}

func serveAsset(w http.ResponseWriter, r *http.Request, a *branding.Asset) {
	if a == nil {
		fail(w, http.StatusNotFound, "no branding of that kind is set")
		return
	}
	w.Header().Set("Content-Type", a.Type)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(a.Body))
}

// brandedFile answers a console file branding replaces: the page itself, the
// manifest and the icons. It reports false for any other.
func brandedFile(w http.ResponseWriter, r *http.Request, dir, file string, b *branding.Set) bool {
	if b == nil {
		return false
	}
	switch file {
	case "/index.html":
		raw, err := os.ReadFile(filepath.Join(dir, "index.html"))
		if err != nil {
			return false
		}
		w.Header().Set("Cache-Control", "no-cache")
		serveAsset(w, r, &branding.Asset{Type: "text/html; charset=utf-8", Body: b.Page(raw)})
	case "/manifest.webmanifest":
		raw, err := os.ReadFile(filepath.Join(dir, "manifest.webmanifest"))
		if err != nil {
			return false
		}
		serveAsset(w, r, &branding.Asset{Type: "application/manifest+json", Body: b.WebManifest(raw)})
	default:
		name := path.Base(file)
		icon, ok := b.Icons[name]
		if !ok || file != "/"+name {
			return false
		}
		serveAsset(w, r, &icon)
	}
	return true
}
