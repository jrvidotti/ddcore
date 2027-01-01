package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jrvidotti/ddcore/internal/cerr"
	"github.com/jrvidotti/ddcore/internal/js"
)

// onDeleteApp is the shape of #213: a Ticket with messages that go with it,
// logs that only cite it and orders that hold it.
func onDeleteApp() map[string]string {
	perm := `permissions: [{ role: "Gestor", read: true, write: true, create: true, delete: true }]`
	doctype := func(name, props, fields string) string {
		return fmt.Sprintf(`import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: %q, idGeneration: { field: "code" }, %s
  fields: [{ fieldname: "code", fieldtype: "Data", label: "Code", reqd: true }, %s] });`, name, props, fields)
	}
	return map[string]string{
		"ddcore.app.ts": `import { defineApp } from "@ddcore/sdk";
export default defineApp({ name: "demo", title: "Demo", roles: ["Gestor", "Arquivista"] });`,
		"doctypes/ticket/ticket.doctype.ts": doctype("Ticket", perm+", allowRename: true,",
			`{ fieldname: "twin", fieldtype: "Link", label: "Twin", options: "Ticket" }`),
		"doctypes/ticket/ticket.controller.ts": `import { defineController } from "@ddcore/sdk";
export default defineController("Ticket", {
  onTrash(doc) { if (doc.code === "HOOK") for (const o of ddcore.db.getAll("Order", { filters: { ticket: doc.id } })) ddcore.deleteDoc("Order", o.id, { ignorePermissions: true }); },
  afterDelete(doc) { ddcore.newDoc("Trail", { code: "after:Ticket:" + doc.id }).insert({ ignorePermissions: true }); },
});`,
		// only the Arquivista works with these: a Gestor has no permission on them
		"doctypes/message/message.doctype.ts": doctype("Message", `permissions: [{ role: "Arquivista", read: true, write: true, create: true, delete: true }],`,
			`{ fieldname: "ticket", fieldtype: "Link", label: "Ticket", options: "Ticket", reqd: true, onDelete: "cascade" },
   { fieldname: "reply_to", fieldtype: "Link", label: "Reply To", options: "Message" },
   { fieldname: "stuck", fieldtype: "Check", label: "Stuck" }`),
		"doctypes/message/message.controller.ts": `import { defineController } from "@ddcore/sdk";
export default defineController("Message", {
  onTrash(doc) {
    if (doc.stuck) ddcore.throw("this message stays");
    ddcore.newDoc("Trail", { code: "trash:Message:" + doc.id + ":" + (doc.flags.cascadeFrom ? doc.flags.cascadeFrom.doctype + ":" + doc.flags.cascadeFrom.id : "-") }).insert({ ignorePermissions: true });
  },
});`,
		"doctypes/reaction/reaction.doctype.ts": doctype("Reaction", perm+",",
			`{ fieldname: "message", fieldtype: "Link", label: "Message", options: "Message", onDelete: "cascade" },
   { fieldname: "ticket", fieldtype: "Link", label: "Ticket", options: "Ticket", onDelete: "cascade" }`),
		"doctypes/trail/trail.doctype.ts": doctype("Trail", perm+",", `{ fieldname: "note", fieldtype: "Data", label: "Note" }`),
		"doctypes/log/log.doctype.ts": doctype("Log", perm+",",
			`{ fieldname: "ticket", fieldtype: "Link", label: "Ticket", options: "Ticket", onDelete: "setNull" },
   { fieldname: "ref_type", fieldtype: "Data", label: "Ref Type" },
   { fieldname: "ref_id", fieldtype: "Dynamic Link", label: "Ref", options: "ref_type", onDelete: "setNull" }`),
		"doctypes/note/note.doctype.ts": doctype("Note", perm+", trackChanges: true,",
			`{ fieldname: "ref_type", fieldtype: "Data", label: "Ref Type" },
   { fieldname: "ref_id", fieldtype: "Dynamic Link", label: "Ref", options: "ref_type", onDelete: "setNull" }`),
		"doctypes/order/order.doctype.ts": doctype("Order", perm+",",
			`{ fieldname: "ticket", fieldtype: "Link", label: "Ticket", options: "Ticket" }`),
		"doctypes/invoice/invoice.doctype.ts": doctype("Invoice", `submittable: true, permissions: [{ role: "Gestor", read: true, write: true, create: true, delete: true, submit: true, cancel: true }],`,
			`{ fieldname: "ticket", fieldtype: "Link", label: "Ticket", options: "Ticket", onDelete: "cascade" },
   { fieldname: "origin", fieldtype: "Link", label: "Origin", options: "Ticket", onDelete: "setNull" },
   { fieldname: "lines", fieldtype: "Table", label: "Lines", options: "Invoice Line" }`),
		"doctypes/invoice_line/invoice_line.doctype.ts": `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Invoice Line", isChild: true,
  fields: [{ fieldname: "ticket", fieldtype: "Link", label: "Ticket", options: "Ticket", onDelete: "setNull" },
    { fieldname: "held", fieldtype: "Link", label: "Held", options: "Ticket" }] });`,
		// each of the two goes with the other
		"doctypes/yin/yin.doctype.ts":   doctype("Yin", perm+",", `{ fieldname: "yang", fieldtype: "Link", label: "Yang", options: "Yang", onDelete: "cascade" }`),
		"doctypes/yang/yang.doctype.ts": doctype("Yang", perm+",", `{ fieldname: "yin", fieldtype: "Link", label: "Yin", options: "Yin", onDelete: "cascade" }`),
		"doctypes/yang/yang.controller.ts": `import { defineController } from "@ddcore/sdk";
export default defineController("Yang", {
  onTrash(doc) { if (doc.code === "EAGER") ddcore.deleteDoc("Yin", doc.yin, { ignorePermissions: true }); },
});`,
		// a tree whose nodes go with their company
		"doctypes/company/company.doctype.ts": doctype("Company", perm+",", `{ fieldname: "note", fieldtype: "Data", label: "Note" }`),
		"doctypes/area/area.doctype.ts": doctype("Area", "isTree: true, "+perm+",",
			`{ fieldname: "company", fieldtype: "Link", label: "Company", options: "Company", onDelete: "cascade" }`),
	}
}

