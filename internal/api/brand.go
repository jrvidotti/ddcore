package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"os"
	"strings"
	"unicode"

	"github.com/go-chi/chi/v5"

	"github.com/jrvidotti/ddcore/internal/engine"
)

// The site's brand (#128): the theme and the logo an app declares in `desk`,
// written into the shell so the first paint already wears them — the sign-in
// page included, which a desk include never reached — and repeated in boot
// for the desk to apply again after a reload under `ddcore dev`.

// brandBoot is `site.brand` in /api/boot; each field only when there is one.
func brandBoot(b *engine.Brand, letter string) map[string]any {
	out := map[string]any{"favicon": faviconURL(b, letter)}
	if css := b.CSS(); css != "" {
		out["css"] = css
	}
	if s := b.Stylesheet(); s != "" {
		out["stylesheet"] = s
	}
	if c := b.ThemeColor(); c != "" {
		out["themeColor"] = c
	}
	if b.LogoURL != "" {
		out["logoImage"] = b.LogoURL
	} else if b.Logo != nil {
		out["logoImage"] = "/assets/site/logo?v=" + b.Logo.Version
	}
	return out
}

// siteLetter is the mark's letter for the generated favicon: the declared
// one, else the initial of the site's name as the reader sees it — what the
// desk's siteLogo() draws.
func siteLetter(st *engine.State, name string) string {
	if l := st.SiteDesk("logo"); l != "" {
		return l
	}
	for _, r := range strings.TrimSpace(name) {
		return string(unicode.ToUpper(r))
	}
	return "d"
}

func faviconURL(b *engine.Brand, letter string) string {
	switch {
	case b.FaviconURL != "":
		return b.FaviconURL
	case b.Favicon != nil:
		return "/assets/site/favicon?v=" + b.Favicon.Version
	case b.Logo != nil:
		return "/assets/site/favicon?v=" + b.Logo.Version
	}
	return "/assets/site/favicon?v=" + generatedVersion(b, letter)
}

// generatedFavicon is the favicon of a site without an image: the letter
// square of the sidebar, in the theme's primary colour.
func generatedFavicon(b *engine.Brand, letter string) []byte {
	bg, fg := "#2563eb", "#fff"
	if b.Theme != nil && b.Theme.Colors.Primary != "" {
		bg = b.Theme.Colors.Primary
		fg = b.OnPrimary()
	}
	return []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">` +
		`<rect width="64" height="64" rx="14" fill="` + html.EscapeString(bg) + `"/>` +
		`<text x="32" y="33" text-anchor="middle" dominant-baseline="central" font-family="system-ui, sans-serif" font-size="36" font-weight="700" fill="` + html.EscapeString(fg) + `">` +
		html.EscapeString(letter) + `</text></svg>`)
}

func generatedVersion(b *engine.Brand, letter string) string {
	h := sha256.Sum256(generatedFavicon(b, letter))
	return hex.EncodeToString(h[:])[:12]
}

// siteAsset serves /assets/site/logo and /assets/site/favicon: the files the
// site's app declared in `desk.logo`, public like the sign-in page that shows
// them. Only the declared file is reachable — the route names a role, not a
// path — and it is opened through an os.Root, so a symlink cannot lead out of
// the app.
func (s *Server) siteAsset(w http.ResponseWriter, r *http.Request) {
	st := s.E.Current()
	b := st.Brand()
	var f *engine.BrandFile
	switch chi.URLParam(r, "name") {
	case "logo":
		f = b.Logo
	case "favicon":
		f = b.Favicon
		if f == nil {
			f = b.Logo
		}
		if f == nil {
			letter := siteLetter(st, st.I18n.T(s.langFor(r), st.SiteTitle()))
			s.brandHeaders(w, r, generatedVersion(b, letter))
			w.Header().Set("Content-Type", "image/svg+xml")
			w.Write(generatedFavicon(b, letter))
			return
		}
	}
	if f == nil {
		http.NotFound(w, r)
		return
	}
	root, err := os.OpenRoot(f.Dir)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer root.Close()
	file, err := root.Open(f.Path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	s.brandHeaders(w, r, f.Version)
	w.Header().Set("Content-Type", engine.BrandImageType(f.Path))
	http.ServeContent(w, r, f.Path, info.ModTime(), file)
}

// tenantAsset serves /assets/tenant/<slug>/<name>: the logo, icon and fonts a
// tenant's record carries, to a session working in that tenant, and to anyone
// when the sign-in page wears its look. The slug is in the URL so two tenants
// never share a cached file; whoever may not see it gets the 404 of a file
// that is not there.
func (s *Server) tenantAsset(w http.ResponseWriter, r *http.Request) {
	var f *engine.TenantBrandFile
	err := s.E.Run(r.Context(), user(r), func(c *engine.Ctx) (err error) {
		slug := chi.URLParam(r, "slug")
		f, err = s.E.TenantBrandFile(c.Ctx, slug, chi.URLParam(r, "name"), c.User != "Guest" && c.Tenant == slug)
		return err
	})
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if f == nil {
		http.NotFound(w, r)
		return
	}
	rc, _, err := s.E.Storage().Open(r.Context(), f.Key)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer rc.Close()
	s.brandHeaders(w, r, f.Version)
	h := w.Header()
	// for this person's browser, not for a proxy between them and the site
	h.Set("Cache-Control", strings.Replace(h.Get("Cache-Control"), "public", "private", 1))
	h.Set("Content-Type", f.ContentType)
	io.Copy(w, rc)
}

// tenantCookie names the tenant this browser last worked in, for the sign-in
// page to wear its look after the session ends. It is a hint and grants
// nothing: SignInBrand decides whether it shows.
const tenantCookie = "last_tenant"

// rememberTenant keeps that name; "" (the platform space) forgets it.
func (s *Server) rememberTenant(w http.ResponseWriter, r *http.Request, tenant string) {
	if !s.E.Cfg.Tenancy || cookieTenant(r) == tenant {
		return
	}
	ck := &http.Cookie{
		Name: tenantCookie, Value: tenant, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: s.secureCookie(r), MaxAge: 365 * 24 * 3600,
	}
	if tenant == "" {
		ck.MaxAge = -1
	}
	http.SetCookie(w, ck)
}

func cookieTenant(r *http.Request) string {
	if ck, err := r.Cookie(tenantCookie); err == nil {
		return ck.Value
	}
	return ""
}

// linkedTenant is the tenant a sign-in address names: /login?tenant=<slug> and
// the pages under it, or a credential provider's /login/<provider>/<slug>.
// Elsewhere ?tenant= is the page's own, a list's filter for one.
func linkedTenant(r *http.Request) (string, bool) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if parts[0] != "login" {
		return "", false
	}
	slug, ok := "", r.URL.Query().Has("tenant")
	if ok {
		slug = r.URL.Query().Get("tenant")
	} else if len(parts) == 3 {
		slug, ok = parts[2], true
	}
	return strings.ToLower(strings.TrimSpace(slug)), ok
}

