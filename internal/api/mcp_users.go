package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"github.com/jrvidotti/ddcore/internal/cerr"
	"github.com/jrvidotti/ddcore/internal/config"
	"github.com/jrvidotti/ddcore/internal/engine"
	"github.com/jrvidotti/ddcore/internal/toolargs"
)

// The users' MCP (#184): /api/mcp serves a site's users an MCP server that
// acts as them. Every tool is one of the REST endpoints under another name —
// it calls the very function the endpoint calls (listDocs, createDoc,
// runReport, …) on the request's user and space — so a role, a permlevel, a
// User Permission, a share or a permissionQuery decide here exactly what they
// decide over REST. Nothing of the operator's MCP is here: no SQL, no eval,
// no migrate, no jobs, no maintenance switch.
//
// A request authenticates with the user's API key, or with an access token of
// the site's single sign-on provider (DDCORE_MCP_OIDC_PROVIDER), verified in
// s.auth; a session cookie is never enough, so a page in the user's browser
// cannot ride their desk session into it.

// mcpUsersPath is where the users' MCP is served.
const mcpUsersPath = "/api/mcp"

// mcpResourceMetaPath is its protected-resource document (RFC 9728): the
// well-known prefix with the resource's path after it, which is where an MCP
// client looks first.
const mcpResourceMetaPath = "/.well-known/oauth-protected-resource" + mcpUsersPath

// router is what the users' MCP mounts on: chi's, under /api or at the root.
type router interface {
	Handle(pattern string, h http.Handler)
}

// mountUsersMCP serves the users' MCP under api (a router on /api). A site
// that turned it off (`"mcp": {"users": false}`) answers 404 there.
func (s *Server) mountUsersMCP(api router) {
	h := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server { return s.usersMCPServer(r) },
		&mcp.StreamableHTTPOptions{
			Stateless:    true,
			JSONResponse: true,
			// The protection is against a page that reaches a server on
			// localhost through DNS rebinding and rides its ambient
			// credentials. This one has none: every request carries its own
			// key or token. And a site behind a proxy on the same host is
			// reached through a loopback address under its public name, which
			// the check would refuse.
			DisableLocalhostProtection: true,
		})
	api.Handle("/mcp/server-card", http.HandlerFunc(s.mcpServerCard))
	api.Handle("/mcp", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.E.Cfg.MCP.UsersOn() {
			http.NotFound(w, r)
			return
		}
		if engine.MCPSignIn(r.Context()) == "" {
			s.mcpUnauthorized(w, r, cerr.Auth("Sign in with an API key (Authorization: token key:secret) or an access token (Authorization: Bearer)"))
			return
		}
		h.ServeHTTP(w, r)
	}))
}

// mountMCPResourceMeta serves the users' MCP's protected-resource document
// at the root, when a provider signs people in to it: at the resource's own
// well-known path, and at the bare one an older client asks.
func (s *Server) mountMCPResourceMeta(root router) {
	prm := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.E.Cfg.MCP.UsersOn() || !s.E.Cfg.MCP.OAuth() {
			http.NotFound(w, r)
			return
		}
		auth.ProtectedResourceMetadataHandler(s.mcpResourceMeta(r)).ServeHTTP(w, r)
	})
	root.Handle(mcpResourceMetaPath, prm)
	root.Handle("/.well-known/oauth-protected-resource", prm)
}

// mcpResourceMeta is the document that sends an MCP client to the provider
// to sign the person in.
func (s *Server) mcpResourceMeta(r *http.Request) *oauthex.ProtectedResourceMetadata {
	m := s.E.Cfg.MCP
	md := &oauthex.ProtectedResourceMetadata{
		Resource:               s.mcpResourceURL(r),
		BearerMethodsSupported: []string{"header"},
		ScopesSupported:        m.RequestScopes(),
		ResourceName:           s.mcpTitle(r),
	}
	if p, ok := s.E.OIDCProvider(m.Provider); ok {
		md.AuthorizationServers = []string{p.Issuer}
	}
	return md
}

// mcpTitle is the name the users' MCP gives itself wherever a client shows
// one: the site's title, in the reader's language, so that a connector a user
// adds is named after the site and not after the framework or a guess from
// the host. It is the same name the desk's heading shows.
func (s *Server) mcpTitle(r *http.Request) string {
	st := s.E.Current()
	t := st.SiteTitle()
	if t == "" {
		return "ddcore"
	}
	return clip(st.I18n.T(s.langFor(r), t), 100)
}