const onDeleteUser = "ticket.user@x.com"

func setupOnDelete(t *testing.T) *Engine {
	t.Helper()
	e := setupWith(t, onDeleteApp())
	runAs(t, e, "Admin", func(c *Ctx) error {
		if err := insertDoc(c, "User", Doc{"email": onDeleteUser, "full_name": "T", "roles": []any{map[string]any{"role": "Gestor"}}}); err != nil {
			return err
		}
		return insertDoc(c, "Ticket", Doc{"code": "T1"})
	})
	return e
}

func insertAll(c *Ctx, doctype string, docs ...Doc) error {
	for _, d := range docs {
		if err := insertDoc(c, doctype, d); err != nil {
			return fmt.Errorf("%s %v: %w", doctype, d["code"], err)
		}
	}
	return nil
}

func wantGone(t *testing.T, c *Ctx, gone bool, doctype string, ids ...string) {
	t.Helper()
	for _, id := range ids {
		ok, err := c.idExists(doctype, id)
		if err != nil {
			t.Fatal(err)
		}
		if ok == gone {
			t.Errorf("%s %s exists = %v", doctype, id, ok)
		}
	}
}

func TestOnDeleteSetNull(t *testing.T) {
	e := setupOnDelete(t)
	runAs(t, e, "Admin", func(c *Ctx) error {
		if err := insertAll(c, "Ticket", Doc{"code": "T2"}); err != nil {
			return err
		}
		if err := insertAll(c, "Log", Doc{"code": "L1", "ticket": "T1"}, Doc{"code": "L2", "ticket": "T2"},
			Doc{"code": "L3", "ref_type": "Ticket", "ref_id": "T1"}); err != nil {
			return err
		}
		if err := insertAll(c, "Note", Doc{"code": "N1", "ref_type": "Ticket", "ref_id": "T1"}); err != nil {
			return err
		}
		// a submitted document, and a child row of it
		inv, err := c.NewDoc("Invoice", Doc{"code": "I1", "origin": "T1", "lines": []any{map[string]any{"ticket": "T1"}, map[string]any{"ticket": "T2"}}})
		if err != nil {
			return err
		}
		if inv, err = c.Insert(inv, SaveOpts{}); err != nil {
			return err
		}
		_, err = c.Submit(inv)
		return err
	})
	runAs(t, e, onDeleteUser, func(c *Ctx) error {
		before, err := c.GetDoc("Log", "L1")
		if err != nil {
			return err
		}
		if err := c.Delete("Ticket", "T1", false, false); err != nil {
			return err
		}
		wantGone(t, c, true, "Ticket", "T1")
		for _, w := range []struct{ doctype, id, field, want string }{
			{"Log", "L1", "ticket", ""}, {"Log", "L2", "ticket", "T2"},
			{"Log", "L3", "ref_id", ""}, {"Log", "L3", "ref_type", ""},
			{"Note", "N1", "ref_id", ""}, {"Invoice", "I1", "origin", ""},
		} {
			d, err := c.GetDoc(w.doctype, w.id)
			if err != nil {
				return err
			}
			if d.Str(w.field) != w.want {
				t.Errorf("%s %s.%s = %q, want %q", w.doctype, w.id, w.field, d.Str(w.field), w.want)
			}
		}
		inv, err := c.GetDoc("Invoice", "I1")
		if err != nil {
			return err
		}
		if l := inv.Children("lines"); len(l) != 2 || l[0].Str("ticket") != "" || l[1].Str("ticket") != "T2" {
			t.Errorf("lines = %v", l)
		}
		after, err := c.GetDoc("Log", "L1")
		if err != nil {
			return err
		}
		if after.Str("modified") != before.Str("modified") {
			t.Error("setNull moved modified")
		}
		// only the DocType that tracks changes has a Version
		if n := mergeCount(t, c, `SELECT count(*) FROM tab_version WHERE ref_doctype = 'Log'`); n != 0 {
			t.Errorf("Log has %d Versions", n)
		}
		var raw []byte
		if err := c.Q().QueryRow(c.Ctx, `SELECT data FROM tab_version WHERE ref_doctype = 'Note' AND doc_id = 'N1' AND owner = $1`, onDeleteUser).Scan(&raw); err != nil {
			return err
		}
		var v struct{ Changed map[string][]any }
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		if fmt.Sprint(v.Changed) != "map[ref_id:[T1 <nil>] ref_type:[Ticket <nil>]]" {
			t.Errorf("Version = %s", raw)
		}
		return nil
	})
}

