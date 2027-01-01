package engine

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jrvidotti/ddcore/internal/cerr"
	"github.com/jrvidotti/ddcore/internal/db"
	"github.com/jrvidotti/ddcore/internal/js"
	"github.com/jrvidotti/ddcore/internal/testdb"
)

// testDSN comes from DDCORE_TEST_DSN, with this process's id added to the
// database name (see testdb); that database is dropped and recreated by
// setup, so point it at a throwaway cluster.
var testDSN = testdb.BaseDSN()

func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }

// migratedEngine is an engine on a fresh database already migrated for cfg's
// apps: a copy of a template migrated once per process (see testdb), so a
// test pays for CREATE DATABASE, not for the whole migrate. cfg.DSN defaults
// to testDSN. The template's migrate is also where idempotency is checked.
func migratedEngine(t *testing.T, cfg Config) *Engine {
	t.Helper()
	ctx := context.Background()
	if cfg.DSN == "" {
		cfg.DSN = testDSN
	}
	var dirs []string
	for _, a := range cfg.Apps {
		dirs = append(dirs, a.Dir)
	}
	prec := -1
	if cfg.CurrencyPrecision != nil {
		prec = *cfg.CurrencyPrecision
	}
	key := testdb.Key(dirs, fmt.Sprint(cfg.Tenancy, cfg.Test, cfg.Dev, cfg.Lang, cfg.Currency, prec, cfg.Rounding, cfg.Timezone))
	err := testdb.Fresh(ctx, cfg.DSN, key, func(dsn string) error {
		tc := cfg
		tc.DSN = dsn
		e, err := New(ctx, tc)
		if err != nil {
			return err
		}
		defer e.DB.Close()
		if _, err := e.Migrate(ctx, false); err != nil {
			return err
		}
		if plan, _ := e.Plan(ctx, false); len(plan) != 0 {
			return fmt.Errorf("migrate is not idempotent: %v", plan)
		}
		return nil
	})
	if errors.Is(err, testdb.ErrUnavailable) && os.Getenv("DDCORE_TEST_DSN") == "" {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	e, err := New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.DB.Close() })
	return e
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

// adminDSNFor swaps the database of a DSN for "postgres" (to create/drop the test db)
// and returns the test database name.
func adminDSNFor(dsn string) (adminDSN, dbName string) {
	u, err := url.Parse(dsn)
	if err != nil {
		return "", ""
	}
	dbName = strings.TrimPrefix(u.Path, "/")
	u.Path = "/postgres"
	return u.String(), dbName
}

