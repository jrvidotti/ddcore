package engine

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/jrvidotti/ddcore/internal/cerr"
	"github.com/jrvidotti/ddcore/internal/db"
	"github.com/jrvidotti/ddcore/internal/meta"
)

// A Link says what deleting its target does to the row that holds it
// (`onDelete`, #213). A delete therefore works on a set: the document asked
// for and every one that goes with it through a cascade. The set is closed
// first, each member checked and its onTrash run; then whatever a link still
// blocks refuses the whole; only then are links emptied and documents erased.
// A link between two members is no reason to refuse either.

// maxCascade bounds the documents one delete takes along. Each is loaded and
// runs its hooks in the one transaction, and an onTrash that keeps creating
// documents pointing at the one being deleted would otherwise never end.
const maxCascade = 10000

// deletion is one document of a delete.
type deletion struct {
	d     *meta.DocType
	id    string
	doc   Doc
	flags map[string]any
	// cause is the document whose delete brought this one along through a
	// cascade; nil for the one that was asked for.
	cause *deletion
}

// ref is how hooks and the audit trail name the document.
func (x *deletion) ref() map[string]any {
	return map[string]any{"doctype": x.d.Name, "id": x.id}
}

// deleteKey names a document under deletion, in the space that holds it.
type deleteKey struct{ tenant, doctype, id string }

func (c *Ctx) deleteKey(d *meta.DocType, id string) deleteKey {
	k := deleteKey{doctype: d.Name, id: id}
	if d.TenantOwned {
		k.tenant = c.Tenant
	}
	return k
}

// deletePlan is the set of documents one delete removes.
type deletePlan struct {
	c     *Ctx
	items []*deletion             // in the order they were reached; a cause comes first
	byID  map[[2]string]*deletion // the same, by DocType and id
	ids   map[string][]string
	refs  map[string][]refColumn
	// force leaves alone every link that would refuse the delete.
	force bool
	// foreign is told about a cascading link held by another tenant's
	// document, which a delete in the platform space does not take along.
	foreign func(r refColumn, row linkRow) error
}

func (c *Ctx) newDeletePlan(root *deletion, force bool) *deletePlan {
	return &deletePlan{c: c, force: force, items: []*deletion{root},
		byID: map[[2]string]*deletion{{root.d.Name, root.id}: root},
		ids:  map[string][]string{root.d.Name: {root.id}}, refs: map[string][]refColumn{}}
}

// deleteSet deletes root and what goes with it, or nothing at all.
func (c *Ctx) deleteSet(root *deletion, ignorePerms, force bool) error {
	o := c.owner()
	if o.deleting == nil {
		o.deleting = map[deleteKey]int{}
	}
	var marked []deleteKey
	mark := func(x *deletion) {
		k := c.deleteKey(x.d, x.id)
		o.deleting[k]++
		marked = append(marked, k)
	}
	defer func() {
		for _, k := range marked {
			if o.deleting[k]--; o.deleting[k] == 0 {
				delete(o.deleting, k)
			}
		}
	}()
	mark(root)
	if err := c.beginDelete(root, ignorePerms); err != nil {
		return err
	}
	p := c.newDeletePlan(root, force)
	p.foreign = func(r refColumn, row linkRow) error { return p.linkedFrom(root.d, r, row) }
	run := func() error {
		if err := p.collect(func(x *deletion) error {
			mark(x)
			x.flags = map[string]any{"cascadeFrom": x.cause.ref()}
			return c.beginDelete(x, true)
		}); err != nil {
			return err
		}
		if err := p.check(); err != nil {
			return err
		}
		if err := p.clearLinks(); err != nil {
			return err
		}
		// what hangs from a document goes before it, as it would by hand
		for i := len(p.items) - 1; i >= 0; i-- {
			x := p.items[i]
			if x.cause != nil {
				// an onTrash that ran after this one's may have deleted it
				if ok, err := c.idExists(x.d.Name, x.id); err != nil {
					return err
				} else if !ok {
					continue
				}
			}
			if err := c.eraseDoc(x); err != nil {
				return err
			}
		}
		return nil
	}
	if !slices.ContainsFunc(p.columns(root.d), func(r refColumn) bool { return r.field.DeleteRule() != meta.OnDeleteBlock }) {
		return run()
	}
	// several documents change: code that catches the refusal must not go on
	// with half of them gone
	return c.WithSavepoint(run)
}

