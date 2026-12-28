package meta

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSnake(t *testing.T) {
	for in, want := range map[string]string{"Reajuste Contrato": "reajuste_contrato", "Imovel": "imovel", "HasRole": "has_role", "User": "user"} {
		if got := Snake(in); got != want {
			t.Errorf("Snake(%q)=%q want %q", in, got, want)
		}
	}
}
func TestValidate(t *testing.T) {
	r := NewRegistry()
	r.Add(&DocType{Name: "A", Fields: []*Field{{Fieldname: "x", Fieldtype: "Link", Options: "B"}}})
	if err := r.Validate(); err == nil {
		t.Fatal("expected error for link to non-existent DocType")
	}
	r.Add(&DocType{Name: "B", Fields: []*Field{{Fieldname: "y", Fieldtype: "Data"}}})
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestVaultFieldtype(t *testing.T) {
	if ColumnType("Vault") != "" {
		t.Fatalf("expected ColumnType(Vault) == \"\", got %q", ColumnType("Vault"))
	}
	r := NewRegistry()
	d := &DocType{
		Name: "Conta",
		Fields: []*Field{
			{Fieldname: "titulo", Fieldtype: "Data"},
			{Fieldname: "api_token", Fieldtype: "Vault", Options: "asaas:token:{id}"},
		},
	}
	r.Add(d)
	if err := r.Validate(); err != nil {
		t.Fatalf("validation failed for DocType with Vault field: %v", err)
	}

	dfs := d.DataFields()
	if len(dfs) != 1 || dfs[0].Fieldname != "titulo" {
		t.Fatalf("expected DataFields to exclude Vault field, got %v", dfs)
	}
}

func TestFieldGridEditModeRoundTripsThroughJSON(t *testing.T) {
	var field Field
	if err := json.Unmarshal([]byte(`{"fieldtype":"Table","gridEditMode":"dialog"}`), &field); err != nil {
		t.Fatal(err)
	}
	if field.GridEditMode != "dialog" {
		t.Fatalf("GridEditMode=%q want dialog", field.GridEditMode)
	}
	b, err := json.Marshal(field)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"fieldtype":"Table","gridEditMode":"dialog"}` {
		t.Fatalf("json=%s", b)
	}
}

func TestFieldWidthRoundTripsThroughJSON(t *testing.T) {
	var field Field
	if err := json.Unmarshal([]byte(`{"fieldtype":"Percent","width":"sm"}`), &field); err != nil {
		t.Fatal(err)
	}
	if field.Width != "sm" {
		t.Fatalf("Width=%q want sm", field.Width)
	}
	b, err := json.Marshal(field)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"fieldtype":"Percent","width":"sm"}` {
		t.Fatalf("json=%s", b)
	}
}

func TestFieldWidthValidation(t *testing.T) {
	for _, w := range []string{"sm", "md", "lg", "full"} {
		r := NewRegistry()
		r.Add(&DocType{Name: "Doc", Fields: []*Field{{Fieldname: "pct", Fieldtype: "Percent", Width: w}}})
		if err := r.Validate(); err != nil {
			t.Fatalf("width %q should be valid: %v", w, err)
		}
	}

	r := NewRegistry()
	r.Add(&DocType{Name: "Doc", Fields: []*Field{{Fieldname: "pct", Fieldtype: "Percent", Width: "xl"}}})
	if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "invalid width") {
		t.Fatalf("expected invalid width error, got %v", err)
	}
}

