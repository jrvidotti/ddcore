package api

import (
	"os"
	"path/filepath"
	"testing"
)

// `newTab` is the desk's to act on: boot hands it over, on the entries that
// declare it and on no other, past the filters and the translation (#200).
func TestBoot_WorkspaceNewTab(t *testing.T) {
	dir := testApp(t)
	src := `import { defineWorkspace } from "@ddcore/sdk";
export default defineWorkspace({ name: "Abas", label: "Abas",
  sidebar: [{ label: "Manual", route: "/docs/", newTab: true }, { label: "Pessoas", doctype: "Pessoa" }],
  shortcuts: [{ label: "Manual", route: "/docs/", newTab: true }, { label: "Pessoas", doctype: "Pessoa" }],
  links: [{ label: "Ajuda", items: [{ label: "Pessoas", doctype: "Pessoa", newTab: true }, { label: "Pessoas", doctype: "Pessoa" }] }] });`
	if err := os.WriteFile(filepath.Join(dir, "workspaces", "abas.workspace.ts"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	x := setupSite(t, dir, false)
	r := x.call("GET", "/api/boot", nil, "sid:"+x.sid("ana@x.com"))
	x.expect(r, 200, "")
	data, _ := r.Body["data"].(map[string]any)
	list, _ := data["workspaces"].([]any)
	var ws map[string]any
	for _, w := range list {
		if m, _ := w.(map[string]any); m["name"] == "Abas" {
			ws = m
		}
	}
	if ws == nil {
		t.Fatalf("boot has no Abas: %v", list)
	}
	check := func(where string, v any) {
		t.Helper()
		items, _ := v.([]any)
		if len(items) != 2 {
			t.Fatalf("%s = %v", where, v)
		}
		first, second := items[0].(map[string]any), items[1].(map[string]any)
		if first["newTab"] != true {
			t.Errorf("%s lost newTab: %v", where, first)
		}
		if _, ok := second["newTab"]; ok {
			t.Errorf("%s gained newTab: %v", where, second)
		}
	}
	check("sidebar", ws["sidebar"])
	check("shortcuts", ws["shortcuts"])
	groups, _ := ws["links"].([]any)
	if len(groups) != 1 {
		t.Fatalf("links = %v", ws["links"])
	}
	check("links", groups[0].(map[string]any)["items"])
}
