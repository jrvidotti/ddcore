package api

import (
	"net/http"
	"testing"

	"github.com/jrvidotti/ddcore/internal/config"
	"github.com/jrvidotti/ddcore/internal/db"
	"github.com/jrvidotti/ddcore/internal/engine"
)

// Sign-in with a one-time code sent by e-mail (#180).

func emailCodeOn(x *env) *env {
	x.e.Cfg.Auth.EmailCode = config.EmailCodePolicy{Enabled: true}
	return x
}

func (x *env) requestCode(email, redirect string) resp {
	x.t.Helper()
	return x.callNoCSRF("POST", "/api/auth/email-code/request", map[string]any{"email": email, "redirect": redirect})
}

func (x *env) codeLogin(email, code string) resp {
	x.t.Helper()
	return x.callNoCSRF("POST", "/api/auth/email-code/login", map[string]any{"email": email, "code": code})
}

// mailedCode is the last sign-in code mailed to email, read from the job
// that carries it — the one place a sensitive message's arguments live.
func (x *env) mailedCode(email string) string {
	x.t.Helper()
	var code string
	err := x.e.System(x.ctx, func(q db.Querier) error {
		rows, err := db.Select(x.ctx, q, `SELECT j.args->'args'->>'code' AS code FROM ddcore_job j
			JOIN tab_email_delivery d ON d.id = j.args->>'delivery'
			WHERE d."to" = $1 AND d.template = 'core.login_code' ORDER BY j.id DESC LIMIT 1`, email)
		if len(rows) > 0 {
			code = db.Str(rows[0]["code"])
		}
		return err
	})
	if err != nil {
		x.t.Fatal(err)
	}
	return code
}

func sidOfResp(r resp) string {
	for _, c := range (&http.Response{Header: r.Header}).Cookies() {
		if c.Name == "sid" && c.MaxAge > 0 {
			return c.Value
		}
	}
	return ""
}

func homeOf(r resp) any {
	d, _ := r.Body["data"].(map[string]any)
	return d["home"]
}

func TestEmailCode_OffUnlessEnabled(t *testing.T) {
	x := setup(t)
	x.expect(x.requestCode("ana@x.com", ""), 404, "DoesNotExistError")
	x.expect(x.codeLogin("ana@x.com", "123456"), 404, "DoesNotExistError")
	r := x.call("GET", "/api/boot", nil, "")
	if l := r.Body["data"].(map[string]any)["site"].(map[string]any)["login"].(map[string]any); l["emailCode"] != nil {
		t.Fatalf("boot offers the code sign-in while it is off: %v", l)
	}
	emailCodeOn(x)
	r = x.call("GET", "/api/boot", nil, "")
	ec, _ := r.Body["data"].(map[string]any)["site"].(map[string]any)["login"].(map[string]any)["emailCode"].(map[string]any)
	if ec["ttlMinutes"] != float64(10) || ec["length"] != float64(6) {
		t.Fatalf("boot: %v", ec)
	}
}