func TestColumnBreakIsNoLongerAValidFieldtype(t *testing.T) {
	r := NewRegistry()
	// a legacy Column Break carried no fieldname; two of them must not also
	// read as an invalid or duplicate fieldname
	r.Add(&DocType{Name: "Contract", Fields: []*Field{
		{Fieldname: "title", Fieldtype: "Data"},
		{Fieldtype: "Column Break"},
		{Fieldtype: "Column Break"},
	}})
	err := r.Validate()
	if err == nil {
		t.Fatal("expected an invalid fieldtype error, got nil")
	}
	lines := strings.Split(strings.TrimPrefix(err.Error(), "invalid meta:\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("want one error per Column Break, got %d: %q", len(lines), err)
	}
	for _, line := range lines {
		if got, want := strings.TrimSpace(line), `Contract: invalid fieldtype "Column Break" on field ""`; got != want {
			t.Fatalf("error %q, want %q", got, want)
		}
	}
}

func TestEmailIsATextFieldtype(t *testing.T) {
	if got := ColumnType("Email"); got != "text" {
		t.Fatalf("ColumnType(Email)=%q want text", got)
	}
	r := NewRegistry()
	r.Add(&DocType{Name: "Contact", Fields: []*Field{{Fieldname: "email", Fieldtype: "Email"}}})
	if err := r.Validate(); err != nil {
		t.Fatalf("Email fieldtype should be valid: %v", err)
	}
}

func TestMonthIsADateFieldtype(t *testing.T) {
	if got := ColumnType("Month"); got != "date" {
		t.Fatalf("ColumnType(Month)=%q want date", got)
	}
	r := NewRegistry()
	r.Add(&DocType{Name: "Lancamento", Fields: []*Field{{Fieldname: "competencia", Fieldtype: "Month"}}})
	if err := r.Validate(); err != nil {
		t.Fatalf("Month fieldtype should be valid: %v", err)
	}
}

// renamedFrom and convert are permanent declarations in the meta, so a mistake
// in one lives on. Validate refuses them at load, before any DDL is planned.

func TestRenamedFromAcceptsAStringOrAChain(t *testing.T) {
	var f Field
	if err := json.Unmarshal([]byte(`{"fieldtype":"Data","renamedFrom":"old"}`), &f); err != nil {
		t.Fatal(err)
	}
	if len(f.RenamedFrom) != 1 || f.RenamedFrom[0] != "old" {
		t.Fatalf("string form: %v", f.RenamedFrom)
	}
	f = Field{}
	if err := json.Unmarshal([]byte(`{"fieldtype":"Data","renamedFrom":["a","b"]}`), &f); err != nil {
		t.Fatal(err)
	}
	if len(f.RenamedFrom) != 2 || f.RenamedFrom[1] != "b" {
		t.Fatalf("list form: %v", f.RenamedFrom)
	}
	f = Field{}
	if err := json.Unmarshal([]byte(`{"fieldtype":"Data","renamedFrom":7}`), &f); err == nil {
		t.Fatal("a number is not a fieldname")
	}
}

func TestValidateRejectsBadRenamedFrom(t *testing.T) {
	cases := []struct {
		name, want string
		doctype    *DocType
	}{
		{"itself", "names the field itself", &DocType{Name: "A", Fields: []*Field{
			{Fieldname: "x", Fieldtype: "Data", RenamedFrom: Names{"x"}}}}},
		{"reserved", "reserved column", &DocType{Name: "A", Fields: []*Field{
			{Fieldname: "x", Fieldtype: "Data", RenamedFrom: Names{"docstatus"}}}}},
		{"two claimants", "both declare renamedFrom", &DocType{Name: "A", Fields: []*Field{
			{Fieldname: "x", Fieldtype: "Data", RenamedFrom: Names{"old"}},
			{Fieldname: "y", Fieldtype: "Data", RenamedFrom: Names{"old"}}}}},
		{"swap", "swap names", &DocType{Name: "A", Fields: []*Field{
			{Fieldname: "x", Fieldtype: "Data", RenamedFrom: Names{"y"}},
			{Fieldname: "y", Fieldtype: "Data", RenamedFrom: Names{"x"}}}}},
		{"cycle", "in a cycle", &DocType{Name: "A", Fields: []*Field{
			{Fieldname: "x", Fieldtype: "Data", RenamedFrom: Names{"z"}},
			{Fieldname: "y", Fieldtype: "Data", RenamedFrom: Names{"x"}},
			{Fieldname: "z", Fieldtype: "Data", RenamedFrom: Names{"y"}}}}},
		{"doctype itself", "names the DocType itself", &DocType{Name: "A", RenamedFrom: Names{"A"},
			Fields: []*Field{{Fieldname: "x", Fieldtype: "Data"}}}},
		{"same table", "the same table", &DocType{Name: "My Thing", RenamedFrom: Names{"MyThing"},
			Fields: []*Field{{Fieldname: "x", Fieldtype: "Data"}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := NewRegistry()
			r.Add(tc.doctype)
			err := r.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("wanted an error mentioning %q, got %v", tc.want, err)
			}
		})
	}
}

// TestValidateAcceptsARenameChain — a → b and b → c in one release is a chain,
// which migrate orders (#197), not a cycle.
func TestValidateAcceptsARenameChain(t *testing.T) {
	r := NewRegistry()
	r.Add(&DocType{Name: "A", Fields: []*Field{
		{Fieldname: "department", Fieldtype: "Data", RenamedFrom: Names{"line"}},
		{Fieldname: "section", Fieldtype: "Data", RenamedFrom: Names{"department"}}}})
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidateRejectsBadConvert(t *testing.T) {
	cases := []struct {
		name, want string
		field      *Field
	}{
		{"unknown fieldtype", "is not a fieldtype",
			&Field{Fieldname: "x", Fieldtype: "Currency", Convert: &Convert{From: "Money"}}},
		{"no column", "has no column",
			&Field{Fieldname: "x", Fieldtype: "Currency", Convert: &Convert{From: "Section Break"}}},
		{"nothing to convert", "nothing to convert",
			&Field{Fieldname: "x", Fieldtype: "Data", Convert: &Convert{From: "Select"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := NewRegistry()
			r.Add(&DocType{Name: "A", Fields: []*Field{tc.field}})
			err := r.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("wanted an error mentioning %q, got %v", tc.want, err)
			}
		})
	}
}

// Renaming a → b while a new field takes the freed name is legal, and is the
// one shape that looks like a swap but is not: the rename runs first.
func TestValidateAllowsReusingTheFreedName(t *testing.T) {
	r := NewRegistry()
	r.Add(&DocType{Name: "A", Fields: []*Field{
		{Fieldname: "b", Fieldtype: "Data", RenamedFrom: Names{"a"}},
		{Fieldname: "a", Fieldtype: "Int"},
	}})
	if err := r.Validate(); err != nil {
		t.Fatalf("reusing a freed name should be allowed: %v", err)
	}
}

// The half of a rename the declaration cannot do: titleField, sortField and
// searchFields name a field by string, and a rename leaves them dangling.
func TestValidateRejectsDanglingFieldReferences(t *testing.T) {
	cases := []struct {
		name, want string
		doctype    *DocType
	}{
		{"titleField", "titleField", &DocType{Name: "A", TitleField: "gone",
			Fields: []*Field{{Fieldname: "x", Fieldtype: "Data"}}}},
		{"sortField", "sortField", &DocType{Name: "A", SortField: "gone",
			Fields: []*Field{{Fieldname: "x", Fieldtype: "Data"}}}},
		{"searchFields", "searchFields", &DocType{Name: "A", SearchFields: []string{"gone"},
			Fields: []*Field{{Fieldname: "x", Fieldtype: "Data"}}}},
		{"linkSubtitle", "linkSubtitle", &DocType{Name: "A", LinkSubtitle: []string{"gone"},
			Fields: []*Field{{Fieldname: "x", Fieldtype: "Data"}}}},
		{"linkOrderBy", "linkOrderBy", &DocType{Name: "A", LinkOrderBy: "x asc, gone desc",
			Fields: []*Field{{Fieldname: "x", Fieldtype: "Data"}}}},
		{"linkOrderBy direction", "linkOrderBy", &DocType{Name: "A", LinkOrderBy: "x upward",
			Fields: []*Field{{Fieldname: "x", Fieldtype: "Data"}}}},
		{"linkOrderBy empty term", "linkOrderBy", &DocType{Name: "A", LinkOrderBy: "x,,modified",
			Fields: []*Field{{Fieldname: "x", Fieldtype: "Data"}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := NewRegistry()
			r.Add(tc.doctype)
			err := r.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("wanted an error mentioning %q, got %v", tc.want, err)
			}
		})
	}
	// All three may name a standard column, which is not in Fields:
	// `titleField: "id"` and `searchFields: ["id"]` are both documented.
	r := NewRegistry()
	r.Add(&DocType{Name: "A", SortField: "modified", TitleField: "id", SearchFields: []string{"id", "x"}, LinkOrderBy: "x DESC, id",
		Fields: []*Field{{Fieldname: "x", Fieldtype: "Data"}}})
	if err := r.Validate(); err != nil {
		t.Fatalf("a standard column is not a dangling reference: %v", err)
	}
}

// imageField names the picture of a document: an Attach Image or an Attach,
// at any permlevel — a reader who cannot see it gets the initials avatar.
func TestValidateImageField(t *testing.T) {
	fields := func() []*Field {
		return []*Field{
			{Fieldname: "name_", Fieldtype: "Data"},
			{Fieldname: "photo", Fieldtype: "Attach Image"},
			{Fieldname: "scan", Fieldtype: "Attach"},
			{Fieldname: "secret_photo", Fieldtype: "Attach Image", Permlevel: 1},
		}
	}
	for _, ok := range []string{"photo", "scan", "secret_photo"} {
		r := NewRegistry()
		r.Add(&DocType{Name: "A", ImageField: ok, Fields: fields()})
		if err := r.Validate(); err != nil {
			t.Errorf("imageField %q: %v", ok, err)
		}
	}
	for field, want := range map[string]string{
		"gone":  `imageField "gone" does not exist`,
		"name_": `imageField "name_" is a Data, not an Attach Image or Attach field`,
	} {
		r := NewRegistry()
		r.Add(&DocType{Name: "A", ImageField: field, Fields: fields()})
		if err := r.Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("imageField %q: wanted %q, got %v", field, want, err)
		}
	}
}

// idLabel heads the name column; a blank one would leave it headed by nothing.
func TestValidateRejectsABlankIDLabel(t *testing.T) {
	r := NewRegistry()
	r.Add(&DocType{Name: "A", IDLabel: "  ", Fields: []*Field{{Fieldname: "x", Fieldtype: "Data"}}})
	if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "idLabel") {
		t.Fatalf("wanted an error mentioning idLabel, got %v", err)
	}
	var d DocType
	if err := json.Unmarshal([]byte(`{"name":"B","idLabel":"Contract No."}`), &d); err != nil || d.IDLabel != "Contract No." {
		t.Fatalf("idLabel did not round-trip: %q, %v", d.IDLabel, err)
	}
}

