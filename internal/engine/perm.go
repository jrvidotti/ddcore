package engine

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/jrvidotti/ddcore/internal/db"
	"github.com/jrvidotti/ddcore/internal/js"
	"github.com/jrvidotti/ddcore/internal/meta"
)

// UserPerm represents an active scope restriction for a user.
type UserPerm struct {
	ID            string
	User          string
	Allow         string
	ForValue      string
	ApplicableFor string
	IsDefault     bool
}

// UserPermissions returns the active scope restrictions for the current user.
// Admin and operations that ignore permissions have no restrictions.
func (c *Ctx) UserPermissions() ([]UserPerm, error) {
	if c.User == "Admin" || c.IgnorePermissions() {
		return nil, nil
	}
	if c.userPerms != nil {
		return c.userPerms, nil
	}
	// The process cache holds a user's scopes as they are in the user's own
	// space. An operator inside a tenant is read there and then, uncached:
	// the rows are another space's, and must neither come from that cache
	// nor go into it.
	away, err := c.awayFromHome()
	if err != nil {
		return nil, err
	}
	key := UserKey("user_perms:", c.Tenant, c.User)
	if !away {
		if v, ok := c.E.Cache.Get(key); ok {
			c.userPerms = v.([]UserPerm)
			return c.userPerms, nil
		}
	}
	gen := c.E.Cache.Gen()
	perms, err := c.loadUserPermissions(c.User)
	if err != nil {
		return nil, err
	}
	c.userPerms = perms
	if !away {
		c.E.Cache.SetAt(key, perms, 0, gen)
	}
	return perms, nil
}

// loadUserPermissions reads user's scopes from this transaction, past every
// cache. The result is never nil, so it can preload Ctx.userPerms.
func (c *Ctx) loadUserPermissions(user string) ([]UserPerm, error) {
	rows, err := db.Select(c.Ctx, c.Q(), `SELECT id, "user", allow, for_value, applicable_for, is_default
		FROM tab_user_permission WHERE "user" = $1 ORDER BY allow, for_value`, user)
	if err != nil {
		return nil, err
	}
	perms := make([]UserPerm, 0, len(rows))
	for _, r := range rows {
		isDefault, _ := r["is_default"].(bool)
		perms = append(perms, UserPerm{
			ID:            db.Str(r["id"]),
			User:          db.Str(r["user"]),
			Allow:         db.Str(r["allow"]),
			ForValue:      db.Str(r["for_value"]),
			ApplicableFor: db.Str(r["applicable_for"]),
			IsDefault:     isDefault,
		})
	}
	return perms, nil
}

// invalidateUserPermissionCache drops the scopes of the users docs name, and
// their event authorization, in this process and every other one, once the
// transaction commits.
func (c *Ctx) invalidateUserPermissionCache(docs ...Doc) error {
	var keys, prefixes []string
	seen := map[string]bool{}
	for _, doc := range docs {
		if user := doc.Str("user"); user != "" && !seen[user] {
			seen[user] = true
			keys = append(keys, UserKey("user_perms:", c.Tenant, user))
			prefixes = append(prefixes, "evperm:"+user+":")
		}
	}
	if len(keys) == 0 {
		return nil
	}
	return c.invalidate(keys, prefixes)
}

// Roles returns the roles of the current user (cached per ctx).
func (c *Ctx) Roles() ([]string, error) {
	if c.roles != nil {
		return c.roles, nil
	}
	r, err := c.RolesOf(c.User)
	if err != nil {
		return nil, err
	}
	c.roles = r
	return r, nil
}

