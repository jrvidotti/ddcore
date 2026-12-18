// Package toolargs holds the argument types the two MCP servers (the
// operator's `ddcore mcp` and the users' /api/mcp) share, with the JSON
// Schema each one publishes.
//
// A field declared `any` publishes the schema `true`: it tells a client
// nothing, and a client that does not know what to send may send a value as
// JSON text. Filters were refused that way, and a report's filters were
// dropped in silence (#189). These types publish what they take and read a
// JSON text of it too, as REST reads `?filters=` from a string.
package toolargs

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"
)

// Filters is a list's filters: `[[field, op, value], ...]` or
// `{field: value}`, or either one as JSON text. The value goes to
// db.ParseFilters, which checks it.
type Filters struct{ raw json.RawMessage }

func (f *Filters) UnmarshalJSON(b []byte) error {
	f.raw = append(json.RawMessage(nil), b...)
	return nil
}

// Value is the filters decoded, nil when none were given.
func (f Filters) Value() (any, error) { return decode(f.raw) }

// ReportFilters is a report's filters: `{fieldname: value}`, or that object
// as JSON text. Anything else is refused: a report given filters it cannot
// read would run unfiltered and answer as if it had been filtered.
type ReportFilters struct{ raw json.RawMessage }

func (f *ReportFilters) UnmarshalJSON(b []byte) error {
	f.raw = append(json.RawMessage(nil), b...)
	return nil
}

// Value is the filters decoded, nil when none were given.
func (f ReportFilters) Value() (map[string]any, error) {
	v, err := decode(f.raw)
	if err != nil || v == nil {
		return nil, err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("a report's filters must be an object, {fieldname: value}")
	}
	return m, nil
}

// decode reads a JSON value, and a string holding JSON as that JSON. An
// empty string, like null, is no filters.
func decode(raw json.RawMessage) (any, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	s, ok := v.(string)
	if !ok {
		return v, nil
	}
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return nil, fmt.Errorf("filters given as text must be JSON: %v", err)
	}
	if _, ok := v.(string); ok {
		return nil, fmt.Errorf("filters must be a list or an object, not a string")
	}
	return v, nil
}

// FiltersDescription says how to write a list's filters, for a tool's
// description.
const FiltersDescription = `[[field, op, value], ...] or {field: value} ({field: [op, value]} for another op). ` +
	`ops: = != > >= < <= like not like in not in between is (value "set" or "not set"). ` +
	`A child table's field: ["Child DocType", field, op, value]. In the list form, {"any": [group, ...]} matches when every filter of one group does. ` +
	`E.g. [["status", "=", "Open"], ["modified", ">", "2026-01-01"]] or {"status": "Open"}.`

// Schemas maps the types above to the schemas a tool's input publishes for them.
var Schemas = map[reflect.Type]*jsonschema.Schema{
	reflect.TypeFor[Filters](): {
		Types:       []string{"array", "object", "string"},
		Description: "Filters: " + FiltersDescription + " JSON text of either form is read too.",
		Items: &jsonschema.Schema{
			Description: `[field, op, value], [field, value], ["Child DocType", field, op, value], or {"any": [group, ...]}`,
			Types:       []string{"array", "object"},
		},
	},
	reflect.TypeFor[ReportFilters](): {
		Types:       []string{"object", "string"},
		Description: `The report's filters, {fieldname: value}: run_report with meta_only lists them. JSON text of the object is read too.`,
	},
}

// InputSchema is the input schema of a tool whose arguments are In, with the
// types above published as they are meant to be written.
// It is built once per type: the users' MCP builds its server per request.
func InputSchema[In any]() *jsonschema.Schema {
	t := reflect.TypeFor[In]()
	if s, ok := schemas.Load(t); ok {
		return s.(*jsonschema.Schema)
	}
	s, err := jsonschema.For[In](&jsonschema.ForOptions{TypeSchemas: Schemas})
	if err != nil {
		panic(fmt.Sprintf("toolargs: the input schema of %v: %v", t, err))
	}
	schemas.Store(t, s)
	return s
}

var schemas sync.Map // reflect.Type → *jsonschema.Schema
