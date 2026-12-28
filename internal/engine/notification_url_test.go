package engine

import (
	"context"
	"strings"
	"testing"
)

// desk.url is stored per occurrence and served to the inbox; one that leaves
// this site refuses the write, and none leaves the document as the target (#202).
func TestNotificationDeskURL(t *testing.T) {
	e := setupWith(t, map[string]string{
		"notifications/person.notification.ts": `import {defineNotification} from "@ddcore/sdk";
export default defineNotification({name:"person",doctype:"Pessoa",event:"on_insert",recipients:()=>["Admin"],
 desk:{title:doc=>doc.nome,message:()=>"m",url:doc=>doc.nome === "none" ? null : doc.nome === "number" ? 7 : doc.nome}});`,
	})
	insert := func(nome string) error {
		return e.Run(context.Background(), "Admin", func(c *Ctx) error {
			d, _ := c.NewDoc("Pessoa", Doc{"nome": nome})
			_, err := c.Insert(d, SaveOpts{})
			return err
		})
	}
	for _, nome := range []string{"/support/ticket/T-1?tab=a#b", "none"} {
		if err := insert(nome); err != nil {
			t.Fatalf("%s: %v", nome, err)
		}
	}
	for _, nome := range []string{"https://evil.test/x", "//evil.test", `/\evil.test`, "support", "javascript:alert(1)", "number"} {
		if err := insert(nome); err == nil || !strings.Contains(err.Error(), "desk.url") {
			t.Errorf("%s: %v, want a refusal naming desk.url", nome, err)
		}
	}
	err := e.Run(context.Background(), "Admin", func(c *Ctx) error {
		p, err := c.ListNotifications(10, 0, nil)
		if err != nil {
			return err
		}
		got := map[string]string{}
		for _, n := range p.Data {
			got[n.Title] = n.URL
			read, err := c.SetNotificationRead(n.ID, true)
			if err != nil || read.URL != n.URL {
				t.Errorf("marking as read answers url %q, %v; want %q", read.URL, err, n.URL)
			}
		}
		if len(got) != 2 || got["/support/ticket/T-1?tab=a#b"] != "/support/ticket/T-1?tab=a#b" || got["none"] != "" {
			t.Errorf("urls = %v", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
