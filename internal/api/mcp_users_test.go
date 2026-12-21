package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jrvidotti/ddcore/internal/config"
	"github.com/jrvidotti/ddcore/internal/engine"
)

// mcpUsersApp is testApp with what the users' MCP has to tell apart: a
// DocType that opted out of it, a field above the users' permlevel, a DocType
// only server code creates, and whitelisted functions with and without roles.
func mcpUsersApp(t *testing.T) string {
	dir := testApp(t)
	w := func(rel, src string) {
		os.MkdirAll(filepath.Join(dir, filepath.Dir(rel)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w("doctypes/cofre/cofre.doctype.ts", `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Cofre", mcp: false, fields: [{ fieldname: "valor", fieldtype: "Data", label: "Valor" },
  { fieldname: "itens", fieldtype: "Table", label: "Itens", options: "Cofre Item" }],
  permissions: [{ role: "Gestor", read: true, write: true, create: true }] });`)
	w("doctypes/cofre_item/cofre_item.doctype.ts", `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Cofre Item", isChild: true, fields: [{ fieldname: "segredo", fieldtype: "Data", label: "Segredo" }] });`)
	w("doctypes/ficha/ficha.doctype.ts", `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Ficha", fields: [
  { fieldname: "titulo", fieldtype: "Data", label: "Titulo" },
  { fieldname: "salario", fieldtype: "Int", label: "Salario", permlevel: 1 } ],
  permissions: [{ role: "Gestor", read: true, write: true, create: true }, { role: "System Manager", permlevel: 1, read: true, write: true }] });`)
	w("doctypes/lancamento/lancamento.doctype.ts", `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Lancamento", allowCreate: false, fields: [{ fieldname: "valor", fieldtype: "Int", label: "Valor" }],
  permissions: [{ role: "Gestor", read: true, write: true, create: true }] });`)
	w("services/mcpx.ts", `import { whitelisted } from "@ddcore/sdk";
export const quem = whitelisted(() => ({ user: ddcore.session.user, method: ddcore.session.signInMethod }));
export const gestores = whitelisted(() => "gestores", { roles: ["Gestor"] });
export function escondida() { return "no"; }`)
	return dir
}

// mcpSession connects an MCP client to /api/mcp with the Authorization
// header auth ("token k:s" or "Bearer …").
func (x *env) mcpSession(auth string, hdr ...string) *mcp.ClientSession {
	x.t.Helper()
	return x.mcpSessionAt("/api/mcp", auth, hdr...)
}

// mcpSessionAt is mcpSession on another address of the users' MCP, such as
// one with ?tenant=.
func (x *env) mcpSessionAt(path, auth string, hdr ...string) *mcp.ClientSession {
	x.t.Helper()
	hc := &http.Client{Transport: headerRT{auth: auth, hdr: hdr}}
	cl := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := cl.Connect(x.ctx, &mcp.StreamableClientTransport{Endpoint: x.ts.URL + path, HTTPClient: hc, DisableStandaloneSSE: true}, nil)
	if err != nil {
		x.t.Fatalf("connect: %v", err)
	}
	x.t.Cleanup(func() { cs.Close() })
	return cs
}

type headerRT struct {
	auth string
	hdr  []string
}

func (h headerRT) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if h.auth != "" {
		r.Header.Set("Authorization", h.auth)
	}
	for i := 0; i+1 < len(h.hdr); i += 2 {
		r.Header.Set(h.hdr[i], h.hdr[i+1])
	}
	return http.DefaultTransport.RoundTrip(r)
}

// tool calls a tool and answers its text and whether it failed.
func tool(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String(), res.IsError
}

func mustTool(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, out any) {
	t.Helper()
	txt, failed := tool(t, cs, name, args)
	if failed {
		t.Fatalf("%s failed: %s", name, txt)
	}
	if out != nil {
		if err := json.Unmarshal([]byte(txt), out); err != nil {
			t.Fatalf("%s: %v in %s", name, err, txt)
		}
	}
}

func mustRefuse(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, want string) {
	t.Helper()
	txt, failed := tool(t, cs, name, args)
	if !failed || !strings.Contains(txt, want) {
		t.Fatalf("%s: wanted a refusal with %q, got failed=%v %s", name, want, failed, txt)
	}
}

func TestUserMCP_ToolsAreTheUsersAndNoneOfTheOperators(t *testing.T) {
	x := setupApp(t, mcpUsersApp(t))
	cs := x.mcpSession("token " + x.apiKey("ana@x.com"))
	tools, err := cs.ListTools(x.ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range tools.Tools {
		names = append(names, tl.Name)
	}
	for _, want := range []string{"list_doctypes", "get_doctype", "list_docs", "get_doc", "insert_doc", "update_doc", "delete_doc", "submit_doc", "cancel_doc", "call_method", "list_reports", "run_report"} {
		if !slices.Contains(names, want) {
			t.Errorf("missing tool %s in %v", want, names)
		}
	}
	for _, op := range []string{"sql_query", "eval", "migrate", "list_jobs", "maintenance_set", "vault_rekey", "scaffold_doctype", "set_translations"} {
		if slices.Contains(names, op) {
			t.Errorf("operator tool %s is offered to a user", op)
		}
	}
}

func TestUserMCP_FollowsRESTPermissions(t *testing.T) {
	x := setupApp(t, mcpUsersApp(t))
	x.asAdmin(func(c *engine.Ctx) error {
		for _, n := range []string{"Alice", "Bruno"} {
			d, _ := c.NewDoc("Pessoa", engine.Doc{"nome": n})
			if _, err := c.Insert(d, engine.SaveOpts{}); err != nil {
				return err
			}
		}
		d, _ := c.NewDoc("Ficha", engine.Doc{"titulo": "F1", "salario": 9000})
		_, err := c.Insert(d, engine.SaveOpts{})
		return err
	})
	ana := x.mcpSession("token " + x.apiKey("ana@x.com"))
	ze := x.mcpSession("token " + x.apiKey("ze@x.com"))

	// list_doctypes: what she may read, without the one that opted out
	var dts []map[string]any
	mustTool(t, ana, "list_doctypes", nil, &dts)
	var dtNames []string
	for _, d := range dts {
		dtNames = append(dtNames, fmt.Sprint(d["name"]))
	}
	if !slices.Contains(dtNames, "Pessoa") || !slices.Contains(dtNames, "Ficha") || slices.Contains(dtNames, "Cofre") || slices.Contains(dtNames, "User") {
		t.Fatalf("list_doctypes: %v", dtNames)
	}

	// list_docs answers what REST answers
	var rows []map[string]any
	mustTool(t, ana, "list_docs", map[string]any{"doctype": "Pessoa", "fields": []string{"id"}, "order_by": "id asc"}, &rows)
	rest := x.call("GET", `/api/resource/Pessoa?fields=["id"]&order_by=id%20asc`, nil, "token:"+x.apiKey("ana@x.com"))
	x.expect(rest, 200, "")
	if b, _ := json.Marshal(rows); string(b) != mustJSON(rest.Body["data"]) {
		t.Fatalf("MCP %s, REST %s", b, mustJSON(rest.Body["data"]))
	}
	// ze has no role: ifOwner, and he owns nothing
	mustTool(t, ze, "list_docs", map[string]any{"doctype": "Pessoa"}, &rows)
	if len(rows) != 0 {
		t.Fatalf("ze lists %v", rows)
	}
	mustRefuse(t, ze, "get_doc", map[string]any{"doctype": "Pessoa", "id": "Alice"}, "PermissionError")
	mustRefuse(t, ze, "list_docs", map[string]any{"doctype": "Pedido"}, "PermissionError")
	mustRefuse(t, ze, "insert_doc", map[string]any{"doctype": "Pedido", "values": map[string]any{"cliente": "Alice"}}, "PermissionError")

	// permlevel: the field is left out, and a filter on it refused
	var ficha map[string]any
	mustTool(t, ana, "get_doc", map[string]any{"doctype": "Ficha", "id": firstID(t, ana, "Ficha")}, &ficha)
	if _, ok := ficha["salario"]; ok || ficha["titulo"] != "F1" {
		t.Fatalf("get_doc shows a field above her level: %v", ficha)
	}
	mustTool(t, ana, "list_docs", map[string]any{"doctype": "Ficha"}, &rows)
	if _, ok := rows[0]["salario"]; ok {
		t.Fatalf("list_docs shows a field above her level: %v", rows)
	}
	mustRefuse(t, ana, "list_docs", map[string]any{"doctype": "Ficha", "filters": [][]any{{"salario", ">", 1}}}, "PermissionError")

	// mcp: false, refused as REST refuses a DocType one may not read; REST still serves it
	mustRefuse(t, ana, "list_docs", map[string]any{"doctype": "Cofre"}, "PermissionError")
	mustRefuse(t, ana, "insert_doc", map[string]any{"doctype": "Cofre", "values": map[string]any{"valor": "x"}}, "PermissionError")
	mustRefuse(t, ana, "get_doctype", map[string]any{"doctype": "Cofre"}, "PermissionError")
	// and so are its child table's rows, by the child's own name
	mustRefuse(t, ana, "list_docs", map[string]any{"doctype": "Cofre Item"}, "PermissionError")
	mustRefuse(t, ana, "get_doctype", map[string]any{"doctype": "Cofre Item"}, "PermissionError")
	x.expect(x.call("GET", "/api/resource/Cofre", nil, "token:"+x.apiKey("ana@x.com")), 200, "")

	// allowCreate: false
	mustRefuse(t, ana, "insert_doc", map[string]any{"doctype": "Lancamento", "values": map[string]any{"valor": 1}}, "PermissionError")
	// a child table is written through its parent
	mustRefuse(t, ana, "insert_doc", map[string]any{"doctype": "Item Pedido", "values": map[string]any{"descricao": "x"}}, "ValidationError")

	// get_doctype: the meta with her permissions
	var meta map[string]any
	mustTool(t, ana, "get_doctype", map[string]any{"doctype": "Pedido"}, &meta)
	if perms, _ := meta["permissions"].(map[string]any); perms["submit"] != true || perms["delete"] != true {
		t.Fatalf("get_doctype permissions: %v", meta["permissions"])
	}
}

func TestUserMCP_WritesAsTheUser(t *testing.T) {
	x := setupApp(t, mcpUsersApp(t))
	ana := x.mcpSession("token " + x.apiKey("ana@x.com"))

	var p map[string]any
	mustTool(t, ana, "insert_doc", map[string]any{"doctype": "Pessoa", "values": map[string]any{"nome": "Carla"}}, &p)
	if p["owner"] != "ana@x.com" {
		t.Fatalf("owner %v", p["owner"])
	}
	// the application's validation runs
	mustRefuse(t, ana, "insert_doc", map[string]any{"doctype": "Pessoa", "values": map[string]any{"nome": "loop"}}, "Loop")

	var ped map[string]any
	mustTool(t, ana, "insert_doc", map[string]any{"doctype": "Pedido", "values": map[string]any{"cliente": "Carla", "itens": []any{map[string]any{"descricao": "a"}}}}, &ped)
	id := fmt.Sprint(ped["id"])
	mustTool(t, ana, "update_doc", map[string]any{"doctype": "Pedido", "id": id, "values": map[string]any{"obs": "urgente"}}, &ped)
	if ped["obs"] != "urgente" || ped["modified_by"] != "ana@x.com" {
		t.Fatalf("update_doc: %v", ped)
	}
	mustTool(t, ana, "submit_doc", map[string]any{"doctype": "Pedido", "id": id}, &ped)
	if fmt.Sprint(ped["docstatus"]) != "1" {
		t.Fatalf("submit_doc: %v", ped["docstatus"])
	}
	mustTool(t, ana, "cancel_doc", map[string]any{"doctype": "Pedido", "id": id}, &ped)
	if fmt.Sprint(ped["docstatus"]) != "2" {
		t.Fatalf("cancel_doc: %v", ped["docstatus"])
	}
	// the Version records her
	var n int
	x.asAdmin(func(c *engine.Ctx) error {
		return c.Tx.QueryRow(c.Ctx, `SELECT count(*) FROM tab_version WHERE ref_doctype = 'Pedido' AND doc_id = $1 AND owner = 'ana@x.com'`, id).Scan(&n)
	})
	if n == 0 {
		t.Fatal("no Version under ana's name")
	}
	mustRefuse(t, ana, "delete_doc", map[string]any{"doctype": "Pessoa", "id": "Carla"}, "")
	var out map[string]any
	mustTool(t, ana, "insert_doc", map[string]any{"doctype": "Pessoa", "values": map[string]any{"nome": "Solta"}}, nil)
	mustTool(t, ana, "delete_doc", map[string]any{"doctype": "Pessoa", "id": "Solta"}, &out)
}

func TestUserMCP_Methods(t *testing.T) {
	x := setupApp(t, mcpUsersApp(t))
	ana := x.mcpSession("token " + x.apiKey("ana@x.com"))
	ze := x.mcpSession("token " + x.apiKey("ze@x.com"))

	var who map[string]any
	mustTool(t, ana, "call_method", map[string]any{"method": "demo.services.mcpx.quem"}, &who)
	if who["user"] != "ana@x.com" || who["method"] != "mcp:api_key" {
		t.Fatalf("quem: %v", who)
	}
	var got string
	mustTool(t, ana, "call_method", map[string]any{"method": "demo.services.mcpx.gestores"}, &got)
	if got != "gestores" {
		t.Fatalf("gestores: %q", got)
	}
	// roles, and whitelisted() itself
	mustRefuse(t, ze, "call_method", map[string]any{"method": "demo.services.mcpx.gestores"}, "PermissionError")
	mustRefuse(t, ana, "call_method", map[string]any{"method": "demo.services.mcpx.escondida"}, "DoesNotExistError")
	// a call is a POST: a GET-only function is refused, a POST-only one runs
	mustRefuse(t, ana, "call_method", map[string]any{"method": "demo.services.diag.challenge"}, "GET")
	mustTool(t, ana, "call_method", map[string]any{"method": "demo.services.diag.postOnly"}, &got)
	// a controller method the DocType does not declare
	mustRefuse(t, ana, "call_method", map[string]any{"doctype": "Pessoa", "id": "x", "method": "nada"}, "DoesNotExistError")

	// reports: the roles decide, and the result comes back
	var reps []map[string]any
	mustTool(t, ana, "list_reports", nil, &reps)
	if len(reps) == 0 {
		t.Fatal("ana lists no report")
	}
	var rep map[string]any
	mustTool(t, ana, "run_report", map[string]any{"name": "Pessoas"}, &rep)
	if rep["result"] == nil {
		t.Fatalf("run_report: %v", rep)
	}
	mustRefuse(t, ze, "run_report", map[string]any{"name": "Pessoas"}, "PermissionError")
	mustTool(t, ana, "run_report", map[string]any{"name": "Periodo", "meta_only": true}, &rep)
	if rep["result"] != nil || rep["meta"] == nil {
		t.Fatalf("meta_only: %v", rep)
	}
}

func TestUserMCP_Authentication(t *testing.T) {
	x := setupApp(t, mcpUsersApp(t))
	post := func(auth string, cookie *http.Cookie) *http.Response {
		req, _ := http.NewRequest("POST", x.ts.URL+"/api/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("X-Requested-With", "test")
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		return res
	}
	// no credential, a desk session alone, a wrong key: 401
	for name, res := range map[string]*http.Response{
		"none":    post("", nil),
		"cookie":  post("", &http.Cookie{Name: "sid", Value: x.sid("ana@x.com")}),
		"bad key": post("token nope:nope", nil),
		"bearer":  post("Bearer abc", nil), // no provider configured: API keys only
	} {
		if res.StatusCode != 401 || res.Header.Get("WWW-Authenticate") == "" {
			t.Errorf("%s: %d %q", name, res.StatusCode, res.Header.Get("WWW-Authenticate"))
		}
	}
	if res := post("token "+x.apiKey("ana@x.com"), nil); res.StatusCode != 200 {
		t.Fatalf("a key: %d", res.StatusCode)
	}
	// the site turned it off
	on := false
	x.e.Cfg.MCP.Users = &on
	if res := post("token "+x.apiKey("ana@x.com"), nil); res.StatusCode != 404 {
		t.Fatalf("off: %d", res.StatusCode)
	}
}

func TestUserMCP_Maintenance(t *testing.T) {
	x := setupApp(t, mcpUsersApp(t))
	x.e.Cfg.EnforceMaintenance = true
	x.asAdmin(func(c *engine.Ctx) error {
		d, _ := c.NewDoc("Pessoa", engine.Doc{"nome": "Alice"})
		_, err := c.Insert(d, engine.SaveOpts{})
		return err
	})
	ana := x.mcpSession("token " + x.apiKey("ana@x.com"))
	if _, err := x.e.SetMaintenance(x.ctx, true, "upgrade", "Admin"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { x.e.SetMaintenance(x.ctx, false, "", "Admin") })
	// reads go on, as REST's GETs do; writes and methods are refused
	mustTool(t, ana, "list_docs", map[string]any{"doctype": "Pessoa"}, nil)
	mustRefuse(t, ana, "insert_doc", map[string]any{"doctype": "Pessoa", "values": map[string]any{"nome": "Nova"}}, "")
	mustRefuse(t, ana, "call_method", map[string]any{"method": "demo.services.mcpx.quem"}, "")
	mustRefuse(t, ana, "call_method", map[string]any{"doctype": "Pessoa", "id": "Alice", "method": "save"}, "")
}

// ------------------------------------------------------------------ OAuth

// accessToken signs an access token of the fake provider for the MCP.
func (f *fakeIdP) accessToken(t *testing.T, over map[string]any) string {
	t.Helper()
	claims := map[string]any{
		"iss": f.srv.URL, "aud": []string{"account", "https://site.test/api/mcp"}, "sub": "sub-ana", "typ": "Bearer",
		"exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(),
		"email": "ana@x.com", "email_verified": true, "azp": "claude",
	}
	for k, v := range over {
		if v == nil {
			delete(claims, k)
		} else {
			claims[k] = v
		}
	}
	signer, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: f.key}, (&jose.SignerOptions{}).WithHeader("kid", "k1"))
	payload, _ := json.Marshal(claims)
	jws, err := signer.Sign(payload)
	if err != nil {
		t.Fatal(err)
	}
	tok, _ := jws.CompactSerialize()
	return tok
}

// mcpOAuth wires the fake provider in as the MCP's, with the audience the
// tokens above carry.
func mcpOAuth(t *testing.T, x *env) *fakeIdP {
	_, idp := ssoOn(t, x)
	x.e.Cfg.MCP = config.MCP{Provider: "fake", Audience: "https://site.test/api/mcp", Scopes: []string{"openid", "email"}}
	return idp
}

func TestUserMCP_OAuthSignsInThroughTheProvider(t *testing.T) {
	x := setupApp(t, mcpUsersApp(t))
	idp := mcpOAuth(t, x)

	// the 401 sends a client to the protected-resource document, and that to the provider
	res, err := http.Post(x.ts.URL+"/api/mcp", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	want := `Bearer resource_metadata="` + x.ts.URL + `/.well-known/oauth-protected-resource/api/mcp", scope="openid email"`
	if res.StatusCode != 401 || res.Header.Get("WWW-Authenticate") != want {
		t.Fatalf("401: %d %q", res.StatusCode, res.Header.Get("WWW-Authenticate"))
	}
	for _, p := range []string{"/.well-known/oauth-protected-resource/api/mcp", "/.well-known/oauth-protected-resource"} {
		r := x.call("GET", p, nil, "")
		x.expect(r, 200, "")
		if r.Body["resource"] != x.ts.URL+"/api/mcp" || fmt.Sprint(r.Body["authorization_servers"]) != "["+idp.srv.URL+"]" {
			t.Fatalf("%s: %s", p, r.Raw)
		}
	}

	// a verified address finds the account, and the identity is linked
	cs := x.mcpSession("Bearer " + idp.accessToken(t, nil))
	var who map[string]any
	mustTool(t, cs, "call_method", map[string]any{"method": "demo.services.mcpx.quem"}, &who)
	if who["user"] != "ana@x.com" || who["method"] != "mcp:sso:fake" {
		t.Fatalf("quem: %v", who)
	}
	if n := x.countSQL(`SELECT count(*) FROM ddcore_user_identity WHERE provider = 'fake' AND subject = 'sub-ana' AND "user" = 'ana@x.com'`); n != 1 {
		t.Fatalf("identity rows: %d", n)
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_audit_event WHERE action = 'account.identity_link' AND detail->>'via' = 'mcp'`); n != 1 {
		t.Fatalf("identity_link audits: %d", n)
	}
	// once linked, the subject alone signs in, whatever the address says
	cs = x.mcpSession("Bearer " + idp.accessToken(t, map[string]any{"email": nil, "email_verified": nil}))
	mustTool(t, cs, "call_method", map[string]any{"method": "demo.services.mcpx.quem"}, &who)
	if who["user"] != "ana@x.com" {
		t.Fatalf("linked: %v", who)
	}

	// disabling her takes effect on the next call, as for her API keys
	x.asAdmin(func(c *engine.Ctx) error {
		d, err := c.GetDoc("User", "ana@x.com")
		if err != nil {
			return err
		}
		d["enabled"] = 0
		_, err = c.Save(d, engine.SaveOpts{})
		return err
	})
	req, _ := http.NewRequest("POST", x.ts.URL+"/api/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+idp.accessToken(t, nil))
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 401 {
		t.Fatalf("a disabled user's token: %v %v", res.StatusCode, err)
	}
}

func TestUserMCP_OAuthRefusals(t *testing.T) {
	x := setupApp(t, mcpUsersApp(t))
	idp := mcpOAuth(t, x)
	other := newFakeIdP(t)
	for name, tok := range map[string]string{
		"wrong audience":     idp.accessToken(t, map[string]any{"aud": "account"}),
		"expired":            idp.accessToken(t, map[string]any{"exp": time.Now().Add(-time.Hour).Unix()}),
		"wrong issuer":       idp.accessToken(t, map[string]any{"iss": "https://elsewhere.test"}),
		"an ID token":        idp.accessToken(t, map[string]any{"typ": "ID"}),
		"another signer":     other.accessToken(t, map[string]any{"iss": idp.srv.URL}),
		"unverified address": idp.accessToken(t, map[string]any{"sub": "sub-x", "email_verified": false}),
		"nobody here":        idp.accessToken(t, map[string]any{"sub": "sub-y", "email": "nobody@x.com"}),
		"not a JWT":          "abc",
	} {
		req, _ := http.NewRequest("POST", x.ts.URL+"/api/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer "+tok)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 401 || !strings.HasPrefix(res.Header.Get("WWW-Authenticate"), "Bearer resource_metadata=") {
			t.Errorf("%s: %d %q", name, res.StatusCode, res.Header.Get("WWW-Authenticate"))
		}
	}
	// a bearer token is the MCP's alone: REST does not take it
	r := x.call("GET", "/api/resource/Pessoa", nil, "", "Authorization", "Bearer "+idp.accessToken(t, nil))
	x.expect(r, 403, "")
}

func TestUserMCP_TenantSpace(t *testing.T) {
	x := setupTenantsWith(t, mcpUsersApp(t))
	key := func(tenant, user string) string {
		k, err := x.e.CreateAPIKey(engine.WithTenant(x.ctx, tenant), user, "test")
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	cs := x.mcpSession("token " + key("alfa", alfaUser))
	var rows []map[string]any
	mustTool(t, cs, "list_docs", map[string]any{"doctype": "Pessoa", "fields": []string{"id"}}, &rows)
	if len(rows) != 1 || rows[0]["id"] != "Cliente de alfa" {
		t.Fatalf("alfa's key lists %v", rows)
	}

	// a provider's token lands in the person's own space; X-Tenant may not leave it
	idp := mcpOAuth(t, x)
	tok := idp.accessToken(t, map[string]any{"sub": "sub-bia", "email": betaUser})
	cs = x.mcpSession("Bearer " + tok)
	mustTool(t, cs, "list_docs", map[string]any{"doctype": "Pessoa", "fields": []string{"id"}}, &rows)
	if len(rows) != 1 || rows[0]["id"] != "Cliente de beta" {
		t.Fatalf("bia's token lists %v", rows)
	}
	req, _ := http.NewRequest("POST", x.ts.URL+"/api/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("X-Tenant", "alfa")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatalf("X-Tenant to a foreign tenant: %d", res.StatusCode)
	}
}

// An operator's provider token works where the desk lands them, not in the
// platform space: the token has no session to have entered a tenant with
// (#188). ?tenant= on the address pins a connector to a space under the
// checks X-Tenant has, whoami says where the calls work, and a refusal for
// working in the wrong space says how to name another.
func TestUserMCP_OperatorTokenLandsWhereTheDeskDoes(t *testing.T) {
	dir := mcpUsersApp(t)
	os.MkdirAll(filepath.Join(dir, "doctypes/folha"), 0o755)
	if err := os.WriteFile(filepath.Join(dir, "doctypes/folha/folha.doctype.ts"), []byte(`import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "Folha", space: "tenant",
  fields: [{ fieldname: "mes", fieldtype: "Data", label: "Mes" }],
  permissions: [{ role: "System Manager", read: true, write: true, create: true, delete: true }] });`), 0o644); err != nil {
		t.Fatal(err)
	}
	x := setupTenantsWith(t, dir)
	for _, tenant := range []string{"alfa", "beta"} {
		if err := x.e.Run(engine.WithTenant(x.ctx, tenant), "Admin", func(c *engine.Ctx) error {
			d, _ := c.NewDoc("Folha", engine.Doc{"mes": tenant})
			_, err := c.Insert(d, engine.SaveOpts{})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	idp := mcpOAuth(t, x)
	// a System Manager of the platform space: an operator, who reads Folha
	const op = "root@x.com"
	land := func(tenant string) {
		t.Helper()
		if _, err := x.e.DB.Sys.Exec(x.ctx, `UPDATE ddcore_person SET last_tenant = $2 WHERE id = $1`, op, tenant); err != nil {
			t.Fatal(err)
		}
		x.e.Cache.Del("landing:" + op)
	}
	tok := idp.accessToken(t, map[string]any{"sub": "sub-root", "email": op})
	folhas := func(cs *mcp.ClientSession) string {
		t.Helper()
		var rows []map[string]any
		mustTool(t, cs, "list_docs", map[string]any{"doctype": "Folha", "fields": []string{"mes"}}, &rows)
		var got []string
		for _, r := range rows {
			got = append(got, fmt.Sprint(r["mes"]))
		}
		return strings.Join(got, ",")
	}

	// the desk last left them in alfa: so does the MCP
	land("alfa")
	// the desk signs them in there too: their row is the platform space's
	if loc, sid := x.ssoLogin(idp, "/app", map[string]any{"sub": "sub-root", "email": op}); loc != "/app" || sid == "" {
		t.Fatalf("desk sign-in of an operator who left the desk in alfa: %q", loc)
	} else if sp := x.e.SessionTenant(x.ctx, sid); sp.Tenant != "alfa" {
		t.Fatalf("the desk session works in %q", sp.Tenant)
	}
	cs := x.mcpSession("Bearer " + tok)
	if got := folhas(cs); got != "alfa" {
		t.Fatalf("the operator's token lists %q", got)
	}
	if ins := cs.InitializeResult().Instructions; !strings.Contains(ins, `signed in as root@x.com in tenant "alfa"`) {
		t.Fatalf("the instructions do not say where: %s", ins)
	}
	var who map[string]any
	mustTool(t, cs, "whoami", nil, &who)
	tb, _ := who["tenant"].(map[string]any)
	if who["user"] != op || who["signed_in_with"] != "mcp:sso:fake" || tb["id"] != "alfa" || tb["platform"] != true || len(tb["tenants"].([]any)) != 2 {
		t.Fatalf("whoami: %v", who)
	}
	// X-Tenant still names another space for one request
	if got := folhas(x.mcpSession("Bearer "+tok, "X-Tenant", "beta")); got != "beta" {
		t.Fatalf("naming beta, the operator lists %q", got)
	}

	// pinned in the address, whatever the desk did since
	pinned := x.mcpSessionAt("/api/mcp?tenant=beta", "Bearer "+tok)
	if got := folhas(pinned); got != "beta" {
		t.Fatalf("?tenant=beta lists %q", got)
	}
	// and the protected-resource document is about that address
	r := x.call("GET", "/.well-known/oauth-protected-resource/api/mcp?tenant=beta", nil, "")
	x.expect(r, 200, "")
	if r.Body["resource"] != x.ts.URL+"/api/mcp?tenant=beta" {
		t.Fatalf("resource: %s", r.Raw)
	}
	res, err := http.Post(x.ts.URL+"/api/mcp?tenant=beta", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if !strings.Contains(res.Header.Get("WWW-Authenticate"), `/.well-known/oauth-protected-resource/api/mcp?tenant=beta"`) {
		t.Fatalf("401: %q", res.Header.Get("WWW-Authenticate"))
	}

	// in the platform space a tenant's DocType says how to leave it
	land("")
	mustRefuse(t, x.mcpSession("Bearer "+tok), "list_docs", map[string]any{"doctype": "Folha"}, "X-Tenant")
	mustRefuse(t, x.mcpSession("Bearer "+tok), "list_docs", map[string]any{"doctype": "Folha"}, x.e.Cfg.SiteURL+"/api/mcp?tenant=")

	// ?tenant= is checked as X-Tenant is: bia does not work in alfa
	post := func(path string, hdr ...string) int {
		t.Helper()
		req, _ := http.NewRequest("POST", x.ts.URL+path, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer "+idp.accessToken(t, map[string]any{"sub": "sub-bia", "email": betaUser}))
		for i := 0; i+1 < len(hdr); i += 2 {
			req.Header.Set(hdr[i], hdr[i+1])
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if got := post("/api/mcp?tenant=alfa"); got != 403 {
		t.Fatalf("?tenant= a foreign tenant: %d", got)
	}
	if got := post("/api/mcp?tenant=beta", "X-Tenant", "alfa"); got == 200 {
		t.Fatal("X-Tenant and ?tenant= naming different spaces were let through")
	}
	if got := post("/api/mcp?tenant=beta"); got != 200 {
		t.Fatalf("?tenant= her own tenant: %d", got)
	}
}

func firstID(t *testing.T, cs *mcp.ClientSession, doctype string) string {
	t.Helper()
	var rows []map[string]any
	mustTool(t, cs, "list_docs", map[string]any{"doctype": doctype, "fields": []string{"id"}, "limit": 1}, &rows)
	if len(rows) == 0 {
		t.Fatalf("no %s", doctype)
	}
	return fmt.Sprint(rows[0]["id"])
}

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

// The users' MCP is named after the site wherever a client may read a name:
// the protected-resource document (before sign-in), the server card and the
// serverInfo of initialize (#186).
func TestUserMCP_NamedAfterTheSite(t *testing.T) {
	x := setupApp(t, mcpUsersApp(t))
	mcpOAuth(t, x)
	st := x.e.Current()
	if st.SiteTitle() == "" {
		t.Fatal("the fixture has no site title")
	}
	want := st.I18n.T("pt-BR", st.SiteTitle())

	r := x.call("GET", "/.well-known/oauth-protected-resource/api/mcp", nil, "")
	x.expect(r, 200, "")
	if r.Body["resource_name"] != want {
		t.Fatalf("resource_name: %s", r.Raw)
	}

	cs := x.mcpSession("token " + x.apiKey("ana@x.com"))
	info := cs.InitializeResult().ServerInfo
	if info.Name != "ddcore" || info.Title != want || info.WebsiteURL != x.e.Cfg.SiteURL || info.Description == "" {
		t.Fatalf("serverInfo: %+v", info)
	}

	res, err := http.Get(x.ts.URL + "/api/mcp/server-card")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var card map[string]any
	json.NewDecoder(res.Body).Decode(&card)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "application/mcp-server-card+json" {
		t.Fatalf("server card: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	if card["title"] != want || !strings.HasSuffix(fmt.Sprint(card["name"]), "/mcp") || card["version"] == "" ||
		fmt.Sprint(card["remotes"]) != "[map[type:streamable-http url:"+x.ts.URL+"/api/mcp]]" {
		t.Fatalf("server card: %v", card)
	}

	// off, there is nothing to describe
	off := false
	x.e.Cfg.MCP.Users = &off
	x.expect(x.call("GET", "/api/mcp/server-card", nil, ""), 404, "")
}

// Without DDCORE_MCP_SCOPES the MCP still tells a client what to ask for: a
// client that finds no scopes asks the provider for all of them, and Keycloak
// refuses that (#187). ddcore is not an authorization server, so its
// well-known path is a 404, not the desk's page.
func TestUserMCP_DefaultScopes(t *testing.T) {
	x := setupApp(t, mcpUsersApp(t))
	mcpOAuth(t, x)
	x.e.Cfg.MCP.Scopes = nil

	res, err := http.Post(x.ts.URL+"/api/mcp", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if h := res.Header.Get("WWW-Authenticate"); !strings.HasSuffix(h, `, scope="openid email"`) {
		t.Fatalf("WWW-Authenticate: %q", h)
	}
	r := x.call("GET", "/.well-known/oauth-protected-resource/api/mcp", nil, "")
	x.expect(r, 200, "")
	if fmt.Sprint(r.Body["scopes_supported"]) != "[openid email]" {
		t.Fatalf("scopes_supported: %s", r.Raw)
	}

	for _, p := range []string{"/.well-known/oauth-authorization-server", "/.well-known/openid-configuration", "/.well-known/oauth-authorization-server/api/mcp"} {
		res, err := http.Get(x.ts.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 404 {
			t.Fatalf("%s: %d %s", p, res.StatusCode, res.Header.Get("Content-Type"))
		}
	}
}

// Filters arrive as the tool's schema says, or as JSON text of it, the way
// a client that read no type may send them; a report's filters that are not
// an object are refused, not dropped (#189). No argument is untyped.
func TestUserMCP_FiltersAsText(t *testing.T) {
	x := setupApp(t, mcpUsersApp(t))
	x.asAdmin(func(c *engine.Ctx) error {
		for _, n := range []string{"Alice", "Bruno"} {
			d, _ := c.NewDoc("Pessoa", engine.Doc{"nome": n})
			if _, err := c.Insert(d, engine.SaveOpts{}); err != nil {
				return err
			}
		}
		return nil
	})
	ana := x.mcpSession("token " + x.apiKey("ana@x.com"))

	for _, f := range []any{
		[]any{[]any{"nome", "=", "Alice"}},
		map[string]any{"nome": "Alice"},
		`[["nome", "=", "Alice"]]`,
		`{"nome": "Alice"}`,
	} {
		var rows []map[string]any
		mustTool(t, ana, "list_docs", map[string]any{"doctype": "Pessoa", "filters": f, "fields": []string{"nome"}}, &rows)
		if len(rows) != 1 || rows[0]["nome"] != "Alice" {
			t.Fatalf("filters %#v: %v", f, rows)
		}
	}
	var rows []map[string]any
	mustTool(t, ana, "list_docs", map[string]any{"doctype": "Pessoa", "or_filters": `[["nome", "=", "Alice"], ["nome", "=", "Bruno"]]`}, &rows)
	if len(rows) != 2 {
		t.Fatalf("or_filters as text: %v", rows)
	}
	mustRefuse(t, ana, "list_docs", map[string]any{"doctype": "Pessoa", "filters": "nome = Alice"}, "ValidationError")

	// the report reads its filters from text too, and refuses a list
	var rep map[string]any
	mustTool(t, ana, "run_report", map[string]any{"name": "Periodo", "filters": `{"from_date": "2026-01-01"}`}, &rep)
	if rep["result"] == nil {
		t.Fatalf("run_report: %v", rep)
	}
	mustRefuse(t, ana, "run_report", map[string]any{"name": "Periodo", "filters": `[["from_date", "=", "2026-01-01"]]`}, "ValidationError")

	tools, err := ana.ListTools(x.ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range tools.Tools {
		b, _ := json.Marshal(tl.InputSchema)
		var s struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		json.Unmarshal(b, &s)
		for name, p := range s.Properties {
			var m map[string]any
			if json.Unmarshal(p, &m) != nil || (m["type"] == nil && m["anyOf"] == nil && m["$ref"] == nil) {
				t.Errorf("%s: argument %s has no type: %s", tl.Name, name, p)
			}
		}
	}
}
