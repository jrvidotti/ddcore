package engine

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jrvidotti/ddcore/internal/cerr"
	"github.com/jrvidotti/ddcore/internal/db"
	"github.com/jrvidotti/ddcore/internal/geo"
	"github.com/jrvidotti/ddcore/internal/js"
	"github.com/jrvidotti/ddcore/internal/meta"
	"github.com/jrvidotti/ddcore/internal/print"
	"github.com/jrvidotti/ddcore/internal/richtext"
)

// PrintFormatInfo provides metadata about an available print format for a DocType.
type PrintFormatInfo struct {
	Name    string `json:"name"`
	Label   string `json:"label"`
	Default bool   `json:"default"`
}

// ListPrintFormats returns all valid print formats for the given DocType, to a
// user who may read it.
func (c *Ctx) ListPrintFormats(doctype string) ([]PrintFormatInfo, error) {
	d, err := c.St.DocType(doctype)
	if err != nil {
		return nil, err
	}
	if ok, err := c.HasPermission(d.Name, "read", nil); err != nil {
		return nil, err
	} else if !ok {
		return nil, cerr.Permission("No permission for {0}", c.DocTypeLabel(d))
	}

	formats := []PrintFormatInfo{
		{Name: "standard", Label: c.T("Standard"), Default: true},
	}

	if c.St.Snap.PrintTemplates != nil {
		for _, pt := range c.St.Snap.PrintTemplates {
			if pt.Doctype == doctype {
				label := pt.Label
				if label == "" {
					label = pt.Name
				}
				formats = append(formats, PrintFormatInfo{
					Name:  pt.Name,
					Label: c.T(label),
				})
			}
		}
	}

	return formats, nil
}

// PrintDoc renders a document to a complete HTML document with print styling.
// page sets the size and orientation written into the HTML's @page rule.
func (c *Ctx) PrintDoc(doctype, name, format, letterheadName, lang string, page print.PDFOptions) (string, error) {
	return c.printDoc(nil, doctype, name, format, letterheadName, lang, page)
}

// printDoc is PrintDoc on the runtime given, or on one from the pool when rt is
// nil. Server code printing from a host call passes its own runtime: taking a
// second one from the pool while holding the first can wait forever once every
// runtime is held by a caller doing the same.
func (c *Ctx) printDoc(rt *js.Runtime, doctype, name, format, letterheadName, lang string, page print.PDFOptions) (string, error) {
	d, err := c.St.DocType(doctype)
	if err != nil {
		return "", err
	}

	// 1. Load document (enforces existence and read permission)
	doc, err := c.GetDoc(doctype, name)
	if err != nil {
		return "", err
	}
	// a print shows what the form shows, computed fields included
	if err := c.LoadComputed(doctype, doc); err != nil {
		return "", err
	}

	// 2. Resolve language
	if lang == "" {
		lang = c.Lang
	}
	if lang == "" {
		lang = c.E.Cfg.Lang
	}
	if lang == "" {
		lang = "en"
	}

	// 3. Resolve letterhead
	var lh *print.LetterHead
	if letterheadName != "none" {
		lh, err = c.resolveLetterHead(letterheadName)
		if err != nil {
			return "", err
		}
	}

	// 4. Sanitize document: strip passwords, vault fields, and restricted fields
	access := c.FieldAccess(d)
	sanitized := c.sanitizeDocForPrint(d, doc, access)

	// 5. Render body
	var bodyHTML string
	if format == "" || format == "standard" {
		opts := print.StandardFormatOptions{
			GetChildMeta: func(dt string) *meta.DocType {
				cd, _ := c.St.DocType(dt)
				return cd
			},
			Translate: func(s string) string {
				return c.St.I18n.T(lang, s)
			},
			TranslateIn: func(context, s string) string {
				return c.St.I18n.TIn(lang, context, s)
			},
			FormatValue: func(d *meta.DocType, f *meta.Field, val any) string {
				if f.Fieldtype == "Select" && val != nil {
					return c.St.I18n.TIn(lang, d.FieldTextContext(f), db.Str(val))
				}
				return c.formatPrintValue(f, val, lang)
			},
			CanRead: access.CanRead,
		}
		blocks := print.StandardTemplate(d, sanitized, opts)
		if err := c.inlinePrintImages(blocks); err != nil {
			return "", err
		}
		bodyHTML = print.RenderBlocks(blocks)
	} else {
		if c.St.Snap.PrintTemplates == nil {
			return "", cerr.NotFound("Print template {0} does not exist", format)
		}
		pt, ok := c.St.Snap.PrintTemplates[format]
		if !ok {
			return "", cerr.NotFound("Print template {0} does not exist", format)
		}
		if pt.Doctype != doctype {
			return "", cerr.Validation("Print template {0} is for {1}, not {2}", format, pt.Doctype, doctype)
		}

		if rt == nil {
			if rt, err = c.St.Pool.Acquire(); err != nil {
				return "", err
			}
			defer c.St.Pool.Release(rt)
			rt.Ctx = c
			rt.SetLang(lang)
			defer func() {
				rt.Ctx = nil
				rt.SetLang("")
			}()
		} else {
			// renderPrint sets and restores the language itself
			prev := rt.Ctx
			rt.Ctx = c
			defer func() { rt.Ctx = prev }()
		}

		docBytes, err := json.Marshal(sanitized)
		if err != nil {
			return "", err
		}

		resJSON, err := rt.RenderPrint(format, string(docBytes), lang)
		if err != nil {
			return "", err
		}

		var parsed struct {
			Blocks []print.Block `json:"blocks"`
		}
		if err := json.Unmarshal([]byte(resJSON), &parsed); err != nil {
			return "", fmt.Errorf("invalid print template output: %w", err)
		}
		if err := c.inlinePrintImages(parsed.Blocks); err != nil {
			return "", err
		}
		bodyHTML = print.RenderBlocks(parsed.Blocks)
	}

	// 6. Assemble HTML
	docTitle := doc.ID()
	if d.TitleField != "" && doc[d.TitleField] != nil {
		tVal := db.Str(doc[d.TitleField])
		if tVal != "" {
			docTitle = tVal
		}
	}
	title := fmt.Sprintf("%s - %s", c.St.DocTypeLabel(d, lang), docTitle)
	page.SiteURL = c.E.Cfg.SiteURL
	return print.AssembleHTML(bodyHTML, lh, title, lang, page), nil
}

