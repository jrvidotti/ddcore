package engine

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"maps"
	"strings"
	"testing"

	"github.com/jrvidotti/ddcore/internal/config"
	"github.com/jrvidotti/ddcore/internal/db"
	"github.com/jrvidotti/ddcore/internal/js"
	"github.com/jrvidotti/ddcore/internal/mail"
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
	e.Cfg.Mail.Transport = config.MailMethod
	e.Cfg.Mail.Method = "demo.send"
	ctx := context.Background()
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
	err := e.Run(context.Background(), "Admin", func(c *Ctx) error {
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

func storeFile(t *testing.T, e *Engine, key string, content []byte) {
	t.Helper()
	if err := e.Storage().Put(context.Background(), key, bytes.NewReader(content), int64(len(content)), ""); err != nil {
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
	storeFile(t, e, "private/crest.png", logo)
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
	storeFile(t, e, "public/crest.png", pngBytes(t))
	letterHead(t, e, Doc{"image": "/files/crest.png"})
	if html, _ := deliverByMethod(t, e)["html"].(string); strings.Contains(html, "<img") {
		t.Errorf("logo shown without mail_logo:\n%s", html)
	}

	e = setupMailFiles(t)
	storeFile(t, e, "public/crest.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`))
	letterHead(t, e, Doc{"image": "/files/crest.svg", "mail_logo": true})
	if html, _ := deliverByMethod(t, e)["html"].(string); strings.Contains(html, "<img") {
		t.Errorf("an SVG logo was inlined:\n%s", html)
	}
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
