// Package meta holds the DocType model: what the TS `defineDoctype` produces,
// after being executed in the JS runtime and serialized to JSON.
package meta

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/jrvidotti/ddcore/internal/barcode"
)

// fieldtype holds what a fieldtype adds to the schema: its Postgres column
// type ("" = no column), whether it holds a number and its TypeScript type
// ("" = string | null).
type fieldtype struct {
	col, tsType string
	numeric     bool
}

var fieldtypes = map[string]fieldtype{
	"Data": {col: "text"}, "Email": {col: "text"}, "Small Text": {col: "text"}, "Text": {col: "text"},
	"Text Editor": {col: "text"}, "Markdown Editor": {col: "text"}, "Code": {col: "text"}, "Color": {col: "text"},
	"Select": {col: "text"}, "Autocomplete": {col: "text"}, "Barcode": {col: "text"}, "Signature": {col: "text"},
	"Link": {col: "text"}, "Dynamic Link": {col: "text"}, "Attach": {col: "text"}, "Attach Image": {col: "text"},
	"Password": {col: "text"},
	"Int":      {col: "bigint", numeric: true}, "Duration": {col: "bigint", numeric: true}, "Rating": {col: "bigint", numeric: true},
	"Float": {col: "double precision", numeric: true}, "Currency": {col: "numeric(21,9)", numeric: true}, "Percent": {col: "numeric(21,9)", numeric: true},
	"Check": {col: "boolean", tsType: "boolean"}, "Date": {col: "date"}, "Month": {col: "date"},
	"Datetime": {col: "timestamptz"}, "Time": {col: "time"}, "JSON": {col: "jsonb", tsType: "any"},
	"Geolocation": {col: "jsonb", tsType: "GeoFeatureCollection | null"},
	"Vault":       {tsType: "{ configured?: boolean } | string | null"},
	"Table":       {}, "Table MultiSelect": {}, "Section Break": {}, "Tab Break": {}, "HTML": {}, "Report": {},
}

// Layout fieldtypes have no column.
var LayoutTypes = map[string]bool{"Section Break": true, "Tab Break": true, "HTML": true, "Report": true}

// TextAreaTypes are the fieldtypes the desk draws as a text area, the ones a
// field's rows applies to.
var TextAreaTypes = map[string]bool{"Small Text": true, "Text": true, "Markdown Editor": true, "Code": true}

// ColumnType maps a fieldtype to its Postgres column type ("" = no column).
func ColumnType(ft string) string { return fieldtypes[ft].col }

// TSType is the TypeScript type of a fieldtype's value ("" = string | null).
func TSType(ft string) string { return fieldtypes[ft].tsType }

// BulkyFieldtype reports whether a fieldtype's value is too large to index or
// to read for many rows at once: a Signature holds a PNG data URL of up to
// 64 KiB, a Geolocation up to 64 KiB of GeoJSON. Postgres refuses a btree
// entry past about 2.7 KB, so such a field cannot be unique, indexed or part
// of a key, and every place that reads it for a whole list — the title, the
// search fields, a sort — would pull every value with it.
func BulkyFieldtype(ft string) bool {
	return ft == "Signature" || ft == "Geolocation"
}

var ValidFieldTypes = []string{"Data", "Email", "Small Text", "Text", "Text Editor", "Markdown Editor", "Code", "Int", "Float", "Currency", "Percent", "Check", "Rating", "Duration", "Color", "Date", "Month", "Datetime", "Time", "Select", "Autocomplete", "Barcode", "Signature", "Geolocation", "Link", "Dynamic Link", "Table", "Table MultiSelect", "Attach", "Attach Image", "JSON", "Password", "Vault", "Section Break", "Tab Break", "HTML", "Report"}

type Field struct {
	Fieldname string `json:"fieldname,omitempty"`
	Fieldtype string `json:"fieldtype"`
	Label     string `json:"label,omitempty"`
	Options   any    `json:"options,omitempty"` // string (Link/Table/Dynamic Link) or []string (Select)
	Reqd      bool   `json:"reqd,omitempty"`
	Unique    bool   `json:"unique,omitempty"`
	Default   any    `json:"default,omitempty"`
	ReadOnly  bool   `json:"readOnly,omitempty"`
	Hidden    bool   `json:"hidden,omitempty"`
	FetchFrom string `json:"fetchFrom,omitempty"`
	// LinkTitleField, on a Link, names the field of the target this Link
	// shows as the document's title in place of the target's titleField:
	// only here, every other Link to the target keeps its titleField.
	LinkTitleField     string `json:"linkTitleField,omitempty"`
	DependsOn          string `json:"dependsOn,omitempty"`
	ReadOnlyDependsOn  string `json:"readOnlyDependsOn,omitempty"`
	MandatoryDependsOn string `json:"mandatoryDependsOn,omitempty"`
	AllowOnSubmit      bool   `json:"allowOnSubmit,omitempty"`
	InListView         bool   `json:"inListView,omitempty"`
	InStandardFilter   bool   `json:"inStandardFilter,omitempty"`
	SearchIndex        bool   `json:"searchIndex,omitempty"`
	Length             int    `json:"length,omitempty"`
	// Precision is how many decimal places the field keeps (a Currency) or
	// shows (a Float, a Percent). Nil is unset and falls back to the site;
	// 0 is a real value — whole units — so it must survive the JSON the desk
	// receives. Read it through PrecisionOr.
	Precision   *int   `json:"precision,omitempty"`
	Description string `json:"description,omitempty"`
	// DescriptionPlacement is where the desk draws Description: "below" the
	// input (the default, also when unset) or "tooltip", behind an info icon
	// after the label. A field whose label is hidden keeps it below.
	DescriptionPlacement string `json:"descriptionPlacement,omitempty"`
	Columns              int    `json:"columns,omitempty"`
	Width                string `json:"width,omitempty"`
	GridEditMode         string `json:"gridEditMode,omitempty"`
	// Rows is how many lines tall the desk draws a Small Text, Text,
	// Markdown Editor or Code field; unset keeps the fieldtype's default.
	// A grid cell keeps its compact height.
	Rows int `json:"rows,omitempty"`
	// SetOnlyOnce refuses any change to a stored value once the document
	// exists, on every write path (save, dbSet, import); an empty value may
	// be filled once. Unlike readOnly, this is enforced on the server.
	SetOnlyOnce bool `json:"setOnlyOnce,omitempty"`
	// OnDelete is what deleting the document a Link or a Dynamic Link points at
	// does to the row that holds it: OnDeleteBlock (also when unset) refuses
	// the delete, OnDeleteSetNull empties the field, OnDeleteCascade deletes
	// the referencing document too. Read it through DeleteRule.
	OnDelete string `json:"onDelete,omitempty"`
	// NoCopy keeps the value out of the desk's Duplicate, which already
	// leaves behind a unique field and a readOnly one without fetchFrom.
	NoCopy bool `json:"noCopy,omitempty"`
	// HideLabel keeps the label off the form; it still names the field in
	// exports, dialogs and error messages.
	HideLabel bool `json:"hideLabel,omitempty"`
	// GridSort is the order a Table (or Report) grid shows its rows in, and
	// GridSortable lets the user change it by clicking a column. Both change
	// the display only: a child row's idx stays what the user saved.
	GridSort     *GridSort `json:"gridSort,omitempty"`
	GridSortable bool      `json:"gridSortable,omitempty"`
	// GridExport offers the grid's rows as CSV or XLSX, when the user may
	// export the DocType; GridSelect adds row checkboxes and batch actions.
	GridExport bool `json:"gridExport,omitempty"`
	GridSelect bool `json:"gridSelect,omitempty"`
	// GridFilters are preset toggles above a Table (or Report) grid, each
	// narrowing the rows on screen. Display only, like GridSort.
	GridFilters []GridFilter `json:"gridFilters,omitempty"`
	// GridSearch names the columns a text box above a Table (or Report) grid
	// searches: case- and accent-insensitive, a Link by its id and its title.
	// Display only, like GridFilters, and combined with them.
	GridSearch []string `json:"gridSearch,omitempty"`
	// GridIndex set to false hides a Table grid's `#` column (the row's idx);
	// unset, the column shows.
	GridIndex *bool `json:"gridIndex,omitempty"`
	// GridLayout "fit" sizes a Table grid's columns to their values instead of
	// sharing the width by `columns`; the room left over goes before the row
	// buttons. Unset keeps the proportional layout.
	GridLayout string `json:"gridLayout,omitempty"`
	// GridMaxWidth caps, in px, a child field's column in a "fit" grid: a
	// longer value wraps. Ignored by the proportional layout.
	GridMaxWidth int `json:"gridMaxWidth,omitempty"`
	// GridSubField names another field of the same child DocType whose value a
	// grid draws under this field's, smaller and muted (a year-before figure
	// under a month's). The other field is usually hidden.
	GridSubField string `json:"gridSubField,omitempty"`
	// ReportFilters maps a Report field's report filter to the parent field
	// (or `id`) whose value it takes.
	ReportFilters map[string]string `json:"reportFilters,omitempty"`
	// Computed marks a field with no column: never stored, always read-only,
	// its value set by the controller's onLoad each time the form loads.
	Computed bool `json:"computed,omitempty"`
	// ShowFileName shows an Attach's file name next to its icon or thumbnail;
	// by default the desk shows only those, with the file's details on hover.
	ShowFileName bool `json:"showFileName,omitempty"`
	// MinDateField, on a Date, names another Date field of the same DocType
	// whose value is the earliest day this one takes: the desk's picker opens
	// on that month, disables the days before it and refuses an earlier typed
	// day. Desk only — the server does not enforce it.
	MinDateField string `json:"minDateField,omitempty"`
	Collapsible  bool   `json:"collapsible,omitempty"`
	Bold         bool   `json:"bold,omitempty"`
	// Permlevel groups the field under the permission rows of the same level
	// (SEC-02). Level 0 follows the DocType's own permissions; a field at a
	// higher level is read and written only by a role granted that level.
	Permlevel       int  `json:"permlevel,omitempty"`
	IgnoreUserPerms bool `json:"-"`
	// OptionColors maps a Select's canonical (English) value to an indicator
	// colour. Keyed by the value, never by its label, so it is
	// language-independent by construction.
	OptionColors map[string]string `json:"optionColors,omitempty"`
	// OptionIcons maps a Select's canonical value to an icon from the desk's
	// set, drawn in the value's indicator before its label. Keyed like
	// OptionColors; an unknown icon name fails the load.
	OptionIcons map[string]string `json:"optionIcons,omitempty"`
	// OptionIconOnly draws a Select's indicator in a table cell (a form grid,
	// the list, a report) as its icon alone, with the label as the tooltip.
	// Forms and the row dialog keep the label.
	OptionIconOnly bool `json:"optionIconOnly,omitempty"`
	// OptionLabels is the display text of each entry in Options, in the same
	// order. Options itself stays canonical English — it is what the database
	// holds.
	//
	// It is normally filled only on the translated copy the API serves. A field
	// that sets it up front is declaring itself *self-describing*: its options
	// are not catalogue keys, they are neither translated nor collected by the
	// extractor. User.language is the one that does this, with autonyms.
	OptionLabels []string `json:"optionLabels,omitempty"`
	// EmptyLabel is what a Select, or a DocType picker, shows for its empty
	// choice ("All DocTypes"), which otherwise is blank. A catalogue key.
	EmptyLabel string `json:"emptyLabel,omitempty"`
	// RenamedFrom is the fieldname this field used to have, so Plan can emit a
	// RENAME COLUMN instead of adding an empty column beside the old one. A
	// list carries a chain of renames, oldest first, for a database that
	// skipped a release.
	RenamedFrom Names `json:"renamedFrom,omitempty"`
	// Convert authorises a column-type change Plan would otherwise refuse,
	// naming the fieldtype the column still holds. It carries no SQL: a
	// conversion a plain cast cannot express is what a patch is for.
	Convert *Convert `json:"convert,omitempty"`
	// App is the app whose catalogue owns this field's text. It is empty on a
	// field the DocType declares itself, and carries the extending app's name
	// on a field added — or whose label, description or Select options were
	// overridden — by extendDoctype. The i18n extractor keys on it: a label
	// written in one app must not become a missing key in another's CSV.
	App           string   `json:"app,omitempty"`
	_             struct{} // keep JSON tags exhaustive
	SelectOptions []string `json:"-"`
}