// printImageMaxBytes bounds one image a print inlines.
const printImageMaxBytes = 10 << 20

// inlinePrintImages reads the File each image block names, as the user
// printing, and puts its bytes in the block as a data URL: the PDF renderer
// has no session, so a private file is out of its reach. A file the user may
// not read, that does not exist, is larger than printImageMaxBytes or is not
// a png, jpeg, gif or webp image (by its bytes, not its name) prints nothing,
// as a bad signature does; a failure to reach the database or the store fails
// the print.
func (c *Ctx) inlinePrintImages(blocks []print.Block) error {
	var failed error
	print.Walk(blocks, func(b *print.Block) {
		if b.Type != "image" || failed != nil {
			return
		}
		b.Src = ""
		if b.Text == "" {
			return
		}
		_, data, err := c.readFileBytes(b.Text, printImageMaxBytes, false)
		if err != nil {
			if cerr.From(err).Status >= 500 {
				failed = err
			}
			return
		}
		if ct := http.DetectContentType(data); print.ImageTypes[ct] {
			b.Src = "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(data)
		}
	})
	return failed
}

// PrintPDFArgs is ddcore.print.pdf's argument.
type PrintPDFArgs struct {
	Doctype           string `json:"doctype"`
	ID                string `json:"id"`
	Format            string `json:"format"`
	LetterHead        string `json:"letterHead"`
	Language          string `json:"language"`
	PageFormat        string `json:"pageFormat"`
	Landscape         bool   `json:"landscape"`
	Filename          string `json:"filename"`
	IgnorePermissions bool   `json:"ignorePermissions"`
}