func TestOnDeleteCascade(t *testing.T) {
	e := setupOnDelete(t)
	runAs(t, e, "Admin", func(c *Ctx) error {
		// M2 answers M1 through a blocking link: both go, so neither is held
		if err := insertAll(c, "Message", Doc{"code": "M1", "ticket": "T1"}, Doc{"code": "M2", "ticket": "T1", "reply_to": "M1"}); err != nil {
			return err
		}
		return insertAll(c, "Reaction", Doc{"code": "R1", "message": "M2", "ticket": "T1"}, Doc{"code": "R2", "message": "M1"}, Doc{"code": "R3"})
	})
	// the user has no permission at all on Message
	runAs(t, e, onDeleteUser, func(c *Ctx) error { return c.Delete("Ticket", "T1", false, false) })
	runAs(t, e, "Admin", func(c *Ctx) error {
		wantGone(t, c, true, "Ticket", "T1")
		wantGone(t, c, true, "Message", "M1", "M2")
		wantGone(t, c, true, "Reaction", "R1", "R2")
		wantGone(t, c, false, "Reaction", "R3")
		wantGone(t, c, false, "Trail", "trash:Message:M1:Ticket:T1", "trash:Message:M2:Ticket:T1", "after:Ticket:T1")
		if n := mergeCount(t, c, `SELECT count(*) FROM tab_version WHERE deleted AND ref_doctype IN ('Message', 'Reaction', 'Ticket')`); n != 5 {
			t.Errorf("%d deletion Versions, want 5", n)
		}
		if n := mergeCount(t, c, `SELECT count(*) FROM tab_audit_event WHERE target_doctype = 'Message' AND target_id = 'M1'
			AND detail #>> '{cascade_from,id}' = 'T1'`); n != 1 {
			t.Errorf("the audit trail does not name the cause")
		}
		return nil
	})
}

