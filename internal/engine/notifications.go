package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jrvidotti/ddcore/internal/cerr"
	"github.com/jrvidotti/ddcore/internal/db"
	"github.com/jrvidotti/ddcore/internal/js"
)

// Notifications are internal records, deliberately absent from DocType metadata.
// Their only public interface derives the recipient from the authenticated ctx.
type Notification struct {
	ID               string    `json:"id"`
	Title            string    `json:"title"`
	Message          string    `json:"message"`
	Creation         time.Time `json:"creation"`
	Read             bool      `json:"read"`
	ReferenceDoctype string    `json:"reference_doctype"`
	ReferenceID      string    `json:"reference_id"`
	// URL is the path of this site the rule's desk.url named (#202); without
	// one the notification opens its document.
	URL string `json:"url,omitempty"`
}
type NotificationPage struct {
	Data  []Notification `json:"data"`
	Total int            `json:"total"`
}

// withNotificationUser runs fn as the recipient, in the recipient's language.
func (c *Ctx) withNotificationUser(user string, fn func(*Ctx) error) error {
	return c.withUserLang(user, c.RecipientLang([]string{user}), fn)
}

func (c *Ctx) notificationAccess(user, doctype, name string) (bool, error) {
	if user == "" || user == "Guest" {
		return false, nil
	}
	rows, err := db.Select(c.Ctx, c.Q(), `SELECT enabled FROM tab_user WHERE id=$1`, user)
	if err != nil {
		return false, err
	}
	if len(rows) == 0 || rows[0]["enabled"] != true {
		return false, nil
	}
	allowed := false
	err = c.withNotificationUser(user, func(reader *Ctx) error {
		if _, ok := reader.St.Meta.Get(doctype); !ok {
			return nil
		}
		doc, err := reader.GetDoc(doctype, name)
		if err != nil {
			ce := cerr.From(err)
			if ce.Status == 403 || ce.Status == 404 {
				return nil
			}
			return err
		}
		ok, err := reader.HasPermission(doctype, "read", doc)
		if err != nil || !ok {
			return err
		}
		// GetDoc checks the document hook; GetList also applies permissionQuery.
		list, err := reader.GetList(doctype, ListArgs{Filters: map[string]any{"id": name}, Fields: []string{"id"}, Limit: 1})
		if err != nil {
			if cerr.From(err).Status == 403 {
				return nil
			}
			return err
		}
		allowed = len(list) == 1
		return nil
	})
	return allowed, err
}

func (c *Ctx) notificationsChanged(user string) {
	c.AfterCommit(func() {
		c.E.Events.Publish(Event{Name: "notifications_changed", User: user, Tenant: c.Tenant, Payload: map[string]any{}})
	})
}