// PrintPDF renders a document's print to PDF and stores it as a private File
// attached to that document: how server code gets a PDF to mail. Printing needs
// read on the document and attaching needs write, as an upload does, unless
// IgnorePermissions. The render runs on the caller's transaction, so a rollback
// takes the File and its bytes back out.
func (c *Ctx) PrintPDF(rt *js.Runtime, a PrintPDFArgs) (Doc, error) {
	if c.User == "Guest" && !a.IgnorePermissions {
		return nil, cerr.Auth("Sign in to upload files")
	}
	if a.Doctype == "" || a.ID == "" {
		return nil, cerr.Validation("print.pdf needs a doctype and an id")
	}
	pageFormat, ok := print.NormalizePageFormat(a.PageFormat)
	if !ok {
		return nil, cerr.Validation("Page format {0} is not supported: use A4 or Letter", a.PageFormat)
	}
	page := print.PDFOptions{Format: pageFormat, Landscape: a.Landscape}
	format := a.Format
	if format == "" {
		format = "standard"
	}
	name := a.Filename
	if name == "" {
		prefix := format
		if format == "standard" {
			prefix = a.Doctype
		}
		name = fmt.Sprintf("%s-%s.pdf", prefix, a.ID)
	}
	var doc Doc
	run := func() error {
		// the write check comes first: a caller who may not attach the file
		// should not cost a render
		id, err := c.UploadTarget(a.Doctype, a.ID, "")
		if err != nil {
			return err
		}
		html, err := c.printDoc(rt, a.Doctype, a.ID, format, a.LetterHead, a.Language, page)
		if err != nil {
			return err
		}
		pdf, err := print.GetDefaultRenderer().RenderPDF(c.callCtxOr(c.Ctx), html, page)
		if err != nil {
			return err
		}
		doc, err = c.StoreFile(NewFile{Doctype: a.Doctype, ID: id, Name: name, ContentType: "application/pdf",
			Size: int64(len(pdf)), Private: true}, bytes.NewReader(pdf))
		return err
	}
	var err error
	if a.IgnorePermissions {
		err = c.WithIgnorePermissions(run)
	} else {
		err = run()
	}
	return doc, err
}

func (c *Ctx) resolveLetterHead(name string) (*print.LetterHead, error) {
	// If Letter Head DocType doesn't exist yet, return nil gracefully
	if _, err := c.St.DocType("Letter Head"); err != nil {
		return nil, nil
	}

	var rows []map[string]any
	var err error

	if name != "" {
		rows, err = db.Select(c.Ctx, c.Q(), `SELECT letter_head_name, header_html, footer_html, align, image, disabled, is_default FROM tab_letter_head WHERE id = $1`, name)
	} else {
		rows, err = db.Select(c.Ctx, c.Q(), `SELECT letter_head_name, header_html, footer_html, align, image, disabled, is_default FROM tab_letter_head `+defaultLetterHead)
	}
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		if name != "" {
			return nil, cerr.Validation("Letter Head {0} does not exist", name)
		}
		return nil, nil
	}
	if name != "" && db.Str(rows[0]["disabled"]) == "1" {
		return nil, cerr.Validation("Letter Head {0} is disabled", name)
	}

	r := rows[0]
	return &print.LetterHead{
		Name:       db.Str(r["letter_head_name"]),
		HeaderHTML: db.Str(r["header_html"]),
		FooterHTML: db.Str(r["footer_html"]),
		Align:      db.Str(r["align"]),
		Image:      db.Str(r["image"]),
		Disabled:   db.Str(r["disabled"]) == "1",
		IsDefault:  db.Str(r["is_default"]) == "1",
	}, nil
}

// sanitizeDocForPrint copies doc without secrets and without the fields the
// reader's access cannot read; a child row is judged by the parent's access.
func (c *Ctx) sanitizeDocForPrint(d *meta.DocType, doc Doc, access FieldAccess) map[string]any {
	out := make(map[string]any, len(doc))
	for k, v := range doc {
		f := d.Field(k)
		if f != nil {
			if f.Fieldtype == "Password" || f.Fieldtype == "Vault" || !access.CanRead(f) {
				continue
			}
			if meta.IsTableType(f.Fieldtype) {
				cd, _ := c.St.DocType(f.OptionsString())
				if cd != nil {
					rows := doc.Children(k)
					childOut := make([]any, 0, len(rows))
					for _, cr := range rows {
						childOut = append(childOut, c.sanitizeDocForPrint(cd, cr, access))
					}
					out[k] = childOut
					continue
				}
			}
		}
		out[k] = v
	}
	return out
}