// precision 0 is a real value — a Currency in whole units — and must reach
// the desk as such: an omitempty int dropped it, and the desk then showed
// the site's cents (#159).
func TestPrecisionZeroIsDistinctFromUnset(t *testing.T) {
	var zero, unset Field
	if err := json.Unmarshal([]byte(`{"fieldname":"budget","fieldtype":"Currency","precision":0}`), &zero); err != nil {
		t.Fatal(err)
	}
	if zero.Precision == nil || *zero.Precision != 0 || zero.PrecisionOr(2) != 0 {
		t.Fatalf("precision 0 was read as unset: %v", zero.Precision)
	}
	if b, _ := json.Marshal(&zero); !strings.Contains(string(b), `"precision":0`) {
		t.Fatalf("precision 0 was dropped from the JSON: %s", b)
	}
	if err := json.Unmarshal([]byte(`{"fieldname":"total","fieldtype":"Currency"}`), &unset); err != nil {
		t.Fatal(err)
	}
	if unset.Precision != nil || unset.PrecisionOr(2) != 2 {
		t.Fatalf("an absent precision is not unset: %v", unset.Precision)
	}
	if b, _ := json.Marshal(&unset); strings.Contains(string(b), "precision") {
		t.Fatalf("an unset precision was serialized: %s", b)
	}
}

// numeric(21,9) cannot hold more than nine decimal places, so a field asking
// for more is a developer error and belongs at migrate rather than in a silent
// truncation on the first save.
func TestPrecisionBeyondTheColumnIsRefused(t *testing.T) {
	r := NewRegistry()
	r.Add(&DocType{Name: "Fatura", Fields: []*Field{
		{Fieldname: "total", Fieldtype: "Currency", Label: "Total", Precision: new(12)},
	}})
	err := r.Validate()
	if err == nil {
		t.Fatal("precision 12 was accepted")
	}
	if !strings.Contains(err.Error(), "precision") {
		t.Fatalf("error does not name the problem: %v", err)
	}

	ok := NewRegistry()
	ok.Add(&DocType{Name: "Fatura", Fields: []*Field{
		{Fieldname: "total", Fieldtype: "Currency", Label: "Total", Precision: new(9)},
		{Fieldname: "peso", Fieldtype: "Float", Label: "Peso"},
	}})
	if err := ok.Validate(); err != nil {
		t.Fatalf("a valid precision was refused: %v", err)
	}
}