func (c *Ctx) queueDocNotifications(doctype string, doc, before Doc, event string) error {
	if c.E.DB == nil {
		return nil
	}
	// Resolve before queuing: a rule whose resolveWhen and condition both hold
	// on this event replaces its open occurrence with the new one.
	if event != "on_insert" {
		if err := c.resolveDocNotifications(doctype, doc, before); err != nil {
			return err
		}
	}
	identity := "event:" + RandomToken()
	for _, rule := range c.St.Notifications {
		if rule.Doctype == doctype && rule.Event == event {
			if err := c.queueNotification(rule, doc, before, identity, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// resolveDocNotifications runs, on every write event of the document whatever
// the rule's own trigger, the resolveWhen of each rule on its DocType.
func (c *Ctx) resolveDocNotifications(doctype string, doc, before Doc) error {
	var rt *js.Runtime
	for _, rule := range c.St.Notifications {
		if rule.Doctype != doctype || !rule.Resolve {
			continue
		}
		if rt == nil {
			var err error
			if rt, err = c.RT(); err != nil {
				return err
			}
		}
		ok, err := rt.ResolveNotification(rule.Name, doc.JSON(), before.JSON(), c.notificationContext(doctype, doc.ID()))
		if err != nil {
			return err
		}
		if ok {
			if _, err = c.resolveNotifications(rule.Name, doctype, doc.ID()); err != nil {
				return err
			}
		}
	}
	return nil
}

// resolveNotifications marks every open occurrence of rule on the document read
// and resolved, for every recipient, and returns how many it resolved. A
// resolved occurrence's email still queued is withdrawn when its turn comes
// (notificationMailRefusal). A later match writes a fresh occurrence.
func (c *Ctx) resolveNotifications(rule, doctype, id string) (int, error) {
	rows, err := db.Select(c.Ctx, c.Q(), `UPDATE ddcore_notification SET read=true, resolved=clock_timestamp()
   WHERE rule=$1 AND reference_doctype=$2 AND reference_id=$3 AND resolved IS NULL RETURNING recipient, desk`, rule, doctype, id)
	if err != nil {
		return 0, err
	}
	told := map[string]bool{}
	for _, r := range rows {
		if user := db.Str(r["recipient"]); r["desk"] == true && !told[user] {
			told[user] = true
			c.notificationsChanged(user)
		}
	}
	return len(rows), nil
}

// ResolveNotificationRule is ddcore.notifications.resolve: resolveNotifications
// for app code that knows an occurrence went stale where no document condition
// can say so. rule is an app's rule or one the core writes itself; the caller
// must read the document, unless ignorePermissions skips the role grant (scopes
// and tenancy still apply, as for getDoc).
func (c *Ctx) ResolveNotificationRule(rule, doctype, id string, ignorePermissions bool) (int, error) {
	known := rule == "assignment" || rule == "share"
	for _, r := range c.St.Notifications {
		known = known || r.Name == rule
	}
	if !known {
		return 0, cerr.Validation("Notification rule {0} does not exist", rule)
	}
	if _, err := c.GetDocOpts(doctype, id, GetOpts{IgnorePermissions: ignorePermissions}); err != nil {
		return 0, err
	}
	return c.resolveNotifications(rule, doctype, id)
}

// queueNotification evaluates a rule and writes one occurrence per authorized
// recipient. claim, when given, runs once the condition holds and before any
// recipient is written; returning false means another sweep already owns this
// occurrence.
func (c *Ctx) queueNotification(rule js.Notification, doc, before Doc, identity string, claim func() (bool, error)) error {
	rt, err := c.RT()
	if err != nil {
		return err
	}
	nctx := c.notificationContext(rule.Doctype, doc.ID())
	evaluation, err := rt.EvaluateNotification(rule.Name, doc.JSON(), before.JSON(), nctx)
	if err != nil {
		return err
	}
	if !evaluation.Matches {
		return nil
	}
	if claim != nil {
		ok, err := claim()
		if err != nil || !ok {
			return err
		}
	}
	seen := map[string]bool{}
	for _, user := range evaluation.Recipients {
		if seen[user] {
			continue
		}
		seen[user] = true
		ok, err := c.notificationAccess(user, rule.Doctype, doc.ID())
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		// Claim before rendering or queuing. ON CONFLICT waits for concurrent claims
		// and leaves the transaction usable when another scanner already won.
		name := RandomToken()
		tag, err := c.Q().Exec(c.Ctx, `INSERT INTO ddcore_notification
   (id,rule,recipient,reference_doctype,reference_id,identity,desk)
   VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, name, rule.Name, user, rule.Doctype, doc.ID(), identity, rule.Desk)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		var content *js.NotificationContent
		err = c.withNotificationUser(user, func(reader *Ctx) error {
			// the rule decided on the whole document; what it writes to a
			// recipient is only what that recipient may read (SEC-02)
			now, err := reader.RedactDoc(rule.Doctype, doc.Clone())
			if err != nil {
				return err
			}
			was, err := reader.RedactDoc(rule.Doctype, before.Clone())
			if err != nil {
				return err
			}
			content, err = rt.RenderNotification(rule.Name, now.JSON(), was.JSON(), nctx)
			return err
		})
		if err != nil {
			return err
		}
		if content.URL != "" && !isSitePath(content.URL) {
			if claim == nil {
				return cerr.Validation("Notification {0}: desk.url must be a path of this site, not \"{1}\"", rule.Name, content.URL)
			}
			// a date rule runs in the sweep, where there is no write to refuse
			// and an error would hold back every document and tenant after this
			// one: the notice opens its document instead
			c.E.Log.Warn("notification desk.url is not a path of this site", "rule", rule.Name, "doctype", rule.Doctype, "id", doc.ID())
			content.URL = ""
		}
		if _, err = c.Q().Exec(c.Ctx, `UPDATE ddcore_notification SET title=$2,message=$3,url=$4 WHERE id=$1`, name, content.Title, content.Message, content.URL); err != nil {
			return err
		}
		if rule.Email != nil {
			var args map[string]any
			if len(content.EmailArgs) > 0 {
				if err = json.Unmarshal(content.EmailArgs, &args); err != nil {
					return err
				}
			}
			ref := MailReference{Doctype: rule.Doctype, ID: doc.ID()}
			if mute := coreMailPreference(rule); mute != "" {
				c.queueCoreNotificationMail(rt, name, user, rule.Email.Template, args, ref, mute)
			} else if err = c.queueNotificationMail(rt, name, user, rule.Email.Template, args, ref, ""); err != nil {
				return err
			}
		}
		if rule.Desk {
			c.notificationsChanged(user)
		}
	}
	return nil
}

// notificationContext is the context argument of the rule functions run on
// the write of doctype/id: the workflow transition the write is, when it is
// one (#151), or nil, which the runtime reads as no workflow.
func (c *Ctx) notificationContext(doctype, id string) json.RawMessage {
	wa := c.workflowActionOn(doctype, id)
	if wa == nil {
		return nil
	}
	b, _ := json.Marshal(map[string]any{"workflow": wa.flag()})
	return b
}

// coreMailPrefs maps each notification the framework writes itself to the User
// column that turns its email off. The inbox row is never affected.
var coreMailPrefs = map[string]string{
	"assignment":    "mute_assignment_email",
	"share":         "mute_share_email",
	"core.todo_due": "mute_due_email",
}

// coreMailPreference is the opt-out column that governs a rule's email, or ""
// for an app's rule: rule names carry no namespace, so an app may well call
// its own rule "share", and its mail is not the recipient's to switch off.
func coreMailPreference(rule js.Notification) string {
	if rule.App != "core" {
		return ""
	}
	return coreMailPrefs[rule.Name]
}

// queueNotificationMail queues the email of the notification row `notification`
// and links the delivery to it, so the send-time access check applies.
//
// User identifiers are resolved to their account's email, never interpreted as
// arbitrary external addresses supplied by a rule. A user without an address
// gets no mail and no error. muteCol, one of coreMailPrefs' columns, names the
// recipient's opt-out; with it, an address that could not be mailed (Admin's
// is the literal "Admin") is skipped rather than refused.
func (c *Ctx) queueNotificationMail(rt *js.Runtime, notification, user, template string, args map[string]any, ref MailReference, muteCol string) error {
	cols := "email"
	if muteCol != "" {
		cols += ", " + muteCol
	}
	users, err := db.Select(c.Ctx, c.Q(), `SELECT `+cols+` FROM tab_user WHERE id=$1`, user)
	if err != nil {
		return err
	}
	if len(users) == 0 || db.Str(users[0]["email"]) == "" {
		return nil
	}
	addr := db.Str(users[0]["email"])
	if muteCol != "" && (users[0][muteCol] == true || !validEmail(normalizeEmail(addr))) {
		return nil
	}
	payload, _ := json.Marshal(map[string]any{"template": template, "to": []string{addr}, "args": args,
		"lang": c.RecipientLang([]string{user}), "reference": ref, "key": "notification:" + notification})
	result, err := rt.CallFunction("core.services.mail.queue", payload)
	if err != nil {
		return err
	}
	var queued struct {
		Delivery string `json:"delivery"`
	}
	if err = json.Unmarshal(result, &queued); err != nil {
		return err
	}
	_, err = c.Q().Exec(c.Ctx, `UPDATE ddcore_notification SET email_delivery=$2 WHERE id=$1`, notification, queued.Delivery)
	return err
}

// queueCoreNotificationMail is queueNotificationMail for the framework's own
// notifications, where the email is a courtesy copy: a failure is rolled back
// to a savepoint and logged, and the inbox row (and the date sweep behind it)
// carries on.
func (c *Ctx) queueCoreNotificationMail(rt *js.Runtime, notification, user, template string, args map[string]any, ref MailReference, muteCol string) {
	c.BestEffort("notification email", []any{"recipient", user, "doctype", ref.Doctype, "id", ref.ID}, func() error {
		return c.queueNotificationMail(rt, notification, user, template, args, ref, muteCol)
	})
}

// NotifyUser records a persistent notification for user (e.g. on assignment).
func (c *Ctx) NotifyUser(user, refDoctype, refName, title, message string) error {
	return c.notifyUserAs("assignment", user, refDoctype, refName, title, message)
}

// notifyUserAs records a direct notification under rule ("assignment",
// "share"), for a recipient who can read the document.
func (c *Ctx) notifyUserAs(rule, user, refDoctype, refName, title, message string) error {
	if user == c.User {
		return nil
	}
	return c.notifyRecipient(rule, user, refDoctype, refName, title, message)
}

// notifyRecipient is notifyUserAs without leaving out the ctx's own user: for
// the framework writing as Admin on somebody else's behalf, where Admin is one
// of the readers to tell and the author is who has to be left out.
func (c *Ctx) notifyRecipient(rule, user, refDoctype, refName, title, message string) error {
	if user == "" || user == "Guest" {
		return nil
	}
	ok, err := c.notificationAccess(user, refDoctype, refName)
	if err != nil || !ok {
		return err
	}
	name := RandomToken()
	identity := fmt.Sprintf("%s:%s:%s:%s", rule, refDoctype, refName, name)
	tag, err := c.Q().Exec(c.Ctx, `INSERT INTO ddcore_notification
   (id,rule,recipient,reference_doctype,reference_id,identity,desk,title,message)
   VALUES($1,$2,$3,$4,$5,$6,true,$7,$8) ON CONFLICT DO NOTHING`,
		name, rule, user, refDoctype, refName, identity, title, message)
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		c.notificationsChanged(user)
		if rt, err := c.RT(); err != nil {
			c.E.Log.Warn("notification email failed", "recipient", user, "doctype", refDoctype, "id", refName, "err", err)
		} else {
			c.queueCoreNotificationMail(rt, name, user, MailTemplateNotification,
				map[string]any{"title": title, "message": message, "doctype": refDoctype, "id": refName},
				MailReference{Doctype: refDoctype, ID: refName}, coreMailPrefs[rule])
		}
	}
	return nil
}

func notificationFromRow(r map[string]any) Notification {
	// db.Select normalises a timestamptz to an RFC3339 string on its way out.
	return Notification{ID: db.Str(r["id"]), Title: db.Str(r["title"]), Message: db.Str(r["message"]), Creation: parseTime(r["creation"], time.UTC), Read: r["read"] == true,
		ReferenceDoctype: db.Str(r["reference_doctype"]), ReferenceID: db.Str(r["reference_id"]), URL: db.Str(r["url"])}
}

// Walk in bounded database batches and paginate only after permission checks:
// hidden rows cannot inflate counts or leave holes in a page.
func (c *Ctx) ListNotifications(limit, offset int, read *bool) (NotificationPage, error) {
	out := NotificationPage{Data: []Notification{}}
	if c.User == "Guest" || c.User == "" {
		return out, cerr.Auth("Sign in to continue")
	}
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	// Unread first, newest first within each group; the keyset cursor walks the same order.
	var cursorTime any
	cursorID, cursorRead := "", false
	for {
		rows, err := db.Select(c.Ctx, c.Q(), `SELECT id,title,message,creation,read,reference_doctype,reference_id,url
   FROM ddcore_notification WHERE recipient=$1 AND desk AND ($2::boolean IS NULL OR read=$2)
   AND ($3::timestamptz IS NULL OR read>$5 OR (read=$5 AND (creation,id)<($3,$4)))
   ORDER BY read,creation DESC,id DESC LIMIT 100`, c.User, read, cursorTime, cursorID, cursorRead)
		if err != nil {
			return out, err
		}
		for _, r := range rows {
			n := notificationFromRow(r)
			ok, err := c.notificationAccess(c.User, n.ReferenceDoctype, n.ReferenceID)
			if err != nil {
				return out, err
			}
			if !ok {
				continue
			}
			if out.Total >= offset && len(out.Data) < limit {
				out.Data = append(out.Data, n)
			}
			out.Total++
		}
		if len(rows) < 100 {
			break
		}
		last := rows[len(rows)-1]
		cursorTime = last["creation"]
		cursorID = db.Str(last["id"])
		cursorRead = last["read"] == true
	}
	return out, nil
}

func (c *Ctx) NotificationCount() (int, error) {
	unread := false
	p, err := c.ListNotifications(1, 0, &unread)
	return p.Total, err
}

func (c *Ctx) SetNotificationRead(name string, read bool) (Notification, error) {
	var zero Notification
	if c.User == "Guest" || c.User == "" {
		return zero, cerr.Auth("Sign in to continue")
	}
	rows, err := db.Select(c.Ctx, c.Q(), `SELECT * FROM ddcore_notification WHERE id=$1 AND recipient=$2 AND desk FOR UPDATE`, name, c.User)
	if err != nil {
		return zero, err
	}
	if len(rows) == 0 {
		return zero, cerr.NotFound("Notification not found")
	}
	n := notificationFromRow(rows[0])
	ok, err := c.notificationAccess(c.User, n.ReferenceDoctype, n.ReferenceID)
	if err != nil {
		return zero, err
	}
	if !ok {
		return zero, cerr.NotFound("Notification not found")
	}
	if _, err = c.Q().Exec(c.Ctx, `UPDATE ddcore_notification SET read=$2 WHERE id=$1`, name, read); err != nil {
		return zero, err
	}
	n.Read = read
	c.notificationsChanged(c.User)
	return n, nil
}

// notificationMailRefusal is checked before rendering and again before the
// transport call, and says why the delivery must not leave ("" when it may). A
// resolved occurrence, or a revoked or deleted reference, must never leave on a
// retry.
func (c *Ctx) notificationMailRefusal(delivery string) (string, error) {
	rows, err := db.Select(c.Ctx, c.Q(), `SELECT recipient,reference_doctype,reference_id,resolved FROM ddcore_notification WHERE email_delivery=$1`, delivery)
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", nil
	}
	r := rows[0]
	if r["resolved"] != nil {
		return "Notification resolved", nil
	}
	ok, err := c.notificationAccess(db.Str(r["recipient"]), db.Str(r["reference_doctype"]), db.Str(r["reference_id"]))
	if err != nil || ok {
		return "", err
	}
	return "Notification access revoked", nil
}

func notificationDue(value any, fieldtype string, days int, loc *time.Location) time.Time {
	var t time.Time
	if fieldtype == "Date" {
		s := db.Str(value)
		if v, ok := value.(time.Time); ok {
			s = v.Format("2006-01-02")
		}
		t, _ = time.ParseInLocation("2006-01-02", s, loc)
	} else {
		t = parseTime(value, loc).In(loc)
	}
	if t.IsZero() {
		return t
	}
	return t.AddDate(0, 0, days)
}

const notificationSweepMethod = "core.notifications.sweep"

// notificationCutoff bounds the sweep's SQL to rows that may already be due.
// A Date is exact; a Datetime gets a few hours of slack for a daylight-saving
// day, and notificationDue decides precisely.
func notificationCutoff(fieldtype string, days int, now time.Time, loc *time.Location) any {
	local := now.In(loc)
	if fieldtype == "Date" {
		return local.AddDate(0, 0, -days).Format("2006-01-02")
	}
	return local.AddDate(0, 0, -days).Add(3 * time.Hour)
}

// SweepNotifications has no high-water date: a newly enabled rule and a restart
// both recover still-valid historical dates. ddcore_notification_due records
// each (rule, document, due date) whose condition held, so a matched date is
// evaluated once rather than on every sweep, while one whose condition does not
// hold yet is evaluated again. A changed due date is a new occurrence. A
// separate transaction per batch bounds locks; a row lock makes evaluating a
// changed due date coherent.
//
// On a site with tenancy the sweep runs once per space: the documents, the
// ledger and the recipients are each tenant's own.
func (e *Engine) SweepNotifications(ctx context.Context, now time.Time) error {
	spaces, err := e.Spaces(ctx)
	if err != nil {
		return err
	}
	for _, tenant := range spaces {
		sctx := ctx
		if tenant != "" {
			sctx = WithTenant(ctx, tenant)
		}
		if err := e.sweepNotifications(sctx, now); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) sweepNotifications(ctx context.Context, now time.Time) error {
	st := e.Current()
	loc := e.Location()
	for _, rule := range st.Notifications {
		if rule.Date == nil {
			continue
		}
		d, err := st.DocType(rule.Doctype)
		if err != nil {
			return err
		}
		field := d.Field(rule.Date.Field)
		cutoff := notificationCutoff(field.Fieldtype, rule.Date.Days, now, loc)
		cursor := ""
		for {
			count := 0
			c := e.NewCtx(ctx, "Admin")
			c.St = st
			err := c.Run(func(c *Ctx) error {
				rows, err := db.Select(ctx, c.Q(), fmt.Sprintf(`SELECT id, %[2]s AS due FROM %[1]s
   WHERE id > $1 AND %[2]s IS NOT NULL AND %[2]s <= $2 ORDER BY id LIMIT 100`,
					db.Ident(d.TableName()), db.Ident(field.Fieldname)), cursor, cutoff)
				if err != nil {
					return err
				}
				count = len(rows)
				if count == 0 {
					return nil
				}
				names := make([]string, len(rows))
				for i, row := range rows {
					names[i] = db.Str(row["id"])
				}
				cursor = names[len(names)-1]
				marks, err := db.Select(ctx, c.Q(), `SELECT reference_id, due FROM ddcore_notification_due
   WHERE rule = $1 AND reference_doctype = $2 AND reference_id = ANY($3)`, rule.Name, d.Name, names)
				if err != nil {
					return err
				}
				done := map[string]bool{}
				for _, m := range marks {
					if t := parseTime(m["due"], time.UTC); !t.IsZero() {
						done[db.Str(m["reference_id"])+"\x00"+t.UTC().Format(time.RFC3339Nano)] = true
					}
				}
				for _, row := range rows {
					name := db.Str(row["id"])
					due := notificationDue(row["due"], field.Fieldtype, rule.Date.Days, loc)
					if due.IsZero() || due.After(now) || done[name+"\x00"+due.UTC().Format(time.RFC3339Nano)] {
						continue
					}
					doc, err := c.getDocForUpdate(d.Name, name)
					if err != nil {
						if cerr.From(err).Status == 404 {
							continue
						}
						return err
					}
					// The row may have changed since the batch was read.
					due = notificationDue(doc[field.Fieldname], field.Fieldtype, rule.Date.Days, loc)
					if due.IsZero() || due.After(now) {
						continue
					}
					claim := func() (bool, error) {
						tag, err := c.Q().Exec(c.Ctx, `INSERT INTO ddcore_notification_due (rule, reference_doctype, reference_id, due)
   VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`, rule.Name, d.Name, name, due)
						return err == nil && tag.RowsAffected() == 1, err
					}
					if err = c.queueNotification(rule, doc, nil, "date:"+due.UTC().Format(time.RFC3339Nano), claim); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				return err
			}
			if count < 100 {
				break
			}
		}
	}
	return nil
}
