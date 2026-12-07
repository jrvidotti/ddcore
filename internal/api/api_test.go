package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jrvidotti/ddcore/internal/config"
	"github.com/jrvidotti/ddcore/internal/engine"
	"github.com/jrvidotti/ddcore/internal/js"
	"github.com/jrvidotti/ddcore/internal/mcp"
	"github.com/jrvidotti/ddcore/internal/testdb"
)

// The api tests use the database named in DDCORE_TEST_DSN with the process id
// and an "_api" suffix (see testdb), so they never collide with the engine
// package tests or with another run; that database is recreated by setup.
func testDSN() string {
	base := testdb.BaseDSN()
	return testdb.WithDatabase(base, testdb.Database(base)+"_api")
}

func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }

func testApp(t *testing.T) string {
	dir := t.TempDir()
	w := func(rel, src string) {
		os.MkdirAll(filepath.Join(dir, filepath.Dir(rel)), 0o755)
		os.WriteFile(filepath.Join(dir, rel), []byte(src), 0o644)
	}
	w("ddcore.app.ts", `import { defineApp } from "@ddcore/sdk";
export default defineApp({ name: "demo", title: "Demo", roles: ["Gestor"] });`)
	w("doctypes/settings/settings.doctype.ts", `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({name: "Settings", isSingle: true, fields: [
 {fieldname:"enabled", fieldtype:"Check", label:"Enabled", default:true},
 {fieldname:"secret", fieldtype:"Password", label:"Secret"}
], permissions:[{role:"Gestor", read:true, write:true}]});`)
	w("doctypes/pessoa/pessoa.doctype.ts", `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Pessoa", idGeneration: { field: "nome" }, titleField: "nome", trackChanges: true,
  fields: [
    { fieldname: "nome", fieldtype: "Data", label: "Nome", reqd: true },
    { fieldname: "tipo", fieldtype: "Select", label: "Tipo", options: ["PF", "PJ"], default: "PF" },
    { fieldname: "contatos", fieldtype: "Table", label: "Contatos", options: "Contato Pessoa" },
    { fieldname: "bio", fieldtype: "Text Editor", label: "Bio" },
    { fieldname: "foto", fieldtype: "Attach Image", label: "Foto" },
  ],
  permissions: [{ role: "Gestor", read: true, write: true, create: true, delete: true, report: true }, { role: "All", read: true, ifOwner: true }] });`)
	w("doctypes/contato_pessoa/contato_pessoa.doctype.ts", `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Contato Pessoa", isChild: true, fields: [
  { fieldname: "telefone", fieldtype: "Data", label: "Telefone" } ] });`)
	w("doctypes/item/item.doctype.ts", `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Item Pedido", isChild: true, fields: [
  { fieldname: "descricao", fieldtype: "Data", label: "Descrição", reqd: true },
  { fieldname: "qtd", fieldtype: "Int", label: "Qtd", default: 1 } ] });`)
	w("doctypes/nota/nota.doctype.ts", `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Nota Pedido", isChild: true, fields: [
  { fieldname: "texto", fieldtype: "Data", label: "Texto" } ] });`)
	w("doctypes/pedido/pedido.doctype.ts", `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Pedido", idGeneration: { series: "PED-.####" }, submittable: true, trackChanges: true,
  fields: [
    { fieldname: "cliente", fieldtype: "Link", label: "Cliente", options: "Pessoa", reqd: true },
    { fieldname: "obs", fieldtype: "Small Text", label: "Obs", allowOnSubmit: true },
    { fieldname: "itens", fieldtype: "Table", label: "Itens", options: "Item Pedido" },
    { fieldname: "notas", fieldtype: "Table", label: "Notas", options: "Nota Pedido", allowOnSubmit: true },
  ],
  permissions: [{ role: "Gestor", read: true, write: true, create: true, delete: true, submit: true, cancel: true, amend: true, report: true }] });`)
	w("workspaces/demo.workspace.ts", `import { defineWorkspace } from "@ddcore/sdk";
export default defineWorkspace({ name: "Demo", label: "Demo", roles: ["Gestor"],
  sidebar: [{ label: "Pessoas", doctype: "Pessoa" }],
  numberCards: [
    { name: "pessoas", label: "Pessoas", doctype: "Pessoa" },
    { name: "segredo", label: "Segredo", method() { return { value: 42 }; } },
  ],
  charts: [{ name: "grafico", label: "Gráfico", type: "bar", method() { return { type: "bar", labels: ["a"], datasets: [{ name: "x", values: [1] }] }; } }] });`)
	w("workspaces/aberto.workspace.ts", `import { defineWorkspace } from "@ddcore/sdk";
export default defineWorkspace({ name: "Aberto", label: "Aberto", sidebar: [],
  numberCards: [
    { name: "pedidos", label: "Pedidos", doctype: "Pedido" },
    { name: "total", label: "Total", refDoctype: "Pedido", method() { return { value: 7 }; } },
    { name: "solto", label: "Solto", method() { return { value: 3 }; } },
  ],
  charts: [{ name: "por_mes", label: "Por mês", type: "bar", refDoctype: "Pedido", method() { return { type: "bar", labels: ["a"], datasets: [{ name: "x", values: [1] }] }; } }] });`)
	w("reports/pessoas.report.ts", `import { defineReport } from "@ddcore/sdk";
export default defineReport({ name: "Pessoas", refDoctype: "Pessoa", roles: ["Gestor"], filters: [],
  execute() { return { columns: [{ fieldname: "id", label: "Nome" }], rows: ddcore.db.getList("Pessoa", { fields: ["id"] }) }; } });`)
	// "Loop" is a key the core catalogue does not have: the app supplies a
	// translation for it, so a test can prove the border does *not* apply it
	// to a message the JS runtime already translated.
	w("translations/en.csv", "Loop,Looped\n")
	w("doctypes/pessoa/pessoa.controller.ts", `import { defineController } from "@ddcore/sdk";
export default defineController("Pessoa", {
  validate(doc) { if (doc.nome === "loop") ddcore.throw("Loop"); },
});`)
	w("services/diag.ts", `import { whitelisted } from "@ddcore/sdk";
export const whoami = whitelisted(() => ddcore.session.requestId);
export const signIn = whitelisted(() => ({ at: ddcore.session.signedInAt, method: ddcore.session.signInMethod }), { allowGuest: true });
export const challenge = whitelisted((args) => args["hub.challenge"],
  { allowGuest: true, methods: ["GET"], raw: { contentType: "text/plain" } });
export const postOnly = whitelisted(() => "ok", { allowGuest: true, methods: ["POST"] });
export const inspect = whitelisted((args) => ({ args, body: ddcore.session.request.rawBody, headers: ddcore.session.request.headers }),
  { allowGuest: true });
export const verifySig = whitelisted(() => {
  const r = ddcore.session.request;
  const want = "sha256=" + ddcore.crypto.hmacSha256("shh", r.rawBody);
  return ddcore.crypto.timingSafeEqual(want, r.headers["x-hub-signature-256"] || "");
}, { allowGuest: true });
export const notString = whitelisted(() => ({ a: 1 }), { allowGuest: true, raw: { contentType: "text/plain" } });
export const denied = whitelisted(() => ddcore.throw("Forbidden"), { allowGuest: true, raw: { contentType: "text/plain" } });
export const notYet = whitelisted(() => ddcore.throw("Not configured yet", { type: "UnavailableError", retryAfter: 60, extra: { code: "NOT_CONFIGURED" } }),
  { allowGuest: true, raw: { contentType: "text/plain" } });
export const busy = whitelisted(() => ddcore.throw("Slow down", { status: 429 }), { allowGuest: true });
export const forbidden = whitelisted(() => ddcore.throw("Forbidden", { type: "PermissionError" }), { allowGuest: true, raw: { contentType: "text/plain" } });
export const unknownType = whitelisted(() => ddcore.throw("Declined", { type: "PaymentDeclinedError" }), { allowGuest: true });
export const hook = whitelisted((args) => ({ tail: ddcore.session.request.pathTail, args }), { allowGuest: true, pathTail: true });`)
	w("services/i18n.ts", `import { whitelisted, _ } from "@ddcore/sdk";
export const echo = whitelisted(() => ({ save: _("Save"), n: _("Loop") }));`)
	w("reports/livre.report.ts", `import { defineReport } from "@ddcore/sdk";
export default defineReport({ name: "Livre", refDoctype: "Pedido", filters: [],
  execute() { return { columns: [], rows: [] }; } });`)
	// a report whose execute refuses an empty required filter (#173)
	w("reports/periodo.report.ts", `import { defineReport } from "@ddcore/sdk";
export default defineReport({ name: "Periodo", refDoctype: "Pessoa", roles: ["Gestor"],
  filters: [{ fieldname: "from_date", fieldtype: "Date", label: "From", default: "month_start", reqd: true }],
  execute(f) { if (!f.from_date) ddcore.throw("Set the period"); return { columns: [], rows: [] }; } });`)
	return dir
}

