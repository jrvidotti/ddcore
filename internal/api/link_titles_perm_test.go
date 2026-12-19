package api

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jrvidotti/ddcore/internal/engine"
)

// TestLinkTitlesFollowFieldRead: _linkTitles is keyed by the linked id, so a
// Link the user may not read must leave no title behind, in the document and
// in its child rows, on every answer that carries titles.
func TestLinkTitlesFollowFieldRead(t *testing.T) {
	dir := sec02APIApp(t)
	for rel, src := range map[string]string{
		"doctypes/clinic/clinic.doctype.ts": `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Clinic", idGeneration: { field: "code" }, titleField: "label_name",
  fields: [
    { fieldname: "code", fieldtype: "Data", label: "Code", reqd: true },
    { fieldname: "label_name", fieldtype: "Data", label: "Name" },
  ],
  permissions: [{ role: "Gestor", read: true }, { role: "HR", read: true }] });`,
		"doctypes/visit/visit.doctype.ts": `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Visit", isChild: true,
  fields: [
    { fieldname: "note", fieldtype: "Data", label: "Note" },
    { fieldname: "clinic", fieldtype: "Link", options: "Clinic", label: "Clinic", permlevel: 1 },
  ] });`,
		"doctypes/leave/leave.doctype.ts": `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Leave", idGeneration: { field: "title" },
  fields: [
    { fieldname: "title", fieldtype: "Data", label: "Title", reqd: true },
    { fieldname: "office", fieldtype: "Link", options: "Clinic", label: "Office" },
    { fieldname: "clinic", fieldtype: "Link", options: "Clinic", label: "Clinic", permlevel: 1 },
    { fieldname: "visits", fieldtype: "Table", options: "Visit", label: "Visits" },
  ],
  permissions: [
    { role: "Gestor", read: true, write: true },
    { role: "HR", read: true, write: true },
    { role: "HR", permlevel: 1, read: true, write: true },
  ] });`,
		"doctypes/leave/leave.controller.ts": `import { defineController } from "@ddcore/sdk";
export default defineController("Leave", { methods: { touch() { return 1; } } });`,
	} {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	x := setupApp(t, dir)
	x.asAdmin(func(c *engine.Ctx) error {
		for _, d := range []struct {
			dt  string
			doc engine.Doc
		}{
			{"User", engine.Doc{"email": "hr@x.com", "full_name": "HR", "new_password": "segredo123",
				"roles": []any{map[string]any{"role": "HR"}}}},
			{"Clinic", engine.Doc{"code": "C-OPEN", "label_name": "Main Office"}},
			{"Clinic", engine.Doc{"code": "C-PARENT", "label_name": "Oncology"}},
			{"Clinic", engine.Doc{"code": "C-CHILD", "label_name": "Psychiatry"}},
			{"Leave", engine.Doc{"title": "L1", "office": "C-OPEN", "clinic": "C-PARENT",
				"visits": []any{map[string]any{"note": "first", "clinic": "C-CHILD"}}}},
		} {
			doc, err := c.NewDoc(d.dt, d.doc)
			if err != nil {
				return err
			}
			if _, err := c.Insert(doc, engine.SaveOpts{}); err != nil {
				return err
			}
		}
		return nil
	})
	ana, hr := "sid:"+x.sid("ana@x.com"), "sid:"+x.sid("hr@x.com")

	for _, req := range [][2]string{{"GET", "/api/resource/Leave/L1"}, {"POST", "/api/resource/Leave/L1/touch"}} {
		t.Run(fmt.Sprint(req), func(t *testing.T) {
			r := x.call(req[0], req[1], nil, ana)
			x.expect(r, 200, "")
			if !strings.Contains(r.Raw, "Main Office") {
				t.Errorf("the title of a readable link is missing: %s", r.Raw)
			}
			for _, secret := range []string{"C-PARENT", "Oncology", "C-CHILD", "Psychiatry"} {
				if strings.Contains(r.Raw, secret) {
					t.Errorf("leaked %s: %s", secret, r.Raw)
				}
			}
			r = x.call(req[0], req[1], nil, hr)
			x.expect(r, 200, "")
			for _, want := range []string{"Main Office", "Oncology", "Psychiatry"} {
				if !strings.Contains(r.Raw, want) {
					t.Errorf("hr should get the title %s: %s", want, r.Raw)
				}
			}
		})
	}
}
