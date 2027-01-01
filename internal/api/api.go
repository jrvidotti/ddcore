// Package api serves the HTTP API, the desk and app client bundles.
package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/jrvidotti/ddcore/internal/cerr"
	"github.com/jrvidotti/ddcore/internal/config"
	"github.com/jrvidotti/ddcore/internal/db"
	"github.com/jrvidotti/ddcore/internal/engine"
	"github.com/jrvidotti/ddcore/internal/js"
	"github.com/jrvidotti/ddcore/internal/meta"
	"github.com/jrvidotti/ddcore/internal/richtext"
	"github.com/jrvidotti/ddcore/internal/storage"
)

type Server struct {
	E      *engine.Engine
	Desk   fs.FS // built desk (index.html + assets), may be nil
	Router chi.Router
	// MCPHandler is mounted at /mcp when set.
	MCPHandler http.Handler
	// MaxUpload caps the body of /api/upload (default 50 MB).
	MaxUpload int64
	// limiter bounds Website Users' portal writes (OPS-10).
	limiter *portalLimiter
	// thumbs makes the ?w= variants of public images (#154).
	thumbs *thumbMaker
}

type ctxKey int

const userKey ctxKey = 1

func New(e *engine.Engine, desk fs.FS) *Server {
	s := &Server{E: e, Desk: desk, MaxUpload: 50 << 20, limiter: newPortalLimiter(), thumbs: newThumbMaker()}
	r := chi.NewRouter()
	// RealIP rewrites RemoteAddr from X-Forwarded-For, which any client can
	// send. Believing it unconditionally means an attacker picks the address
	// we hold responsible — so a throttle keyed on the address becomes a way
	// to lock out a stranger. Only trust the header when a proxy we control is
	// declared to be setting it.
	if e.Cfg.TrustProxy {
		r.Use(realIP(e.Cfg.ClientIPHeader))
	}
	// observe is outermost so a 401 from s.auth and a panic from anywhere below
	// both leave carrying the same id the caller was handed. recoverPanic
	// replaces chi's Recoverer, which writes a bare 500 nobody can look up.
	r.Use(s.observe, s.recoverPanic, middleware.Compress(5))
	r.Use(s.auth, s.maintenance)
	r.Route("/api", func(r chi.Router) {
		// a Website User reaches the portals and nothing else (OPS-10)
		r.Use(s.confineWebsiteUsers)
		r.Post("/login", s.login)
		r.Post("/logout", s.logout)
		r.Post("/tenant/enter", s.enterTenant)
		r.Post("/impersonate", s.impersonate)
		r.Post("/impersonate/stop", s.stopImpersonating)
		// Recovery and invitation: public by necessity, throttled in auth.go.
		r.Post("/auth/forgot-password", s.forgotPassword)
		r.Post("/auth/token", s.authToken)
		r.Post("/auth/reset-password", s.resetPassword)
		r.Post("/auth/accept-invite", s.acceptInvite)
		// Single sign-on: redirects, not JSON. See oidc.go.
		r.Get("/auth/oidc/{provider}/start", s.oidcStart)
		r.Get("/auth/oidc/{provider}/callback", s.oidcCallback)
		// Sign-in through an app's credential provider. See credentials.go.
		r.Post("/auth/credentials/{provider}/login", s.credentialLogin)
		r.Get("/auth/credentials/{provider}/tenants", s.credentialTenants)
		r.Get("/auth/credentials/{provider}/tenants/{tenant}", s.credentialTenant)
		// Sign-in with a code sent by e-mail. See emailcode.go.
		r.Post("/auth/email-code/request", s.emailCodeRequest)
		r.Post("/auth/email-code/login", s.emailCodeLogin)
		r.Get("/boot", s.boot)
		r.Get("/meta/{doctype}", s.getMeta)
		r.Get("/translations", s.translations)
		r.Post("/upload", s.upload)
		r.Get("/file-info", s.fileInfo)
		s.portalRoutes(r)
		// endpoints that never respond to anonymous visitors (B05)
		r.Group(func(r chi.Router) {
			r.Use(s.requireLogin)
			r.Get("/events", s.events)
			r.Get("/notifications", s.listNotifications)
			r.Get("/notifications/count", s.notificationCount)
			r.Patch("/notifications/{id}", s.setNotificationRead)
			r.Get("/search/link", s.linkSearch)
			r.Get("/tree/{doctype}", s.treeChildren)
			r.Get("/search/global", s.globalSearch)
			r.Get("/search/link-titles", s.linkTitles)
			r.Post("/search/link-titles", s.linkTitles)
			r.Get("/export/{doctype}", s.export)
			r.Post("/data-import/{doctype}", s.dataImport)
			r.Get("/data-import/{doctype}/template", s.dataImportTemplate)
			r.Get("/report/{name}", s.report)
			r.Get("/workspace/{name}/card/{card}", s.numberCard)
			r.Get("/workspace/{name}/chart/{chart}", s.chart)
			r.Get("/comments/{doctype}/{id}", s.comments)
			r.Get("/versions/{doctype}/{id}", s.versions)
			r.Get("/assignments/{doctype}/{id}", s.listDocAssignments)
			r.Post("/assignments/assign", s.assignDoc)
			r.Post("/assignments/complete", s.completeAssignment)
			r.Post("/assignments/revoke", s.revokeAssignment)
			r.Post("/assignments/reopen", s.reopenAssignment)
			r.Get("/todo/pending", s.pendingWork)
			r.Post("/feedback", s.submitFeedback)
			r.Post("/feedback/assist", s.assistFeedback)
			r.Get("/feedback/mine", s.myFeedback)
			r.Get("/shares/{doctype}/{id}", s.listDocShares)
			r.Post("/shares/add", s.shareDoc)
			r.Post("/shares/remove", s.unshareDoc)
			r.Get("/health/report", s.healthReport)
			r.Get("/letterheads", s.listLetterHeads)
			// The desk previews Markdown through the server so the preview and
			// the printed page come from the same renderer.
			r.Post("/richtext/markdown", s.renderMarkdown)
			r.Get("/barcode", s.barcodeSVG)
			r.Get("/print/formats/{doctype}", s.printFormats)
			// Job administration. Every one of these checks the System Manager
			// role inside the handler, exactly as the health report does; the
			// group only guarantees there is a user to check.
			r.Get("/jobs", s.listJobs)
			r.Get("/jobs/stats", s.jobStats)
			r.Get("/jobs/{id}", s.getJob)
			r.Post("/jobs/{id}/retry", s.retryJob)
			r.Post("/jobs/{id}/cancel", s.cancelJob)
			r.Post("/jobs/purge", s.purgeJobs)
		})
		r.Get("/count/{doctype}", s.count)
		r.Get("/resource/{doctype}", s.list)
		r.Post("/resource/{doctype}", s.create)
		r.Get("/resource/{doctype}/{id}", s.get)
		r.Put("/resource/{doctype}/{id}", s.update)
		r.Delete("/resource/{doctype}/{id}", s.remove)
		r.Post("/resource/{doctype}/{id}/{method}", s.docMethod)
		r.Get("/print/{doctype}/{id}/pdf", s.printDocPDF)
		r.Get("/print/{doctype}/{id}", s.printDoc)
		r.Post("/workflow/apply", s.applyWorkflowTransition)
		r.Get("/workflow/actions", s.workflowActions)
		// CORS for the methods that opt in (#68). The OPTIONS routes are
		// needed because without them a preflight falls through to the desk.
		r.With(s.cors).Post("/method/{path}", s.method)
		r.With(s.cors).Get("/method/{path}", s.method)
		r.With(s.cors).Post("/method/{path}/*", s.method)
		r.With(s.cors).Get("/method/{path}/*", s.method)
		r.Options("/method/{path}", s.corsPreflight)
		r.Options("/method/{path}/*", s.corsPreflight)
		r.Get("/health", s.liveness)
		r.Get("/health/", s.liveness)
		r.Get("/ready", s.readiness)
		r.Get("/ready/", s.readiness)
		// the users' MCP (#184); see mcp_users.go
		s.mountUsersMCP(r)
	})
	s.mountMCPResourceMeta(r)
	// The conventional names an orchestrator probes, alongside the /api ones.
	// chi matches them before the SPA fallback below.
	//
	// The trailing-slash spellings are registered as well, and not for
	// tidiness: an unmatched path falls through to the desk's SPA handler,
	// which answers 200 with index.html. A readiness probe configured as
	// "/readyz/" would then pass forever, including while the database is
	// down — a silent failure of the one check meant to be loud.
	r.Get("/healthz", s.liveness)
	r.Get("/healthz/", s.liveness)
	r.Get("/readyz", s.readiness)
	r.Get("/readyz/", s.readiness)
	r.Get("/assets/apps/{app}/*", s.appAsset)
	r.Get("/assets/site/{name:logo|favicon}", s.siteAsset)
	r.Head("/assets/site/{name:logo|favicon}", s.siteAsset)
	r.Get("/assets/tenant/{slug}/{name}", s.tenantAsset)
	r.Get(manifestPath, s.siteManifest)
	r.Head(manifestPath, s.siteManifest)
	// what a browser asks for on its own, without reading the shell
	r.Get("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/assets/site/favicon", http.StatusFound)
	})
	r.Get("/files/*", s.serveUpload)
	r.Get("/private/files/*", s.privateFile)
	r.NotFound(s.notFound)
	s.Router = r
	return s
}

// ------------------------------------------------------------------ helpers