type env struct {
	t   *testing.T
	e   *engine.Engine
	s   *Server
	ts  *httptest.Server
	ctx context.Context
}

func setup(t *testing.T) *env {
	t.Helper()
	return setupApp(t, testApp(t))
}

func setupApp(t *testing.T, appDir string) *env { return setupSite(t, appDir, false) }

// setupSite is setupApp with the choice of tenancy, which changes the schema
// and therefore the template database.
func setupSite(t *testing.T, appDir string, tenancy bool) *env {
	t.Helper()
	ctx := context.Background()
	// pt-BR on purpose: a site language other than the "en" fallback is what
	// lets the language-negotiation tests tell the two apart.
	cfg := engine.Config{DSN: testDSN(), Apps: []js.App{{Name: "demo", Dir: appDir}}, Test: true, DataDir: t.TempDir(), Dev: true,
		Lang: "pt-BR", Currency: "BRL", Storage: testStorage(t), Tenancy: tenancy}
	// a copy of a database migrated once per app (see testdb), not a migrate per test. The
	// template also holds the test users and Admin's password: five Argon2 hashes (64 MiB,
	// ~30ms each) paid once per process instead of in every test. "users" in the key keeps a
	// template made without them from being reused.
	err := testdb.Fresh(ctx, cfg.DSN, testdb.Key([]string{appDir}, fmt.Sprint("pt-BR BRL dev test", tenancy), "users"), func(dsn string) error {
		tc := cfg
		tc.DSN = dsn
		e, err := engine.New(ctx, tc)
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
		return seedUsers(ctx, e)
	})
	if errors.Is(err, testdb.ErrUnavailable) && os.Getenv("DDCORE_TEST_DSN") == "" {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	e, err := engine.New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := New(e, nil)
	s.MCPHandler = mcp.HTTPHandler(e)
	s.Router.Handle("/mcp", s.RequireAdminAPIKey(s.MCPHandler))
	s.Router.Handle("/mcp/*", s.RequireAdminAPIKey(s.MCPHandler))
	ts := httptest.NewServer(s.Router)
	t.Cleanup(func() { ts.Close(); e.DB.Close() })
	return &env{t: t, e: e, s: s, ts: ts, ctx: ctx}
}

// seedUsers writes the users every api test signs in as into the template: ana and bia
// (Gestor), ze (no role), root (System Manager), all with "segredo123", and Admin with
// "admin12345".
func seedUsers(ctx context.Context, e *engine.Engine) error {
	err := e.Run(ctx, "Admin", func(c *engine.Ctx) error {
		for _, u := range []struct{ email, role string }{{"ana@x.com", "Gestor"}, {"bia@x.com", "Gestor"}, {"ze@x.com", ""}, {"root@x.com", "System Manager"}} {
			d, _ := c.NewDoc("User", engine.Doc{"email": u.email, "full_name": u.email, "new_password": "segredo123"})
			if u.role != "" {
				d["roles"] = []any{map[string]any{"role": u.role}}
			}
			if _, err := c.Insert(d, engine.SaveOpts{}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return e.SetPassword(ctx, "Admin", "admin12345")
}

func (x *env) asAdmin(fn func(c *engine.Ctx) error) {
	x.t.Helper()
	if err := x.e.Run(x.ctx, "Admin", fn); err != nil {
		x.t.Fatal(err)
	}
}

func (x *env) as(user string, fn func(c *engine.Ctx) error) error {
	return x.e.Run(x.ctx, user, fn)
}

// sid logs a user in and returns the session cookie value.
func (x *env) sid(user string) string {
	x.t.Helper()
	pwd := "segredo123"
	if user == "Admin" {
		pwd = "admin12345"
	}
	sid, err := x.e.Login(x.ctx, user, pwd, engine.LoginFrom{IP: "127.0.0.1", UserAgent: "test"})
	if err != nil {
		x.t.Fatal(err)
	}
	return sid
}

func (x *env) apiKey(user string) string {
	x.t.Helper()
	k, err := x.e.CreateAPIKey(x.ctx, user, "test")
	if err != nil {
		x.t.Fatal(err)
	}
	return k
}

type resp struct {
	Status int
	Body   map[string]any
	Raw    string
	Header http.Header
}

func (r resp) errType() string {
	if e, ok := r.Body["error"].(map[string]any); ok {
		return fmt.Sprint(e["type"])
	}
	return ""
}

// call performs a request; auth is "" (Guest), "sid:<sid>" or "token:<key>".
func (x *env) call(method, path string, body any, auth string, hdr ...string) resp {
	x.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, x.ts.URL+path, rd)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "test")
	if strings.HasPrefix(auth, "sid:") {
		req.AddCookie(&http.Cookie{Name: "sid", Value: strings.TrimPrefix(auth, "sid:")})
	} else if strings.HasPrefix(auth, "token:") {
		req.Header.Set("Authorization", "token "+strings.TrimPrefix(auth, "token:"))
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		x.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := resp{Status: res.StatusCode, Raw: string(raw), Header: res.Header}
	json.Unmarshal(raw, &out.Body)
	return out
}

func (x *env) expect(r resp, status int, errType string) {
	x.t.Helper()
	if r.Status != status || (errType != "" && r.errType() != errType) {
		x.t.Fatalf("expected %d %s, got %d %s: %s", status, errType, r.Status, r.errType(), r.Raw)
	}
}

// ------------------------------------------------------------------ B01

const mcpSQL = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"sql_query","arguments":{"query":"SELECT current_user AS db_user"}}}`

func (x *env) mcpCall(auth string) resp {
	x.t.Helper()
	req, _ := http.NewRequest("POST", x.ts.URL+"/mcp", strings.NewReader(mcpSQL))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if strings.HasPrefix(auth, "sid:") {
		req.AddCookie(&http.Cookie{Name: "sid", Value: strings.TrimPrefix(auth, "sid:")})
		req.Header.Set("X-Requested-With", "test")
	} else if strings.HasPrefix(auth, "token:") {
		req.Header.Set("Authorization", "token "+strings.TrimPrefix(auth, "token:"))
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		x.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := resp{Status: res.StatusCode, Raw: string(raw), Header: res.Header}
	json.Unmarshal(raw, &out.Body)
	return out
}

func TestB01_MCPRequiresAPIKey(t *testing.T) {
	x := setup(t)
	// without credential
	x.expect(x.mcpCall(""), 401, "AuthenticationError")
	// session cookie, even for Admin, does not apply to HTTP MCP
	x.expect(x.mcpCall("sid:"+x.sid("Admin")), 401, "AuthenticationError")
	// invalid key
	x.expect(x.mcpCall("token:abc:def"), 401, "AuthenticationError")
	// valid key of user without administrative role
	x.expect(x.mcpCall("token:"+x.apiKey("ze@x.com")), 403, "PermissionError")
	x.expect(x.mcpCall("token:"+x.apiKey("ana@x.com")), 403, "PermissionError")
	// System Manager and Admin pass
	for _, u := range []string{"root@x.com", "Admin"} {
		r := x.mcpCall("token:" + x.apiKey(u))
		if r.Status != 200 || !strings.Contains(r.Raw, "db_user") {
			t.Fatalf("%s: expected 200 with result, got %d: %s", u, r.Status, r.Raw)
		}
	}
}

// ------------------------------------------------------------------ B02

func TestB02_ChildResourceEndpointsFollowParent(t *testing.T) {
	x := setup(t)
	var roleRow string
	x.asAdmin(func(c *engine.Ctx) error {
		u, err := c.GetDoc("User", "Admin")
		if err != nil {
			return err
		}
		roleRow = u.Children("roles")[0].ID()
		return nil
	})
	// Guest and user without role cannot read Has Role row
	for _, auth := range []string{"", "sid:" + x.sid("ze@x.com")} {
		x.expect(x.call("GET", "/api/resource/Has%20Role/"+roleRow, nil, auth), 403, "PermissionError")
		x.expect(x.call("GET", "/api/resource/Has%20Role", nil, auth), 403, "PermissionError")
		// child mutations never go through the generic API
		x.expect(x.call("PUT", "/api/resource/Has%20Role/"+roleRow, map[string]any{"role": "Guest"}, auth), 417, "ValidationError")
		x.expect(x.call("POST", "/api/resource/Has%20Role", map[string]any{"role": "Guest"}, auth), 417, "ValidationError")
		x.expect(x.call("DELETE", "/api/resource/Has%20Role/"+roleRow, nil, auth), 417, "ValidationError")
		x.expect(x.call("POST", "/api/resource/Has%20Role/"+roleRow+"/save", map[string]any{}, auth), 417, "ValidationError")
	}
	// the row remains intact
	x.asAdmin(func(c *engine.Ctx) error {
		v, err := c.GetValue("Has Role", roleRow, "role")
		if err != nil {
			return err
		}
		if v != "System Manager" {
			t.Fatalf("row altered: %v", v)
		}
		return nil
	})
	// not even for Admin: child is edited through the parent
	x.expect(x.call("PUT", "/api/resource/Has%20Role/"+roleRow, map[string]any{"role": "Guest"}, "sid:"+x.sid("Admin")), 417, "ValidationError")

	// Gestor reads rows from their own Pedido; user without role does not
	var item string
	x.asAdmin(func(c *engine.Ctx) error {
		pes, _ := c.NewDoc("Pessoa", engine.Doc{"nome": "Cliente"})
		if _, err := c.Insert(pes, engine.SaveOpts{}); err != nil {
			return err
		}
		p, _ := c.NewDoc("Pedido", engine.Doc{"cliente": "Cliente"})
		p["itens"] = []any{map[string]any{"descricao": "a"}}
		saved, err := c.Insert(p, engine.SaveOpts{})
		if err != nil {
			return err
		}
		item = saved.Children("itens")[0].ID()
		return nil
	})
	if r := x.call("GET", "/api/resource/Item%20Pedido/"+item, nil, "sid:"+x.sid("ana@x.com")); r.Status != 200 {
		t.Fatalf("Gestor should read the row: %d %s", r.Status, r.Raw)
	}
	if r := x.call("GET", "/api/resource/Item%20Pedido?fields=%5B%22id%22%5D", nil, "sid:"+x.sid("ana@x.com")); r.Status != 200 {
		t.Fatalf("Gestor should list rows: %d %s", r.Status, r.Raw)
	}
	x.expect(x.call("GET", "/api/resource/Item%20Pedido/"+item, nil, "sid:"+x.sid("ze@x.com")), 403, "PermissionError")
	x.expect(x.call("GET", "/api/resource/Item%20Pedido", nil, ""), 403, "PermissionError")
}

// ------------------------------------------------------------------ B05

func TestB05_WorkspaceAndReportRequirePermission(t *testing.T) {
	x := setup(t)
	guestPaths := []string{
		"/api/workspace/Demo/card/pessoas",
		"/api/workspace/Demo/chart/grafico",
		"/api/report/Pessoas",
		"/api/events",
		"/api/search/link?doctype=Pessoa&txt=a",
		"/api/comments/Pessoa/x",
		"/api/versions/Pessoa/x",
	}
	for _, p := range guestPaths {
		x.expect(x.call("GET", p, nil, ""), 401, "AuthenticationError")
	}
	if r := x.call("GET", "/api/boot", nil, ""); r.Status != 200 {
		t.Fatalf("/api/boot deveria continuar público: %d %s", r.Status, r.Raw)
	}

	ze, ana := "sid:"+x.sid("ze@x.com"), "sid:"+x.sid("ana@x.com")
	// workspace with role: user without role cannot read card or chart
	x.expect(x.call("GET", "/api/workspace/Demo/card/segredo", nil, ze), 403, "PermissionError")
	x.expect(x.call("GET", "/api/workspace/Demo/chart/grafico", nil, ze), 403, "PermissionError")
	// open workspace, but the card aggregates a doctype without permission
	x.expect(x.call("GET", "/api/workspace/Aberto/card/pedidos", nil, ze), 403, "PermissionError")
	// open workspace, method card and chart that declare the DocType they read (#94)
	x.expect(x.call("GET", "/api/workspace/Aberto/card/total", nil, ze), 403, "PermissionError")
	x.expect(x.call("GET", "/api/workspace/Aberto/chart/por_mes", nil, ze), 403, "PermissionError")
	// a method card that declares nothing has the workspace roles as its only gate
	if r := x.call("GET", "/api/workspace/Aberto/card/solto", nil, ze); r.Status != 200 {
		t.Fatalf("a method card without refDoctype answers anyone the workspace lets in: %d %s", r.Status, r.Raw)
	}
	// reports: by role and by report permission on refDoctype
	x.expect(x.call("GET", "/api/report/Pessoas", nil, ze), 403, "PermissionError")
	x.expect(x.call("GET", "/api/report/Livre", nil, ze), 403, "PermissionError")
	for _, p := range []string{"/api/workspace/Demo/card/segredo", "/api/workspace/Demo/chart/grafico", "/api/workspace/Aberto/card/total", "/api/workspace/Aberto/chart/por_mes", "/api/report/Pessoas", "/api/report/Livre"} {
		if r := x.call("GET", p, nil, ana); r.Status != 200 {
			t.Fatalf("Gestor should access %s: %d %s", p, r.Status, r.Raw)
		}
	}
}

// The report page opens with `?meta=1`: the report's meta (its filters and their
// defaults) without running execute, which may refuse the empty filters a first
// call would hand it (#173). The permission checks are the same.
func TestReportMetaWithoutExecute(t *testing.T) {
	x := setup(t)
	ze, ana := "sid:"+x.sid("ze@x.com"), "sid:"+x.sid("ana@x.com")
	x.expect(x.call("GET", "/api/report/Periodo", nil, ana), 417, "ValidationError")
	r := x.call("GET", "/api/report/Periodo?meta=1", nil, ana)
	if r.Status != 200 {
		t.Fatalf("meta=1 should not run execute: %d %s", r.Status, r.Raw)
	}
	data, _ := r.Body["data"].(map[string]any)
	meta, _ := data["meta"].(map[string]any)
	filters, _ := meta["filters"].([]any)
	if len(filters) != 1 || filters[0].(map[string]any)["default"] != "month_start" {
		t.Fatalf("meta=1 should carry the filters and their defaults: %s", r.Raw)
	}
	if res, ok := data["result"]; !ok || res != nil {
		t.Fatalf("meta=1 should return no result: %s", r.Raw)
	}
	if r := x.call("GET", "/api/report/Periodo?meta=1&filters=%7B%22from_date%22%3A%222026-11-01%22%7D", nil, ana); r.Status != 200 {
		t.Fatalf("filters beside meta=1 are ignored: %d %s", r.Status, r.Raw)
	}
	x.expect(x.call("GET", "/api/report/Periodo?meta=1", nil, ze), 403, "PermissionError")
	x.expect(x.call("GET", "/api/report/Periodo?meta=1", nil, ""), 401, "AuthenticationError")
}

// ------------------------------------------------------------------ accounts

// An account is administered: only a System Manager reads the User DocType, and
// a user who cannot read it is told so instead of being shown an empty list —
// which is what an `ifOwner` grant used to produce, since the owner of a User
// row is whoever created the account.
func TestUserDocTypeIsAdministeredOnly(t *testing.T) {
	x := setup(t)
	ana, root := "sid:"+x.sid("ana@x.com"), "sid:"+x.sid("root@x.com")

	x.expect(x.call("GET", "/api/meta/User", nil, ana), 403, "PermissionError")
	x.expect(x.call("GET", "/api/resource/User", nil, ana), 403, "PermissionError")
	x.expect(x.call("GET", "/api/resource/User/ana@x.com", nil, ana), 403, "PermissionError")

	for _, p := range []string{"/api/meta/User", "/api/resource/User"} {
		if r := x.call("GET", p, nil, root); r.Status != 200 {
			t.Fatalf("a System Manager should read %s: %d %s", p, r.Status, r.Raw)
		}
	}

	// and the desk is not invited to a page it cannot open: boot advertises a
	// DocType only to whoever may read it
	bootDoctypes := func(auth string) map[string]any {
		r := x.call("GET", "/api/boot", nil, auth)
		data, _ := r.Body["data"].(map[string]any)
		dts, _ := data["doctypes"].(map[string]any)
		return dts
	}
	if _, ok := bootDoctypes(ana)["User"]; ok {
		t.Fatal("boot advertises User to a user who cannot read it")
	}
	if _, ok := bootDoctypes(root)["User"]; !ok {
		t.Fatal("boot hides User from a System Manager")
	}

	// what a person may do to their own account goes through the self-service
	// instead; TestSEC04_GetMyProfile covers it.
}

// The languages a site serves travel in the boot payload, with the autonyms the
// User.language picker carries — the profile screen needs them and its user
// cannot read User's meta.
func TestBootCarriesSiteLanguages(t *testing.T) {
	x := setup(t)
	r := x.call("GET", "/api/boot", nil, "sid:"+x.sid("ana@x.com"))
	data, _ := r.Body["data"].(map[string]any)
	langs, _ := data["langs"].([]any)
	if len(langs) == 0 {
		t.Fatalf("no langs in the boot payload: %s", r.Raw)
	}
	seen := map[string]string{}
	for _, l := range langs {
		m, _ := l.(map[string]any)
		code, _ := m["code"].(string)
		label, _ := m["label"].(string)
		if code == "" || label == "" {
			t.Fatalf("incomplete language: %v", m)
		}
		seen[code] = label
	}
	if seen["en"] != "English" {
		t.Fatalf("langs = %v, want en labelled English", seen)
	}
}

// ------------------------------------------------------------------ B04

func TestB04_VersionAndCommentFollowReference(t *testing.T) {
	x := setup(t)
	ana, bia, ze := "sid:"+x.sid("ana@x.com"), "sid:"+x.sid("bia@x.com"), "sid:"+x.sid("ze@x.com")

	// Pessoa created and updated by Ana produces a Version
	r := x.call("POST", "/api/resource/Pessoa", map[string]any{"nome": "Reservada"}, ana)
	if r.Status != 200 {
		t.Fatalf("create Pessoa: %d %s", r.Status, r.Raw)
	}
	if r := x.call("PUT", "/api/resource/Pessoa/Reservada", map[string]any{"tipo": "PJ"}, ana); r.Status != 200 {
		t.Fatalf("update Pessoa: %d %s", r.Status, r.Raw)
	}
	var version string
	x.asAdmin(func(c *engine.Ctx) error {
		rows, err := c.GetList("Version", engine.ListArgs{Filters: map[string]any{"ref_doctype": "Pessoa", "doc_id": "Reservada"}, Fields: []string{"id"}})
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			t.Fatal("no Version recorded")
		}
		version = fmt.Sprint(rows[0]["id"])
		return nil
	})

	verFilter := `/api/resource/Version?filters=` + url.QueryEscape(`{"ref_doctype":"Pessoa","doc_id":"Reservada"}`)
	// user without permission on Pessoa cannot reach history through any path
	x.expect(x.call("GET", "/api/versions/Pessoa/Reservada", nil, ze), 403, "PermissionError")
	x.expect(x.call("GET", "/api/resource/Version", nil, ze), 403, "PermissionError")
	x.expect(x.call("GET", verFilter, nil, ze), 403, "PermissionError")
	x.expect(x.call("GET", "/api/resource/Version/"+version, nil, ze), 403, "PermissionError")
	x.expect(x.call("GET", "/api/count/Version", nil, ze), 403, "PermissionError")
	// whoever can read Pessoa can read history
	for _, p := range []string{"/api/versions/Pessoa/Reservada", verFilter, "/api/resource/Version/" + version} {
		if r := x.call("GET", p, nil, ana); r.Status != 200 {
			t.Fatalf("Gestor should read %s: %d %s", p, r.Status, r.Raw)
		}
	}

	// comments follow the commented document; author controls edits
	r = x.call("POST", "/api/resource/Comment", map[string]any{"reference_doctype": "Pessoa", "reference_id": "Reservada", "content": "oi"}, ana)
	if r.Status != 200 {
		t.Fatalf("comment: %d %s", r.Status, r.Raw)
	}
	comment := fmt.Sprint(r.Body["data"].(map[string]any)["id"])
	x.expect(x.call("GET", "/api/comments/Pessoa/Reservada", nil, ze), 403, "PermissionError")
	x.expect(x.call("GET", "/api/resource/Comment/"+comment, nil, ze), 403, "PermissionError")
	x.expect(x.call("GET", "/api/resource/Comment", nil, ze), 403, "PermissionError")
	x.expect(x.call("POST", "/api/resource/Comment", map[string]any{"reference_doctype": "Pessoa", "reference_id": "Reservada", "content": "invasor"}, ze), 403, "PermissionError")
	if r := x.call("GET", "/api/comments/Pessoa/Reservada", nil, bia); r.Status != 200 {
		t.Fatalf("another Gestor should read comments: %d %s", r.Status, r.Raw)
	}
	x.expect(x.call("PUT", "/api/resource/Comment/"+comment, map[string]any{"content": "editado por outro"}, bia), 403, "PermissionError")
	x.expect(x.call("DELETE", "/api/resource/Comment/"+comment, nil, bia), 403, "PermissionError")
	if r := x.call("PUT", "/api/resource/Comment/"+comment, map[string]any{"content": "editado pela autora"}, ana); r.Status != 200 {
		t.Fatalf("author should edit: %d %s", r.Status, r.Raw)
	}
	// the listing carries modified, which is what tells an edited comment apart
	r = x.call("POST", "/api/resource/Comment", map[string]any{"reference_doctype": "Pessoa", "reference_id": "Reservada", "content": "intacto"}, ana)
	if r.Status != 200 {
		t.Fatalf("second comment: %d %s", r.Status, r.Raw)
	}
	untouched := fmt.Sprint(r.Body["data"].(map[string]any)["id"])
	r = x.call("GET", "/api/comments/Pessoa/Reservada", nil, ana)
	if r.Status != 200 {
		t.Fatalf("list comments: %d %s", r.Status, r.Raw)
	}
	for _, row := range r.Body["data"].([]any) {
		m := row.(map[string]any)
		creation, modified := fmt.Sprint(m["creation"]), fmt.Sprint(m["modified"])
		if m["modified"] == nil {
			t.Fatalf("comment listing lacks modified: %v", m)
		}
		switch fmt.Sprint(m["id"]) {
		case comment:
			if modified <= creation {
				t.Fatalf("edited comment: modified %s should follow creation %s", modified, creation)
			}
		case untouched:
			if modified != creation {
				t.Fatalf("untouched comment: modified %s should equal creation %s", modified, creation)
			}
		}
	}
	// a timeline entry is the system's record, written in the user's name: its
	// owner may neither rewrite nor remove it
	r = x.call("POST", "/api/resource/Comment", map[string]any{"reference_doctype": "Pessoa", "reference_id": "Reservada", "content": "trilha", "comment_type": "Workflow"}, ana)
	if r.Status != 200 {
		t.Fatalf("timeline comment: %d %s", r.Status, r.Raw)
	}
	trail := fmt.Sprint(r.Body["data"].(map[string]any)["id"])
	x.expect(x.call("PUT", "/api/resource/Comment/"+trail, map[string]any{"content": "reescrita"}, ana), 403, "PermissionError")
	x.expect(x.call("DELETE", "/api/resource/Comment/"+trail, nil, ana), 403, "PermissionError")
	root := "sid:" + x.sid("root@x.com")
	if r := x.call("DELETE", "/api/resource/Comment/"+trail, nil, root); r.Status != 200 {
		t.Fatalf("System Manager should delete a timeline comment: %d %s", r.Status, r.Raw)
	}
	// the author removes their own comment, a System Manager anybody's
	if r := x.call("DELETE", "/api/resource/Comment/"+untouched, nil, ana); r.Status != 200 {
		t.Fatalf("author should delete: %d %s", r.Status, r.Raw)
	}
	if r := x.call("DELETE", "/api/resource/Comment/"+comment, nil, root); r.Status != 200 {
		t.Fatalf("System Manager should delete another's comment: %d %s", r.Status, r.Raw)
	}
	// System Manager retains administrative access
	if r := x.call("GET", "/api/resource/Version", nil, "sid:"+x.sid("root@x.com")); r.Status != 200 {
		t.Fatalf("System Manager should list versions: %d %s", r.Status, r.Raw)
	}
}

// ------------------------------------------------------------------ B20

func TestB20_EventAuthorizerFollowsPermissions(t *testing.T) {
	x := setup(t)
	var pedido string
	x.asAdmin(func(c *engine.Ctx) error {
		pessoa, err := c.NewDoc("Pessoa", engine.Doc{"nome": "Cliente SSE"})
		if err != nil {
			return err
		}
		if _, err := c.Insert(pessoa, engine.SaveOpts{}); err != nil {
			return err
		}
		doc, err := c.NewDoc("Pedido", engine.Doc{"cliente": pessoa.ID()})
		if err != nil {
			return err
		}
		saved, err := c.Insert(doc, engine.SaveOpts{})
		pedido = saved.ID()
		return err
	})
	ana := x.s.eventAuthorizer(x.ctx, "ana@x.com")
	ze := x.s.eventAuthorizer(x.ctx, "ze@x.com")
	guest := x.s.eventAuthorizer(x.ctx, "Guest")
	if !ana("Pedido", pedido) {
		t.Error("Gestor should receive Pedido events")
	}
	if ze("Pedido", pedido) {
		t.Error("user without role should not receive Pedido events")
	}
	if guest("Pedido", pedido) {
		t.Error("Guest should not receive Pedido events")
	}
	// the response is cached per user/document
	if _, ok := x.e.Cache.Get("evperm:ze@x.com:Pedido:" + pedido); !ok {
		t.Error("the decision should be cached")
	}
	// and reaches the hub: events for a restricted doctype are not delivered
	ch := x.e.Events.Subscribe("ze@x.com", ze)
	defer x.e.Events.Unsubscribe(ch)
	x.e.Events.Publish(engine.Event{Name: "doc_update", Doctype: "Pedido", DocID: pedido})
	select {
	case ev := <-ch:
		t.Fatalf("restricted event delivered: %+v", ev)
	default:
	}
}

// events without session cannot even open the SSE stream.
func TestB20_EventsRequireAuth(t *testing.T) {
	x := setup(t)
	x.expect(x.call("GET", "/api/events", nil, ""), 401, "AuthenticationError")
	// and anonymous visitors do not leave subscriptions hanging in the hub
	x.e.Events.Publish(engine.Event{Name: "ping"})

	req, _ := http.NewRequest("GET", x.ts.URL+"/api/events", nil)
	req.Header.Set("X-Requested-With", "test")
	req.AddCookie(&http.Cookie{Name: "sid", Value: x.sid("ana@x.com")})
	ctx, cancel := context.WithCancel(x.ctx)
	defer cancel()
	res, err := http.DefaultClient.Do(req.WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("authenticated user should open the stream: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	buf := make([]byte, 64)
	n, _ := res.Body.Read(buf)
	if !strings.Contains(string(buf[:n]), "event: hello") {
		t.Fatalf("expected SSE hello, got %q", string(buf[:n]))
	}
}

// ------------------------------------------------------------------ gaps
// ("Other gaps and improvements" table from docs/check-v1.md)

// Disabled user credentials: API key ceases to be valid as soon as
// the user is disabled, without waiting for cache TTL.
func TestLacuna_APIKeyDeUsuarioDesativado(t *testing.T) {
	x := setup(t)
	key := x.apiKey("ana@x.com")
	if r := x.call("GET", "/api/boot", nil, "token:"+key); r.Status != 200 {
		t.Fatalf("valid key should work: %d %s", r.Status, r.Raw)
	}
	x.asAdmin(func(c *engine.Ctx) error {
		u, err := c.GetDoc("User", "ana@x.com")
		if err != nil {
			return err
		}
		u["enabled"] = false
		_, err = c.Save(u, engine.SaveOpts{})
		return err
	})
	x.expect(x.call("GET", "/api/boot", nil, "token:"+key), 401, "AuthenticationError")
	// other users' keys remain intact
	x.expect(x.mcpCall("token:"+x.apiKey("root@x.com")), 200, "")
}

// Name with escaped character in URL: chi routes via RawPath when the
// path contains an escape Go wouldn't produce on its own (an e-mail "@"
// becomes %40), and the parameter arrives still encoded. Every route parameter must
// be decoded before becoming a document name.
func TestLacuna_ParametroDeRotaPercentCodificado(t *testing.T) {
	x := setup(t)
	admin := "sid:" + x.sid("Admin")
	for _, p := range []string{
		"/api/resource/User/ana%40x.com",
		"/api/comments/User/ana%40x.com",
		"/api/versions/User/ana%40x.com",
	} {
		if r := x.call("GET", p, nil, admin); r.Status != 200 {
			t.Fatalf("%s: expected 200, got %d %s", p, r.Status, r.Raw)
		}
	}
	// and the escape that Go would also produce (space) still works
	if r := x.call("GET", "/api/meta/Has%20Role", nil, admin); r.Status != 200 {
		t.Fatalf("doctype meta with space: %d %s", r.Status, r.Raw)
	}
}

// upload sends a file and returns the response.
func (x *env) upload(auth, filename, content string) resp {
	x.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", filename)
	fw.Write([]byte(content))
	mw.Close()
	req, _ := http.NewRequest("POST", x.ts.URL+"/api/upload", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Requested-With", "test")
	req.AddCookie(&http.Cookie{Name: "sid", Value: strings.TrimPrefix(auth, "sid:")})
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		x.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := resp{Status: res.StatusCode, Raw: string(raw), Header: res.Header}
	json.Unmarshal(raw, &out.Body)
	return out
}

// uploadTo posts a file as the value of one field, which is what the desk does
// and what an Attach Image is checked against.
func (x *env) uploadTo(auth, filename, content, doctype, fieldname string) resp {
	x.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", filename)
	fw.Write([]byte(content))
	mw.WriteField("doctype", doctype)
	mw.WriteField("fieldname", fieldname)
	mw.Close()
	req, _ := http.NewRequest("POST", x.ts.URL+"/api/upload", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Requested-With", "test")
	req.AddCookie(&http.Cookie{Name: "sid", Value: strings.TrimPrefix(auth, "sid:")})
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		x.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := resp{Status: res.StatusCode, Raw: string(raw), Header: res.Header}
	json.Unmarshal(raw, &out.Body)
	return out
}

// Uploads: explicit body limit and random filename.
func TestLacuna_UploadLimiteENomeAleatorio(t *testing.T) {
	x := setup(t)
	ana := "sid:" + x.sid("ana@x.com")
	for _, tc := range []struct{ name, ext string }{
		{"contrato secreto.PDF", ".pdf"},
		{"payload.html", ".bin"},
		{"../../etc/passwd", ""}, // no extension: nothing of the original name survives
	} {
		r := x.upload(ana, tc.name, "conteudo")
		if r.Status != 200 {
			t.Fatalf("upload %s: %d %s", tc.name, r.Status, r.Raw)
		}
		u := fmt.Sprint(r.Body["data"].(map[string]any)["file_url"])
		base := strings.TrimPrefix(u, "/private/files/")
		if !strings.HasSuffix(base, tc.ext) {
			t.Errorf("%s: expected extension %s, got %s", tc.name, tc.ext, base)
		}
		stem := strings.TrimSuffix(base, tc.ext)
		if len(stem) < 32 || strings.ContainsAny(stem, "._-/ ") {
			t.Errorf("%s: name should be random, got %s", tc.name, base)
		}
	}
	x.s.MaxUpload = 1 << 10
	x.expect(x.upload(ana, "grande.pdf", strings.Repeat("x", 4<<10)), 417, "ValidationError")
}

// ETag: getMeta responds 304 when meta has not changed.
func TestLacuna_MetaComETag(t *testing.T) {
	x := setup(t)
	ana := "sid:" + x.sid("ana@x.com")
	r := x.call("GET", "/api/meta/Pessoa", nil, ana)
	if r.Status != 200 {
		t.Fatalf("meta: %d %s", r.Status, r.Raw)
	}
	etag := r.Header.Get("ETag")
	if etag == "" {
		t.Fatal("meta should return ETag")
	}
	r2 := x.call("GET", "/api/meta/Pessoa", nil, ana, "If-None-Match", etag)
	if r2.Status != 304 || r2.Raw != "" {
		t.Fatalf("expected empty 304, got %d %s", r2.Status, r2.Raw)
	}
	if same := x.call("GET", "/api/meta/Pessoa", nil, ana).Header.Get("ETag"); same != etag {
		t.Fatalf("ETag should be stable: %s != %s", same, etag)
	}
	// another user has different permissions, thus another ETag
	if other := x.call("GET", "/api/meta/Pessoa", nil, "sid:"+x.sid("ze@x.com")).Header.Get("ETag"); other == etag {
		t.Fatal("ETag should vary with user permissions")
	}
}

func TestLinkTitlesAPI(t *testing.T) {
	x := setup(t)
	admin := "sid:" + x.sid("Admin")
	// Test GET /api/search/link-titles
	r := x.call("GET", "/api/search/link-titles?doctype=User&ids=Admin", nil, admin)
	if r.Status != 200 {
		t.Fatalf("link-titles GET: %d %s", r.Status, r.Raw)
	}
	var data map[string]any
	json.Unmarshal([]byte(r.Raw), &data)
	d, ok := data["data"].(map[string]any)
	if !ok {
		t.Fatalf("expected data object, got %v", data)
	}
	userMap, ok := d["User"].(map[string]any)
	if !ok || userMap["Admin"] != "Admin" {
		t.Fatalf("expected User.Admin title, got %v", d)
	}

	// Test POST /api/search/link-titles
	rPost := x.call("POST", "/api/search/link-titles", map[string]any{"User": []string{"Admin"}}, admin)
	if rPost.Status != 200 {
		t.Fatalf("link-titles POST: %d %s", rPost.Status, rPost.Raw)
	}

	// Test boot contains titleField
	rBoot := x.call("GET", "/api/boot", nil, admin)
	if rBoot.Status != 200 {
		t.Fatalf("boot: %d", rBoot.Status)
	}
	var bootData map[string]any
	json.Unmarshal([]byte(rBoot.Raw), &bootData)
	bData := bootData["data"].(map[string]any)
	dts := bData["doctypes"].(map[string]any)
	userMeta := dts["User"].(map[string]any)
	if userMeta["titleField"] != "full_name" {
		t.Fatalf("expected User titleField 'full_name', got %v", userMeta["titleField"])
	}
}

func TestLinkFieldSearchAPI(t *testing.T) {
	x := setup(t)
	admin := "sid:" + x.sid("Admin")

	// Create Pessoa and Pedido
	r1 := x.call("POST", "/api/resource/Pessoa", map[string]any{"nome": "Carlos Comércio", "tipo": "PF"}, admin)
	if r1.Status != 200 {
		t.Fatalf("create pessoa: %d %s", r1.Status, r1.Raw)
	}
	r2 := x.call("POST", "/api/resource/Pedido", map[string]any{"cliente": "Carlos Comércio"}, admin)
	if r2.Status != 200 {
		t.Fatalf("create pedido: %d %s", r2.Status, r2.Raw)
	}

	// Accent-insensitive search in Link field by title "Comércio".
	orFilters := url.QueryEscape(`[["cliente","like","%comercio%"]]`)
	rList := x.call("GET", "/api/resource/Pedido?or_filters="+orFilters+"&with_count=true", nil, admin)
	if rList.Status != 200 {
		t.Fatalf("list with or_filters failed: %d %s", rList.Status, rList.Raw)
	}
	var res map[string]any
	json.Unmarshal([]byte(rList.Raw), &res)
	data := res["data"].(map[string]any)
	rows := data["rows"].([]any)
	if len(rows) != 1 {
		t.Fatalf("expected 1 order searching for 'comercio', got %d (%v)", len(rows), rows)
	}
	if int(data["count"].(float64)) != 1 {
		t.Fatalf("expected count 1, got %v", data["count"])
	}

	// Endpoint count with or_filters
	rCount := x.call("GET", "/api/count/Pedido?or_filters="+orFilters, nil, admin)
	if rCount.Status != 200 {
		t.Fatalf("count with or_filters failed: %d %s", rCount.Status, rCount.Raw)
	}
	var countRes map[string]any
	json.Unmarshal([]byte(rCount.Raw), &countRes)
	if int(countRes["data"].(float64)) != 1 {
		t.Fatalf("expected count 1, got %v", countRes["data"])
	}

	// Search with nonexistent term
	noMatch := url.QueryEscape(`[["cliente","like","%NaoExiste%"]]`)
	rEmpty := x.call("GET", "/api/resource/Pedido?or_filters="+noMatch+"&with_count=true", nil, admin)
	if rEmpty.Status != 200 {
		t.Fatalf("list with no match failed: %d", rEmpty.Status)
	}
	var emptyRes map[string]any
	json.Unmarshal([]byte(rEmpty.Raw), &emptyRes)
	emptyData := emptyRes["data"].(map[string]any)
	if len(emptyData["rows"].([]any)) != 0 || int(emptyData["count"].(float64)) != 0 {
		t.Fatalf("expected 0 results for nonexistent term, got %v", emptyData)
	}
}

// A list's limit: left out, a page of 20; 0, every row, as ddcore.db.getList on
// the server — the desk's getList goes through here (#101).
func TestListLimit(t *testing.T) {
	x := setup(t)
	admin := "sid:" + x.sid("Admin")
	for i := 0; i < 22; i++ {
		if r := x.call("POST", "/api/resource/Pessoa", map[string]any{"nome": fmt.Sprintf("Pessoa %02d", i)}, admin); r.Status != 200 {
			t.Fatalf("create pessoa: %d %s", r.Status, r.Raw)
		}
	}
	rows := func(query string) int {
		t.Helper()
		r := x.call("GET", "/api/resource/Pessoa"+query, nil, admin)
		if r.Status != 200 {
			t.Fatalf("list %s: %d %s", query, r.Status, r.Raw)
		}
		var res struct{ Data []any }
		json.Unmarshal([]byte(r.Raw), &res)
		return len(res.Data)
	}
	for query, want := range map[string]int{"": 20, "?limit=0": 22, "?limit=5": 5, "?limit=0&start=20": 2} {
		if got := rows(query); got != want {
			t.Errorf("list%s: %d rows, want %d", query, got, want)
		}
	}
	for _, query := range []string{"?limit=-1", "?limit=abc"} {
		x.expect(x.call("GET", "/api/resource/Pessoa"+query, nil, admin), 417, "ValidationError")
	}
}

// The sign-in screen's notice and demo account reach a visitor who has not
// signed in, and a half-configured account is not offered.
func TestBootLoginPage(t *testing.T) {
	x := setup(t)
	login := func() map[string]any {
		r := x.call("GET", "/api/boot", nil, "")
		if r.Status != 200 {
			t.Fatalf("boot: %d %s", r.Status, r.Raw)
		}
		site := r.Body["data"].(map[string]any)["site"].(map[string]any)
		l, _ := site["login"].(map[string]any)
		return l
	}
	if l := login(); l["notice"] != nil || l["demoUser"] != nil || l["password"] != true || len(l["providers"].([]any)) != 0 {
		t.Fatalf("nothing configured, nothing served but the sign-in methods: %v", l)
	}

	x.e.Cfg.Login = config.LoginPage{Notice: "Public demo", DemoUser: "visitor@example.com", DemoPassword: "demo-visitor"}
	l := login()
	if l["notice"] != "Public demo" || l["demoUser"] != "visitor@example.com" || l["demoPassword"] != "demo-visitor" {
		t.Fatalf("login page: %v", l)
	}

	x.e.Cfg.Login = config.LoginPage{Notice: "Maintenance tonight", DemoUser: "visitor@example.com"}
	if l := login(); l["notice"] != "Maintenance tonight" || l["demoUser"] != nil {
		t.Fatalf("a user without a password is not offered: %v", l)
	}
}

// The desk's map draws its tiles from the site's configuration: OpenStreetMap
// with its credit when nothing is set, another provider when one is.
func TestBootMapTiles(t *testing.T) {
	x := setup(t)
	tiles := func() map[string]any {
		r := x.call("GET", "/api/boot", nil, "")
		if r.Status != 200 {
			t.Fatalf("boot: %d %s", r.Status, r.Raw)
		}
		m, _ := r.Body["data"].(map[string]any)["site"].(map[string]any)["map"].(map[string]any)
		return m
	}
	if m := tiles(); m["tileUrl"] != config.DefaultMapTileURL || m["attribution"] != config.DefaultMapAttribution {
		t.Fatalf("default tiles: %v", m)
	}
	x.e.Cfg.Map = config.MapTiles{TileURL: "https://tiles.example.com/{z}/{x}/{y}.png", Attribution: "Example Maps"}
	if m := tiles(); m["tileUrl"] != "https://tiles.example.com/{z}/{x}/{y}.png" || m["attribution"] != "Example Maps" {
		t.Fatalf("configured tiles: %v", m)
	}
}

// A title field no Link declares is never read, by GET or POST.
func TestLinkTitlesAPIRefusesUndeclaredTitleField(t *testing.T) {
	x := setup(t)
	admin := "sid:" + x.sid("Admin")
	if r := x.call("GET", "/api/search/link-titles?doctype=User&titleField=email&ids=Admin", nil, admin); r.Status == 200 {
		t.Fatalf("GET with an undeclared titleField: %d %s", r.Status, r.Raw)
	}
	r := x.call("POST", "/api/search/link-titles", map[string]any{"User|email": []string{"Admin"}}, admin)
	if r.Status != 200 || strings.Contains(r.Raw, "@") {
		t.Fatalf("POST must leave the undeclared key out: %d %s", r.Status, r.Raw)
	}
	if r := x.call("GET", "/api/search/link?doctype=User&titleField=email&txt=a", nil, admin); r.Status == 200 {
		t.Fatalf("search with an undeclared titleField: %d %s", r.Status, r.Raw)
	}
}
