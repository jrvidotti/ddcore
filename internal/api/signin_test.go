package api

import (
	"testing"
	"time"
)

// signInOf calls a method that answers ddcore.session.signedInAt and
// signInMethod (#183).
func (x *env) signInOf(auth string) (at, method any) {
	x.t.Helper()
	r := x.call("POST", "/api/method/demo.services.diag.signIn", map[string]any{}, auth)
	x.expect(r, 200, "")
	m, _ := r.Body["data"].(map[string]any)
	return m["at"], m["method"]
}

func recent(t *testing.T, at any) {
	t.Helper()
	s, _ := at.(string)
	ts, err := time.Parse(time.RFC3339, s)
	if err != nil || time.Since(ts) > time.Minute || time.Until(ts) > time.Minute {
		t.Fatalf("signedInAt %v is not the time of the sign-in", at)
	}
}

// Server code learns when and how the session it serves was signed in to,
// to ask for a recent sign-in before a sensitive action; what the session
// did not sign in to itself never counts.
func TestSessionSignIn(t *testing.T) {
	x, idp := ssoEnv(t)
	emailCodeOn(x)

	at, method := x.signInOf("sid:" + x.sid("ana@x.com"))
	recent(t, at)
	if method != "password" {
		t.Fatalf("a password sign-in says %v", method)
	}

	_, sid := x.ssoLogin(idp, "", map[string]any{"sub": "sub-ana", "email": "ana@x.com"})
	if sid == "" {
		t.Fatal("single sign-on failed")
	}
	at, method = x.signInOf("sid:" + sid)
	recent(t, at)
	if method != "sso:fake" {
		t.Fatalf("a single sign-on says %v", method)
	}

	x.expect(x.requestCode("ana@x.com", ""), 200, "")
	r := x.codeLogin("ana@x.com", x.mailedCode("ana@x.com"))
	x.expect(r, 200, "")
	at, method = x.signInOf("sid:" + sidOfResp(r))
	recent(t, at)
	if method != "email_code" {
		t.Fatalf("a code sign-in says %v", method)
	}

	if at, method = x.signInOf("token:" + x.apiKey("ana@x.com")); at != nil || method != "api_key" {
		t.Fatalf("an API key says %v %v", at, method)
	}
	if at, method = x.signInOf(""); at != nil || method != nil {
		t.Fatalf("Guest says %v %v", at, method)
	}

	// the administrator's sign-in is not the person's
	admin := "sid:" + x.sid("Admin")
	x.expect(x.call("POST", "/api/impersonate", map[string]any{"user": "ana@x.com"}, admin), 200, "")
	if at, method = x.signInOf(admin); at != nil || method != "impersonation" {
		t.Fatalf("an impersonation says %v %v", at, method)
	}

	// a session opened before the method was recorded still has its time
	old := x.sid("ana@x.com")
	if _, err := x.e.DB.Pool.Exec(x.ctx, `UPDATE ddcore_session SET data = data - 'method', created = now() - interval '13 hours' WHERE sid = $1`, old); err != nil {
		t.Fatal(err)
	}
	at, method = x.signInOf("sid:" + old)
	if s, _ := at.(string); s == "" || method != nil {
		t.Fatalf("an older session says %v %v", at, method)
	} else if ts, _ := time.Parse(time.RFC3339, s); time.Since(ts) < 12*time.Hour {
		t.Fatalf("signedInAt %v is not when the session was opened", at)
	}
}

// On a site with tenancy, moving the session to another of the person's
// spaces is not a new sign-in: the time and method stay what they were.
func TestSessionSignIn_Tenancy(t *testing.T) {
	x := setupMembers(t)
	sid := "sid:" + x.sid(alfaUser)
	at, method := x.signInOf(sid)
	recent(t, at)
	if method != "password" {
		t.Fatalf("in alfa the session says %v", method)
	}
	x.expect(x.call("POST", "/api/tenant/enter", map[string]any{"tenant": "beta"}, sid), 200, "")
	if at2, method2 := x.signInOf(sid); at2 != at || method2 != method {
		t.Fatalf("entering beta changed the sign-in: %v %v -> %v %v", at, method, at2, method2)
	}
}
