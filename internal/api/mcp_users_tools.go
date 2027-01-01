package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jrvidotti/ddcore/internal/cerr"
	"github.com/jrvidotti/ddcore/internal/engine"
	"github.com/jrvidotti/ddcore/internal/toolargs"
)

// usersMCPTools registers the users' MCP tools, each on the function its REST
// endpoint calls.
func (s *Server) usersMCPTools(srv *mcp.Server, r *http.Request) {
	usersTool(s, srv, r, "whoami", "Who this connection is signed in as, and on a site with tenancy the space its calls work in (tenant.id, \"\" for the platform space) and the other tenants the user may name with the X-Tenant header or ?tenant=<slug> on the connector's URL.",
		func(c *engine.Ctx, _ struct{}) (any, error) {
			out := map[string]any{"user": c.User, "full_name": c.User, "signed_in_with": engine.MCPSignIn(c.Ctx)}
			if u, err := c.GetValues("User", c.User, []string{"full_name"}); err == nil && u != nil && u["full_name"] != "" && u["full_name"] != nil {
				out["full_name"] = u["full_name"]
			}
			tb, err := c.TenantBoot()
			if err != nil || tb == nil {
				return out, err
			}
			out["tenant"] = tb
			return out, nil
		})

	usersTool(s, srv, r, "list_doctypes", "Lists the DocTypes the user may read (GET /api/boot's doctypes): name, label, module, app.",
		func(c *engine.Ctx, _ struct{}) (any, error) {
			doctypes, _ := doctypesBoot(c)
			return sortedEntries(doctypes, func(n string) bool {
				d, err := c.St.DocType(n)
				return err == nil && d.MCPReachable()
			}), nil
		})

	usersTool(s, srv, r, "get_doctype", "A DocType's meta as GET /api/meta/<doctype> gives it to the user: fields (translated), child tables, the user's permissions and the field levels they read and write.",
		func(c *engine.Ctx, in struct {
			Doctype string `json:"doctype"`
		}) (any, error) {
			if err := mcpReach(c, in.Doctype); err != nil {
				return nil, err
			}
			return s.doctypeMeta(c, in.Doctype)
		})

	usersTool(s, srv, r, "list_docs", "Lists documents the user may read, as GET /api/resource/<doctype>. filters: "+toolargs.FiltersDescription+" or_filters the same, any of them matching. fields accepts aggregates like \"count(id) as n\" with group_by. limit defaults to 20; 0 is every row.",
		func(c *engine.Ctx, in struct {
			Doctype   string           `json:"doctype"`
			Filters   toolargs.Filters `json:"filters,omitempty"`
			OrFilters toolargs.Filters `json:"or_filters,omitempty"`
			Fields    []string         `json:"fields,omitempty"`
			OrderBy   string           `json:"order_by,omitempty" jsonschema:"e.g. \"modified desc\""`
			GroupBy   string           `json:"group_by,omitempty"`
			Limit     *int             `json:"limit,omitempty"`
			Start     int              `json:"start,omitempty"`
			WithCount bool             `json:"with_count,omitempty" jsonschema:"also answer how many rows match, beyond the page"`
		}) (any, error) {
			if err := mcpReach(c, in.Doctype); err != nil {
				return nil, err
			}
			limit, err := listLimit("")
			if in.Limit != nil {
				limit, err = listLimit(strconv.Itoa(*in.Limit))
			}
			if err != nil {
				return nil, err
			}
			filters, err := in.Filters.Value()
			if err != nil {
				return nil, cerr.Validation("Invalid filters: {0}", err.Error())
			}
			orFilters, err := in.OrFilters.Value()
			if err != nil {
				return nil, cerr.Validation("Invalid filters: {0}", err.Error())
			}
			return s.listDocs(c, listReq{
				Doctype: in.Doctype, Filters: filters, OrFilters: orFilters, Fields: in.Fields,
				OrderBy: in.OrderBy, GroupBy: in.GroupBy, Limit: limit, Start: in.Start, WithCount: in.WithCount,
			})
		})

	usersTool(s, srv, r, "get_doc", "Reads a document with its child tables, as GET /api/resource/<doctype>/<id>: fields the user may not read are left out.",
		func(c *engine.Ctx, in struct {
			Doctype string `json:"doctype"`
			ID      string `json:"id"`
		}) (any, error) {
			if err := mcpReach(c, in.Doctype); err != nil {
				return nil, err
			}
			return s.getDocOut(c, in.Doctype, in.ID)
		})

	usersTool(s, srv, r, "insert_doc", "Creates a document, as POST /api/resource/<doctype>: the application validates it. Child tables go in their field as arrays of rows.",
		func(c *engine.Ctx, in struct {
			Doctype string         `json:"doctype"`
			Values  map[string]any `json:"values"`
		}) (any, error) {
			if err := mcpReach(c, in.Doctype); err != nil {
				return nil, err
			}
			return s.createDoc(c, in.Doctype, in.Values)
		})

	usersTool(s, srv, r, "update_doc", "Changes fields of a document and saves it, as PUT /api/resource/<doctype>/<id>. Only the fields given change; a child table given replaces its rows.",
		func(c *engine.Ctx, in struct {
			Doctype string         `json:"doctype"`
			ID      string         `json:"id"`
			Values  map[string]any `json:"values"`
		}) (any, error) {
			if err := mcpReach(c, in.Doctype); err != nil {
				return nil, err
			}
			return s.updateDoc(c, in.Doctype, in.ID, in.Values)
		})

	usersTool(s, srv, r, "delete_doc", "Deletes a document, as DELETE /api/resource/<doctype>/<id>. A document other documents link to is refused, unless the link says what to do: some documents are deleted along with it (onDelete cascade), others lose the link (setNull).",
		func(c *engine.Ctx, in struct {
			Doctype string `json:"doctype"`
			ID      string `json:"id"`
		}) (any, error) {
			if err := mcpReach(c, in.Doctype); err != nil {
				return nil, err
			}
			return s.deleteDoc(c, in.Doctype, in.ID)
		})

	for _, action := range []struct{ name, method, desc string }{
		{"submit_doc", "submit", "Submits a draft of a submittable DocType (docstatus 0 → 1), as POST /api/resource/<doctype>/<id>/submit."},
		{"cancel_doc", "cancel", "Cancels a submitted document (docstatus 1 → 2), as POST /api/resource/<doctype>/<id>/cancel."},
	} {
		usersTool(s, srv, r, action.name, action.desc,
			func(c *engine.Ctx, in struct {
				Doctype string `json:"doctype"`
				ID      string `json:"id"`
			}) (any, error) {
				if err := mcpReach(c, in.Doctype); err != nil {
					return nil, err
				}
				return s.runDocMethod(c, in.Doctype, in.ID, action.method, nil)
			})
	}

	usersTool(s, srv, r, "call_method", "Calls a method as the user. With doctype and id: a method the DocType's controller declares, as POST /api/resource/<doctype>/<id>/<method>. Without: a function the application exports with whitelisted() (method is its path, app.dir.file.fn), as POST /api/method/<path> — refused unless whitelisted for the user's roles.",
		func(c *engine.Ctx, in struct {
			Method  string         `json:"method" jsonschema:"the controller method's name, or the whitelisted function's full path"`
			Args    map[string]any `json:"args,omitempty"`
			Doctype string         `json:"doctype,omitempty"`
			ID      string         `json:"id,omitempty"`
		}) (any, error) {
			// REST refuses a POST while the site is paused, before any app
			// code runs; a method is a POST there, and its code may write
			// outside any document
			if st := s.E.Maintenance(c.Ctx); st.Enabled && s.E.Cfg.EnforceMaintenance {
				return nil, engine.MaintenanceError(st)
			}
			if in.Doctype != "" {
				if err := mcpReach(c, in.Doctype); err != nil {
					return nil, err
				}
				return s.runDocMethod(c, in.Doctype, in.ID, in.Method, in.Args)
			}
			opts, err := s.whitelisted(in.Method)
			if err != nil {
				return nil, err
			}
			// a call through the MCP is a POST: a function that accepts
			// only other verbs is refused as REST refuses that POST
			if ms, ok := opts["methods"].([]any); ok && len(ms) > 0 {
				var allow []string
				for _, m := range ms {
					allow = append(allow, strings.ToUpper(fmt.Sprint(m)))
				}
				if !slices.Contains(allow, "POST") {
					return nil, cerr.MethodNotAllowed("Method {0} accepts only {1}", in.Method, strings.Join(allow, ", "))
				}
			}
			args := in.Args
			if args == nil {
				args = map[string]any{}
			}
			b, _ := json.Marshal(args)
			return c.CallWhitelisted(in.Method, b)
		})

	usersTool(s, srv, r, "list_reports", "Lists the reports the user's roles open: name, label, refDoctype.",
		func(c *engine.Ctx, _ struct{}) (any, error) {
			roles, err := c.Roles()
			if err != nil {
				return nil, err
			}
			return sortedEntries(reportsBoot(c, roles), func(n string) bool {
				ref, _ := c.St.Snap.Reports[n]["refDoctype"].(string)
				return ref == "" || mcpReach(c, ref) == nil
			}), nil
		})

	usersTool(s, srv, r, "run_report", "Runs a report, as GET /api/report/<name>: answers its meta (filters, columns) and its result. With meta_only, the meta alone — read it to learn the filters before running.",
		func(c *engine.Ctx, in struct {
			Name     string                 `json:"name"`
			Filters  toolargs.ReportFilters `json:"filters,omitempty"`
			MetaOnly bool                   `json:"meta_only,omitempty"`
		}) (any, error) {
			if rep, ok := c.St.Snap.Reports[in.Name]; ok {
				if ref, _ := rep["refDoctype"].(string); ref != "" {
					if err := mcpReach(c, ref); err != nil {
						return nil, err
					}
				}
			}
			m, err := in.Filters.Value()
			if err != nil {
				return nil, cerr.Validation("Invalid filters: {0}", err.Error())
			}
			var filters any // a nil map would reach the report as null
			if m != nil {
				filters = m
			}
			return s.runReport(c, in.Name, filters, in.MetaOnly)
		})
}