// A refusal anywhere leaves everything as it was, also for code that catches it.
func TestOnDeleteRefusalChangesNothing(t *testing.T) {
	for name, c := range map[string]struct {
		seed func(c *Ctx) error
		want string
	}{
		"blocked root": {func(c *Ctx) error { return insertAll(c, "Order", Doc{"code": "O1", "ticket": "T1"}) }, "Order O1"},
		"blocked member": {func(c *Ctx) error {
			if err := insertAll(c, "Ticket", Doc{"code": "T9"}); err != nil {
				return err
			}
			return insertAll(c, "Message", Doc{"code": "M9", "ticket": "T9", "reply_to": "M1"})
		}, "Message M9"},
		"refusing onTrash": {func(c *Ctx) error { return insertAll(c, "Message", Doc{"code": "M3", "ticket": "T1", "stuck": 1}) }, "this message stays"},
		"submitted member": {func(c *Ctx) error {
			inv, err := c.NewDoc("Invoice", Doc{"code": "I1", "ticket": "T1"})
			if err != nil {
				return err
			}
			if inv, err = c.Insert(inv, SaveOpts{}); err != nil {
				return err
			}
			_, err = c.Submit(inv)
			return err
		}, "I1"},
		"blocked by a child row": {func(c *Ctx) error {
			return insertAll(c, "Invoice", Doc{"code": "I2", "lines": []any{map[string]any{"held": "T1"}}})
		}, "Invoice I2"},
	} {
		t.Run(name, func(t *testing.T) {
			e := setupOnDelete(t)
			runAs(t, e, "Admin", func(x *Ctx) error {
				if err := insertAll(x, "Message", Doc{"code": "M1", "ticket": "T1"}); err != nil {
					return err
				}
				if err := insertAll(x, "Log", Doc{"code": "L1", "ticket": "T1"}); err != nil {
					return err
				}
				return c.seed(x)
			})
			runAs(t, e, "Admin", func(x *Ctx) error {
				err := x.Delete("Ticket", "T1", false, false)
				if err == nil || !strings.Contains(err.Error(), c.want) {
					t.Fatalf("want %q, got %v", c.want, err)
				}
				wantGone(t, x, false, "Ticket", "T1")
				wantGone(t, x, false, "Message", "M1")
				wantGone(t, x, true, "Trail", "trash:Message:M1:Ticket:T1")
				l, err := x.GetDoc("Log", "L1")
				if err != nil {
					return err
				}
				if l.Str("ticket") != "T1" {
					t.Error("the log was cleared")
				}
				if len(x.owner().deleting) != 0 {
					t.Errorf("still deleting %v", x.owner().deleting)
				}
				return nil
			})
		})
	}
}

// force lifts what refuses, not what the DocType declared.
func TestOnDeleteForce(t *testing.T) {
	e := setupOnDelete(t)
	runAs(t, e, "Admin", func(c *Ctx) error {
		for doctype, d := range map[string]Doc{"Order": {"code": "O1", "ticket": "T1"}, "Message": {"code": "M1", "ticket": "T1"}, "Log": {"code": "L1", "ticket": "T1"}} {
			if err := insertAll(c, doctype, d); err != nil {
				return err
			}
		}
		if err := c.Delete("Ticket", "T1", false, true); err != nil {
			return err
		}
		wantGone(t, c, true, "Message", "M1")
		o, err := c.GetDoc("Order", "O1")
		if err != nil {
			return err
		}
		l, err := c.GetDoc("Log", "L1")
		if err != nil {
			return err
		}
		if o.Str("ticket") != "T1" || l.Str("ticket") != "" {
			t.Errorf("order %q, log %q", o.Str("ticket"), l.Str("ticket"))
		}
		return nil
	})
}

