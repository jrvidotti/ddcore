package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jrvidotti/ddcore/internal/barcode"
	"github.com/jrvidotti/ddcore/internal/cerr"
	"github.com/jrvidotti/ddcore/internal/db"
	"github.com/jrvidotti/ddcore/internal/geo"
	"github.com/jrvidotti/ddcore/internal/meta"
	"github.com/jrvidotti/ddcore/internal/num"
	"github.com/jrvidotti/ddcore/internal/richtext"
	"github.com/jrvidotti/ddcore/internal/signature"
)

// A Color is stored as `#rrggbb`, lowercase, so two spellings of the same
// colour are one value in a filter and one swatch on screen.
var (
	hexColorRe = regexp.MustCompile(`^#?([0-9a-f]{3}|[0-9a-f]{6})$`)
	// imageFileRe is an Attach restricted to what a browser renders inline.
	// SVG is left out on purpose: it carries script.
	imageFileRe = regexp.MustCompile(`(?i)^/(private/)?files/[^?#]+\.(png|jpe?g|gif|webp)$`)
	imageExtRe  = regexp.MustCompile(`(?i)\.(png|jpe?g|gif|webp)$`)
)

// IsImageFileName reports whether a file name is one an Attach Image accepts.
// The upload handler asks before storing the bytes, so a file the field would
// refuse never reaches the store.
func IsImageFileName(name string) bool { return imageExtRe.MatchString(name) }

func normalizeColor(s string) (string, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	m := hexColorRe.FindStringSubmatch(s)
	if m == nil {
		return "", false
	}
	h := m[1]
	if len(h) == 3 { // #abc is the same colour as #aabbcc, written short
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	}
	return "#" + h, true
}

// Doc is a document as a plain map; child tables are []any of Doc.
type Doc map[string]any

func (d Doc) ID() string          { return db.Str(d["id"]) }
func (d Doc) DocType() string     { return db.Str(d["doctype"]) }
func (d Doc) Docstatus() int      { return int(toFloat(d["docstatus"])) }
func (d Doc) Str(k string) string { return db.Str(d[k]) }

func (d Doc) Children(field string) []Doc {
	rows, _ := d[field].([]any)
	out := make([]Doc, 0, len(rows))
	for _, r := range rows {
		switch x := r.(type) {
		case Doc:
			out = append(out, x)
		case map[string]any:
			out = append(out, Doc(x))
		}
	}
	return out
}

func (d Doc) JSON() json.RawMessage {
	b, _ := json.Marshal(d)
	return b
}

func (d Doc) Clone() Doc {
	var out Doc
	json.Unmarshal(d.JSON(), &out)
	return out
}

func toFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int64:
		return float64(x)
	case int:
		return float64(x)
	case int32:
		return float64(x)
	case int16:
		return float64(x)
	case bool:
		if x {
			return 1
		}
	case string:
		var f float64
		fmt.Sscanf(x, "%g", &f)
		return f
	case json.Number:
		f, _ := x.Float64()
		return f
	}
	return 0
}

// finite coerces to a number and refuses the two values a float can hold but a
// column cannot. NaN reaches here from JS arithmetic and ±Inf from a string
// like "1e400"; both used to be written and then read back as null or as a
// driver error, with nothing pointing at the field that caused it.
func finite(f *meta.Field, v any) (float64, error) {
	n := toFloat(v)
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, cerr.Validation("{0} is not a number: \"{1}\"", f.Label, db.Str(v))
	}
	return n, nil
}

func isEmpty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case bool:
		return !x
	case []any:
		return len(x) == 0
	}
	return false
}

// castOpts is what coercion needs from the site: which timezone a naked
// datetime is written in, how many decimals a Currency has, and which way a
// half rounds. They are properties of the site, never of the request, so the
// engine resolves them once (see Engine.castOpts).
type castOpts struct {
	loc          *time.Location
	currencyPrec int
	rounding     num.Rounding
}

// castValue coerces a JS/JSON value to what the column expects, using the
// engine's site settings.
func (c *Ctx) castValue(f *meta.Field, v any) (any, error) {
	return castValueWith(f, v, c.E.castOpts())
}

// maxNumeric is the ceiling of a numeric(21,9) column: 12 integer digits.
// Beyond it Postgres raises a numeric overflow, which reaches the caller as an
// opaque driver error naming neither the field nor the value.
const maxNumeric = 1e12

// castValueWith coerces a JS/JSON value to what the column expects.
//
// This is the single place a value crosses into the database — REST, MCP, app
// code, `dbSet`, defaults and fixtures all arrive here — which is why it is
// where the money contract is enforced rather than at the INSERT. It also runs
// on *both sides* of the read-only and allow-on-submit comparisons, so a
// document whose stored value predates rounding still compares equal to itself.
func castValueWith(f *meta.Field, v any, o castOpts) (any, error) {
	if isEmpty(v) && f.Fieldtype != "Check" {
		return nil, nil
	}
	switch f.Fieldtype {
	case "Email":
		value := normalizeEmail(db.Str(v))
		if value == "" {
			return nil, nil
		}
		return value, nil
	case "Autocomplete":
		// free text: the suggestions help the typing, they do not limit it
		s := strings.TrimSpace(db.Str(v))
		if s == "" {
			return nil, nil
		}
		return s, nil
	case "Barcode":
		// A value that saves is a value that draws: the symbology's rules
		// are checked here, and an EAN-13 typed without its check digit
		// gets it, so the label printed later scans as what was stored.
		s, err := barcode.Normalize(f.BarcodeSymbology(), db.Str(v))
		if err != nil {
			return nil, barcode.Invalid(f.Label, err)
		}
		if s == "" {
			return nil, nil
		}
		return s, nil
	case "Signature":
		// A PNG data URL and nothing else: the value ends up in an <img src>
		// on the form and in print, so a script URL or markup never saves.
		s, err := signature.Normalize(db.Str(v))
		if err != nil {
			return nil, signature.Invalid(f.Label, err)
		}
		if s == "" {
			return nil, nil
		}
		return s, nil
	case "Int":
		n, err := finite(f, v)
		if err != nil {
			return nil, err
		}
		// Int keeps its own rule: half away from zero, and deliberately not
		// subject to the site's money rounding. A count that changed because
		// someone configured banker's rounding for invoices would be a genuine
		// surprise.
		return int64(math.Round(n)), nil
	case "Float":
		// a measurement, not money: `precision` is a display hint and rounding
		// here would destroy data the app meant to keep
		return finite(f, v)
	case "Currency", "Percent":
		n, err := finite(f, v)
		if err != nil {
			return nil, err
		}
		if n >= maxNumeric || n <= -maxNumeric {
			return nil, cerr.Validation("{0} is too large to store: \"{1}\"", f.Label, db.Str(v))
		}
		if f.Fieldtype == "Percent" {
			// a rate, not an amount: 33.333333 is a legitimate third
			return n, nil
		}
		return num.Round(n, f.PrecisionOr(o.currencyPrec), o.rounding), nil
	case "Check":
		switch x := v.(type) {
		case bool:
			return x, nil
		case string:
			return x == "1" || strings.EqualFold(x, "true"), nil
		}
		return toFloat(v) != 0, nil
	case "Text Editor":
		// Rich text is cleaned on the way in, never on the way out: what the
		// database holds is what every reader — API, print, export, desk —
		// gets. The markup an editor or a paste carries is trimmed to the
		// allowlist rather than refused, because the content is not the
		// author's mistake. See internal/richtext.
		s := richtext.Normalize(db.Str(v))
		if richtext.IsEmpty(s) {
			// every editor leaves an empty paragraph behind when a field is
			// cleared, and `reqd` has to see that as empty
			return nil, nil
		}
		return s, nil
	case "Duration":
		n, err := finite(f, v)
		if err != nil {
			return nil, err
		}
		if n < 0 {
			return nil, cerr.Validation("Invalid duration in {0}: \"{1}\"", f.Label, db.Str(v))
		}
		return int64(math.Round(n)), nil
	case "Rating":
		n, err := finite(f, v)
		if err != nil {
			return nil, err
		}
		r, max := int64(math.Round(n)), int64(f.RatingMax())
		if r < 0 || r > max {
			return nil, cerr.Validation("{0} takes a rating from 0 to {1}", f.Label, fmt.Sprint(max))
		}
		return r, nil
	case "Color":
		s, ok := normalizeColor(db.Str(v))
		if !ok {
			return nil, cerr.Validation("Invalid colour in {0}: \"{1}\"", f.Label, db.Str(v))
		}
		return s, nil
	case "Attach Image":
		s := strings.TrimSpace(db.Str(v))
		if !imageFileRe.MatchString(s) {
			return nil, cerr.Validation("{0} takes an image file (png, jpg, gif, webp)", f.Label)
		}
		return s, nil
	case "Date":
		s := db.Str(v)
		if len(s) >= 10 {
			s = s[:10]
		}
		if _, err := time.Parse("2006-01-02", s); err != nil {
			return nil, cerr.Validation("Invalid date in {0}: \"{1}\"", f.Label, db.Str(v))
		}
		return s, nil
	case "Month":
		s := db.Str(v)
		if len(s) >= 10 {
			s = s[:10]
		}
		for _, layout := range []string{"2006-01-02", "2006-01", "01/2006", "01/06", "2006/01"} {
			if t, err := time.Parse(layout, s); err == nil {
				return fmt.Sprintf("%04d-%02d-01", t.Year(), t.Month()), nil
			}
		}
		return nil, cerr.Validation("Invalid month in {0}: \"{1}\"", f.Label, db.Str(v))
	case "Datetime":
		// castAll writes the converted time.Time back to the document, so the
		// next coercion of the same field receives an already normalized value.
		if t, ok := v.(time.Time); ok {
			return t, nil
		}
		s := db.Str(v)
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04", "2006-01-02"} {
			if t, err := time.ParseInLocation(layout, s, o.loc); err == nil {
				return t, nil
			}
		}
		return nil, cerr.Validation("Invalid date and time in {0}: \"{1}\"", f.Label, s)
	case "Time":
		// a civil time, and until now the one fieldtype that validated nothing:
		// any string reached Postgres and came back as a driver error naming
		// neither the field nor the value
		s := strings.TrimSpace(db.Str(v))
		for _, layout := range []string{"15:04:05.999999999", "15:04:05", "15:04"} {
			if t, err := time.Parse(layout, s); err == nil {
				return t.Format("15:04:05.999999999"), nil
			}
		}
		return nil, cerr.Validation("Invalid time in {0}: \"{1}\"", f.Label, db.Str(v))
	case "Geolocation":
		// The canonical collection, as a map: a hook reads doc.area.features
		// as an object, and — decoded from its own JSON — it compares equal
		// to what the driver reads back from jsonb, so an unchanged save
		// records no Version. See internal/geo.
		m, err := geo.Normalize(v)
		if err != nil {
			return nil, geo.Invalid(f.Label, err)
		}
		if m == nil {
			return nil, nil
		}
		return m, nil
	case "JSON":
		// A save casts twice — once before the validate hook and once after, so
		// that whatever the hook wrote is cast too — and marshalling a value
		// twice buries it inside a JSON string. A string that already parses as
		// JSON has been through here before, or arrived encoded, and is left
		// alone. Version never hit this because it writes its own SQL; a JSON
		// field on an ordinary document does not.
		if s, ok := v.(string); ok && json.Valid([]byte(s)) {
			return s, nil
		}
		b, err := json.Marshal(v)
		return string(b), err
	case "Table", "Table MultiSelect", "Vault":
		return v, nil
	}
	return db.Str(v), nil
}

// ClampRating clamps a stored rating to [0, f.RatingMax()].
// Nil or empty values remain nil.
func ClampRating(f *meta.Field, v any) any {
	if v == nil || v == "" {
		return nil
	}
	n := toFloat(v)
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return nil
	}
	r := int64(math.Round(n))
	max := int64(f.RatingMax())
	if r < 0 {
		return int64(0)
	}
	if r > max {
		return max
	}
	return r
}

func (c *Ctx) clampRatings(d *meta.DocType, doc Doc) {
	if d == nil || doc == nil {
		return
	}
	for _, f := range d.Fields {
		if f.Fieldtype == "Rating" {
			if v, ok := doc[f.Fieldname]; ok && v != nil {
				doc[f.Fieldname] = ClampRating(f, v)
			}
		}
	}
}

// ------------------------------------------------------------ load & new

// GetDoc loads a document with its child tables.
func (c *Ctx) GetDoc(doctype, name string) (Doc, error) {
	return c.getDoc(doctype, name, false, false)
}

// GetOpts are the options of GetDocOpts.
type GetOpts struct {
	// IgnorePermissions skips the role grant only, as getList and Save do: the
	// user's scopes, the DocTypes closed to scoped users and the tenancy wall
	// still apply, so a service can load a document under the caller's
	// identity without reaching past what the caller is confined to.
	IgnorePermissions bool
}