// mcpDescription says in one line what the connector reaches.
func (s *Server) mcpDescription(r *http.Request) string {
	return clip(s.E.Current().I18n.T(s.langFor(r), "Your documents, reports and methods on this site, under your own permissions"), 100)
}

// clip cuts s to at most n characters, as the server card's fields require.
func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// mcpServerCard is the users' MCP's server card (SEP-2127), served without a
// credential at the endpoint's reserved suffix: what a client may read about
// the server before it connects.
func (s *Server) mcpServerCard(w http.ResponseWriter, r *http.Request) {
	if !s.E.Cfg.MCP.UsersOn() || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		http.NotFound(w, r)
		return
	}
	base := s.E.Cfg.SiteURL
	host := ""
	if u, err := url.Parse(base); err == nil && u.Hostname() != "" {
		host = u.Hostname()
	} else {
		host = r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		base = "http://" + r.Host
	}
	// the card's name is reverse DNS: gestao.example.com → com.example.gestao/mcp
	parts := strings.Split(strings.Trim(host, "."), ".")
	slices.Reverse(parts)
	card := map[string]any{
		"$schema":     "https://static.modelcontextprotocol.io/schemas/v1/server-card.schema.json",
		"name":        strings.Join(parts, ".") + "/mcp",
		"version":     strings.TrimPrefix(engine.Version, "v"),
		"title":       s.mcpTitle(r),
		"description": s.mcpDescription(r),
		"remotes":     []map[string]any{{"type": "streamable-http", "url": config.ResourceURL(base)}},
	}
	if s.E.Cfg.SiteURL != "" {
		card["websiteUrl"] = s.E.Cfg.SiteURL
	}
	w.Header().Set("Content-Type", "application/mcp-server-card+json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "public, max-age=300")
	json.NewEncoder(w).Encode(card)
}