// urlParam reads a route parameter already percent-decoded. chi routes on
// r.URL.RawPath whenever the request escapes a byte Go itself would have left
// literal in a path — an e-mail's "@" arrives as %40 — and the value it hands
// back is then still encoded. A name that reaches the engine encoded finds no
// document, so the decoding belongs here, at the single door every handler
// goes through.
func urlParam(r *http.Request, key string) string {
	v := chi.URLParam(r, key)
	if dec, err := url.PathUnescape(v); err == nil {
		return dec
	}
	return v
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// writeErr is the border: the one place a typed error becomes a response, and
// therefore the one place it gets translated. Only an error that still knows
// its key is translated — an error raised inside the JS runtime as
// `ddcore.throw(_("…"))` was already translated there and arrives with none.
func (s *Server) writeErr(w http.ResponseWriter, r *http.Request, err error) {
	s.writeError(w, r, err, true)
}

// writeError is writeErr with the Error Log row made optional: the panic
// handler has already written a far more useful row, carrying the stack, and
// two rows for one failure make the log harder to read, not easier.
func (s *Server) writeError(w http.ResponseWriter, r *http.Request, err error, record bool) {
	e := cerr.From(err)
	if e.Key != "" {
		lang := s.langFor(r)
		e = e.Translate(func(key string, args ...any) string {
			return s.E.Current().I18n.T(lang, key, args...)
		})
	}
	status := e.Status
	if status == 0 {
		status = 500
	}
	// A 429 is the one error that tells the caller *when* to come back, and a
	// header is where an HTTP client looks for it. Translation copies Extra
	// along, so reading it after Translate is safe.
	if n, ok := e.RetryAfter(); ok {
		w.Header().Set("Retry-After", strconv.Itoa(n))
	}
	if id := RequestIDOf(r); id != "" {
		// On a copy, never in place: cerr.From hands back the very pointer it
		// was given when the error already is an *Error, and Translate does the
		// same when there is no key. Stamping the original would write into a
		// value another request may be holding, and leak one caller's id into
		// another's response.
		cp := *e
		cp.RequestID = id
		e = &cp
	}
	// A 500 is the one the caller cannot act on and the operator has to find
	// later, so it earns a row keyed by the same id the caller was shown.
	// 4xx are the caller's own doing and are already in the access log.
	// A maintenance refusal is a 503 by design, not a fault: every paused
	// write would otherwise leave an Error Log row behind.
	if record && status >= 500 && e.Type != "MaintenanceError" {
		s.E.LogError(r.Context(), "api."+r.Method+" "+loggedPath(r.URL.Path), err)
	}
	writeJSON(w, status, map[string]any{"error": e})
}

type response struct {
	Data     any              `json:"data"`
	Messages []engine.Message `json:"messages,omitempty"`
}

func user(r *http.Request) string {
	if u, ok := r.Context().Value(userKey).(string); ok && u != "" {
		return u
	}
	return "Guest"
}

// run executes fn in a transaction as the request's user and writes the result.
func (s *Server) run(w http.ResponseWriter, r *http.Request, fn func(c *engine.Ctx) (any, error)) {
	out, msgs, err := s.execute(r, nil, fn)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, response{Data: out, Messages: msgs})
}

// runRaw is `run` for a whitelisted method that declared `raw`: the string fn
// returns is the whole body, with the declared content type and no envelope.
// An error still takes the JSON path, so a caller can tell a refusal from a
// payload by its status.
func (s *Server) runRaw(w http.ResponseWriter, r *http.Request, contentType string, extra map[string]any, fn func(c *engine.Ctx) (any, error)) {
	out, _, err := s.execute(r, extra, fn)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	var body string
	if b, ok := out.(json.RawMessage); !ok || json.Unmarshal(b, &body) != nil {
		s.writeErr(w, r, cerr.Internal("A method declared raw must return a string"))
		return
	}
	if contentType == "" {
		contentType = "text/plain; charset=utf-8"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(200)
	io.WriteString(w, body)
}

// newCtx is the context of the request's user in lang, with no ctx.request.
func (s *Server) newCtx(r *http.Request, lang string) *engine.Ctx {
	c := s.E.NewCtx(r.Context(), user(r))
	c.Lang = lang
	return c
}

// requestCtx is newCtx in the request's language, with ctx.request and the
// session id: what a handler that runs app code or acts on the session needs.
func (s *Server) requestCtx(r *http.Request) *engine.Ctx {
	c := s.newCtx(r, s.langFor(r))
	c.Request = map[string]any{"method": r.Method, "path": r.URL.Path, "ip": r.RemoteAddr}
	if ck, err := r.Cookie("sid"); err == nil {
		c.Sid = ck.Value
	}
	return c
}

// execute runs fn in a transaction as the request's user. extra is merged into
// ctx.request: it is how a whitelisted method receives the raw body and the
// headers, which no other caller of run has any use for.
func (s *Server) execute(r *http.Request, extra map[string]any, fn func(c *engine.Ctx) (any, error)) (any, []engine.Message, error) {
	var out any
	c := s.requestCtx(r)
	for k, v := range extra {
		c.Request[k] = v
	}
	err := c.Run(func(c *engine.Ctx) error {
		var e error
		out, e = fn(c)
		return e
	})
	return out, c.Messages, err
}

// requestHeaders is what ctx.request.headers carries: every header, name
// lower-cased, except the ones that authenticate the caller. The session id is
// kept out of ctx.request on purpose (a bearer token must not cross into app
// code), and a header is the same token by another name.
func requestHeaders(r *http.Request) map[string]string {
	h := make(map[string]string, len(r.Header))
	for k, v := range r.Header {
		switch k = strings.ToLower(k); k {
		case "cookie", "authorization", "x-ddcore-csrf":
			continue
		}
		h[k] = strings.Join(v, ", ")
	}
	return h
}

// runCached is `run` with an ETag: the desk asks for the same meta on every
// navigation, so an unchanged payload answers 304.
func (s *Server) runCached(w http.ResponseWriter, r *http.Request, fn func(c *engine.Ctx) (any, error)) {
	var out any
	c := s.newCtx(r, s.langFor(r))
	err := c.Run(func(c *engine.Ctx) error {
		var e error
		out, e = fn(c)
		return e
	})
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	body, err := json.Marshal(response{Data: out, Messages: c.Messages})
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	etag := fmt.Sprintf("%q", "sha256-"+hex.EncodeToString(sha256Sum(body)))
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, no-cache")
	// the body is translated, so the ETag varies by language: say so, or a
	// proxy (or the BFCache) can hand back the wrong variant.
	w.Header().Set("Vary", "X-Lang")
	for _, m := range strings.Split(r.Header.Get("If-None-Match"), ",") {
		if strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(m), "W/")) == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(200)
	w.Write(body)
}

func sha256Sum(b []byte) []byte {
	h := sha256.Sum256(b)
	return h[:]
}

func readJSON(r *http.Request, v any) error {
	if r.Body == nil {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 20<<20))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return nil
	}
	if err := json.Unmarshal(b, v); err != nil {
		return cerr.Validation("Invalid JSON: {0}", err)
	}
	return nil
}

func queryJSON(r *http.Request, key string) (any, error) {
	s := r.URL.Query().Get(key)
	if s == "" {
		return nil, nil
	}
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return nil, cerr.Validation("Invalid {0}: {1}", key, err)
	}
	return v, nil
}

// queryFilters reads the filters and or_filters every listing-shaped endpoint
// takes, in that order, so a malformed one is reported the same way everywhere.
func queryFilters(r *http.Request) (filters, orFilters any, err error) {
	if filters, err = queryJSON(r, "filters"); err != nil {
		return nil, nil, err
	}
	if orFilters, err = queryJSON(r, "or_filters"); err != nil {
		return nil, nil, err
	}
	return filters, orFilters, nil
}

// queryFields reads the `fields` list; left out, it is nil (every column).
func queryFields(r *http.Request) ([]string, error) {
	fv, err := queryJSON(r, "fields")
	if err != nil {
		return nil, err
	}
	var fields []string
	if list, ok := fv.([]any); ok {
		for _, f := range list {
			fields = append(fields, fmt.Sprint(f))
		}
	}
	return fields, nil
}

// pageLimit reads a page size: def when it is left out, not a number or not
// within 1..most (a limit of 0 or less is never "everything" here).
func pageLimit(q url.Values, def, most int) int {
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 && n <= most {
		return n
	}
	return def
}

// switchedOn reads a flag the way export does: anything but empty or "0" turns
// it on, so "?children=yes" and "?children=false" both do.
func switchedOn(v string) bool { return v != "" && v != "0" }

// truthy reads a flag the way print and import do: only "1" or "true" turn it on.
func truthy(v string) bool { return v == "1" || v == "true" }

// ------------------------------------------------------------------ auth

func (s *Server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A monitoring agent whose API key expired must not make the liveness
		// probe report a healthy process dead: an invalid token below answers
		// 401 before the handler runs, on every route alike. The two probes
		// tell an anonymous caller nothing, so they are let through as Guest.
		// /api/health/report is deliberately not on that list.
		if isProbePath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		// real is the administrator whose session impersonates u, if any
		var u, real string
		var req engine.SpaceReq
		var bound, apiKey bool
		// mcp is how a request of the users' MCP signed in (#184): its own
		// key or token, never the cookie of a desk session
		var mcpMethod string
		usersMCP := isUsersMCP(r)
		if h := r.Header.Get("Authorization"); usersMCP && strings.HasPrefix(strings.ToLower(h), "bearer ") {
			var err error
			if u, mcpMethod, err = s.E.MCPBearerUser(r.Context(), strings.TrimSpace(h[7:]), clientIP(r), mcpTenantParam(r)); err != nil {
				s.mcpUnauthorized(w, r, err)
				return
			}
			// a token names no space and opens no session: it lands where
			// the desk lands the person, an operator too (#188)
			req.Sessionless = true
		} else if strings.HasPrefix(strings.ToLower(h), "token ") {
			apiKey = true
			var keySpace string
			u, keySpace, _ = s.E.APIKeyOwner(r.Context(), strings.TrimSpace(h[6:]))
			if u == "" && usersMCP {
				s.mcpUnauthorized(w, r, cerr.Auth("Invalid API key"))
				return
			} else if u == "" {
				s.writeErr(w, r, cerr.Auth("Invalid API key"))
				return
			}
			// a key works in the space of its own row (#167)
			req.Fixed = &keySpace
			bound = true
			if usersMCP {
				mcpMethod = engine.SignInMCP(engine.SignInAPIKey)
			}
		} else if ck, err := r.Cookie("sid"); err == nil && !usersMCP {
			u, _ = s.E.UserFromSession(r.Context(), ck.Value)
			// CSRF: state-changing requests with cookie auth need the header
			if u != "" && r.Method != "GET" && r.Method != "HEAD" && !csrfExempt(r.URL.Path) {
				if r.Header.Get("X-DDCore-CSRF") == "" && r.Header.Get("X-Requested-With") == "" {
					s.writeErr(w, r, cerr.Permission("Request without a CSRF header"))
					return
				}
			}
			// an impersonation lives on the session, so an API key never has one
			if imp := s.impersonated(r, ck.Value, u); imp.User != "" {
				real, u = u, imp.User
				// in the space the impersonation began in, whatever tenant
				// the administrator's session had entered
				req.Fixed = &imp.Tenant
			} else if u != "" {
				sp := s.E.SessionTenant(r.Context(), ck.Value)
				req.Session, req.SessionSet = sp.Tenant, sp.Set
				req.Sid, req.Visited = ck.Value, sp.Visited
				if sp.Bound {
					req.Fixed = &sp.Tenant
					bound = true
				}
			}
		}
		if u == "" {
			u = "Guest"
		}
		// The access line is written while the request unwinds, long after
		// this; recording the user here is what keeps it from saying "Guest"
		// for every signed-in request.
		if info := infoOf(r); info != nil {
			info.user, info.by = u, real
		}
		// On a site with tenancy the request works in one space: the one its
		// session works in, among its user's own (#167), or another of them
		// that X-Tenant names for this request alone (#181); for an operator
		// also any tenant, entered with the session or named by the header.
		// A credential bound to its space, or an impersonation, stays put.
		// An empty header names the platform space; no header names nothing.
		if _, ok := r.Header["X-Tenant"]; ok && real == "" {
			req.Header, req.HeaderSet = strings.TrimSpace(r.Header.Get("X-Tenant")), true
		}
		// The users' MCP also takes the space in its URL, /api/mcp?tenant=<slug>,
		// for a client that cannot send a header: what a connector is pinned
		// to, under the same checks as X-Tenant (#188).
		if q, ok := r.URL.Query()["tenant"]; ok && usersMCP && real == "" {
			slug := strings.TrimSpace(q[0])
			if req.HeaderSet && req.Header != slug {
				s.writeErr(w, r, cerr.Validation("X-Tenant and ?tenant= name different spaces"))
				return
			}
			req.Header, req.HeaderSet = slug, true
		}
		ctx, err := s.E.RequestSpace(r.Context(), u, req)
		if err != nil {
			s.writeErr(w, r, err)
			return
		}
		if real != "" {
			ctx = engine.WithImpersonator(ctx, real)
		}
		if bound {
			ctx = engine.WithBoundCredential(ctx)
		}
		if apiKey {
			ctx = engine.WithAPIKey(ctx)
		}
		if mcpMethod != "" {
			ctx = engine.WithMCP(ctx, mcpMethod)
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, userKey, u)))
	})
}