// columns is every column whose link a delete of d has to answer for. A
// ToDo's reference goes with the document (coreRefs), so it is not one.
func (p *deletePlan) columns(d *meta.DocType) []refColumn {
	if r, ok := p.refs[d.Name]; ok {
		return r
	}
	r := p.c.linkColumns(d, func(other *meta.DocType, f *meta.Field) bool {
		return deletedWithReference(other.TableName(), f.OptionsString(), f.Fieldname)
	})
	p.refs[d.Name] = r
	return r
}

// each calls fn for every column with the given rule that may point at one of
// ids (by DocType), in a fixed order, seeing the rows of every space that can.
func (p *deletePlan) each(ids map[string][]string, rule string, fn func(d *meta.DocType, r refColumn, ids []string) error) error {
	names := make([]string, 0, len(ids))
	for n := range ids {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		d, err := p.c.St.DocType(n)
		if err != nil {
			return err
		}
		var cols []refColumn
		for _, r := range p.columns(d) {
			if r.field.DeleteRule() == rule {
				cols = append(cols, r)
			}
		}
		if len(cols) == 0 {
			continue
		}
		if err := p.c.acrossSpaces(d, func() error {
			for _, r := range cols {
				if err := fn(d, r, ids[n]); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

// perTenant reports whether the table's rows say which tenant they are of.
func (p *deletePlan) perTenant(d *meta.DocType) bool { return d.TenantKeyed() && p.c.Tenancy() }

// where selects the rows of r that point at one of ids and are not themselves
// part of the plan.
func (p *deletePlan) where(d *meta.DocType, r refColumn, ids []string, b *db.Builder) string {
	values := make([]string, len(ids))
	for i, id := range ids {
		values[i] = r.value(d, id)
	}
	s := fmt.Sprintf("%s = ANY(%s::text[])", db.Ident(r.field.Fieldname), b.Arg(values))
	if r.typeCol != "" {
		s += fmt.Sprintf(" AND %s = %s", db.Ident(r.typeCol), b.Arg(d.Name))
	}
	if d.TenantOwned && p.perTenant(r.doctype) {
		s += " AND tenant = " + b.Arg(p.c.Tenant)
	}
	return s + p.outside(r.doctype, b)
}

// outside leaves out the rows of d that go away with the plan: its documents,
// or the child rows of its documents.
func (p *deletePlan) outside(d *meta.DocType, b *db.Builder) string {
	var in []string
	if !d.IsChild {
		if ids := p.ids[d.Name]; len(ids) > 0 {
			in = append(in, fmt.Sprintf("id = ANY(%s::text[])", b.Arg(ids)))
		}
	} else {
		for name, ids := range p.ids {
			pd, ok := p.c.St.Meta.Get(name)
			if ok && slices.ContainsFunc(pd.TableFields(), func(f *meta.Field) bool { return f.OptionsString() == d.Name }) {
				in = append(in, fmt.Sprintf("(parenttype = %s AND parent = ANY(%s::text[]))", b.Arg(name), b.Arg(ids)))
			}
		}
	}
	if len(in) == 0 {
		return ""
	}
	s := "(" + strings.Join(in, " OR ") + ")"
	if p.perTenant(d) {
		s += " AND tenant = " + b.Arg(p.c.Tenant)
	}
	return " AND (" + s + ") IS NOT TRUE"
}

// linkRow is one row that points at a document of the plan.
type linkRow struct{ id, target, parent, parenttype, tenant string }

// rows reads up to limit of the rows of r that point at one of ids.
func (p *deletePlan) rows(d *meta.DocType, r refColumn, ids []string, limit int) ([]linkRow, error) {
	cols := "id, " + db.Ident(r.field.Fieldname) + " AS link_target"
	if r.doctype.IsChild {
		cols += ", parent, parenttype"
	}
	if p.perTenant(r.doctype) {
		cols += ", tenant"
	}
	var b db.Builder
	found, err := db.Select(p.c.Ctx, p.c.Q(), fmt.Sprintf("SELECT %s FROM %s WHERE %s ORDER BY id LIMIT %d",
		cols, db.Ident(r.doctype.TableName()), p.where(d, r, ids, &b), limit), b.Args...)
	if err != nil {
		return nil, err
	}
	out := make([]linkRow, len(found))
	for i, f := range found {
		out[i] = linkRow{id: db.Str(f["id"]), target: db.Str(f["link_target"]), parent: db.Str(f["parent"]),
			parenttype: db.Str(f["parenttype"]), tenant: db.Str(f["tenant"])}
		if r.virtual {
			out[i].target = strings.TrimPrefix(out[i].target, d.Name+meta.VirtualSep)
		}
	}
	return out, nil
}

// linkedFrom is the refusal of a delete over one row that points at d.
func (p *deletePlan) linkedFrom(d *meta.DocType, r refColumn, row linkRow) error {
	ref, refID := r.doctype.Name, row.id
	if r.doctype.IsChild {
		ref, refID = row.parenttype, row.parent
	}
	return cerr.LinkExists("{0} {1} is linked from {2} {3}", p.c.DocTypeLabel(d), row.target, ref, refID).WithTitleKey("Cannot delete")
}

// collect closes the plan over the cascading links. begin is called for each
// document before it joins; one that is gone by then is left out.
func (p *deletePlan) collect(begin func(x *deletion) error) error {
	c := p.c
	frontier, whole := p.ids, true
	for {
		var found []*deletion
		seen := map[deleteKey]bool{}
		err := p.each(frontier, meta.OnDeleteCascade, func(d *meta.DocType, r refColumn, ids []string) error {
			rows, err := p.rows(d, r, ids, maxCascade+1)
			if err != nil {
				return err
			}
			for _, row := range rows {
				if p.perTenant(r.doctype) && row.tenant != c.Tenant {
					if !p.force {
						if err := p.foreign(r, row); err != nil {
							return err
						}
					}
					continue
				}
				k := c.deleteKey(r.doctype, row.id)
				if seen[k] || c.owner().deleting[k] > 0 {
					continue // reached twice, or already on its way out
				}
				seen[k] = true
				found = append(found, &deletion{d: r.doctype, id: row.id, cause: p.byID[[2]string{d.Name, row.target}]})
			}
			return nil
		})
		if err != nil {
			return err
		}
		if len(found) == 0 {
			if whole {
				return nil
			}
			// an onTrash may have pointed something new at a document
			// whose links were already followed
			frontier, whole = p.ids, true
			continue
		}
		if len(p.items)+len(found) > maxCascade {
			root := p.items[0]
			return cerr.LinkExists("Deleting {0} {1} would delete more than {2} other documents; delete those first",
				c.DocTypeLabel(root.d), root.id, maxCascade).WithTitleKey("Cannot delete")
		}
		next := map[string][]string{}
		for _, x := range found {
			if err := begin(x); err != nil {
				if cerr.From(err).Type == "DoesNotExistError" {
					if ok, xerr := c.idExists(x.d.Name, x.id); xerr == nil && !ok {
						continue // an earlier onTrash deleted it
					}
				}
				return err
			}
			p.items = append(p.items, x)
			p.byID[[2]string{x.d.Name, x.id}] = x
			next[x.d.Name] = append(next[x.d.Name], x.id)
		}
		for n, ids := range next {
			p.ids[n] = append(slices.Clone(p.ids[n]), ids...)
		}
		frontier, whole = next, false
	}
}

// check refuses the delete for what still hangs from any document of the
// plan. Nothing has been emptied or erased yet.
func (p *deletePlan) check() error {
	// The self-referencing Link would already stop a tree node with children,
	// but with the generic "is linked from" message, which reads as if some
	// other record were in the way. It does not yield to force either: forcing
	// it would leave the children pointing at nothing, and their next save
	// would fail on the missing link.
	if nodes, err := p.nodesWithChildren(1); err != nil {
		return err
	} else if len(nodes) > 0 {
		return nodes[0]
	}
	if p.force {
		return nil
	}
	return p.each(p.ids, meta.OnDeleteBlock, func(d *meta.DocType, r refColumn, ids []string) error {
		rows, err := p.rows(d, r, ids, 1)
		if err != nil || len(rows) == 0 {
			return err
		}
		return p.linkedFrom(d, r, rows[0])
	})
}

// nodesWithChildren is the refusal of each tree node of the plan that has a
// child outside it, up to limit.
func (p *deletePlan) nodesWithChildren(limit int) ([]*cerr.Error, error) {
	var out []*cerr.Error
	for name, ids := range p.ids {
		d, err := p.c.St.DocType(name)
		if err != nil {
			return nil, err
		}
		if !d.IsTree {
			continue
		}
		pf := db.Ident(d.TreeParentField())
		var b db.Builder
		sql := fmt.Sprintf("SELECT DISTINCT %s AS node FROM %s WHERE %s = ANY(%s::text[])", pf, db.Ident(d.TableName()), pf, b.Arg(ids))
		rows, err := db.Select(p.c.Ctx, p.c.Q(), sql+p.outside(d, &b)+fmt.Sprintf(" ORDER BY 1 LIMIT %d", limit), b.Args...)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			out = append(out, cerr.LinkExists("{0} {1} has child nodes; delete or move them first", p.c.DocTypeLabel(d), db.Str(r["node"])).
				WithTitleKey("Cannot delete"))
		}
	}
	return out, nil
}

// clearLinks empties the setNull fields that point at a document of the plan,
// one statement per field whatever the number of rows: it is what a log with
// a million of them can afford. Like the sweep of a rename, it runs no hook
// and no validation, reaches submitted documents and leaves `modified` alone.
// A DocType that tracks changes still gets its Version for each row.
func (p *deletePlan) clearLinks() error {
	c := p.c
	return p.each(p.ids, meta.OnDeleteSetNull, func(d *meta.DocType, r refColumn, ids []string) error {
		t, col := db.Ident(r.doctype.TableName()), db.Ident(r.field.Fieldname)
		set := col + " = NULL"
		if r.typeCol != "" {
			set += ", " + db.Ident(r.typeCol) + " = NULL"
		}
		var b db.Builder
		var sql string
		if r.doctype.TrackChanges && !r.doctype.IsChild {
			tenantCol, sameTenant, versionTenant, tenant := "", "", "", ""
			if p.perTenant(r.doctype) {
				tenantCol, sameTenant, versionTenant, tenant = ", tenant", " AND t.tenant = old.tenant", ", tenant", ", old.tenant"
			}
			typeCol, changed := "", fmt.Sprintf("jsonb_build_object(%s::text, jsonb_build_array(old.link, NULL))", b.Arg(r.field.Fieldname))
			if r.typeCol != "" {
				typeCol = ", " + db.Ident(r.typeCol) + " AS link_type"
				changed += fmt.Sprintf(" || jsonb_build_object(%s::text, jsonb_build_array(old.link_type, NULL))", b.Arg(r.typeCol))
			}
			sql = fmt.Sprintf(`WITH old AS (SELECT id, %[2]s AS link%[3]s%[4]s FROM %[1]s WHERE %[5]s FOR UPDATE),
				cleared AS (UPDATE %[1]s t SET %[6]s FROM old WHERE t.id = old.id%[7]s)
				INSERT INTO tab_version (id, owner, creation, modified, modified_by, docstatus, ref_doctype, doc_id, data, deleted%[8]s)
				SELECT replace(gen_random_uuid()::text, '-', ''), %[9]s, clock_timestamp(), clock_timestamp(), %[9]s, 0, %[10]s, old.id,
					%[11]s::jsonb || jsonb_build_object('changed', %[12]s), false%[13]s FROM old`,
				t, col, typeCol, tenantCol, p.where(d, r, ids, &b), set, sameTenant, versionTenant,
				b.Arg(c.User)+"::text", b.Arg(r.doctype.Name)+"::text", b.Arg(string(mustJSON(c.stampVersion(nil)))), changed, tenant)
		} else {
			sql = fmt.Sprintf("UPDATE %s SET %s WHERE %s", t, set, p.where(d, r, ids, &b))
		}
		tag, err := c.Q().Exec(c.Ctx, sql, b.Args...)
		if err != nil {
			return fmt.Errorf("onDelete setNull %s.%s: %w", r.doctype.Name, r.field.Fieldname, err)
		}
		if tag.RowsAffected() > 0 && !r.doctype.IsChild {
			c.AfterCommit(func() {
				c.publish(Event{Name: "list_update", Payload: map[string]any{"doctype": r.doctype.Name}})
			})
		}
		return nil
	})
}

// DeleteBlocker is one field whose links refuse a delete.
type DeleteBlocker struct {
	MergeCount
	// IDs are the first few of the documents, those the user may read.
	IDs []string `json:"ids"`
}

// DeletePreview is what a delete would do, without doing it.
type DeletePreview struct {
	ID string `json:"id"`
	// Deletes counts the other documents that would go, by DocType.
	Deletes []MergeCount `json:"deletes"`
	// Clears counts the rows whose link would be emptied, by field.
	Clears []MergeCount `json:"clears"`
	// Blockers are the links that refuse the delete.
	Blockers []DeleteBlocker `json:"blockers"`
	// Refusals are the other reasons it would be refused.
	Refusals []string `json:"refusals"`
	// OnTrash is set when a document involved has an onTrash, which runs
	// before the links are checked and may still change the answer.
	OnTrash bool `json:"onTrash"`
}

// previewIDs is how many of the documents that block a delete are named.
const previewIDs = 5

// PreviewDelete reports what deleting a document would take along, empty and
// be refused for, writing nothing and running no hook. It asks for the
// permissions of the delete itself.
func (c *Ctx) PreviewDelete(doctype, id string) (*DeletePreview, error) {
	d, err := c.St.DocType(doctype)
	if err != nil {
		return nil, err
	}
	if err := refuseVirtual(d); err != nil {
		return nil, err
	}
	if d.IsSingle {
		return nil, cerr.Validation("Single DocTypes cannot be deleted or renamed")
	}
	doc, err := c.GetDoc(doctype, id)
	if err != nil {
		return nil, err
	}
	if ok, err := c.HasPermission(doctype, "delete", doc); err != nil {
		return nil, err
	} else if !ok {
		return nil, cerr.Permission("No permission to delete {0} {1}", c.DocTypeLabel(d), id)
	}
	rt, err := c.RT()
	if err != nil {
		return nil, err
	}
	out := &DeletePreview{ID: doc.ID(), Deletes: []MergeCount{}, Clears: []MergeCount{}, Blockers: []DeleteBlocker{}, Refusals: []string{},
		OnTrash: rt.HasHook(d.Name, "onTrash")}
	refuse := func(err error) error {
		e := cerr.From(err)
		if e.Status >= 500 {
			return err
		}
		if m := c.T(e.Key, e.Args...); !slices.Contains(out.Refusals, m) {
			out.Refusals = append(out.Refusals, m)
		}
		return nil
	}
	if err := c.deletableState(d, doc); err != nil {
		if err := refuse(err); err != nil {
			return nil, err
		}
	}
	p := c.newDeletePlan(&deletion{d: d, id: doc.ID(), doc: doc}, false)
	p.foreign = func(r refColumn, row linkRow) error { return refuse(p.linkedFrom(d, r, row)) }
	if err := p.collect(func(x *deletion) error {
		out.OnTrash = out.OnTrash || rt.HasHook(x.d.Name, "onTrash")
		if !x.d.Submittable && c.WorkflowFor(x.d.Name) == nil {
			return nil
		}
		held, err := c.GetDocIgnoringPerms(x.d.Name, x.id)
		if err != nil {
			return err
		}
		if err := c.deletableState(x.d, held); err != nil {
			return refuse(err)
		}
		return nil
	}); err != nil {
		if err := refuse(err); err != nil {
			return nil, err
		}
	}
	for _, x := range p.items[1:] {
		i := slices.IndexFunc(out.Deletes, func(m MergeCount) bool { return m.Doctype == x.d.Name })
		if i < 0 {
			i = len(out.Deletes)
			out.Deletes = append(out.Deletes, MergeCount{Doctype: x.d.Name, Label: c.DocTypeLabel(x.d)})
		}
		out.Deletes[i].Count++
	}
	nodes, err := p.nodesWithChildren(previewIDs)
	if err != nil {
		return nil, err
	}
	for _, n := range nodes {
		if err := refuse(n); err != nil {
			return nil, err
		}
	}
	err = p.each(p.ids, meta.OnDeleteSetNull, func(d *meta.DocType, r refColumn, ids []string) error {
		var b db.Builder
		var n int64
		if err := c.Q().QueryRow(c.Ctx, fmt.Sprintf("SELECT count(*) FROM %s WHERE %s", db.Ident(r.doctype.TableName()), p.where(d, r, ids, &b)),
			b.Args...).Scan(&n); err != nil || n == 0 {
			return err
		}
		out.Clears = append(out.Clears, MergeCount{Doctype: r.doctype.Name, Label: c.DocTypeLabel(r.doctype),
			Fieldname: r.field.Fieldname, FieldLabel: c.FieldLabel(r.doctype, r.field), Count: n})
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = p.each(p.ids, meta.OnDeleteBlock, func(d *meta.DocType, r refColumn, ids []string) error {
		if r.doctype.IsTree && r.field.Fieldname == r.doctype.TreeParentField() {
			return nil // said above, as a node with children
		}
		return p.blockers(d, r, ids, out)
	})
	if err != nil {
		return nil, err
	}
	// outside each, which may be looking across spaces: what the user may read
	// is asked in the user's own
	for i := range out.Blockers {
		out.Blockers[i].IDs = c.readableIDs(out.Blockers[i].Doctype, out.Blockers[i].IDs)
	}
	return out, nil
}

// blockers adds the documents that hold a blocking link, child rows counted
// as the document they belong to.
func (p *deletePlan) blockers(d *meta.DocType, r refColumn, ids []string, out *DeletePreview) error {
	c := p.c
	idCol, doctype := "id", "''"
	if r.doctype.IsChild {
		idCol, doctype = "parent", "parenttype"
	}
	var b db.Builder
	rows, err := db.Select(c.Ctx, c.Q(), fmt.Sprintf("SELECT %s AS dt, count(DISTINCT %s) AS n FROM %s WHERE %s GROUP BY 1 ORDER BY 1",
		doctype, idCol, db.Ident(r.doctype.TableName()), p.where(d, r, ids, &b)), b.Args...)
	if err != nil {
		return err
	}
	for _, row := range rows {
		holder := r.doctype
		if r.doctype.IsChild {
			if pd, ok := c.St.Meta.Get(db.Str(row["dt"])); ok {
				holder = pd
			}
		}
		var b db.Builder
		cond := p.where(d, r, ids, &b)
		if r.doctype.IsChild {
			cond += " AND parenttype = " + b.Arg(db.Str(row["dt"]))
		}
		sample, err := db.Select(c.Ctx, c.Q(), fmt.Sprintf("SELECT DISTINCT %s AS id FROM %s WHERE %s ORDER BY 1 LIMIT %d",
			idCol, db.Ident(r.doctype.TableName()), cond, previewIDs), b.Args...)
		if err != nil {
			return err
		}
		x := DeleteBlocker{MergeCount: MergeCount{Doctype: holder.Name, Label: c.DocTypeLabel(holder),
			Fieldname: r.field.Fieldname, FieldLabel: c.FieldLabel(r.doctype, r.field), Count: int64(toFloat(row["n"]))}, IDs: []string{}}
		for _, s := range sample {
			x.IDs = append(x.IDs, db.Str(s["id"]))
		}
		out.Blockers = append(out.Blockers, x)
	}
	return nil
}

// readableIDs keeps the ids the user may read; none of a DocType that is closed
// to them.
func (c *Ctx) readableIDs(doctype string, ids []string) []string {
	out := []string{}
	in := make([]any, len(ids))
	for i, id := range ids {
		in[i] = id
	}
	rows, err := c.GetList(doctype, ListArgs{Filters: []any{[]any{"id", "in", in}}, Fields: []string{"id"}, OrderBy: "id asc"})
	if err != nil {
		return out
	}
	for _, r := range rows {
		out = append(out, db.Str(r["id"]))
	}
	return out
}