// GetDocOpts is GetDoc with options.
func (c *Ctx) GetDocOpts(doctype, name string, opts GetOpts) (Doc, error) {
	return c.getDoc(doctype, name, false, opts.IgnorePermissions)
}

// getDocForUpdate loads a document taking a row lock on the parent, so that
// concurrent savers of the same document serialise instead of overwriting
// each other (see writeUpdate's compare-and-swap).
func (c *Ctx) getDocForUpdate(doctype, name string) (Doc, error) {
	var doc Doc
	err := c.WithIgnorePermissions(func() error {
		var e error
		doc, e = c.getDoc(doctype, name, true, false)
		return e
	})
	return doc, err
}

func (c *Ctx) getDoc(doctype, name string, forUpdate, ignoreRoles bool) (Doc, error) {
	d, err := c.St.DocType(doctype)
	if err != nil {
		return nil, err
	}
	if d.IsSingle {
		if name == "" {
			name = "singleton"
		}
		if name != "singleton" {
			return nil, cerr.Validation("Invalid Single identity for {0}", d.Name)
		}
	}
	if name == "" {
		return nil, cerr.NotFound("{0}: empty name", doctype)
	}
	if d.IsVirtual() {
		if forUpdate {
			return nil, refuseVirtual(d)
		}
		// the list path keeps the scopes when it skips the roles, so a
		// virtual read with ignoreRoles is already the rule below
		return c.getVirtualDoc(d, name, !c.IgnorePermissions() && !ignoreRoles)
	}
	if err := c.spaceRefusal(d, false, ignoreRoles || c.IgnorePermissions()); err != nil {
		return nil, err
	}
	sel := fmt.Sprintf("SELECT * FROM %s WHERE id = $1", db.Ident(d.TableName()))
	if forUpdate && c.Tx != nil {
		sel += " FOR UPDATE"
	}
	rows, err := db.Select(c.Ctx, c.Q(), sel, name)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		if d.IsSingle && !forUpdate {
			doc, err := c.NewDoc(doctype, nil)
			if err != nil {
				return nil, err
			}
			if err := c.checkRead(d, doc, name, ignoreRoles); err != nil {
				return nil, err
			}
			return doc, nil
		}
		return nil, cerr.NotFound("{0} {1} not found", c.DocTypeLabel(d), name)
	}
	doc := Doc(rows[0])
	doc["doctype"] = doctype
	c.clampRatings(d, doc)
	if err := c.loadChildRows(d, doc); err != nil {
		return nil, err
	}
	if err := c.checkRead(d, doc, name, ignoreRoles); err != nil {
		return nil, err
	}
	return doc, nil
}

// loadChildRows fills doc's Table fields with its child rows, in order.
func (c *Ctx) loadChildRows(d *meta.DocType, doc Doc) error {
	for _, tf := range d.TableFields() {
		child, _ := c.St.DocType(tf.OptionsString())
		crows, err := db.Select(c.Ctx, c.Q(), fmt.Sprintf("SELECT * FROM %s WHERE parent = $1 AND parenttype = $2 AND parentfield = $3 ORDER BY idx", db.Ident(child.TableName())), doc.ID(), d.Name, tf.Fieldname)
		if err != nil {
			return err
		}
		list := make([]any, 0, len(crows))
		for _, r := range crows {
			r["doctype"] = child.Name
			c.clampRatings(child, Doc(r))
			list = append(list, r)
		}
		doc[tf.Fieldname] = list
	}
	return nil
}

// checkRead is getDoc's permission check. With ignoreRoles only the scope part
// of HasPermission is left: the DocTypes closed to scoped users and the user's
// scopes (or a share overriding them), the same rule getList and Save follow
// for their ignorePermissions.
func (c *Ctx) checkRead(d *meta.DocType, doc Doc, name string, ignoreRoles bool) error {
	if c.IgnorePermissions() {
		return nil
	}
	var ok bool
	var err error
	if !ignoreRoles {
		ok, err = c.HasPermission(d.Name, "read", doc)
	} else if c.User == "Admin" {
		ok = true
	} else if refused, rerr := c.refusedToScopedUser(d.Name); rerr != nil || refused {
		ok, err = false, rerr
	} else {
		ok, err = c.scopeAllows(d, doc, "read")
	}
	if err != nil {
		return err
	}
	if !ok {
		return cerr.Permission("No permission to read {0} {1}", c.DocTypeLabel(d), name)
	}
	return nil
}

// IsInternalKey reports whether k names a document's per-write state —
// doc.flags and the version getDocBeforeSave returns — rather than its data.
// The write sets them; a key of that name in a client's body or a document's
// values is dropped, or a user could hand the hooks the flags that let a
// server write through a rule (#104).
func IsInternalKey(k string) bool { return k == "flags" || k == "__before" }

// dropInternal removes the per-write keys from a document about to be written.
func dropInternal(doc Doc) {
	delete(doc, "flags")
	delete(doc, "__before")
}

// NewDoc builds an unsaved document with defaults applied.
func (c *Ctx) NewDoc(doctype string, values Doc) (Doc, error) {
	d, err := c.St.DocType(doctype)
	if err != nil {
		return nil, err
	}
	doc := Doc{"doctype": doctype, "docstatus": 0, "__islocal": true}
	for _, f := range d.Fields {
		if f.Fieldname == "" || meta.LayoutTypes[f.Fieldtype] {
			continue
		}
		if meta.IsTableType(f.Fieldtype) {
			doc[f.Fieldname] = []any{}
		} else if f.Default != nil {
			doc[f.Fieldname] = c.defaultValue(f)
		} else if f.Fieldtype == "Check" {
			doc[f.Fieldname] = false
		} else {
			doc[f.Fieldname] = nil
		}
	}
	for k, v := range values {
		if !IsInternalKey(k) {
			doc[k] = v
		}
	}
	if d.IsSingle {
		if doc.ID() != "" && doc.ID() != "singleton" {
			return nil, cerr.Validation("Invalid Single identity for {0}", d.Name)
		}
		doc["id"] = "singleton"
	}
	return doc, nil
}

func (c *Ctx) defaultValue(f *meta.Field) any {
	switch s := db.Str(f.Default); s {
	case "Today", "today", "now":
		if f.Fieldtype == "Datetime" {
			// the site's clock, for the same reason Today() is: a default has
			// to mean the same instant the app would have computed itself
			return c.Now().Format(time.RFC3339)
		}
		return c.Today()
	case "__user":
		return c.User
	}
	v, _ := c.castValue(f, f.Default)
	return v
}

// ------------------------------------------------------------ save

type SaveOpts struct {
	IgnorePermissions bool
	IgnoreVersion     bool
	IgnoreLinks       bool
	Action            string // "save" | "submit" | "cancel" | "update_after_submit"
	// Flags is the doc.flags of this write: what every hook of it starts from
	// and where each leaves its own. Never stored, never sent to a client.
	// Insert and Save make one when the caller has none.
	Flags map[string]any
}

// refuseTool is the write guard of a tool Single (#114): its form is filled
// on screen and handed to a service, and nothing of it is ever stored.
func refuseTool(d *meta.DocType) error {
	if d != nil && d.Tool {
		return cerr.Validation("{0} is a tool: nothing is saved", d.Label)
	}
	return nil
}

// writeGuard is the start of Insert, Save and DBSet: maintenance, virtual, tool.
func (c *Ctx) writeGuard(d *meta.DocType) error {
	if err := c.checkWritable(d.Name); err != nil {
		return err
	}
	if err := refuseVirtual(d); err != nil {
		return err
	}
	return refuseTool(d)
}

// renameRefusal is what a rename and a merge refuse alike. Space comes first:
// a shared document's rename rewrites every tenant's references to it, and is
// the platform's alone.
func (c *Ctx) renameRefusal(d *meta.DocType) error {
	if err := c.spaceRefusal(d, true, c.IgnorePermissions()); err != nil {
		return err
	}
	if err := c.checkWritable(d.Name); err != nil {
		return err
	}
	if err := refuseVirtual(d); err != nil {
		return err
	}
	if d.IsSingle {
		return cerr.Validation("Single DocTypes cannot be deleted or renamed")
	}
	return nil
}

// noPermission refuses ptype on one document of d.
func (c *Ctx) noPermission(ptype string, d *meta.DocType, id string) error {
	return cerr.Permission("No permission ({0}) on {1} {2}", ptype, c.DocTypeLabel(d), id)
}

// Insert validates and inserts a new document.
func (c *Ctx) Insert(doc Doc, opts SaveOpts) (Doc, error) {
	if opts.Flags == nil {
		opts.Flags = map[string]any{}
	}
	// no insert is a workflow transition
	delete(opts.Flags, "workflow")
	d, err := c.St.DocType(doc.DocType())
	if err != nil {
		return nil, err
	}
	if err := c.writeGuard(d); err != nil {
		return nil, err
	}
	if d.IsChild {
		return nil, cerr.Validation("{0} is a child table", d.Name)
	}
	server := opts.IgnorePermissions || c.IgnorePermissions()
	if c.serverWriteInPlatform(d, server) {
		return c.inPlatform(func(p *Ctx) (Doc, error) { return p.Insert(doc, opts) })
	}
	if err := c.spaceRefusal(d, true, server); err != nil {
		return nil, err
	}
	if d.Name == "Audit Event" {
		return nil, cerr.Permission("Audit Event records are immutable and cannot be created directly")
	}
	c.normalizeMultiSelect(d, doc, nil)
	c.dropComputed(d, doc)
	dropInternal(doc)
	permission := "create"
	if d.IsSingle {
		permission = "write"
		if doc.ID() != "" && doc.ID() != "singleton" {
			return nil, cerr.Validation("Invalid Single identity for {0}", d.Name)
		}
	}
	if !opts.IgnorePermissions && !c.IgnorePermissions() {
		if ok, err := c.HasPermission(d.Name, permission, doc); err != nil {
			return nil, err
		} else if !ok {
			if d.IsSingle {
				return nil, c.noPermission("write", d, "singleton")
			}
			return nil, cerr.Permission("No permission to create {0}", c.DocTypeLabel(d))
		}
	}
	if doc.Docstatus() == 1 && d.Submittable {
		if !opts.IgnorePermissions && !c.IgnorePermissions() {
			if ok, err := c.HasPermission(d.Name, "submit", doc); err != nil {
				return nil, err
			} else if !ok {
				return nil, cerr.Permission("No permission to submit {0}", c.DocTypeLabel(d))
			}
		}
	} else if doc.Docstatus() != 0 {
		return nil, cerr.Validation("Invalid docstatus for an insert")
	}
	if wf := c.WorkflowFor(d.Name); wf != nil {
		if doc[wf.StateField] == nil || doc[wf.StateField] == "" {
			doc[wf.StateField] = wf.InitialState
		} else if doc.Str(wf.StateField) != wf.InitialState && !c.inWorkflowTransition {
			// like Save's guard, this yields only to a workflow transition, never
			// to opts.IgnorePermissions or c.IgnorePermissions() — a bulk import or a
			// background job cannot insert a document past the initial state; data
			// repair belongs in a migration patch's ctx.sql.
			return nil, cerr.Validation("New {0} must start in initial workflow state '{1}'", d.Name, wf.InitialState)
		}
		// a submitted insert would skip every approval the workflow requires
		if initial := wf.GetState(wf.InitialState); initial != nil && doc.Docstatus() != initial.Docstatus && !c.inWorkflowTransition {
			return nil, cerr.Validation("New {0} must start with the docstatus of initial workflow state '{1}'", d.Name, wf.InitialState)
		}
	}
	if c.fieldPermissionsApply(d, opts) {
		base, err := c.insertFieldBase(d, doc)
		if err != nil {
			return nil, err
		}
		if err := c.applyFieldWrites(d, base, doc); err != nil {
			return nil, err
		}
	}
	// before any row lock, so every tree writer queues in the same order
	if err := c.lockTree(d); err != nil {
		return nil, err
	}
	doc["__islocal"] = true
	now := time.Now()
	doc["owner"], doc["creation"], doc["modified"], doc["modified_by"] = c.User, now, now, c.User
	if doc.Docstatus() != 1 {
		doc["docstatus"] = 0
	}
	if err := c.runHook(d, "beforeInsert", doc, nil, opts.Flags); err != nil {
		return nil, err
	}
	if err := c.setID(d, doc); err != nil {
		return nil, err
	}
	if err := c.validate(d, doc, nil, opts); err != nil {
		return nil, err
	}
	if err := c.runHook(d, "beforeSave", doc, nil, opts.Flags); err != nil {
		return nil, err
	}
	// after the hooks: a parent a hook set is checked like one the caller sent
	if err := c.checkTree(d, doc, nil, opts); err != nil {
		return nil, err
	}
	if doc.Docstatus() == 1 {
		if err := c.runHook(d, "beforeSubmit", doc, nil, opts.Flags); err != nil {
			return nil, err
		}
	}
	if !c.IgnorePermissions() {
		if ok, err := c.checkUserPermissions(d, doc); err != nil {
			return nil, err
		} else if !ok {
			if d.IsSingle {
				return nil, c.noPermission("write", d, "singleton")
			}
			return nil, cerr.Permission("No permission to create {0}", c.DocTypeLabel(d))
		}
	}
	if err := c.writeRow(d, doc, nil); err != nil {
		return nil, err
	}
	delete(doc, "__islocal")
	delete(doc, "__unsaved")
	if err := c.runHook(d, "afterInsert", doc, nil, opts.Flags); err != nil {
		return nil, err
	}
	if err := c.runHook(d, "onUpdate", doc, nil, opts.Flags); err != nil {
		return nil, err
	}
	if doc.Docstatus() == 1 {
		if err := c.runHook(d, "onSubmit", doc, nil, opts.Flags); err != nil {
			return nil, err
		}
	}
	return c.afterWrite(d, doc.ID(), nil, "insert")
}

