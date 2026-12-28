package engine

import (
	"slices"
	"testing"

	"github.com/jrvidotti/ddcore/internal/js"
)

var scopeMatchFiles = map[string]string{
	"ddcore.app.ts": `import { defineApp } from "@ddcore/sdk";
export default defineApp({ name: "demo", title: "Demo", roles: ["Mover"] });`,
	"doctypes/unit/unit.doctype.ts": `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Unit", isTree: true, idGeneration: { field: "title" }, fields: [
  { fieldname: "title", fieldtype: "Data", label: "Title", reqd: true } ],
  permissions: [{ role: "Mover", read: true }] });`,
	"doctypes/firm/firm.doctype.ts": `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Firm", idGeneration: { field: "title" }, fields: [
  { fieldname: "title", fieldtype: "Data", label: "Title", reqd: true } ],
  permissions: [{ role: "Mover", read: true }] });`,
	"doctypes/move_line/move_line.doctype.ts": `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Move Line", isChild: true, scopeMatch: { Unit: "any" }, fields: [
  { fieldname: "origin", fieldtype: "Link", label: "Origin", options: "Unit" },
  { fieldname: "target", fieldtype: "Link", label: "Target", options: "Unit" } ] });`,
	"doctypes/move/move.doctype.ts": `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Move", scopeMatch: { Unit: "any" }, idGeneration: { field: "title" }, fields: [
  { fieldname: "title", fieldtype: "Data", label: "Title", reqd: true },
  { fieldname: "from_unit", fieldtype: "Link", label: "From", options: "Unit" },
  { fieldname: "to_unit", fieldtype: "Link", label: "To", options: "Unit" },
  { fieldname: "firm", fieldtype: "Link", label: "Firm", options: "Firm" },
  { fieldname: "ref_type", fieldtype: "Data", label: "Ref type" },
  { fieldname: "ref", fieldtype: "Dynamic Link", label: "Ref", options: "ref_type" },
  { fieldname: "lines", fieldtype: "Table", label: "Lines", options: "Move Line" } ],
  permissions: [{ role: "Mover", read: true, write: true, create: true, delete: true }] });`,
	"doctypes/strict_move/strict_move.doctype.ts": `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Strict Move", scopeMatch: { Unit: "all" }, idGeneration: { field: "title" }, fields: [
  { fieldname: "title", fieldtype: "Data", label: "Title", reqd: true },
  { fieldname: "from_unit", fieldtype: "Link", label: "From", options: "Unit" },
  { fieldname: "to_unit", fieldtype: "Link", label: "To", options: "Unit" } ],
  permissions: [{ role: "Mover", read: true }] });`,
	"notifications/move.notification.ts": `import { defineNotification } from "@ddcore/sdk";
export default defineNotification({ name: "demo.move", doctype: "Move", event: "on_insert",
  recipients: () => ["a@x.test", "b@x.test", "c@x.test"], desk: { title: (d) => d.id, message: () => "m" } });`,
}

