package meta

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOnDeleteValidation(t *testing.T) {
	var parsed Field
	if err := json.Unmarshal([]byte(`{"fieldname":"ticket","fieldtype":"Link","onDelete":"setNull"}`), &parsed); err != nil || parsed.DeleteRule() != OnDeleteSetNull {
		t.Fatalf("parsed %+v, %v", parsed, err)
	}
	if (&Field{}).DeleteRule() != OnDeleteBlock {
		t.Fatal("the default is not block")
	}
	if !FieldProps["onDelete"] {
		t.Fatal("onDelete is not an extensible field property")
	}
	link := func(rule string) *Field {
		return &Field{Fieldname: "ticket", Fieldtype: "Link", Options: "Ticket", OnDelete: rule}
	}
	dynamic := func(typeField *Field, more ...*Field) []*Field {
		return append([]*Field{typeField, {Fieldname: "ref", Fieldtype: "Dynamic Link", Options: "ref_type", OnDelete: OnDeleteSetNull}}, more...)
	}
	typeField := func(reqd bool) *Field { return &Field{Fieldname: "ref_type", Fieldtype: "Data", Reqd: reqd} }
	reqd := link(OnDeleteSetNull)
	reqd.Reqd = true
	reqdCascade := link(OnDeleteCascade)
	reqdCascade.Reqd = true
	computed := link(OnDeleteSetNull)
	computed.Computed = true
	for name, c := range map[string]struct {
		d    *DocType
		want string // empty: accepted
	}{
		"block":               {&DocType{Fields: []*Field{link(OnDeleteBlock)}}, ""},
		"setNull":             {&DocType{Fields: []*Field{link(OnDeleteSetNull)}}, ""},
		"reqd cascade":        {&DocType{Fields: []*Field{reqdCascade}}, ""},
		"setNull in a child":  {&DocType{IsChild: true, Fields: []*Field{link(OnDeleteSetNull)}}, ""},
		"setNull in a Single": {&DocType{IsSingle: true, Fields: []*Field{link(OnDeleteSetNull)}}, ""},
		"dynamic setNull":     {&DocType{Fields: dynamic(typeField(false))}, ""},
		"unknown":             {&DocType{Fields: []*Field{link("delete")}}, `onDelete "delete" must be`},
		"not a link":          {&DocType{Fields: []*Field{{Fieldname: "a", Fieldtype: "Data", OnDelete: OnDeleteCascade}}}, "not a Data"},
		"a layout field":      {&DocType{Fields: []*Field{{Fieldname: "a", Fieldtype: "Section Break", OnDelete: OnDeleteCascade}}}, "not a Section Break"},
		"computed":            {&DocType{Fields: []*Field{computed}}, "stored value"},
		"reqd setNull":        {&DocType{Fields: []*Field{reqd}}, "cannot empty a reqd field"},
		"cascade in a child":  {&DocType{IsChild: true, Fields: []*Field{link(OnDeleteCascade)}}, "not for a child table"},
		"cascade in a Single": {&DocType{IsSingle: true, Fields: []*Field{link(OnDeleteCascade)}}, "not for a Single"},
		"reqd type field":     {&DocType{Fields: dynamic(typeField(true))}, `also empties "ref_type", which is reqd`},
		"shared type field": {&DocType{Fields: dynamic(typeField(false), &Field{Fieldname: "other", Fieldtype: "Dynamic Link", Options: "ref_type"})},
			`which "other" reads too`},
		"tree parent": {&DocType{IsTree: true, ParentField: "ticket", Fields: []*Field{{Fieldname: "ticket", Fieldtype: "Link", Options: "Log", OnDelete: OnDeleteCascade}}},
			"not for a tree's parent field"},
	} {
		t.Run(name, func(t *testing.T) {
			c.d.Name = "Log"
			r := &Registry{DocTypes: map[string]*DocType{"Log": c.d, "Ticket": {Name: "Ticket"}}}
			err := r.Validate()
			if c.want == "" && err != nil {
				t.Fatal(err)
			}
			if c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
				t.Fatalf("want %q, got %v", c.want, err)
			}
		})
	}
}