// impersonated is what the session sid of real is impersonating; a zero
// value when it impersonates nobody. An administrator who has lost the role
// since gets the session back as their own.
func (s *Server) impersonated(r *http.Request, sid, real string) engine.Impersonation {
	if real == "" {
		return engine.Impersonation{}
	}
	imp := s.E.SessionImpersonation(r.Context(), sid)
	if imp.User == "" {
		return imp
	}
	if !s.E.MayImpersonate(r.Context(), real, imp.Tenant) {
		if err := s.E.StopImpersonation(r.Context(), sid, real, imp.User); err != nil {
			s.E.Log.Warn("could not end an impersonation", "user", real, "err", err)
		}
		return engine.Impersonation{}
	}
	return imp
}

// RequireAdminAPIKey guards administrative handlers (the MCP HTTP transport):
// only an `Authorization: token key:secret` header is accepted — never a
// session cookie — and the key must belong to Admin or a user with
// the System Manager role.
func (s *Server) RequireAdminAPIKey(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := r.Header.Get("Authorization")
		if !strings.HasPrefix(strings.ToLower(h), "token ") {
			s.writeErr(w, r, cerr.Auth("This endpoint requires an API key (Authorization: token key:secret)"))
			return
		}
		u, keySpace, err := s.E.APIKeyOwner(r.Context(), strings.TrimSpace(h[6:]))
		if err != nil {
			s.writeErr(w, r, err)
			return
		}
		if u == "" || u == "Guest" {
			s.writeErr(w, r, cerr.Auth("Invalid API key"))
			return
		}
		// A tenant's System Manager administers that tenant, not the site:
		// what sits behind this guard runs code and SQL as the operator. A
		// key of the platform space's, held by someone with a row there.
		if keySpace != "" {
			s.writeErr(w, r, cerr.Permission("This endpoint is for the platform's own users"))
			return
		}
		if op, err := s.E.CanEnterTenants(r.Context(), u); err != nil {
			s.writeErr(w, r, err)
			return
		} else if !op {
			s.writeErr(w, r, cerr.Permission("This endpoint is for the platform's own users"))
			return
		}
		roles, err := s.E.NewCtx(engine.WithTenant(r.Context(), ""), u).RolesOf(u)
		if err != nil {
			s.writeErr(w, r, err)
			return
		}
		if u != "Admin" && !containsFold(roles, "System Manager") {
			s.writeErr(w, r, cerr.Permission("This endpoint requires the System Manager role"))
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey, u)))
	})
}

// requireLogin rejects anonymous requests: these endpoints expose data of
// workspaces, reports, events and document history (B05).
func (s *Server) requireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user(r) == "Guest" {
			s.writeErr(w, r, cerr.Auth("Sign in to continue"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Usr string `json:"usr"`
		Pwd string `json:"pwd"`
	}
	if err := readJSON(r, &body); err != nil {
		s.writeErr(w, r, err)
		return
	}
	if body.Usr == "" {
		body.Usr, body.Pwd = r.FormValue("usr"), r.FormValue("pwd")
	}
	sid, err := s.E.Login(r.Context(), body.Usr, body.Pwd, engine.LoginFrom{
		IP:        clientIP(r),
		UserAgent: r.UserAgent(),
	})
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.signedIn(w, r, sid, "")
}

// signedIn answers a sign-in that opened the session sid: the cookie, and
// where the desk should land — a Website User's home is a portal (OPS-10),
// read in the space the session landed in (#167). redirect is where the
// sign-in was asked from, "" for nowhere in particular.
func (s *Server) signedIn(w http.ResponseWriter, r *http.Request, sid, redirect string) {
	http.SetCookie(w, s.sessionCookie(r, sid))
	home := "/app"
	if u, _ := s.E.UserFromSession(r.Context(), sid); u != "" {
		r = r.WithContext(s.E.LoginSpace(r.Context(), sid))
		s.rememberTenant(w, r, s.E.SessionTenant(r.Context(), sid).Tenant)
		s.dropLang(r, u)
		home = s.homeFor(r, u, redirect)
	}
	writeJSON(w, 200, map[string]any{"data": map[string]any{"ok": true, "home": home}})
}

// sessionCookie carries the session, and its lifetime is the policy's, not a
// number written here: the SQL row and the cookie used to hold two copies of
// "30 days" that nothing kept in step.
func (s *Server) sessionCookie(r *http.Request, sid string) *http.Cookie {
	return &http.Cookie{
		Name: "sid", Value: sid, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.secureCookie(r),
		MaxAge:   int(s.E.Cfg.Auth.SessionTTL().Seconds()),
	}
}

// secureCookie decides whether the session cookie may travel over plain HTTP.
// Always-on would break `ddcore dev`, which serves http; always-off is a
// production mistake nobody notices. So: what the site said, or else whether
// this request — or the site's own public URL — is already https.
func (s *Server) secureCookie(r *http.Request) bool {
	if v := s.E.Cfg.Auth.SecureCookie; v != nil {
		return *v
	}
	return r.TLS != nil ||
		strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") && s.E.Cfg.TrustProxy ||
		strings.HasPrefix(s.E.Cfg.SiteURL, "https://")
}

// realIP is middleware.RealIP with one header in front of it: the one a
// deployment names (clientIPHeader), read first. Behind Cloudflare and an inner
// proxy, X-Real-IP holds Cloudflare's address and X-Forwarded-For starts with
// whatever the client sent, while CF-Connecting-IP is the visitor, overwritten
// by Cloudflare. A request without a valid address there (one that reached the
// inner proxy directly) gets chi's order: True-Client-IP, X-Real-IP,
// X-Forwarded-For.
func realIP(header string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		fallback := middleware.RealIP(next)
		if header == "" {
			return fallback
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			v, _, _ := strings.Cut(r.Header.Get(header), ",")
			if ip := net.ParseIP(strings.TrimSpace(v)); ip != nil {
				r.RemoteAddr = ip.String()
				next.ServeHTTP(w, r)
				return
			}
			fallback.ServeHTTP(w, r)
		})
	}
}

// clientIP is who to hold responsible for a request. X-Forwarded-For is only
// believed when a proxy we control is known to set it: otherwise any client
// can claim any address, and a throttle keyed on the address becomes a way to
// lock out a stranger. middleware.RealIP has already rewritten RemoteAddr when
// TrustProxy is on, so reading it here is enough either way.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if ck, err := r.Cookie("sid"); err == nil {
		s.E.Logout(r.Context(), ck.Value)
	}
	// The attributes have to match the cookie being replaced — a browser keys
	// a cookie by name, domain and path, and treats a mismatch as a different
	// cookie it has no reason to delete.
	expired := s.sessionCookie(r, "")
	expired.MaxAge = -1
	http.SetCookie(w, expired)
	writeJSON(w, 200, map[string]any{"data": map[string]any{"ok": true}})
}

// ------------------------------------------------------------------ boot & meta

// loginPage is what the sign-in screen offers before anyone signs in. The
// notice is the operator's own sentence and goes out as written, not as a
// catalogue key. Empty fields are left out so the desk tests for presence.
func mapBoot(m config.MapTiles) map[string]any {
	m = m.WithDefaults()
	return map[string]any{"tileUrl": m.TileURL, "attribution": m.Attribution}
}

func loginPage(l config.LoginPage, auth config.AuthPolicy, sso []config.OIDCProvider, credentials []map[string]any, tenancy bool) map[string]any {
	// id and label only: the issuer and the client id are not secrets, but
	// nothing on the sign-in screen needs them either
	providers := []map[string]any{}
	for _, p := range sso {
		providers = append(providers, map[string]any{"id": p.ID, "label": p.Label})
	}
	out := map[string]any{"password": auth.AllowPasswordLogin(), "providers": providers, "credentials": credentials}
	if ec := auth.EmailCode; ec.Enabled {
		out["emailCode"] = map[string]any{"ttlMinutes": int(ec.TTL().Minutes()), "length": ec.CodeLength()}
	}
	if len(credentials) > 0 {
		// a credential provider asks for the organization only on a site with tenants
		out["tenancy"] = tenancy
	}
	if l.Notice != "" {
		out["notice"] = l.Notice
	}
	if l.DemoUser != "" && l.DemoPassword != "" {
		out["demoUser"], out["demoPassword"] = l.DemoUser, l.DemoPassword
	}
	return out
}