func TestOnDeleteCycles(t *testing.T) {
	e := setupOnDelete(t)
	for _, yang := range []string{"PLAIN", "EAGER"} { // EAGER's onTrash deletes its Yin itself
		for _, first := range []string{"Yin", "Yang"} {
			runAs(t, e, "Admin", func(c *Ctx) error {
				if err := insertAll(c, "Yin", Doc{"code": "Y"}); err != nil {
					return err
				}
				if err := insertAll(c, "Yang", Doc{"code": yang, "yin": "Y"}); err != nil {
					return err
				}
				if _, err := c.DBSet("Yin", "Y", map[string]any{"yang": yang}, false); err != nil {
					return err
				}
				id := map[string]string{"Yin": "Y", "Yang": yang}[first]
				if err := c.Delete(first, id, false, false); err != nil {
					return fmt.Errorf("%s from %s: %w", yang, first, err)
				}
				wantGone(t, c, true, "Yin", "Y")
				wantGone(t, c, true, "Yang", yang)
				return nil
			})
		}
	}
	runAs(t, e, "Admin", func(c *Ctx) error {
		// a document that links to itself is not held by itself
		if _, err := c.DBSet("Ticket", "T1", map[string]any{"twin": "T1"}, false); err != nil {
			return err
		}
		return c.Delete("Ticket", "T1", false, false)
	})
}

// An onTrash still unblocks its own document, as it did before onDelete.
func TestOnDeleteAfterOnTrash(t *testing.T) {
	e := setupOnDelete(t)
	runAs(t, e, "Admin", func(c *Ctx) error {
		if err := insertAll(c, "Ticket", Doc{"code": "HOOK"}); err != nil {
			return err
		}
		if err := insertAll(c, "Order", Doc{"code": "O1", "ticket": "HOOK"}); err != nil {
			return err
		}
		p, err := c.PreviewDelete("Ticket", "HOOK")
		if err != nil {
			return err
		}
		if len(p.Blockers) != 1 || !p.OnTrash {
			t.Errorf("preview = %+v", p)
		}
		if err := c.Delete("Ticket", "HOOK", false, false); err != nil {
			return err
		}
		wantGone(t, c, true, "Order", "O1")
		return nil
	})
}

func TestOnDeleteTree(t *testing.T) {
	e := setupOnDelete(t)
	runAs(t, e, "Admin", func(c *Ctx) error {
		if err := insertAll(c, "Company", Doc{"code": "C1"}, Doc{"code": "C2"}); err != nil {
			return err
		}
		if err := insertAll(c, "Area", Doc{"code": "A", "is_group": 1, "company": "C1"}, Doc{"code": "B", "parent_area": "A", "company": "C1"},
			Doc{"code": "X", "is_group": 1, "company": "C2"}, Doc{"code": "Y", "parent_area": "X"}); err != nil {
			return err
		}
		if err := c.Delete("Company", "C1", false, false); err != nil {
			return err
		}
		wantGone(t, c, true, "Area", "A", "B")
		// Y is a child that stays, so X cannot go
		p, err := c.PreviewDelete("Company", "C2")
		if err != nil {
			return err
		}
		if len(p.Refusals) != 1 || len(p.Blockers) != 0 {
			t.Errorf("preview = %+v", p)
		}
		for _, force := range []bool{false, true} {
			if err := c.Delete("Company", "C2", false, force); err == nil || cerr.From(err).Type != "LinkExistsError" {
				t.Errorf("force %v: %v", force, err)
			}
		}
		wantGone(t, c, false, "Area", "X", "Y")
		return nil
	})
}

// A merge moves the links first, so nothing is emptied or taken along.
func TestOnDeleteMerge(t *testing.T) {
	e := setupOnDelete(t)
	runAs(t, e, "Admin", func(c *Ctx) error {
		if err := insertAll(c, "Ticket", Doc{"code": "T2"}); err != nil {
			return err
		}
		if err := insertAll(c, "Message", Doc{"code": "M1", "ticket": "T1"}); err != nil {
			return err
		}
		if err := insertAll(c, "Log", Doc{"code": "L1", "ticket": "T1"}); err != nil {
			return err
		}
		if err := c.Merge("Ticket", "T1", "T2"); err != nil {
			return err
		}
		for doctype, id := range map[string]string{"Message": "M1", "Log": "L1"} {
			d, err := c.GetDoc(doctype, id)
			if err != nil {
				return err
			}
			if d.Str("ticket") != "T2" {
				t.Errorf("%s on %q", doctype, d.Str("ticket"))
			}
		}
		return nil
	})
}