// rows sets how tall a text area is drawn; on any other fieldtype it would
// do nothing, so it is refused at load rather than ignored.
func TestRowsIsForATextArea(t *testing.T) {
	ok := NewRegistry()
	ok.Add(&DocType{Name: "Bot", Fields: []*Field{
		{Fieldname: "instructions", Fieldtype: "Markdown Editor", Label: "Instructions", Rows: 20},
		{Fieldname: "notes", Fieldtype: "Small Text", Label: "Notes", Rows: 4},
		{Fieldname: "query", Fieldtype: "Code", Label: "Query", Options: "sql", Rows: 12},
		{Fieldname: "body", Fieldtype: "Text", Label: "Body"},
	}})
	if err := ok.Validate(); err != nil {
		t.Fatalf("rows on a text area was refused: %v", err)
	}

	for _, c := range []struct {
		f    *Field
		want string
	}{
		{&Field{Fieldname: "instructions", Fieldtype: "Text", Label: "Instructions", Rows: -1}, "rows -1 must be a positive number"},
		{&Field{Fieldname: "title", Fieldtype: "Data", Label: "Title", Rows: 3}, "rows is for a Small Text, Text, Markdown Editor or Code field, not a Data"},
		{&Field{Fieldname: "sec", Fieldtype: "Section Break", Rows: 3}, "not a Section Break"},
	} {
		r := NewRegistry()
		r.Add(&DocType{Name: "Bot", Fields: []*Field{c.f}})
		err := r.Validate()
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s with rows %d: want an error containing %q, got %v", c.f.Fieldtype, c.f.Rows, c.want, err)
		}
	}
	// a display property, so another app may make a text area taller
	if !FieldProps["rows"] {
		t.Error("an extension cannot set rows")
	}
}

// descriptionPlacement moves a field's description behind an info icon (#176). An unknown
// value would leave it below without a word, so it is refused at load, as on a field that
// draws no description.
func TestDescriptionPlacement(t *testing.T) {
	ok := NewRegistry()
	ok.Add(&DocType{Name: "Bot", Fields: []*Field{
		{Fieldname: "show", Fieldtype: "Select", Label: "Show As", Options: []any{"Total", "Average"}, Description: "How each cell adds up", DescriptionPlacement: "tooltip"},
		{Fieldname: "notes", Fieldtype: "Small Text", Label: "Notes", Description: "Free text", DescriptionPlacement: "below"},
	}})
	if err := ok.Validate(); err != nil {
		t.Fatalf("a valid descriptionPlacement was refused: %v", err)
	}
	for _, c := range []struct {
		f    *Field
		want string
	}{
		{&Field{Fieldname: "show", Fieldtype: "Data", Label: "Show", DescriptionPlacement: "popover"}, `field "show": descriptionPlacement "popover" must be "below" or "tooltip"`},
		{&Field{Fieldname: "sec", Fieldtype: "Section Break", DescriptionPlacement: "tooltip"}, `field "sec": descriptionPlacement is for a data field, not a Section Break`},
	} {
		r := NewRegistry()
		r.Add(&DocType{Name: "Bot", Fields: []*Field{c.f}})
		err := r.Validate()
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want an error containing %q, got %v", c.f.Fieldname, c.want, err)
		}
	}
	if !FieldProps["descriptionPlacement"] {
		t.Error("an extension cannot set descriptionPlacement")
	}
}

// emptyLabel names the empty choice of a list (#191); on a field with no such
// choice it would show nowhere, so it is refused at load.
func TestEmptyLabel(t *testing.T) {
	for _, c := range []struct {
		f  *Field
		ok bool
	}{
		{&Field{Fieldname: "kind", Fieldtype: "Select", Label: "Kind", Options: []any{"A"}, EmptyLabel: "Any"}, true},
		{&Field{Fieldname: "applies_to", Fieldtype: "Data", Label: "Applies To", Options: "DocType", EmptyLabel: "All DocTypes"}, true},
		{&Field{Fieldname: "note", Fieldtype: "Data", Label: "Note", EmptyLabel: "None"}, false},
		{&Field{Fieldname: "sec", Fieldtype: "Section Break", EmptyLabel: "None"}, false},
	} {
		r := NewRegistry()
		r.Add(&DocType{Name: "Rule", Fields: []*Field{c.f}})
		if err := r.Validate(); (err == nil) != c.ok {
			t.Errorf("%s %s: %v, want ok=%v", c.f.Fieldtype, c.f.Fieldname, err, c.ok)
		}
	}
	if !FieldProps["emptyLabel"] {
		t.Error("an extension cannot set emptyLabel")
	}
}