func (c *Ctx) formatPrintValue(f *meta.Field, val any, lang string) string {
	if val == nil {
		return ""
	}

	switch f.Fieldtype {
	case "Date":
		s := db.Str(val)
		if strings.HasPrefix(strings.ToLower(lang), "pt") {
			parts := strings.Split(s, "-")
			if len(parts) == 3 {
				return fmt.Sprintf("%s/%s/%s", parts[2], parts[1], parts[0])
			}
		}
		return s
	case "Datetime":
		t, err := time.Parse(time.RFC3339Nano, db.Str(val))
		if err != nil {
			t, err = time.Parse(time.RFC3339, db.Str(val))
		}
		if err != nil {
			return db.Str(val)
		}
		loc := c.E.Location()
		if loc != nil {
			t = t.In(loc)
		}
		if strings.HasPrefix(strings.ToLower(lang), "pt") {
			return t.Format("02/01/2006 15:04:05")
		}
		return t.Format("2006-01-02 15:04:05")
	case "Currency":
		return FormatCurrency(toFloat(val), c.E.Cfg.Currency, lang, f.PrecisionOr(c.E.CurrencyPrecision()), c.E.Cfg.Rounding)
	case "Percent":
		numVal := toFloat(val)
		isPT := strings.HasPrefix(strings.ToLower(lang), "pt")
		return fmt.Sprintf("%s%%", formatNumber(numVal, 2, isPT))
	case "Check":
		if db.Str(val) == "1" || val == true {
			return "✓"
		}
		return ""
	case "Select":
		raw := db.Str(val)
		return c.St.I18n.T(lang, raw)
	case "Text Editor":
		// The standard layout prints rich text as a block of its own; this is
		// the child-table cell, where a paragraph has to become one line.
		return strings.ReplaceAll(richtext.ToText(db.Str(val)), "\n", " ")
	case "Markdown Editor", "Code":
		return strings.ReplaceAll(db.Str(val), "\n", " ")
	case "Signature":
		// a child-table cell has no room for the image; the standard layout
		// prints a parent's Signature as a block of its own
		if db.Str(val) == "" {
			return ""
		}
		return c.St.I18n.T(lang, "Signed")
	case "Geolocation":
		return c.geoSummary(val, lang)
	case "Duration":
		return FormatDuration(int64(toFloat(val)), f.DurationHides("hideDays"), f.DurationHides("hideSeconds"))
	case "Rating":
		// A stored value can be outside the range — the field's `options` may
		// have been lowered, or the column may have been an Int — and printing
		// is a read: it clamps rather than refusing the whole document.
		max := f.RatingMax()
		n := int(toFloat(val))
		if n < 0 {
			n = 0
		}
		if n > max {
			n = max
		}
		return strings.Repeat("★", n) + strings.Repeat("☆", max-n)
	default:
		return fmt.Sprint(val)
	}
}

// geoSummary is a Geolocation in words: a single point as "lat, lon", the
// order people read, or else what it holds — "2 points, 1 polygon". Print draws
// no map; see the standard layout.
func (c *Ctx) geoSummary(val any, lang string) string {
	s := geo.Summarize(val)
	if s.Point != nil {
		return fmt.Sprintf("%.5f, %.5f", s.Point[1], s.Point[0])
	}
	// each key written out, so the catalogue extractor finds it
	tr := c.St.I18n
	var parts []string
	if s.Points == 1 {
		parts = append(parts, tr.T(lang, "1 point"))
	} else if s.Points > 1 {
		parts = append(parts, tr.T(lang, "{0} points", strconv.Itoa(s.Points)))
	}
	if s.Lines == 1 {
		parts = append(parts, tr.T(lang, "1 line"))
	} else if s.Lines > 1 {
		parts = append(parts, tr.T(lang, "{0} lines", strconv.Itoa(s.Lines)))
	}
	if s.Polygons == 1 {
		parts = append(parts, tr.T(lang, "1 polygon"))
	} else if s.Polygons > 1 {
		parts = append(parts, tr.T(lang, "{0} polygons", strconv.Itoa(s.Polygons)))
	}
	return strings.Join(parts, ", ")
}

func formatNumber(n float64, decimals int, isPT bool) string {
	parts := strings.Split(fmt.Sprintf("%.*f", decimals, n), ".")
	intPart := parts[0]
	fracPart := ""
	if len(parts) > 1 {
		fracPart = parts[1]
	}

	thousandSep := ","
	decimalSep := "."
	if isPT {
		thousandSep = "."
		decimalSep = ","
	}

	sign := ""
	if strings.HasPrefix(intPart, "-") {
		sign = "-"
		intPart = intPart[1:]
	}

	var grouped strings.Builder
	l := len(intPart)
	for i, ch := range intPart {
		if i > 0 && (l-i)%3 == 0 {
			grouped.WriteString(thousandSep)
		}
		grouped.WriteRune(ch)
	}

	if decimals == 0 {
		return sign + grouped.String()
	}
	return fmt.Sprintf("%s%s%s%s", sign, grouped.String(), decimalSep, fracPart)
}