// Save updates an existing document (or inserts when __islocal).
func (c *Ctx) Save(doc Doc, opts SaveOpts) (Doc, error) {
	if doc["__islocal"] == true || doc.ID() == "" {
		return c.Insert(doc, opts)
	}
	if opts.Flags == nil {
		opts.Flags = map[string]any{}
	}
	// doc.flags.workflow is the framework's: only the transition's own save
	// carries it, so a hook never mistakes an ordinary save for one (#151)
	if c.workflowActionOn(doc.DocType(), doc.ID()) == nil {
		delete(opts.Flags, "workflow")
	}
	d, err := c.St.DocType(doc.DocType())
	if err != nil {
		return nil, err
	}
	if err := c.writeGuard(d); err != nil {
		return nil, err
	}
	server := opts.IgnorePermissions || c.IgnorePermissions()
	if c.serverWriteInPlatform(d, server) {
		return c.inPlatform(func(p *Ctx) (Doc, error) { return p.Save(doc, opts) })
	}
	if err := c.spaceRefusal(d, true, server); err != nil {
		return nil, err
	}
	if d.Name == "Audit Event" {
		return nil, cerr.Permission("Audit Event records are immutable and cannot be modified")
	}
	// the hierarchy first, then the row: a tree's structural writes take the
	// same two locks in the same order, so they queue instead of deadlocking.
	if err := c.lockTree(d); err != nil {
		return nil, err
	}
	// FOR UPDATE: subsequent callers wait here and only then compare the
	// timestamp, instead of reading a version that is actively being modified.
	before, err := c.getDocForUpdate(d.Name, doc.ID())
	if err != nil {
		return nil, err
	}
	c.normalizeMultiSelect(d, doc, before)
	c.dropComputed(d, doc)
	dropInternal(doc)
	oldStatus, newStatus := before.Docstatus(), doc.Docstatus()
	action := "save"
	switch {
	case oldStatus == 0 && newStatus == 1:
		action = "submit"
	case (oldStatus == 1 || (c.inWorkflowTransition && oldStatus == 0)) && newStatus == 2:
		action = "cancel"
	case oldStatus == 1 && newStatus == 1:
		action = "update_after_submit"
	case oldStatus == 2:
		return nil, cerr.Validation("{0} {1} is cancelled and cannot be changed", c.DocTypeLabel(d), doc.ID())
	case oldStatus == 0 && newStatus == 0:
	default:
		return nil, cerr.Validation("Invalid docstatus transition ({0} → {1})", oldStatus, newStatus)
	}
	if action != "save" && !d.Submittable {
		return nil, cerr.Validation("{0} is not submittable", c.DocTypeLabel(d))
	}
	if wf := c.WorkflowFor(d.Name); wf != nil && !c.inWorkflowTransition {
		if doc.Str(wf.StateField) != before.Str(wf.StateField) {
			return nil, cerr.Validation("Cannot manually modify workflow state field '{0}'. Use workflow actions to transition.", wf.StateField)
		}
		if before.Docstatus() != doc.Docstatus() {
			return nil, cerr.Validation("Direct submit or cancel is disabled for documents governed by workflow '{0}'", wf.Name)
		}
	}
	ptype := "write"
	if action == "submit" {
		ptype = "submit"
	} else if action == "cancel" {
		ptype = "cancel"
	}
	if !opts.IgnorePermissions && !c.IgnorePermissions() && !c.inWorkflowTransition {
		if ok, err := c.HasPermission(d.Name, ptype, before); err != nil {
			return nil, err
		} else if !ok {
			return nil, c.noPermission(ptype, d, doc.ID())
		}
	}
	if !c.IgnorePermissions() {
		if ok, err := c.scopeAllows(d, before, ptype); err != nil {
			return nil, err
		} else if !ok {
			return nil, c.noPermission(ptype, d, doc.ID())
		}
	}
	// optimistic concurrency
	if m, ok := doc["modified"]; ok && m != nil && before["modified"] != nil {
		if !sameTime(m, before["modified"], c.E.Location()) {
			return nil, cerr.Timestamp("The document was changed by someone else after you opened it. Reload and try again.")
		}
	}
	doc["owner"], doc["creation"] = before["owner"], before["creation"]
	doc["modified"], doc["modified_by"] = time.Now(), c.User
	if c.fieldPermissionsApply(d, opts) {
		if err := c.applyFieldWrites(d, before, doc); err != nil {
			return nil, err
		}
	}
	if action == "update_after_submit" {
		if err := c.checkAllowOnSubmit(d, before, doc); err != nil {
			return nil, err
		}
	}
	if err := c.checkSetOnlyOnce(d, before, doc); err != nil {
		return nil, err
	}
	if err := c.validate(d, doc, before, opts); err != nil {
		return nil, err
	}
	if err := c.runHook(d, "beforeSave", doc, before, opts.Flags); err != nil {
		return nil, err
	}
	if action == "update_after_submit" {
		// hooks ran after the first check and might have modified protected
		// fields: check again with the final document. The deliberate
		// exception remains dbSet, which does not pass through here.
		if err := c.checkAllowOnSubmit(d, before, doc); err != nil {
			return nil, err
		}
	}
	// and so might they have moved a setOnlyOnce value
	if err := c.checkSetOnlyOnce(d, before, doc); err != nil {
		return nil, err
	}
	switch action {
	case "submit":
		if err := c.runHook(d, "beforeSubmit", doc, before, opts.Flags); err != nil {
			return nil, err
		}
	case "cancel":
		if err := c.runHook(d, "beforeCancel", doc, before, opts.Flags); err != nil {
			return nil, err
		}
	}
	if err := c.checkTree(d, doc, before, opts); err != nil {
		return nil, err
	}
	if !c.IgnorePermissions() {
		if ok, err := c.scopeAllows(d, doc, ptype); err != nil {
			return nil, err
		} else if !ok {
			return nil, c.noPermission(ptype, d, doc.ID())
		}
	}
	if err := c.writeRow(d, doc, before); err != nil {
		return nil, err
	}
	delete(doc, "__unsaved")
	if d.TrackChanges && !opts.IgnoreVersion {
		c.saveVersion(d, before, doc)
	}
	switch action {
	case "submit":
		if err := c.runHook(d, "onUpdate", doc, before, opts.Flags); err != nil {
			return nil, err
		}
		if err := c.runHook(d, "onSubmit", doc, before, opts.Flags); err != nil {
			return nil, err
		}
	case "cancel":
		if err := c.runHook(d, "onCancel", doc, before, opts.Flags); err != nil {
			return nil, err
		}
	case "update_after_submit":
		if err := c.runHook(d, "onUpdateAfterSubmit", doc, before, opts.Flags); err != nil {
			return nil, err
		}
	default:
		if err := c.runHook(d, "onUpdate", doc, before, opts.Flags); err != nil {
			return nil, err
		}
	}
	return c.afterWrite(d, doc.ID(), before, action)
}

// writeRow writes the document's row — inserted when before is nil — with its
// child rows, attachments and vault fields.
func (c *Ctx) writeRow(d *meta.DocType, doc, before Doc) error {
	var err error
	var hash string
	if d.Name == "User" {
		if err := c.joinPerson(doc, before); err != nil {
			return err
		}
		if hash, err = c.takeNewPassword(doc); err != nil {
			return err
		}
	}
	if before == nil {
		err = c.writeInsert(d, doc)
	} else {
		err = c.writeUpdate(d, doc, before["modified"])
	}
	if err != nil {
		return err
	}
	if err := c.writeChildren(d, doc); err != nil {
		return err
	}
	if err := c.claimAttachments(d, doc); err != nil {
		return err
	}
	if hash != "" {
		if err := c.storeNewPassword(doc.ID(), hash, before != nil); err != nil {
			return err
		}
	}
	if d.Name == "User" {
		// whatever the controller does: where the person works, and what
		// they are here, changed with the row
		if err := c.dropPersonCache(doc.ID()); err != nil {
			return err
		}
	}
	return c.processVaultFields(d, doc)
}

// afterWrite reloads what Insert (before nil) or Save wrote and announces it:
// each event's webhooks, then its notifications; the realtime update; and, for
// a User Permission or a Document Share, the audit of the access it changed.
func (c *Ctx) afterWrite(d *meta.DocType, id string, before Doc, action string) (Doc, error) {
	saved, err := c.GetDocIgnoringPerms(d.Name, id)
	if err != nil {
		return nil, err
	}
	events := []string{webhookSaveEvent[action]}
	if before == nil {
		events = []string{"on_insert"}
		if saved.Docstatus() == 1 {
			events = append(events, "on_submit")
		}
	}
	for _, event := range events {
		if err := c.queueDocWebhooks(d.Name, saved, event); err != nil {
			return nil, err
		}
		if err := c.queueDocNotifications(d.Name, saved, before, event); err != nil {
			return nil, err
		}
	}
	c.notify(d, saved, action)
	if err := c.auditAccessSaved(d, before, saved); err != nil {
		return nil, err
	}
	return saved, nil
}

// auditAccessSaved records what a write did to a User Permission or a Document
// Share — before is nil for a new one — and drops the cached access it touched.
func (c *Ctx) auditAccessSaved(d *meta.DocType, before, after Doc) error {
	switch d.Name {
	case "User Permission":
		if before == nil || userPermissionScopeChanged(before, after) {
			if before != nil {
				if err := c.auditUserPermissionRevoke(before); err != nil {
					return err
				}
			}
			if err := c.auditUserPermissionGrant(after); err != nil {
				return err
			}
		}
		return c.invalidateUserPermissionCache(before, after)
	case shareDoctype:
		return c.auditShareSaved(before, after)
	}
	return nil
}

// sameTime compares two timestamps at millisecond precision. A value that
// cannot be parsed is never "the same": accepting an invalid timestamp was
// equivalent to disabling concurrency control.
func sameTime(a, b any, loc *time.Location) bool {
	if a == nil && b == nil {
		return true
	}
	pa, pb := parseTime(a, loc), parseTime(b, loc)
	if pa.IsZero() || pb.IsZero() {
		return false
	}
	return pa.Truncate(time.Millisecond).Equal(pb.Truncate(time.Millisecond))
}

// parseTime reads a timestamp that carries its own offset, or — for the naked
// layouts an app writes by hand — the site's wall clock.
//
// It takes the location for the same reason castValue does: two parsers that
// disagree about which clock a naked string was written on is one bug, not
// several. `ddcore.utils.now()` returns the site's wall clock with no offset,
// and it may be handed straight back as a job's runAfter.
func parseTime(v any, loc *time.Location) time.Time {
	switch x := v.(type) {
	case time.Time:
		return x
	case string:
		for _, l := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05.999999999-07", "2006-01-02 15:04:05"} {
			if t, err := time.ParseInLocation(l, x, loc); err == nil {
				return t
			}
		}
	}
	return time.Time{}
}

// Submit sets docstatus=1 and saves.
func (c *Ctx) Submit(doc Doc) (Doc, error) {
	doc["docstatus"] = 1
	return c.Save(doc, SaveOpts{})
}

// Cancel sets docstatus=2 and saves.
func (c *Ctx) Cancel(doc Doc) (Doc, error) {
	return c.cancel(doc, SaveOpts{})
}

func (c *Ctx) cancel(doc Doc, opts SaveOpts) (Doc, error) {
	if doc.Docstatus() != 1 {
		return nil, cerr.Validation("Only submitted documents can be cancelled")
	}
	doc["docstatus"] = 2
	return c.Save(doc, opts)
}