func testApp(t *testing.T, extra ...map[string]string) string {
	dir := t.TempDir()
	w := func(rel, src string) {
		os.MkdirAll(filepath.Join(dir, filepath.Dir(rel)), 0o755)
		os.WriteFile(filepath.Join(dir, rel), []byte(src), 0o644)
	}

	w("ddcore.app.ts", `import { defineApp } from "@ddcore/sdk";
export default defineApp({ name: "demo", title: "Demo", roles: ["Gestor"], docEvents: { "*": { validate(doc) { doc.flags.seen = true } } } });`)
	w("doctypes/pessoa/pessoa.doctype.ts", `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Pessoa", idGeneration: { field: "nome" }, allowRename: true, trackChanges: true, searchFields: ["cpf"],
  fields: [
    { fieldname: "nome", fieldtype: "Data", label: "Nome", reqd: true },
    { fieldname: "cpf", fieldtype: "Data", label: "CPF", unique: true },
    { fieldname: "email", fieldtype: "Email", label: "E-mail" },
    { fieldname: "tipo", fieldtype: "Select", label: "Tipo", options: ["PF", "PJ"], default: "PF" },
    { fieldname: "limite", fieldtype: "Currency", label: "Limite" },
    { fieldname: "codigo", fieldtype: "Data", label: "Código", readOnlyDependsOn: "doc.tipo == 'PJ'" },
    { fieldname: "segredo", fieldtype: "Password", label: "Segredo" },
  ],
  permissions: [{ role: "Gestor", read: true, write: true, create: true, delete: true }, { role: "All", read: true, ifOwner: true }] });`)
	w("doctypes/item/item.doctype.ts", `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Item Pedido", isChild: true, fields: [
  { fieldname: "descricao", fieldtype: "Data", label: "Descrição", reqd: true },
  { fieldname: "qtd", fieldtype: "Int", label: "Qtd", default: 1 },
  { fieldname: "valor", fieldtype: "Currency", label: "Valor" } ] });`)
	w("doctypes/pedido/pedido.doctype.ts", `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Pedido", idGeneration: { series: "PED-.YYYY.-.####" }, submittable: true, trackChanges: true,
  fields: [
    { fieldname: "cliente", fieldtype: "Link", label: "Cliente", options: "Pessoa", reqd: true },
    { fieldname: "cliente_tipo", fieldtype: "Data", label: "Tipo do cliente", fetchFrom: "cliente.tipo", readOnly: true },
    { fieldname: "obs", fieldtype: "Small Text", label: "Obs", allowOnSubmit: true },
    { fieldname: "desconto", fieldtype: "Currency", label: "Desconto", mandatoryDependsOn: "doc.total > 1000" },
    { fieldname: "total", fieldtype: "Currency", label: "Total", readOnly: true },
    { fieldname: "itens", fieldtype: "Table", label: "Itens", options: "Item Pedido" },
    { fieldname: "amended_from", fieldtype: "Link", label: "Emenda de", options: "Pedido", readOnly: true },
  ],
  permissions: [{ role: "Gestor", read: true, write: true, create: true, delete: true, submit: true, cancel: true, amend: true }] });`)
	w("doctypes/pedido/pedido.controller.ts", `import { defineController, _ } from "@ddcore/sdk";
export default defineController("Pedido", {
  validate(doc) {
    doc.total = (doc.itens || []).reduce((s, i) => s + ddcore.utils.flt(i.qtd) * ddcore.utils.flt(i.valor), 0);
    if (doc.total < 0) ddcore.throw(_("Total negativo"), { title: "Pedido" });
    if (doc.obs === "bagunca") doc.desconto = ddcore.utils.flt(doc.desconto) + 1;
  },
  onSubmit(doc) { ddcore.db.setValue("Pessoa", doc.cliente, "limite", doc.total); },
  methods: {
    resumo(doc, args) { return { itens: doc.itens.length, total: doc.total, x: args.x }; },
    tocar(doc) { doc.dbSet("obs", "tocado"); doc.save(); return { obs: doc.obs }; },
  },
});`)
	w("services/loop.ts", `export function travar() { let n = 0; while (true) { n++ } }
export function ok(args: any) { return { ok: true, x: args.x } }`)
	w("doctypes/pedido/pedido.test.ts", `import "@ddcore/sdk/test";
describe("Pedido", () => {
  it("soma os itens", () => {
    ddcore.newDoc("Pessoa", { nome: "Teste", tipo: "PF" }).insert();
    const p = ddcore.newDoc("Pedido", { cliente: "Teste" });
    p.append("itens", { descricao: "a", qtd: 2, valor: 10 });
    p.insert();
    expect(p.total).toBe(20);
    expect(p.id).toMatch(/^PED-/);
  });
  it("fails without customer", () => { expect(() => ddcore.newDoc("Pedido").insert()).toThrow("required fields"); });
});`)
	// Last, so a test can override a file of the base app as well as add one —
	// a patches/ directory, most of the time.
	for _, files := range extra {
		for rel, src := range files {
			w(rel, src)
		}
	}
	return dir
}

func setup(t *testing.T) *Engine { return setupWith(t, nil) }

// setupWith is setup with extra files planted in the test app — how the patch
// tests get a patches/ directory without every other test paying for one.
func setupWith(t *testing.T, extra map[string]string) *Engine {
	// The test site is Brazilian on purpose, so translation and currency
	// formatting are exercised away from the English/USD default.
	return migratedEngine(t, Config{Apps: []js.App{{Name: "demo", Dir: testApp(t, extra)}}, Test: true,
		Lang: "pt-BR", Currency: "BRL"})
}

