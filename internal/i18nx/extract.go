package i18nx

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jrvidotti/ddcore/internal/engine"
	"github.com/jrvidotti/ddcore/internal/js"
	"github.com/jrvidotti/ddcore/internal/meta"
)

// Target is one catalogue and everything that feeds it. The framework's own
// catalogue (`core`) is fed by the desk, the Go core and the core DocTypes; an
// app's is fed by its own directory and its own metadata. A key always belongs
// to exactly one target, so `--check` per target is meaningful.
type Target struct {
	App    string   // app name, as the registry knows it
	Dir    string   // where translations/<lang>.csv lives
	Root   string   // repo root, for the paths written into the CSV
	TSDirs []string // TypeScript/Svelte roots
	GoDirs []string // Go roots
}

func (t Target) CatalogPath(lang string) string {
	return filepath.Join(t.Dir, "translations", lang+".csv")
}

// Targets builds the extraction targets for a checkout. `core` is included
// only when the framework source is on disk: an app developer using a
// released binary has no core/ to extract from.
func Targets(e *engine.Engine, root string, only string) []Target {
	var out []Target
	st := e.Current()
	for _, a := range st.Apps {
		dir := a.Dir
		if a.Name == "core" {
			dir = filepath.Join(root, "core")
			if _, err := os.Stat(dir); err != nil {
				continue
			}
		}
		if dir == "" {
			continue
		}
		if only != "" && only != a.Name {
			continue
		}
		t := Target{App: a.Name, Dir: dir, Root: root, TSDirs: []string{dir}}
		if a.Name == "core" {
			// the desk is the framework's interface, and the Go core raises
			// the errors a user reads: both belong to the core catalogue.
			t.TSDirs = append(t.TSDirs, filepath.Join(root, "desk", "src"), filepath.Join(root, "packages"))
			t.GoDirs = []string{filepath.Join(root, "internal"), filepath.Join(root, "cmd")}
		}
		out = append(out, t)
	}
	return out
}

// Extract runs the three collectors for one target.
func Extract(e *engine.Engine, t Target) (*Set, error) {
	s := NewSet()
	for _, dir := range t.TSDirs {
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		if err := CollectTS(s, dir, t.Root, skipTS); err != nil {
			return nil, err
		}
	}
	for _, dir := range t.GoDirs {
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		if err := CollectGo(s, dir, t.Root); err != nil {
			return nil, err
		}
	}
	collectMeta(s, e, t)
	collectContexts(s, e)
	s.Inherited = inheritedKeys(e.Current().Apps, t.App)
	return s, nil
}

// inheritedKeys returns the keys the apps loaded before app translate, in any
// language, each with the first app whose catalogue has it. The catalogues are
// read, not the code: with a released binary the core's source is not on disk,
// but its catalogues are embedded. A row an earlier catalogue itself marks as
// an orphan is no key of that app's.
func inheritedKeys(apps []js.App, app string) map[string]string {
	out := map[string]string{}
	for _, a := range apps {
		if a.Name == app {
			break
		}
		for _, f := range js.ListFiles(a, ".csv") {
			if !strings.HasPrefix(filepath.ToSlash(f), "translations/") {
				continue
			}
			b, err := js.ReadFile(a, f)
			if err != nil {
				continue
			}
			readRows(b, func(key, _, comment string) {
				if _, seen := out[key]; seen || strings.HasPrefix(comment, orphanComment) {
					return
				}
				out[key] = a.Name
			})
		}
	}
	return out
}

