package engine

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jrvidotti/ddcore/internal/js"
	"github.com/jrvidotti/ddcore/internal/print"
)

func contextApp(t *testing.T, name, doctype, csv string) js.App {
	t.Helper()
	dir := t.TempDir()
	for rel, src := range map[string]string{
		"ddcore.app.ts": `import { defineApp } from "@ddcore/sdk"; export default defineApp({ name: "` + name + `", title: "` + name + `" });`,
		"doctypes/d/d.doctype.ts": `import { defineDoctype } from "@ddcore/sdk";
export default defineDoctype({ name: "` + doctype + `", label: "Case", idGeneration: { field: "title" }, fields: [
  { fieldname: "title", fieldtype: "Data", label: "Title", reqd: true },
  { fieldname: "status", fieldtype: "Select", label: "Status", options: ["Open", "Closed"] } ] });`,
		"translations/pt-BR.csv": csv,
	} {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return js.App{Name: name, Dir: dir}
}

// Two apps mean one English word differently: a row for one field wins over the
// plain key on that field, whichever app loads last, and nowhere else (#201).
func TestTranslationForOneField(t *testing.T) {
	ticket := contextApp(t, "tickets", "Ticket", strings.Join([]string{
		"Ticket.status:Closed,Fechado", "Ticket.status:Open,Open", "Ticket:Case,Chamado", "Ticket.status:Status,Situação", ""}, "\n"))
	task := contextApp(t, "tasks", "Task", "Open,Aberta\nClosed,Fechada\nCase,Caso\nStatus,Estado\n")
	for _, apps := range [][]js.App{{ticket, task}, {task, ticket}} {
		e, err := New(context.Background(), Config{Apps: apps, Lang: "pt-BR", LogLevel: slog.LevelError})
		if err != nil {
			t.Fatal(err)
		}
		e.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
		st := e.Current()
		for name, want := range map[string]string{
			// Open's own translation reads like the option itself, and is still
			// sent: left out, the desk would show the plain key's "Aberta"
			"Ticket": "Chamado|Situação|Open,Fechado",
			"Task":   "Caso|Estado|Aberta,Fechada",
		} {
			d := st.Meta.DocTypes[name]
			tr := st.TranslateDocType(d, "pt-BR")
			f := tr.Field("status")
			if got := tr.Label + "|" + f.Label + "|" + strings.Join(f.OptionLabels, ","); got != want {
				t.Errorf("%s (%s first) = %s, want %s", name, apps[0].Name, got, want)
			}
			if got := st.DocTypeLabel(d, "pt-BR"); got != tr.Label {
				t.Errorf("%s: DocTypeLabel = %q, the metadata says %q", name, got, tr.Label)
			}
			if en := st.TranslateDocType(d, "en"); en.Label != "Case" || en.Field("status").OptionLabels != nil {
				t.Errorf("%s in English = %q, %v", name, en.Label, en.Field("status").OptionLabels)
			}
		}
	}
}

// An error and a print use the field's own translation, as the form does.
func TestFieldTranslationOnTheServer(t *testing.T) {
	app := contextApp(t, "tickets", "Ticket", "Closed,Fechada\nStatus,Estado\nCase,Caso\nTicket.status:Closed,Fechado\nTicket.status:Status,Situação\nTicket:Case,Chamado\n")
	e := migratedEngine(t, Config{Apps: []js.App{app}, Test: true, Lang: "pt-BR"})
	runAs(t, e, "Admin", func(c *Ctx) error {
		c.Lang = "pt-BR"
		if err := insertDoc(c, "Ticket", Doc{"title": "T", "status": "Closed"}); err != nil {
			return err
		}
		html, err := c.PrintDoc("Ticket", "T", "standard", "none", "pt-BR", print.PDFOptions{})
		if err != nil {
			return err
		}
		for _, want := range []string{"Chamado", "Situação", "Fechado"} {
			if !strings.Contains(html, want) {
				t.Errorf("the print lacks %q", want)
			}
		}
		if strings.Contains(html, "Fechada") || strings.Contains(html, "Estado") {
			t.Error("the print shows the plain key's translation")
		}
		return nil
	})
	err := e.Run(context.Background(), "Admin", func(c *Ctx) error {
		c.Lang = "pt-BR"
		return insertDoc(c, "Ticket", Doc{"title": "U", "status": "nope"})
	})
	if err == nil || !strings.Contains(err.Error(), "Situação") {
		t.Errorf("the error names the field as the form does: %v", err)
	}
}
