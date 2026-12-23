package engine

import (
	"fmt"

	"github.com/jrvidotti/ddcore/desk/icons"
)

// deskLinksError refuses a `desk.links` entry the sidebar could not draw or
// open (#204): what is not a list, an entry without a label, one that opens
// nothing or more than one thing, an icon the desk does not draw, or a space
// that is neither the platform's nor the tenants'.
func deskLinksError(order []string, snap *Snapshot) error {
	for _, name := range order {
		m := snap.Apps[name]
		if m == nil || m.Desk["links"] == nil {
			continue
		}
		list, ok := m.Desk["links"].([]any)
		if !ok {
			return fmt.Errorf("app %q: desk.links must be a list", name)
		}
		for i, it := range list {
			where := fmt.Sprintf("app %q, desk.links[%d]", name, i)
			l, ok := it.(map[string]any)
			if !ok {
				return fmt.Errorf("%s: must be an object with a label and a route, doctype or report", where)
			}
			if label, _ := l["label"].(string); label == "" {
				return fmt.Errorf("%s: label is required", where)
			}
			opens := 0
			for _, key := range []string{"route", "doctype", "report"} {
				if v, _ := l[key].(string); v != "" {
					opens++
				}
			}
			if opens != 1 {
				return fmt.Errorf("%s: name one of route, doctype or report", where)
			}
			if icon, _ := l["icon"].(string); icon != "" && !icons.Known(icon) {
				return fmt.Errorf("%s: icon %q is not one the desk draws; pick one from the list under \"Icons\" in the report-api reference", where, icon)
			}
			if v := l["space"]; v != nil && v != SpacePlatform && v != SpaceTenant {
				return fmt.Errorf("%s: space %v is neither %q nor %q", where, v, SpacePlatform, SpaceTenant)
			}
		}
	}
	return nil
}

// DeskLinks are the links every app puts in the sidebar's footer, in load
// order, as a reader working in space sees them. They follow a workspace's
// sidebar items: the other space's are left out, and so is one that opens a
// DocType or a report missing from doctypes and reports, the maps boot sends.
// Labels come translated; the list is never nil.
func (s *State) DeskLinks(space, lang string, doctypes, reports map[string]any) []any {
	all := []any{}
	for _, name := range s.AppOrder() {
		if m := s.Snap.Apps[name]; m != nil {
			list, _ := m.Desk["links"].([]any)
			all = append(all, list...)
		}
	}
	bar := WorkspaceForReader(s.WorkspaceForSpace(map[string]any{"sidebar": all}, space), doctypes, reports)
	out, _ := s.TranslateStringMap(bar, lang)["sidebar"].([]any)
	return out
}