// GridFilter is one preset filter of a grid: a toggle labelled Label that,
// when on, shows only the rows matching Filters (list-style tuples,
// `[["in_class", "=", 1]]`, or an object, `{ in_class: 1 }`). Toggles that
// are on combine with AND; Default turns one on when the form opens.
type GridFilter struct {
	Label   string          `json:"label"`
	Filters json.RawMessage `json:"filters"`
	Default bool            `json:"default,omitempty"`
}

// GridFilterOps are the operators a grid filter evaluates in the browser: the
// list's, without the tree ones, which need the database.
var GridFilterOps = map[string]bool{
	"=": true, "!=": true, ">": true, ">=": true, "<": true, "<=": true,
	"like": true, "not like": true, "in": true, "not in": true,
	"between": true, "is": true, "set": true, "not set": true,
}

// GridFilterFields parses a grid filter's Filters and returns the fields it
// names, or an error for a shape or an operator a grid cannot evaluate.
func GridFilterFields(raw json.RawMessage) ([]string, error) {
	var obj map[string]any
	if json.Unmarshal(raw, &obj) == nil && obj != nil {
		var out []string
		for k := range obj {
			out = append(out, k)
		}
		sort.Strings(out)
		if len(out) == 0 {
			return nil, fmt.Errorf("filters is empty")
		}
		return out, nil
	}
	var list [][]any
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("filters must be a list of [field, operator, value] or an object")
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("filters is empty")
	}
	var out []string
	for _, tp := range list {
		if len(tp) < 2 || len(tp) > 3 {
			return nil, fmt.Errorf("a filter is [field, operator, value] or [field, value], not %v", tp)
		}
		field, ok := tp[0].(string)
		if !ok || field == "" {
			return nil, fmt.Errorf("a filter's first element is a fieldname, not %v", tp[0])
		}
		if len(tp) == 3 {
			op, _ := tp[1].(string)
			if !GridFilterOps[strings.ToLower(op)] {
				return nil, fmt.Errorf("operator %q cannot filter a grid", op)
			}
		}
		out = append(out, field)
	}
	return out, nil
}

// GridSort is a grid's default order.
type GridSort struct {
	Field string `json:"field"`
	Order string `json:"order,omitempty"` // "asc" (the default) or "desc"
}

// Convert names the fieldtype whose column type the database still has. Naming
// it — rather than a bare "yes" — is what keeps the declaration from quietly
// authorising a different conversion two releases later.
type Convert struct {
	From string `json:"from"`
}

// Names is a `string | string[]` coming from TypeScript. A rename is written
// as one name in the common case and as a chain when a field was renamed more
// than once, so both spellings have to parse.
type Names []string

func (n *Names) UnmarshalJSON(b []byte) error {
	var one string
	if err := json.Unmarshal(b, &one); err == nil {
		if one == "" {
			*n = nil
		} else {
			*n = Names{one}
		}
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err != nil {
		return fmt.Errorf("renamedFrom must be a string or a list of strings: %w", err)
	}
	*n = many
	return nil
}

// PrecisionOr is the field's own precision, or def when the field sets none.
// A precision of 0 is the field's own — whole units — not "unset".
func (f *Field) PrecisionOr(def int) int {
	if f.Precision != nil {
		return *f.Precision
	}
	return def
}

func (f *Field) OptionsString() string {
	if s, ok := f.Options.(string); ok {
		return s
	}
	return ""
}

// DefaultRatingMax is how many stars a Rating has when `options` says nothing.
const DefaultRatingMax = 5

// MaxRatingMax is the largest rating a field may declare: past ten stars the
// control is unreadable and the value is really a Float.
const MaxRatingMax = 10

// RatingMax is how many stars the field holds. `options` carries it as a
// number, which JSON decodes as a float64, or as the string an app wrote by
// hand. Out-of-range values are refused by Validate, so this only has to agree
// with it on what the number is.
func (f *Field) RatingMax() int {
	switch o := f.Options.(type) {
	case float64:
		return int(o)
	case int:
		return o
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(o)); err == nil {
			return n
		}
	}
	return DefaultRatingMax
}

// DurationFlags are the display options a Duration accepts. They hide a unit in
// the control and in every formatted value; the stored number of seconds is
// never affected.
var DurationFlags = map[string]bool{"hideDays": true, "hideSeconds": true}

// DurationHides reports whether the field declares a display flag.
func (f *Field) DurationHides(flag string) bool {
	for _, v := range f.SelectValues() {
		if v == flag {
			return true
		}
	}
	return false
}

// BarcodeSymbology is the symbology a Barcode field draws: `options`, or
// Code128 when it declares none. Validate refuses anything barcode.Valid does
// not know, so what this returns always draws.
func (f *Field) BarcodeSymbology() string {
	if s := strings.TrimSpace(f.OptionsString()); s != "" {
		return s
	}
	return barcode.Default
}

var codeLanguageRe = regexp.MustCompile(`^[a-z0-9+#._-]*$`)

type Perm struct {
	Role    string `json:"role"`
	Read    bool   `json:"read,omitempty"`
	Write   bool   `json:"write,omitempty"`
	Create  bool   `json:"create,omitempty"`
	Delete  bool   `json:"delete,omitempty"`
	Submit  bool   `json:"submit,omitempty"`
	Cancel  bool   `json:"cancel,omitempty"`
	Amend   bool   `json:"amend,omitempty"`
	Report  bool   `json:"report,omitempty"`
	Export  bool   `json:"export,omitempty"`
	Import  bool   `json:"import,omitempty"` // load rows from a spreadsheet (Data Import)
	Share   bool   `json:"share,omitempty"`  // share one document with another user (SEC-03)
	IfOwner bool   `json:"ifOwner,omitempty"`
	// Permlevel is the field level this row grants. A row above level 0 grants
	// only read and write on that level's fields — never the document itself.
	Permlevel int `json:"permlevel,omitempty"`
}

// MaxPermlevel is the highest field permission level.
const MaxPermlevel = 9