// DAT-05 — a compound business key becomes a partial unique index, so every
// way it could fail to become one is refused at load. A declaration that
// silently enforces nothing is worse than no declaration at all.
func TestValidateRejectsBadUniqueKeys(t *testing.T) {
	fields := func() []*Field {
		return []*Field{
			{Fieldname: "customer", Fieldtype: "Data", Label: "Customer"},
			{Fieldname: "invoice_no", Fieldtype: "Data", Label: "Invoice no"},
			{Fieldname: "lines", Fieldtype: "Table", Options: "Invoice Line"},
			{Fieldname: "layout", Fieldtype: "Section Break"},
		}
	}
	long := strings.Repeat("x", 60)
	cases := []struct {
		name, want string
		keys       []UniqueKey
		mutate     func(*DocType)
	}{
		{"unknown field", `field "gone" does not exist`,
			[]UniqueKey{{Name: "k", Fields: []string{"customer", "gone"}}}, nil},
		{"standard column", "is a standard column",
			[]UniqueKey{{Name: "k", Fields: []string{"customer", "owner"}}}, nil},
		{"child table", "which has no column",
			[]UniqueKey{{Name: "k", Fields: []string{"customer", "lines"}}}, nil},
		{"layout field", "which has no column",
			[]UniqueKey{{Name: "k", Fields: []string{"customer", "layout"}}}, nil},
		{"one field", "spans 1 field",
			[]UniqueKey{{Name: "k", Fields: []string{"customer"}}}, nil},
		{"no fields", "spans 0 field",
			[]UniqueKey{{Name: "k"}}, nil},
		{"repeated field", `lists field "customer" twice`,
			[]UniqueKey{{Name: "k", Fields: []string{"customer", "customer"}}}, nil},
		{"duplicate key name", `"k" is declared twice`, []UniqueKey{
			{Name: "k", Fields: []string{"customer", "invoice_no"}},
			{Name: "k", Fields: []string{"invoice_no", "customer"}},
		}, nil},
		// Order decides the index, never the constraint, so the same fields in
		// either order are one key wearing two names.
		{"same fields", "cover the same fields", []UniqueKey{
			{Name: "a", Fields: []string{"customer", "invoice_no"}},
			{Name: "b", Fields: []string{"invoice_no", "customer"}},
		}, nil},
		{"bad name", "not a valid name",
			[]UniqueKey{{Name: "Customer Key", Fields: []string{"customer", "invoice_no"}}}, nil},
		{"name too long", "past the 63 Postgres keeps",
			[]UniqueKey{{Name: long, Fields: []string{"customer", "invoice_no"}}}, nil},
		// A field of that name would want the very same index name.
		{"name a field already claims", "would claim the same index name",
			[]UniqueKey{{Name: "extra", Fields: []string{"customer", "invoice_no"}}},
			func(d *DocType) {
				d.Fields = append(d.Fields, &Field{Fieldname: "uk_extra", Fieldtype: "Data"})
			}},
		{"child doctype", "a child DocType has no business key of its own",
			[]UniqueKey{{Name: "k", Fields: []string{"customer", "invoice_no"}}},
			func(d *DocType) { d.IsChild = true }},
		{"single doctype", "there is nothing to keep unique",
			[]UniqueKey{{Name: "k", Fields: []string{"customer", "invoice_no"}}},
			func(d *DocType) { d.IsSingle = true }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := &DocType{Name: "Invoice", Fields: fields(), UniqueKeys: tc.keys}
			if tc.mutate != nil {
				tc.mutate(d)
			}
			r := NewRegistry()
			r.Add(d)
			err := r.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("wanted an error mentioning %q, got %v", tc.want, err)
			}
		})
	}
}

// The declaration a reader would actually write has to load, and two keys over
// different field sets are two indexes, not a conflict.
func TestValidateAcceptsUniqueKeys(t *testing.T) {
	r := NewRegistry()
	r.Add(&DocType{Name: "Invoice", UniqueKeys: []UniqueKey{
		{Name: "customer_invoice_no", Fields: []string{"customer", "invoice_no"}},
		{Name: "customer_period", Fields: []string{"customer", "period"}},
	}, Fields: []*Field{
		{Fieldname: "customer", Fieldtype: "Link", Options: "Customer", Label: "Customer"},
		{Fieldname: "invoice_no", Fieldtype: "Data", Label: "Invoice no"},
		{Fieldname: "period", Fieldtype: "Month", Label: "Period"},
	}})
	r.Add(&DocType{Name: "Customer", Fields: []*Field{{Fieldname: "x", Fieldtype: "Data"}}})
	if err := r.Validate(); err != nil {
		t.Fatalf("a well-formed pair of keys must load: %v", err)
	}
}

func TestGloballySearchable(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		what string
		d    DocType
		want bool
	}{
		{"no title nor search fields", DocType{}, false},
		{"title field", DocType{TitleField: "title"}, true},
		{"search fields", DocType{SearchFields: []string{"code"}}, true},
		{"opted in", DocType{GlobalSearch: &yes}, true},
		{"opted out", DocType{TitleField: "title", GlobalSearch: &no}, false},
		{"child table", DocType{TitleField: "title", IsChild: true, GlobalSearch: &yes}, false},
		{"single", DocType{TitleField: "title", IsSingle: true, GlobalSearch: &yes}, false},
	} {
		if got := tc.d.GloballySearchable(); got != tc.want {
			t.Errorf("%s: GloballySearchable() = %v, want %v", tc.what, got, tc.want)
		}
	}
}

func TestAllowCreate(t *testing.T) {
	var d DocType
	if err := json.Unmarshal([]byte(`{"name":"Transfer"}`), &d); err != nil || !d.Creatable() {
		t.Fatalf("a DocType without allowCreate is creatable: %v, %v", d.Creatable(), err)
	}
	if err := json.Unmarshal([]byte(`{"name":"Transfer","allowCreate":false}`), &d); err != nil || d.Creatable() {
		t.Fatalf("allowCreate: false did not round-trip: %v, %v", d.Creatable(), err)
	}

	no := false
	for _, d := range []*DocType{
		{Name: "Row", IsChild: true, AllowCreate: &no},
		{Name: "Settings", IsSingle: true, AllowCreate: &no},
	} {
		r := NewRegistry()
		d.Fields = []*Field{{Fieldname: "x", Fieldtype: "Data"}}
		r.Add(d)
		if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "allowCreate") {
			t.Errorf("%s: wanted an error mentioning allowCreate, got %v", d.Name, err)
		}
	}
}

func TestTool(t *testing.T) {
	var d DocType
	if err := json.Unmarshal([]byte(`{"name":"Link Generator","isSingle":true,"tool":true}`), &d); err != nil || !d.Tool {
		t.Fatalf("tool: true did not round-trip: %v, %v", d.Tool, err)
	}
	r := NewRegistry()
	r.Add(&DocType{Name: "Link Generator", IsSingle: true, Tool: true, Fields: []*Field{{Fieldname: "x", Fieldtype: "Data"}}})
	if err := r.Validate(); err != nil {
		t.Fatalf("a tool Single: %v", err)
	}
	r = NewRegistry()
	r.Add(&DocType{Name: "Transfer", Tool: true, Fields: []*Field{{Fieldname: "x", Fieldtype: "Data"}}})
	if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "tool is for a Single") {
		t.Fatalf("tool without isSingle: wanted an error, got %v", err)
	}
}

