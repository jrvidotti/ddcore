package engine

import (
	"strings"
	"testing"

	"github.com/jrvidotti/ddcore/internal/js"
)

func linksOf(links any) *Snapshot {
	return &Snapshot{Apps: map[string]*AppMeta{"crm": {Name: "crm", Desk: map[string]any{"links": links}}}}
}

func TestDeskLinksError(t *testing.T) {
	order := []string{"core", "crm"}
	for _, ok := range []any{
		nil,
		[]any{},
		[]any{
			map[string]any{"label": "Support", "route": "/support", "icon": "smartphone", "newTab": true, "space": "tenant"},
			map[string]any{"label": "People", "doctype": "Person"},
			map[string]any{"label": "Sales", "report": "Sales"},
		},
	} {
		if err := deskLinksError(order, linksOf(ok)); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}
	one := func(m map[string]any) any { return []any{map[string]any{"label": "Ok", "route": "/ok"}, m} }
	for _, c := range []struct {
		links any
		want  string
	}{
		{map[string]any{"label": "A"}, `app "crm": desk.links must be a list`},
		{[]any{"/support"}, `desk.links[0]: must be an object`},
		{one(map[string]any{"route": "/a"}), `desk.links[1]: label is required`},
		{one(map[string]any{"label": "A"}), `desk.links[1]: name one of route, doctype or report`},
		{one(map[string]any{"label": "A", "route": "/a", "doctype": "Person"}), `desk.links[1]: name one of route, doctype or report`},
		{one(map[string]any{"label": "A", "route": "/a", "icon": "piggy"}), `desk.links[1]: icon "piggy"`},
		{one(map[string]any{"label": "A", "route": "/a", "space": "tenants"}), `desk.links[1]: space tenants`},
	} {
		err := deskLinksError(order, linksOf(c.links))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: got %v, want %q", c.links, err, c.want)
		}
	}
}

// Every app's links show, in load order: unlike `home`, no app decides alone.
func TestDeskLinksOfEveryApp(t *testing.T) {
	link := func(label string) map[string]any {
		return map[string]any{"links": []any{map[string]any{"label": label, "route": "/x"}}}
	}
	st := &State{
		Apps: []js.App{{Name: "core"}, {Name: "base"}, {Name: "crm"}},
		Snap: &Snapshot{Apps: map[string]*AppMeta{"core": {Name: "core"}, "crm": {Name: "crm", Desk: link("B")}, "base": {Name: "base", Desk: link("A")}}},
		I18n: &I18n{dict: map[string]map[string]string{}},
	}
	var got []string
	for _, l := range st.DeskLinks("", "en", nil, nil) {
		got = append(got, l.(map[string]any)["label"].(string))
	}
	if strings.Join(got, ",") != "A,B" {
		t.Fatalf("links = %v", got)
	}
	st.Snap.Apps = map[string]*AppMeta{}
	if l := st.DeskLinks("", "en", nil, nil); l == nil || len(l) != 0 {
		t.Fatalf("without links: %#v", l)
	}
}
