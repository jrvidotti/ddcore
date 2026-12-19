package engine

import (
	"context"
	"maps"
	"strings"
	"testing"

	"github.com/jrvidotti/ddcore/internal/js"
	"github.com/jrvidotti/ddcore/internal/meta"
)

// #191: a typo in a rule used to save a rule that restricts nothing.

// badRules are the rules every write path refuses, over setupMerge's fixture.
var badRules = []struct {
	name   string
	values Doc
}{
	{"the title or a typo in place of the id", Doc{"allow": "Unidade", "for_value": "Unidade A"}},
	{"a typo in allow", Doc{"allow": "Unidad", "for_value": "A"}},
	{"allow in another case", Doc{"allow": "unidade", "for_value": "A"}},
	{"a typo in applicable_for", Doc{"allow": "Unidade", "for_value": "A", "applicable_for": "Funcionari"}},
	{"an applicable_for that allow does not bind", Doc{"allow": "Unidade", "for_value": "A", "applicable_for": "Role"}},
	{"a duplicate", Doc{"allow": "Unidade", "for_value": "B"}},
	{"a duplicate whose applicable_for is empty text", Doc{"allow": "Unidade", "for_value": "B", "applicable_for": ""}},
	{"a duplicate with applicable_for", Doc{"allow": "Unidade", "for_value": "B", "applicable_for": "Loja"}},
}

func setupRules(t *testing.T) *Engine {
	t.Helper()
	e := setupMerge(t)
	runAs(t, e, "Admin", func(c *Ctx) error {
		for _, r := range []Doc{
			{"user": mergeOther, "allow": "Unidade", "for_value": "B"},
			{"user": mergeOther, "allow": "Unidade", "for_value": "B", "applicable_for": "Loja"},
		} {
			if err := insertDoc(c, "User Permission", r); err != nil {
				return err
			}
		}
		return nil
	})
	return e
}

func TestUserPermissionRefusesARuleThatDoesNotWork(t *testing.T) {
	e := setupRules(t)
	for _, bad := range badRules {
		t.Run(bad.name, func(t *testing.T) {
			values := maps.Clone(bad.values)
			values["user"] = mergeOther
			err := e.Run(context.Background(), "Admin", func(c *Ctx) error { return insertDoc(c, "User Permission", values) })
			if err == nil {
				t.Fatal("insert accepted it")
			}
			err = e.Run(context.Background(), "Admin", func(c *Ctx) error {
				doc := maps.Clone(values)
				doc["doctype"], doc["id"] = "User Permission", "imported"
				_, err := c.ImportDoc(doc, ImportOpts{})
				return err
			})
			if err == nil {
				t.Fatal("import accepted it")
			}
			err = e.Run(context.Background(), "Admin", func(c *Ctx) error {
				saved, err := c.Insert(Doc{"doctype": "User Permission", "user": mergeOther, "allow": "Unidade", "for_value": "A"}, SaveOpts{})
				if err != nil {
					t.Fatal(err)
				}
				_, err = c.DBSet("User Permission", saved.ID(), bad.values, true)
				return err
			})
			if err == nil {
				t.Fatal("dbSet accepted it")
			}
		})
	}
}

// ignoreLinks lets a missing document through, never a DocType that does not
// exist: that rule would restrict nothing.
func TestUserPermissionIgnoreLinksStillChecksTheDocType(t *testing.T) {
	e := setupRules(t)
	err := e.Run(context.Background(), "Admin", func(c *Ctx) error {
		_, err := c.Insert(Doc{"doctype": "User Permission", "user": mergeOther, "allow": "Unidad", "for_value": "A"}, SaveOpts{IgnoreLinks: true})
		return err
	})
	wantStatus(t, err, 417)
}

