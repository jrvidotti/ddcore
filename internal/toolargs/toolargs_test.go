package toolargs

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestFiltersReadJSONTextToo(t *testing.T) {
	for in, want := range map[string]string{
		`[["active","=",1]]`:       `[[active = 1]]`,
		`{"active":1}`:             `map[active:1]`,
		`"[[\"active\",\"=\",1]]"`: `[[active = 1]]`,
		`"{\"active\":1}"`:         `map[active:1]`,
		`""`:                       `<nil>`,
		`null`:                     `<nil>`,
	} {
		var f Filters
		if err := json.Unmarshal([]byte(in), &f); err != nil {
			t.Fatal(err)
		}
		v, err := f.Value()
		if err != nil || fmt.Sprint(v) != want {
			t.Errorf("%s: %v %v, want %s", in, v, err, want)
		}
	}
	for in, want := range map[string]string{
		`"active = 1"`: "must be JSON",
		`"\"text\""`:   "not a string",
	} {
		var f Filters
		json.Unmarshal([]byte(in), &f)
		if _, err := f.Value(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", in, err, want)
		}
	}
	var none Filters
	if v, err := none.Value(); v != nil || err != nil {
		t.Errorf("absent: %v %v", v, err)
	}
}

// A report's filters that are not an object are refused: the report would
// otherwise run unfiltered and answer as if it had been filtered (#189).
func TestReportFiltersAreAnObject(t *testing.T) {
	for in, want := range map[string]string{
		`{"from":"2026-01-01"}`:       `map[from:2026-01-01]`,
		`"{\"from\":\"2026-01-01\"}"`: `map[from:2026-01-01]`,
		`null`:                        `map[]`,
	} {
		var f ReportFilters
		json.Unmarshal([]byte(in), &f)
		v, err := f.Value()
		if err != nil || fmt.Sprint(v) != want {
			t.Errorf("%s: %v %v", in, v, err)
		}
	}
	for _, in := range []string{`[["from","=","x"]]`, `"[[\"from\",\"=\",\"x\"]]"`, `"from=x"`} {
		var f ReportFilters
		json.Unmarshal([]byte(in), &f)
		if _, err := f.Value(); err == nil {
			t.Errorf("%s was accepted", in)
		}
	}
}

// The schemas publish a type: never `true`, which tells a client nothing.
func TestSchemasAreTyped(t *testing.T) {
	s := InputSchema[struct {
		Filters Filters       `json:"filters,omitempty"`
		Report  ReportFilters `json:"report,omitempty"`
	}]()
	b, _ := json.Marshal(s)
	var got struct {
		Properties map[string]map[string]any `json:"properties"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("%s: %v", b, err)
	}
	if fmt.Sprint(got.Properties["filters"]["type"]) != "[array object string]" ||
		fmt.Sprint(got.Properties["report"]["type"]) != "[object string]" {
		t.Fatalf("%s", b)
	}
}