// shellBrand is the look the shell goes out with: the linked tenant's, else
// the one this browser last worked in, else the site's. A link is remembered,
// so that the boot after it and the other sign-in pages agree with the shell;
// one that shows nothing forgets the last, whatever the reason it shows none.
func (s *Server) shellBrand(w http.ResponseWriter, r *http.Request, st *engine.State) *engine.Brand {
	tenant, linked := linkedTenant(r)
	if !linked {
		tenant = cookieTenant(r)
	}
	b, shown := s.E.SignInBrand(r.Context(), st, tenant)
	if linked {
		if !shown {
			tenant = ""
		}
		s.rememberTenant(w, r, tenant)
	}
	return b
}

const manifestPath = "/assets/site/manifest.webmanifest"

// siteManifest serves the web app manifest, what a phone reads when the site
// is added to its home screen (#190). Without a start_url iOS opens the page
// the site was installed from, always; /app opens the workspace last used.
func (s *Server) siteManifest(w http.ResponseWriter, r *http.Request) {
	st, lang := s.E.Current(), s.langFor(r)
	b, name := st.Brand(), st.I18n.T(lang, st.SiteTitle())
	out := map[string]any{
		"id": "/app", "start_url": "/app",
		// the sign-in pages and the portals are part of the installed app
		"scope":   "/",
		"display": "standalone",
		"name":    name, "short_name": name, "lang": lang,
		"icons": []any{manifestIcon(b, siteLetter(st, name))},
	}
	if c := b.ThemeColor(); c != "" {
		out["theme_color"] = c
	}
	h := w.Header()
	h.Set("Content-Type", "application/manifest+json")
	h.Set("Cache-Control", "no-cache")
	h.Set("Vary", "Accept-Language, Cookie, X-Lang")
	json.NewEncoder(w).Encode(out)
}

// manifestIcon is the favicon as a manifest lists it. Only an SVG, the
// generated letter square included, is known to draw at any size.
func manifestIcon(b *engine.Brand, letter string) map[string]any {
	typ := "image/svg+xml"
	if b.Favicon != nil {
		typ = engine.BrandImageType(b.Favicon.Path)
	} else if b.Logo != nil {
		typ = engine.BrandImageType(b.Logo.Path)
	}
	icon := map[string]any{"src": faviconURL(b, letter), "type": typ}
	if typ == "image/svg+xml" {
		icon["sizes"] = "any"
	}
	return icon
}

// brandHeaders: a URL carrying the current version is the file for good; any
// other is revalidated, since it names whatever the site declares now.
func (s *Server) brandHeaders(w http.ResponseWriter, r *http.Request, version string) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	// an SVG opened on its own is a document: it may style itself, nothing more
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	if r.URL.Query().Get("v") == version && !s.E.Cfg.Dev {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
}

// withBrand writes the site's name and the look b into the shell: the <title> the
// tab shows before the desk boots, and before </head> the favicon, the
// web app manifest, the browser's theme colour, the fonts' stylesheet and the
// theme's tokens — last, so they follow the desk's own stylesheet.
func withBrand(page []byte, st *engine.State, b *engine.Brand, name string) []byte {
	page = bytes.Replace(page, []byte("<title>ddcore</title>"), []byte("<title>"+html.EscapeString(name)+"</title>"), 1)
	var head strings.Builder
	head.WriteString(`<link rel="icon" href="` + html.EscapeString(faviconURL(b, siteLetter(st, name))) + `">`)
	head.WriteString(`<link rel="manifest" href="` + manifestPath + `">`)
	if c := b.ThemeColor(); c != "" {
		head.WriteString(`<meta name="theme-color" content="` + html.EscapeString(c) + `">`)
	}
	if u := b.Stylesheet(); u != "" {
		head.WriteString(`<link id="ddcore-fonts" rel="stylesheet" href="` + html.EscapeString(u) + `">`)
	}
	if css := b.CSS(); css != "" {
		// the values were checked to hold no < or quote when the app loaded
		head.WriteString(`<style id="ddcore-brand">` + css + `</style>`)
	}
	head.WriteString("</head>")
	return bytes.Replace(page, []byte("</head>"), []byte(head.String()), 1)
}
