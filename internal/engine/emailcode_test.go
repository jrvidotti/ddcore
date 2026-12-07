package engine

import (
	"strings"
	"testing"

	"github.com/jrvidotti/ddcore/internal/config"
)

// The template a sign-in code is mailed with must exist and keep its
// arguments out of the delivery record (#180).
func TestEmailCodeTemplateIsChecked(t *testing.T) {
	e := setupMail(t)
	templates := e.Current().Snap.MailTemplates
	if tpl, ok := templates[MailTemplateLoginCode]; !ok || !tpl.Sensitive {
		t.Fatalf("the core's code template: %+v (declared: %v)", tpl, ok)
	}
	on := func(name string) config.EmailCodePolicy { return config.EmailCodePolicy{Enabled: true, Template: name} }
	if err := checkEmailCodeTemplate(on(""), templates); err != nil {
		t.Fatalf("the core's own: %v", err)
	}
	if err := checkEmailCodeTemplate(on("demo.segredo"), templates); err != nil {
		t.Fatalf("an app's sensitive template: %v", err)
	}
	for name, want := range map[string]string{"demo.nada": "no mail template", "demo.aviso": "sensitive"} {
		if err := checkEmailCodeTemplate(on(name), templates); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := checkEmailCodeTemplate(config.EmailCodePolicy{Template: "demo.nada"}, templates); err != nil {
		t.Errorf("checked while off: %v", err)
	}
}

func TestEmailCodeDigits(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		c, err := newEmailCode(8)
		if err != nil {
			t.Fatal(err)
		}
		if len(c) != 8 || strings.Trim(c, "0123456789") != "" {
			t.Fatalf("code %q", c)
		}
		seen[c] = true
	}
	if len(seen) < 45 {
		t.Fatalf("only %d distinct codes in 50", len(seen))
	}
}