// Amend creates a draft copy of a cancelled document.
func (c *Ctx) Amend(doctype, name string) (Doc, error) {
	d, err := c.St.DocType(doctype)
	if err != nil {
		return nil, err
	}
	src, err := c.GetDoc(doctype, name)
	if err != nil {
		return nil, err
	}
	if src.Docstatus() != 2 {
		return nil, cerr.Validation("Only cancelled documents can be amended")
	}
	if ok, err := c.HasPermission(doctype, "amend", src); err != nil {
		return nil, err
	} else if !ok {
		return nil, cerr.Permission("No permission to amend {0}", c.DocTypeLabel(d))
	}
	doc := src.Clone()
	for _, k := range []string{"id", "owner", "creation", "modified", "modified_by"} {
		delete(doc, k)
	}
	doc["docstatus"], doc["__islocal"] = 0, true
	// the amendment starts the workflow over: a copied state would be refused on insert
	if wf := c.WorkflowFor(doctype); wf != nil {
		delete(doc, wf.StateField)
	}
	if d.Field("amended_from") != nil {
		doc["amended_from"] = name
	}
	// "X" → "X-1"; amending "X-1" again → "X-2"
	base := name
	if src.Str("amended_from") != "" {
		if i := strings.LastIndex(name, "-"); i > 0 {
			base = name[:i]
		}
	}
	n := 1
	for {
		cand := fmt.Sprintf("%s-%d", base, n)
		if ok, _ := c.idExists(doctype, cand); !ok {
			doc["id"] = cand
			break
		}
		n++
	}
	for _, tf := range d.TableFields() {
		for _, row := range doc.Children(tf.Fieldname) {
			delete(row, "id")
			delete(row, "parent")
		}
	}
	return doc, nil
}

// DBSet writes columns directly, bypassing validation (allowed after submit).
// It returns the new `modified` so the caller can keep its in-memory document
// in sync (B21) — zero when nothing was written.
func (c *Ctx) DBSet(doctype, name string, values Doc, updateModified bool) (time.Time, error) {
	var modified time.Time
	d, err := c.St.DocType(doctype)
	if err != nil {
		return modified, err
	}
	if err := c.writeGuard(d); err != nil {
		return modified, err
	}
	if err := c.spaceRefusal(d, true, c.IgnorePermissions()); err != nil {
		return modified, err
	}
	if d.Name == "Audit Event" {
		return modified, cerr.Permission("Audit Event records are immutable and cannot be modified")
	}
	if d.Name == "User" {
		// how a person signs in is not a column to write past the engine
		// (#167): the password is the person's, and an address another
		// person signs in with is not this row's to take
		if _, ok := values["new_password"]; ok {
			return modified, cerr.Validation("Set a password by saving the User, not with setValue")
		}
		if v, ok := values["email"]; ok {
			before := Doc{"email": nil}
			if rows, err := db.Select(c.Ctx, c.Q(), `SELECT email FROM tab_user WHERE id = $1`, name); err != nil {
				return modified, err
			} else if len(rows) > 0 {
				before["email"] = rows[0]["email"]
			}
			if err := c.joinPerson(Doc{"id": name, "email": v}, before); err != nil {
				return modified, err
			}
		}
	}
	if !c.IgnorePermissions() {
		if refused, err := c.refusedToScopedUser(d.Name); err != nil {
			return modified, err
		} else if refused {
			return modified, c.noPermission("write", d, name)
		}
	}
	// the state field and docstatus move only through a workflow transition;
	// this does not yield to c.IgnorePermissions() (raised for every background
	// job) — a job that needs to repair workflow data uses a migration patch's
	// ctx.sql instead.
	if wf := c.WorkflowFor(d.Name); wf != nil && !c.inWorkflowTransition {
		if _, ok := values[wf.StateField]; ok {
			return modified, cerr.Validation("Cannot manually modify workflow state field '{0}'. Use workflow actions to transition.", wf.StateField)
		}
		if _, ok := values["docstatus"]; ok {
			return modified, cerr.Validation("Direct submit or cancel is disabled for documents governed by workflow '{0}'", wf.Name)
		}
	}
	if d.IsSingle {
		if name != "singleton" {
			return modified, cerr.Validation("Invalid Single identity for {0}", d.Name)
		}
		if v, ok := values["id"]; ok && v != "singleton" {
			return modified, cerr.Validation("Invalid Single identity for {0}", d.Name)
		}
		if v, ok := values["docstatus"]; ok && toFloat(v) != 0 {
			return modified, cerr.Validation("Invalid Single identity or status for {0}", d.Name)
		}
	}
	if len(values) == 0 {
		return modified, nil
	}
	stored := sync.OnceValues(func() (Doc, error) { return c.GetDocIgnoringPerms(d.Name, name) })
	merged := func(stored Doc) Doc {
		m := maps.Clone(stored)
		for k, v := range values {
			m[k] = v
		}
		return m
	}
	// dbSet writes columns without hooks or validation, which is the point of
	// it — except for the two columns that hold a hierarchy together. Left
	// unchecked here, one call could put a subtree under itself and every
	// later query over it would be wrong.
	if d.IsTree {
		_, movesParent := values[d.TreeParentField()]
		_, movesGroup := values[meta.IsGroupField]
		if movesParent || movesGroup {
			if err := c.lockTree(d); err != nil {
				return modified, err
			}
			st, err := stored()
			if err != nil {
				return modified, err
			}
			if err := c.checkTree(d, merged(st), st, SaveOpts{}); err != nil {
				return modified, err
			}
		}
	}
	// nor may it leave an access rule that restricts nothing (#191)
	if d.Name == "User Permission" && slices.ContainsFunc(userPermissionRuleFields, func(k string) bool { _, ok := values[k]; return ok }) {
		st, err := stored()
		if err != nil {
			return modified, err
		}
		rule := merged(st)
		if err := c.checkMandatory(d, rule, fieldChecks{}); err != nil {
			return modified, err
		}
		if err := c.checkUserPermissionRule(d, rule); err != nil {
			return modified, err
		}
		if err := c.checkLinks(d, rule, fieldChecks{}); err != nil {
			return modified, err
		}
	}
	// setOnlyOnce holds here too, whoever writes: dbSet skips validation,
	// not the identity of the document
	if slices.ContainsFunc(d.Fields, func(f *meta.Field) bool { _, ok := values[f.Fieldname]; return f.SetOnlyOnce && ok }) {
		st, err := stored()
		if err != nil {
			return modified, err
		}
		for k, v := range values {
			if f := d.Field(k); f != nil && f.SetOnlyOnce {
				if err := c.checkSetOnce(d, f, st[k], v); err != nil {
					return modified, err
				}
			}
		}
	}
	if !c.IgnorePermissions() {
		// scope: neither the stored document nor the written values may be out
		// of the user's scope, as for Save
		if perms, err := c.UserPermissions(); err != nil {
			return modified, err
		} else if len(perms) > 0 {
			st, err := stored()
			if err != nil {
				return modified, err
			}
			// A child row's scope applies under its parent's applicable_for,
			// the same rule Save enforces (perm.go's recursion into table
			// rows). d.Name (the child DocType's own name) would miss any
			// rule scoped to the parent DocType.
			applicableFor := d.Name
			if d.IsChild {
				if pt := st.Str("parenttype"); pt != "" {
					applicableFor = pt
				}
			}
			// a share that overrides the scopes for write lifts them here too;
			// a child row is shared through its parent
			sharedDoctype, sharedName := d.Name, name
			if d.IsChild {
				sharedDoctype, sharedName = st.Str("parenttype"), st.Str("parent")
			}
			for _, doc := range []Doc{st, merged(st)} {
				if ok, err := c.checkUserPermissionsFor(d, doc, applicableFor); err != nil {
					return modified, err
				} else if !ok {
					if lifted, err := c.scopeOverridden(sharedDoctype, sharedName, "write"); err != nil {
						return modified, err
					} else if !lifted {
						return modified, c.noPermission("write", d, name)
					}
				}
			}
		}
	}
	var beforeShare Doc
	if d.Name == shareDoctype {
		rows, err := db.Select(c.Ctx, c.Q(), `SELECT "user", share_doctype, share_id, "read", "write", "share", override_scope FROM tab_document_share WHERE id = $1`, name)
		if err != nil {
			return modified, err
		}
		if len(rows) > 0 {
			beforeShare = Doc(rows[0])
		}
	}
	var beforePermission Doc
	if d.Name == "User Permission" {
		rows, err := db.Select(c.Ctx, c.Q(), `SELECT "user", allow, for_value, applicable_for FROM tab_user_permission WHERE id = $1`, name)
		if err != nil {
			return modified, err
		}
		if len(rows) > 0 {
			beforePermission = Doc(rows[0])
		}
	}
	var b db.Builder
	var sets []string
	for k, v := range values {
		f := d.Field(k)
		if !meta.HasColumnField(f) {
			if !d.IsStdColumn(k) {
				return modified, cerr.Validation("Field {0} does not exist on {1}", k, doctype)
			}
			// creation and modified are read as any Datetime is: on the
			// site's clock when they carry no offset (#203)
			if std := stdDatetime[k]; std != nil {
				if v, err = c.castValue(std, v); err != nil {
					return modified, err
				}
			}
			sets = append(sets, db.Ident(k)+" = "+b.Arg(v))
			continue
		}
		cv, err := c.castValue(f, v)
		if err != nil {
			return modified, err
		}
		sets = append(sets, db.Ident(k)+" = "+b.Arg(cv))
	}
	if updateModified {
		modified = time.Now()
		sets = append(sets, "modified = "+b.Arg(modified), "modified_by = "+b.Arg(c.User))
	}
	sql := fmt.Sprintf("UPDATE %s SET %s WHERE id = %s", db.Ident(d.TableName()), strings.Join(sets, ", "), b.Arg(name))
	tag, err := c.Q().Exec(c.Ctx, sql, b.Args...)
	if err != nil {
		// a unique index refused the value: the DuplicateEntryError insert
		// and save raise, so code can tell a collision from a failure
		written := Doc{"id": name}
		maps.Copy(written, values)
		return modified, c.duplicateErr(d, written, err)
	}
	if tag.RowsAffected() == 0 {
		return modified, cerr.NotFound("{0} {1} not found", doctype, name)
	}
	if d.Name == "User Permission" {
		afterPermission := Doc{}
		for _, field := range userPermissionRuleFields {
			afterPermission[field] = beforePermission[field]
			if value, ok := values[field]; ok {
				afterPermission[field] = value
			}
		}
		if err := c.auditAccessSaved(d, beforePermission, afterPermission); err != nil {
			return modified, err
		}
	}
	if d.Name == "Webhook" {
		if err := c.webhooksChanged(); err != nil {
			return modified, err
		}
	}
	if beforeShare != nil {
		afterShare := Doc{}
		for k, v := range beforeShare {
			afterShare[k] = v
			if value, ok := values[k]; ok {
				if f := d.Field(k); f != nil {
					if cv, err := c.castValue(f, value); err == nil {
						value = cv
					}
				}
				afterShare[k] = value
			}
		}
		if err := c.auditAccessSaved(d, beforeShare, afterShare); err != nil {
			return modified, err
		}
	}
	// only after commit: a rolled back transaction must not announce
	// changes that never took place (B20).
	c.AfterCommit(func() {
		c.publish(Event{Name: "doc_update", Doctype: doctype, DocID: name, Payload: map[string]any{"doctype": doctype, "id": name}})
	})
	return modified, nil
}

// Delete removes a document after checking links.
func (c *Ctx) Delete(doctype, name string, ignorePerms, force bool) error {
	return c.deleteWithFlags(doctype, name, ignorePerms, force, nil)
}