// boot is the desk's and the portal's first call. Every builder reads c.St,
// the one state this request captured, so a reload in the middle cannot hand
// back the site of one load and the DocTypes of the next.
func (s *Server) boot(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, func(c *engine.Ctx) (any, error) {
		roles, _ := c.Roles()
		// before the site block: a user's own language changes c.Lang, and
		// the payload below already comes back in it
		userDoc := s.userBoot(c, r)
		site, err := s.siteBoot(c, r)
		if err != nil {
			return nil, err
		}
		if c.User != "Guest" && c.Sid != "" {
			s.rememberTenant(w, r, c.Tenant)
		}
		if userDoc == nil && c.User != "Guest" && c.Tenant != "" {
			// a platform user inside a tenant: the account is not a document
			// of that tenant, but the desk still needs a name to show
			userDoc = map[string]any{"id": c.User, "full_name": c.User, "user_type": "System User"}
		}
		// the languages the site serves, with the same autonyms the
		// User.language picker carries (applyLanguageOptions) — the desk's
		// profile screen needs them and User is a System Manager doctype, so
		// borrowing its meta is not an option for the person whose language it is
		var langs []map[string]any
		for _, l := range c.St.I18n.Langs() {
			langs = append(langs, map[string]any{"code": l, "label": engine.LanguageName(l)})
		}
		out := map[string]any{
			"user": c.User, "roles": roles, "userDoc": userDoc, "lang": c.Lang, "langs": langs,
			"portals": portalsFor(c), "portalIncludes": portalIncludeApps(c.St), "site": site, "loaded": c.St.Loaded.UnixMilli(),
		}
		if c.ImpersonatedBy != "" {
			out["impersonatedBy"] = s.impersonatorBoot(c)
		}
		if c.IsWebsiteUser() {
			// a Website User sees the portals and nothing of the desk: not its
			// apps, workspaces, DocTypes or reports (OPS-10)
			// the collections stay, empty, so code shared with the desk reads
			// them without a guard
			out["apps"], out["workspaces"], out["doctypes"], out["reports"] = []any{}, []any{}, map[string]any{}, map[string]any{}
			out["deskLinks"] = []any{}
			out["website"] = true
			return out, nil
		}
		doctypes, virtuals := doctypesBoot(c)
		reports := reportsBoot(c, roles)
		workspaces, denied := workspacesBoot(c, roles, doctypes, reports)
		var apps []map[string]any
		for _, name := range c.St.AppOrder() {
			a := c.St.Snap.Apps[name]
			apps = append(apps, map[string]any{"name": a.Name, "title": c.T(a.Title), "desk": a.Desk, "hasDeskInclude": len(deskIncludes(a)) > 0})
		}
		out["apps"], out["workspaces"], out["doctypes"], out["virtuals"], out["reports"] = apps, workspaces, doctypes, virtuals, reports
		// what the apps put in the sidebar's footer, whatever workspace is open (#204)
		out["deskLinks"] = c.St.DeskLinks(c.Space(), c.Lang, doctypes, reports)
		if len(workspaces) == 0 && denied {
			out["workspacesDenied"] = true
		}
		return out, nil
	})
}

// impersonatorBoot names the administrator behind an impersonation, for the
// banner that lets them stop. Their account may be in another space than the
// user they impersonate, so it is read across spaces.
func (s *Server) impersonatorBoot(c *engine.Ctx) map[string]any {
	name := c.ImpersonatedBy
	_ = s.E.System(c.Ctx, func(q db.Querier) error {
		return q.QueryRow(c.Ctx, `SELECT coalesce(nullif(full_name, ''), id) FROM tab_user WHERE id = $1`, c.ImpersonatedBy).Scan(&name)
	})
	return map[string]any{"id": c.ImpersonatedBy, "full_name": name}
}

func (s *Server) userBoot(c *engine.Ctx, r *http.Request) map[string]any {
	if c.User == "Guest" {
		return nil
	}
	userDoc, _ := c.GetValues("User", c.User, []string{"id", "full_name", "language", "user_type"})
	// the only place that reads User.language: cache it here so langFor
	// never has to touch the database, and honour it now
	if l, _ := userDoc["language"].(string); l != "" && c.St.I18n.HasLang(l) {
		if r.Header.Get("X-Lang") == "" {
			c.Lang = l
		}
		s.E.Cache.Set(engine.UserKey("lang:", c.Tenant, c.User), l, langCacheTTL)
	}
	return userDoc
}

func (s *Server) siteBoot(c *engine.Ctx, r *http.Request) (map[string]any, error) {
	st, cfg := c.St, s.E.Cfg
	// the one string in this block a reader actually sees, so it is a
	// catalogue key like any other label; a title with no translation comes
	// back as itself, which is already English
	name := c.T(st.SiteTitle())
	brand, err := c.Brand()
	if err != nil {
		return nil, err
	}
	if c.User == "Guest" {
		brand, _ = s.E.SignInBrand(c.Ctx, st, cookieTenant(r))
	}
	site := map[string]any{
		"name": name, "currency": cfg.Currency,
		// which app's `desk.home` and `desk.logo` stand for the site is
		// the same choice as whose title names it, so it is made beside it
		"home": st.SiteDesk("home"), "logo": st.SiteDesk("logo"),
		// and so is its look (#128), with the tenant's over it: the shell
		// wears the look of the tenant this browser last worked in, and the
		// desk applies the one the session really has
		"brand": brandBoot(brand, siteLetter(st, name)),
		// the server resolves the precision and the rule and the desk
		// reads them: two independent derivations that "should" agree
		// is the bug nobody finds until a JPY invoice is off by a yen
		"currencyPrecision": s.E.CurrencyPrecision(), "rounding": cfg.Rounding.String(),
		"timezone": cfg.Timezone, "dev": cfg.Dev, "scheduler": cfg.Scheduler, "version": engine.Version,
		"login": loginPage(cfg.Login, cfg.Auth, cfg.OIDC, credentialProvidersBoot(c), cfg.Tenancy), "maintenance": s.maintenanceBoot(r),
		// where a Geolocation's map draws its tiles from: the browser
		// fetches them, the server never does
		"map": mapBoot(cfg.Map),
		// the desk's Feedback item: a signed-in desk user only, which a
		// Website User's boot never is
		"feedback": cfg.Feedback.On() && c.User != "Guest" && !c.IsWebsiteUser(),
		// its "Fill in with AI" button: the same users, on a site whose AI is on
		"feedbackAssist": cfg.Feedback.AssistOn(cfg.AI) && c.User != "Guest" && !c.IsWebsiteUser(),
	}
	// the space the request works in, on a site with tenancy; absent
	// without it, so the desk draws nothing about tenants there
	tb, err := c.TenantBoot()
	if err != nil {
		return nil, err
	}
	if tb != nil {
		site["tenant"] = tb
	}
	return site, nil
}

// doctypesBoot is the DocTypes the reader may read, and every virtual
// DocType's sources, readable or not: a Link to one holds "<Source>:<id>",
// and the desk sends it on to the source document even for a reader who
// cannot list the union itself (DAT-07).
func doctypesBoot(c *engine.Ctx) (doctypes map[string]any, virtuals map[string][]string) {
	doctypes, virtuals = map[string]any{}, map[string][]string{}
	reg := c.St.Meta
	for _, n := range reg.Names() {
		d := reg.DocTypes[n]
		if d.IsChild {
			continue
		}
		if d.IsVirtual() {
			for _, src := range d.Virtual.Sources {
				virtuals[n] = append(virtuals[n], src.DocType)
			}
		}
		// a DocType this space may not even read (#105) is not shown at
		// all: no menu entry, no search palette row, no Link to it
		if c.SpaceRefuses(d) {
			continue
		}
		if ok, _ := c.HasPermission(n, "read", nil); ok {
			doctypes[n] = map[string]any{"label": c.DocTypeLabel(d), "app": d.App, "icon": d.Icon, "module": d.Module, "titleField": d.TitleField, "translateId": d.TranslateID, "linkSubtitle": d.LinkSubtitle}
		}
	}
	return doctypes, virtuals
}

// reportsBoot is the reports the reader's roles open, in this space.
func reportsBoot(c *engine.Ctx, roles []string) map[string]any {
	reports := map[string]any{}
	for n, rep := range c.St.Snap.Reports {
		if ref, _ := rep["refDoctype"].(string); ref != "" && c.SpaceRefusesName(ref) {
			continue
		}
		if allowed(rep["roles"], roles) {
			reports[n] = map[string]any{"label": c.T(orStr(rep["label"], n)), "refDoctype": rep["refDoctype"], "app": rep["app"]}
		}
	}
	return reports
}

// workspacesBoot is this space's workspaces the reader's roles open, sorted;
// denied is whether one of them was refused, so the desk tells "nobody
// declared one" from "none is yours" (#120).
func workspacesBoot(c *engine.Ctx, roles []string, doctypes, reports map[string]any) (workspaces []map[string]any, denied bool) {
	st := c.St
	space := c.Space()
	for _, ws := range st.Snap.Workspaces {
		// the platform's and the tenants' items, each in its own space
		if ws = st.WorkspaceForSpace(ws, space); ws == nil {
			continue
		}
		if !allowed(ws["roles"], roles) {
			denied = true
			continue
		}
		// and of it only what the reader may open: the doctypes and
		// reports above, so an entry never leads to a DocType the desk
		// was not told of (#131)
		ws = engine.WorkspaceForReader(ws, doctypes, reports)
		workspaces = append(workspaces, st.TranslateStringMap(ws, c.Lang))
	}
	sortWorkspaces(workspaces, c.Lang)
	return workspaces, denied
}

func allowed(rolesAny any, userRoles []string) bool {
	list, ok := rolesAny.([]any)
	if !ok || len(list) == 0 {
		return true
	}
	for _, r := range list {
		rs := fmt.Sprint(r)
		if rs == "*" {
			return true
		}
		for _, ur := range userRoles {
			if ur == rs {
				return true
			}
		}
	}
	return false
}

func orStr(v any, d string) string {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return d
}

func (s *Server) getMeta(w http.ResponseWriter, r *http.Request) {
	s.runCached(w, r, func(c *engine.Ctx) (any, error) {
		return s.doctypeMeta(c, urlParam(r, "doctype"))
	})
}

// doctypeMeta is a DocType's meta as the user is given it: translated, with
// its child tables, the user's permissions and the field levels they read
// and write.
func (s *Server) doctypeMeta(c *engine.Ctx, name string) (any, error) {
	st := c.St
	d, err := st.DocType(name)
	if err != nil {
		return nil, err
	}
	if !d.IsChild {
		if err := c.SpaceRefusal(d); err != nil {
			return nil, err
		}
	}
	if ok, _ := c.HasPermission(d.Name, "read", nil); !ok && !d.IsChild {
		return nil, cerr.Permission("No permission for {0}", d.Label)
	}
	childMeta := map[string]*meta.DocType{}
	for _, tf := range d.TableFields() {
		cd, _ := st.DocType(tf.OptionsString())
		childMeta[tf.OptionsString()] = st.TranslateDocType(cd, c.Lang)
	}
	linkTitles := map[string]string{}
	for _, f := range d.Fields {
		if f.Fieldtype == "Link" {
			if t, ok := st.Meta.Get(f.OptionsString()); ok && t.TitleField != "" {
				linkTitles[f.OptionsString()] = t.TitleField
			}
		}
	}
	for _, tf := range d.TableFields() {
		if child, ok := st.Meta.Get(tf.OptionsString()); ok {
			for _, cf := range child.Fields {
				if cf.Fieldtype == "Link" {
					if t, ok := st.Meta.Get(cf.OptionsString()); ok && t.TitleField != "" {
						linkTitles[cf.OptionsString()] = t.TitleField
					}
				}
			}
		}
	}
	// permissions and series are computed from the canonical DocType; the
	// payload carries the translated copy.
	// the field levels this user reads and writes; they apply to the
	// children too, whose fields are judged by this DocType's rows
	readLevels, writeLevels := c.FieldAccess(d).Levels()
	fieldLevels := map[string]any{"read": readLevels, "write": writeLevels}
	return map[string]any{"doctype": st.TranslateDocType(d, c.Lang), "children": childMeta, "permissions": c.Permissions(d), "fieldLevels": fieldLevels, "series": engine.SeriesOptions(d), "linkTitles": linkTitles}, nil
}

