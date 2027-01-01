package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jrvidotti/ddcore/internal/engine"
	"github.com/jrvidotti/ddcore/internal/toolargs"
)

// dataTools registers the tools that read and write documents, and the ones
// that run code against the site.
func (s *server) dataTools(srv *mcp.Server) {
	e := s.e

	addTool(srv, "get_doc", "Reads a document with its child tables.",
		func(ctx context.Context, in struct {
			Space
			Doctype string `json:"doctype"`
			ID      string `json:"id"`
		}) (any, error) {
			return s.docOp(ctx, in.Space, in.Doctype, func(c *engine.Ctx) (engine.Doc, error) {
				return c.GetDoc(in.Doctype, in.ID)
			})
		})

	addTool(srv, "list_docs", "Lists documents. filters: "+toolargs.FiltersDescription+" fields accepts aggregates like \"count(id) as n\".",
		func(ctx context.Context, in struct {
			Space
			Doctype string           `json:"doctype"`
			Filters toolargs.Filters `json:"filters,omitempty"`
			Fields  []string         `json:"fields,omitempty"`
			OrderBy string           `json:"order_by,omitempty"`
			Limit   int              `json:"limit,omitempty"`
			Start   int              `json:"start,omitempty"`
		}) (any, error) {
			var rows []map[string]any
			var note string
			if in.Limit == 0 {
				in.Limit = 20
			}
			filters, err := in.Filters.Value()
			if err != nil {
				return nil, fmt.Errorf("invalid filters: %w", err)
			}
			err = s.runIn(ctx, in.Space, func(c *engine.Ctx) error {
				var e error
				rows, e = c.GetList(in.Doctype, engine.ListArgs{Filters: filters, Fields: in.Fields, OrderBy: in.OrderBy, Limit: in.Limit, Start: in.Start})
				if e != nil {
					return e
				}
				d, err := c.St.DocType(in.Doctype)
				if err != nil {
					return err
				}
				for _, r := range rows {
					engine.RedactPassword(d, engine.Doc(r))
				}
				note = platformNote(c, in.Doctype)
				return nil
			})
			return noted{rows, note}, err
		})

	addTool(srv, "insert_doc", "Creates a document (running validate and the other hooks). Child tables go in their field as arrays.",
		func(ctx context.Context, in struct {
			Space
			Doctype string         `json:"doctype"`
			Values  map[string]any `json:"values"`
			Submit  bool           `json:"submit,omitempty" jsonschema:"insert already submitted (docstatus 1)"`
		}) (any, error) {
			return s.docOp(ctx, in.Space, in.Doctype, func(c *engine.Ctx) (engine.Doc, error) {
				d, err := c.NewDoc(in.Doctype, in.Values)
				if err != nil {
					return nil, err
				}
				if in.Submit {
					d["docstatus"] = 1
				}
				return c.Insert(d, engine.SaveOpts{})
			})
		})

	addTool(srv, "update_doc", "Updates fields of a document and saves (runs validate).",
		func(ctx context.Context, in struct {
			Space
			Doctype string         `json:"doctype"`
			ID      string         `json:"id"`
			Values  map[string]any `json:"values"`
		}) (any, error) {
			return s.docOp(ctx, in.Space, in.Doctype, func(c *engine.Ctx) (engine.Doc, error) {
				d, err := c.GetDoc(in.Doctype, in.ID)
				if err != nil {
					return nil, err
				}
				for k, v := range in.Values {
					if !engine.IsInternalKey(k) {
						d[k] = v
					}
				}
				return c.Save(d, engine.SaveOpts{})
			})
		})

	addTool(srv, "delete_doc", "Deletes a document (fails if linked, unless force=true). Documents whose link to it says onDelete cascade are deleted too, and setNull links are emptied.",
		func(ctx context.Context, in struct {
			Space
			Doctype string `json:"doctype"`
			ID      string `json:"id"`
			Force   bool   `json:"force,omitempty"`
		}) (any, error) {
			err := s.runIn(ctx, in.Space, func(c *engine.Ctx) error {
				return notFoundNote(c, in.Doctype, c.Delete(in.Doctype, in.ID, true, in.Force))
			})
			return "deleted", err
		})

	addTool(srv, "submit_doc", "Submits (docstatus 1) a submittable document.",
		func(ctx context.Context, in struct {
			Space
			Doctype string `json:"doctype"`
			ID      string `json:"id"`
		}) (any, error) {
			return s.docOp(ctx, in.Space, in.Doctype, func(c *engine.Ctx) (engine.Doc, error) {
				d, err := c.GetDoc(in.Doctype, in.ID)
				if err != nil {
					return nil, err
				}
				return c.Submit(d)
			})
		})

	addTool(srv, "cancel_doc", "Cancels (docstatus 2) a submitted document.",
		func(ctx context.Context, in struct {
			Space
			Doctype string `json:"doctype"`
			ID      string `json:"id"`
		}) (any, error) {
			return s.docOp(ctx, in.Space, in.Doctype, func(c *engine.Ctx) (engine.Doc, error) {
				d, err := c.GetDoc(in.Doctype, in.ID)
				if err != nil {
					return nil, err
				}
				return c.Cancel(d)
			})
		})

	addTool(srv, "call_method", "Calls a document controller method (doctype+id+method) or a whitelisted function (path app.dir.file.fn), as /api/method/<path> would. A function not exported with whitelisted() is refused; call it with eval (ddcore.callMethod(path, args)).",
		func(ctx context.Context, in struct {
			Space
			Doctype string         `json:"doctype,omitempty"`
			ID      string         `json:"id,omitempty"`
			Method  string         `json:"method" jsonschema:"controller method name, or the function's full path"`
			Args    map[string]any `json:"args,omitempty"`
		}) (any, error) {
			var out any
			b, _ := json.Marshal(in.Args)
			if in.Args == nil {
				b = []byte("{}")
			}
			err := s.runIn(ctx, in.Space, func(c *engine.Ctx) error {
				rt, err := c.RT()
				if err != nil {
					return err
				}
				if in.Doctype != "" {
					doc, err := c.GetDoc(in.Doctype, in.ID)
					if err != nil {
						return notFoundNote(c, in.Doctype, err)
					}
					res, err := rt.RunMethod(in.Doctype, in.Method, doc.JSON(), b)
					if err != nil {
						return err
					}
					var rdoc engine.Doc
					if json.Unmarshal(res.Doc, &rdoc) == nil && rdoc != nil {
						if rdoc, err = c.RedactDoc(in.Doctype, rdoc); err != nil {
							return err
						}
						out = map[string]any{"result": res.Result, "doc": rdoc}
						return nil
					}
					out = map[string]any{"result": res.Result, "doc": res.Doc}
					return nil
				}
				// The same contract as /api/method: a function not exported
				// with whitelisted() is refused here too; eval reaches the rest.
				res, err := c.CallWhitelisted(in.Method, b)
				out = res
				return err
			})
			return out, err
		})

	addTool(srv, "sql_query", "Read-only SELECT on Postgres (tables tab_<snake_case>; child tables have parent/parenttype/parentfield/idx). Params via $1, $2.",
		func(ctx context.Context, in struct {
			Space
			Query  string `json:"query"`
			Params []any  `json:"params,omitempty"`
		}) (any, error) {
			var rows []map[string]any
			var note string
			err := s.runIn(ctx, in.Space, func(c *engine.Ctx) error {
				var e error
				rows, e = c.SQL(in.Query, in.Params)
				note = platformNote(c, queryDoctypes(c, in.Query)...)
				return e
			})
			return noted{rows, note}, err
		})

	// eval alone builds its CallToolResult: a failure also carries the logs.
	mcp.AddTool(srv, &mcp.Tool{Name: "eval", Description: "Runs TypeScript/JS in the server runtime with the `ddcore` API available (e.g. ddcore.db.count(\"User\")). The transaction is rolled back unless commit=true. Returns the value of the last expression and the logs."},
		func(ctx context.Context, req *mcp.CallToolRequest, in struct {
			Space
			Code   string `json:"code"`
			Commit bool   `json:"commit,omitempty"`
		}) (*mcp.CallToolResult, any, error) {
			ctx, err := s.space(ctx, in.Space)
			if err != nil {
				return fail(err)
			}
			res, logs, err := e.Eval(ctx, in.Code, in.Commit)
			if err != nil {
				r, _, _ := fail(err)
				if len(logs) > 0 {
					r.Content = append(r.Content, &mcp.TextContent{Text: "logs:\n" + strings.Join(logs, "\n")})
				}
				return r, nil, nil
			}
			return text(map[string]any{"result": res, "logs": logs, "committed": in.Commit}), nil, nil
		})

	addTool(srv, "run_tests", "Runs the apps' *.test.ts (filter = a regex over name/file). Each test runs in a rolled-back transaction.",
		func(ctx context.Context, in struct {
			Filter string `json:"filter,omitempty"`
		}) (any, error) {
			// the tests' files go to a directory of their own, never the site's bucket (#174)
			dir, err := os.MkdirTemp("", "ddcore-test-files-")
			if err != nil {
				return nil, err
			}
			defer os.RemoveAll(dir)
			te, err := engine.New(ctx, testConfig(e).WithLocalFiles(dir))
			if err != nil {
				return nil, err
			}
			defer te.DB.Close()
			if _, err := te.Migrate(ctx, false); err != nil {
				return nil, err
			}
			results, err := te.RunTests(ctx, in.Filter, "")
			if err != nil {
				return nil, err
			}
			failed := 0
			for _, r := range results {
				if !r.OK {
					failed++
				}
			}
			return map[string]any{"total": len(results), "failed": failed, "results": results}, nil
		})

	addTool(srv, "get_logs", "The latest Error Log rows (job, scheduler and server errors).",
		func(ctx context.Context, in struct {
			Space
			Limit int `json:"limit,omitempty"`
		}) (any, error) {
			if in.Limit == 0 {
				in.Limit = 20
			}
			var rows []map[string]any
			err := s.runIn(ctx, in.Space, func(c *engine.Ctx) error {
				var e error
				rows, e = c.GetList("Error Log", engine.ListArgs{Fields: []string{"id", "creation", "method", "error", "request_id"}, OrderBy: "creation desc", Limit: in.Limit})
				return e
			})
			return rows, err
		})
}