// deleteWithFlags is Delete with the doc.flags of the document being deleted,
// which onTrash and afterDelete share.
func (c *Ctx) deleteWithFlags(doctype, name string, ignorePerms, force bool, flags map[string]any) error {
	if flags == nil {
		flags = map[string]any{}
	}
	d, err := c.St.DocType(doctype)
	if err != nil {
		return err
	}
	if err := c.checkWritable(d.Name); err != nil {
		return err
	}
	if err := refuseVirtual(d); err != nil {
		return err
	}
	if err := c.spaceRefusal(d, true, ignorePerms || c.IgnorePermissions()); err != nil {
		return err
	}
	if doctype == "Audit Event" {
		return cerr.Permission("Audit Event records are immutable and cannot be deleted")
	}
	if d.IsSingle {
		return cerr.Validation("Single DocTypes cannot be deleted or renamed")
	}
	if err := c.lockTree(d); err != nil {
		return err
	}
	doc, err := c.GetDocIgnoringPerms(doctype, name)
	if err != nil {
		return err
	}
	if !ignorePerms && !c.IgnorePermissions() {
		if ok, err := c.HasPermission(doctype, "delete", doc); err != nil {
			return err
		} else if !ok {
			return cerr.Permission("No permission to delete {0} {1}", c.DocTypeLabel(d), name)
		}
	}
	if !c.IgnorePermissions() {
		if ok, err := c.checkUserPermissions(d, doc); err != nil {
			return err
		} else if !ok {
			return cerr.Permission("No permission to delete {0} {1}", c.DocTypeLabel(d), name)
		}
	}
	// a draft that has left the initial state is deleted only by a role that
	// may edit it there; a cancelled document keeps the rules above. This does
	// not yield to ignorePerms or c.IgnorePermissions() — ddcore.deleteDoc(...,
	// {ignorePermissions:true}) and a background job (which always runs with
	// c.IgnorePermissions() true) cannot delete a document out from under an
	// approval; data repair belongs in a migration patch's ctx.sql.
	if wf := c.WorkflowFor(doctype); wf != nil && doc.Docstatus() == 0 && c.User != "Admin" {
		st := doc.Str(wf.StateField)
		if st == "" {
			st = wf.InitialState
		}
		state := wf.GetState(st)
		if state == nil || state.Docstatus != 0 || (st != wf.InitialState && !c.workflowStateAllowsEdit(state)) {
			return cerr.Permission("No permission to delete {0} {1} in workflow state '{2}'", c.DocTypeLabel(d), name, c.St.I18n.TIn(c.Lang, meta.FieldContext(d.Name, wf.StateField), st))
		}
	}
	if doc.Docstatus() == 1 {
		return cerr.Validation("Cancel {0} {1} before deleting", c.DocTypeLabel(d), name)
	}
	if err := c.runHook(d, "onTrash", doc, nil, flags); err != nil {
		return err
	}
	// after onTrash, so a controller may still move or delete the children
	// itself; never skipped by force, which would orphan them.
	if err := c.checkTreeDelete(d, name); err != nil {
		return err
	}
	if !force {
		if err := c.acrossSpaces(d, func() error { return c.checkLinksBeforeDelete(d, name) }); err != nil {
			return err
		}
	}
	for _, tf := range d.TableFields() {
		child, err := c.St.DocType(tf.OptionsString())
		if err != nil {
			return err
		}
		for _, row := range doc.Children(tf.Fieldname) {
			for _, cf := range child.Fields {
				if cf.Fieldtype == "Vault" {
					key := c.DeriveVaultKey(child, cf, row)
					_ = c.E.VaultDel(c, key)
				}
			}
		}
		if _, err := c.Q().Exec(c.Ctx, fmt.Sprintf("DELETE FROM %s WHERE parent = $1 AND parenttype = $2", db.Ident(child.TableName())), name, doctype); err != nil {
			return err
		}
	}
	for _, f := range d.Fields {
		if f.Fieldtype == "Vault" {
			key := c.DeriveVaultKey(d, f, doc)
			_ = c.E.VaultDel(c, key)
		}
	}
	if _, err := c.Q().Exec(c.Ctx, fmt.Sprintf("DELETE FROM %s WHERE id = $1", db.Ident(d.TableName())), name); err != nil {
		return err
	}
	if err := c.recordDeletion(d, doc); err != nil {
		return err
	}
	if d.Name == "File" {
		c.deleteFileBytesAfterCommit(db.Str(doc["file_url"]))
	}
	// Attachments go with their document, and so do their bytes. Read the urls
	// before the rows disappear below.
	var attached []string
	rows, err := c.Q().Query(c.Ctx, "SELECT file_url FROM tab_file WHERE attached_to_doctype = $1 AND attached_to_id = $2", doctype, name)
	if err != nil {
		return err
	}
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			rows.Close()
			return err
		}
		attached = append(attached, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	c.deleteFileBytesAfterCommit(attached...)
	// The tables that name a document without linking to it. File was missing
	// here: deleting a document left its attachments behind, pointing at a name
	// nothing answers to. Email Delivery and Version are deliberately exempt —
	// see keepOnDelete in coreRefs.
	for _, ref := range coreRefs {
		if ref.keepOnDelete {
			continue
		}
		tag, err := c.Q().Exec(c.Ctx, fmt.Sprintf("DELETE FROM %s WHERE %s = $1 AND %s = $2",
			db.Ident(ref.table), db.Ident(ref.doctypeCol), db.Ident(ref.idCol)), doctype, name)
		if err == nil && ref.table == "tab_document_share" && tag.RowsAffected() > 0 {
			if err := c.allSharesChanged(); err != nil {
				return err
			}
		}
	}
	if err := c.runHook(d, "afterDelete", doc, nil, flags); err != nil {
		return err
	}
	if err := c.queueDocWebhooks(d.Name, doc, "on_trash"); err != nil {
		return err
	}
	if d.Name == "User Permission" {
		if err := c.auditUserPermissionRevoke(doc); err != nil {
			return err
		}
		if err := c.invalidateUserPermissionCache(doc); err != nil {
			return err
		}
	}
	if d.Name == "User" {
		if err := c.personRowDeleted(name); err != nil {
			return err
		}
	}
	if d.Name == shareDoctype {
		if err := c.auditShareDeleted(doc); err != nil {
			return err
		}
	}
	c.AfterCommit(func() {
		c.publish(Event{Name: "list_update", Payload: map[string]any{"doctype": doctype}})
	})
	return nil
}

// Rename changes a document's name and every link pointing to it.
func (c *Ctx) Rename(doctype, oldID, newID string) (string, error) {
	d, err := c.St.DocType(doctype)
	if err != nil {
		return "", err
	}
	if err := c.renameRefusal(d); err != nil {
		return "", err
	}
	newID = strings.TrimSpace(newID)
	if newID == "" || newID == oldID {
		return oldID, nil
	}
	if !d.AllowRename {
		return "", cerr.Validation("{0} cannot be renamed", c.DocTypeLabel(d))
	}
	doc, err := c.GetDoc(doctype, oldID)
	if err != nil {
		return "", err
	}
	if ok, err := c.HasPermission(doctype, "write", doc); err != nil {
		return "", err
	} else if !ok {
		return "", cerr.Permission("No permission to rename {0}", c.DocTypeLabel(d))
	}
	if ok, _ := c.idExists(doctype, newID); ok {
		return "", cerr.Duplicate("{0} {1} already exists", c.DocTypeLabel(d), newID)
	}
	if err := c.lockTree(d); err != nil {
		return "", err
	}
	flags := map[string]any{}
	if err := c.runHook(d, "beforeRename", doc, nil, flags); err != nil {
		return "", err
	}
	if err := c.acrossSpaces(d, func() error { return c.moveID(d, oldID, newID) }); err != nil {
		return "", err
	}
	doc["id"] = newID
	if err := c.runHook(d, "afterRename", doc, nil, flags); err != nil {
		return "", err
	}
	c.AfterCommit(func() {
		c.publish(Event{Name: "list_update", Payload: map[string]any{"doctype": doctype}})
	})
	return newID, nil
}

// moveID is the data half of Rename: the row, its vault keys, and every
// reference the meta and coreRefs know about. It checks nothing and runs no
// hook, which is what lets a migration rename a document its DocType does not
// allow a person to rename.
func (c *Ctx) moveID(d *meta.DocType, oldID, newID string) error {
	doctype := d.Name
	q := c.Q()
	if _, err := q.Exec(c.Ctx, fmt.Sprintf("UPDATE %s SET id = $1 WHERE id = $2", db.Ident(d.TableName())), newID, oldID); err != nil {
		return err
	}
	if d.IDGeneration.Field != "" {
		q.Exec(c.Ctx, fmt.Sprintf("UPDATE %s SET %s = $1 WHERE id = $1", db.Ident(d.TableName()), db.Ident(d.IDGeneration.Field)), newID)
	}
	// Vault keys default to "<DocType>:<Fieldname>:<name>" (DeriveVaultKey); a
	// rename must carry the default-shaped ones to the new name, or the
	// secret is orphaned under a name the document no longer answers to. A
	// custom key template is not touched — see the vault docs for the
	// limitation.
	//
	// A shared DocType is renamed out of row-level security (acrossSpaces), and
	// its secrets are the platform's: the statement says so, or it would carry
	// off the secret a tenant keeps under the same name.
	where := ""
	if !d.TenantOwned && c.Tenancy() {
		where = platformOnly
	}
	for _, f := range d.Fields {
		if f.Fieldtype != "Vault" || f.OptionsString() != "" {
			continue
		}
		oldKey := c.DeriveVaultKey(d, f, Doc{"id": oldID})
		newKey := c.DeriveVaultKey(d, f, Doc{"id": newID})
		if _, err := q.Exec(c.Ctx, "UPDATE ddcore_vault SET name = $1 WHERE name = $2"+where, newKey, oldKey); err != nil {
			return err
		}
	}
	// the document's own child rows follow it; a merge deletes them instead
	for _, other := range c.St.Meta.DocTypes {
		if other.IsChild && !other.IsVirtual() {
			if _, err := q.Exec(c.Ctx, fmt.Sprintf("UPDATE %s SET parent = $1 WHERE parent = $2 AND parenttype = $3", db.Ident(other.TableName())), newID, oldID, doctype); err != nil {
				return err
			}
		}
	}
	if err := c.repointRefs(d, oldID, newID, false); err != nil {
		return err
	}
	if d.Name == "User" {
		if err := c.personRenamed(oldID, newID); err != nil {
			return err
		}
		// the roles too: a user created later under the old name must not
		// inherit what the renamed one was granted
		if err := c.dropPersonCache(oldID); err != nil {
			return err
		}
		if err := c.dropPersonCache(newID); err != nil {
			return err
		}
	}
	return nil
}

// GetDocIgnoringPerms loads without the read check.
func (c *Ctx) GetDocIgnoringPerms(doctype, name string) (Doc, error) {
	var doc Doc
	err := c.WithIgnorePermissions(func() error {
		var e error
		doc, e = c.GetDoc(doctype, name)
		return e
	})
	return doc, err
}

func (c *Ctx) notify(d *meta.DocType, doc Doc, action string) {
	c.AfterCommit(func() {
		c.publish(Event{Name: "doc_update", Doctype: d.Name, DocID: doc.ID(), Payload: map[string]any{"doctype": d.Name, "id": doc.ID(), "action": action, "modified": doc["modified"], "user": c.User}})
		c.publish(Event{Name: "list_update", Payload: map[string]any{"doctype": d.Name}})
	})
}

func userPermissionScopeChanged(before, after Doc) bool {
	for _, field := range userPermissionRuleFields {
		if before.Str(field) != after.Str(field) {
			return true
		}
	}
	return false
}

func (c *Ctx) auditUserPermissionGrant(doc Doc) error {
	return c.Audit("permission.scope_grant", "User", doc.Str("user"), map[string]any{
		"allow":          doc.Str("allow"),
		"for_value":      doc.Str("for_value"),
		"applicable_for": doc.Str("applicable_for"),
	})
}

func (c *Ctx) auditUserPermissionRevoke(doc Doc) error {
	return c.Audit("permission.scope_revoke", "User", doc.Str("user"), map[string]any{
		"allow":     doc.Str("allow"),
		"for_value": doc.Str("for_value"),
	})
}

// ------------------------------------------------------------ hooks

// runHook runs one lifecycle event. flags is the doc.flags of the write the
// event belongs to: the hooks start from it and what they leave is written
// back into it, so every event of one write shares them. nil gives the hooks
// an empty doc.flags that nothing keeps.
func (c *Ctx) runHook(d *meta.DocType, event string, doc Doc, before Doc, flags map[string]any) error {
	rt, err := c.RT()
	if err != nil {
		return err
	}
	if !rt.HasHook(d.Name, event) {
		return nil
	}
	var bj, fj json.RawMessage
	if before != nil {
		bj = before.JSON()
	}
	if len(flags) > 0 {
		if fj, err = json.Marshal(flags); err != nil {
			return fmt.Errorf("hook %s.%s: doc.flags is not JSON: %w", d.Name, event, err)
		}
	}
	out, outFlags, err := rt.RunHook(d.Name, event, doc.JSON(), bj, fj)
	if err != nil {
		return err
	}
	var updated Doc
	if err := json.Unmarshal(out, &updated); err != nil {
		return fmt.Errorf("hook %s.%s returned invalid JSON: %w", d.Name, event, err)
	}
	for k := range doc {
		delete(doc, k)
	}
	for k, v := range updated {
		doc[k] = v
	}
	if flags != nil {
		var left map[string]any
		if err := json.Unmarshal(outFlags, &left); err != nil {
			return fmt.Errorf("hook %s.%s left a doc.flags that is not an object: %w", d.Name, event, err)
		}
		clear(flags)
		maps.Copy(flags, left)
	}
	return nil
}

// ------------------------------------------------------------ validation