func TestLifecycle(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	err := e.Run(ctx, "Admin", func(c *Ctx) error {
		// user + roles
		u, _ := c.NewDoc("User", Doc{"email": "ana@x.com", "full_name": "Ana", "new_password": "segredo123"})
		u["roles"] = []any{map[string]any{"role": "Gestor"}}
		u, err := c.Insert(u, SaveOpts{})
		if err != nil {
			return fmt.Errorf("line 109: %w", err)
		}
		if h, _ := c.personHash("ana@x.com"); !CheckPassword(h, "segredo123") || u.Str("new_password") != "" {
			t.Fatalf("password was not hashed: %v", u)
		}
		invalidUser, _ := c.NewDoc("User", Doc{"email": "invalid", "full_name": "Invalid"})
		if _, err := c.Insert(invalidUser, SaveOpts{}); err == nil || cerr.From(err).Title != "Invalid email" {
			t.Fatalf("expected centralized email validation on User, got %v", err)
		}
		p, _ := c.NewDoc("Pessoa", Doc{"nome": "Ana", "cpf": "123", "tipo": "PJ", "email": "  ana+teste@example.com  "})
		p, err = c.Insert(p, SaveOpts{})
		if err != nil {
			return fmt.Errorf("line 116: %w", err)
		}
		if p.Str("email") != "ana+teste@example.com" {
			t.Fatalf("email was not normalized: %q", p.Str("email"))
		}
		invalid, _ := c.NewDoc("Pessoa", Doc{"nome": "Email inválido", "email": "invalid"})
		if _, err := c.Insert(invalid, SaveOpts{}); err == nil || cerr.From(err).Type != "ValidationError" {
			t.Fatalf("expected email ValidationError on insert, got %v", err)
		}
		p["email"] = "invalid"
		if _, err := c.Save(p, SaveOpts{}); err == nil || cerr.From(err).Type != "ValidationError" {
			t.Fatalf("expected email ValidationError on update, got %v", err)
		}
		p["email"] = "ana+teste@example.com"
		p2, _ := c.NewDoc("Pessoa", Doc{"nome": "Bia", "cpf": "123"})
		if _, err := c.Insert(p2, SaveOpts{}); err == nil || cerr.From(err).Type != "DuplicateEntryError" {
			t.Fatalf("expected duplicate cpf error, got %v", err)
		}
		p3, _ := c.NewDoc("Pessoa", Doc{"nome": "Cid", "tipo": "XX"})
		if _, err := c.Insert(p3, SaveOpts{}); err == nil || !strings.Contains(err.Error(), "is not one of the options") {
			t.Fatalf("expected select error, got %v", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// as Ana (Gestor)
	var name string
	err = e.Run(ctx, "ana@x.com", func(c *Ctx) error {
		ped, _ := c.NewDoc("Pedido", Doc{"cliente": "Ana"})
		ped["itens"] = []any{map[string]any{"descricao": "Mesa", "qtd": 2, "valor": 300}, map[string]any{"descricao": "Cadeira", "qtd": 4, "valor": 100}}
		saved, err := c.Insert(ped, SaveOpts{})
		if err != nil {
			return fmt.Errorf("line 139: %w", err)
		}
		name = saved.ID()
		if !strings.HasPrefix(name, fmt.Sprintf("PED-%d-", time.Now().In(e.Location()).Year())) || saved.Str("cliente_tipo") != "PJ" || toFloat(saved["total"]) != 1000 {
			t.Fatalf("unexpected doc: %v", saved)
		}
		if len(saved.Children("itens")) != 2 || saved.Children("itens")[1].Str("descricao") != "Cadeira" {
			t.Fatalf("children: %v", saved["itens"])
		}
		// mandatoryDependsOn: total > 1000 requires discount — validated on server
		saved["itens"] = append(anyList(saved.Children("itens")), map[string]any{"descricao": "Extra", "qtd": 1, "valor": 1})
		if _, err := c.Save(saved, SaveOpts{}); err == nil || cerr.From(err).Type != "MandatoryError" {
			t.Fatalf("expected MandatoryError for discount, got %v", err)
		}
		saved, _ = c.GetDoc("Pedido", name)
		saved["itens"] = append(anyList(saved.Children("itens")), map[string]any{"descricao": "Extra", "qtd": 1, "valor": 1})
		saved["desconto"] = 5
		saved, err = c.Save(saved, SaveOpts{})
		if err != nil {
			return fmt.Errorf("line 157: %w", err)
		}
		// version saved
		n, _ := c.Count("Version", map[string]any{"ref_doctype": "Pedido", "doc_id": name})
		if n != 1 {
			t.Fatalf("expected 1 version, got %d", n)
		}
		// filter by child
		rows, err := c.GetList("Pedido", ListArgs{Filters: []any{[]any{"Item Pedido", "descricao", "=", "Cadeira"}}, Fields: []string{"id", "total"}})
		if err != nil || len(rows) != 1 {
			t.Fatalf("child filter: %v %v", rows, err)
		}
		// submit
		saved, err = c.Submit(saved)
		if err != nil {
			return fmt.Errorf("line 172: %w", err)
		}
		lim, _ := c.GetValue("Pessoa", "Ana", "limite")
		if toFloat(lim) != 1001 {
			t.Fatalf("onSubmit did not run: %v", lim)
		}
		saved["desconto"] = 10
		if _, err := c.Save(saved, SaveOpts{}); err == nil || !strings.Contains(err.Error(), "cannot be changed after submission") {
			t.Fatalf("expected allowOnSubmit block, got %v", err)
		}
		saved, _ = c.GetDoc("Pedido", name)
		saved["obs"] = "ok"
		if _, err := c.Save(saved, SaveOpts{}); err != nil {
			t.Fatalf("obs has allowOnSubmit: %v", err)
		}
		// method
		rt, _ := c.RT()
		res, err := rt.RunMethod("Pedido", "resumo", saved.JSON(), []byte(`{"x":1}`))
		if err != nil || string(res.Result) != `{"itens":3,"total":1001,"x":1}` {
			t.Fatalf("method: %v %s", err, res.Result)
		}
		// delete blocked by link
		if err := c.Delete("Pessoa", "Ana", false, false); err == nil || cerr.From(err).Type != "LinkExistsError" {
			t.Fatalf("expected LinkExistsError, got %v", err)
		}
		// rename propagates
		if _, err := c.Rename("Pessoa", "Ana", "Ana Maria"); err != nil {
			return fmt.Errorf("line 199: %w", err)
		}
		v, _ := c.GetValue("Pedido", name, "cliente")
		if v != "Ana Maria" {
			t.Fatalf("rename did not propagate: %v", v)
		}
		// cancel + amend
		saved, _ = c.GetDoc("Pedido", name)
		if _, err := c.Cancel(saved); err != nil {
			return fmt.Errorf("line 208: %w", err)
		}
		am, err := c.Amend("Pedido", name)
		if err != nil {
			return fmt.Errorf("line 212: %w", err)
		}
		am, err = c.Insert(am, SaveOpts{})
		if err != nil {
			return fmt.Errorf("line 217: %w", err)
		}
		if am.ID() != name+"-1" || am.Str("amended_from") != name || len(am.Children("itens")) != 3 {
			t.Fatalf("amend: %v", am)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// permissions: user without role does not read Pedido
	err = e.Run(ctx, "Admin", func(c *Ctx) error {
		u, _ := c.NewDoc("User", Doc{"email": "ze@x.com", "full_name": "Zé"})
		_, err := c.Insert(u, SaveOpts{})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	err = e.Run(ctx, "ze@x.com", func(c *Ctx) error {
		if _, err := c.GetDoc("Pedido", name); err == nil || cerr.From(err).Type != "PermissionError" {
			t.Fatalf("expected PermissionError, got %v", err)
		}
		rows, err := c.GetList("Pessoa", ListArgs{})
		if err != nil || len(rows) != 0 {
			t.Fatalf("ifOwner should hide everything: %v %v", rows, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// test runner in savepoints
	err = e.Run(ctx, "Admin", func(c *Ctx) error {
		rt, _ := c.RT()
		res, err := rt.RunTests("", "")
		if err != nil {
			return fmt.Errorf("line 253: %w", err)
		}
		for _, r := range res {
			if !r.OK {
				t.Errorf("%s: %s", r.Name, r.Error)
			}
		}
		if len(res) != 2 {
			t.Fatalf("expected 2 tests, got %d", len(res))
		}
		n, _ := c.Count("Pessoa", map[string]any{"nome": "Teste"})
		if n != 0 {
			t.Fatalf("test was not rolled back: %d", n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func anyList(rows []Doc) []any {
	out := make([]any, len(rows))
	for i, r := range rows {
		out[i] = map[string]any(r)
	}
	return out
}

// linkSubtitle columns come back from a Link search for display, and a search
// does not match on them.
func TestLinkSearchSubtitleColumns(t *testing.T) {
	e := setup(t)
	e.Current().Meta.DocTypes["Pessoa"].LinkSubtitle = []string{"email"}
	err := e.Run(context.Background(), "Admin", func(c *Ctx) error {
		p, _ := c.NewDoc("Pessoa", Doc{"nome": "Bia", "cpf": "111.222.333-44", "email": "bia@x.com"})
		if _, err := c.Insert(p, SaveOpts{}); err != nil {
			return err
		}
		rows, err := c.LinkSearch("Pessoa", "Bia", nil, 20)
		if err != nil {
			return err
		}
		if len(rows) != 1 || rows[0]["email"] != "bia@x.com" || rows[0]["cpf"] != "111.222.333-44" {
			t.Fatalf("want the subtitle column next to the search fields, got %#v", rows)
		}
		rows, err = c.LinkSearch("Pessoa", "bia@x", nil, 20)
		if err != nil {
			return err
		}
		if len(rows) != 0 {
			t.Fatalf("a subtitle column is shown, not searched: %#v", rows)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A Link dropdown lists its options by title, not in the list's sortField;
// typed text puts the exact and prefix matches first; linkOrderBy overrides
// the title order without touching the list's.
func TestLinkSearchOrder(t *testing.T) {
	e := setup(t)
	d := e.Current().Meta.DocTypes["Pessoa"]
	d.TitleField, d.SortField, d.SortOrder = "cpf", "email", "asc"
	ids := func(rows []map[string]any) string {
		var out []string
		for _, r := range rows {
			out = append(out, fmt.Sprint(r["id"]))
		}
		return strings.Join(out, ",")
	}
	err := e.Run(context.Background(), "Admin", func(c *Ctx) error {
		for _, p := range []Doc{
			{"nome": "A", "cpf": "zeta", "email": "a@x.com"},
			{"nome": "B", "cpf": "Álfa", "email": "b@x.com"},
			{"nome": "C", "cpf": "mid", "email": "c@x.com"},
		} {
			doc, _ := c.NewDoc("Pessoa", p)
			if _, err := c.Insert(doc, SaveOpts{}); err != nil {
				return err
			}
		}
		rows, err := c.LinkSearch("Pessoa", "", nil, 20)
		if err != nil {
			return err
		}
		if got := ids(rows); got != "B,C,A" {
			t.Errorf("empty search: want title order B,C,A, got %s", got)
		}
		// "a" is A's id, and the start of B's title once accents fold
		rows, err = c.LinkSearch("Pessoa", "a", nil, 20)
		if err != nil {
			return err
		}
		if got := ids(rows); got != "A,B" {
			t.Errorf("search: want the exact id, then the prefix match, got %s", got)
		}
		d.LinkOrderBy = "email desc"
		rows, err = c.LinkSearch("Pessoa", "", nil, 20)
		if err != nil {
			return err
		}
		if got := ids(rows); got != "C,B,A" {
			t.Errorf("linkOrderBy: want C,B,A, got %s", got)
		}
		list, err := c.GetList("Pessoa", ListArgs{Filters: map[string]any{"nome": []any{"in", []any{"A", "B", "C"}}}})
		if err != nil {
			return err
		}
		if got := ids(list); got != "A,B,C" {
			t.Errorf("the list keeps sortField: want A,B,C, got %s", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Role is translateId: a Link shows the role name through the catalogue and a
// search matches the translated text, while the id stays the English key.
func TestLinkTitlesTranslateID(t *testing.T) {
	e := setup(t)
	err := e.Run(context.Background(), "Admin", func(c *Ctx) error {
		c.Lang = "pt-BR"
		titles, err := c.LinkTitles("Role", []string{"System Manager"})
		if err != nil {
			return err
		}
		if titles["System Manager"] != "Administrador do Sistema" {
			t.Fatalf("want the translated role name, got %#v", titles)
		}
		rows, err := c.LinkSearch("Role", "administrador", nil, 20)
		if err != nil {
			return err
		}
		if len(rows) != 1 || rows[0]["id"] != "System Manager" || rows[0]["_title"] != "Administrador do Sistema" {
			t.Fatalf("want System Manager found by its translation, got %#v", rows)
		}
		rows, err = c.LinkSearch("Role", "system", nil, 20)
		if err != nil {
			return err
		}
		if len(rows) != 1 || rows[0]["id"] != "System Manager" {
			t.Fatalf("the English id still matches, got %#v", rows)
		}
		// with nothing typed the roles come in the order of their translation
		rows, err = c.LinkSearch("Role", "", nil, 50)
		if err != nil {
			return err
		}
		var shown []string
		for _, r := range rows {
			shown = append(shown, db.FoldAccents(fmt.Sprint(r["_title"])))
		}
		if len(shown) < 2 || !slices.IsSorted(shown) {
			t.Fatalf("want the roles in translated-title order, got %v", shown)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
