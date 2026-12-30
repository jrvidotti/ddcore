package api

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// docPermApp is the share app with a controller that denies write on the notes
// whose body is "locked".
func docPermApp(t *testing.T) string {
	t.Helper()
	dir := sharesAPIApp(t)
	src := `import { defineController } from "@ddcore/sdk";
export default defineController("Shared Note", {
  hasPermission(doc, ptype) { if (ptype === "write" && doc && doc.body === "locked") return false; },
  methods: { lock(doc) { doc.body = "locked"; doc.save(); return 1; } },
});`
	if err := os.WriteFile(filepath.Join(dir, "doctypes/shared_note/shared_note.controller.ts"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// docPerm is the "_perm" of a document answered by the API.
func docPerm(t *testing.T, doc any) map[string]any {
	t.Helper()
	p, ok := doc.(map[string]any)["_perm"].(map[string]any)
	if !ok {
		t.Fatalf("the answer carries no _perm: %v", doc)
	}
	return p
}

// The desk draws a form from the permissions on its document, which every
// answer it loads one from carries: a controller's hasPermission may deny on
// one document what the role allows on the DocType (#211).
func TestDocPerm_ControllerDenial(t *testing.T) {
	x := setupSharesAPIIn(t, docPermApp(t))
	editor := "sid:" + x.sid(shareEditorUser)
	const n1, n2 = "/api/resource/Shared%20Note/N1", "/api/resource/Shared%20Note/N2"

	r := x.call("GET", n1, nil, editor)
	x.expect(r, 200, "")
	want := map[string]any{"write": true, "delete": true, "share": true, "submit": false, "cancel": false, "amend": false}
	if got := docPerm(t, r.Body["data"]); !maps.Equal(got, want) {
		t.Fatalf("_perm = %v, want %v", got, want)
	}

	// the answer of the save that locks it already says so
	r = x.call("PUT", n1, map[string]any{"body": "locked"}, editor)
	x.expect(r, 200, "")
	want["write"] = false
	if got := docPerm(t, r.Body["data"]); !maps.Equal(got, want) {
		t.Fatalf("after the save, _perm = %v, want %v", got, want)
	}
	r = x.call("GET", n1, nil, editor)
	if got := docPerm(t, r.Body["data"]); !maps.Equal(got, want) {
		t.Fatalf("on a reload, _perm = %v, want %v", got, want)
	}

	// and so does a controller method's
	r = x.call("POST", n2+"/lock", map[string]any{}, editor)
	x.expect(r, 200, "")
	if got := docPerm(t, r.Body["data"].(map[string]any)["doc"]); got["write"] != false {
		t.Fatalf("after the method, _perm = %v", got)
	}

	// a list answers no permissions per row
	r = x.call("GET", "/api/resource/Shared%20Note", nil, editor)
	for _, row := range r.Body["data"].([]any) {
		if _, ok := row.(map[string]any)["_perm"]; ok {
			t.Fatalf("a list row carries _perm: %v", row)
		}
	}
}

// A share answers for its own document: write on one note is not write on
// another the same user only reads.
func TestDocPerm_Share(t *testing.T) {
	x := setupSharesAPIIn(t, docPermApp(t))
	editor, plain := "sid:"+x.sid(shareEditorUser), "sid:"+x.sid(sharePlainUser)
	for id, write := range map[string]bool{"N1": true, "N2": false} {
		x.expect(x.call("POST", "/api/shares/add", map[string]any{"doctype": "Shared Note", "id": id, "user": sharePlainUser, "read": true, "write": write}, editor), 200, "")
	}
	for id, write := range map[string]bool{"N1": true, "N2": false} {
		r := x.call("GET", "/api/resource/Shared%20Note/"+id, nil, plain)
		x.expect(r, 200, "")
		if got := docPerm(t, r.Body["data"]); got["write"] != write || got["delete"] != false || got["share"] != false {
			t.Errorf("%s: _perm = %v, want write %v alone", id, got, write)
		}
	}
}

// _perm is answered, never taken: one sent back grants nothing and is not
// recorded as a change.
func TestDocPerm_SentBackIsIgnored(t *testing.T) {
	x := setupSharesAPIIn(t, docPermApp(t))
	editor := "sid:" + x.sid(shareEditorUser)
	const n1 = "/api/resource/Shared%20Note/N1"
	forged := map[string]any{"write": true, "submit": true}

	r := x.call("PUT", n1, map[string]any{"body": "locked", "_perm": forged}, editor)
	x.expect(r, 200, "")
	if got := docPerm(t, r.Body["data"]); got["write"] != false || got["submit"] != false {
		t.Fatalf("_perm = %v", got)
	}
	x.expect(x.call("PUT", n1, map[string]any{"body": "open", "_perm": forged}, editor), 403, "PermissionError")
	r = x.call("GET", "/api/versions/Shared%20Note/N1", nil, editor)
	x.expect(r, 200, "")
	if s := string(r.Raw); len(s) == 0 || strings.Contains(s, "_perm") {
		t.Fatalf("the version records _perm: %s", s)
	}
}

// The workflow state's allowEdit is part of write, and leaves the actions the
// state offers as they were.
func TestDocPerm_WorkflowState(t *testing.T) {
	wf := setupWorkflowEnv(t)
	x := wf.x
	r := x.call("POST", "/api/resource/Artigo", map[string]any{"titulo": "A", "conteudo": "longo o bastante"}, wf.autor)
	x.expect(r, 200, "")
	created := r.Body["data"].(map[string]any)
	if got := docPerm(t, created); got["write"] != true {
		t.Fatalf("on insert, _perm = %v", got)
	}
	r = x.call("POST", "/api/workflow/apply", map[string]any{"doctype": "Artigo", "id": created["id"], "action": "Submit for Approval"}, wf.autor)
	x.expect(r, 200, "")
	if got := docPerm(t, r.Body["data"]); got["write"] != false {
		t.Fatalf("the author still writes a document pending approval: %v", got)
	}
	r = x.call("GET", "/api/resource/Artigo/"+fmt.Sprint(created["id"]), nil, wf.editor)
	doc := r.Body["data"].(map[string]any)
	if got := docPerm(t, doc); got["write"] != true {
		t.Fatalf("the approver's _perm = %v", got)
	}
	if acts := doc["_workflow"].(map[string]any)["actions"].([]any); len(acts) != 2 {
		t.Fatalf("the approver's actions = %v", acts)
	}
}