func TestPreviewDelete(t *testing.T) {
	e := setupOnDelete(t)
	runAs(t, e, "Admin", func(c *Ctx) error {
		if err := insertAll(c, "Message", Doc{"code": "M1", "ticket": "T1"}, Doc{"code": "M2", "ticket": "T1"}); err != nil {
			return err
		}
		if err := insertAll(c, "Reaction", Doc{"code": "R1", "message": "M1"}); err != nil {
			return err
		}
		if err := insertAll(c, "Log", Doc{"code": "L1", "ticket": "T1", "ref_type": "Ticket", "ref_id": "T1"}); err != nil {
			return err
		}
		if err := insertAll(c, "Ticket", Doc{"code": "T9"}); err != nil {
			return err
		}
		if err := insertAll(c, "Message", Doc{"code": "M9", "ticket": "T9", "reply_to": "M1"}); err != nil {
			return err
		}
		if err := insertAll(c, "Invoice", Doc{"code": "I1", "lines": []any{map[string]any{"held": "T1"}, map[string]any{"held": "T1"}}}); err != nil {
			return err
		}
		for i := range 7 {
			if err := insertAll(c, "Order", Doc{"code": fmt.Sprintf("O%d", i), "ticket": "T1"}); err != nil {
				return err
			}
		}
		return nil
	})
	counts := func(ms []MergeCount) (out []string) {
		for _, m := range ms {
			out = append(out, fmt.Sprintf("%s.%s:%d", m.Doctype, m.Fieldname, m.Count))
		}
		return out
	}
	runAs(t, e, onDeleteUser, func(c *Ctx) error {
		p, err := c.PreviewDelete("Ticket", "T1")
		if err != nil {
			return err
		}
		if got := counts(p.Deletes); !slices.Equal(got, []string{"Message.:2", "Reaction.:1"}) {
			t.Errorf("deletes = %v", got)
		}
		if got := counts(p.Clears); !slices.Equal(got, []string{"Log.ref_id:1", "Log.ticket:1"}) {
			t.Errorf("clears = %v", got)
		}
		var blockers []string
		for _, b := range p.Blockers {
			blockers = append(blockers, fmt.Sprintf("%s.%s:%d%v", b.Doctype, b.Fieldname, b.Count, b.IDs))
		}
		// the user may not read a Message: counted, not named
		if want := []string{"Message.reply_to:1[]", "Invoice.held:1[I1]", "Order.ticket:7[O0 O1 O2 O3 O4]"}; !slices.Equal(blockers, want) {
			t.Errorf("blockers = %v", blockers)
		}
		wantGone(t, c, false, "Message", "M1", "M2")
		wantGone(t, c, true, "Trail", "trash:Message:M1:Ticket:T1")
		// it asks for what the delete asks for
		_, err = c.PreviewDelete("Message", "M1")
		wantStatus(t, err, 403)
		return nil
	})
}

