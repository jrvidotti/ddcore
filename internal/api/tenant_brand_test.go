package api

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jrvidotti/ddcore/internal/engine"
)

const tenantURL = "/api/resource/Site%20Tenant/"

// setupTenantBrand is two tenants on a site whose app declares a theme.
func setupTenantBrand(t *testing.T) *env {
	t.Helper()
	dir := testApp(t)
	manifest := `import { defineApp } from "@ddcore/sdk";
export default defineApp({ name: "demo", title: "Demo", roles: ["Gestor"],
  desk: { theme: { colors: { primary: "#7c2d2d", primaryHover: "#5f2121", bg: "#f4efe4" } } } });`
	if err := os.WriteFile(filepath.Join(dir, "ddcore.app.ts"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return setupTenantsWith(t, dir)
}

func (x *env) brandOf(auth string) map[string]any {
	x.t.Helper()
	r := x.call("GET", "/api/boot", nil, auth)
	x.expect(r, 200, "")
	b, _ := r.Body["data"].(map[string]any)["site"].(map[string]any)["brand"].(map[string]any)
	return b
}

// uploadURL uploads a file detached, as the form does before the save.
func (x *env) uploadURL(auth, name, content, field string) string {
	x.t.Helper()
	r := x.uploadTo(auth, name, content, "Site Tenant", field)
	x.expect(r, 200, "")
	return r.Body["data"].(map[string]any)["file_url"].(string)
}

func TestTenantBrand_IsTheTenantsOwn(t *testing.T) {
	x := setupTenantBrand(t)
	admin := "sid:" + x.sid("Admin")
	alfa, beta := "sid:"+x.sid(alfaUser), "sid:"+x.sid(betaUser)
	x.expect(x.call("PUT", tenantURL+"alfa", map[string]any{"brand_primary": "#0b5d3b", "brand_link": "#123456", "brand_font_size": "15px"}, admin), 200, "")

	b := x.brandOf(alfa)
	css, _ := b["css"].(string)
	for _, want := range []string{"--primary:#0b5d3b", "--link:#123456", "--bg:#f4efe4", "--font-size:15px", "--primary-hover:color-mix"} {
		if !strings.Contains(css, want) {
			t.Errorf("alfa's css is missing %q: %s", want, css)
		}
	}
	if b["themeColor"] != "#0b5d3b" {
		t.Errorf("alfa's theme colour = %v", b["themeColor"])
	}
	// nobody else wears it: another tenant, the platform space, the sign-in page
	for who, auth := range map[string]string{"beta": beta, "platform": admin, "guest": ""} {
		if css, _ := x.brandOf(auth)["css"].(string); !strings.Contains(css, "--primary:#7c2d2d;--primary-hover:#5f2121") || strings.Contains(css, "--link") {
			t.Errorf("%s's css: %s", who, css)
		}
	}
	// the operator wears it inside, and takes it off on the way out
	x.expect(x.call("POST", "/api/tenant/enter", map[string]any{"tenant": "alfa"}, admin), 200, "")
	if css, _ := x.brandOf(admin)["css"].(string); !strings.Contains(css, "#0b5d3b") {
		t.Errorf("the operator inside alfa: %s", css)
	}
	x.expect(x.call("POST", "/api/tenant/enter", map[string]any{"tenant": ""}, admin), 200, "")
	if css, _ := x.brandOf(admin)["css"].(string); strings.Contains(css, "#0b5d3b") {
		t.Errorf("the operator back in the platform space: %s", css)
	}
}

func TestTenantBrand_FilesStayInTheTenant(t *testing.T) {
	x := setupTenantBrand(t)
	admin := "sid:" + x.sid("Admin")
	alfa, beta := "sid:"+x.sid(alfaUser), "sid:"+x.sid(betaUser)
	x.expect(x.call("PUT", tenantURL+"alfa", map[string]any{
		"brand_logo":         x.uploadURL(admin, "mark.svg", `<svg xmlns="http://www.w3.org/2000/svg"><circle r="4"/></svg>`, "brand_logo"),
		"brand_heading_bold": x.uploadURL(admin, "head.ttf", "ttf bytes", "brand_heading_bold"),
	}, admin), 200, "")

	b := x.brandOf(alfa)
	logo, _ := b["logoImage"].(string)
	if !strings.HasPrefix(logo, "/assets/tenant/alfa/logo?v=") || b["favicon"] != logo {
		t.Fatalf("alfa's brand = %v", b)
	}
	css, _ := b["css"].(string)
	if !strings.Contains(css, "url(/assets/tenant/alfa/heading_bold?v=") || !strings.Contains(css, "format('truetype');font-weight:1 900") ||
		!strings.Contains(css, "--font-heading:ddcore-tenant-heading, system-ui, sans-serif") {
		t.Errorf("alfa's font: %s", css)
	}
	r := x.call("GET", logo, nil, alfa)
	if r.Status != 200 || !strings.Contains(string(r.Raw), "<circle") || r.Header.Get("Content-Type") != "image/svg+xml" ||
		!strings.Contains(r.Header.Get("Content-Security-Policy"), "sandbox") || strings.Contains(r.Header.Get("Cache-Control"), "public") {
		t.Fatalf("alfa's logo: %d %v %s", r.Status, r.Header, r.Raw)
	}
	if r := x.call("GET", "/assets/tenant/alfa/heading_bold", nil, alfa); r.Status != 200 || r.Header.Get("Content-Type") != "font/ttf" {
		t.Errorf("alfa's font: %d %v", r.Status, r.Header)
	}
	for who, auth := range map[string]string{"beta": beta, "platform": admin, "guest": ""} {
		if r := x.call("GET", logo, nil, auth); r.Status != http.StatusNotFound {
			t.Errorf("%s got alfa's logo: %d", who, r.Status)
		}
	}
	for _, p := range []string{"/assets/tenant/alfa/favicon", "/assets/tenant/alfa/title", "/assets/tenant/alfa/slug"} {
		if r := x.call("GET", p, nil, alfa); r.Status != http.StatusNotFound {
			t.Errorf("%s: %d, expected 404", p, r.Status)
		}
	}

	// alfa's file named in beta's record, past the controller, is not served
	logoURL := x.call("GET", tenantURL+"alfa", nil, admin).Body["data"].(map[string]any)["brand_logo"]
	x.asAdmin(func(c *engine.Ctx) error {
		_, err := c.DBSet("Site Tenant", "beta", engine.Doc{"brand_logo": logoURL}, true)
		return err
	})
	if r := x.call("GET", "/assets/tenant/beta/logo", nil, beta); r.Status != http.StatusNotFound {
		t.Errorf("beta was served a file uploaded to alfa: %d", r.Status)
	}
	// and the controller refuses it
	x.expect(x.call("PUT", tenantURL+"beta", map[string]any{"brand_favicon": logoURL}, admin), 417, "")
}

func TestTenantBrand_RefusesWhatWouldNotWork(t *testing.T) {
	x := setupTenantBrand(t)
	admin := "sid:" + x.sid("Admin")
	x.expect(x.call("PUT", tenantURL+"alfa", map[string]any{"brand_primary": "red;}"}, admin), 417, "")
	x.expect(x.call("PUT", tenantURL+"alfa", map[string]any{"brand_body_regular": x.uploadURL(admin, "font.txt", "x", "brand_body_regular")}, admin), 417, "")
	x.expect(x.call("PUT", tenantURL+"alfa", map[string]any{"brand_logo": x.uploadURL(admin, "logo.pdf", "x", "brand_logo")}, admin), 417, "")
	// hard to read is the operator's call: said, and saved
	r := x.call("PUT", tenantURL+"alfa", map[string]any{"brand_link": "#ffd400"}, admin)
	x.expect(r, 200, "")
	// the ratio survives translation: the test site speaks Portuguese
	if !strings.Contains(string(r.Raw), ":1)") {
		t.Errorf("no warning about a pale link: %s", r.Raw)
	}
	r = x.call("PUT", tenantURL+"alfa", map[string]any{"brand_link": "#1a1a1a"}, admin)
	if x.expect(r, 200, ""); strings.Contains(string(r.Raw), ":1)") {
		t.Errorf("a dark link was warned about: %s", r.Raw)
	}
}

func TestTenantBrand_FilesComeAndGo(t *testing.T) {
	x := setupTenantBrand(t)
	admin := "sid:" + x.sid("Admin")
	// a tenant created with its logo in the first save
	logo := x.uploadURL(admin, "mark.png", "png", "brand_logo")
	x.expect(x.call("POST", "/api/resource/Site%20Tenant", map[string]any{"slug": "gama", "title": "Gama", "brand_logo": logo}, admin), 200, "")
	x.expect(x.call("POST", "/api/tenant/enter", map[string]any{"tenant": "gama"}, admin), 200, "")
	if b := x.brandOf(admin); b["logoImage"] == nil {
		t.Fatalf("no logo after the first save: %v", b)
	}
	x.expect(x.call("POST", "/api/tenant/enter", map[string]any{"tenant": ""}, admin), 200, "")

	// one upload is one field's
	both := x.uploadURL(admin, "both.png", "png", "brand_logo")
	x.expect(x.call("PUT", tenantURL+"gama", map[string]any{"brand_logo": both, "brand_favicon": both}, admin), 417, "")

	// its File deleted: the site's logo is back, and the tenant still saves
	x.asAdmin(func(c *engine.Ctx) error {
		_, err := c.Q().Exec(c.Ctx, `DELETE FROM tab_file WHERE file_url = $1`, logo)
		return err
	})
	x.expect(x.call("POST", "/api/tenant/enter", map[string]any{"tenant": "gama"}, admin), 200, "")
	if b := x.brandOf(admin); b["logoImage"] != nil {
		t.Errorf("a deleted logo is still named: %v", b)
	}
	x.expect(x.call("POST", "/api/tenant/enter", map[string]any{"tenant": ""}, admin), 200, "")
	x.expect(x.call("PUT", tenantURL+"gama", map[string]any{"enabled": false}, admin), 200, "")
}

func TestTenantBrand_WarnsAboutEitherSide(t *testing.T) {
	x := setupTenantBrand(t)
	admin := "sid:" + x.sid("Admin")
	for _, v := range []map[string]any{
		{"brand_on_selected": "#fafafa"}, {"brand_sidebar_on_active": "#fafafa"}, {"brand_bg": "#202020"},
		{"brand_sidebar_bg": "#101820", "brand_sidebar_text": "#202830"},
	} {
		r := x.call("PUT", tenantURL+"beta", v, admin)
		if x.expect(r, 200, ""); !strings.Contains(string(r.Raw), ":1)") {
			t.Errorf("%v saved without a warning", v)
		}
		clear := map[string]any{}
		for k := range v {
			clear[k] = nil
		}
		x.expect(x.call("PUT", tenantURL+"beta", clear, admin), 200, "")
	}
	// a dark sidebar alone gets a text that reads
	r := x.call("PUT", tenantURL+"beta", map[string]any{"brand_sidebar_bg": "#101820"}, admin)
	if x.expect(r, 200, ""); strings.Contains(string(r.Raw), ":1)") {
		t.Errorf("a dark sidebar was warned about: %s", r.Raw)
	}
}

// shell opens a page of the desk as a signed-out browser, and returns the
// last_tenant cookie the answer sets: "" when it sets none, "-" when it deletes it.
func (x *env) shell(path, cookie string) (page, set string) {
	x.t.Helper()
	hdr := []string{}
	if cookie != "" {
		hdr = []string{"Cookie", tenantCookie + "=" + cookie}
	}
	r := x.call("GET", path, nil, "", hdr...)
	x.expect(r, 200, "")
	return r.Raw, cookieSet(r)
}

func cookieSet(r resp) string {
	for _, c := range (&http.Response{Header: r.Header}).Cookies() {
		if c.Name == tenantCookie {
			if c.MaxAge < 0 {
				return "-"
			}
			return c.Value
		}
	}
	return ""
}

func TestTenantBrand_OnTheSignInPage(t *testing.T) {
	x := setupTenantBrand(t)
	x.s.Desk = fstest.MapFS{"index.html": {Data: []byte("<html lang=\"en\"><head><title>ddcore</title></head></html>")}}
	admin := "sid:" + x.sid("Admin")
	x.expect(x.call("PUT", tenantURL+"alfa", map[string]any{
		"brand_primary": "#0b5d3b", "brand_sign_in": true,
		"brand_logo": x.uploadURL(admin, "mark.svg", `<svg xmlns="http://www.w3.org/2000/svg"/>`, "brand_logo"),
	}, admin), 200, "")
	x.expect(x.call("PUT", tenantURL+"beta", map[string]any{
		"brand_primary": "#123456",
		"brand_logo":    x.uploadURL(admin, "mark.svg", `<svg xmlns="http://www.w3.org/2000/svg"/>`, "brand_logo"),
	}, admin), 200, "")
	neutral, _ := x.shell("/login", "")
	if !strings.Contains(neutral, "--primary:#7c2d2d") {
		t.Fatalf("the site's own shell: %s", neutral)
	}

	// a link, and the last tenant this browser worked in
	for _, c := range []struct{ path, cookie, set string }{
		{"/login?tenant=alfa", "", "alfa"}, {"/login?tenant=ALFA", "beta", "alfa"}, {"/login/erp/alfa", "", "alfa"},
		{"/login/forgot?tenant=alfa", "", "alfa"}, {"/login", "alfa", ""}, {"/login/reset", "alfa", ""},
	} {
		page, set := x.shell(c.path, c.cookie)
		if !strings.Contains(page, "--primary:#0b5d3b") || !strings.Contains(page, "/assets/tenant/alfa/logo?v=") || set != c.set {
			t.Errorf("%v: cookie %q, page %s", c, set, page)
		}
	}
	// the boot behind that page agrees with it, and its files are served
	r := x.call("GET", "/api/boot", nil, "", "Cookie", tenantCookie+"=alfa")
	if !strings.Contains(r.Raw, "--primary:#0b5d3b") {
		t.Errorf("a guest's boot: %s", r.Raw)
	}
	if r := x.call("GET", "/assets/tenant/alfa/logo", nil, ""); r.Status != 200 {
		t.Errorf("alfa's logo on the sign-in page: %d", r.Status)
	}

	// beta has it off: it answers, byte for byte, as a tenant that is not there
	for _, slug := range []string{"beta", "nobody", "", "x'--"} {
		for _, cookie := range []string{"", "alfa"} {
			page, set := x.shell("/login?tenant="+url.QueryEscape(slug), cookie)
			want := ""
			if cookie != "" {
				want = "-"
			}
			if page != neutral || set != want {
				t.Errorf("?tenant=%q with cookie %q: cookie %q, page %s", slug, cookie, set, page)
			}
		}
		if page, _ := x.shell("/login", url.QueryEscape(slug)); page != neutral {
			t.Errorf("cookie %q: %s", slug, page)
		}
	}
	if r := x.call("GET", "/api/boot", nil, "", "Cookie", tenantCookie+"=beta"); strings.Contains(r.Raw, "#123456") || strings.Contains(r.Raw, "beta") {
		t.Errorf("a guest's boot names beta: %s", r.Raw)
	}
	if r := x.call("GET", "/assets/tenant/beta/logo", nil, ""); r.Status != http.StatusNotFound {
		t.Errorf("beta's logo went out to a guest: %d", r.Status)
	}
	// elsewhere ?tenant= is the page's own
	if page, set := x.shell("/app/Core/Lease?tenant=alfa", ""); page != neutral || set != "" {
		t.Errorf("a filter named tenant: cookie %q, page %s", set, page)
	}

	// a disabled tenant is gone from it
	x.expect(x.call("PUT", tenantURL+"alfa", map[string]any{"enabled": false}, admin), 200, "")
	if page, _ := x.shell("/login?tenant=alfa", ""); page != neutral {
		t.Errorf("a disabled tenant's look: %s", page)
	}
	if r := x.call("GET", "/assets/tenant/alfa/logo", nil, ""); r.Status != http.StatusNotFound {
		t.Errorf("a disabled tenant's logo: %d", r.Status)
	}
}

func TestTenantBrand_RemembersTheLastTenant(t *testing.T) {
	x := setupTenantBrand(t)
	admin := "sid:" + x.sid("Admin")
	if got := cookieSet(x.call("GET", "/api/boot", nil, "sid:"+x.sid(alfaUser))); got != "alfa" {
		t.Errorf("alfa's user: cookie %q", got)
	}
	boot := func(cookie string) string {
		return cookieSet(x.call("GET", "/api/boot", nil, "", "Cookie", "sid="+strings.TrimPrefix(admin, "sid:")+"; "+tenantCookie+"="+cookie))
	}
	if got := boot("alfa"); got != "-" {
		t.Errorf("the operator in the platform space: cookie %q", got)
	}
	x.expect(x.call("POST", "/api/tenant/enter", map[string]any{"tenant": "beta"}, admin), 200, "")
	if got := boot("alfa"); got != "beta" {
		t.Errorf("the operator inside beta: cookie %q", got)
	}
	if got := boot("beta"); got != "" {
		t.Errorf("the same tenant set the cookie again: %q", got)
	}
	// signed out, the name stays
	if got := cookieSet(x.call("POST", "/api/logout", nil, admin)); got != "" {
		t.Errorf("signing out touched the cookie: %q", got)
	}
	if got := cookieSet(x.call("GET", "/api/boot", nil, "", "Cookie", tenantCookie+"=beta")); got != "" {
		t.Errorf("a guest's boot touched the cookie: %q", got)
	}
}