func (c *Ctx) validate(d *meta.DocType, doc Doc, before Doc, opts SaveOpts) error {
	if err := c.runHook(d, "beforeValidate", doc, before, opts.Flags); err != nil {
		return err
	}
	if err := c.castAll(d, doc); err != nil {
		return err
	}
	if err := c.fetchFrom(d, doc); err != nil {
		return err
	}
	if err := c.checkReadOnlyDependsOn(d, doc, before); err != nil {
		return err
	}
	if err := c.runHook(d, "validate", doc, before, opts.Flags); err != nil {
		return err
	}
	if d.Name == "File" && before == nil {
		// Storage keys carry no tenant, and a File row is what authorizes its
		// bytes: a row naming another space's url would read that space's file
		// through /private/files, and delete it with the row.
		other, err := c.otherSpaceHoldsFile(doc.Str("file_url"))
		if err != nil {
			return err
		}
		if other {
			return cerr.Permission("{0} belongs to another tenant", doc.Str("file_url"))
		}
	}
	return c.validateFields(d, doc, opts, fieldChecks{})
}

// fieldChecks narrows the structural checks. An ordinary save wants all of
// them; an import (DAT-01) is loading documents that were already valid
// somewhere else, and has to keep what it was given rather than recompute it.
type fieldChecks struct {
	// skipFetch leaves fetchFrom alone, so a historical value is not
	// overwritten with what the link says today.
	skipFetch bool
	// skipSecretMandatory exempts Password and Vault fields from the mandatory
	// check: neither is ever exported, so a required one can only fail.
	skipSecretMandatory bool
	// deferLink says a Link field is checked after the load instead of now —
	// a self link, a cycle, or a Dynamic Link. It is asked with the DocType
	// the field belongs to, so a child table's fields can answer differently.
	deferLink func(d *meta.DocType, fieldname string) bool
}

// validateFields is the hook-free half of validate: casting and the structural
// checks, in the order a save runs them. It is what an import runs, and what
// validate runs after the app's own validate hook.
func (c *Ctx) validateFields(d *meta.DocType, doc Doc, opts SaveOpts, checks fieldChecks) error {
	if err := c.castAll(d, doc); err != nil {
		return err
	}
	if err := c.checkMandatory(d, doc, checks); err != nil {
		return err
	}
	if err := c.checkEmails(d, doc); err != nil {
		return err
	}
	if err := c.checkSelect(d, doc); err != nil {
		return err
	}
	if d.Name == "User Permission" {
		if err := c.checkUserPermissionRule(d, doc); err != nil {
			return err
		}
	}
	if !opts.IgnoreLinks {
		if err := c.checkLinks(d, doc, checks); err != nil {
			return err
		}
	}
	if err := c.checkUnique(d, doc); err != nil {
		return err
	}
	if err := c.checkUniqueKeys(d, doc); err != nil {
		return err
	}
	return c.validateChildren(d, doc, opts, checks)
}

func (c *Ctx) checkEmails(d *meta.DocType, doc Doc) error {
	for _, f := range d.Fields {
		if f.Fieldtype != "Email" || isEmpty(doc[f.Fieldname]) {
			continue
		}
		value := doc.Str(f.Fieldname)
		if d.Name == "User" && f.Fieldname == "email" && (value == "Admin" || value == "Guest") {
			continue
		}
		if !validEmail(value) {
			return cerr.Validation("{0}: \"{1}\" is not a valid email address", c.FieldLabel(d, f), value).WithTitleKey("Invalid email")
		}
	}
	return nil
}

func (c *Ctx) castAll(d *meta.DocType, doc Doc) error {
	for _, f := range d.Fields {
		if f.Fieldname == "" || meta.LayoutTypes[f.Fieldtype] || meta.IsTableType(f.Fieldtype) {
			continue
		}
		v, err := c.castValue(f, doc[f.Fieldname])
		if err != nil {
			return err
		}
		doc[f.Fieldname] = v
	}
	return nil
}

func (c *Ctx) fetchFrom(d *meta.DocType, doc Doc) error {
	for _, f := range d.Fields {
		if f.FetchFrom == "" {
			continue
		}
		parts := strings.SplitN(f.FetchFrom, ".", 2)
		lf := d.Field(parts[0])
		linkVal := doc.Str(parts[0])
		if linkVal == "" {
			if !f.ReadOnly {
				continue
			}
			doc[f.Fieldname] = nil
			continue
		}
		target := lf.OptionsString()
		if lf.Fieldtype == "Dynamic Link" {
			target = doc.Str(lf.OptionsString())
		}
		if target == "" {
			continue
		}
		// editable fetched fields keep a user value when already set
		if !f.ReadOnly && !isEmpty(doc[f.Fieldname]) {
			continue
		}
		v, err := c.GetValue(target, linkVal, parts[1])
		if err != nil {
			return err
		}
		doc[f.Fieldname] = v
	}
	return nil
}

func (c *Ctx) checkMandatory(d *meta.DocType, doc Doc, checks fieldChecks) error {
	missing, err := c.missingMandatory(d, doc, checks)
	if err != nil {
		return err
	}
	return c.mandatoryErr(d, missing)
}

// missingMandatory lists the fields of d that doc must fill and does not: a
// reqd field, or one whose mandatoryDependsOn holds on doc.
func (c *Ctx) missingMandatory(d *meta.DocType, doc Doc, checks fieldChecks) ([]*meta.Field, error) {
	var missing []*meta.Field
	for _, f := range d.Fields {
		if f.Fieldname == "" || meta.LayoutTypes[f.Fieldtype] {
			continue
		}
		req := f.Reqd
		if !req && f.MandatoryDependsOn != "" {
			ok, err := c.evalExpr(f.MandatoryDependsOn, doc)
			if err != nil {
				return nil, err
			}
			req = ok
		}
		if checks.skipSecretMandatory && (f.Fieldtype == "Vault" || f.Fieldtype == "Password") {
			// Neither ever leaves a site: an export drops both. A load cannot
			// supply what it was never given, so the record reports the
			// secret as not migrated instead of failing here.
			continue
		}
		if f.Fieldtype == "Vault" {
			if req && isEmpty(doc[f.Fieldname]) {
				if doc.ID() != "" {
					key := c.DeriveVaultKey(d, f, doc)
					has, _ := c.vaultFieldHas(d, key)
					if has {
						continue
					}
				}
				missing = append(missing, f)
			}
			continue
		}
		if req && isEmpty(doc[f.Fieldname]) {
			missing = append(missing, f)
		}
	}
	return missing, nil
}

// mandatoryErr is the error for the fields missingMandatory found, nil when
// it found none.
func (c *Ctx) mandatoryErr(d *meta.DocType, missing []*meta.Field) error {
	if len(missing) == 0 {
		return nil
	}
	labels := make([]string, len(missing))
	for i, f := range missing {
		labels[i] = c.FieldLabel(d, f)
	}
	return cerr.Mandatory("Fill in the required fields: {0}", strings.Join(labels, ", ")).WithTitleKey("Required fields")
}

// checkReadOnlyDependsOn enforces readOnlyDependsOn on the server: hiding the
// field on screen is not authorization. A field is locked when the expression
// holds on the stored document and on the one being saved: a save that
// unlocks the field may change it too, as two saves in a row would, and the
// desk, which judges the document on screen, has already let the user edit.
// It applies only to external changes; what controllers calculate afterwards
// remains permitted.
func (c *Ctx) checkReadOnlyDependsOn(d *meta.DocType, doc, before Doc) error {
	if before == nil {
		return nil
	}
	for _, f := range d.Fields {
		if f.Fieldname == "" || f.ReadOnlyDependsOn == "" || meta.LayoutTypes[f.Fieldtype] {
			continue
		}
		ro, err := c.evalExpr(f.ReadOnlyDependsOn, before)
		if err != nil {
			return err
		}
		if !ro {
			continue
		}
		if meta.IsTableType(f.Fieldtype) {
			if string(mustJSON(stripChildMeta(before.Children(f.Fieldname)))) == string(mustJSON(stripChildMeta(doc.Children(f.Fieldname)))) {
				continue
			}
		} else {
			nv, _ := c.castValue(f, doc[f.Fieldname])
			ov, _ := c.castValue(f, before[f.Fieldname])
			if db.Str(nv) == db.Str(ov) {
				continue
			}
		}
		if ro, err = c.evalExpr(f.ReadOnlyDependsOn, doc); err != nil {
			return err
		} else if !ro {
			continue
		}
		return cerr.Validation("{0} is read-only on this document", c.FieldLabel(d, f)).WithTitleKey("Read-only field")
	}
	return nil
}

func (c *Ctx) evalExpr(expr string, doc Doc) (bool, error) {
	rt, err := c.RT()
	if err != nil {
		return false, err
	}
	return rt.EvalExpr(expr, doc.JSON())
}

func (c *Ctx) checkSelect(d *meta.DocType, doc Doc) error {
	for _, f := range d.Fields {
		if f.Fieldtype != "Select" || isEmpty(doc[f.Fieldname]) {
			continue
		}
		v := doc.Str(f.Fieldname)
		ok := false
		for _, o := range f.SelectValues() {
			if o == v {
				ok = true
				break
			}
		}
		if !ok {
			return cerr.Validation("{0}: value \"{1}\" is not one of the options", c.FieldLabel(d, f), v)
		}
	}
	return nil
}

func (c *Ctx) checkLinks(d *meta.DocType, doc Doc, checks fieldChecks) error {
	for _, f := range d.Fields {
		v := doc.Str(f.Fieldname)
		if v == "" {
			continue
		}
		if checks.deferLink != nil && checks.deferLink(d, f.Fieldname) {
			continue
		}
		switch f.Fieldtype {
		case "Data":
			if err := c.checkDocTypePicker(d, f, v); err != nil {
				return err
			}
		case "Link":
			if ok, err := c.linkExists(f.OptionsString(), v); err != nil {
				return err
			} else if !ok {
				return cerr.LinkExists("{0}: {1} \"{2}\" does not exist", c.FieldLabel(d, f), f.OptionsString(), v).WithTitleKey("Invalid link")
			}
		case "Dynamic Link":
			target := doc.Str(f.OptionsString())
			if target == "" {
				return cerr.Validation("{0}: choose the type before the link", c.FieldLabel(d, f))
			}
			if _, err := c.St.DocType(target); err != nil {
				return cerr.Validation("{0}: DocType \"{1}\" does not exist", c.FieldLabel(d, f), target)
			}
			if ok, err := c.linkExists(target, v); err != nil {
				return err
			} else if !ok {
				return cerr.LinkExists("{0}: {1} \"{2}\" does not exist", c.FieldLabel(d, f), target, v).WithTitleKey("Invalid link")
			}
		}
	}
	return nil
}

// checkDocTypePicker refuses a name that is not a DocType in a Data field
// with `options: "DocType"`; any other Data holds free text.
func (c *Ctx) checkDocTypePicker(d *meta.DocType, f *meta.Field, v string) error {
	if !f.IsDocTypePicker() {
		return nil
	}
	if _, err := c.St.DocType(v); err != nil {
		return cerr.Validation("{0}: DocType \"{1}\" does not exist", c.FieldLabel(d, f), v)
	}
	return nil
}

// linkExists is what a Link may point at: a document of the target, or
// inside a tenant, for a Link to User, an operator who entered it.
func (c *Ctx) linkExists(doctype, id string) (bool, error) {
	if ok, err := c.idExists(doctype, id); err != nil || ok {
		return ok, err
	}
	return c.operatorLink(doctype, id)
}

func (c *Ctx) checkUnique(d *meta.DocType, doc Doc) error {
	for _, f := range d.DataFields() {
		if !f.Unique || isEmpty(doc[f.Fieldname]) {
			continue
		}
		rows, err := db.Select(c.Ctx, c.Q(), fmt.Sprintf("SELECT id FROM %s WHERE %s = $1 AND id <> $2 LIMIT 1", db.Ident(d.TableName()), db.Ident(f.Fieldname)), doc[f.Fieldname], doc.ID())
		if err != nil {
			return err
		}
		if len(rows) > 0 {
			return cerr.Duplicate("{0} \"{1}\" already exists on {2} {3}", c.FieldLabel(d, f), doc.Str(f.Fieldname), c.DocTypeLabel(d), rows[0]["id"]).WithTitleKey("Duplicate value")
		}
	}
	return nil
}