// GloballySearchable reports whether global search looks into this DocType:
// never a child table or a Single; otherwise the explicit globalSearch flag,
// or, without one, whether the DocType declares a title or search fields.
func (d *DocType) GloballySearchable() bool {
	if d.IsChild || d.IsSingle {
		return false
	}
	if d.GlobalSearch != nil {
		return *d.GlobalSearch
	}
	// A virtual DocType's rows are its sources' documents, which global
	// search already finds; it only joins in when it opts in.
	if d.IsVirtual() {
		return false
	}
	return d.TitleField != "" || len(d.SearchFields) > 0
}

// Creatable reports whether a document of this DocType may be created from
// outside server code — the desk, the REST insert, a spreadsheet import.
func (d *DocType) Creatable() bool {
	return d.AllowCreate == nil || *d.AllowCreate
}

// MCPReachable reports whether the users' MCP may reach this DocType: unless
// it opted out with `mcp: false`, whatever the user may do over REST.
func (d *DocType) MCPReachable() bool {
	return d.MCP == nil || *d.MCP
}

// TitleIsTranslatedID reports whether a document's display title is its id
// run through the catalogue: TranslateID set and no TitleField to read instead.
func (d *DocType) TitleIsTranslatedID() bool {
	return d.TranslateID && (d.TitleField == "" || d.TitleField == "id")
}

// HasRestrictedFields reports whether any field sits above permission level 0.
func (d *DocType) HasRestrictedFields() bool {
	for _, f := range d.Fields {
		if f.Permlevel > 0 {
			return true
		}
	}
	return false
}

func (p Perm) Has(ptype string) bool {
	switch ptype {
	case "read":
		return p.Read
	case "write":
		return p.Write
	case "create":
		return p.Create
	case "delete":
		return p.Delete
	case "submit":
		return p.Submit
	case "cancel":
		return p.Cancel
	case "amend":
		return p.Amend
	case "report":
		return p.Report
	case "export":
		return p.Export
	case "import":
		return p.Import
	case "share":
		return p.Share
	}
	return false
}

// IDGeneration is how a new document gets its id: from a series, a field's
// value, a format, a hash, or a prompt to the person creating it.
type IDGeneration struct {
	Series string `json:"series,omitempty"`
	Field  string `json:"field,omitempty"`
	Hash   bool   `json:"hash,omitempty"`
	Prompt bool   `json:"prompt,omitempty"`
	Format string `json:"format,omitempty"`
}

// MaxIdentifier is Postgres's identifier limit. A longer name is silently
// truncated, and a truncated index name never compares equal to the one the
// planner wants — so migrate would drop and recreate it on every run.
const MaxIdentifier = 63

// IndexName is the name of the index a DocType's table gets for suffix (a
// fieldname, "modified", "parent", a key's IndexSuffix): "<table>__<suffix>".
//
// The double underscore is what keeps the name out of every other one in the
// schema, which Postgres keeps in a single namespace for tables and indexes.
// Snake never produces "__", so no table name holds one, and the first "__"
// of an index name is where its table ends. A single "_" let Product.model
// (tab_product_model) take the name of the Product Model table and
// Sales.order_date that of a Sales Order.date index (#149).
//
// A name past MaxIdentifier bytes keeps its first 54 bytes, "_" and 8 hex
// digits of the full name's SHA-256 — 63 bytes, the same for the same name
// every time, and distinct for two names Postgres would have truncated to one
// and the same prefix (#144).
//
// The scheme is frozen: changing it renames every index on every site.
// LegacyIndexNames lists what earlier schemes named the same index, which is
// how migrate finds and renames it.
func IndexName(table, suffix string) string {
	return fitIdentifier(table + "__" + suffix)
}

// LegacyIndexNames is what migrates before #149 named the index IndexName
// names: "<table>_<suffix>" made to fit as IndexName does, and the first
// MaxIdentifier bytes of that, which is what Postgres kept of it before #144.
// The second is left out when the name fits — it is the same name then.
func LegacyIndexNames(table, suffix string) []string {
	full := table + "_" + suffix
	if len(full) <= MaxIdentifier {
		return []string{full}
	}
	return []string{fitIdentifier(full), full[:MaxIdentifier]}
}

// PrimaryKeyName is what Postgres calls a table's primary key: "<table>_pkey",
// the table's part cut short when the whole would pass MaxIdentifier. Migrate
// gives it the same name after renaming the table, so a renamed table and one
// created under that name agree. Not IndexName: Postgres picks this name.
func PrimaryKeyName(table string) string {
	const suffix = "_pkey"
	if len(table)+len(suffix) > MaxIdentifier {
		table = table[:MaxIdentifier-len(suffix)]
	}
	return table + suffix
}

// fitIdentifier makes name fit in MaxIdentifier bytes: unchanged when it does,
// and otherwise its first 54 bytes, "_" and 8 hex digits of its SHA-256.
func fitIdentifier(name string) string {
	if len(name) <= MaxIdentifier {
		return name
	}
	sum := sha256.Sum256([]byte(name))
	return name[:MaxIdentifier-9] + "_" + hex.EncodeToString(sum[:4])
}

// UniqueKey is a business key spanning more than one column, enforced by a
// partial unique index. Naming it — rather than deriving a name from the field
// list — is what keeps the index still when the fields are reordered or
// renamed, because the planner tells indexes apart by name. The name is also
// what a duplicate error quotes, so it should read as the key, not the columns.
type UniqueKey struct {
	Name   string   `json:"name"`
	Fields []string `json:"fields"`
}

// IndexSuffix is the suffix this key occupies in the table's index namespace.
// The `uk_` infix is what lets Plan drop the keys the meta no longer declares
// without ever reaching an index it does not own.
func (k UniqueKey) IndexSuffix() string { return "uk_" + k.Name }

type DocType struct {
	Name   string `json:"name"`
	App    string `json:"app"`
	Module string `json:"module,omitempty"`
	Label  string `json:"label,omitempty"`
	// IDLabel is what the desk calls the document's id (a catalogue key):
	// "Contract No." rather than "ID". Display only — the column, filters,
	// orderBy and the API still say `id`.
	IDLabel      string       `json:"idLabel,omitempty"`
	IDGeneration IDGeneration `json:"idGeneration"`
	Submittable  bool         `json:"submittable,omitempty"`
	IsChild      bool         `json:"isChild,omitempty"`
	IsSingle     bool         `json:"isSingle,omitempty"`
	// IsTree makes the documents a hierarchy (DAT-07): a self-referencing Link
	// holds the parent and `is_group` says which documents may have children.
	// ApplyTrees adds both fields when the DocType does not declare them.
	IsTree bool `json:"isTree,omitempty"`
	// ParentField is the Link field holding the parent; TreeParentField falls
	// back to `parent_<snake(name)>`.
	ParentField string `json:"parentField,omitempty"`
	// Virtual makes the DocType a read-only union of other DocTypes (DAT-07):
	// no table, no writes, and each row is a readable row of one source.
	Virtual *VirtualDef `json:"virtual,omitempty"`
	// Shared keeps a DocType out of tenancy: one set of documents for the
	// whole site, readable from every tenant and written only by the platform.
	// It means nothing on a site without tenancy.
	Shared bool `json:"shared,omitempty"`
	// TenantOwned is computed by ApplyTenancy: the table carries the `tenant`
	// column and its rows are confined to the space they were written in.
	TenantOwned bool `json:"tenantOwned,omitempty"`
	// Space is where a tenant-owned DocType may be reached, as declared:
	// "tenant" (inside a tenant only), "any" (in the platform space too,
	// overriding the app's default) or "" (the app's default, see
	// ApplySpaces). It means nothing on a site without tenancy.
	Space string `json:"space,omitempty"`
	// TenantAccess "server", on a shared DocType, keeps it from every client
	// inside a tenant: only server code that ignores permissions reads it, or
	// inserts and saves it — in the platform space (#108).
	TenantAccess string `json:"tenantAccess,omitempty"`
	// TenantOnly is computed by ApplySpaces: a tenant-owned DocType the
	// platform space neither reads nor writes.
	TenantOnly   bool   `json:"tenantOnly,omitempty"`
	TrackChanges bool   `json:"trackChanges,omitempty"`
	AllowRename  bool   `json:"allowRename,omitempty"`
	TitleField   string `json:"titleField,omitempty"`
	// ScopeMatch says, per DocType a User Permission may allow, whether every
	// Link field to it has to hold an allowed value ("all", the default) or
	// one is enough ("any"): a document between two values of the scope (#205).
	ScopeMatch map[string]string `json:"scopeMatch,omitempty"`
	// TranslateID makes the id a catalogue key for display: the desk shows
	// the translated id wherever it shows the document's title (a Link, a
	// grid cell, the list, the form header) while the stored value stays the
	// canonical English id. Meant for DocTypes whose ids are fixed keys
	// declared in code, such as Role; it has no effect with a TitleField.
	TranslateID bool `json:"translateId,omitempty"`
	// ImageField names the Attach Image (or Attach) field that pictures a
	// document; the Desk's Cards view shows it, with an initials avatar when
	// it is empty or unreadable.
	ImageField   string   `json:"imageField,omitempty"`
	SortField    string   `json:"sortField,omitempty"`
	SortOrder    string   `json:"sortOrder,omitempty"`
	SearchFields []string `json:"searchFields,omitempty"`
	// LinkSubtitle lists the fields a Link dropdown shows under each title,
	// in order; nil keeps the default (id and searchFields). "id" is allowed.
	LinkSubtitle []string `json:"linkSubtitle,omitempty"`
	// LinkOrderBy orders a Link dropdown with nothing typed, and breaks ties
	// among the matches when something is: "field [asc|desc], ...". Empty
	// orders by the title field, then by sortField. The list keeps sortField.
	LinkOrderBy string `json:"linkOrderBy,omitempty"`
	// GlobalSearch opts a DocType in (true) or out (false) of the Desk's
	// global search; nil leaves it to GloballySearchable's default.
	GlobalSearch *bool `json:"globalSearch,omitempty"`
	// AllowCreate false says only server code creates this DocType's
	// documents: the desk offers no way to make one, Admin included, and the
	// REST insert is refused. nil is the default, creatable (see Creatable).
	AllowCreate *bool `json:"allowCreate,omitempty"`
	// MCP false keeps the DocType out of the users' MCP (/api/mcp, #184):
	// still reachable over REST and in the desk, but no tool lists, reads or
	// writes it. nil is the default, which follows REST (see MCPReachable).
	MCP *bool `json:"mcp,omitempty"`
	// Tool makes a Single a tool form (#114): edited on screen by anyone who
	// can read it, filled by its form script and never saved — the desk shows
	// no Save and keeps no draft, and every write to it is refused.
	Tool bool `json:"tool,omitempty"`
	// UniqueKeys are the compound business keys, one partial unique index each.
	UniqueKeys  []UniqueKey `json:"uniqueKeys,omitempty"`
	Fields      []*Field    `json:"fields"`
	Permissions []Perm      `json:"permissions,omitempty"`
	Description string      `json:"description,omitempty"`
	Icon        string      `json:"icon,omitempty"`
	// FormApps are the apps shipping a form script for this DocType — a
	// <snake>.form.ts, or one named after the DocType's own .doctype.ts (see
	// engine.FormScript) — the owner first and then each extension in load order. The desk loads them
	// all: form handlers accumulate, they do not replace one another.
	FormApps []string `json:"formApps,omitempty"`
	// ExtendedBy names the apps that extendDoctype'd this one, in load order.
	ExtendedBy []string `json:"extendedBy,omitempty"`
	// TextApp is the app whose catalogue owns this DocType's own label and
	// description, when an extension overrode them; empty means App. The
	// counterpart of Field.App, and used by the same extractor. It never
	// crosses the wire: what a reader sees is the translation, not its origin.
	TextApp    string   `json:"-"`
	SourceFile string   `json:"sourceFile,omitempty"`
	Controller bool     `json:"hasController,omitempty"`
	Methods    []string `json:"methods,omitempty"`
	PermHook   bool     `json:"hasPermissionHook,omitempty"`
	PermQuery  bool     `json:"hasPermissionQuery,omitempty"`
	// RenamedFrom is the DocType name this one used to have. Plan renames the
	// table and its indexes; the engine rewrites the stored references.
	RenamedFrom Names `json:"renamedFrom,omitempty"`

	fieldMap map[string]*Field
}