// conflicts lists the keys app's code has, in s, that another app's code has
// too and its catalogue of the same language translates otherwise: the site
// shows the later app's translation on both apps' screens. Like inheritedKeys
// it reads the catalogues; a row marked as an override, an orphan or a
// contextual one is not a key of that app's code.
func conflicts(apps []js.App, app string, cat *Catalog, s *Set) []ReportConflict {
	out := []ReportConflict{}
	for _, a := range apps {
		if a.Name == app {
			continue
		}
		b, err := js.ReadFile(a, "translations/"+cat.Lang+".csv")
		if err != nil {
			continue // no catalogue in this language
		}
		readRows(b, func(key, trans, comment string) {
			mine := cat.Trans[key]
			if mine == "" || trans == "" || mine == trans || !s.Has(key) || strings.HasPrefix(comment, orphanComment) ||
				strings.HasPrefix(comment, overridesComment) || comment == contextComment {
				return
			}
			out = append(out, ReportConflict{Key: key, Translation: mine, App: a.Name, Other: trans})
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// skipTS drops what is not interface text. Tests are the whole of it: the
// generated `.ddcore/` mirrors are already skipped as dot-directories.
func skipTS(path string) bool {
	return strings.HasSuffix(path, ".test.ts") || strings.HasSuffix(path, ".test.svelte")
}

func collectMeta(s *Set, e *engine.Engine, t Target) {
	st := e.Current()
	// every DocType, not just this app's: an extension's fields live on
	// someone else's DocType and their text is still this app's to translate
	for _, name := range st.Meta.Names() {
		d := st.Meta.DocTypes[name]
		if d.App != t.App && !containsApp(d.ExtendedBy, t.App) {
			continue
		}
		CollectDocType(s, d, t.App, metaRef(t, d))
	}
	// A DocType the site did not load is still text the app can show: the
	// tenants' own DocType exists only on a site with tenancy, and its labels
	// are translated whichever kind of site the catalogue is written on.
	for name, raw := range st.Snap.Doctypes {
		if _, loaded := st.Meta.Get(name); loaded {
			continue
		}
		var d meta.DocType
		if json.Unmarshal(raw, &d) != nil || d.App != t.App {
			continue
		}
		CollectDocType(s, &d, t.App, metaRef(t, &d))
	}
	for _, ws := range st.Snap.Workspaces {
		if appOf(ws) == t.App {
			CollectTree(s, map[string]any(ws), t.App+" workspace")
		}
	}
	for _, rep := range st.Snap.Reports {
		if appOf(rep) == t.App {
			CollectReport(s, map[string]any(rep), t.App+" report")
		}
	}
	for _, wf := range st.Snap.Workflows {
		if wf.App == t.App {
			CollectWorkflow(s, wf, workflowRef(t, wf))
		}
	}
	for _, p := range st.Snap.Portals {
		if p.App == t.App {
			CollectPortal(s, p, portalRef(t, p))
		}
	}
	for _, pt := range st.Snap.PrintTemplates {
		if pt.App == t.App {
			CollectPrintTemplate(s, pt, printTemplateRef(t, pt))
		}
	}
	if am, ok := st.Snap.Apps[t.App]; ok {
		var tree map[string]any
		if b, err := json.Marshal(am); err == nil {
			json.Unmarshal(b, &tree)
			// `title`/`description` are the only text defineApp carries
			delete(tree, "fixtures")
			CollectTree(s, tree, t.App+" app")
		}
		// a role stays an identifier, but Role is translateId: the desk shows
		// the name through the catalogue, so each declared role is a key
		for _, r := range am.Roles {
			s.Add(r, t.App+" role", 0)
		}
	}
}

// collectContexts records the contextual keys of every DocType, whichever app
// it is from: an app may well word another's field for the site it is part of.
func collectContexts(s *Set, e *engine.Engine) {
	st := e.Current()
	for _, d := range st.Meta.DocTypes {
		CollectContexts(s, d)
	}
	for name, raw := range st.Snap.Doctypes {
		var d meta.DocType
		if _, loaded := st.Meta.Get(name); !loaded && json.Unmarshal(raw, &d) == nil {
			CollectContexts(s, &d)
		}
	}
	// a workflow's states are the values of its state field, whatever type
	for _, wf := range st.Snap.Workflows {
		for _, state := range wf.States {
			s.Contexts[meta.ContextKey(meta.FieldContext(wf.Doctype, wf.StateField), state.State)] = true
		}
	}
}

func containsApp(list []string, app string) bool {
	for _, x := range list {
		if x == app {
			return true
		}
	}
	return false
}

func appOf(m map[string]any) string {
	s, _ := m["app"].(string)
	return s
}

// metaRef points the CSV comment at whatever identifies the DocType's source.
// SourceFile is a module id ("core.doctypes.role.role.doctype"), not a path,
// so it is used verbatim unless it happens to be one.
func metaRef(t Target, d *meta.DocType) string {
	if d.SourceFile == "" {
		return t.App + " meta"
	}
	if !strings.ContainsRune(d.SourceFile, '/') {
		return d.SourceFile
	}
	if rel, err := filepath.Rel(t.Root, filepath.Join(t.Dir, d.SourceFile)); err == nil {
		return rel
	}
	return d.SourceFile
}

// printTemplateRef names the print template's source module, or the app when
// unknown.
func printTemplateRef(t Target, pt engine.PrintTemplate) string {
	if pt.SourceFile == "" {
		return t.App + " print"
	}
	return pt.SourceFile
}

// portalRef names the portal's source module, or the app when unknown.
func portalRef(t Target, p engine.Portal) string {
	if p.SourceFile == "" {
		return t.App + " portal"
	}
	return p.SourceFile
}

// workflowRef names the workflow's source module, or the app when unknown.
func workflowRef(t Target, wf js.Workflow) string {
	if wf.SourceFile == "" {
		return t.App + " workflow"
	}
	return wf.SourceFile
}
