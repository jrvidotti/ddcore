package engine

import (
	"context"
	"strings"
	"testing"
	"time"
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

// In the sweep a url the data spoiled has no write to refuse, and must not hold
// back the documents after it: the notice opens its document.
func TestNotificationDeskURLDoesNotStopTheSweep(t *testing.T) {
	files := notificationFixture()
	files["notifications/due.notification.ts"] = `import {defineNotification} from "@ddcore/sdk";
export default defineNotification({name:"due",doctype:"Reminder",date:{field:"due",days:0},recipients:doc=>[doc.reader],
 desk:{title:doc=>doc.title,message:()=>"m",url:doc=>"/r/" + doc.title}});`
	e := setupWith(t, files)
	seedNotificationUsers(t, e)
	for _, title := range []string{"a 100%", "b"} { // swept in id order
		insertReminder(t, e, title, "2020-01-01", true)
	}
	if err := e.SweepNotifications(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
	runAs(t, e, "reader@example.com", func(c *Ctx) error {
		p, err := c.ListNotifications(10, 0, nil)
		got := map[string]string{}
		for _, n := range p.Data {
			got[n.Title] = n.URL
		}
		if url, ok := got["a 100%"]; !ok || url != "" || got["b"] != "/r/b" {
			t.Errorf("urls = %v", got)
		}
		return err
	})
}