func (s *Server) translations(w http.ResponseWriter, r *http.Request) {
	lang := r.URL.Query().Get("lang")
	if lang == "" {
		lang = s.langFor(r)
	}
	w.Header().Set("Vary", "X-Lang")
	writeJSON(w, 200, map[string]any{"data": s.E.Current().I18n.Catalogue(lang)})
}

// ------------------------------------------------------------------ resources

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, func(c *engine.Ctx) (any, error) {
		q := r.URL.Query()
		filters, orFilters, err := queryFilters(r)
		if err != nil {
			return nil, err
		}
		fields, err := queryFields(r)
		if err != nil {
			return nil, err
		}
		limit, err := listLimit(q.Get("limit"))
		if err != nil {
			return nil, err
		}
		start, _ := strconv.Atoi(q.Get("start"))
		return s.listDocs(c, listReq{
			Doctype: urlParam(r, "doctype"), Filters: filters, OrFilters: orFilters, Fields: fields,
			OrderBy: q.Get("order_by"), GroupBy: q.Get("group_by"), Limit: limit, Start: start,
			WithCount: q.Get("with_count") != "", WithTitles: q.Get("with_titles") != "",
		})
	})
}

// listReq is a list's arguments, however they arrived: the query string of
// GET /api/resource/<DocType>, or a tool call of the users' MCP.
type listReq struct {
	Doctype            string
	Filters, OrFilters any
	Fields             []string
	OrderBy, GroupBy   string
	Limit, Start       int
	WithCount          bool
	WithTitles         bool
}

// listDocs is what a list answers, for REST and the users' MCP alike: the
// rows the user may read, Password columns blanked, with the count and the
// link titles when asked for.
func (s *Server) listDocs(c *engine.Ctx, q listReq) (any, error) {
	if err := s.referenceGuard(c, q.Doctype, q.Filters); err != nil {
		return nil, err
	}
	rows, err := c.GetList(q.Doctype, engine.ListArgs{Filters: q.Filters, OrFilters: q.OrFilters, Fields: q.Fields, OrderBy: q.OrderBy, Limit: q.Limit, Start: q.Start, GroupBy: q.GroupBy})
	if err != nil {
		return nil, err
	}
	var docs []engine.Doc
	ld, _ := c.St.DocType(q.Doctype)
	for _, r := range rows {
		// a Password column never leaves through a list either
		engine.RedactPassword(ld, engine.Doc(r))
		docs = append(docs, engine.Doc(r))
	}
	titles := c.ResolveLinkTitles(q.Doctype, docs...)
	if q.WithCount {
		n, err := s.countDocs(c, q.Doctype, q.Filters, q.OrFilters)
		if err != nil {
			return nil, err
		}
		return map[string]any{"rows": rows, "count": n, "titles": titles}, nil
	}
	if q.WithTitles {
		return map[string]any{"rows": rows, "titles": titles}, nil
	}
	return rows, nil
}

// listLimit reads a list's `limit`: left out, a page of 20; 0, every row that
// matches, as on the server (#101) — a bulk action needs all of them, and a
// page it took for the whole would act on part of the rows without a word.
func listLimit(v string) (int, error) {
	if v == "" {
		return 20, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, cerr.Validation("limit must be 0 (every row) or a positive number, not {0}", v)
	}
	return n, nil
}

func (s *Server) count(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, func(c *engine.Ctx) (any, error) {
		filters, orFilters, err := queryFilters(r)
		if err != nil {
			return nil, err
		}
		return s.countDocs(c, urlParam(r, "doctype"), filters, orFilters)
	})
}

// countDocs is how many rows of doctype the user may read match the filters.
func (s *Server) countDocs(c *engine.Ctx, doctype string, filters, orFilters any) (int64, error) {
	if err := s.referenceGuard(c, doctype, filters); err != nil {
		return 0, err
	}
	return c.Count(doctype, filters, orFilters)
}

func (s *Server) get(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, func(c *engine.Ctx) (any, error) {
		return s.getDocOut(c, urlParam(r, "doctype"), urlParam(r, "id"))
	})
}

// getDocOut is one document as the user may read it, with its workflow
// state and the titles of its links.
func (s *Server) getDocOut(c *engine.Ctx, doctype, id string) (any, error) {
	doc, err := c.GetDoc(doctype, id)
	if err != nil {
		return nil, err
	}
	return s.docOut(c, doctype, doc, outWorkflow|outTitles)
}

// childGuard refuses direct mutation of a child doctype through the generic
// resource API (B02): a row only exists inside its parent document and must
// go through the parent's lifecycle, hooks and permissions.
func childGuard(c *engine.Ctx, doctype string) error {
	d, err := c.St.DocType(doctype)
	if err != nil {
		return err
	}
	if d.IsChild {
		return cerr.Validation("{0} is a child table: edit it through the parent document", d.Label)
	}
	if d.IsVirtual() {
		return cerr.Validation("{0} is a virtual DocType and cannot be written", d.Label)
	}
	return nil
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, func(c *engine.Ctx) (any, error) {
		var body engine.Doc
		if err := readJSON(r, &body); err != nil {
			return nil, err
		}
		return s.createDoc(c, urlParam(r, "doctype"), body)
	})
}

// createDoc inserts a document of doctype from a client's values, where a
// client may create one: never a child row, a virtual DocType's or one the
// application creates alone (allowCreate: false).
func (s *Server) createDoc(c *engine.Ctx, dt string, body map[string]any) (any, error) {
	if err := childGuard(c, dt); err != nil {
		return nil, err
	}
	if d, err := c.St.DocType(dt); err == nil && !d.Creatable() {
		return nil, cerr.Permission("{0} is created by the application, not directly", c.DocTypeLabel(d))
	}
	doc, err := c.NewDoc(dt, body)
	if err != nil {
		return nil, err
	}
	return redacted(s, c, dt)(c.Insert(doc, engine.SaveOpts{}))
}

func (s *Server) update(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, func(c *engine.Ctx) (any, error) {
		var body engine.Doc
		if err := readJSON(r, &body); err != nil {
			return nil, err
		}
		return s.updateDoc(c, urlParam(r, "doctype"), urlParam(r, "id"), body)
	})
}

// updateDoc applies a client's values over the stored document and saves it.
func (s *Server) updateDoc(c *engine.Ctx, dt, id string, body map[string]any) (any, error) {
	if err := childGuard(c, dt); err != nil {
		return nil, err
	}
	doc, err := c.GetDoc(dt, id)
	if err != nil {
		return nil, err
	}
	mergeBody(c, dt, doc, body)
	return redacted(s, c, dt)(c.Save(doc, engine.SaveOpts{}))
}

func (s *Server) remove(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, func(c *engine.Ctx) (any, error) {
		return s.deleteDoc(c, urlParam(r, "doctype"), urlParam(r, "id"))
	})
}

// deleteDoc deletes a document a client may delete; a linked one is refused.
func (s *Server) deleteDoc(c *engine.Ctx, dt, id string) (any, error) {
	if err := childGuard(c, dt); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, c.Delete(dt, id, false, false)
}

// docMethod: submit, cancel, amend, rename, merge_preview, delete_preview or a controller method.
func (s *Server) docMethod(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, func(c *engine.Ctx) (any, error) {
		var args map[string]any
		if err := readJSON(r, &args); err != nil {
			return nil, err
		}
		return s.runDocMethod(c, urlParam(r, "doctype"), urlParam(r, "id"), urlParam(r, "method"), args)
	})
}

// runDocMethod runs an action on one document — submit, cancel, save, amend,
// rename, merge_preview, delete_preview — or a method its controller declares, with args.
func (s *Server) runDocMethod(c *engine.Ctx, dt, name, m string, args map[string]any) (any, error) {
	if err := childGuard(c, dt); err != nil {
		return nil, err
	}
	if args == nil {
		args = map[string]any{}
	}
	switch m {
	case "submit", "cancel", "save":
		doc, err := c.GetDoc(dt, name)
		if err != nil {
			return nil, err
		}
		if body, ok := args["doc"].(map[string]any); ok {
			mergeBody(c, dt, doc, body)
		}
		switch m {
		case "submit":
			return redacted(s, c, dt)(c.Submit(doc))
		case "cancel":
			return redacted(s, c, dt)(c.Cancel(doc))
		}
		return redacted(s, c, dt)(c.Save(doc, engine.SaveOpts{}))
	case "amend":
		return redacted(s, c, dt)(c.Amend(dt, name))
	case "rename":
		nn, _ := args["id"].(string)
		return c.RenameOrMerge(dt, name, nn, args["merge"] == true)
	case "merge_preview":
		into, _ := args["id"].(string)
		return c.PreviewMerge(dt, name, into)
	case "delete_preview":
		return c.PreviewDelete(dt, name)
	case "run_method":
		m, _ = args["method"].(string)
		delete(args, "method")
	}
	d, err := c.St.DocType(dt)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(d.Methods, m) {
		return nil, cerr.NotFound("Method {0} does not exist on {1}", m, dt)
	}
	doc, err := c.GetDoc(dt, name)
	if err != nil {
		return nil, err
	}
	rt, err := c.RT()
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(args)
	res, err := rt.RunMethod(dt, m, doc.JSON(), b)
	if err != nil {
		return nil, err
	}
	// the method saw the whole document; the client sees what it may read, with
	// the parts of a GET: the desk loads this document into the form
	var out engine.Doc
	if len(res.Doc) > 0 && json.Unmarshal(res.Doc, &out) == nil && out != nil {
		shown, err := s.docOut(c, dt, out, outWorkflow|outTitles)
		if err != nil {
			return nil, err
		}
		return map[string]any{"result": res.Result, "doc": shown}, nil
	}
	return map[string]any{"result": res.Result, "doc": res.Doc}, nil
}