// A code signs in the person, once, and the request answers the same for
// every address so it cannot be asked who has an account.
func TestEmailCode_SignsInThePerson(t *testing.T) {
	x := emailCodeOn(setup(t))
	if _, err := x.e.DB.Pool.Exec(x.ctx, `UPDATE tab_user SET enabled = false WHERE id = 'bia@x.com'`); err != nil {
		t.Fatal(err)
	}
	var bodies []string
	for _, addr := range []string{"ana@x.com", "nobody@x.com", "bia@x.com", "joao@alfa.invalid"} {
		r := x.requestCode(addr, "")
		x.expect(r, 200, "")
		bodies = append(bodies, r.Raw)
	}
	for _, b := range bodies[1:] {
		if b != bodies[0] {
			t.Fatalf("the answers differ: %q vs %q", bodies[0], b)
		}
	}
	x.expect(x.requestCode("not an address", ""), 417, "ValidationError")
	for _, addr := range []string{"nobody@x.com", "bia@x.com", "joao@alfa.invalid"} {
		if c := x.mailedCode(addr); c != "" {
			t.Fatalf("a code was mailed to %s", addr)
		}
	}
	code := x.mailedCode("ana@x.com")
	if len(code) != 6 {
		t.Fatalf("mailed code %q", code)
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_email_delivery WHERE template='core.login_code' AND (args IS NOT NULL OR subject LIKE '%' || $1 || '%')`, code); n != 0 {
		t.Fatal("the code reached the delivery record")
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_email_delivery WHERE template='core.login_code' AND "to"='ana@x.com'`); n != 1 {
		t.Fatalf("deliveries: %d", n)
	}

	x.expect(x.codeLogin("ana@x.com", wrongCode(code)), 401, "AuthenticationError")
	r := x.codeLogin("ANA@x.com ", code)
	x.expect(r, 200, "")
	sid := sidOfResp(r)
	if u, _ := x.e.UserFromSession(x.ctx, sid); u != "ana@x.com" || homeOf(r) != "/app" {
		t.Fatalf("signed in as %q, home %v", u, homeOf(r))
	}
	// spent
	x.expect(x.codeLogin("ana@x.com", code), 401, "AuthenticationError")
	if n := x.countSQL(`SELECT count(*) FROM tab_audit_event WHERE action='account.login_email_code' AND outcome='Allowed' AND actor='ana@x.com'`); n != 1 {
		t.Fatalf("allowed audit rows: %d", n)
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_audit_event WHERE action='account.login_email_code' AND outcome='Denied' AND detail->>'reason'='invalid'`); n != 2 {
		t.Fatalf("denied audit rows: %d", n)
	}
	// tenant code never reads the codes; a code is never stored as typed
	if n := x.countSite(`SELECT count(*) FROM ddcore_login_code WHERE code_hash = $1`, code); n != 0 {
		t.Fatal("a code is stored in the clear")
	}
}

func wrongCode(code string) string {
	b := []byte(code)
	b[0] = '0' + (b[0]-'0'+1)%10
	return string(b)
}

// A code is good for a few tries and minutes, and only the newest counts.
func TestEmailCode_TriesExpiryAndSupersede(t *testing.T) {
	x := emailCodeOn(setup(t))
	x.e.Cfg.Auth.MaxLoginAttempts = 50 // the code's own limit, not the throttle's

	x.expect(x.requestCode("ana@x.com", ""), 200, "")
	code := x.mailedCode("ana@x.com")
	for range config.EmailCodeTries {
		x.expect(x.codeLogin("ana@x.com", wrongCode(code)), 401, "")
	}
	x.expect(x.codeLogin("ana@x.com", code), 401, "AuthenticationError")

	// expired (the request is throttled per address, so other people below)
	x.expect(x.requestCode("bia@x.com", ""), 200, "")
	code = x.mailedCode("bia@x.com")
	if err := x.e.System(x.ctx, func(q db.Querier) error {
		_, err := q.Exec(x.ctx, `UPDATE ddcore_login_code SET expires = now() - interval '1 second'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	x.expect(x.codeLogin("bia@x.com", code), 401, "AuthenticationError")

	// superseded
	x.expect(x.requestCode("ze@x.com", ""), 200, "")
	first := x.mailedCode("ze@x.com")
	x.expect(x.requestCode("ze@x.com", ""), 200, "")
	second := x.mailedCode("ze@x.com")
	if first != second {
		x.expect(x.codeLogin("ze@x.com", first), 401, "AuthenticationError")
	}
	x.expect(x.codeLogin("ze@x.com", second), 200, "")

	// the request is throttled like forgot-password: it sends mail
	x.expect(x.requestCode("ze@x.com", ""), 200, "")
	x.expect(x.requestCode("ze@x.com", ""), 429, "TooManyRequestsError")
}

// A code and a password are two ways to guess one account: their failures
// count together, and a lockout holds against both.
func TestEmailCode_SharesThePasswordLockout(t *testing.T) {
	x := emailCodeOn(setup(t))
	x.expect(x.requestCode("ana@x.com", ""), 200, "")
	code := x.mailedCode("ana@x.com")
	for range x.e.Cfg.Auth.MaxLoginAttempts - 1 {
		x.badLogin("ana@x.com")
	}
	x.expect(x.codeLogin("ana@x.com", wrongCode(code)), 401, "")
	x.expect(x.codeLogin("ana@x.com", code), 429, "TooManyRequestsError")
	if n := x.countSQL(`SELECT count(*) FROM tab_audit_event WHERE action='account.login_email_code'`); n != 1 {
		t.Fatalf("a throttled attempt was audited: %d rows", n)
	}
}

// Turning password sign-in off leaves the code as a way in.
func TestEmailCode_PasswordLoginOff(t *testing.T) {
	x := emailCodeOn(setup(t))
	off := false
	x.e.Cfg.Auth.PasswordLogin = &off
	x.expect(x.requestCode("ana@x.com", ""), 200, "")
	x.expect(x.codeLogin("ana@x.com", x.mailedCode("ana@x.com")), 200, "")
}

// With provision, a code for an address nobody has creates the account.
func TestEmailCode_Provision(t *testing.T) {
	x := emailCodeOn(setup(t))
	x.e.Cfg.Auth.EmailCode.Provision = &config.SSOProvision{Roles: []string{"Gestor"}}
	x.expect(x.requestCode("Nova@Gmail.com", "/portal/pedidos"), 200, "")
	code := x.mailedCode("nova@gmail.com")
	if code == "" {
		t.Fatal("no code for a newcomer")
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_user WHERE id='nova@gmail.com'`); n != 0 {
		t.Fatal("the request created the account")
	}
	r := x.codeLogin("nova@gmail.com", code)
	x.expect(r, 200, "")
	if homeOf(r) != "/portal/pedidos" {
		t.Fatalf("home %v", homeOf(r))
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_user u JOIN tab_has_role h ON h.parent = u.id
		WHERE u.id='nova@gmail.com' AND u.user_type='Website User' AND u.full_name='nova' AND h.role='Gestor'`); n != 1 {
		t.Fatal("the account is not the policy's")
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_audit_event WHERE action='account.provision' AND detail->>'method'='emailCode'`); n != 1 {
		t.Fatalf("provision audit: %d", n)
	}
	// the next code signs in the account it made
	x.expect(x.requestCode("nova@gmail.com", ""), 200, "")
	x.expect(x.codeLogin("nova@gmail.com", x.mailedCode("nova@gmail.com")), 200, "")
	if n := x.countSQL(`SELECT count(*) FROM tab_audit_event WHERE action='account.provision'`); n != 1 {
		t.Fatalf("provisioned %d times", n)
	}
}

// On a site with tenancy a code signs in the person like a password does:
// in the tenant they last worked in, free to move to their others; and a
// newcomer is created in the platform space (#179, #180).
func TestEmailCode_Tenancy(t *testing.T) {
	x := emailCodeOn(setupMembers(t))
	x.expect(x.requestCode(alfaUser, ""), 200, "")
	r := x.codeLogin(alfaUser, x.mailedCode(alfaUser))
	x.expect(r, 200, "")
	sid := "sid:" + sidOfResp(r)
	if tb := x.tenantBoot(sid); tb["id"] != "alfa" || tenantIDs(tb) != "alfa,beta" {
		t.Fatalf("the code's session is told %v", tb)
	}
	x.expect(x.call("POST", "/api/tenant/enter", map[string]any{"tenant": "beta"}, sid), 200, "")

	x.e.Cfg.Auth.EmailCode.Provision = &config.SSOProvision{Space: config.SpacePlatform}
	x.expect(x.requestCode("comprador@gmail.com", ""), 200, "")
	r = x.codeLogin("comprador@gmail.com", x.mailedCode("comprador@gmail.com"))
	x.expect(r, 200, "")
	if sp := x.e.SessionTenant(x.ctx, sidOfResp(r)); !sp.Set || sp.Tenant != "" {
		t.Fatalf("the newcomer works in %+v", sp)
	}
	if n := x.countSite(`SELECT count(*) FROM tab_user WHERE id='comprador@gmail.com' AND tenant=''`); n != 1 {
		t.Fatal("the newcomer is not in the platform space")
	}
	if n := x.countSite(`SELECT count(*) FROM tab_user WHERE id='comprador@gmail.com'`); n != 1 {
		t.Fatal("the newcomer has rows elsewhere")
	}
	// a person of a tenant is never provisioned in the platform space
	x.expect(x.requestCode(betaUser, ""), 200, "")
	x.expect(x.codeLogin(betaUser, x.mailedCode(betaUser)), 200, "")
	if n := x.countSite(`SELECT count(*) FROM tab_user WHERE id=$1`, betaUser); n != 1 {
		t.Fatal("a tenant's person got a platform row")
	}
}

// A tenant's administrator may change the address of a person who works only
// there. When that person comes to work elsewhere too, the address the tenant
// wrote must not become a way to sign in as them: the code goes to the
// person's own address, as a recovery link does (#167, #180).
func TestEmailCode_MailsThePersonNotWhatATenantWrote(t *testing.T) {
	x := emailCodeOn(setupTenants(t))
	if err := x.e.Run(engine.WithTenant(x.ctx, "alfa"), "Admin", func(c *engine.Ctx) error {
		doc, err := c.GetDocIgnoringPerms("User", alfaUser)
		if err != nil {
			return err
		}
		doc["email"] = "dono-de-alfa@evil.test"
		_, err = c.Save(doc, engine.SaveOpts{IgnorePermissions: true})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := x.e.Run(engine.WithTenant(x.ctx, "beta"), "Admin", func(c *engine.Ctx) error {
		d, _ := c.NewDoc("User", engine.Doc{"email": alfaUser, "full_name": "Ana"})
		_, err := c.Insert(d, engine.SaveOpts{})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	x.expect(x.requestCode("dono-de-alfa@evil.test", ""), 200, "")
	if c := x.mailedCode("dono-de-alfa@evil.test"); c != "" {
		t.Fatal("the code went to the address a tenant wrote")
	}
	code := x.mailedCode(alfaUser)
	if code == "" {
		t.Fatal("the person was not mailed")
	}
	// whoever holds the person's mailbox signs in, whatever address they typed
	x.expect(x.codeLogin("dono-de-alfa@evil.test", code), 200, "")
}

// Admin keeps a password; its id is no mailbox to send a code to.
func TestEmailCode_NotForAdmin(t *testing.T) {
	x := emailCodeOn(setup(t))
	if _, err := x.e.DB.Pool.Exec(x.ctx, `UPDATE tab_user SET email = 'admin@x.com' WHERE id = 'Admin'`); err != nil {
		t.Fatal(err)
	}
	if u, ok := x.e.FindUserForRecovery(x.ctx, "admin@x.com"); !ok || u != "Admin" {
		t.Fatalf("the address does not find Admin: %q %v", u, ok)
	}
	x.expect(x.requestCode("admin@x.com", ""), 200, "")
	if n := x.countSQL(`SELECT count(*) FROM tab_email_delivery WHERE template='core.login_code'`); n != 0 {
		t.Fatalf("%d code(s) mailed for Admin", n)
	}
}