// checkUniqueKeys is the readable half of a compound business key: a SELECT
// before the write, so an ordinary collision can name the document already
// holding the key. The index behind it is the half that actually holds — a
// SELECT cannot see a row a concurrent transaction has not committed yet, so
// two writers can both pass here and only one can pass the index. See
// duplicateErr for what the loser is told.
func (c *Ctx) checkUniqueKeys(d *meta.DocType, doc Doc) error {
	for _, k := range d.UniqueKeys {
		where := make([]string, 0, len(k.Fields))
		args := make([]any, 0, len(k.Fields)+1)
		for _, fn := range k.Fields {
			f := d.Field(fn)
			if f == nil || outsideKey(f, doc[fn]) {
				// The index leaves this row out, so nothing is being claimed:
				// an incomplete key is an unfinished document, not a duplicate.
				where = nil
				break
			}
			args = append(args, doc[fn])
			where = append(where, fmt.Sprintf("%s = $%d", db.Ident(fn), len(args)))
		}
		if len(where) == 0 {
			continue
		}
		args = append(args, doc.ID())
		rows, err := db.Select(c.Ctx, c.Q(), fmt.Sprintf("SELECT id FROM %s WHERE %s AND id <> $%d LIMIT 1",
			db.Ident(d.TableName()), strings.Join(where, " AND "), len(args)), args...)
		if err != nil {
			return err
		}
		if len(rows) > 0 {
			return cerr.Duplicate("{0} already exists on {1} {2}",
				c.keyValues(d, k, doc), c.DocTypeLabel(d), rows[0]["id"]).WithTitleKey("Duplicate value")
		}
	}
	return nil
}

// outsideKey reports whether a value leaves its row out of the partial unique
// index — the very test the index predicate makes, and deliberately not
// isEmpty: `false` is a value to a boolean column, and calling it absent would
// let the pre-check wave through a row the index then refuses.
func outsideKey(f *meta.Field, v any) bool {
	if v == nil {
		return true
	}
	return meta.ColumnType(f.Fieldtype) == "text" && db.Str(v) == ""
}

// keyValues renders a compound key as the reader entered it — `Label "value"`
// per component — so the message names the business key and not the index.
// Each label goes through the catalogue, the way a label always does.
func (c *Ctx) keyValues(d *meta.DocType, k meta.UniqueKey, doc Doc) string {
	parts := make([]string, 0, len(k.Fields))
	for _, fn := range k.Fields {
		label := c.T(fn)
		if f := d.Field(fn); f != nil && f.Label != "" {
			label = c.FieldLabel(d, f)
		}
		parts = append(parts, fmt.Sprintf("%s \"%s\"", label, doc.Str(fn)))
	}
	return strings.Join(parts, ", ")
}

// duplicateErr turns a unique-index violation into the same sentence the
// pre-checks write. This is the path a race takes: both writers passed
// validation, and the index refused the second one.
//
// It cannot name the document already holding the key. A 23505 aborts the
// transaction, so there is no query left to ask with — which is why this
// message stops at the value where checkUniqueKeys goes on to say where.
func (c *Ctx) duplicateErr(d *meta.DocType, doc Doc, err error) error {
	idx, ok := db.UniqueViolation(err)
	if !ok {
		return err
	}
	// The index is matched by the name the planner gives it (meta.IndexName)
	// rather than read back: a long name carries a hash where its suffix was.
	// The names earlier schemes gave it count too, for a site whose migrate
	// has not renamed them yet. An index on another table, or one whose name
	// this DocType does not own, matches nothing — the collision is real, its
	// name is simply not ours.
	t := d.TableName()
	if idx == meta.PrimaryKeyName(t) {
		return cerr.Duplicate("{0} {1} already exists", c.DocTypeLabel(d), doc.ID()).WithTitleKey("Duplicate ID")
	}
	for _, k := range d.UniqueKeys {
		if namesIndex(idx, t, k.IndexSuffix()) {
			return cerr.Duplicate("{0} already exists", c.keyValues(d, k, doc)).WithTitleKey("Duplicate value")
		}
	}
	for _, f := range d.DataFields() {
		if namesIndex(idx, t, f.Fieldname) {
			return cerr.Duplicate("{0} \"{1}\" already exists", c.FieldLabel(d, f), doc.Str(f.Fieldname)).WithTitleKey("Duplicate value")
		}
	}
	return cerr.Duplicate("Duplicate value in {0}", c.DocTypeLabel(d)).WithTitleKey("Duplicate value")
}

// namesIndex reports whether idx is the index table carries for suffix, under
// the current name or one an earlier scheme gave it.
func namesIndex(idx, table, suffix string) bool {
	return idx == meta.IndexName(table, suffix) || slices.Contains(meta.LegacyIndexNames(table, suffix), idx)
}

func (c *Ctx) validateChildren(d *meta.DocType, doc Doc, opts SaveOpts, checks fieldChecks) error {
	// a hook may have set a Table MultiSelect to a list of ids
	c.normalizeMultiSelect(d, doc, nil)
	for _, tf := range d.TableFields() {
		child, _ := c.St.DocType(tf.OptionsString())
		rows := doc.Children(tf.Fieldname)
		list := make([]any, 0, len(rows))
		for i, row := range rows {
			row["doctype"], row["parenttype"], row["parentfield"], row["idx"] = child.Name, d.Name, tf.Fieldname, int64(i+1)
			row["parent"] = doc["id"]
			row["docstatus"] = doc["docstatus"]
			if err := c.castAll(child, row); err != nil {
				return err
			}
			if !checks.skipFetch {
				if err := c.fetchFrom(child, row); err != nil {
					return err
				}
			}
			if err := c.checkMandatory(child, row, checks); err != nil {
				return cerr.Validation("{0}, row {1}: {2}", c.FieldLabel(d, tf), i+1, cerr.From(err).Message).WithTitleKey("Required fields")
			}
			if err := c.checkSelect(child, row); err != nil {
				return err
			}
			if !opts.IgnoreLinks {
				if err := c.checkLinks(child, row, checks); err != nil {
					return err
				}
			}
			list = append(list, map[string]any(row))
		}
		if tf.Fieldtype == "Table MultiSelect" {
			if err := c.checkMultiSelect(d, tf, child, rows); err != nil {
				return err
			}
		}
		doc[tf.Fieldname] = list
	}
	return nil
}

func (c *Ctx) checkAllowOnSubmit(d *meta.DocType, before, doc Doc) error {
	var exempt map[string]bool
	if c.inWorkflowTransition {
		if wf := c.WorkflowFor(d.Name); wf != nil {
			exempt = map[string]bool{wf.StateField: true}
			if st := wf.FindState(doc.Str(wf.StateField)); st != nil {
				for k := range st.UpdateFields {
					exempt[k] = true
				}
			}
		}
	}
	for _, f := range d.Fields {
		if f.Fieldname == "" || meta.LayoutTypes[f.Fieldtype] || f.AllowOnSubmit || exempt[f.Fieldname] {
			continue
		}
		if meta.IsTableType(f.Fieldtype) {
			if string(mustJSON(stripChildMeta(before.Children(f.Fieldname)))) != string(mustJSON(stripChildMeta(doc.Children(f.Fieldname)))) {
				return cerr.Validation("{0} cannot be changed after submission", c.FieldLabel(d, f)).WithTitleKey("Submitted document")
			}
			continue
		}
		nv, _ := c.castValue(f, doc[f.Fieldname])
		ov, _ := c.castValue(f, before[f.Fieldname])
		if db.Str(nv) != db.Str(ov) && !(f.Fieldtype == "Datetime" && sameTime(nv, ov, c.E.Location())) {
			return cerr.Validation("{0} cannot be changed after submission", c.FieldLabel(d, f)).WithTitleKey("Submitted document")
		}
	}
	return nil
}