// `name` was the document key before 0.17: a field may now be called that, but
// may not claim the old key through renamedFrom, and a Vault template may not
// say {name} unless there is such a field to fill it.
func TestValidateTheFormerKeyName(t *testing.T) {
	for _, c := range []struct {
		d    *DocType
		want string
	}{
		{&DocType{Name: "A", Fields: []*Field{{Fieldname: "code", Fieldtype: "Data", RenamedFrom: Names{"name"}}}}, "was the document key before 0.17"},
		{&DocType{Name: "B", Fields: []*Field{{Fieldname: "tok", Fieldtype: "Vault", Options: "x:{name}"}}}, "which is {id} since 0.17"},
		{&DocType{Name: "C", Fields: []*Field{{Fieldname: "id", Fieldtype: "Data"}}}, `fieldname "id" is reserved`},
	} {
		r := NewRegistry()
		r.Add(c.d)
		if err := r.Validate(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: wanted %q, got %v", c.d.Name, c.want, err)
		}
	}
	r := NewRegistry()
	r.Add(&DocType{Name: "D", Fields: []*Field{
		{Fieldname: "name", Fieldtype: "Data"},
		{Fieldname: "tok", Fieldtype: "Vault", Options: "x:{name}"},
	}})
	if err := r.Validate(); err != nil {
		t.Fatalf("a field called name, and a template that uses it: %v", err)
	}
}

func TestNewFieldtypeColumns(t *testing.T) {
	for ft, want := range map[string]string{
		"Text Editor": "text", "Markdown Editor": "text", "Code": "text",
		"Color": "text", "Attach Image": "text", "Autocomplete": "text", "Barcode": "text", "Signature": "text",
		"Duration": "bigint", "Rating": "bigint", "Geolocation": "jsonb",
	} {
		if got := ColumnType(ft); got != want {
			t.Errorf("ColumnType(%q)=%q want %q", ft, got, want)
		}
		if ColumnType(ft) == "" {
			continue
		}
		// a fieldtype with a column that is not in the allowlist would be
		// refused at load, which is the harder failure to read
		found := false
		for _, v := range ValidFieldTypes {
			if v == ft {
				found = true
			}
		}
		if !found {
			t.Errorf("%q has a column but is not a valid fieldtype", ft)
		}
	}
}

func TestRatingAndDurationAndCodeOptions(t *testing.T) {
	cases := []struct {
		name  string
		field *Field
		bad   bool
	}{
		{"rating default", &Field{Fieldname: "r", Fieldtype: "Rating"}, false},
		{"rating number", &Field{Fieldname: "r", Fieldtype: "Rating", Options: float64(3)}, false},
		{"rating string", &Field{Fieldname: "r", Fieldtype: "Rating", Options: "10"}, false},
		{"rating zero", &Field{Fieldname: "r", Fieldtype: "Rating", Options: float64(0)}, true},
		{"rating too many", &Field{Fieldname: "r", Fieldtype: "Rating", Options: float64(11)}, true},
		{"duration flags", &Field{Fieldname: "d", Fieldtype: "Duration", Options: []any{"hideDays", "hideSeconds"}}, false},
		{"duration unknown flag", &Field{Fieldname: "d", Fieldtype: "Duration", Options: []any{"hideWeeks"}}, true},
		{"code language", &Field{Fieldname: "c", Fieldtype: "Code", Options: "c++"}, false},
		{"code uppercase", &Field{Fieldname: "c", Fieldtype: "Code", Options: "SQL"}, true},
		{"autocomplete without options", &Field{Fieldname: "a", Fieldtype: "Autocomplete"}, false},
		{"autocomplete list", &Field{Fieldname: "a", Fieldtype: "Autocomplete", Options: []any{"Red", "Blue"}}, false},
		{"autocomplete lines", &Field{Fieldname: "a", Fieldtype: "Autocomplete", Options: "Red\nBlue"}, false},
		{"autocomplete number", &Field{Fieldname: "a", Fieldtype: "Autocomplete", Options: float64(3)}, true},
		{"autocomplete object", &Field{Fieldname: "a", Fieldtype: "Autocomplete", Options: map[string]any{"a": 1}}, true},
		{"barcode default", &Field{Fieldname: "b", Fieldtype: "Barcode"}, false},
		{"barcode ean", &Field{Fieldname: "b", Fieldtype: "Barcode", Options: "EAN-13"}, false},
		{"barcode qr", &Field{Fieldname: "b", Fieldtype: "Barcode", Options: "QR"}, false},
		{"barcode unknown", &Field{Fieldname: "b", Fieldtype: "Barcode", Options: "UPC-A"}, true},
		{"barcode lowercase", &Field{Fieldname: "b", Fieldtype: "Barcode", Options: "qr"}, true},
		{"barcode list", &Field{Fieldname: "b", Fieldtype: "Barcode", Options: []any{"QR"}}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := NewRegistry()
			r.Add(&DocType{Name: "T", Fields: []*Field{tc.field}})
			err := r.Validate()
			if tc.bad && err == nil {
				t.Fatalf("expected %v to be refused", tc.field.Options)
			}
			if !tc.bad && err != nil {
				t.Fatalf("expected %v to be accepted: %v", tc.field.Options, err)
			}
		})
	}
}

