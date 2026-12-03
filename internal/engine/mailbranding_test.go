package engine

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"maps"
	"path"
	"strings"
	"testing"

	"github.com/jrvidotti/ddcore/internal/config"
	"github.com/jrvidotti/ddcore/internal/db"
	"github.com/jrvidotti/ddcore/internal/js"
	"github.com/jrvidotti/ddcore/internal/mail"
	"github.com/jrvidotti/ddcore/internal/storage"
)

var brandingBlocks = []mail.Block{
	{Type: "h", Text: "Welcome"},
	{Type: "button", Text: "Open", URL: "https://example.com/1"},
}

// deliverByMethod queues one message and renders it through the method
// transport, which hands the composed message back instead of sending it: the
// one place the HTML and its inline parts can be read whole.
func deliverByMethod(t *testing.T, e *Engine) map[string]any {
	t.Helper()
	return deliverByMethodIn(t, e, context.Background())
}

func deliverByMethodIn(t *testing.T, e *Engine, ctx context.Context) map[string]any {
	t.Helper()
	e.Cfg.Mail.Transport = config.MailMethod
	e.Cfg.Mail.Method = "demo.send"
	var id string
	err := e.Run(ctx, "Admin", func(c *Ctx) error {
		out, err := c.QueueMail(MailRequest{Template: "demo.aviso", To: []string{"ana@x.com"}, Subject: "S", Lang: "en"})
		if err != nil {
			return err
		}
		id = db.Str(out["delivery"])
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var msg map[string]any
	err = e.Run(ctx, "Admin", func(c *Ctx) error {
		out, err := e.DeliverMail(c, id, "S", brandingBlocks)
		if err != nil {
			return err
		}
		msg, _ = out["message"].(map[string]any)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if msg == nil {
		t.Fatal("the method transport handed no message back")
	}
	return msg
}

func letterHead(t *testing.T, e *Engine, values Doc) {
	t.Helper()
	letterHeadIn(t, e, context.Background(), values)
}

func letterHeadIn(t *testing.T, e *Engine, ctx context.Context, values Doc) {
	t.Helper()
	err := e.Run(ctx, "Admin", func(c *Ctx) error {
		d := Doc{"doctype": "Letter Head", "letter_head_name": "Brand", "is_default": true}
		maps.Copy(d, values)
		_, err := c.Insert(d, SaveOpts{})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// setupMailFiles is setupMail with a data directory of its own, for the tests
// that store a logo.
func setupMailFiles(t *testing.T) *Engine {
	return migratedEngine(t, Config{Apps: []js.App{{Name: "demo", Dir: testApp(t, mailApp())}}, Test: true,
		Lang: "pt-BR", Currency: "BRL", DataDir: t.TempDir()})
}

func pngBytes(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// upload stores a file's bytes and its File row, unattached and owned by
// Admin, the way an upload through a form leaves it: saving the Letter Head
// that names it then claims it.
func upload(t *testing.T, e *Engine, ctx context.Context, fileURL string, content []byte) {
	t.Helper()
	key, ok := storage.KeyFromURL(fileURL)
	if !ok {
		t.Fatalf("not a file URL: %s", fileURL)
	}
	if err := e.Storage().Put(ctx, key, bytes.NewReader(content), int64(len(content)), ""); err != nil {
		t.Fatal(err)
	}
	err := e.Run(ctx, "Admin", func(c *Ctx) error {
		d, err := c.NewDoc("File", Doc{"file_name": path.Base(fileURL), "file_url": fileURL,
			"file_size": len(content), "is_private": strings.HasPrefix(fileURL, "/private/")})
		if err != nil {
			return err
		}
		_, err = c.Insert(d, SaveOpts{IgnorePermissions: true})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// With no Letter Head the message is exactly what an unbranded site has
// always sent, and carries no inline part.
func TestMailBranding_NoneIsTheCoreLook(t *testing.T) {
	e := setupMail(t)
	msg := deliverByMethod(t, e)
	if _, want := mail.Render(brandingBlocks); msg["html"] != want {
		t.Errorf("html = %v\nwant %s", msg["html"], want)
	}
	if inline, _ := msg["inline"].([]map[string]any); len(inline) != 0 {
		t.Errorf("an unbranded message carries inline parts: %v", inline)
	}
}

// The default Letter Head dresses every message: its logo inline, its colours
// on the button and the heading, its footer at the bottom.
func TestMailBranding_DefaultLetterHeadDressesTheMessage(t *testing.T) {
	e := setupMailFiles(t)
	logo := pngBytes(t)
	upload(t, e, context.Background(), "/private/files/crest.png", logo)
	letterHead(t, e, Doc{
		"image": "/private/files/crest.png", "align": "Center", "mail_logo": true,
		"mail_accent_color": "#0b2a4a", "mail_heading_color": "#0b2a4a", "mail_footer": "Acme Club",
	})

	msg := deliverByMethod(t, e)
	html, _ := msg["html"].(string)
	for _, want := range []string{
		`text-align:center"><img src="cid:logo-`,
		"background:#0b2a4a;color:#ffffff;",
		";color:#0b2a4a\">Welcome</h2>",
		">Acme Club</p>",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in:\n%s", want, html)
		}
	}
	inline, _ := msg["inline"].([]map[string]any)
	if len(inline) != 1 {
		t.Fatalf("want one inline part, got %v", inline)
	}
	if inline[0]["contentType"] != "image/png" || !strings.Contains(html, "cid:"+db.Str(inline[0]["contentId"])) {
		t.Errorf("the inline part does not match the markup: %v", inline[0])
	}
}

// A logo that cannot be read never stops a message: it goes out without one.
func TestMailBranding_MissingLogoStillDelivers(t *testing.T) {
	e := setupMail(t)
	letterHead(t, e, Doc{"image": "/private/files/gone.png", "mail_logo": true, "mail_accent_color": "#0b2a4a"})

	msg := deliverByMethod(t, e)
	html, _ := msg["html"].(string)
	if strings.Contains(html, "<img") {
		t.Errorf("a missing logo was referenced:\n%s", html)
	}
	if !strings.Contains(html, "background:#0b2a4a;") {
		t.Errorf("the rest of the branding was lost with the logo:\n%s", html)
	}
	if inline, _ := msg["inline"].([]map[string]any); len(inline) != 0 {
		t.Errorf("want no inline part, got %v", inline)
	}
}

// The print logo is not the mail logo until the Letter Head says so, and an
// image mail clients do not draw is left out.
func TestMailBranding_LogoNeedsOptInAndAMailImage(t *testing.T) {
	e := setupMailFiles(t)
	upload(t, e, context.Background(), "/files/crest.png", pngBytes(t))
	letterHead(t, e, Doc{"image": "/files/crest.png"})
	if html, _ := deliverByMethod(t, e)["html"].(string); strings.Contains(html, "<img") {
		t.Errorf("logo shown without mail_logo:\n%s", html)
	}

	e = setupMailFiles(t)
	upload(t, e, context.Background(), "/files/crest.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`))
	letterHead(t, e, Doc{"image": "/files/crest.svg", "mail_logo": true})
	if html, _ := deliverByMethod(t, e)["html"].(string); strings.Contains(html, "<img") {
		t.Errorf("an SVG logo was inlined:\n%s", html)
	}
}

// A URL is not a logo: the bytes go out only for a File that this space holds
// and that was uploaded to this Letter Head. A file sitting in storage that the
// Letter Head merely names — another Letter Head's, or nobody's — stays put.
func TestMailBranding_LogoMustBeThisLetterHeadsFile(t *testing.T) {
	e := setupMailFiles(t)
	ctx := context.Background()
	upload(t, e, ctx, "/private/files/other.png", pngBytes(t))
	letterHeadIn(t, e, ctx, Doc{"letter_head_name": "Other", "is_default": false, "image": "/private/files/other.png"})
	if err := e.Storage().Put(ctx, "private/loose.png", bytes.NewReader(pngBytes(t)), 0, ""); err != nil {
		t.Fatal(err)
	}

	for _, url := range []string{"/private/files/other.png", "/private/files/loose.png"} {
		runAs(t, e, "Admin", func(c *Ctx) error {
			_, err := c.Q().Exec(c.Ctx, `DELETE FROM tab_letter_head WHERE id = 'Brand'`)
			return err
		})
		letterHead(t, e, Doc{"image": url, "mail_logo": true})
		msg := deliverByMethod(t, e)
		if html, _ := msg["html"].(string); strings.Contains(html, "<img") {
			t.Errorf("%s was mailed as the logo:\n%s", url, html)
		}
		if inline, _ := msg["inline"].([]map[string]any); len(inline) != 0 {
			t.Errorf("%s: want no inline part, got %d", url, len(inline))
		}
	}
}

// Storage keys carry no tenant, so one tenant naming another's private file
// must not get its bytes mailed back: the File row that vouches for a logo is
// looked up in the delivering tenant's own space.
func TestMailBranding_LogoDoesNotCrossTenants(t *testing.T) {
	files := maps.Clone(tenancyFiles)
	maps.Copy(files, mailApp())
	e := migratedEngine(t, Config{Apps: []js.App{{Name: "demo", Dir: testApp(t, files)}}, Test: true, Tenancy: true,
		DataDir: t.TempDir()})
	seedTenants(t, e)
	inA, inB := WithTenant(context.Background(), tenantA), WithTenant(context.Background(), tenantB)

	upload(t, e, inA, "/private/files/alfa-crest.png", pngBytes(t))
	letterHeadIn(t, e, inA, Doc{"image": "/private/files/alfa-crest.png", "mail_logo": true})
	letterHeadIn(t, e, inB, Doc{"image": "/private/files/alfa-crest.png", "mail_logo": true})

	if inline, _ := deliverByMethodIn(t, e, inA)["inline"].([]map[string]any); len(inline) != 1 {
		t.Fatalf("the owning tenant lost its own logo: %v", inline)
	}
	msg := deliverByMethodIn(t, e, inB)
	if inline, _ := msg["inline"].([]map[string]any); len(inline) != 0 {
		t.Fatalf("another tenant's private file was mailed as a logo")
	}
	if html, _ := msg["html"].(string); strings.Contains(html, "<img") {
		t.Errorf("another tenant's file was referenced:\n%s", html)
	}

	// Nor can tenant B forge the File row that would vouch for it.
	err := e.Run(inB, "Admin", func(c *Ctx) error {
		return insertDoc(c, "File", Doc{"file_name": "crest.png", "file_url": "/private/files/alfa-crest.png",
			"attached_to_doctype": "Letter Head", "attached_to_id": "Brand", "attached_to_field": "image"})
	})
	wantStatus(t, err, 403)
}

// A heading colour too light to read on white is refused when it is saved.
func TestLetterHead_RefusesAnUnreadableHeadingColour(t *testing.T) {
	e := setup(t)
	err := e.Run(context.Background(), "Admin", func(c *Ctx) error {
		_, err := c.Insert(Doc{"doctype": "Letter Head", "letter_head_name": "Pale", "mail_heading_color": "#ffff00"}, SaveOpts{})
		return err
	})
	// The test site speaks Portuguese: match what survives translation.
	if err == nil || !strings.Contains(err.Error(), "#ffff00") || !strings.Contains(err.Error(), "1.07:1") {
		t.Fatalf("want the colour refused, got %v", err)
	}
	err = e.Run(context.Background(), "Admin", func(c *Ctx) error {
		_, err := c.Insert(Doc{"doctype": "Letter Head", "letter_head_name": "Navy", "mail_heading_color": "#0b2a4a"}, SaveOpts{})
		return err
	})
	if err != nil {
		t.Fatalf("a readable colour was refused: %v", err)
	}
}
