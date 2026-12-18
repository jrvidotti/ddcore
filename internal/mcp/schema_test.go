package mcp

import (
	"context"
	"encoding/json"
	"testing"
)

// No tool argument publishes the schema `true`: a client given no type may
// send a value as JSON text, and filters were refused that way (#189).
func TestNoToolArgumentIsUntyped(t *testing.T) {
	cs := connect(t)
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range tools.Tools {
		b, _ := json.Marshal(tl.InputSchema)
		var s struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(b, &s); err != nil {
			t.Fatalf("%s: %s", tl.Name, b)
		}
		for name, p := range s.Properties {
			if untyped(p) {
				t.Errorf("%s: argument %s has no type: %s", tl.Name, name, p)
			}
		}
	}
}

// untyped reports whether a property schema says nothing of its value's type.
func untyped(p json.RawMessage) bool {
	var m map[string]any
	if json.Unmarshal(p, &m) != nil {
		return true // `true` or `false`
	}
	for _, k := range []string{"type", "anyOf", "oneOf", "$ref", "enum", "const"} {
		if _, ok := m[k]; ok {
			return false
		}
	}
	return true
}