// method calls a whitelisted function: app.dir.file.fn
//
// Whatever follows the method's path ("/pix" on a URL a provider extends
// before calling it) is the method's only when it opted in with pathTail: it
// then reads it, percent-decoded, as ctx.request.pathTail. Any other method
// does not exist at a sub-path, as before.
func (s *Server) method(w http.ResponseWriter, r *http.Request) {
	path := urlParam(r, "path")
	tail := urlParam(r, "*")
	opts, err := s.whitelisted(path)
	if err == nil && tail != "" && opts["pathTail"] != true {
		err = cerr.NotFound("Method {0} does not exist or is not whitelisted", path)
	}
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if user(r) == "Guest" && opts["allowGuest"] != true {
		s.writeErr(w, r, cerr.Auth("Sign in to continue"))
		return
	}
	if ms, ok := opts["methods"].([]any); ok && len(ms) > 0 {
		var allow []string
		for _, m := range ms {
			allow = append(allow, strings.ToUpper(fmt.Sprint(m)))
		}
		if !slices.Contains(allow, r.Method) {
			w.Header().Set("Allow", strings.Join(allow, ", "))
			s.writeErr(w, r, cerr.MethodNotAllowed("Method {0} accepts only {1}", path, strings.Join(allow, ", ")))
			return
		}
	}
	// The body is read once, before the transaction opens: the handler gets it
	// as sent (a signature covers those bytes, not their re-serialization) and
	// the parsed args are derived from the same copy.
	var body []byte
	if r.Method != "GET" && r.Body != nil {
		var err error
		if body, err = io.ReadAll(io.LimitReader(r.Body, 20<<20)); err != nil {
			s.writeErr(w, r, err)
			return
		}
	}
	args := map[string]any{}
	if r.Method == "GET" {
		for k, v := range r.URL.Query() {
			args[k] = v[0]
		}
	} else if len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, &args); err != nil {
			// A JSON caller that sends garbage gets told. Anything else (a
			// form post, a signed webhook in another format) is legitimate:
			// the handler reads rawBody and args stays empty.
			if strings.Contains(r.Header.Get("Content-Type"), "json") {
				s.writeErr(w, r, cerr.Validation("Invalid JSON: {0}", err))
				return
			}
			args = map[string]any{}
		}
	}
	req := map[string]any{"rawBody": string(body), "headers": requestHeaders(r)}
	if opts["pathTail"] == true {
		req["pathTail"] = tail
	}
	call := func(c *engine.Ctx) (any, error) {
		b, _ := json.Marshal(args)
		res, err := c.CallWhitelisted(path, b)
		if err != nil {
			return nil, err
		}
		return res, nil
	}
	if raw, ok := opts["raw"].(map[string]any); ok {
		ct, _ := raw["contentType"].(string)
		s.runRaw(w, r, ct, req, call)
		return
	}
	out, msgs, err := s.execute(r, req, call)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, response{Data: out, Messages: msgs})
}

// whitelisted is the options of the function at path, which a client may
// call only when it is exported with whitelisted().
func (s *Server) whitelisted(path string) (map[string]any, error) {
	opts, ok := s.E.Current().Whitelisted(path)
	if !ok {
		return nil, cerr.NotFound("Method {0} does not exist or is not whitelisted", path)
	}
	return opts, nil
}

// treeChildren serves one level of a hierarchy (DAT-07): `?parent=` empty asks
// for the roots. `?search=` asks instead for the nodes matching a text, with
// their ancestors. The engine reads through the ordinary list path, so this adds
// no permission surface of its own.
func (s *Server) treeChildren(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, func(c *engine.Ctx) (any, error) {
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		fields, err := queryFields(r)
		if err != nil {
			return nil, err
		}
		return c.TreeChildren(urlParam(r, "doctype"), q.Get("parent"),
			engine.TreeArgs{Limit: limit, Fields: fields, OrderBy: q.Get("order_by"), Search: q.Get("search")})
	})
}

func (s *Server) linkSearch(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, func(c *engine.Ctx) (any, error) {
		filters, err := queryJSON(r, "filters")
		if err != nil {
			return nil, err
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		// titleField: the Link's linkTitleField, a column some Link declares
		return c.LinkSearchTitled(r.URL.Query().Get("doctype"), r.URL.Query().Get("titleField"), r.URL.Query().Get("txt"), filters, limit)
	})
}

func (s *Server) globalSearch(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, func(c *engine.Ctx) (any, error) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		return c.GlobalSearch(r.URL.Query().Get("txt"), limit)
	})
}

// renderMarkdown renders a Markdown source the way print will. It reads no
// document and writes nothing, so a signed-in user is all it asks for.
func (s *Server) renderMarkdown(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, func(c *engine.Ctx) (any, error) {
		var body struct {
			Text string `json:"text"`
		}
		if err := readJSON(r, &body); err != nil {
			return nil, err
		}
		const maxMarkdown = 256 << 10
		if len(body.Text) > maxMarkdown {
			return nil, cerr.Validation("The text is too long to preview")
		}
		return map[string]string{"html": richtext.Markdown(body.Text)}, nil
	})
}

// linkTitles answers {key: {id: title}}. A key is a DocType, or
// "<DocType>|<field>" for the titles a Link with a linkTitleField shows
// (meta.LinkTitleKey): the POST body's keys, or the GET's doctype and
// titleField.
func (s *Server) linkTitles(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, func(c *engine.Ctx) (any, error) {
		if r.Method == "POST" {
			var body map[string][]string
			if err := readJSON(r, &body); err == nil && len(body) > 0 {
				out := map[string]map[string]string{}
				for key, names := range body {
					dt, field, _ := strings.Cut(key, "|")
					m, err := c.LinkTitlesBy(dt, field, names)
					if err == nil && len(m) > 0 {
						out[key] = m
					}
				}
				return out, nil
			}
		}
		dt := r.URL.Query().Get("doctype")
		field := r.URL.Query().Get("titleField")
		idsStr := r.URL.Query().Get("ids")
		var names []string
		if idsStr != "" {
			names = strings.Split(idsStr, ",")
		}
		m, err := c.LinkTitlesBy(dt, field, names)
		if err != nil {
			return nil, err
		}
		return map[string]map[string]string{meta.LinkTitleKey(dt, field): m}, nil
	})
}

// referenceFields maps the doctypes whose rows only describe another
// document — their visibility follows the referenced document (B04).
var referenceFields = map[string][2]string{
	"Comment": {"reference_doctype", "reference_id"},
	"Version": {"ref_doctype", "doc_id"},
}

// requireDocRead checks the user may read doctype/name.
func (s *Server) requireDocRead(c *engine.Ctx, doctype, name string) error {
	if doctype == "" || name == "" {
		return cerr.Permission("Provide the reference document")
	}
	_, err := c.GetDoc(doctype, name)
	return err
}

// referenceGuard refuses a listing of Comment/Version that does not pin a
// single referenced document the user may read (B04).
func (s *Server) referenceGuard(c *engine.Ctx, doctype string, filters any) error {
	pair, ok := referenceFields[doctype]
	if !ok {
		return nil
	}
	if c.User == "Admin" || c.IgnorePermissions() {
		return nil
	}
	if c.HasRole("System Manager") {
		perms, err := c.UserPermissions()
		if err != nil {
			return err
		}
		if len(perms) == 0 {
			return nil
		}
	}
	fs, err := db.ParseFilters(filters)
	if err != nil {
		return cerr.Validation("Invalid filters: {0}", err)
	}
	var refDoctype, refName string
	for _, f := range fs {
		if f.Op != "=" && f.Op != "==" {
			continue
		}
		switch f.Field {
		case pair[0]:
			refDoctype = fmt.Sprint(f.Value)
		case pair[1]:
			refName = fmt.Sprint(f.Value)
		}
	}
	if refDoctype == "" || refName == "" {
		return cerr.Permission("Filter {0} by {1} and {2}", doctype, pair[0], pair[1])
	}
	return s.requireDocRead(c, refDoctype, refName)
}

func (s *Server) comments(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, func(c *engine.Ctx) (any, error) {
		if err := s.requireDocRead(c, urlParam(r, "doctype"), urlParam(r, "id")); err != nil {
			return nil, err
		}
		return c.GetList("Comment", engine.ListArgs{Filters: map[string]any{"reference_doctype": urlParam(r, "doctype"), "reference_id": urlParam(r, "id")}, Fields: []string{"id", "owner", "creation", "modified", "content", "comment_type"}, OrderBy: "creation asc", Limit: 200})
	})
}

func (s *Server) versions(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, func(c *engine.Ctx) (any, error) {
		if err := s.requireDocRead(c, urlParam(r, "doctype"), urlParam(r, "id")); err != nil {
			return nil, err
		}
		return c.GetList("Version", engine.ListArgs{Filters: map[string]any{"ref_doctype": urlParam(r, "doctype"), "doc_id": urlParam(r, "id")}, Fields: []string{"id", "owner", "creation", "data"}, OrderBy: "creation desc", Limit: 50})
	})
}

// ------------------------------------------------------------------ reports & workspace

func (s *Server) report(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, func(c *engine.Ctx) (any, error) {
		// `?meta=1` answers the meta alone: the report page reads the filters
		// and their defaults before the first run, and execute({}) could
		// refuse the empty filters and leave the page with none to set (#173).
		if r.URL.Query().Get("meta") == "1" {
			return s.runReport(c, urlParam(r, "name"), nil, true)
		}
		filters, err := queryJSON(r, "filters")
		if err != nil {
			return nil, err
		}
		return s.runReport(c, urlParam(r, "name"), filters, false)
	})
}

// runReport runs a report for the user with filters, or with metaOnly
// answers its meta alone: the report's roles and its refDoctype's `report`
// permission decide whether they may.
func (s *Server) runReport(c *engine.Ctx, name string, filters any, metaOnly bool) (any, error) {
	rep, ok := c.St.Snap.Reports[name]
	if !ok {
		return nil, cerr.NotFound("Report {0} does not exist", name)
	}
	roles, _ := c.Roles()
	if !allowed(rep["roles"], roles) && c.User != "Admin" {
		return nil, cerr.Permission("No permission for report {0}", name)
	}
	if ref, _ := rep["refDoctype"].(string); ref != "" {
		// the report's code runs as the caller and may read with
		// permissions ignored: not on a DocType this space may not read
		if d, err := c.St.DocType(ref); err == nil {
			if err := c.SpaceRefusal(d); err != nil {
				return nil, err
			}
		}
		if ok, err := c.HasPermission(ref, "report", nil); err != nil {
			return nil, err
		} else if !ok {
			return nil, cerr.Permission("No report permission on {0}", ref)
		}
	}
	// the report's own label and its filters' labels come from the
	// snapshot; the result's columns come from execute(), which already
	// went through _() inside the runtime.
	m := c.St.TranslateStringMap(rep, c.Lang)
	// Taking the result out as a file follows the same `export`
	// permission a list does; a report with no refDoctype has no doctype
	// to ask, so running it is the only gate there is.
	m["canExport"] = true
	if ref, _ := rep["refDoctype"].(string); ref != "" {
		ok, err := c.HasPermission(ref, "export", nil)
		if err != nil {
			return nil, err
		}
		m["canExport"] = ok
	}
	if metaOnly {
		return map[string]any{"meta": m, "result": nil}, nil
	}
	if filters == nil {
		filters = map[string]any{}
	}
	rt, err := c.RT()
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(filters)
	res, err := rt.RunReport(name, b)
	if err != nil {
		return nil, err
	}
	return map[string]any{"meta": m, "result": res}, nil
}