// A Signature holds a data URL of up to 64 KiB: Postgres cannot index it, and
// a list, a search or a sort would read every row's image. Each place that
// would is refused at load, naming the field.
func TestBulkyFieldsAreNotIndexedOrListed(t *testing.T) {
	sig := func(mut func(*Field)) *Field {
		f := &Field{Fieldname: "sig", Fieldtype: "Signature", Label: "Signature"}
		if mut != nil {
			mut(f)
		}
		return f
	}
	cases := []struct {
		name string
		d    *DocType
		bad  string
	}{
		{"plain", &DocType{Name: "T", Fields: []*Field{sig(nil)}}, ""},
		{"reqd and readOnly", &DocType{Name: "T", Fields: []*Field{sig(func(f *Field) { f.Reqd, f.ReadOnly = true, true })}}, ""},
		{"unique", &DocType{Name: "T", Fields: []*Field{sig(func(f *Field) { f.Unique = true })}}, "unique"},
		{"searchIndex", &DocType{Name: "T", Fields: []*Field{sig(func(f *Field) { f.SearchIndex = true })}}, "searchIndex"},
		{"inStandardFilter", &DocType{Name: "T", Fields: []*Field{sig(func(f *Field) { f.InStandardFilter = true })}}, "inStandardFilter"},
		{"inListView", &DocType{Name: "T", Fields: []*Field{sig(func(f *Field) { f.InListView = true })}}, "inListView"},
		{"inListView in a child is a grid column", &DocType{Name: "T", IsChild: true, Fields: []*Field{sig(func(f *Field) { f.InListView = true })}}, ""},
		{"titleField", &DocType{Name: "T", TitleField: "sig", Fields: []*Field{sig(nil)}}, "titleField"},
		{"sortField", &DocType{Name: "T", SortField: "sig", Fields: []*Field{sig(nil)}}, "sortField"},
		{"searchFields", &DocType{Name: "T", SearchFields: []string{"sig"}, Fields: []*Field{sig(nil)}}, "searchFields"},
		{"linkSubtitle", &DocType{Name: "T", LinkSubtitle: []string{"sig"}, Fields: []*Field{sig(nil)}}, "linkSubtitle"},
		{"linkOrderBy", &DocType{Name: "T", LinkOrderBy: "sig asc", Fields: []*Field{sig(nil)}}, "linkOrderBy"},
		{"uniqueKeys", &DocType{Name: "T", UniqueKeys: []UniqueKey{{Name: "k", Fields: []string{"sig", "code"}}},
			Fields: []*Field{sig(nil), {Fieldname: "code", Fieldtype: "Data"}}}, "uniqueKeys"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := NewRegistry()
			r.Add(tc.d)
			err := r.Validate()
			switch {
			case tc.bad == "" && err != nil:
				t.Fatalf("expected it to load: %v", err)
			case tc.bad != "" && (err == nil || !strings.Contains(err.Error(), tc.bad) || !strings.Contains(err.Error(), `"sig"`)):
				t.Fatalf("expected %s to be refused naming the field, got %v", tc.bad, err)
			}
		})
	}

	// a Table grid sorted by a child's Signature has no order to show
	r := NewRegistry()
	r.Add(&DocType{Name: "Row", IsChild: true, Fields: []*Field{sig(nil)}})
	r.Add(&DocType{Name: "P", Fields: []*Field{{Fieldname: "rows", Fieldtype: "Table", Options: "Row", GridSort: &GridSort{Field: "sig"}}}})
	if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "gridSort") {
		t.Fatalf("gridSort on a Signature should be refused: %v", err)
	}
	if !BulkyFieldtype("Signature") || !BulkyFieldtype("Geolocation") || BulkyFieldtype("Text") || BulkyFieldtype("Attach Image") || BulkyFieldtype("JSON") {
		t.Fatal("BulkyFieldtype is wrong")
	}

	// A Geolocation is as large, and refused in the same places — except
	// inListView, where the list shows a summary of it.
	geo := func(mut func(*Field)) *DocType {
		f := &Field{Fieldname: "area", Fieldtype: "Geolocation", Label: "Area"}
		if mut != nil {
			mut(f)
		}
		return &DocType{Name: "G", Fields: []*Field{f}}
	}
	for name, d := range map[string]*DocType{
		"unique":           geo(func(f *Field) { f.Unique = true }),
		"searchIndex":      geo(func(f *Field) { f.SearchIndex = true }),
		"inStandardFilter": geo(func(f *Field) { f.InStandardFilter = true }),
		"titleField":       func() *DocType { d := geo(nil); d.TitleField = "area"; return d }(),
	} {
		r := NewRegistry()
		r.Add(d)
		if err := r.Validate(); err == nil || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), `"area"`) {
			t.Errorf("a Geolocation %s should be refused naming the field: %v", name, err)
		}
	}
	for _, d := range []*DocType{geo(nil), geo(func(f *Field) { f.InListView, f.Reqd = true, true })} {
		r := NewRegistry()
		r.Add(d)
		if err := r.Validate(); err != nil {
			t.Errorf("a Geolocation should load: %v", err)
		}
	}
}

func TestBarcodeSymbology(t *testing.T) {
	for _, tc := range []struct {
		options any
		want    string
	}{{nil, "Code128"}, {"", "Code128"}, {"EAN-13", "EAN-13"}, {" QR ", "QR"}} {
		f := &Field{Fieldtype: "Barcode", Options: tc.options}
		if got := f.BarcodeSymbology(); got != tc.want {
			t.Errorf("BarcodeSymbology(%v)=%q want %q", tc.options, got, tc.want)
		}
	}
}

func TestRatingMaxDefaults(t *testing.T) {
	for _, tc := range []struct {
		options any
		want    int
	}{{nil, DefaultRatingMax}, {float64(7), 7}, {"4", 4}, {"junk", DefaultRatingMax}} {
		f := &Field{Fieldtype: "Rating", Options: tc.options}
		if got := f.RatingMax(); got != tc.want {
			t.Errorf("RatingMax(%v)=%d want %d", tc.options, got, tc.want)
		}
	}
}