func TestUserPermissionAcceptsWhatAllowBinds(t *testing.T) {
	e := setupRules(t)
	runAs(t, e, "Admin", func(c *Ctx) error {
		for _, applicable := range []string{
			"",            // every DocType
			"Unidade",     // allow itself
			"Funcionario", // a Link
			"Pagamento",   // a Link in a child table
			"Anexo",       // a Dynamic Link
		} {
			if err := insertDoc(c, "User Permission", Doc{"user": mergeUser, "allow": "Unidade", "for_value": "A", "applicable_for": applicable}); err != nil {
				t.Errorf("applicable_for %q: %v", applicable, err)
			}
		}
		// a rule saved again is not its own duplicate
		id, err := c.ExistsWhere("User Permission", map[string]any{"user": mergeUser, "applicable_for": "Anexo"})
		if err != nil {
			return err
		}
		doc, err := c.GetDoc("User Permission", id)
		if err != nil {
			return err
		}
		doc["is_default"] = true
		_, err = c.Save(doc, SaveOpts{})
		return err
	})
}

// An import may load a rule before the document it names: the finalize pass
// checks the link, and the DocTypes are checked at once.
func TestUserPermissionImportDefersTheDocument(t *testing.T) {
	e := setupRules(t)
	deferred := ImportOpts{Deferred: func(_, field string) bool { return field == "for_value" }}
	load := func(values Doc) error {
		return e.Run(context.Background(), "Admin", func(c *Ctx) error {
			values["doctype"], values["user"] = "User Permission", mergeOther
			_, err := c.ImportDoc(values, deferred)
			return err
		})
	}
	if err := load(Doc{"id": "R1", "allow": "Unidade", "for_value": "Later"}); err != nil {
		t.Fatal(err)
	}
	if err := load(Doc{"id": "R2", "allow": "Unidad", "for_value": "Later"}); err == nil {
		t.Fatal("an unknown DocType was loaded")
	}
}

// Dropping the rule along with the document would leave the user unrestricted
// when it was the last one, so the delete is refused.
func TestDeletingAnAllowedDocumentIsRefused(t *testing.T) {
	e := setupRules(t)
	err := e.Run(context.Background(), "Admin", func(c *Ctx) error { return c.Delete("Unidade", "B", false, false) })
	if err == nil || !strings.Contains(err.Error(), "User Permission") {
		t.Fatalf("delete of an allowed document: %v", err)
	}
	runAs(t, e, "Admin", func(c *Ctx) error { return c.Delete("Unidade", "A", false, false) })
}

func TestMergeKeepsOneRuleAndDropsTheCache(t *testing.T) {
	e := setupRules(t)
	runAs(t, e, "Admin", func(c *Ctx) error {
		return insertDoc(c, "User Permission", Doc{"user": mergeOther, "allow": "Unidade", "for_value": "A"})
	})
	values := func() (out []string) {
		runAs(t, e, mergeOther, func(c *Ctx) error {
			perms, err := c.UserPermissions()
			for _, p := range perms {
				out = append(out, p.ForValue+"/"+p.ApplicableFor)
			}
			return err
		})
		return out
	}
	if got := values(); len(got) != 3 {
		t.Fatalf("before: %v", got)
	}
	runAs(t, e, "Admin", func(c *Ctx) error {
		p, err := c.PreviewMerge("Unidade", "A", "B")
		if err != nil {
			return err
		}
		for _, l := range p.Links {
			if l.Doctype == "User Permission" {
				t.Errorf("the preview counts the rules among the links too: %+v", l)
			}
		}
		return c.Merge("Unidade", "A", "B")
	})
	if got := values(); strings.Join(got, " ") != "B/ B/Loja" && strings.Join(got, " ") != "B/Loja B/" {
		t.Fatalf("after: %v", got)
	}
	runAs(t, e, "Admin", func(c *Ctx) error { _, err := c.Rename("Unidade", "B", "C"); return err })
	for _, v := range values() {
		if !strings.HasPrefix(v, "C/") {
			t.Fatalf("after the rename: %v", v)
		}
	}
}