func (s *Server) numberCard(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, func(c *engine.Ctx) (any, error) {
		wsName, cardName := urlParam(r, "name"), urlParam(r, "card")
		ws, err := s.workspace(c, wsName)
		if err != nil {
			return nil, err
		}
		cards, _ := ws["numberCards"].([]any)
		for _, cAny := range cards {
			card, _ := cAny.(map[string]any)
			if card["name"] != cardName || !c.St.InSpace(card, c.Space()) {
				continue
			}
			if dt, ok := card["doctype"].(string); ok && dt != "" {
				if ok, err := c.HasPermission(dt, "read", nil); err != nil {
					return nil, err
				} else if !ok {
					return nil, cerr.Permission("No permission for {0}", dt)
				}
				agg := orStr(card["aggregate"], "count")
				field := "count(*) as value"
				if strings.HasPrefix(agg, "sum:") {
					field = "sum(" + strings.TrimPrefix(agg, "sum:") + ") as value"
				}
				rows, err := c.GetList(dt, engine.ListArgs{Filters: card["filters"], Fields: []string{field}})
				if err != nil {
					return nil, err
				}
				var v any = 0
				if len(rows) > 0 && rows[0]["value"] != nil {
					v = rows[0]["value"]
				}
				return map[string]any{"value": v, "aggregate": agg}, nil
			}
			if err := requireRefRead(c, card); err != nil {
				return nil, err
			}
			rt, err := c.RT()
			if err != nil {
				return nil, err
			}
			return rt.NumberCard(wsName, cardName)
		}
		return nil, cerr.NotFound("Card {0} does not exist", cardName)
	})
}

func (s *Server) chart(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, func(c *engine.Ctx) (any, error) {
		wsName, chartName := urlParam(r, "name"), urlParam(r, "chart")
		ws, err := s.workspace(c, wsName)
		if err != nil {
			return nil, err
		}
		charts, _ := ws["charts"].([]any)
		for _, chAny := range charts {
			if ch, _ := chAny.(map[string]any); ch["name"] == chartName {
				if err := requireRefRead(c, ch); err != nil {
					return nil, err
				}
				break
			}
		}
		rt, err := c.RT()
		if err != nil {
			return nil, err
		}
		return rt.Chart(wsName, chartName)
	})
}

// requireRefRead checks read on the DocType a card or chart method() declares
// it reads (`refDoctype`). The method runs as the caller with no DocType check
// of its own, so a declared refDoctype is what keeps its numbers from users
// the workspace roles let in but the DocType does not.
func requireRefRead(c *engine.Ctx, item map[string]any) error {
	ref, _ := item["refDoctype"].(string)
	if ref == "" {
		return nil
	}
	ok, err := c.HasPermission(ref, "read", nil)
	if err != nil {
		return err
	}
	if !ok {
		return cerr.Permission("No permission for {0}", ref)
	}
	return nil
}

// workspace resolves a workspace and checks the user holds one of its roles
// (B05): hiding the link in the boot payload is not authorisation.
func (s *Server) workspace(c *engine.Ctx, name string) (map[string]any, error) {
	ws, ok := c.St.Snap.Workspaces[name]
	if !ok || !c.St.InSpace(ws, c.Space()) {
		return nil, cerr.NotFound("Workspace {0} does not exist", name)
	}
	roles, err := c.Roles()
	if err != nil {
		return nil, err
	}
	if !allowed(ws["roles"], roles) && c.User != "Admin" {
		return nil, cerr.Permission("No permission for workspace {0}", name)
	}
	return ws, nil
}

// enterTenant puts the session of a platform user in a tenant, or back in the
// platform space with an empty one. The desk reloads afterwards: everything
// it holds was read in the space it just left.
func (s *Server) enterTenant(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Tenant string `json:"tenant"`
	}
	if err := readJSON(r, &body); err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.run(w, r, func(c *engine.Ctx) (any, error) {
		if err := c.EnterTenant(body.Tenant); err != nil {
			return nil, err
		}
		return map[string]any{"tenant": body.Tenant}, nil
	})
}

// impersonate makes the session work as another user from the next request
// on; the answer says where that user lands.
func (s *Server) impersonate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		User   string `json:"user"`
		Tenant string `json:"tenant"`
	}
	if err := readJSON(r, &body); err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.run(w, r, func(c *engine.Ctx) (any, error) {
		if err := c.StartImpersonation(body.User, body.Tenant); err != nil {
			return nil, err
		}
		ck, _ := r.Cookie("sid")
		space := engine.WithTenant(r.Context(), s.E.SessionImpersonation(r.Context(), ck.Value).Tenant)
		return map[string]any{"user": body.User, "home": s.homeFor(r.WithContext(space), body.User, "")}, nil
	})
}

// stopImpersonating returns the session to the administrator. The request
// arrives as the impersonated user, which is why it reads the administrator
// from the context instead of running a ctx.
func (s *Server) stopImpersonating(w http.ResponseWriter, r *http.Request) {
	real := engine.ImpersonatorFrom(r.Context())
	ck, err := r.Cookie("sid")
	if real == "" || err != nil {
		s.writeErr(w, r, cerr.Validation("You are not impersonating anyone"))
		return
	}
	target := user(r)
	if err := s.E.StopImpersonation(r.Context(), ck.Value, real, target); err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"data": map[string]any{"user": real, "impersonated": target}})
}

// ------------------------------------------------------------------ events (SSE)

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "SSE not supported", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	tenant, _ := engine.TenantFrom(r.Context())
	ch := s.E.Events.SubscribeIn(user(r), tenant, s.eventAuthorizer(r.Context(), user(r)))
	defer s.E.Events.Unsubscribe(ch)
	hello := map[string]any{}
	if re := s.E.ReloadError(); re != nil {
		hello["reloadError"] = re
	}
	b, _ := json.Marshal(hello)
	fmt.Fprintf(w, "event: hello\ndata: %s\n\n", b)
	fl.Flush()
	tick := time.NewTicker(25 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		case ev, ok := <-ch:
			if !ok {
				return
			}
			b, _ := json.Marshal(ev.Payload)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Name, b)
			fl.Flush()
		}
	}
}

// eventAuthorizer decides whether an SSE subscriber may see events about a
// doctype (B20). The answer is cached for a minute per user/document because
// document-level scopes can differ within a doctype.
func (s *Server) eventAuthorizer(ctx context.Context, u string) engine.Authorizer {
	return func(doctype, name string) bool {
		// the tenant is part of the question only for a platform user, who
		// may be in any; everyone else is in one, and the user names it. The
		// user stays first: it is the prefix a change of roles or scopes drops.
		key := fmt.Sprintf("evperm:%s:%s:%s", u, doctype, name)
		if tenant, _ := engine.TenantFrom(ctx); tenant != "" {
			key = fmt.Sprintf("evperm:%s:%s:%s:@%s", u, doctype, name, tenant)
		}
		if v, ok := s.E.Cache.Get(key); ok {
			return v.(bool)
		}
		allowed := false
		if err := s.E.Run(ctx, u, func(c *engine.Ctx) error {
			if name == "" {
				ok, err := c.HasPermission(doctype, "read", nil)
				allowed = ok
				return err
			}
			_, err := c.GetDoc(doctype, name)
			allowed = err == nil
			return nil
		}); err != nil {
			return false
		}
		s.E.Cache.Set(key, allowed, time.Minute)
		return allowed
	}
}

// ------------------------------------------------------------------ files

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	website := s.isWebsiteUser(r, user(r))
	if website && !s.portalLimit(w, r, "upload", s.E.Cfg.Portal.Uploads()) {
		return
	}
	s.run(w, r, func(c *engine.Ctx) (any, error) {
		if c.User == "Guest" {
			return nil, cerr.Auth("Sign in to upload files")
		}
		max := s.MaxUpload
		if max <= 0 {
			max = engine.DefaultMaxUpload
		}
		if website && s.E.Cfg.Portal.MaxUploadBytes() < max {
			max = s.E.Cfg.Portal.MaxUploadBytes()
		}
		r.Body = http.MaxBytesReader(w, r.Body, max)
		if err := r.ParseMultipartForm(max); err != nil {
			return nil, cerr.Validation("Invalid upload: {0}", err)
		}
		f, hdr, err := r.FormFile("file")
		if err != nil {
			return nil, cerr.Validation("Missing file field")
		}
		defer f.Close()
		docID, err := c.UploadTarget(r.FormValue("doctype"), r.FormValue("doc_id"), r.FormValue("fieldname"))
		if err != nil {
			return nil, err
		}
		return c.StoreFile(engine.NewFile{Doctype: r.FormValue("doctype"), ID: docID, Field: r.FormValue("fieldname"),
			Name: hdr.Filename, ContentType: hdr.Header.Get("Content-Type"), Size: hdr.Size,
			Private: r.FormValue("is_private") != "0" || website}, f)
	})
}

// serveUpload hands out user files as downloads, never as active content.
// Only images, PDFs and audio recordings are displayed in place.
func (s *Server) serveUpload(w http.ResponseWriter, r *http.Request) {
	key, ok := storage.KeyFromURL(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	name := path.Base(key)
	ext := strings.ToLower(path.Ext(name))
	_, audio := storage.AudioTypes[ext]
	inline := ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".gif" || ext == ".webp" || ext == ".pdf" || audio
	public := strings.HasPrefix(key, "public/")
	// ?w= asks for a thumbnail of a public image; on any other file it is
	// ignored, so a helper may pass whatever an Attach field holds (#154)
	if q := r.URL.Query(); public && thumbExts[ext] && q.Has("w") {
		width, ok := thumbWidth(q.Get("w"))
		if !ok {
			http.Error(w, "w must be one of "+thumbWidthList(), http.StatusBadRequest)
			return
		}
		served, err := s.serveThumb(w, r, key, width)
		if errors.Is(err, storage.ErrNotFound) {
			http.NotFound(w, r)
			return
		} else if err != nil {
			s.writeErr(w, r, err)
			return
		}
		if served {
			return
		}
	}
	err := s.E.Storage().Serve(w, r, key, storage.Serving{Name: name, Inline: inline, Public: public})
	if errors.Is(err, storage.ErrNotFound) {
		http.NotFound(w, r)
	} else if err != nil {
		s.writeErr(w, r, err)
	}
}

// fileInfo describes one upload — its original name, size and type — to
// whoever may read it. File itself is owner-only, so a colleague reading the
// document could not ask /api/resource/File; the rule here is the one
// privateFile applies to the bytes.
func (s *Server) fileInfo(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, func(c *engine.Ctx) (any, error) {
		if c.User == "Guest" {
			return nil, cerr.Auth("Sign in to continue")
		}
		fields := append([]string{"file_name", "file_size", "content_type", "creation"}, engine.FilePermFields...)
		f, err := c.GetValues("File", map[string]any{"file_url": r.URL.Query().Get("url")}, fields)
		if err != nil {
			return nil, err
		}
		if !c.CanReadFile(f) {
			return nil, cerr.Permission("No permission for this file")
		}
		return map[string]any{"file_name": f["file_name"], "file_size": f["file_size"], "content_type": f["content_type"],
			"creation": f["creation"], "owner": f["owner"]}, nil
	})
}

