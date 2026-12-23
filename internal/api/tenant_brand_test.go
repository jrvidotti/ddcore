package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	url := x.call("GET", tenantURL+"alfa", nil, admin).Body["data"].(map[string]any)["brand_logo"]
	x.asAdmin(func(c *engine.Ctx) error {
		_, err := c.DBSet("Site Tenant", "beta", engine.Doc{"brand_logo": url}, true)
		return err
	})
	if r := x.call("GET", "/assets/tenant/beta/logo", nil, beta); r.Status != http.StatusNotFound {
		t.Errorf("beta was served a file uploaded to alfa: %d", r.Status)
	}
	// and the controller refuses it
	x.expect(x.call("PUT", tenantURL+"beta", map[string]any{"brand_favicon": url}, admin), 417, "")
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