// mcpUnauthorized answers a request without a credential the MCP accepts:
// a 401 whose WWW-Authenticate points an MCP client at the protected-resource
// document, when there is one to point at.
func (s *Server) mcpUnauthorized(w http.ResponseWriter, r *http.Request, err error) {
	if s.E.Cfg.MCP.OAuth() {
		// scope is the client's first choice of what to ask for (MCP
		// authorization, "Scope Selection Strategy")
		prm := strings.TrimSuffix(s.E.Cfg.SiteURL, "/") + mcpResourceMetaPath
		if slug := mcpTenantParam(r); slug != nil {
			prm += "?tenant=" + url.QueryEscape(*slug)
		}
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata=%q, scope=%q`,
			prm, strings.Join(s.E.Cfg.MCP.RequestScopes(), " ")))
	} else {
		w.Header().Set("WWW-Authenticate", `Token realm="ddcore"`)
	}
	s.writeError(w, r, err, false)
}

// mcpTenantParam is the space the users' MCP's URL names, ?tenant=<slug>, and
// "" when it names none (#188).
func mcpTenantParam(r *http.Request) *string {
	q, ok := r.URL.Query()["tenant"]
	if !ok {
		return nil
	}
	slug := strings.TrimSpace(q[0])
	return &slug
}

// mcpResourceURL is the users' MCP's resource identifier as the request
// names it: its address, with the ?tenant= a connector is pinned to (#188).
// The protected-resource document repeats it, as RFC 9728 requires of the
// resource a client asked about.
func (s *Server) mcpResourceURL(r *http.Request) string {
	return engine.MCPResource(s.E.Cfg.SiteURL, mcpTenantParam(r))
}

// isUsersMCP reports whether the request is for the users' MCP.
func isUsersMCP(r *http.Request) bool { return r.URL.Path == mcpUsersPath }

// usersMCPServer is the server one request talks to: its tools run as the
// request's user, in the request's space and language.
func (s *Server) usersMCPServer(r *http.Request) *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{
		Name: "ddcore", Version: engine.Version,
		Title:       s.mcpTitle(r),
		Description: s.mcpDescription(r),
		WebsiteURL:  s.E.Cfg.SiteURL,
	}, &mcp.ServerOptions{
		Instructions: "The documents of a ddcore site, as the signed-in user: every tool answers what the site's REST API answers to them, " +
			"under their roles and permissions, in their language. Start with list_doctypes, then get_doctype for a DocType's fields, " +
			"then list_docs / get_doc. Filters are [[field, op, value], ...] or {field: value}; ops: = != > >= < <= like not like in not in between is. " +
			"Writes run the application's validation and are recorded under the user's name. " +
			"On a site with tenancy the calls work in one space, the user's own tenant or the platform space; whoami says which, and the others they may name. " +
			"An X-Tenant header, or ?tenant=<slug> on the connector's URL, picks another." + s.mcpWhere(r),
	})
	s.usersMCPTools(srv, r)
	return srv
}

// mcpWhere says, for the instructions, who the request is signed in as and
// the space it works in, so a client knows from the start (#188).
func (s *Server) mcpWhere(r *http.Request) string {
	u, _ := r.Context().Value(userKey).(string)
	if u == "" {
		return ""
	}
	where := ""
	if tenant, ok := engine.TenantFrom(r.Context()); ok {
		where = " in the platform space"
		if tenant != "" {
			where = " in tenant " + strconv.Quote(tenant)
		}
	}
	return " This connection is signed in as " + u + where + "."
}

// usersTool registers a tool that runs fn as the request's user, in one
// transaction, the way a REST endpoint does: an error becomes a tool error in
// the user's language, and the messages the application printed follow the
// answer.
func usersTool[In any](s *Server, srv *mcp.Server, r *http.Request, name, desc string, fn func(c *engine.Ctx, in In) (any, error)) {
	mcp.AddTool(srv, &mcp.Tool{Name: name, Description: desc, InputSchema: toolargs.InputSchema[In]()},
		func(_ context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
			out, msgs, err := s.execute(r, nil, func(c *engine.Ctx) (any, error) { return fn(c, in) })
			if err != nil {
				return s.mcpToolError(r, name, err), nil, nil
			}
			b, _ := json.MarshalIndent(out, "", "  ")
			res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}
			if len(msgs) > 0 {
				mb, _ := json.Marshal(msgs)
				res.Content = append(res.Content, &mcp.TextContent{Text: "Messages: " + string(mb)})
			}
			return res, nil, nil
		})
}

// mcpToolError is err as the user reads it: translated, with its type. A
// fault is recorded in Error Log as REST records it, under the tool's name.
func (s *Server) mcpToolError(r *http.Request, name string, err error) *mcp.CallToolResult {
	e := cerr.From(err)
	if status := e.Status; (status == 0 || status >= 500) && e.Type != "MaintenanceError" {
		s.E.LogError(r.Context(), "mcp."+name, err)
	}
	if e.Key != "" {
		lang := s.langFor(r)
		e = e.Translate(func(key string, args ...any) string {
			return s.E.Current().I18n.T(lang, key, args...)
		})
	}
	msg := e.Error()
	if e.Type != "" {
		msg = e.Type + ": " + msg
	}
	if strings.Contains(e.Key, "lives inside a tenant") {
		// "enter one" is the desk's way; the MCP has no session to enter
		// with, only the space its request names (#188)
		msg += "\n" + s.E.Current().I18n.T(s.langFor(r),
			"This call ran in the platform space. Call whoami for the tenants you may name, then send the X-Tenant header or connect to {0}",
			config.ResourceURL(s.E.Cfg.SiteURL)+"?tenant=<slug>")
	}
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
}

// mcpReach refuses a DocType that opted out of the users' MCP (`mcp: false`)
// as REST refuses one the user may not read. A child table is out with any
// DocType that embeds it: its rows are that document's, and listing them by
// the child's own name must not reach what the parent keeps out.
func mcpReach(c *engine.Ctx, doctype string) error {
	d, err := c.St.DocType(doctype)
	if err != nil {
		return err
	}
	if !d.MCPReachable() {
		return cerr.Permission("{0} is not available through the MCP", c.DocTypeLabel(d))
	}
	if d.IsChild {
		for _, p := range c.ParentsOf(d.Name) {
			if !p.Parent.MCPReachable() {
				return cerr.Permission("{0} is not available through the MCP", c.DocTypeLabel(d))
			}
		}
	}
	return nil
}

// sortedEntries turns a boot map ({name: {label, …}}) into a list sorted by
// name, each entry carrying its name.
func sortedEntries(m map[string]any, keep func(name string) bool) []map[string]any {
	names := make([]string, 0, len(m))
	for n := range m {
		if keep(n) {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	out := make([]map[string]any, 0, len(names))
	for _, n := range names {
		e := map[string]any{"name": n}
		if v, ok := m[n].(map[string]any); ok {
			for k, x := range v {
				e[k] = x
			}
		}
		out = append(out, e)
	}
	return out
}
