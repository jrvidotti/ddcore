package engine

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jrvidotti/ddcore/internal/cerr"
	"github.com/jrvidotti/ddcore/internal/db"
	"github.com/jrvidotti/ddcore/internal/meta"
)

// userPermissionRuleFields are the fields that make a User Permission the
// rule it is; is_default is the only other one.
var userPermissionRuleFields = []string{"user", "allow", "for_value", "applicable_for"}

// checkUserPermissionRule refuses a rule that would not restrict what it
// says, on every path that writes one: a DocType that does not exist, or one
// the rule does not reach, leaves the user seeing everything, which nobody
// notices (#191). That for_value exists is checkLinks's to check.
func (c *Ctx) checkUserPermissionRule(d *meta.DocType, doc Doc) error {
	allow, applicable := doc.Str("allow"), doc.Str("applicable_for")
	for _, fieldname := range []string{"allow", "applicable_for"} {
		if v := doc.Str(fieldname); v != "" {
			if _, err := c.St.DocType(v); err != nil {
				return cerr.Validation("{0}: DocType \"{1}\" does not exist", c.FieldLabel(d, d.Field(fieldname)), v)
			}
		}
	}
	// a virtual DocType's rows are its sources' documents, and the sources'
	// own rules are what scope them
	for _, v := range []string{allow, applicable} {
		if td, ok := c.St.Meta.Get(v); ok && td.IsVirtual() {
			return cerr.Validation("{0} is a virtual DocType: restrict its sources instead", v)
		}
	}
	if applicable != "" && allow != "" && !scopeReaches(c.St.Meta, applicable, allow) {
		label := func(n string) string { return c.DocTypeLabel(c.St.Meta.DocTypes[n]) }
		return cerr.Validation("{0} has no link to {1}, so this rule would restrict nothing", label(applicable), label(allow))
	}
	rows, err := db.Select(c.Ctx, c.Q(), `SELECT id FROM tab_user_permission
		WHERE "user" = $1 AND allow = $2 AND for_value = $3 AND coalesce(applicable_for, '') = $4 AND id <> $5 LIMIT 1`,
		doc.Str("user"), allow, doc.Str("for_value"), applicable, doc.ID())
	if err != nil {
		return err
	}
	if len(rows) > 0 {
		return cerr.Duplicate("This user already has this rule: {0} {1}", c.DocTypeLabel(d), rows[0]["id"]).WithTitleKey("Duplicate value")
	}
	return nil
}

// scopeReaches reports whether a rule over allow, applied to doctype, bounds
// any field of it or of its child tables.
func scopeReaches(reg *meta.Registry, doctype, allow string) bool {
	d, ok := reg.Get(doctype)
	if !ok {
		return false
	}
	binds := func(d *meta.DocType) bool {
		return slices.ContainsFunc(scopeBindings(d, allow), func(b scopeBinding) bool {
			if b.Selector == "" {
				return true
			}
			// a Dynamic Link whose type is a Select takes only its options
			sel := d.Field(b.Selector)
			return sel.Fieldtype != "Select" || slices.Contains(sel.SelectValues(), allow)
		})
	}
	if binds(d) {
		return true
	}
	for _, tf := range d.TableFields() {
		if child, ok := reg.Get(tf.OptionsString()); ok && binds(child) {
			return true
		}
	}
	return false
}

// BrokenUserPermission is a stored rule that does not do what it says.
type BrokenUserPermission struct {
	ID     string `json:"id"`
	Tenant string `json:"tenant,omitempty"`
	// User stays out of the JSON: a doctor report is pasted into issues, and
	// the id is enough to open the rule.
	User          string `json:"-"`
	Allow         string `json:"allow"`
	ForValue      string `json:"forValue"`
	ApplicableFor string `json:"applicableFor,omitempty"`
	Problem       string `json:"problem"`
	// RestrictsNothing tells a rule that leaves the user seeing everything
	// from one that names a missing document, which hides everything.
	RestrictsNothing bool `json:"restrictsNothing"`
}

// BrokenUserPermissions lists the rules, of every tenant, that today's checks
// would refuse: written before them, or broken since by a DocType or a Link
// that went away. It is the operator's report (`ddcore doctor`).
func (e *Engine) BrokenUserPermissions(ctx context.Context) ([]BrokenUserPermission, error) {
	on, err := e.tenancy(ctx)
	if err != nil {
		return nil, err
	}
	space := "''"
	if on {
		space = "tenant"
	}
	rows, err := db.Select(ctx, e.DB.Sys, fmt.Sprintf(`SELECT id, %s AS space, "user", allow, for_value, applicable_for
		FROM tab_user_permission ORDER BY 2, "user", allow, for_value, id`, space))
	if err != nil {
		return nil, err
	}
	reg := e.Current().Meta
	missing := map[string]map[string]bool{} // allow -> the ids of the rules whose document is gone
	var out []BrokenUserPermission
	for _, r := range rows {
		b := BrokenUserPermission{ID: db.Str(r["id"]), Tenant: db.Str(r["space"]), User: db.Str(r["user"]),
			Allow: db.Str(r["allow"]), ForValue: db.Str(r["for_value"]), ApplicableFor: db.Str(r["applicable_for"])}
		ad, known := reg.Get(b.Allow)
		_, applicableKnown := reg.Get(b.ApplicableFor)
		switch {
		case !known:
			b.Problem, b.RestrictsNothing = fmt.Sprintf("DocType %q does not exist", b.Allow), true
		case ad.IsVirtual():
			b.Problem, b.RestrictsNothing = fmt.Sprintf("%s is a virtual DocType", b.Allow), true
		case b.ApplicableFor != "" && !applicableKnown:
			b.Problem, b.RestrictsNothing = fmt.Sprintf("DocType %q does not exist", b.ApplicableFor), true
		case b.ApplicableFor != "" && !scopeReaches(reg, b.ApplicableFor, b.Allow):
			b.Problem, b.RestrictsNothing = fmt.Sprintf("%s has no link to %s", b.ApplicableFor, b.Allow), true
		default:
			if missing[b.Allow] == nil {
				if missing[b.Allow], err = e.rulesWithoutDocument(ctx, ad, on); err != nil {
					return nil, err
				}
			}
			if !missing[b.Allow][b.Tenant+"\x00"+b.ID] {
				continue
			}
			if ad.Name == "User" && b.Tenant != "" {
				// a rule over User may name an operator, as a Link may
				if ok, err := e.CanEnterTenants(ctx, b.ForValue); err != nil {
					return nil, err
				} else if ok {
					continue
				}
			}
			b.Problem = fmt.Sprintf("%s %q does not exist", b.Allow, b.ForValue)
		}
		out = append(out, b)
	}
	return out, nil
}

// rulesWithoutDocument are the rules over d, as "<tenant>\x00<id>", whose
// document does not exist in the tenant of the rule.
func (e *Engine) rulesWithoutDocument(ctx context.Context, d *meta.DocType, tenancy bool) (map[string]bool, error) {
	space, same := "''", ""
	if tenancy {
		space = "p.tenant"
		if d.TenantOwned {
			same = " AND t.tenant = p.tenant"
		}
	}
	rows, err := db.Select(ctx, e.DB.Sys, strings.Join([]string{
		"SELECT p.id, " + space + " AS space FROM tab_user_permission p WHERE p.allow = $1",
		"AND NOT EXISTS (SELECT 1 FROM " + db.Ident(d.TableName()) + " t WHERE t.id = p.for_value" + same + ")"}, " "), d.Name)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, r := range rows {
		out[db.Str(r["space"])+"\x00"+db.Str(r["id"])] = true
	}
	return out, nil
}
