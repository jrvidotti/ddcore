package api

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jrvidotti/ddcore/internal/engine"
)

// linksApp is the test app with links in the sidebar's footer.
func linksApp(t *testing.T) string {
	t.Helper()
	dir := testApp(t)
	for rel, src := range map[string]string{
		"ddcore.app.ts": `import { defineApp } from "@ddcore/sdk";
export default defineApp({ name: "demo", title: "Demo", roles: ["Gestor"], desk: { links: [
  { label: "Support", route: "/support", icon: "smartphone", newTab: true, space: "tenant" },
  { label: "Tenants", doctype: "Site Tenant", space: "platform" },
  { label: "Settings Link", doctype: "Settings" },
  { label: "Manual", route: "/docs/" },
] } });`,
		"translations/pt-BR.csv": "Support,Suporte,\n",
	} {
		os.MkdirAll(filepath.Join(dir, filepath.Dir(rel)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func bootLinks(x *env, auth string) (labels string, list []any) {
	x.t.Helper()
	r := x.call("GET", "/api/boot", nil, auth)
	x.expect(r, 200, "")
	data, _ := r.Body["data"].(map[string]any)
	list, _ = data["deskLinks"].([]any)
	var out []string
	for _, l := range list {
		out = append(out, fmt.Sprint(l.(map[string]any)["label"]))
	}
	return strings.Join(out, ","), list
}

// Boot hands each reader the links of their space that they may open, with the
// labels in their language (#204).
func TestBoot_DeskLinks(t *testing.T) {
	x := setupTenantsWith(t, linksApp(t))
	if got, _ := bootLinks(x, "sid:"+x.sid("Admin")); got != "Tenants,Settings Link,Manual" {
		t.Errorf("the platform sees %q", got)
	}
	got, list := bootLinks(x, "sid:"+x.sid(alfaUser))
	if got != "Suporte,Settings Link,Manual" {
		t.Fatalf("a tenant's user sees %q", got)
	}
	first := list[0].(map[string]any)
	if first["newTab"] != true || first["route"] != "/support" || first["icon"] != "smartphone" {
		t.Errorf("the link lost a key: %v", first)
	}
}

// Without a role that reads the DocType, its link is not sent.
func TestBoot_DeskLinksOfTheReader(t *testing.T) {
	x := setupSite(t, linksApp(t), false)
	if got, _ := bootLinks(x, "sid:"+x.sid("ze@x.com")); strings.Contains(got, "Settings Link") || !strings.Contains(got, "Manual") {
		t.Errorf("a user without the role sees %q", got)
	}
	// the portals are all a Website User sees
	x.asAdmin(func(c *engine.Ctx) error {
		d, _ := c.NewDoc("User", engine.Doc{"email": "web@x.com", "full_name": "Web", "user_type": "Website User", "new_password": "segredo123"})
		_, err := c.Insert(d, engine.SaveOpts{})
		return err
	})
	if got, list := bootLinks(x, "sid:"+x.sid("web@x.com")); len(list) != 0 {
		t.Errorf("a Website User sees %q", got)
	}
}
