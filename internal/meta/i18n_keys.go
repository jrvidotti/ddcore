package meta

// TreeLabelKeys are the map keys whose value is human-facing text in the JSON
// trees that `defineWorkspace`, `defineReport` and `defineApp` produce. Those
// trees are `map[string]any` on the Go side, so translating them means walking
// them and touching exactly these keys.
//
// It is deliberately a closed list, and deliberately shared: the extractor
// (which decides what goes into the catalogue) and the runtime (which decides
// what gets translated) read the same names, so a key can never be collected
// but not translated, or the reverse.
//
// Everything absent is an identifier and must survive untouched — `name`,
// `route`, `doctype`, `report`, `icon`, `fieldname`, `options`, `color`, …
var TreeLabelKeys = map[string]bool{
	"label":       true,
	"title":       true,
	"description": true,
	"category":    true,
}

// A translation may hold for one DocType or one of its fields, for an English
// word two apps mean differently, or whose translation agrees with the noun it
// describes. The catalogue writes it as an ordinary row whose key is prefixed
// with where it holds: "Ticket.status:Closed" for a field's label, description
// and options, "Ticket:Tickets" for the DocType's own texts (#201). The runtime
// and the extractor build the key here, so neither can drift from the other.

// ContextKey is the catalogue key of text s in context.
func ContextKey(context, s string) string { return context + ":" + s }

// TextContext is where d's own label, idLabel and description belong.
func (d *DocType) TextContext() string { return d.Name }

// FieldTextContext is where the texts of f, a field of d, belong. A break
// without a fieldname is told apart by nothing, and belongs to the DocType.
func (d *DocType) FieldTextContext(f *Field) string {
	if f.Fieldname == "" {
		return d.Name
	}
	return FieldContext(d.Name, f.Fieldname)
}

// FieldContext is FieldTextContext by name.
func FieldContext(doctype, fieldname string) string { return doctype + "." + fieldname }