func (c *Ctx) RolesOf(user string) ([]string, error) {
	if user == "Admin" {
		return []string{"Admin", "System Manager", "All"}, nil
	}
	if user == "" || user == "Guest" {
		return []string{"Guest"}, nil
	}
	// A person's roles are the rows of one membership (#167): the one in
	// the space the ctx works in.
	space, q := c.Tenant, c.Q()
	key := UserKey("roles:", space, user)
	if v, ok := c.E.Cache.Get(key); ok {
		return v.([]string), nil
	}
	gen := c.E.Cache.Gen()
	if c.Tenancy() {
		// from the transaction first: a user it created is nowhere else yet
		ms, err := c.memberships(user)
		if err != nil {
			return nil, err
		}
		if _, here := membershipIn(ms, c.Tenant); !here {
			switch {
			case c.Tenant != "" && user != c.User:
				// Inside a tenant, only the roles of that tenant's users and
				// of whoever is acting are anyone's business: app code could
				// otherwise ask about an account of another tenant.
				return []string{"All"}, nil
			case c.Tenant != "":
				// an operator who entered a tenant acts with the roles of
				// the platform space, where their account is
				space = ""
			default:
				// the platform space asking about a person it has no row
				// for: the roles of their one membership, when there is one
				// to speak of
				if len(ms) != 1 {
					return []string{"All"}, nil
				}
				space = ms[0].Tenant
			}
			q = spaceStatements{e: c.E, tenant: space}
			key = UserKey("roles:", space, user)
		}
	}
	rows, err := db.Select(c.Ctx, q, `SELECT role FROM tab_has_role WHERE parent = $1 AND parenttype = 'User'`, user)
	if err != nil {
		return nil, err
	}
	roles := []string{"All"}
	for _, r := range rows {
		roles = append(roles, db.Str(r["role"]))
	}
	c.E.Cache.SetAt(key, roles, 0, gen)
	return roles, nil
}

func (c *Ctx) HasRole(role string) bool {
	roles, _ := c.Roles()
	for _, r := range roles {
		if r == role {
			return true
		}
	}
	return false
}

// workflowStateAllowsEdit reports whether the user's roles may edit a
// document in state: an empty allowEdit leaves editing to the DocType's
// write permission.
func (c *Ctx) workflowStateAllowsEdit(state *js.WorkflowState) bool {
	return state.AllowEdit == "" || c.HasRole(state.AllowEdit)
}

// unscopedOnlyDoctypes are administered only by users without access scopes.
// A Webhook sends every document of a DocType to an outside address, and a
// Webhook Delivery's payload names its document in plain Data fields that no
// scope filter applies to, so neither can be limited to a scope. A User
// Permission is the scope itself: a scoped user who could write one could lift
// their own. The refusal is part of the scope, so ignorePermissions does not
// lift it; the framework's own writes raise the context instead, and
// UserPermissions reads the table directly. A Document Share can override a
// scope, so administering one directly is closed the same way; ddcore.share.*
// checks the sharer instead.
var unscopedOnlyDoctypes = map[string]bool{"Webhook": true, "Webhook Delivery": true, "User Permission": true, "Document Share": true}

// refusedToScopedUser reports whether doctype is closed to the current user
// because the user has access scopes.
func (c *Ctx) refusedToScopedUser(doctype string) (bool, error) {
	if !unscopedOnlyDoctypes[doctype] {
		return false, nil
	}
	perms, err := c.UserPermissions()
	return len(perms) > 0, err
}