// A shared document is merged for every tenant at once, and each tenant's
// rules are its own: one tenant's must not stand in for another's.
func TestMergeOfASharedDocumentKeepsEachTenantsRules(t *testing.T) {
	files := maps.Clone(tenancyFiles)
	files["doctypes/pais/pais.doctype.ts"] = strings.Replace(files["doctypes/pais/pais.doctype.ts"], "shared: true,", "shared: true, allowRename: true,", 1)
	e := migratedEngine(t, Config{Apps: []js.App{{Name: "demo", Dir: testApp(t, files)}}, Test: true, Tenancy: true})
	seedTenants(t, e)
	joinBeta(t, e, "Gestor") // userA works in both tenants
	runAs(t, e, "Admin", func(c *Ctx) error {
		for _, s := range []string{"BR", "BRA"} {
			if err := insertDoc(c, "Pais", Doc{"sigla": s}); err != nil {
				return err
			}
		}
		return nil
	})
	rule := func(tenant, value string) {
		inTenant(t, e, tenant, func(c *Ctx) error {
			return insertDoc(c, "User Permission", Doc{"user": userA, "allow": "Pais", "for_value": value})
		})
	}
	rule(tenantA, "BR")
	rule(tenantB, "BRA")
	scopes := func(tenant string) (out []string) {
		if err := e.Run(WithTenant(context.Background(), tenant), userA, func(c *Ctx) error {
			perms, err := c.UserPermissions()
			for _, p := range perms {
				out = append(out, p.ForValue)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := scopes(tenantA); len(got) != 1 || got[0] != "BR" {
		t.Fatalf("alfa before: %v", got)
	}
	runAs(t, e, "Admin", func(c *Ctx) error { return c.Merge("Pais", "BR", "BRA") })
	for _, tenant := range []string{tenantA, tenantB} {
		if got := scopes(tenant); len(got) != 1 || got[0] != "BRA" {
			t.Errorf("%s after the merge: %v, want [BRA]", tenant, got)
		}
	}
	// a tenant's rule keeps a shared document from being deleted by the platform
	if err := e.Run(context.Background(), "Admin", func(c *Ctx) error { return c.Delete("Pais", "BRA", false, false) }); err == nil {
		t.Error("the platform deleted a document a tenant's rule allows")
	}
}

func TestRenamingADocTypeCarriesTheRules(t *testing.T) {
	e := setupMerge(t)
	runAs(t, e, "Admin", func(c *Ctx) error {
		return insertDoc(c, "User Permission", Doc{"user": mergeOther, "allow": "Unidade", "for_value": "A", "applicable_for": "Unidade"})
	})
	reg := e.Current().Meta
	u, _ := reg.Get("Unidade")
	u.Name, u.RenamedFrom = "Filial", meta.Names{"Unidade"}
	delete(reg.DocTypes, "Unidade")
	reg.DocTypes["Filial"] = u
	for _, d := range reg.DocTypes {
		for _, f := range d.Fields {
			if f.Fieldtype == "Link" && f.OptionsString() == "Unidade" {
				f.Options = "Filial"
			}
		}
	}
	migrar(t, e, true, "rename doctype")
	if n := len(sqlRows(t, e, `SELECT 1 FROM tab_user_permission WHERE allow = 'Filial' AND applicable_for = 'Filial'`)); n != 1 {
		t.Fatalf("the rule still names the old DocType: %v", sqlRows(t, e, `SELECT allow, applicable_for FROM tab_user_permission`))
	}
}

func TestBrokenUserPermissions(t *testing.T) {
	e := setupRules(t)
	ctx := context.Background()
	if got, err := e.BrokenUserPermissions(ctx); err != nil || len(got) != 0 {
		t.Fatalf("good rules reported: %+v %v", got, err)
	}
	for id, r := range map[string][3]any{
		"bad-allow":      {"Unidad", "A", nil},
		"bad-value":      {"Unidade", "Gone", nil},
		"bad-applicable": {"Unidade", "A", "Funcionari"},
		"unbound":        {"Unidade", "A", "Role"},
	} {
		if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO tab_user_permission (id, owner, creation, modified, modified_by, docstatus, "user", allow, for_value, applicable_for)
			VALUES ($1, 'Admin', now(), now(), 'Admin', 0, $2, $3, $4, $5)`, id, mergeOther, r[0], r[1], r[2]); err != nil {
			t.Fatal(err)
		}
	}
	got, err := e.BrokenUserPermissions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]string{}
	for _, b := range got {
		if b.User != mergeOther {
			t.Errorf("user = %q", b.User)
		}
		found[b.ID] = b.Problem
	}
	for id, part := range map[string]string{"bad-allow": "Unidad", "bad-value": "Gone", "bad-applicable": "Funcionari", "unbound": "Role"} {
		if !strings.Contains(found[id], part) {
			t.Errorf("%s: %q, want it to name %s", id, found[id], part)
		}
	}
	if len(got) != 4 {
		t.Errorf("reported %+v", got)
	}
}

// Each tenant's rule is judged by that tenant's documents, and a rule over
// User may name an operator who entered it.
func TestBrokenUserPermissionsPerTenant(t *testing.T) {
	e := setupTenancy(t)
	for _, tenant := range []string{tenantA, tenantB} {
		inTenant(t, e, tenant, func(c *Ctx) error {
			if tenant == tenantA {
				if err := insertDoc(c, "Pessoa", Doc{"nome": "So Alfa"}); err != nil {
					return err
				}
			}
			return nil
		})
	}
	inTenant(t, e, tenantA, func(c *Ctx) error {
		if err := insertDoc(c, "User Permission", Doc{"user": userA, "allow": "User", "for_value": "Admin"}); err != nil {
			return err
		}
		return insertDoc(c, "User Permission", Doc{"user": userA, "allow": "Pessoa", "for_value": "So Alfa"})
	})
	if got, err := e.BrokenUserPermissions(context.Background()); err != nil || len(got) != 0 {
		t.Fatalf("good rules reported: %+v %v", got, err)
	}
	inTenant(t, e, tenantB, func(c *Ctx) error {
		_, err := c.Insert(Doc{"doctype": "User Permission", "user": userB, "allow": "Pessoa", "for_value": "So Alfa"}, SaveOpts{IgnoreLinks: true})
		return err
	})
	got, err := e.BrokenUserPermissions(context.Background())
	if err != nil || len(got) != 1 || got[0].Tenant != tenantB || got[0].User != userB {
		t.Fatalf("beta's rule names alfa's document: %+v %v", got, err)
	}
}

// A Data with options "DocType" is a DocType picker for any app: a save and a
// bulk write refuse a name that is not one.
func TestDocTypePickerField(t *testing.T) {
	e := setupWith(t, map[string]string{"doctypes/regra/regra.doctype.ts": `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Regra", idGeneration: { field: "nome" },
  fields: [
    { fieldname: "nome", fieldtype: "Data", label: "Nome", reqd: true },
    { fieldname: "alvo", fieldtype: "Data", label: "Alvo", options: "DocType", emptyLabel: "Todos" },
  ] });`})
	runAs(t, e, "Admin", func(c *Ctx) error {
		if err := insertDoc(c, "Regra", Doc{"nome": "vazia"}); err != nil {
			return err
		}
		if err := insertDoc(c, "Regra", Doc{"nome": "boa", "alvo": "Pessoa"}); err != nil {
			return err
		}
		wantStatus(t, insertDoc(c, "Regra", Doc{"nome": "ruim", "alvo": "Pesoa"}), 417)
		_, err := c.InsertMany("Regra", []Doc{{"nome": "b1", "alvo": "Pessoa"}, {"nome": "b2", "alvo": "Pesoa"}}, BulkOpts{})
		wantStatus(t, err, 417)
		return nil
	})
}