// Standard columns every table has. The order is the one db.stdColumns builds,
// and a unit test holds the two lists together.
var StdColumns = []string{"id", "owner", "creation", "modified", "modified_by", "docstatus"}
var ChildColumns = []string{"parent", "parenttype", "parentfield", "idx"}

func (d *DocType) TableName() string { return "tab_" + Snake(d.Name) }

// ResetFieldIndex drops the lazily built fieldname index. A copy of a DocType
// inherits the original's index, which points at the original's fields.
func (d *DocType) ResetFieldIndex() { d.fieldMap = nil }

func (d *DocType) Field(name string) *Field {
	if d.fieldMap == nil {
		d.fieldMap = map[string]*Field{}
		for _, f := range d.Fields {
			if f.Fieldname != "" {
				d.fieldMap[f.Fieldname] = f
			}
		}
	}
	return d.fieldMap[name]
}

// UniqueKey returns the compound key by name, or nil.
func (d *DocType) UniqueKey(name string) *UniqueKey {
	for i := range d.UniqueKeys {
		if d.UniqueKeys[i].Name == name {
			return &d.UniqueKeys[i]
		}
	}
	return nil
}

// HasColumnField reports whether the field is stored in a column: its
// fieldtype has one and it is not computed.
func HasColumnField(f *Field) bool {
	return f != nil && !f.Computed && ColumnType(f.Fieldtype) != ""
}

// DataFields are the fields that map to a column.
func (d *DocType) DataFields() []*Field {
	var out []*Field
	for _, f := range d.Fields {
		if HasColumnField(f) {
			out = append(out, f)
		}
	}
	return out
}

// IsTableType says whether a fieldtype stores its value as child rows: a
// Table, or a Table MultiSelect, which is the same rows edited as a list of
// links.
func IsTableType(ft string) bool { return ft == "Table" || ft == "Table MultiSelect" }

// IsNumericType says whether a fieldtype holds a number.
func IsNumericType(ft string) bool { return fieldtypes[ft].numeric }

// MultiSelectLinkField is the one Link field of a Table MultiSelect's child
// DocType, the field that holds each chosen value. Nil when the DocType has
// none or more than one, which Validate refuses.
func (d *DocType) MultiSelectLinkField() *Field {
	var link *Field
	for _, f := range d.Fields {
		if f.Fieldtype == "Link" {
			if link != nil {
				return nil
			}
			link = f
		}
	}
	return link
}

func (d *DocType) TableFields() []*Field {
	var out []*Field
	for _, f := range d.Fields {
		if IsTableType(f.Fieldtype) {
			out = append(out, f)
		}
	}
	return out
}

func (d *DocType) IsStdColumn(name string) bool {
	for _, c := range StdColumns {
		if c == name {
			return true
		}
	}
	if d.IsChild {
		for _, c := range ChildColumns {
			if c == name {
				return true
			}
		}
	}
	return d.TenantOwned && name == TenantColumn
}

// HasColumn reports whether `name` is a queryable column.
func (d *DocType) HasColumn(name string) bool {
	if d.IsStdColumn(name) {
		return true
	}
	return HasColumnField(d.Field(name))
}

var nonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