// privateFile serves a private upload only to users who may read the
// document it is attached to (or its owner / System Manager when detached).
func (s *Server) privateFile(w http.ResponseWriter, r *http.Request) {
	if user(r) == "Guest" {
		s.writeErr(w, r, cerr.Auth("Sign in to continue"))
		return
	}
	allowed := false
	err := s.E.Run(r.Context(), user(r), func(c *engine.Ctx) error {
		f, err := c.GetValues("File", map[string]any{"file_url": r.URL.Path}, engine.FilePermFields)
		if err != nil || f == nil {
			return err
		}
		allowed = c.CanReadFile(f)
		return nil
	})
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if !allowed {
		s.writeErr(w, r, cerr.Permission("No permission for this file"))
		return
	}
	s.serveUpload(w, r)
}

// ------------------------------------------------------------------ app assets & desk

func deskIncludes(a *engine.AppMeta) []string   { return includes(a.Desk) }
func portalIncludes(a *engine.AppMeta) []string { return includes(a.Portal) }

// includes reads the `include` list of a defineApp block (desk, portal).
func includes(block map[string]any) []string {
	var out []string
	if inc, ok := block["include"].([]any); ok {
		for _, i := range inc {
			out = append(out, fmt.Sprint(i))
		}
	}
	return out
}

// portalIncludeApps names, in load order, the apps that ship client code to the portal.
func portalIncludeApps(st *engine.State) []string {
	out := []string{}
	for _, name := range st.AppOrder() {
		if a := st.Snap.Apps[name]; a != nil && len(portalIncludes(a)) > 0 {
			out = append(out, name)
		}
	}
	return out
}

// appAsset serves compiled client code:
//
//	/assets/apps/<app>/forms/<doctype_snake>.js  – form script
//	/assets/apps/<app>/desk.js                    – app-wide desk includes
//	/assets/apps/<app>/portal.js                  – app-wide portal includes
//	/assets/apps/<app>/static/*                   – files under <app>/public
func (s *Server) appAsset(w http.ResponseWriter, r *http.Request) {
	appName := urlParam(r, "app")
	rest := chi.URLParam(r, "*")
	st := s.E.Current()
	app := st.App(appName)
	if app.Name == "" {
		http.NotFound(w, r)
		return
	}
	if strings.HasPrefix(rest, "static/") {
		p := filepath.Join(app.Dir, "public", strings.TrimPrefix(rest, "static/"))
		http.ServeFile(w, r, p)
		return
	}
	key := "asset:" + appName + "/" + rest
	if !s.E.Cfg.Dev {
		if v, ok := s.E.Cache.Get(key); ok {
			serveJS(w, v.(string))
			return
		}
	}
	var code string
	var err error
	switch {
	case rest == "desk.js":
		code, err = buildInclude(app, deskIncludes(st.Snap.Apps[app.Name]), "desk")
	case rest == "portal.js":
		code, err = buildInclude(app, portalIncludes(st.Snap.Apps[app.Name]), "portal")
	case strings.HasPrefix(rest, "forms/") && strings.HasSuffix(rest, ".js"):
		snake := strings.TrimSuffix(strings.TrimPrefix(rest, "forms/"), ".js")
		// the desk names the script after the DocType; the file may be named
		// after the DocType's own .doctype.ts instead, so resolve through it
		files := js.ListFiles(app, ".form.ts")
		var entry string
		for name, d := range st.Meta.DocTypes {
			if meta.Snake(name) == snake {
				entry = engine.FormScript(files, d)
				break
			}
		}
		if entry == "" {
			for _, f := range files {
				if strings.HasSuffix(f, "/"+snake+".form.ts") || f == snake+".form.ts" {
					entry = f
				}
			}
		}
		if entry == "" {
			code = "export {};"
		} else {
			code, err = js.BuildClient(app, entry)
		}
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		w.Header().Set("Content-Type", "application/javascript")
		w.WriteHeader(500)
		fmt.Fprintf(w, "console.error(%q);", err.Error())
		return
	}
	s.E.Cache.Set(key, code, 0)
	serveJS(w, code)
}

// buildInclude bundles an app's include list (desk or portal) through a
// generated .ddcore/<kind>.entry.ts that imports every file.
func buildInclude(app js.App, inc []string, kind string) (string, error) {
	if len(inc) == 0 {
		return "export {};", nil
	}
	// includes are relative to the app dir and the entry lives in .ddcore/, hence ../
	var b strings.Builder
	for _, f := range inc {
		fmt.Fprintf(&b, "import %q;\n", "../"+strings.TrimPrefix(f, "./"))
	}
	tmp := filepath.Join(app.Dir, ".ddcore")
	os.MkdirAll(tmp, 0o755)
	if err := os.WriteFile(filepath.Join(tmp, kind+".entry.ts"), []byte(b.String()), 0o644); err != nil {
		return "", err
	}
	return js.BuildClient(app, ".ddcore/"+kind+".entry.ts")
}

func serveJS(w http.ResponseWriter, code string) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	io.WriteString(w, code)
}

// deskHandler serves the SPA: static files when they exist, index.html otherwise.
func (s *Server) deskHandler(w http.ResponseWriter, r *http.Request) {
	if s.Desk == nil {
		http.Error(w, "desk not built: run `make desk`, or use the API", 404)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		s.writeErr(w, r, cerr.NotFound("Route {0} does not exist", r.URL.Path))
		return
	}
	p := strings.TrimPrefix(r.URL.Path, "/")
	if p == "" {
		p = "index.html"
	}
	// index.html is the shell: it skips the static branch so the language is
	// stamped below instead of going out as a file.
	if p == "index.html" {
		// fall through to the shell below
	} else if f, err := s.Desk.Open(p); err == nil {
		st, _ := f.Stat()
		f.Close()
		if st != nil && !st.IsDir() {
			if strings.HasPrefix(p, "_app/immutable/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			http.FileServer(http.FS(s.Desk)).ServeHTTP(w, r)
			return
		}
	}
	data, err := fs.ReadFile(s.Desk, "index.html")
	if err != nil {
		http.Error(w, "index.html ausente", 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Vary", "Accept-Language, Cookie, X-Lang")
	lang := s.langFor(r)
	st := s.E.Current()
	w.Write(withBrand(withHTMLLang(data, lang), st, s.shellBrand(w, r, st), st.I18n.T(lang, st.SiteTitle())))
}

// withHTMLLang stamps lang into the shell's <html lang="en">. Browsers decide
// whether to offer a translation from that attribute on the first response,
// before the desk has booted and could correct it itself.
func withHTMLLang(page []byte, lang string) []byte {
	return bytes.Replace(page, []byte(`<html lang="en"`), []byte(`<html lang="`+html.EscapeString(lang)+`"`), 1)
}

// mergeBody applies a client's copy of a document over the stored one. A
// secret field comes back null because redacted blanked it on the way out:
// taking that null as "clear it" erased User.password_hash on every desk save
// of a User. A null secret therefore keeps the stored value; a new one is still
// applied.
func mergeBody(c *engine.Ctx, doctype string, doc engine.Doc, body map[string]any) {
	d := c.St.Meta.DocTypes[doctype]
	for k, v := range body {
		if k == "id" || k == "doctype" || k == "owner" || k == "creation" || engine.IsInternalKey(k) {
			continue
		}
		if v == nil && d != nil && engine.IsRedactedField(d, k) {
			continue
		}
		doc[k] = v
	}
}

// redacted blanks Password fields on a document heading back to a client. It
// takes the (doc, err) pair straight from an engine call so a handler cannot
// accidentally return the unredacted one.
func redacted(s *Server, c *engine.Ctx, doctype string) func(engine.Doc, error) (any, error) {
	return func(doc engine.Doc, err error) (any, error) {
		if err != nil {
			return nil, err
		}
		return s.docOut(c, doctype, doc, outWorkflow)
	}
}

// docOutParts selects the optional steps of docOut.
type docOutParts uint8

const (
	// outWorkflow attaches "_workflow" (state and available actions).
	outWorkflow docOutParts = 1 << iota
	// outTitles resolves the titles of the document's links.
	outTitles
)

// enrichPerm attaches "_perm", the actions the acting user may do to this
// document, which the desk draws its form from (#211). A document not saved
// yet (an amendment) has none, and a child row follows its parent.
func enrichPerm(c *engine.Ctx, doctype string, doc engine.Doc) error {
	if doc == nil {
		return nil
	}
	// one a client sent back is not an answer
	delete(doc, "_perm")
	d, err := c.St.DocType(doctype)
	if err != nil {
		return err
	}
	if d.IsChild || !d.IsSingle && doc["__islocal"] == true {
		return nil
	}
	doc["_perm"] = c.DocPermissions(d, doc)
	return nil
}

// docOut readies a document for the client: it adds the user's permissions on
// it and the computed fields, then redacts what the user may not read. parts
// adds the steps an endpoint offers beyond that. The single-document endpoints all end here, so a new one gets
// redaction by construction.
func (s *Server) docOut(c *engine.Ctx, doctype string, doc engine.Doc, parts docOutParts) (any, error) {
	if err := enrichPerm(c, doctype, doc); err != nil {
		return nil, err
	}
	if parts&outWorkflow != 0 {
		if err := s.enrichWorkflow(c, doctype, doc); err != nil {
			return nil, err
		}
	}
	if err := c.LoadComputed(doctype, doc); err != nil {
		return nil, err
	}
	shown, err := c.RedactDoc(doctype, doc)
	if err != nil {
		return nil, err
	}
	// after the redaction: the titles are keyed by the linked id, so one of a
	// field the user may not read would give its value away
	if parts&outTitles != 0 {
		c.ResolveLinkTitles(doctype, shown)
	}
	return shown, nil
}