// checkSetOnlyOnce refuses a change to a setOnlyOnce field of a document that
// already exists: a stored value holds, an empty one may be filled once. A
// child row is held by its id, so a new row takes any value. Nothing lifts it
// — not IgnorePermissions, not a workflow's updateFields; a migration patch's
// ctx.sql is the way to repair one.
func (c *Ctx) checkSetOnlyOnce(d *meta.DocType, before, doc Doc) error {
	for _, f := range d.Fields {
		if !f.SetOnlyOnce {
			continue
		}
		// an absent key is not "unchanged": the update writes it as null
		if err := c.checkSetOnce(d, f, before[f.Fieldname], doc[f.Fieldname]); err != nil {
			return err
		}
	}
	for _, tf := range d.TableFields() {
		child, err := c.St.DocType(tf.OptionsString())
		if err != nil || !slices.ContainsFunc(child.Fields, func(f *meta.Field) bool { return f.SetOnlyOnce }) {
			continue
		}
		stored := map[string]Doc{}
		for _, row := range before.Children(tf.Fieldname) {
			stored[row.ID()] = row
		}
		for _, row := range doc.Children(tf.Fieldname) {
			if prev, ok := stored[row.ID()]; ok && row.ID() != "" {
				if err := c.checkSetOnlyOnce(child, prev, row); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// checkSetOnce compares one setOnlyOnce value with what is stored.
func (c *Ctx) checkSetOnce(d *meta.DocType, f *meta.Field, stored, v any) error {
	ov, _ := c.castValue(f, stored)
	if db.Str(ov) == "" {
		return nil
	}
	nv, _ := c.castValue(f, v)
	if db.Str(nv) != db.Str(ov) && !(f.Fieldtype == "Datetime" && sameTime(nv, ov, c.E.Location())) {
		return cerr.Validation("{0} cannot be changed once set", c.FieldLabel(d, f))
	}
	return nil
}

func stripChildMeta(rows []Doc) []Doc {
	out := make([]Doc, len(rows))
	for i, r := range rows {
		x := r.Clone()
		for _, k := range []string{"modified", "modified_by", "creation", "owner", "docstatus", "__islocal", "__unsaved", "id", "parent"} {
			delete(x, k)
		}
		out[i] = x
	}
	return out
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

func (c *Ctx) checkLinksBeforeDelete(d *meta.DocType, name string) error {
	for _, other := range c.St.Meta.DocTypes {
		if other.IsVirtual() {
			continue // no table, so nothing stored that could point here
		}
		for _, f := range other.Fields {
			if f.Computed {
				continue // no column, so nothing stored that could point here
			}
			var sql string
			var args []any
			switch {
			case f.Fieldtype == "Link" && f.OptionsString() == d.Name:
				sql = fmt.Sprintf("SELECT id, parent, parenttype FROM %s WHERE %s = $1 LIMIT 1", db.Ident(other.TableName()), db.Ident(f.Fieldname))
				args = []any{name}
			case f.Fieldtype == "Link" && c.isVirtualOver(f.OptionsString(), d.Name):
				// a Link to a union this DocType feeds stores "<DocType>:<id>"
				sql = fmt.Sprintf("SELECT id, parent, parenttype FROM %s WHERE %s = $1 LIMIT 1", db.Ident(other.TableName()), db.Ident(f.Fieldname))
				args = []any{meta.VirtualID(d.Name, name)}
			case f.Fieldtype == "Dynamic Link" && other.Field(f.OptionsString()) != nil:
				// a ToDo's reference goes with the document (coreRefs below
				// deletes it), so it is no reason to refuse the delete
				if deletedWithReference(other.TableName(), f.OptionsString(), f.Fieldname) {
					continue
				}
				sql = fmt.Sprintf("SELECT id, parent, parenttype FROM %s WHERE %s = $1 AND %s = $2 LIMIT 1", db.Ident(other.TableName()), db.Ident(f.Fieldname), db.Ident(f.OptionsString()))
				args = []any{name, d.Name}
			default:
				continue
			}
			if !other.IsChild {
				sql = strings.Replace(sql, "id, parent, parenttype", "id, NULL AS parent, NULL AS parenttype", 1)
			}
			rows, err := db.Select(c.Ctx, c.Q(), sql, args...)
			if err != nil {
				return err
			}
			if len(rows) > 0 {
				ref, refName := other.Name, db.Str(rows[0]["id"])
				if other.IsChild {
					ref, refName = db.Str(rows[0]["parenttype"]), db.Str(rows[0]["parent"])
				}
				return cerr.LinkExists("{0} {1} is linked from {2} {3}", c.DocTypeLabel(d), name, ref, refName).WithTitleKey("Cannot delete")
			}
		}
	}
	return nil
}

// ------------------------------------------------------------ write

func (c *Ctx) columnValues(d *meta.DocType, doc Doc) ([]string, []any, error) {
	if d.IsSingle && (doc.ID() != "singleton" || doc.Docstatus() != 0) {
		return nil, nil, cerr.Validation("Invalid Single identity or status for {0}", d.Name)
	}
	var cols []string
	var vals []any
	add := func(k string, v any) { cols = append(cols, db.Ident(k)); vals = append(vals, v) }
	add("id", doc["id"])
	add("owner", doc["owner"])
	add("creation", parseTimeOrNow(doc["creation"], c.E.Location()))
	add("modified", parseTimeOrNow(doc["modified"], c.E.Location()))
	add("modified_by", doc["modified_by"])
	add("docstatus", int64(doc.Docstatus()))
	if d.IsChild {
		add("parent", doc["parent"])
		add("parenttype", doc["parenttype"])
		add("parentfield", doc["parentfield"])
		add("idx", int64(toFloat(doc["idx"])))
	}
	for _, f := range d.DataFields() {
		v, err := c.castValue(f, doc[f.Fieldname])
		if err != nil {
			return nil, nil, err
		}
		add(f.Fieldname, v)
	}
	return cols, vals, nil
}

func parseTimeOrNow(v any, loc *time.Location) time.Time {
	if t := parseTime(v, loc); !t.IsZero() {
		return t
	}
	return time.Now()
}

func (c *Ctx) writeInsert(d *meta.DocType, doc Doc) error {
	cols, vals, err := c.columnValues(d, doc)
	if err != nil {
		return err
	}
	ph := make([]string, len(vals))
	for i := range vals {
		ph[i] = fmt.Sprintf("$%d", i+1)
	}
	_, err = c.Q().Exec(c.Ctx, fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", db.Ident(d.TableName()), strings.Join(cols, ", "), strings.Join(ph, ", ")), vals...)
	if err != nil {
		return c.duplicateErr(d, doc, err)
	}
	return nil
}

// writeUpdate saves the document with compare-and-swap using the `modified` timestamp
// read at the beginning of Save: if another transaction wrote in the meantime, no row
// is affected and an error on timestamp occurs, never a silent overwrite.
func (c *Ctx) writeUpdate(d *meta.DocType, doc Doc, prevModified any) error {
	cols, vals, err := c.columnValues(d, doc)
	if err != nil {
		return err
	}
	var sets []string
	var args []any
	for i, col := range cols {
		if col == `"id"` {
			continue
		}
		args = append(args, vals[i])
		sets = append(sets, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	args = append(args, doc["id"])
	sql := fmt.Sprintf("UPDATE %s SET %s WHERE id = $%d", db.Ident(d.TableName()), strings.Join(sets, ", "), len(args))
	args = append(args, parseTimeOrNil(prevModified, c.E.Location()))
	sql += fmt.Sprintf(" AND modified IS NOT DISTINCT FROM $%d", len(args))
	tag, err := c.Q().Exec(c.Ctx, sql, args...)
	if err != nil {
		return c.duplicateErr(d, doc, err)
	}
	if tag.RowsAffected() == 0 {
		return cerr.Timestamp("{0} {1} was changed by someone else. Reload and try again.", c.DocTypeLabel(d), doc.ID())
	}
	return nil
}

func parseTimeOrNil(v any, loc *time.Location) any {
	if v == nil {
		return nil
	}
	if t := parseTime(v, loc); !t.IsZero() {
		return t
	}
	return nil
}

// childIDs lists the rows already belonging to (parent, parenttype, parentfield).
func (c *Ctx) childIDs(child *meta.DocType, parent, parenttype, parentfield string) (map[string]bool, error) {
	out := map[string]bool{}
	if parent == "" {
		return out, nil
	}
	rows, err := db.Select(c.Ctx, c.Q(), fmt.Sprintf("SELECT id FROM %s WHERE parent = $1 AND parenttype = $2 AND parentfield = $3", db.Ident(child.TableName())), parent, parenttype, parentfield)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[db.Str(r["id"])] = true
	}
	return out, nil
}

func (c *Ctx) childExists(child *meta.DocType, name string) (bool, error) {
	rows, err := db.Select(c.Ctx, c.Q(), fmt.Sprintf("SELECT 1 FROM %s WHERE id = $1", db.Ident(child.TableName())), name)
	return len(rows) > 0, err
}

func (c *Ctx) writeChildren(d *meta.DocType, doc Doc) error {
	for _, tf := range d.TableFields() {
		child, _ := c.St.DocType(tf.OptionsString())
		rows := doc.Children(tf.Fieldname)
		keep := make([]any, 0, len(rows))
		now := time.Now()
		owned, err := c.childIDs(child, doc.Str("id"), d.Name, tf.Fieldname)
		if err != nil {
			return err
		}
		for i, row := range rows {
			// A row only retains its received `name` if it already belongs to this
			// parent/field. Otherwise it becomes a copy: without this, saving a
			// document would hijack another document's child row (B03).
			if n := row.Str("id"); n != "" && !owned[n] {
				taken, err := c.childExists(child, n)
				if err != nil {
					return err
				}
				if taken {
					row["id"] = randomID()
					row["creation"], row["owner"] = now, c.User
				}
			}
			if row.Str("id") == "" {
				row["id"] = randomID()
				row["creation"], row["owner"] = now, c.User
			}
			if row["creation"] == nil {
				row["creation"] = now
			}
			row["modified"], row["modified_by"] = now, c.User
			row["idx"] = int64(i + 1)
			row["docstatus"] = doc["docstatus"]
			keep = append(keep, row["id"])
			cols, vals, err := c.columnValues(child, row)
			if err != nil {
				return err
			}
			ph := make([]string, len(vals))
			var sets []string
			for j, col := range cols {
				ph[j] = fmt.Sprintf("$%d", j+1)
				if col != `"id"` && col != `"creation"` && col != `"owner"` {
					sets = append(sets, fmt.Sprintf("%s = EXCLUDED.%s", col, col))
				}
			}
			key := "id"
			// from the meta, like the table itself: inside the migration
			// that turns tenancy on, the key is already the composite one
			if child.TenantKeyed() {
				key = "tenant, id"
			}
			sql := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s) ON CONFLICT (%s) DO UPDATE SET %s",
				db.Ident(child.TableName()), strings.Join(cols, ", "), strings.Join(ph, ", "), key, strings.Join(sets, ", "))
			if _, err := c.Q().Exec(c.Ctx, sql, vals...); err != nil {
				return fmt.Errorf("%w\nSQL: %s", err, sql)
			}
			delete(row, "__islocal")
		}
		var b db.Builder
		var ph []string
		for _, n := range keep {
			ph = append(ph, b.Arg(n))
		}
		sql := fmt.Sprintf("DELETE FROM %s WHERE parent = %s AND parenttype = %s AND parentfield = %s", db.Ident(child.TableName()), b.Arg(doc["id"]), b.Arg(d.Name), b.Arg(tf.Fieldname))
		if len(ph) > 0 {
			sql += " AND id NOT IN (" + strings.Join(ph, ", ") + ")"
		}
		if _, err := c.Q().Exec(c.Ctx, sql, b.Args...); err != nil {
			return fmt.Errorf("%w\nSQL: %s %v", err, sql, b.Args)
		}
	}
	return nil
}

// isSecretField marks columns that never belong in a version diff, even
// when declared as Data.
func isSecretField(name string) bool {
	switch name {
	case "password_hash", "new_password", "password", "api_secret", "secret":
		return true
	}
	return strings.HasSuffix(name, "_password") || strings.HasSuffix(name, "_secret")
}

// ------------------------------------------------------------ versions

// versionRows copies child rows for a Version diff, without secret columns and
// with each Signature replaced by its marker.
func versionRows(cd *meta.DocType, rows []Doc) []any {
	out := make([]any, len(rows))
	for i, r := range rows {
		x := map[string]any{}
		for k, v := range r {
			if cd != nil {
				if f := cd.Field(k); f != nil && (f.Fieldtype == "Password" || f.Fieldtype == "Vault") {
					continue
				} else if f != nil && f.Fieldtype == "Signature" {
					x[k] = signatureMarker(v)
					continue
				}
			}
			if isSecretField(k) {
				continue
			}
			x[k] = v
		}
		out[i] = x
	}
	return out
}

func (c *Ctx) saveVersion(d *meta.DocType, before, after Doc) {
	changed := map[string][]any{}
	for _, f := range d.Fields {
		if f.Fieldname == "" || meta.LayoutTypes[f.Fieldtype] {
			continue
		}
		// secrets do not enter version history: Version is readable by anyone permitted to read
		// the document, and the diff would leak the password/hash (B04)
		if f.Fieldtype == "Password" || f.Fieldtype == "Vault" || isSecretField(f.Fieldname) {
			continue
		}
		var a, b any = before[f.Fieldname], after[f.Fieldname]
		if meta.IsTableType(f.Fieldtype) {
			a, b = stripChildMeta(before.Children(f.Fieldname)), stripChildMeta(after.Children(f.Fieldname))
		}
		// A Text Editor value written before rich text existed is plain text,
		// and the first save turns it into the paragraphs it always meant. The
		// stored bytes change, the content does not, so comparing what the
		// column would hold keeps that conversion out of the timeline. A Data
		// field turned Autocomplete or Barcode is the same case: the first
		// save trims whitespace nobody could see, or completes an EAN-13.
		if (f.Fieldtype == "Text Editor" || f.Fieldtype == "Autocomplete" || f.Fieldtype == "Barcode") && c.sameFieldValue(f, a, b) {
			continue
		}
		// A signature is an image of up to 64 KiB: the timeline records that
		// it changed, not two copies of it.
		if f.Fieldtype == "Signature" {
			a, b = signatureMarker(a), signatureMarker(b)
		}
		if string(mustJSON(a)) != string(mustJSON(b)) {
			if meta.IsTableType(f.Fieldtype) {
				// a child row's secrets stay out of history just as the parent's do
				cd, _ := c.St.DocType(f.OptionsString())
				changed[f.Fieldname] = []any{versionRows(cd, before.Children(f.Fieldname)), versionRows(cd, after.Children(f.Fieldname))}
				continue
			}
			changed[f.Fieldname] = []any{a, b}
		}
	}
	if before.Docstatus() != after.Docstatus() {
		changed["docstatus"] = []any{before["docstatus"], after["docstatus"]}
	}
	if len(changed) == 0 {
		return
	}
	c.insertVersion(d, after.ID(), map[string]any{"changed": changed}, false)
}

// insertVersion writes one Version row and returns its id. clock_timestamp()
// rather than now(): two versions written in one transaction — a save and then
// a delete, say — must still sort in the order they happened.
func (c *Ctx) insertVersion(d *meta.DocType, docID string, data map[string]any, deleted bool) (string, error) {
	id := randomID()
	if c.sourceTenant != "" {
		if data == nil {
			data = map[string]any{}
		}
		data["source_tenant"] = c.sourceTenant
	}
	if c.ImpersonatedBy != "" {
		if data == nil {
			data = map[string]any{}
		}
		data["impersonated_by"] = c.ImpersonatedBy
	}
	_, err := c.Q().Exec(c.Ctx, `INSERT INTO tab_version (id, owner, creation, modified, modified_by, docstatus, ref_doctype, doc_id, data, deleted)
		VALUES ($1, $2, clock_timestamp(), clock_timestamp(), $2, 0, $3, $4, $5, $6)`, id, c.User, d.Name, docID, string(mustJSON(data)), deleted)
	return id, err
}

// deletionUnrecorded are the DocTypes whose deletion writes no Version: the
// framework's own bookkeeping, where a copy of the row is noise — and, for
// Version itself, a record of a record. Their deletion is still audited.
var deletionUnrecorded = map[string]bool{
	"Version": true, "Error Log": true, "Email Delivery": true, "Webhook Delivery": true,
}

// snapshotDoc is a document as a deletion Version keeps it: every column and
// every child row, without the secrets a version never holds (B04).
func (c *Ctx) snapshotDoc(d *meta.DocType, doc Doc) map[string]any {
	out := map[string]any{}
	for k, v := range doc {
		if f := d.Field(k); f != nil {
			if f.Fieldtype == "Password" || f.Fieldtype == "Vault" {
				continue
			}
			if meta.IsTableType(f.Fieldtype) {
				cd, _ := c.St.DocType(f.OptionsString())
				out[k] = versionRows(cd, doc.Children(k))
				continue
			}
		}
		if isSecretField(k) {
			continue
		}
		out[k] = v
	}
	return out
}

// recordDeletion leaves the trace a delete must not erase (#28): a Version
// holding the document as it was, and an Audit Event saying who deleted it.
// Both go on the caller's transaction, so a delete that rolls back leaves
// neither behind.
func (c *Ctx) recordDeletion(d *meta.DocType, doc Doc) error {
	detail := map[string]any{}
	if !deletionUnrecorded[d.Name] {
		id, err := c.insertVersion(d, doc.ID(), map[string]any{"deleted": c.snapshotDoc(d, doc)}, true)
		if err != nil {
			return err
		}
		detail["version"] = id
	}
	return c.Audit("doc.delete", d.Name, doc.ID(), detail)
}

// signatureMarker stands in for a Signature's value in the timeline:
// `sha256:` and the first twelve hex digits of the data URL's hash, enough to
// tell one signature from another without storing either. Empty stays nil.
func signatureMarker(v any) any {
	s := db.Str(v)
	if v == nil || s == "" {
		return nil
	}
	sum := sha256.Sum256([]byte(s))
	return "sha256:" + hex.EncodeToString(sum[:])[:12]
}