// Snake turns "Reajuste Contrato" into "reajuste_contrato".
func Snake(s string) string {
	var b strings.Builder
	for i, r := range s {
		if unicode.IsUpper(r) && i > 0 && unicode.IsLower(rune(s[i-1])) {
			b.WriteByte('_')
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return strings.Trim(nonAlnum.ReplaceAllString(b.String(), "_"), "_")
}

// Registry holds all loaded DocTypes.
type Registry struct {
	DocTypes map[string]*DocType
	// Tenancy is whether the site keeps several tenants in its database; see
	// ApplyTenancy.
	Tenancy bool
}

func NewRegistry() *Registry { return &Registry{DocTypes: map[string]*DocType{}} }

func (r *Registry) Add(d *DocType) error {
	if _, dup := r.DocTypes[d.Name]; dup {
		return fmt.Errorf("DocType %q defined twice", d.Name)
	}
	r.DocTypes[d.Name] = d
	return nil
}

func (r *Registry) Get(name string) (*DocType, bool) {
	d, ok := r.DocTypes[name]
	return d, ok
}

func (r *Registry) Names() []string {
	names := make([]string, 0, len(r.DocTypes))
	for n := range r.DocTypes {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

var fieldnameRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// Validate checks every DocType for internal consistency and cross-references.
func (r *Registry) Validate() error {
	var errs []string
	for _, d := range r.DocTypes {
		e := func(msg string, a ...any) { errs = append(errs, d.Name+": "+fmt.Sprintf(msg, a...)) }
		if d.IsSingle && (d.IsChild || d.Submittable || d.AllowRename || d.IDGeneration != (IDGeneration{})) {
			e("Single DocTypes cannot be child tables, submittable, renamable, or declare idGeneration")
		}
		if d.AllowCreate != nil && (d.IsChild || d.IsSingle) {
			e("allowCreate is for a DocType whose documents are created on their own, not a child table or a Single")
		}
		if d.Tool && !d.IsSingle {
			e("tool is for a Single DocType")
		}
		// The same failure as a long fieldname, one level up: a truncated
		// table is created again by every migrate after the first. A virtual
		// DocType has no table, so its name is free to be long.
		if n := len(d.TableName()); n > MaxIdentifier && !d.IsVirtual() {
			e("its table name %s is %d bytes, past the %d Postgres keeps — shorten the DocType name", d.TableName(), n, MaxIdentifier)
		}
		r.validateFieldOptions(d, e)
		validateReferences(d, e)
		validateUniqueKeys(d, e)
		validateTree(d, e)
		r.validateScopeMatch(d, e)
		validateVirtual(r, d, e)
		r.validateTenancy(d, e)
		validateFieldPermissions(r, d, e)
		if d.IsChild && len(d.Permissions) > 0 {
			e("a child DocType has no permissions")
		}
		r.validateFieldRenames(d, e)
	}
	if len(errs) > 0 {
		sort.Strings(errs)
		return fmt.Errorf("invalid meta:\n  %s", strings.Join(errs, "\n  "))
	}
	return nil
}

// ScopeMatchesAny reports whether one Link field of d holding an allowed value
// of allow is enough for a User Permission over it.
func (d *DocType) ScopeMatchesAny(allow string) bool {
	for name, match := range d.ScopeMatch {
		if match == "any" && strings.EqualFold(name, allow) {
			return true
		}
	}
	return false
}

// validateScopeMatch refuses a scopeMatch that would not do what it says: it
// decides who reads a document, so a typo must not pass in silence.
func (r *Registry) validateScopeMatch(d *DocType, e func(string, ...any)) {
	if len(d.ScopeMatch) > 0 && d.IsVirtual() {
		e("scopeMatch is for a DocType with documents of its own: declare it on the sources")
		return
	}
	for allow, match := range d.ScopeMatch {
		if match != "any" && match != "all" {
			e("scopeMatch: %q for %q is neither \"any\" nor \"all\"", match, allow)
			continue
		}
		if _, ok := r.DocTypes[allow]; !ok {
			e("scopeMatch: DocType %q does not exist", allow)
			continue
		}
		if allow == d.Name {
			e("scopeMatch: a rule over %s bounds its own documents by id, not by a Link", allow)
			continue
		}
		links := 0
		for _, f := range d.Fields {
			if f.Fieldtype == "Link" && strings.EqualFold(f.OptionsString(), allow) {
				links++
			}
		}
		if match == "any" && links < 2 {
			e("scopeMatch: \"any\" needs two or more Link fields to %s, and there are %d", allow, links)
		}
	}
}

// DocTypeOption is the `options` that makes a Data field a DocType picker.
const DocTypeOption = "DocType"

// IsDocTypePicker reports whether the field holds the name of a DocType,
// picked from a list: a Data with `options: "DocType"`.
func (f *Field) IsDocTypePicker() bool {
	return f.Fieldtype == "Data" && f.OptionsString() == DocTypeOption
}

// ValidDescriptionPlacement reports whether p is a placement the desk draws a
// field's description in (see Field.DescriptionPlacement); "" is the default.
func ValidDescriptionPlacement(p string) bool { return p == "" || p == "below" || p == "tooltip" }

func (r *Registry) validateFieldOptions(d *DocType, e func(string, ...any)) {
	seen := map[string]bool{}
	for _, f := range d.Fields {
		if !validFieldtype(f.Fieldtype) {
			e("invalid fieldtype %q on field %q", f.Fieldtype, f.Fieldname)
			continue // the rest of the checks assume a known fieldtype
		}
		r.validateGrid(d, f, e)
		validateOnDelete(d, f, e)
		if f.Rows < 0 {
			e("field %q: rows %d must be a positive number", f.Fieldname, f.Rows)
		} else if f.Rows > 0 && !TextAreaTypes[f.Fieldtype] {
			e("field %q: rows is for a Small Text, Text, Markdown Editor or Code field, not a %s", f.Fieldname, f.Fieldtype)
		}
		if f.DescriptionPlacement != "" && !ValidDescriptionPlacement(f.DescriptionPlacement) {
			e("field %q: descriptionPlacement %q must be \"below\" or \"tooltip\"", f.Fieldname, f.DescriptionPlacement)
		}
		if f.EmptyLabel != "" && f.Fieldtype != "Select" && !f.IsDocTypePicker() {
			e("field %q: emptyLabel is for a Select or a Data with options %q, not a %s", f.Fieldname, DocTypeOption, f.Fieldtype)
		}
		if LayoutTypes[f.Fieldtype] {
			if f.DescriptionPlacement != "" {
				e("field %q: descriptionPlacement is for a data field, not a %s", f.Fieldname, f.Fieldtype)
			}
			if f.HideLabel && f.Fieldtype != "Report" { // a Report draws its label, like a Table
				e("field %q: hideLabel is for a data field, not a %s", f.Fieldname, f.Fieldtype)
			}
			if f.SetOnlyOnce {
				e("field %q: setOnlyOnce is for a field with a stored value, not a %s", f.Fieldname, f.Fieldtype)
			}
			continue
		}
		if !fieldnameRe.MatchString(f.Fieldname) {
			e("invalid fieldname %q (use ascii snake_case)", f.Fieldname)
		}
		// The fieldname is the column's name: past the limit Postgres
		// truncates it, and every migrate after the first adds it again.
		if n := len(f.Fieldname); n > MaxIdentifier {
			e("fieldname %q is %d bytes, past the %d Postgres keeps — shorten it", f.Fieldname, n, MaxIdentifier)
		}
		if seen[f.Fieldname] {
			e("duplicate fieldname %q", f.Fieldname)
		}
		seen[f.Fieldname] = true
		if d.IsStdColumn(f.Fieldname) || f.Fieldname == "doctype" {
			e("fieldname %q is reserved", f.Fieldname)
		}
		// a table's rows come and go as rows, and a computed field is
		// never written, so neither has a stored value to hold
		if f.SetOnlyOnce && IsTableType(f.Fieldtype) {
			e("field %q: setOnlyOnce is for a field with a stored value, not a %s", f.Fieldname, f.Fieldtype)
		} else if f.SetOnlyOnce && f.Computed {
			e("field %q: setOnlyOnce is for a field with a stored value, not a computed one", f.Fieldname)
		}
		// a Currency or Percent column is numeric(21,9), so nine is the
		// most it can hold. Caught here, at migrate, rather than as a
		// silent truncation on the first save that reaches it.
		if f.Precision != nil && (*f.Precision < 0 || *f.Precision > 9) {
			e("field %q: precision %d is out of range (0 to 9)", f.Fieldname, *f.Precision)
		}
		if f.Width != "" && f.Width != "sm" && f.Width != "md" && f.Width != "lg" && f.Width != "full" {
			e("field %q: invalid width %q (must be sm, md, lg, or full)", f.Fieldname, f.Width)
		}
		r.validateLinkTitleField(f, e)
		validateMinDateField(d, f, e)
		switch f.Fieldtype {
		case "Link", "Table", "Table MultiSelect":
			target := f.OptionsString()
			if target == "" {
				e("field %q (%s) needs options naming the target DocType", f.Fieldname, f.Fieldtype)
			} else if t, ok := r.DocTypes[target]; !ok {
				e("field %q points at DocType %q, which does not exist", f.Fieldname, target)
			} else if IsTableType(f.Fieldtype) && !t.IsChild {
				e("field %q: %q is not isChild", f.Fieldname, target)
			} else if f.Fieldtype == "Table MultiSelect" {
				// The control edits one value per row, so the row has to be
				// that value and nothing a person would otherwise fill in.
				if t.MultiSelectLinkField() == nil {
					e("field %q (Table MultiSelect): %q needs exactly one Link field", f.Fieldname, target)
				}
				for _, cf := range t.Fields {
					if cf.Fieldtype != "Link" && cf.Reqd && cf.Default == nil && !LayoutTypes[cf.Fieldtype] {
						e("field %q (Table MultiSelect): %q.%s is required and has no default, which the control cannot fill", f.Fieldname, target, cf.Fieldname)
					}
				}
			}
			// The list filters a table by the value its rows link to, so the
			// row has to name exactly one.
			if t, ok := r.DocTypes[target]; ok && t.IsChild && IsTableType(f.Fieldtype) && f.InStandardFilter && t.MultiSelectLinkField() == nil {
				e("field %q (%s): inStandardFilter filters by the row's Link, and %q needs exactly one Link field", f.Fieldname, f.Fieldtype, target)
			}
		case "Vault":
			// `{name}` stood for the document key before 0.17. Now it would
			// only match a field called `name`, and without one the key
			// would carry the literal text — every document sharing one
			// secret. Caught here rather than on the first save.
			if strings.Contains(f.OptionsString(), "{name}") && d.Field("name") == nil {
				e("field %q (Vault): the key template says {name}, which is {id} since 0.17", f.Fieldname)
			}
		case "Select":
			if _, ok := f.Options.([]any); !ok {
				if _, ok := f.Options.(string); !ok {
					e("field %q (Select) needs options as a list", f.Fieldname)
				}
			}
		case "Autocomplete":
			// Suggestions are optional — an app may set them at runtime —
			// but a number or an object here is a mistake, not a list.
			switch f.Options.(type) {
			case nil, string, []any, []string:
			default:
				e("field %q (Autocomplete): options is the list of suggestions, not %v", f.Fieldname, f.Options)
			}
		case "Barcode":
			// the symbology decides what a value may be, so a typo here
			// would refuse every save instead of failing at load
			if _, ok := f.Options.(string); f.Options != nil && !ok {
				e("field %q (Barcode): options is the symbology (Code128, EAN-13, QR), not %v", f.Fieldname, f.Options)
			} else if !barcode.Valid(strings.TrimSpace(f.OptionsString())) {
				e("field %q (Barcode): unknown symbology %q (Code128, EAN-13, QR)", f.Fieldname, f.OptionsString())
			}
		case "Rating":
			// The number of stars decides what a stored value means, so a
			// typo here would silently rescale the whole column.
			if f.Options != nil {
				if n := f.RatingMax(); n < 1 || n > MaxRatingMax {
					e("field %q (Rating): options is the number of stars, 1 to %d, not %v", f.Fieldname, MaxRatingMax, f.Options)
				}
			}
		case "Duration":
			for _, flag := range f.SelectValues() {
				if !DurationFlags[flag] {
					e("field %q (Duration): unknown option %q (hideDays, hideSeconds)", f.Fieldname, flag)
				}
			}
		case "Code":
			if lang := f.OptionsString(); !codeLanguageRe.MatchString(lang) {
				e("field %q (Code): options is the language, lowercase (%q)", f.Fieldname, lang)
			}
		}
		if BulkyFieldtype(f.Fieldtype) {
			// a btree entry is capped near 2.7 KB, and a list or a filter
			// would read every row's value to show or match it
			switch {
			case f.Unique:
				e("field %q: a %s cannot be unique — its value is too large to index", f.Fieldname, f.Fieldtype)
			case f.SearchIndex:
				e("field %q: a %s cannot have a searchIndex — its value is too large to index", f.Fieldname, f.Fieldtype)
			case f.InStandardFilter:
				e("field %q: a %s cannot be inStandardFilter", f.Fieldname, f.Fieldtype)
			}
			// a child's inListView is a grid column, whose rows the form
			// has already loaded; the grid shows it as "Signed"
			if f.Fieldtype == "Signature" && f.InListView && !d.IsChild {
				e("field %q: a Signature cannot be inListView — the list would load every image", f.Fieldname)
			}
		}
		if f.Computed {
			switch {
			case d.IsVirtual():
				e("field %q: a virtual DocType cannot have computed fields", f.Fieldname)
			case ColumnType(f.Fieldtype) == "" || f.Fieldtype == "Password":
				e("field %q: a %s cannot be computed", f.Fieldname, f.Fieldtype)
			case f.FetchFrom != "" || f.Unique || f.Reqd:
				e("field %q: a computed field cannot be fetchFrom, unique or reqd", f.Fieldname)
			}
		}
		if f.FetchFrom != "" {
			parts := strings.SplitN(f.FetchFrom, ".", 2)
			if len(parts) != 2 {
				e("fetchFrom %q on field %q must be link.field", f.FetchFrom, f.Fieldname)
			} else if lf := d.Field(parts[0]); lf == nil || (lf.Fieldtype != "Link" && lf.Fieldtype != "Dynamic Link") {
				e("fetchFrom %q on field %q: %q is not a Link", f.FetchFrom, f.Fieldname, parts[0])
			}
		}
	}
}

func (r *Registry) validateFieldRenames(d *DocType, e func(string, ...any)) {
	renamedFrom := map[string]string{} // old fieldname -> the field claiming it
	for _, f := range d.Fields {
		if !validFieldtype(f.Fieldtype) || LayoutTypes[f.Fieldtype] {
			continue
		}
		for _, prev := range f.RenamedFrom {
			switch {
			case !fieldnameRe.MatchString(prev):
				e("renamedFrom %q on field %q: not a fieldname", prev, f.Fieldname)
			case prev == f.Fieldname:
				e("renamedFrom on field %q names the field itself", f.Fieldname)
			case d.IsStdColumn(prev) || prev == "doctype":
				e("renamedFrom %q on field %q is a reserved column", prev, f.Fieldname)
			case prev == "name":
				// `name` was the document key before 0.17 and migrate has
				// already moved it to `id` by the time a rename is planned,
				// so this would find no column to move. A field may be
				// called `name` now; it just cannot claim the old key.
				e("renamedFrom %q on field %q: `name` was the document key before 0.17, and migrate moves it to `id` on its own", prev, f.Fieldname)
			case renamedFrom[prev] != "":
				// Two fields claiming the same old column would race for it.
				e("field %q and field %q both declare renamedFrom %q", renamedFrom[prev], f.Fieldname, prev)
			}
			renamedFrom[prev] = f.Fieldname
		}
		if cv := f.Convert; cv != nil {
			switch {
			case !validFieldtype(cv.From):
				e("convert.from %q on field %q is not a fieldtype", cv.From, f.Fieldname)
			case ColumnType(cv.From) == "":
				e("convert.from %q on field %q has no column", cv.From, f.Fieldname)
			case ColumnType(cv.From) == ColumnType(f.Fieldtype):
				e("convert on field %q: %s and %s are the same column type, there is nothing to convert",
					f.Fieldname, cv.From, f.Fieldtype)
			}
		}
	}
	// a → b while a is also a live field is fine: the rename runs first and
	// the new a is added after, and so is a chain, a → b with b → c, which
	// runs c's rename first (#197). a ↔ b is a swap, which no single migration
	// can do — one of the two names is always occupied — and so is any longer
	// cycle. Every old name has one claimant, so from a field the claimants
	// form a single path, and a cycle is a path that comes back.
	reported := map[string]bool{}
	for _, f := range d.Fields {
		start := f.Fieldname
		if renamedFrom[start] == "" || reported[start] {
			continue
		}
		cycle := []string{start}
		for cur := renamedFrom[start]; cur != "" && len(cycle) <= len(d.Fields); cur = renamedFrom[cur] {
			if cur == start {
				for _, n := range cycle {
					reported[n] = true
				}
				if len(cycle) == 2 {
					e("fields %q and %q swap names; a swap needs a third name and a release in between", cycle[0], cycle[1])
				} else {
					e("fields %s rename into each other in a cycle; break it with a third name and a release in between", strings.Join(quoteAll(cycle), ", "))
				}
				break
			}
			if d.Field(cur) == nil {
				break
			}
			cycle = append(cycle, cur)
		}
	}
	for _, prev := range d.RenamedFrom {
		switch {
		case strings.TrimSpace(prev) == "":
			e("renamedFrom is empty")
		case prev == d.Name:
			e("renamedFrom names the DocType itself")
		case r.DocTypes[prev] != nil:
			e("renamedFrom %q is a DocType that still exists", prev)
		case Snake(prev) == Snake(d.Name):
			e("renamedFrom %q and %q are the same table, there is nothing to rename", prev, d.Name)
		}
	}
}

func quoteAll(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = strconv.Quote(n)
	}
	return out
}

func validateReferences(d *DocType, e func(string, ...any)) {
	if d.IDLabel != "" && strings.TrimSpace(d.IDLabel) == "" {
		e("idLabel is blank")
	}
	if d.IDGeneration.Field != "" && d.Field(d.IDGeneration.Field) == nil {
		e("idGeneration.field %q does not exist", d.IDGeneration.Field)
	}
	// A field can be renamed and leave these behind pointing at a name
	// nothing answers to. They are the half of a rename the declaration
	// cannot do for you, so the meta refuses to load until they follow.
	//
	// All three may also name a standard column — `titleField: "name"` and
	// `searchFields: ["name"]` are both documented — so those are not a
	// dangling reference.
	named := func(what, fieldname string) {
		if fieldname != "" && !d.IsStdColumn(fieldname) && d.Field(fieldname) == nil {
			e("%s %q does not exist", what, fieldname)
		}
	}
	named("titleField", d.TitleField)
	named("sortField", d.SortField)
	// No permlevel check: a restricted photo only shows as the avatar.
	if d.ImageField != "" {
		if f := d.Field(d.ImageField); f == nil {
			e("imageField %q does not exist", d.ImageField)
		} else if f.Fieldtype != "Attach Image" && f.Fieldtype != "Attach" {
			e("imageField %q is a %s, not an Attach Image or Attach field", d.ImageField, f.Fieldtype)
		}
	}
	for _, sf := range d.SearchFields {
		named("searchFields", sf)
	}
	for _, lf := range d.LinkSubtitle {
		named("linkSubtitle", lf)
	}
	linkOrder, err := d.LinkOrder()
	if err != nil {
		e("linkOrderBy: %v", err)
	}
	for _, o := range linkOrder {
		named("linkOrderBy", o.Field)
	}
	// These are read for every row of a list, a search or a Link's
	// dropdown, so a value of up to 64 KiB cannot be one of them.
	bulky := func(what, fieldname string) {
		if f := d.Field(fieldname); f != nil && BulkyFieldtype(f.Fieldtype) {
			e("%s %q is a %s, whose value is too large to list or sort by", what, fieldname, f.Fieldtype)
		}
	}
	bulky("titleField", d.TitleField)
	bulky("sortField", d.SortField)
	for _, sf := range d.SearchFields {
		bulky("searchFields", sf)
	}
	for _, lf := range d.LinkSubtitle {
		bulky("linkSubtitle", lf)
	}
	for _, o := range linkOrder {
		bulky("linkOrderBy", o.Field)
	}
}

func validFieldtype(ft string) bool { _, ok := fieldtypes[ft]; return ok }

// validateUniqueKeys checks the compound business keys. Everything here is
// refused at load rather than at migrate: a key that cannot become an index is
// a declaration that would silently enforce nothing.
func validateUniqueKeys(d *DocType, e func(string, ...any)) {
	if len(d.UniqueKeys) == 0 {
		return
	}
	switch {
	case d.IsChild:
		e("uniqueKeys: a child DocType has no business key of its own — declare it on the parent")
		return
	case d.IsSingle:
		e("uniqueKeys: a single DocType holds one document, so there is nothing to keep unique")
		return
	case d.IsVirtual():
		e("uniqueKeys: a virtual DocType has no table to hold an index")
		return
	}
	names := map[string]bool{}
	sets := map[string]string{}
	for _, k := range d.UniqueKeys {
		switch {
		case !fieldnameRe.MatchString(k.Name):
			e("uniqueKeys %q is not a valid name (use ascii snake_case)", k.Name)
			continue
		case names[k.Name]:
			e("uniqueKeys %q is declared twice", k.Name)
			continue
		}
		names[k.Name] = true
		// The index is named after the key, so the key's name is what has to
		// fit — and a name that only fits after truncation is one migrate
		// would rebuild forever.
		if n := len(d.TableName()) + 1 + len(k.IndexSuffix()); n > MaxIdentifier {
			e("uniqueKeys %q: its index name would be %d bytes, past the %d Postgres keeps — shorten the key name", k.Name, n, MaxIdentifier)
		}
		// A field of that name would want the very same index name.
		if f := d.Field(k.IndexSuffix()); f != nil {
			e("uniqueKeys %q: field %q would claim the same index name", k.Name, f.Fieldname)
		}
		if len(k.Fields) < 2 {
			e("uniqueKeys %q spans %d field(s); a key spans two or more — one field is `unique: true`", k.Name, len(k.Fields))
			continue
		}
		seen, ok := map[string]bool{}, true
		for _, fn := range k.Fields {
			f := d.Field(fn)
			switch {
			case seen[fn]:
				e("uniqueKeys %q lists field %q twice", k.Name, fn)
				ok = false
			case d.IsStdColumn(fn) || fn == "doctype":
				e("uniqueKeys %q: %q is a standard column, not a business field", k.Name, fn)
				ok = false
			case f == nil:
				e("uniqueKeys %q: field %q does not exist", k.Name, fn)
				ok = false
			case !HasColumnField(f):
				e("uniqueKeys %q: field %q is a %s, which has no column of its own", k.Name, fn, f.Fieldtype)
				ok = false
			case BulkyFieldtype(f.Fieldtype):
				e("uniqueKeys %q: field %q is a %s, whose value is too large to index", k.Name, fn, f.Fieldtype)
				ok = false
			}
			seen[fn] = true
		}
		if !ok {
			continue
		}
		// Order decides the index, never the constraint: two keys over the
		// same fields in any order are two names for one index.
		cols := append([]string(nil), k.Fields...)
		sort.Strings(cols)
		set := strings.Join(cols, "\x00")
		if prev, dup := sets[set]; dup {
			e("uniqueKeys %q and %q cover the same fields", prev, k.Name)
			continue
		}
		sets[set] = k.Name
	}
}

// validateFieldPermissions checks permlevel declarations (SEC-02). A field that
// identifies or describes a document outside its own form — its name, title,
// search text — is shown to everyone who may see the document, so it cannot
// be restricted; nor can a level-0 field copy a restricted value in.
func validateFieldPermissions(r *Registry, d *DocType, e func(string, ...any)) {
	for _, f := range d.Fields {
		if f.Permlevel < 0 || f.Permlevel > MaxPermlevel {
			e("field %q: permlevel %d is out of range (0 to %d)", f.Fieldname, f.Permlevel, MaxPermlevel)
		}
		if f.Permlevel > 0 && LayoutTypes[f.Fieldtype] {
			e("field %q: a %s holds no value, so it has no permlevel", f.Fieldname, f.Fieldtype)
		}
		if f.FetchFrom != "" && f.Permlevel == 0 {
			parts := strings.SplitN(f.FetchFrom, ".", 2)
			if len(parts) == 2 {
				if lf := d.Field(parts[0]); lf != nil && lf.Fieldtype == "Link" {
					if t, ok := r.DocTypes[lf.OptionsString()]; ok {
						if src := t.Field(parts[1]); src != nil && src.Permlevel > 0 {
							e("field %q: fetchFrom %q copies a permlevel %d field into a permlevel 0 one", f.Fieldname, f.FetchFrom, src.Permlevel)
						}
					}
				}
			}
		}
	}
	level0 := func(what, fieldname string) {
		if f := d.Field(fieldname); f != nil && f.Permlevel > 0 {
			e("%s %q has permlevel %d; it identifies the document and must be permlevel 0", what, fieldname, f.Permlevel)
		}
	}
	level0("titleField", d.TitleField)
	level0("idGeneration.field", d.IDGeneration.Field)
	for _, sf := range d.SearchFields {
		level0("searchFields", sf)
	}
	for _, lf := range d.LinkSubtitle {
		level0("linkSubtitle", lf)
	}
	// the order a dropdown comes in would tell a reader the hidden value
	if linkOrder, err := d.LinkOrder(); err == nil {
		for _, o := range linkOrder {
			level0("linkOrderBy", o.Field)
		}
	}
	for _, name := range idFormatFields(d.IDGeneration.Format) {
		level0("idGeneration.format", name)
	}
	for _, p := range d.Permissions {
		if p.Permlevel < 0 || p.Permlevel > MaxPermlevel {
			e("permission for %q: permlevel %d is out of range (0 to %d)", p.Role, p.Permlevel, MaxPermlevel)
			continue
		}
		if p.Permlevel > 0 && (p.Create || p.Delete || p.Submit || p.Cancel || p.Amend || p.Report || p.Export || p.Import || p.Share || p.IfOwner) {
			e("permission for %q at permlevel %d may only grant read and write", p.Role, p.Permlevel)
		}
	}
}

// OrderTerm is one column of an ordering.
type OrderTerm struct {
	Field string
	Desc  bool
}

// LinkOrder parses LinkOrderBy: comma-separated "field", "field asc" or
// "field desc" terms.
func (d *DocType) LinkOrder() ([]OrderTerm, error) {
	var out []OrderTerm
	if strings.TrimSpace(d.LinkOrderBy) == "" {
		return nil, nil
	}
	for _, p := range strings.Split(d.LinkOrderBy, ",") {
		toks := strings.Fields(p)
		if len(toks) == 0 || len(toks) > 2 {
			return nil, fmt.Errorf("invalid term %q; write \"field\", \"field asc\" or \"field desc\"", strings.TrimSpace(p))
		}
		t := OrderTerm{Field: toks[0]}
		if len(toks) == 2 {
			switch strings.ToLower(toks[1]) {
			case "asc":
			case "desc":
				t.Desc = true
			default:
				return nil, fmt.Errorf("invalid term %q; write \"field\", \"field asc\" or \"field desc\"", strings.TrimSpace(p))
			}
		}
		out = append(out, t)
	}
	return out, nil
}

var idFormatRe = regexp.MustCompile(`\{([a-z][a-z0-9_]*)\}`)

func idFormatFields(format string) []string {
	var out []string
	for _, m := range idFormatRe.FindAllStringSubmatch(format, -1) {
		out = append(out, m[1])
	}
	return out
}

// SelectValues returns the Select options as strings.
func (f *Field) SelectValues() []string {
	switch o := f.Options.(type) {
	case []any:
		out := make([]string, 0, len(o))
		for _, v := range o {
			out = append(out, fmt.Sprint(v))
		}
		return out
	case []string:
		return o
	case string:
		return strings.Split(o, "\n")
	}
	return nil
}

// HasController reports whether the doctype has permission hooks in TS.
func (d *DocType) HasController() bool { return d.PermHook || d.PermQuery }

var asciiIdent = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// ValidIdentAscii checks app names and similar identifiers.
func ValidIdentAscii(s string) bool { return asciiIdent.MatchString(s) }

// validateMinDateField checks a Date's minDateField: another Date field of
// the same DocType, whose value the desk reads from the same document (or row).
func validateMinDateField(d *DocType, f *Field, e func(string, ...any)) {
	if f.MinDateField == "" {
		return
	}
	if f.Fieldtype != "Date" {
		e("field %q: minDateField is for a Date field, not a %s", f.Fieldname, f.Fieldtype)
		return
	}
	if f.MinDateField == f.Fieldname {
		e("field %q: minDateField names the field itself", f.Fieldname)
		return
	}
	// d.Fields, not d.Field: the lookup map is cached, and validation runs
	// while extensions are still adding fields
	var t *Field
	for _, g := range d.Fields {
		if g.Fieldname == f.MinDateField {
			t = g
		}
	}
	switch {
	case t == nil:
		e("field %q: minDateField %q is not a field of %q", f.Fieldname, f.MinDateField, d.Name)
	case t.Fieldtype != "Date":
		e("field %q: minDateField %q is a %s, not a Date", f.Fieldname, f.MinDateField, t.Fieldtype)
	}
}

// validateLinkTitleField checks a Link's linkTitleField. Its value is read
// like a titleField (raw SQL for every Link shown, whatever the user may
// read), so it follows the titleField rules: an existing, non-bulky,
// permlevel 0 field of the target.
func (r *Registry) validateLinkTitleField(f *Field, e func(string, ...any)) {
	if f.LinkTitleField == "" {
		return
	}
	if f.Fieldtype != "Link" {
		e("field %q: linkTitleField is for a Link field, not a %s", f.Fieldname, f.Fieldtype)
		return
	}
	t, ok := r.DocTypes[f.OptionsString()]
	if !ok {
		return // the missing target is reported on its own
	}
	switch {
	case t.IsVirtual():
		e("field %q: linkTitleField is not supported on a Link to a virtual DocType (%q)", f.Fieldname, t.Name)
	case t.TranslateID:
		e("field %q: linkTitleField is not supported on a Link to %q, whose title is its translated id", f.Fieldname, t.Name)
	case f.LinkTitleField == "id":
	default:
		tf := t.Field(f.LinkTitleField)
		switch {
		case tf == nil && !t.IsStdColumn(f.LinkTitleField):
			e("field %q: linkTitleField %q is not a field of %q", f.Fieldname, f.LinkTitleField, t.Name)
		case tf == nil:
		case LayoutTypes[tf.Fieldtype] || IsTableType(tf.Fieldtype) || tf.Computed:
			e("field %q: linkTitleField %q of %q has no column to read", f.Fieldname, f.LinkTitleField, t.Name)
		case tf.Fieldtype == "Password" || tf.Fieldtype == "Vault":
			e("field %q: linkTitleField %q of %q is a %s, which holds a secret", f.Fieldname, f.LinkTitleField, t.Name, tf.Fieldtype)
		case BulkyFieldtype(tf.Fieldtype):
			e("field %q: linkTitleField %q of %q is a %s, whose value is too large to list or sort by", f.Fieldname, f.LinkTitleField, t.Name, tf.Fieldtype)
		case tf.Permlevel > 0:
			e("field %q: linkTitleField %q of %q has permlevel %d; a title must be permlevel 0", f.Fieldname, f.LinkTitleField, t.Name, tf.Permlevel)
		}
	}
}

// LinkTitleKey is the key titles go under for a Link: its target, or
// "<target>|<linkTitleField>" when the Link shows another field of the
// target, so the two never share one entry (the `_linkTitles` of a form, a
// list's `titles`, the desk's cache).
func LinkTitleKey(target, titleField string) string {
	if titleField == "" {
		return target
	}
	return target + "|" + titleField
}

// DeclaredLinkTitle reports whether some Link field shows `field` of
// `target` as its title (linkTitleField). The endpoints that take a title
// field from the client read only such a column.
func (r *Registry) DeclaredLinkTitle(target, field string) bool {
	for _, d := range r.DocTypes {
		for _, f := range d.Fields {
			if f.LinkTitleField == field && f.Fieldtype == "Link" && f.OptionsString() == target {
				return true
			}
		}
	}
	return false
}

// validateGrid checks the grid properties (gridSort, gridSortable,
// gridExport, gridSelect, gridFilters, gridSearch), which only a Table or a Report field has,
// gridIndex and gridLayout, which only a Table has, a child field's
// gridMaxWidth and gridSubField, and a Report field's own report and filters.
func (r *Registry) validateGrid(d *DocType, f *Field, e func(string, ...any)) {
	isGrid := f.Fieldtype == "Table" || f.Fieldtype == "Report"
	if !isGrid && (f.GridSort != nil || f.GridSortable || f.GridExport || f.GridSelect) {
		e("field %q: gridSort, gridSortable, gridExport and gridSelect are for a Table or a Report field, not a %s", f.Fieldname, f.Fieldtype)
	}
	if f.Fieldtype != "Table" && f.GridIndex != nil {
		e("field %q: gridIndex is for a Table field, not a %s", f.Fieldname, f.Fieldtype)
	}
	if f.GridLayout != "" {
		if f.Fieldtype != "Table" {
			e("field %q: gridLayout is for a Table field, not a %s", f.Fieldname, f.Fieldtype)
		} else if f.GridLayout != "fit" {
			e("field %q: gridLayout %q must be \"fit\" (or unset, for the proportional layout)", f.Fieldname, f.GridLayout)
		}
	}
	if f.GridMaxWidth != 0 {
		if !d.IsChild || LayoutTypes[f.Fieldtype] || IsTableType(f.Fieldtype) {
			e("field %q: gridMaxWidth is for a field of a child DocType, shown in a grid", f.Fieldname)
		} else if f.GridMaxWidth < 0 {
			e("field %q: gridMaxWidth %d must be a positive width in px", f.Fieldname, f.GridMaxWidth)
		}
	}
	if f.GridSubField != "" {
		sub := d.Field(f.GridSubField)
		switch {
		case !d.IsChild || LayoutTypes[f.Fieldtype] || IsTableType(f.Fieldtype):
			e("field %q: gridSubField is for a field of a child DocType, shown in a grid", f.Fieldname)
		case f.GridSubField == f.Fieldname:
			e("field %q: gridSubField names the field itself", f.Fieldname)
		case sub == nil || LayoutTypes[sub.Fieldtype] || IsTableType(sub.Fieldtype):
			e("field %q: gridSubField %q is not a data field of %s", f.Fieldname, f.GridSubField, d.Name)
		}
	}
	if !isGrid && f.GridFilters != nil {
		e("field %q: gridFilters is for a Table or a Report field, not a %s", f.Fieldname, f.Fieldtype)
	}
	if !isGrid && f.GridSearch != nil {
		e("field %q: gridSearch is for a Table or a Report field, not a %s", f.Fieldname, f.Fieldtype)
	}
	if isGrid {
		var child *DocType
		if f.Fieldtype == "Table" {
			child = r.DocTypes[f.OptionsString()]
		}
		for i, gf := range f.GridFilters {
			if strings.TrimSpace(gf.Label) == "" {
				e("field %q: gridFilters[%d] needs a label", f.Fieldname, i)
			}
			fields, err := GridFilterFields(gf.Filters)
			if err != nil {
				e("field %q: gridFilters[%d]: %v", f.Fieldname, i, err)
				continue
			}
			// a Report's columns come from its execute: only a Table's
			// fields can be checked here
			for _, fn := range fields {
				if child == nil || fn == "idx" || child.IsStdColumn(fn) {
					continue
				}
				if cf := child.Field(fn); cf == nil || LayoutTypes[cf.Fieldtype] || IsTableType(cf.Fieldtype) {
					e("field %q: gridFilters[%d] filters on %q, which is not a field of %q", f.Fieldname, i, fn, child.Name)
				}
			}
		}
		if f.GridSearch != nil && len(f.GridSearch) == 0 {
			e("field %q: gridSearch names no column", f.Fieldname)
		}
		// hidden fields may be searched: a name kept off the grid still
		// finds its row
		for i, fn := range f.GridSearch {
			if strings.TrimSpace(fn) == "" {
				e("field %q: gridSearch[%d] is empty", f.Fieldname, i)
				continue
			}
			if child == nil || fn == "idx" || child.IsStdColumn(fn) {
				continue
			}
			if cf := child.Field(fn); cf == nil || LayoutTypes[cf.Fieldtype] || IsTableType(cf.Fieldtype) {
				e("field %q: gridSearch[%d] %q is not a field of %q", f.Fieldname, i, fn, child.Name)
			}
		}
	}
	if f.Fieldtype != "Report" && f.ReportFilters != nil {
		e("field %q: reportFilters is for a Report field, not a %s", f.Fieldname, f.Fieldtype)
	}
	if gs := f.GridSort; gs != nil && isGrid {
		if gs.Order != "" && gs.Order != "asc" && gs.Order != "desc" {
			e("field %q: gridSort.order %q must be asc or desc", f.Fieldname, gs.Order)
		}
		if gs.Field == "" {
			e("field %q: gridSort needs a field", f.Fieldname)
		} else if f.Fieldtype == "Table" && gs.Field != "idx" {
			// a Report's columns come from its execute, so only a Table's
			// sort field can be checked here
			if t := r.DocTypes[f.OptionsString()]; t != nil {
				if cf := t.Field(gs.Field); cf == nil || LayoutTypes[cf.Fieldtype] || IsTableType(cf.Fieldtype) {
					e("field %q: gridSort.field %q is not a field of %q", f.Fieldname, gs.Field, t.Name)
				} else if BulkyFieldtype(cf.Fieldtype) {
					e("field %q: gridSort.field %q is a %s, which has no order to sort by", f.Fieldname, gs.Field, cf.Fieldtype)
				}
			}
		}
	}
	if f.Fieldtype != "Report" {
		return
	}
	if !fieldnameRe.MatchString(f.Fieldname) {
		e("invalid fieldname %q on a Report field (use ascii snake_case)", f.Fieldname)
	}
	if f.OptionsString() == "" {
		e("field %q (Report) needs options naming the report", f.Fieldname)
	}
	if d.IsChild {
		e("field %q: a child DocType cannot have a Report field", f.Fieldname)
	}
	for filter, from := range f.ReportFilters {
		if from != "id" && !d.IsStdColumn(from) {
			if pf := d.Field(from); pf == nil || LayoutTypes[pf.Fieldtype] || IsTableType(pf.Fieldtype) {
				e("field %q: reportFilters.%s takes %q, which is not a field of %q", f.Fieldname, filter, from, d.Name)
			}
		}
	}
}
