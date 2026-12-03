package mail

import (
	"strings"
	"testing"
)

func TestRenderParagraphsAndHeading(t *testing.T) {
	text, html := Render([]Block{
		{Type: "h", Text: "Your order"},
		{Type: "p", Text: "Hi Ana,"},
		{Type: "p", Text: "We received it."},
	})

	if !strings.Contains(text, "Your order\n==========") {
		t.Errorf("heading is not underlined in text:\n%s", text)
	}
	if !strings.Contains(text, "Hi Ana,\n\nWe received it.") {
		t.Errorf("paragraphs are not separated by a blank line:\n%s", text)
	}
	for _, want := range []string{"<h2", ">Your order</h2>", "<p", ">Hi Ana,</p>"} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in:\n%s", want, html)
		}
	}
}

// Every string in a block arrives already translated from app code, so it is
// data and never markup. The renderer is the only thing standing between a
// customer's name and the reader's mail client.
func TestRenderEscapesEveryString(t *testing.T) {
	text, html := Render([]Block{
		{Type: "p", Text: `Tom & "Jerry" <script>`},
		{Type: "table", Head: []string{"<th>"}, Rows: [][]string{{"<td>"}}},
		{Type: "button", Text: "<b>go</b>", URL: "https://x.com/?a=1&b=2"},
	})

	if strings.Contains(html, "<script>") || strings.Contains(html, "<b>go</b>") || strings.Contains(html, "<th>") {
		t.Errorf("unescaped markup survived into the HTML part:\n%s", html)
	}
	if !strings.Contains(html, "Tom &amp; &quot;Jerry&quot; &lt;script&gt;") {
		t.Errorf("expected escaped text:\n%s", html)
	}
	if !strings.Contains(html, `href="https://x.com/?a=1&amp;b=2"`) {
		t.Errorf("expected an escaped href:\n%s", html)
	}
	// The text part is not markup, so it keeps the characters as written.
	if !strings.Contains(text, `Tom & "Jerry" <script>`) {
		t.Errorf("text part should not be escaped:\n%s", text)
	}
}

// A mail client will not follow javascript:, but the framework should not be
// the thing that put it there.
func TestRenderRefusesAnUnsafeButtonScheme(t *testing.T) {
	_, html := Render([]Block{{Type: "button", Text: "click", URL: "javascript:alert(1)"}})
	if strings.Contains(html, "javascript:") {
		t.Errorf("unsafe scheme survived:\n%s", html)
	}
	if strings.Contains(html, "<a ") {
		t.Errorf("an unsafe URL must not become a link:\n%s", html)
	}
}

func TestRenderAlignsTableColumnsInText(t *testing.T) {
	text, html := Render([]Block{{
		Type: "table",
		Head: []string{"Item", "Qty"},
		Rows: [][]string{{"Cadeira", "2"}, {"Pá", "10"}},
	}})

	// Not TrimSpace: the last cell is padded, and trimming it would hide the
	// very thing this test is about.
	lines := strings.Split(text, "\n")
	if len(lines) != 4 { // head, rule, two rows
		t.Fatalf("expected four lines, got %d:\n%s", len(lines), text)
	}
	width := len([]rune(lines[0]))
	for i, l := range lines {
		if got := len([]rune(l)); got != width {
			t.Errorf("line %d is %d runes wide, want %d:\n%s", i, got, width, text)
		}
	}
	// "Pá" is two runes and three bytes: padding must count runes.
	if !strings.Contains(text, "Pá      | 10") {
		t.Errorf("accented cell is padded by bytes, not runes:\n%s", text)
	}
	if !strings.Contains(html, "<table") || !strings.Contains(html, "<th") || !strings.Contains(html, "<td") {
		t.Errorf("expected a real table in the HTML part:\n%s", html)
	}
}

func TestRenderRuleAndUnknownBlock(t *testing.T) {
	text, html := Render([]Block{
		{Type: "p", Text: "before"},
		{Type: "rule"},
		{Type: "nonsense", Text: "dropped"},
		{Type: "p", Text: "after"},
	})
	if !strings.Contains(text, "before") || !strings.Contains(text, "after") {
		t.Errorf("a block the renderer does not know must not swallow its neighbours:\n%s", text)
	}
	if strings.Contains(text, "dropped") || strings.Contains(html, "dropped") {
		t.Errorf("an unknown block should render nothing:\n%s\n%s", text, html)
	}
	if !strings.Contains(html, "<hr") {
		t.Errorf("expected a rule in the HTML part:\n%s", html)
	}
}

func TestRenderEmptyIsEmpty(t *testing.T) {
	text, html := Render(nil)
	if text != "" || html != "" {
		t.Errorf("nothing in, nothing out; got %q / %q", text, html)
	}
}