// A shared document is cited from every tenant: the links are emptied in all
// of them, and a tenant's own document is never deleted from the platform.
func TestOnDeleteTenancy(t *testing.T) {
	perm := `permissions: [{ role: "Gestor", read: true, write: true, create: true, delete: true }]`
	files := map[string]string{
		"doctypes/moeda/moeda.doctype.ts": `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Moeda", shared: true, idGeneration: { field: "code" }, ` + perm + `,
  fields: [{ fieldname: "code", fieldtype: "Data", label: "Code", reqd: true }] });`,
		"doctypes/preco/preco.doctype.ts": `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Preco", idGeneration: { field: "code" }, trackChanges: true, ` + perm + `,
  fields: [{ fieldname: "code", fieldtype: "Data", label: "Code", reqd: true },
    { fieldname: "moeda", fieldtype: "Link", label: "Moeda", options: "Moeda", onDelete: "setNull" },
    { fieldname: "pessoa", fieldtype: "Link", label: "Pessoa", options: "Pessoa", onDelete: "cascade" }] });`,
		"doctypes/cotacao/cotacao.doctype.ts": `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Cotacao", idGeneration: { field: "code" }, ` + perm + `,
  fields: [{ fieldname: "code", fieldtype: "Data", label: "Code", reqd: true },
    { fieldname: "moeda", fieldtype: "Link", label: "Moeda", options: "Moeda", onDelete: "cascade" }] });`,
	}
	e := migratedEngine(t, Config{Apps: []js.App{{Name: "demo", Dir: testApp(t, tenancyFiles, files)}}, Test: true, Tenancy: true})
	seedTenants(t, e)
	runAs(t, e, "Admin", func(c *Ctx) error {
		if err := insertAll(c, "Moeda", Doc{"code": "BRL"}, Doc{"code": "USD"}); err != nil {
			return err
		}
		return insertAll(c, "Cotacao", Doc{"code": "Q", "moeda": "BRL"})
	})
	// the same ids in both tenants
	for _, tenant := range []string{tenantA, tenantB} {
		inTenant(t, e, tenant, func(c *Ctx) error {
			return insertAll(c, "Preco", Doc{"code": "P", "moeda": "BRL", "pessoa": "Comum"})
		})
	}
	inTenant(t, e, tenantB, func(c *Ctx) error { return insertAll(c, "Cotacao", Doc{"code": "Q", "moeda": "USD"}) })

	runAs(t, e, "Admin", func(c *Ctx) error {
		if err := c.Delete("Moeda", "USD", false, false); err == nil || cerr.From(err).Type != "LinkExistsError" {
			t.Errorf("a tenant's document went from the platform: %v", err)
		}
		p, err := c.PreviewDelete("Moeda", "USD")
		if err != nil {
			return err
		}
		if len(p.Refusals) != 1 || len(p.Deletes) != 0 {
			t.Errorf("preview = %+v", p)
		}
		if err := c.Delete("Moeda", "BRL", false, false); err != nil {
			return err
		}
		wantGone(t, c, true, "Cotacao", "Q")
		return nil
	})
	inTenant(t, e, tenantB, func(c *Ctx) error { wantGone(t, c, false, "Cotacao", "Q"); return nil })
	for _, tenant := range []string{tenantA, tenantB} {
		inTenant(t, e, tenant, func(c *Ctx) error {
			p, err := c.GetDoc("Preco", "P")
			if err != nil {
				return err
			}
			if p.Str("moeda") != "" {
				t.Errorf("%s still on %q", tenant, p.Str("moeda"))
			}
			if n := mergeCount(t, c, `SELECT count(*) FROM tab_version WHERE ref_doctype = 'Preco' AND NOT coalesce(deleted, false)`); n != 1 {
				t.Errorf("%s has %d Versions", tenant, n)
			}
			return nil
		})
	}
	// inside a tenant, a delete takes along that tenant's documents only
	inTenant(t, e, tenantA, func(c *Ctx) error { return c.Delete("Pessoa", "Comum", false, false) })
	inTenant(t, e, tenantA, func(c *Ctx) error { wantGone(t, c, true, "Preco", "P"); return nil })
	inTenant(t, e, tenantB, func(c *Ctx) error { wantGone(t, c, false, "Preco", "P"); return nil })

	// a shared row's Dynamic Link does not say whose document it means
	files["doctypes/rastro/rastro.doctype.ts"] = `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Rastro", shared: true, ` + perm + `,
  fields: [{ fieldname: "ref_type", fieldtype: "Data", label: "Type" },
    { fieldname: "ref_id", fieldtype: "Dynamic Link", label: "Ref", options: "ref_type", onDelete: "setNull" }] });`
	x, err := New(context.Background(), Config{DSN: e.Cfg.DSN, Apps: []js.App{{Name: "demo", Dir: testApp(t, tenancyFiles, files)}}, Test: true, Tenancy: true})
	if err == nil {
		x.DB.Close()
		err = errors.New("accepted")
	}
	if !strings.Contains(err.Error(), "which tenant's document") {
		t.Errorf("shared Dynamic Link: %v", err)
	}
}