// scopeMatch "any" asks for one Link to the scope in reach, not every one: a
// document between two units is reached from both and from nowhere else. A
// list and a direct read are two implementations of the rule, so every case
// checks both (#205).
func TestScopeMatchAny(t *testing.T) {
	e := migratedEngine(t, Config{Apps: []js.App{{Name: "demo", Dir: testApp(t, scopeMatchFiles)}}, Test: true})
	line := func(from, to any) map[string]any { return map[string]any{"origin": from, "target": to} }
	moves := []Doc{
		{"title": "AB", "from_unit": "A", "to_unit": "B", "firm": "F1"},
		{"title": "BA", "from_unit": "B", "to_unit": "A", "firm": "F2"},
		{"title": "A1B", "from_unit": "A1", "to_unit": "B", "firm": "F1"}, // A1 is below A
		{"title": "A-", "from_unit": "A", "firm": "F1"},                   // one side empty
		{"title": "--", "firm": "F1"},                                     // both empty
		{"title": "BC", "from_unit": "B", "to_unit": "C", "firm": "F1"},
		// a Dynamic Link keeps its own rule: it neither opens nor is excused
		{"title": "dyn-in", "from_unit": "B", "to_unit": "C", "firm": "F1", "ref_type": "Unit", "ref": "A"},
		{"title": "dyn-out", "from_unit": "A", "to_unit": "B", "firm": "F1", "ref_type": "Unit", "ref": "C"},
		// every row has to pass, each by its own scopeMatch
		{"title": "rows-ok", "from_unit": "A", "to_unit": "B", "firm": "F1", "lines": []any{line("A", "B"), line("C", "A")}},
		{"title": "rows-out", "from_unit": "A", "to_unit": "B", "firm": "F1", "lines": []any{line("A", "B"), line("C", nil)}},
	}
	runAs(t, e, "Admin", func(c *Ctx) error {
		for _, u := range []Doc{{"title": "A", "is_group": true}, {"title": "A1", "parent_unit": "A"}, {"title": "B"}, {"title": "C"}} {
			if err := insertDoc(c, "Unit", u); err != nil {
				return err
			}
		}
		for _, f := range []string{"F1", "F2"} {
			if err := insertDoc(c, "Firm", Doc{"title": f}); err != nil {
				return err
			}
		}
		for user, rules := range map[string][]Doc{
			"a@x.test":  {{"allow": "Unit", "for_value": "A"}},
			"b@x.test":  {{"allow": "Unit", "for_value": "B"}},
			"c@x.test":  {{"allow": "Unit", "for_value": "C"}},
			"af@x.test": {{"allow": "Unit", "for_value": "A"}, {"allow": "Firm", "for_value": "F1"}},
		} {
			if err := insertDoc(c, "User", Doc{"email": user, "full_name": user, "roles": []any{map[string]any{"role": "Mover"}}}); err != nil {
				return err
			}
			for _, r := range rules {
				r["user"] = user
				if err := insertDoc(c, "User Permission", r); err != nil {
					return err
				}
			}
		}
		for _, m := range moves {
			if err := insertDoc(c, "Move", m); err != nil {
				return err
			}
		}
		return insertDoc(c, "Strict Move", Doc{"title": "AB", "from_unit": "A", "to_unit": "B"})
	})

	for user, want := range map[string][]string{
		"a@x.test":  {"A-", "A1B", "AB", "BA", "rows-ok"},
		"b@x.test":  {"A1B", "AB", "BA", "BC"},
		"c@x.test":  {"BC"},
		"af@x.test": {"A-", "A1B", "AB", "rows-ok"}, // two scopes are still AND-ed
	} {
		runAs(t, e, user, func(c *Ctx) error {
			got := listNames(t, c, "Move", ListArgs{})
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("%s lists %v, want %v", user, got, want)
			}
			if n, err := c.Count("Move", nil); err != nil || int(n) != len(want) {
				t.Errorf("%s counts %d (%v), want %d", user, n, err, len(want))
			}
			for _, m := range moves {
				id := m.Str("title")
				_, err := c.GetDoc("Move", id)
				if readable := err == nil; readable != slices.Contains(want, id) {
					t.Errorf("%s reads %s = %v (%v), listed = %v", user, id, readable, err, !readable)
				}
			}
			if got := listNames(t, c, "Strict Move", ListArgs{}); len(got) != 0 {
				t.Errorf("%s lists %v under \"all\"", user, got)
			}
			return nil
		})
	}

	inbox := func(user string) (out []string) {
		runAs(t, e, user, func(c *Ctx) error {
			p, err := c.ListNotifications(50, 0, nil)
			for _, n := range p.Data {
				out = append(out, n.Title)
			}
			return err
		})
		slices.Sort(out)
		return out
	}
	if got := inbox("c@x.test"); !slices.Equal(got, []string{"BC"}) {
		t.Errorf("C is notified of %v", got)
	}
	if got := inbox("b@x.test"); !slices.Contains(got, "AB") || !slices.Contains(got, "BA") {
		t.Errorf("B is notified of %v", got)
	}

	// writing: either side may, as long as one side stays in reach
	runAs(t, e, "b@x.test", func(c *Ctx) error {
		if err := insertDoc(c, "Move", Doc{"title": "new", "from_unit": "C", "to_unit": "B"}); err != nil {
			t.Errorf("creating a move into B: %v", err)
		}
		if err := c.SetValue("Move", "AB", Doc{"from_unit": "C"}); err != nil {
			t.Errorf("changing the other side: %v", err)
		}
		return nil
	})
	for what, fn := range map[string]func(c *Ctx) error{
		"insert out of reach":   func(c *Ctx) error { return insertDoc(c, "Move", Doc{"title": "x", "from_unit": "A", "to_unit": "C"}) },
		"setValue out of reach": func(c *Ctx) error { return c.SetValue("Move", "BA", Doc{"from_unit": "C"}) },
		"save out of reach": func(c *Ctx) error {
			d, err := c.GetDoc("Move", "BA")
			if err != nil {
				t.Fatal(err)
			}
			d["from_unit"] = "C"
			_, err = c.Save(d, SaveOpts{})
			return err
		},
	} {
		wantPermissionError(t, what, e.Run(t.Context(), "b@x.test", fn))
	}
}