// An unbranded site sends exactly what it always has: these are the styles the
// renderer used before branding existed, written out rather than derived.
func TestRenderUnbrandedIsTheCoreLook(t *testing.T) {
	blocks := []Block{
		{Type: "h", Text: "Title"},
		{Type: "button", Text: "Go", URL: "https://x.com"},
		{Type: "table", Head: []string{"A"}, Rows: [][]string{{"1"}}},
	}
	text, html := Render(blocks)
	bText, bHTML := RenderBranded(blocks, Branding{})
	if text != bText || html != bHTML {
		t.Fatalf("an empty Branding changed the output:\n%s\n---\n%s", html, bHTML)
	}
	for _, want := range []string{
		`<h2 style="margin:0 0 12px;font:600 18px/1.3 -apple-system,Segoe UI,Roboto,Helvetica,Arial,sans-serif;color:#1a1a1a">Title</h2>`,
		`style="display:inline-block;padding:10px 18px;border-radius:6px;background:#1a1a1a;color:#ffffff;text-decoration:none;font:600 14px/1 -apple-system,Segoe UI,Roboto,Helvetica,Arial,sans-serif"`,
		`<th style="padding:6px 10px;border-bottom:2px solid #1a1a1a;text-align:left">A</th>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in:\n%s", want, html)
		}
	}
	if strings.Contains(html, "<img") || strings.Contains(html, "#6b6b6b") {
		t.Errorf("an unbranded message grew a logo or a footer:\n%s", html)
	}
}

// The renderer picks the button's text colour, so a light brand colour cannot
// leave white text on a pale button.
func TestRenderBrandedButtonKeepsItsLabelReadable(t *testing.T) {
	button := []Block{{Type: "button", Text: "Go", URL: "https://x.com"}}
	for _, c := range []struct{ accent, label string }{
		{"#0b2a4a", "#ffffff"}, // navy
		{"#f5c542", "#1a1a1a"}, // gold
		{"#FFFFFF", "#1a1a1a"}, // upper case is still a colour
	} {
		_, html := RenderBranded(button, Branding{Accent: c.accent})
		want := "background:" + strings.ToLower(c.accent) + ";color:" + c.label + ";"
		if !strings.Contains(html, want) {
			t.Errorf("accent %s: missing %q in:\n%s", c.accent, want, html)
		}
	}
}

func TestRenderBrandedHeadingColour(t *testing.T) {
	_, html := RenderBranded([]Block{
		{Type: "h", Text: "Title"},
		{Type: "table", Head: []string{"A"}, Rows: [][]string{{"1"}}},
	}, Branding{Heading: "#0b2a4a"})
	if !strings.Contains(html, "18px/1.3 -apple-system,Segoe UI,Roboto,Helvetica,Arial,sans-serif;color:#0b2a4a\">Title") {
		t.Errorf("heading colour missing on the h2:\n%s", html)
	}
	if !strings.Contains(html, "border-bottom:2px solid #0b2a4a") {
		t.Errorf("heading colour missing on the table header:\n%s", html)
	}
}

// A colour reaches a style attribute only in the shape the Color field stores;
// anything else falls back to the core's own.
func TestRenderBrandedRefusesAColourThatIsNotOne(t *testing.T) {
	_, html := RenderBranded([]Block{{Type: "button", Text: "Go", URL: "https://x.com"}},
		Branding{Accent: `red;background:url(https://evil)"`, Heading: "#abc"})
	if strings.Contains(html, "evil") {
		t.Fatalf("a crafted colour reached the markup:\n%s", html)
	}
	if !strings.Contains(html, "background:#1a1a1a;color:#ffffff;") {
		t.Errorf("expected the default accent:\n%s", html)
	}
}

func TestRenderBrandedLogoAndFooter(t *testing.T) {
	blocks := []Block{{Type: "p", Text: "Hi"}}
	text, html := RenderBranded(blocks, Branding{
		Logo:    &Attachment{Filename: "logo.png", ContentType: "image/png", Content: []byte("x"), ContentID: "logo-1@ddcore"},
		LogoAlt: `Tom & "Jerry"`,
		Align:   "Center",
		Footer:  "Acme <Ltd>\nYou are a member.",
	})
	logo := `<p style="margin:0 0 24px;text-align:center"><img src="cid:logo-1@ddcore" alt="Tom &amp; &quot;Jerry&quot;" height="60" style="max-height:60px;border:0"></p>`
	if !strings.HasPrefix(html, logo+"\n") {
		t.Errorf("expected the logo first:\n%s", html)
	}
	if !strings.HasSuffix(html, ";color:#6b6b6b\">Acme &lt;Ltd&gt;<br>You are a member.</p>") {
		t.Errorf("expected an escaped footer last, lines kept:\n%s", html)
	}
	// Branding is the HTML part's business: the text part is unchanged.
	if plain, _ := Render(blocks); text != plain {
		t.Errorf("branding changed the text part: %q, want %q", text, plain)
	}
}