func TestDurationHides(t *testing.T) {
	f := &Field{Fieldtype: "Duration", Options: []any{"hideSeconds"}}
	if !f.DurationHides("hideSeconds") || f.DurationHides("hideDays") {
		t.Fatalf("DurationHides read %v wrongly", f.Options)
	}
}

// A Table MultiSelect edits one value per row, so its child has to be that
// value: exactly one Link, and nothing else a person would have to fill in.
func TestTableMultiSelectShape(t *testing.T) {
	tag := &DocType{Name: "Tag", Fields: []*Field{{Fieldname: "title", Fieldtype: "Data"}}}
	parent := &DocType{Name: "Note", Fields: []*Field{{Fieldname: "tags", Fieldtype: "Table MultiSelect", Options: "Note Tag"}}}
	cases := []struct {
		name  string
		child *DocType
		want  string
	}{
		{"one link", &DocType{Name: "Note Tag", IsChild: true, Fields: []*Field{
			{Fieldname: "tag", Fieldtype: "Link", Options: "Tag", Reqd: true},
			{Fieldname: "note", Fieldtype: "Data"},
			{Fieldname: "weight", Fieldtype: "Int", Reqd: true, Default: float64(1)},
		}}, ""},
		{"not a child", &DocType{Name: "Note Tag", Fields: []*Field{
			{Fieldname: "tag", Fieldtype: "Link", Options: "Tag"},
		}}, "is not isChild"},
		{"no link", &DocType{Name: "Note Tag", IsChild: true, Fields: []*Field{
			{Fieldname: "tag", Fieldtype: "Data"},
		}}, "exactly one Link field"},
		{"two links", &DocType{Name: "Note Tag", IsChild: true, Fields: []*Field{
			{Fieldname: "tag", Fieldtype: "Link", Options: "Tag"},
			{Fieldname: "other", Fieldtype: "Link", Options: "Tag"},
		}}, "exactly one Link field"},
		{"required extra", &DocType{Name: "Note Tag", IsChild: true, Fields: []*Field{
			{Fieldname: "tag", Fieldtype: "Link", Options: "Tag"},
			{Fieldname: "note", Fieldtype: "Data", Reqd: true},
		}}, "cannot fill"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := NewRegistry()
			r.Add(tag)
			r.Add(parent)
			r.Add(tc.child)
			err := r.Validate()
			if tc.want == "" && err != nil {
				t.Fatalf("expected the shape to be accepted: %v", err)
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("wanted %q, got %v", tc.want, err)
			}
		})
	}
	if !IsTableType("Table MultiSelect") || ColumnType("Table MultiSelect") != "" {
		t.Fatal("a Table MultiSelect is child rows, with no column of its own")
	}
}

// A table in the list's standard filters is filtered by the value its rows
// link to, so its child has to link to exactly one thing.
func TestTableStandardFilterShape(t *testing.T) {
	cases := []struct {
		name   string
		fields []*Field
		want   string
	}{
		{"one link", []*Field{{Fieldname: "role", Fieldtype: "Link", Options: "Role"}, {Fieldname: "note", Fieldtype: "Data"}}, ""},
		{"no link", []*Field{{Fieldname: "note", Fieldtype: "Data"}}, "inStandardFilter filters by the row's Link"},
		{"two links", []*Field{{Fieldname: "role", Fieldtype: "Link", Options: "Role"}, {Fieldname: "other", Fieldtype: "Link", Options: "Role"}}, "inStandardFilter filters by the row's Link"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := NewRegistry()
			r.Add(&DocType{Name: "Role", Fields: []*Field{{Fieldname: "role_name", Fieldtype: "Data"}}})
			r.Add(&DocType{Name: "Has Role", IsChild: true, Fields: tc.fields})
			r.Add(&DocType{Name: "Account", Fields: []*Field{{Fieldname: "roles", Fieldtype: "Table", Options: "Has Role", InStandardFilter: true}}})
			err := r.Validate()
			if tc.want == "" && err != nil {
				t.Fatalf("expected the filter to be accepted: %v", err)
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("wanted %q, got %v", tc.want, err)
			}
		})
	}
}

func TestFieldtypesTableCoversValidFieldTypes(t *testing.T) {
	if len(fieldtypes) != len(ValidFieldTypes) {
		t.Errorf("table has %d fieldtypes, ValidFieldTypes %d", len(fieldtypes), len(ValidFieldTypes))
	}
	for _, ft := range ValidFieldTypes {
		if _, ok := fieldtypes[ft]; !ok {
			t.Errorf("%q is in ValidFieldTypes but not in the fieldtypes table", ft)
		}
	}
}

func TestScopeMatchValidation(t *testing.T) {
	link := func(name string) *Field { return &Field{Fieldname: name, Fieldtype: "Link", Options: "Unit"} }
	for _, tc := range []struct {
		match  map[string]string
		fields []*Field
		want   string
	}{
		{map[string]string{"Unit": "any"}, []*Field{link("a"), link("b")}, ""},
		{map[string]string{"Unit": "all"}, []*Field{link("a")}, ""},
		{map[string]string{"Unit": "one"}, []*Field{link("a"), link("b")}, "neither"},
		{map[string]string{"Unti": "any"}, []*Field{link("a"), link("b")}, "does not exist"},
		{map[string]string{"Unit": "any"}, []*Field{link("a")}, "two or more"},
		{map[string]string{"Move": "any"}, []*Field{link("a"), link("b")}, "by id"},
	} {
		r := NewRegistry()
		r.Add(&DocType{Name: "Unit", Fields: []*Field{{Fieldname: "x", Fieldtype: "Data"}}})
		r.Add(&DocType{Name: "Move", ScopeMatch: tc.match, Fields: tc.fields})
		err := r.Validate()
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%v: %v, want %q", tc.match, err, tc.want)
		}
	}
}