// HasPermission decides whether the user may perform ptype on doctype/doc.
func (c *Ctx) HasPermission(doctype, ptype string, doc Doc) (bool, error) {
	if c.User == "Admin" || c.IgnorePermissions() {
		return true, nil
	}
	if refused, err := c.refusedToScopedUser(doctype); err != nil || refused {
		return false, err
	}
	d, err := c.St.DocType(doctype)
	if err != nil {
		return false, err
	}
	if d.IsChild {
		return c.childPermission(d, ptype, doc)
	}
	allowed, err := c.grantedBy(d, ptype, doc)
	if err != nil {
		return false, err
	}
	if !allowed {
		return false, nil
	}
	if ptype == "write" && doc != nil && !c.inWorkflowTransition {
		if wf := c.WorkflowFor(doctype); wf != nil {
			st := doc.Str(wf.StateField)
			if st == "" {
				st = wf.InitialState
			}
			if state := wf.GetState(st); state != nil && !c.workflowStateAllowsEdit(state) {
				return false, nil
			}
		}
	}
	if d.HasController() {
		rt, err := c.RT()
		if err != nil {
			return false, err
		}
		var dj json.RawMessage
		if doc != nil {
			dj = doc.JSON()
		}
		r, err := rt.HasPermission(doctype, dj, ptype, c.User)
		if err != nil {
			return false, err
		}
		if r == "false" {
			return false, nil
		}
	}
	if doc != nil {
		ok, err := c.scopeAllows(d, doc, ptype)
		if err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

// grantedBy is HasPermission's grant step: what lets the user near the
// document at all, before the workflow, the controller and the scopes have
// their say. In portal mode that is a portal page and nothing else (OPS-10);
// otherwise a role row, or a share standing in for one.
func (c *Ctx) grantedBy(d *meta.DocType, ptype string, doc Doc) (bool, error) {
	if c.PortalMode() {
		return c.portalAllows(d.Name, ptype, doc)
	}
	roles, err := c.Roles()
	if err != nil {
		return false, err
	}
	allowed, ownerOnly := roleGrant(d, roles, ptype)
	if allowed && ownerOnly && doc != nil && doc.Str("owner") != c.User {
		allowed = false
	}
	if !allowed && shareable(ptype) {
		// a share stands in for the role grant (SEC-03); the workflow, the
		// controller and the scopes below still have their say
		if doc != nil {
			s, err := c.shareOn(d.Name, doc.ID())
			if err != nil {
				return false, err
			}
			allowed = s != nil && s.grants(ptype)
		} else if allowed, err = c.sharedWithDoctype(d.Name, ptype); err != nil {
			return false, err
		}
	}
	return allowed, nil
}

// roleGrant reports whether a permission row of d gives one of roles ptype,
// and whether every such row holds the user to the documents he owns. A row
// above level 0 grants fields, never the document (SEC-02). The list paths ask
// it for "read" as grantedBy does, so a listing holds what HasPermission(read)
// allows and no more: report alone is not read.
func roleGrant(d *meta.DocType, roles []string, ptype string) (allowed, ownerOnly bool) {
	ownerOnly = true
	for _, p := range d.Permissions {
		if p.Permlevel == 0 && containsFold(roles, p.Role) && p.Has(ptype) {
			allowed = true
			ownerOnly = ownerOnly && p.IfOwner
		}
	}
	return allowed, ownerOnly
}

// checkUserPermissions validates whether doc satisfies active scope restrictions.
func (c *Ctx) checkUserPermissions(d *meta.DocType, doc Doc) (bool, error) {
	if c.User == "Admin" || c.IgnorePermissions() || doc == nil {
		return true, nil
	}
	if refused, err := c.refusedToScopedUser(d.Name); err != nil || refused {
		return false, err
	}
	return c.checkUserPermissionsFor(d, doc, d.Name)
}

// checkUserPermissionsFor validates doc and its Table rows using the scope
// applicable to the enclosing document lifecycle.
func (c *Ctx) checkUserPermissionsFor(d *meta.DocType, doc Doc, applicableFor string) (bool, error) {
	perms, err := c.UserPermissions()
	if err != nil || len(perms) == 0 {
		return true, err
	}

	for allow, allowed := range applicableScopes(perms, applicableFor) {
		// under scopeMatch "any" the Links to allow pass together, when one
		// of them does; bindingFilters is the same rule for a list
		matchAny := d.ScopeMatchesAny(allow)
		links, linkInScope := 0, false
		for _, b := range scopeBindings(d, allow) {
			if matchAny && b.Selector == "" {
				links++
				if !linkInScope {
					if linkInScope, err = c.withinScope(allow, doc.Str(b.Field), allowed); err != nil {
						return false, err
					}
				}
				continue
			}
			if b.Selector != "" && !strings.EqualFold(doc.Str(b.Selector), allow) {
				continue
			}
			val := doc.Str(b.Field)
			if b.Field == "id" && val == "" {
				continue
			}
			ok, err := c.withinScope(allow, val, allowed)
			if err == nil && !ok && b.Field == "id" && d.IsTree {
				// A document being created is not in the database yet, so the
				// walk upwards starts at the parent the caller is writing. It
				// also refuses a move *out* of scope, because the parent
				// checked is the one being saved.
				ok, err = c.withinScope(allow, doc.Str(d.TreeParentField()), allowed)
			}
			if err != nil || !ok {
				return false, err
			}
		}
		if links > 0 && !linkInScope {
			return false, nil
		}
	}
	for _, tf := range d.TableFields() {
		child, err := c.St.DocType(tf.OptionsString())
		if err != nil {
			return false, err
		}
		for _, row := range doc.Children(tf.Fieldname) {
			ok, err := c.checkUserPermissionsFor(child, row, applicableFor)
			if err != nil || !ok {
				return false, err
			}
		}
	}
	return true, nil
}

// withinScope answers whether `value` is covered by the allowed values of a
// User Permission rule. For an ordinary DocType that is exact membership; for a
// tree it also holds when one of the value's ancestors is allowed, which is
// what makes a rule over a hierarchy cover the branch below it (DAT-07).
//
// The answer is memoised per request: a list of a hundred rows in three
// territories asks about three values, not a hundred.
func (c *Ctx) withinScope(allow, value string, allowed []any) (bool, error) {
	if value == "" {
		return false, nil
	}
	if slices.Contains(allowed, any(value)) {
		return true, nil
	}
	ad, ok := c.St.Meta.Get(allow)
	if !ok || ad == nil || !ad.IsTree {
		return false, nil
	}
	key := allow + "\x00" + value
	if c.scopeAncestors == nil {
		c.scopeAncestors = map[string][]string{}
	}
	above, seen := c.scopeAncestors[key]
	if !seen {
		var err error
		if above, err = c.treeAncestorsInclusive(ad, value); err != nil {
			return false, err
		}
		c.scopeAncestors[key] = above
	}
	for _, a := range above {
		if slices.Contains(allowed, any(a)) {
			return true, nil
		}
	}
	return false, nil
}

// childParent describes one Table field that embeds a child doctype.
type childParent struct {
	Parent *meta.DocType
	Field  *meta.Field
}

// ParentsOf lists the (doctype, Table field) pairs that embed `child`.
func (c *Ctx) ParentsOf(child string) []childParent {
	var out []childParent
	for _, d := range c.St.Meta.DocTypes {
		if d.IsChild {
			continue
		}
		for _, tf := range d.TableFields() {
			if strings.EqualFold(tf.OptionsString(), child) {
				out = append(out, childParent{Parent: d, Field: tf})
			}
		}
	}
	return out
}

// readIsOwnerOnly reports whether the user's read access to d is limited to
// the documents he owns (every matching permission has ifOwner).
func (c *Ctx) readIsOwnerOnly(d *meta.DocType) bool {
	roles, err := c.Roles()
	if err != nil {
		return true
	}
	_, ownerOnly := roleGrant(d, roles, "read")
	return ownerOnly
}

// parentsAllowing returns the doctypes embedding child that the user holds
// ptype on, leaving out those he reads only as owner, so their rows are never
// listed on their own; firstOnly stops at the first.
func (c *Ctx) parentsAllowing(child, ptype string, firstOnly bool) ([]*meta.DocType, error) {
	var out []*meta.DocType
	for _, cp := range c.ParentsOf(child) {
		if c.readIsOwnerOnly(cp.Parent) {
			continue
		}
		ok, err := c.HasPermission(cp.Parent.Name, ptype, nil)
		if err != nil {
			return nil, err
		}
		if ok && !slices.Contains(out, cp.Parent) {
			out = append(out, cp.Parent)
			if firstOnly {
				break
			}
		}
	}
	return out, nil
}

// scopeFilters builds filters enforcing User Permission rules for doctype d,
// lifted for the documents a share overrides them on.
func (c *Ctx) scopeFilters(d *meta.DocType) ([]db.Filter, error) {
	strict, err := c.strictScopeFilters(d, d.Name)
	if err != nil || d.IsChild {
		return strict, err
	}
	return c.liftedByShares(strict, d.Name, "id")
}

// liftedByShares lifts the scope filters strict for the documents of doctype
// a share overrides the scopes on; key is the column holding their id.
func (c *Ctx) liftedByShares(strict []db.Filter, doctype, key string) ([]db.Filter, error) {
	if len(strict) == 0 {
		return nil, nil
	}
	_, override, err := c.sharedNames(doctype)
	if err != nil || len(override) == 0 {
		return strict, err
	}
	return []db.Filter{{Any: [][]db.Filter{strict, {{Field: key, Op: "in", Value: override}}}}}, nil
}

// strictScopeFilters builds filters enforcing on doctype d the User Permission
// rules that apply within applicableFor: d's own, or the parent DocType whose
// rows d holds.
func (c *Ctx) strictScopeFilters(d *meta.DocType, applicableFor string) ([]db.Filter, error) {
	if c.User == "Admin" || c.IgnorePermissions() {
		return nil, nil
	}
	perms, err := c.UserPermissions()
	if err != nil || len(perms) == 0 {
		return nil, err
	}
	if unscopedOnlyDoctypes[d.Name] {
		// An empty IN renders as FALSE: no row is in scope.
		return []db.Filter{{Field: "id", Op: "in", Value: []any{}}}, nil
	}

	scopes := applicableScopes(perms, applicableFor)
	out := c.bindingFilters(d, scopes)
	if d.IsChild {
		return out, nil
	}
	// a direct read checks the Link fields of every child row too
	// (checkUserPermissionsFor), so the list holds a document only when each
	// row of its Table fields passes the rules for it (#150)
	for _, tf := range d.TableFields() {
		child, err := c.St.DocType(tf.OptionsString())
		if err != nil {
			return nil, err
		}
		if rows := c.bindingFilters(child, scopes); len(rows) > 0 {
			out = append(out, db.Filter{Rows: &db.RowsFilter{Field: tf.Fieldname, DocType: child.Name, Filters: rows}})
		}
	}
	return out, nil
}

// bindingFilters are the filters bounding d's own fields by scopes, the
// allowed values of each restricted DocType.
func (c *Ctx) bindingFilters(d *meta.DocType, scopes map[string][]any) []db.Filter {
	var out []db.Filter
	for allow, allowed := range scopes {
		// A rule over a hierarchy covers what hangs below the value it names:
		// "Territory: Brazil" is about Brazil and everything in it, which is
		// the only reading that makes a tree usable as a scope (DAT-07).
		op, tree := "in", (*db.TreeRef)(nil)
		if ad, ok := c.St.Meta.Get(allow); ok && ad != nil && ad.IsTree {
			op = "descendants of (inclusive)"
			tree = &db.TreeRef{Table: ad.TableName(), ParentCol: ad.TreeParentField()}
		}
		matchAny := d.ScopeMatchesAny(allow)
		var links [][]db.Filter // the Links of a scopeMatch "any", OR-ed
		for _, b := range scopeBindings(d, allow) {
			// An IN filter intentionally excludes null and empty field values.
			f := db.Filter{Field: b.Field, Op: op, Value: allowed, Tree: tree}
			if b.Selector != "" {
				f.IfField, f.IfValue = b.Selector, allow
			} else if matchAny {
				links = append(links, []db.Filter{f})
				continue
			}
			out = append(out, f)
		}
		if len(links) > 0 {
			out = append(out, db.Filter{Any: links})
		}
	}
	return out
}

// applicableScopes groups the User Permission rules that apply within
// applicableFor by the DocType they restrict, each to its allowed values.
func applicableScopes(perms []UserPerm, applicableFor string) map[string][]any {
	grouped := map[string][]any{}
	for _, p := range perms {
		if p.ApplicableFor == "" || strings.EqualFold(p.ApplicableFor, applicableFor) {
			grouped[p.Allow] = append(grouped[p.Allow], p.ForValue)
		}
	}
	return grouped
}

// scopeBinding is a field of a document that a rule over some DocType bounds:
// its id when it is of that DocType, a Link to it, or a Dynamic Link, bound
// only when its Selector field names that DocType.
type scopeBinding struct{ Field, Selector string }

// scopeBindings lists the fields of d that a rule over allow bounds.
func scopeBindings(d *meta.DocType, allow string) []scopeBinding {
	if strings.EqualFold(d.Name, allow) {
		return []scopeBinding{{Field: "id"}}
	}
	var out []scopeBinding
	for _, f := range d.Fields {
		if f.Fieldtype == "Link" && strings.EqualFold(f.OptionsString(), allow) {
			out = append(out, scopeBinding{Field: f.Fieldname})
		}
		if f.Fieldtype == "Dynamic Link" && d.Field(f.OptionsString()) != nil {
			out = append(out, scopeBinding{Field: f.Fieldname, Selector: f.OptionsString()})
		}
	}
	return out
}

// childPermission resolves a child row's permission through its parent
// document: read follows the parent's read, every mutation follows the
// parent's write and the parent's docstatus (B02). A child row is never
// authorised on its own.
func (c *Ctx) childPermission(d *meta.DocType, ptype string, doc Doc) (bool, error) {
	var parentPtype string
	switch ptype {
	case "read", "report", "export":
		parentPtype = "read"
	case "write", "create", "delete":
		parentPtype = "write"
	default: // submit/cancel/amend never apply to a row on its own
		return false, nil
	}
	pt, pn, pf := doc.Str("parenttype"), doc.Str("parent"), doc.Str("parentfield")
	if pt == "" || pn == "" || pf == "" {
		if doc == nil || doc.ID() == "" {
			// doctype-level check (listing, meta): allow when at least one
			// embedding doctype is allowed; the listing is filtered by
			// permissionFilters.
			parents, err := c.parentsAllowing(d.Name, parentPtype, parentPtype == "write")
			return len(parents) > 0, err
		}
		// the whole row: a read checks its fields against the scopes below
		rows, err := db.Select(c.Ctx, c.Q(), fmt.Sprintf(`SELECT * FROM %s WHERE id = $1`, db.Ident(d.TableName())), doc.ID())
		if err != nil || len(rows) == 0 {
			return false, err
		}
		doc = Doc(rows[0])
		pt, pn, pf = doc.Str("parenttype"), doc.Str("parent"), doc.Str("parentfield")
		if pt == "" || pn == "" || pf == "" {
			return false, nil
		}
	}
	parent, ok := c.St.Meta.Get(pt)
	if !ok || parent.IsChild {
		return false, nil
	}
	f := parent.Field(pf)
	if f == nil || !meta.IsTableType(f.Fieldtype) || !strings.EqualFold(f.OptionsString(), d.Name) {
		return false, nil
	}
	if parentPtype == "read" && !c.FieldAccess(parent).CanRead(f) {
		return false, nil
	}
	rows, err := db.Select(c.Ctx, c.Q(), fmt.Sprintf(`SELECT * FROM %s WHERE id = $1`, db.Ident(parent.TableName())), pn)
	if err != nil || len(rows) == 0 {
		return false, err
	}
	pdoc := Doc(rows[0])
	pdoc["doctype"] = parent.Name
	// the parent's scope check covers its child rows, as when the parent is
	// read: a row of a parent out of reach is out of reach (#150)
	if perms, err := c.UserPermissions(); err != nil {
		return false, err
	} else if len(perms) > 0 {
		if err := c.loadChildRows(parent, pdoc); err != nil {
			return false, err
		}
	}
	if parentPtype == "write" {
		switch pdoc.Docstatus() {
		case 1:
			if !f.AllowOnSubmit {
				return false, nil
			}
		case 2:
			return false, nil
		}
	}
	ok, err = c.HasPermission(parent.Name, parentPtype, pdoc)
	if err != nil || !ok || parentPtype != "read" {
		return ok, err
	}
	// the row read on its own passes the scopes childListFilters lists it by:
	// the child's own, and those within its parent unless a share on the
	// parent overrides them
	if ok, err = c.checkUserPermissions(d, doc); err != nil || !ok {
		return false, err
	}
	if ok, err = c.checkUserPermissionsFor(d, doc, parent.Name); err != nil || ok {
		return ok, err
	}
	return c.scopeOverridden(parent.Name, pn, "read")
}

// permissionFilters adds child, ifOwner, controller permissionQuery, and
// User Permission scope filters, then ORs in the documents shared with the
// user (SEC-03).
func (c *Ctx) permissionFilters(d *meta.DocType) ([]db.Filter, error) {
	if c.User == "Admin" || c.IgnorePermissions() {
		return nil, nil
	}
	if d.IsChild {
		return c.childListFilters(d)
	}
	if c.PortalMode() {
		// a portal page is the only grant: no role rows, no shares (OPS-10)
		own, err := c.portalFilters(d)
		if err != nil {
			return nil, err
		}
		query, err := c.permissionQueryFilters(d)
		if err != nil {
			return nil, err
		}
		strict, err := c.strictScopeFilters(d, d.Name)
		if err != nil {
			return nil, err
		}
		return append(append(own, query...), strict...), nil
	}
	roles, err := c.Roles()
	if err != nil {
		return nil, err
	}
	roleRead, ownerOnly := roleGrant(d, roles, "read")
	query, err := c.permissionQueryFilters(d)
	if err != nil {
		return nil, err
	}
	strict, err := c.strictScopeFilters(d, d.Name)
	if err != nil {
		return nil, err
	}
	var byRole []db.Filter
	if ownerOnly {
		byRole = append(byRole, db.Filter{Field: "owner", Op: "=", Value: c.User})
	}
	byRole = append(append(byRole, query...), strict...)

	scoped, override, err := c.sharedNames(d.Name)
	if err != nil {
		return nil, err
	}
	if roleRead && len(scoped) == 0 && len(override) == 0 {
		return byRole, nil
	}
	// a share answers to the controller's permissionQuery as a role grant does,
	// and to the scopes unless it overrides them; no group at all matches nothing
	groups := [][]db.Filter{}
	if roleRead {
		groups = append(groups, byRole)
	}
	if len(scoped) > 0 {
		g := append([]db.Filter{{Field: "id", Op: "in", Value: scoped}}, query...)
		groups = append(groups, append(g, strict...))
	}
	if len(override) > 0 {
		groups = append(groups, append([]db.Filter{{Field: "id", Op: "in", Value: override}}, query...))
	}
	return []db.Filter{{Any: groups}}, nil
}

// childListFilters are permissionFilters for a child DocType (B02). A row is
// listed only through a parent the user reads in full, when it sits in a Table
// field the user reads at its level (SEC-02), its parent document passes the
// filters a list of that parent applies and the row passes the scopes that
// apply within the parent, as when the parent is read; the child's own scopes
// apply as well. No such parent lists no row.
func (c *Ctx) childListFilters(d *meta.DocType) ([]db.Filter, error) {
	parents, err := c.parentsAllowing(d.Name, "read", false)
	if err != nil {
		return nil, err
	}
	embeds := c.ParentsOf(d.Name)
	groups := [][]db.Filter{}
	for _, pd := range parents {
		if c.spaceRefusal(pd, false, false) != nil {
			continue
		}
		access := c.FieldAccess(pd)
		var fields []any
		for _, cp := range embeds {
			if cp.Parent.Name == pd.Name && access.CanRead(cp.Field) {
				fields = append(fields, cp.Field.Fieldname)
			}
		}
		if len(fields) == 0 {
			continue
		}
		pf, err := c.permissionFilters(pd)
		if err != nil {
			return nil, err
		}
		rows, err := c.strictScopeFilters(d, pd.Name)
		if err != nil {
			return nil, err
		}
		if rows, err = c.liftedByShares(rows, pd.Name, "parent"); err != nil {
			return nil, err
		}
		groups = append(groups, append([]db.Filter{
			{Parent: &db.ParentFilter{DocType: pd.Name, Filters: pf}},
			{Field: "parentfield", Op: "in", Value: fields},
		}, rows...))
	}
	own, err := c.strictScopeFilters(d, d.Name)
	if err != nil {
		return nil, err
	}
	return append([]db.Filter{{Any: groups}}, own...), nil
}

// permissionQueryFilters are the controller's permissionQuery for the user.
func (c *Ctx) permissionQueryFilters(d *meta.DocType) ([]db.Filter, error) {
	if !d.HasController() {
		return nil, nil
	}
	rt, err := c.RT()
	if err != nil {
		return nil, err
	}
	raw, err := rt.PermissionQuery(d.Name, c.User)
	if err != nil || len(raw) == 0 {
		return nil, err
	}
	var v any
	json.Unmarshal(raw, &v)
	return db.ParseFilters(v)
}

// Permissions summarises what the user can do with a doctype (for the desk).
// It also answers for the space: inside a tenant a shared DocType is read
// only, and the tenant registry is out of reach, as spaceRefusal enforces.
func (c *Ctx) Permissions(d *meta.DocType) map[string]bool {
	return c.permissionsOn(d, nil, []string{"read", "write", "create", "delete", "submit", "cancel", "amend", "report", "export", "import", "share"})
}

// DocPermissions is Permissions for one saved document: what the user can do
// with doc, once its owner, its shares, its workflow state, the controller's
// hasPermission and the scopes had their say (#211). It answers for the
// actions done to a document; the others stay the DocType's.
func (c *Ctx) DocPermissions(d *meta.DocType, doc Doc) map[string]bool {
	return c.permissionsOn(d, doc, []string{"write", "delete", "submit", "cancel", "amend", "share"})
}

// permissionsOn answers each of ptypes on doc, or on the DocType when doc is
// nil. A check that fails counts as a denial: this only tells the desk what to
// offer, and the action itself reports the error.
func (c *Ctx) permissionsOn(d *meta.DocType, doc Doc, ptypes []string) map[string]bool {
	out := map[string]bool{}
	readRefused := c.spaceRefusal(d, false, false) != nil
	writeRefused := c.spaceRefusal(d, true, false) != nil
	for _, p := range ptypes {
		if readRefused || writeRefused && spaceWrites[p] {
			out[p] = false
			continue
		}
		ok, _ := c.HasPermission(d.Name, p, doc)
		out[p] = ok
	}
	// A DocType only server code creates offers no way to make one, to
	// Admin either; an amendment is a new document too.
	if !d.Creatable() {
		for _, p := range []string{"create", "amend"} {
			if _, asked := out[p]; asked {
				out[p] = false
			}
		}
	}
	return out
}

// spaceWrites are the permissions spaceRefusal takes away from a shared
// DocType inside a tenant.
var spaceWrites = map[string]bool{"write": true, "create": true, "delete": true, "submit": true, "cancel": true, "amend": true, "import": true}

// containsFold reports whether list holds s, ignoring case.
func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}
