package api

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/jrvidotti/ddcore/internal/config"
	"github.com/jrvidotti/ddcore/internal/db"
	"github.com/jrvidotti/ddcore/internal/engine"
)

// fakeIdP is just enough of an OpenID provider: discovery, keys, and a token
// endpoint that signs whatever claims the test staged for a code.
type fakeIdP struct {
	t      *testing.T
	srv    *httptest.Server
	key    *rsa.PrivateKey
	mu     sync.Mutex
	codes  map[string]fakeGrant
	issuer string // what the id_token claims; defaults to the server URL
	mux    *http.ServeMux
}

type fakeGrant struct {
	claims    map[string]any
	challenge string
}

func newFakeIdP(t *testing.T) *fakeIdP {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIdP{t: t, key: key, codes: map[string]fakeGrant{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"issuer": f.srv.URL, "authorization_endpoint": f.srv.URL + "/authorize",
			"token_endpoint": f.srv.URL + "/token", "jwks_uri": f.srv.URL + "/jwks",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		f.mu.Lock()
		g, ok := f.codes[r.Form.Get("code")]
		delete(f.codes, r.Form.Get("code"))
		f.mu.Unlock()
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]any{"error": "invalid_grant"})
			return
		}
		signer, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithHeader("kid", "k1"))
		payload, _ := json.Marshal(g.claims)
		jws, _ := signer.Sign(payload)
		tok, _ := jws.CompactSerialize()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "expires_in": 3600, "id_token": tok})
	})
	f.mux = mux
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

// ssoEnv wires a provider called "fake" into the test site.
func ssoEnv(t *testing.T, domains ...string) (*env, *fakeIdP) {
	return ssoOn(t, setup(t), domains...)
}

// ssoOn wires the "fake" provider into a site already set up.
func ssoOn(t *testing.T, x *env, domains ...string) (*env, *fakeIdP) {
	idp := newFakeIdP(t)
	x.e.Cfg.SiteURL = x.ts.URL
	x.e.Cfg.OIDC = []config.OIDCProvider{{ID: "fake", Label: "Fake", Issuer: idp.srv.URL,
		ClientID: "client-1", ClientSecret: "s3cret", Scopes: []string{"openid", "email"}, AllowedDomains: domains}}
	return x, idp
}

var noFollow = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

type ssoStart struct {
	state, nonce, challenge string
	cookie                  *http.Cookie
}

func (x *env) ssoStart(redirect string) ssoStart {
	x.t.Helper()
	res, err := noFollow.Get(x.ts.URL + "/api/auth/oidc/fake/start?redirect=" + url.QueryEscape(redirect))
	if err != nil {
		x.t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 302 {
		x.t.Fatalf("start: %d", res.StatusCode)
	}
	loc, _ := url.Parse(res.Header.Get("Location"))
	q := loc.Query()
	if q.Get("client_id") != "client-1" || q.Get("code_challenge_method") != "S256" ||
		q.Get("redirect_uri") != x.ts.URL+"/api/auth/oidc/fake/callback" {
		x.t.Fatalf("authorize URL: %s", loc)
	}
	var ck *http.Cookie
	for _, c := range res.Cookies() {
		if c.Name == oidcStateCookie {
			ck = c
		}
	}
	if ck == nil || !ck.HttpOnly || ck.Value != q.Get("state") {
		x.t.Fatalf("state cookie: %+v", ck)
	}
	return ssoStart{state: q.Get("state"), nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), cookie: ck}
}

// grant stages the id_token the provider will issue for code.
func (f *fakeIdP) grant(code string, st ssoStart, over map[string]any) {
	claims := map[string]any{
		"iss": f.srv.URL, "aud": "client-1", "sub": "sub-ana", "email": "ana@x.com", "email_verified": true,
		"nonce": st.nonce, "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
	}
	for k, v := range over {
		if v == nil {
			delete(claims, k)
		} else {
			claims[k] = v
		}
	}
	f.mu.Lock()
	f.codes[code] = fakeGrant{claims: claims, challenge: st.challenge}
	f.mu.Unlock()
}

// callback returns the redirect target and the session cookie, if any.
func (x *env) ssoCallback(query string, ck *http.Cookie) (string, string) {
	x.t.Helper()
	req, _ := http.NewRequest("GET", x.ts.URL+"/api/auth/oidc/fake/callback?"+query, nil)
	if ck != nil {
		req.AddCookie(ck)
	}
	res, err := noFollow.Do(req)
	if err != nil {
		x.t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 302 {
		x.t.Fatalf("callback: %d", res.StatusCode)
	}
	sid := ""
	for _, c := range res.Cookies() {
		if c.Name == "sid" && c.MaxAge > 0 {
			sid = c.Value
		}
	}
	return res.Header.Get("Location"), sid
}

func (x *env) ssoLogin(idp *fakeIdP, redirect string, over map[string]any) (string, string) {
	x.t.Helper()
	st := x.ssoStart(redirect)
	code := engine.RandomToken()
	idp.grant(code, st, over)
	return x.ssoCallback("code="+code+"&state="+url.QueryEscape(st.state), st.cookie)
}

func (x *env) countSQL(sql string, args ...any) int {
	x.t.Helper()
	var n int
	if err := x.e.DB.Pool.QueryRow(x.ctx, sql, args...).Scan(&n); err != nil {
		x.t.Fatal(err)
	}
	return n
}

// countSite is countSQL across every space of a site with tenancy.
func (x *env) countSite(sql string, args ...any) int {
	x.t.Helper()
	var n int
	if err := x.e.System(x.ctx, func(q db.Querier) error {
		return q.QueryRow(x.ctx, sql, args...).Scan(&n)
	}); err != nil {
		x.t.Fatal(err)
	}
	return n
}

func TestSEC05_SignInLinksByVerifiedEmail(t *testing.T) {
	x, idp := ssoEnv(t)
	loc, sid := x.ssoLogin(idp, "/app/pessoa", nil)
	if loc != "/app/pessoa" || sid == "" {
		t.Fatalf("sign-in: %q %q", loc, sid)
	}
	if u, _ := x.e.UserFromSession(x.ctx, sid); u != "ana@x.com" {
		t.Fatalf("session user: %q", u)
	}
	if n := x.countSQL(`SELECT count(*) FROM ddcore_user_identity WHERE provider='fake' AND subject='sub-ana' AND "user"='ana@x.com'`); n != 1 {
		t.Fatalf("identity rows: %d", n)
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_audit_event WHERE action='account.login_sso' AND outcome='Allowed' AND actor='ana@x.com'`); n != 1 {
		t.Fatalf("login audit: %d", n)
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_audit_event WHERE action='account.identity_link'`); n != 1 {
		t.Fatalf("link audit: %d", n)
	}

	// Linked by subject now: a new address at the provider still lands on the
	// same account, and is not linked again.
	_, sid = x.ssoLogin(idp, "", map[string]any{"email": "ana.new@elsewhere.com"})
	if u, _ := x.e.UserFromSession(x.ctx, sid); u != "ana@x.com" {
		t.Fatalf("by subject: %q", u)
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_audit_event WHERE action='account.identity_link'`); n != 1 {
		t.Fatalf("relinked: %d", n)
	}

	// Deleting the User takes the identity with it.
	x.asAdmin(func(c *engine.Ctx) error { return c.Delete("User", "ana@x.com", false, true) })
	if n := x.countSQL(`SELECT count(*) FROM ddcore_user_identity`); n != 0 {
		t.Fatalf("identity survived its user: %d", n)
	}
}

func TestSEC05_Refusals(t *testing.T) {
	x, idp := ssoEnv(t)
	cases := []struct {
		name, want string
		over       map[string]any
	}{
		{"unverified", "unverified_email", map[string]any{"email_verified": false}},
		{"verified missing", "unverified_email", map[string]any{"email_verified": nil}},
		{"no account", "no_account", map[string]any{"sub": "sub-x", "email": "nobody@x.com"}},
		{"wrong nonce", "state", map[string]any{"nonce": "other"}},
		{"wrong audience", "provider", map[string]any{"aud": "someone-else"}},
		{"wrong issuer", "provider", map[string]any{"iss": "https://evil.example"}},
		{"expired", "provider", map[string]any{"exp": time.Now().Add(-time.Hour).Unix()}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			loc, sid := x.ssoLogin(idp, "/app", c.over)
			if sid != "" || loc != "/login?sso_error="+c.want {
				t.Fatalf("got %q sid=%q", loc, sid)
			}
		})
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_user WHERE id='nobody@x.com'`); n != 0 {
		t.Fatal("a user was provisioned")
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_audit_event WHERE action='account.login_sso' AND outcome='Denied'`); n != len(cases) {
		t.Fatalf("denied audits: %d", n)
	}

	// disabled
	x.asAdmin(func(c *engine.Ctx) error { return c.SetValue("User", "ze@x.com", engine.Doc{"enabled": false}) })
	if loc, sid := x.ssoLogin(idp, "", map[string]any{"sub": "sub-ze", "email": "ze@x.com"}); sid != "" || loc != "/login?sso_error=disabled" {
		t.Fatalf("disabled: %q", loc)
	}

	t.Run("state", func(t *testing.T) {
		st := x.ssoStart("/app")
		code := engine.RandomToken()
		idp.grant(code, st, nil)
		q := "code=" + code + "&state=" + url.QueryEscape(st.state)
		// no cookie: the link alone is not enough
		if loc, sid := x.ssoCallback(q, nil); sid != "" || loc != "/login?sso_error=state" {
			t.Fatalf("without cookie: %q", loc)
		}
		// someone else's cookie
		other := x.ssoStart("/app")
		if loc, sid := x.ssoCallback(q, other.cookie); sid != "" || loc != "/login?sso_error=state" {
			t.Fatalf("foreign cookie: %q", loc)
		}
		// spent state
		st2 := x.ssoStart("/app")
		code2 := engine.RandomToken()
		idp.grant(code2, st2, nil)
		q2 := "code=" + code2 + "&state=" + url.QueryEscape(st2.state)
		if _, sid := x.ssoCallback(q2, st2.cookie); sid == "" {
			t.Fatal("first use refused")
		}
		idp.grant(code2, st2, nil)
		if loc, sid := x.ssoCallback(q2, st2.cookie); sid != "" || loc != "/login?sso_error=state" {
			t.Fatalf("replayed state: %q", loc)
		}
	})

	t.Run("provider error", func(t *testing.T) {
		st := x.ssoStart("/app")
		if loc, sid := x.ssoCallback("error=access_denied&state="+url.QueryEscape(st.state), st.cookie); sid != "" || loc != "/login?sso_error=provider" {
			t.Fatalf("cancelled: %q", loc)
		}
	})

	t.Run("unknown provider", func(t *testing.T) {
		r := x.call("GET", "/api/auth/oidc/nope/start", nil, "")
		x.expect(r, 404, "")
	})
}

// With auth.sso.<id>.provision a first sign-in creates the account instead
// of refusing it, but only for an address the provider vouches for and the
// domain list allows (#168).
func TestSEC05_ProvisionOnFirstSignIn(t *testing.T) {
	x, idp := ssoEnv(t)
	x.e.Cfg.Auth.SSO = map[string]config.SSOPolicy{"fake": {Provision: &config.SSOProvision{}}}
	newcomer := map[string]any{"sub": "sub-nova", "email": "Nova@Gmail.com", "name": "Nova Pessoa"}

	loc, sid := x.ssoLogin(idp, "/portal", newcomer)
	if loc != "/portal" || sid == "" {
		t.Fatalf("first sign-in: %q %q", loc, sid)
	}
	if u, _ := x.e.UserFromSession(x.ctx, sid); u != "nova@gmail.com" {
		t.Fatalf("session user: %q", u)
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_user WHERE id='nova@gmail.com' AND user_type='Website User' AND enabled AND full_name='Nova Pessoa'`); n != 1 {
		t.Fatalf("provisioned user rows: %d", n)
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_has_role WHERE parent='nova@gmail.com'`); n != 0 {
		t.Fatalf("a provisioned Website User got %d roles", n)
	}
	if n := x.countSQL(`SELECT count(*) FROM ddcore_user_identity WHERE provider='fake' AND subject='sub-nova' AND "user"='nova@gmail.com'`); n != 1 {
		t.Fatalf("identity rows: %d", n)
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_audit_event WHERE action='account.provision' AND target_id='nova@gmail.com'`); n != 1 {
		t.Fatalf("provision audit: %d", n)
	}

	// The second sign-in finds the account by its subject and creates nothing.
	if _, sid := x.ssoLogin(idp, "", newcomer); sid == "" {
		t.Fatal("second sign-in refused")
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_audit_event WHERE action='account.provision'`); n != 1 {
		t.Fatalf("provisioned twice: %d", n)
	}

	// An existing account is linked, never duplicated.
	if _, sid := x.ssoLogin(idp, "", nil); sid == "" {
		t.Fatal("existing account refused")
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_audit_event WHERE action='account.provision'`); n != 1 {
		t.Fatalf("an existing account was provisioned: %d", n)
	}

	// An address the provider does not vouch for creates nothing.
	if loc, sid := x.ssoLogin(idp, "", map[string]any{"sub": "sub-u", "email": "u@gmail.com", "email_verified": false}); sid != "" || loc != "/login?sso_error=unverified_email" {
		t.Fatalf("unverified: %q", loc)
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_user WHERE id='u@gmail.com'`); n != 0 {
		t.Fatal("an unverified address was provisioned")
	}

	// Without a name claim the local part stands in; roles come from the policy.
	x.e.Cfg.Auth.SSO = map[string]config.SSOPolicy{"fake": {Provision: &config.SSOProvision{UserType: "Website User", Roles: []string{"Gestor"}}}}
	if _, sid := x.ssoLogin(idp, "", map[string]any{"sub": "sub-sem", "email": "sem.nome@gmail.com"}); sid == "" {
		t.Fatal("no-name sign-in refused")
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_user WHERE id='sem.nome@gmail.com' AND full_name='sem.nome'`); n != 1 {
		t.Fatal("full name did not fall back to the local part")
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_has_role WHERE parent='sem.nome@gmail.com' AND role='Gestor'`); n != 1 {
		t.Fatal("the policy's role was not given")
	}
}

// A Website User lands where they asked when that is an app's static site,
// and in the portal for anything else: never in the desk (#168).
func TestSEC05_WebsiteUserLandsOnAppSite(t *testing.T) {
	w, _ := setupWWW(t)
	x, idp := ssoOn(t, w)
	x.e.Cfg.Auth.SSO = map[string]config.SSOPolicy{"fake": {Provision: &config.SSOProvision{}}}
	who := map[string]any{"sub": "sub-site", "email": "site@gmail.com"}
	for redirect, want := range map[string]string{
		"/r/":        "/r/",
		"/r/ABC?x=1": "/r/ABC?x=1",
		"/app/User":  "/portal",
		"/portal/x":  "/portal/x",
		"/nope/":     "/portal",
	} {
		if loc, sid := x.ssoLogin(idp, redirect, who); sid == "" || loc != want {
			t.Errorf("redirect %q: landed on %q (session %v)", redirect, loc, sid != "")
		}
	}
}

// A failed sign-in goes back to where it started when that is an app's
// static site, which shows the failure itself; the desk and the portal show
// it on /login, which keeps the destination for the retry (#171).
func TestSEC05_FailureGoesBackToWhereItStarted(t *testing.T) {
	w, _ := setupWWW(t)
	x, idp := ssoOn(t, w)
	x.e.Cfg.Auth.SSO = map[string]config.SSOPolicy{"fake": {Provision: &config.SSOProvision{}}}
	who := map[string]any{"sub": "sub-back", "email": "back@gmail.com"}
	unverified := map[string]any{"sub": "sub-back", "email": "back@gmail.com", "email_verified": false}
	for redirect, want := range map[string]string{
		"/r/entrar":      "/r/entrar?sso_error=unverified_email",
		"/r/entrar?x=1":  "/r/entrar?x=1&sso_error=unverified_email",
		"/r/#top":        "/r/?sso_error=unverified_email#top",
		"/app":           "/login?sso_error=unverified_email",
		"/app/Note":      "/login?sso_error=unverified_email&redirect=%2Fapp%2FNote",
		"/portal":        "/login?sso_error=unverified_email&redirect=%2Fportal",
		"//evil.example": "/login?sso_error=unverified_email",
	} {
		if loc, sid := x.ssoLogin(idp, redirect, unverified); sid != "" || loc != want {
			t.Errorf("redirect %q: failed to %q, want %q", redirect, loc, want)
		}
	}

	t.Run("state without the cookie", func(t *testing.T) {
		st := x.ssoStart("/r/entrar")
		code := engine.RandomToken()
		idp.grant(code, st, who)
		q := "code=" + code + "&state=" + url.QueryEscape(st.state)
		if loc, sid := x.ssoCallback(q, nil); sid != "" || loc != "/r/entrar?sso_error=state" {
			t.Fatalf("without cookie: %q", loc)
		}
		// reading where it started did not spend the state
		if loc, sid := x.ssoCallback(q, st.cookie); sid == "" || loc != "/r/entrar" {
			t.Fatalf("the browser that started it: %q (session %v)", loc, sid != "")
		}
	})

	t.Run("provider error", func(t *testing.T) {
		st := x.ssoStart("/r/entrar")
		if loc, _ := x.ssoCallback("error=access_denied&state="+url.QueryEscape(st.state), st.cookie); loc != "/r/entrar?sso_error=provider" {
			t.Fatalf("cancelled: %q", loc)
		}
	})

	t.Run("unknown state", func(t *testing.T) {
		if loc, _ := x.ssoCallback("code=x&state=nope", nil); loc != "/login?sso_error=state" {
			t.Fatalf("without errorRedirect: %q", loc)
		}
		x.e.Cfg.Auth.SSO = map[string]config.SSOPolicy{"fake": {Provision: &config.SSOProvision{}, ErrorRedirect: "/r/entrar"}}
		if loc, _ := x.ssoCallback("code=x&state=nope", nil); loc != "/r/entrar?sso_error=state" {
			t.Fatalf("with errorRedirect: %q", loc)
		}
		if loc, _ := x.ssoCallback("error=access_denied", nil); loc != "/r/entrar?sso_error=provider" {
			t.Fatalf("provider error without a state: %q", loc)
		}
	})

	t.Run("start fails", func(t *testing.T) {
		dead := httptest.NewServer(http.NotFoundHandler())
		dead.Close()
		x.e.Cfg.OIDC = append(x.e.Cfg.OIDC, config.OIDCProvider{ID: "down", Label: "Down", Issuer: dead.URL,
			ClientID: "client-1", ClientSecret: "s3cret", Scopes: []string{"openid", "email"}})
		res, err := noFollow.Get(x.ts.URL + "/api/auth/oidc/down/start?redirect=" + url.QueryEscape("/r/entrar"))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if loc := res.Header.Get("Location"); res.StatusCode != 302 || loc != "/r/entrar?sso_error=provider" {
			t.Fatalf("start: %d %q", res.StatusCode, loc)
		}
	})
}

// The domain list holds for provisioning too: outside it, nothing is created.
func TestSEC05_ProvisionRespectsAllowedDomains(t *testing.T) {
	x, idp := ssoEnv(t, "y.com")
	x.e.Cfg.Auth.SSO = map[string]config.SSOPolicy{"fake": {Provision: &config.SSOProvision{}}}
	if loc, sid := x.ssoLogin(idp, "", map[string]any{"sub": "sub-z", "email": "z@x.com"}); sid != "" || loc != "/login?sso_error=domain" {
		t.Fatalf("outside the domain: %q", loc)
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_user WHERE id='z@x.com'`); n != 0 {
		t.Fatal("provisioned outside the domain list")
	}
}

func TestSEC05_AllowedDomains(t *testing.T) {
	x, idp := ssoEnv(t, "y.com")
	if loc, sid := x.ssoLogin(idp, "", nil); sid != "" || loc != "/login?sso_error=domain" {
		t.Fatalf("outside the domain: %q", loc)
	}
}

// A provider that does not vouch for the address (Keycloak federating a
// directory) is still good for who the person is: an administrator links the
// subject to the User, and the sign-in needs nothing of the e-mail (#165).
func TestSEC05_PreLinkedIdentityNeedsNoVerifiedEmail(t *testing.T) {
	x, idp := ssoEnv(t)
	unverified := map[string]any{"sub": "kc-bia", "email": "bia@x.com", "email_verified": false}
	link := map[string]any{"user": "bia@x.com", "provider": "fake", "subject": "kc-bia"}
	data := func(r resp) map[string]any {
		t.Helper()
		x.expect(r, 200, "")
		d, _ := r.Body["data"].(map[string]any)
		return d
	}
	signsInAs := func(what string, over map[string]any, want string) {
		t.Helper()
		_, sid := x.ssoLogin(idp, "/app", over)
		if u, _ := x.e.UserFromSession(x.ctx, sid); u != want {
			t.Fatalf("%s: signed in as %q, want %q", what, u, want)
		}
	}

	// not linked: refused as before, and the event names the subject to link
	if loc, sid := x.ssoLogin(idp, "/app", unverified); sid != "" || loc != "/login?sso_error=unverified_email" {
		t.Fatalf("unlinked: %q", loc)
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_audit_event WHERE action='account.login_sso' AND outcome='Denied' AND detail->>'subject'='kc-bia'`); n != 1 {
		t.Fatalf("the refusal does not carry the subject: %d", n)
	}

	x.expect(x.callAs("ze@x.com", "core.services.users.linkIdentity", link), 403, "PermissionError")
	x.expect(x.callAs("root@x.com", "core.services.users.linkIdentity",
		map[string]any{"user": "bia@x.com", "provider": "nope", "subject": "kc-bia"}), 417, "ValidationError")
	x.expect(x.callAs("root@x.com", "core.services.users.linkIdentity",
		map[string]any{"user": "bia@x.com", "provider": "fake", "subject": " "}), 417, "ValidationError")
	if r := x.callAs("root@x.com", "core.services.users.linkIdentity",
		map[string]any{"user": "nobody@x.com", "provider": "fake", "subject": "kc-x"}); r.Status == 200 {
		t.Fatalf("linked a User that does not exist: %s", r.Raw)
	}
	// a link signs in as the account: a System Manager must not become Admin by one
	x.expect(x.callAs("root@x.com", "core.services.users.linkIdentity",
		map[string]any{"user": "Admin", "provider": "fake", "subject": "kc-root"}), 403, "PermissionError")
	if n := x.countSQL(`SELECT count(*) FROM ddcore_user_identity`); n != 0 {
		t.Fatalf("a refused link was written: %d", n)
	}

	if d := data(x.callAs("root@x.com", "core.services.users.linkIdentity", link)); d["linked"] != true || d["user"] != "bia@x.com" {
		t.Fatalf("link: %v", d)
	}
	if d := data(x.callAs("root@x.com", "core.services.users.linkIdentity", link)); d["linked"] != false {
		t.Fatalf("linking again: %v", d)
	}
	x.expect(x.callAs("root@x.com", "core.services.users.linkIdentity",
		map[string]any{"user": "ana@x.com", "provider": "fake", "subject": "kc-bia"}), 409, "DuplicateEntryError")
	if n := x.countSQL(`SELECT count(*) FROM tab_audit_event WHERE action='account.identity_link' AND target_id='bia@x.com' AND actor='root@x.com' AND detail->>'subject'='kc-bia'`); n != 1 {
		t.Fatalf("link audit: %d", n)
	}

	signsInAs("unverified address", unverified, "bia@x.com")
	signsInAs("no address at all", map[string]any{"sub": "kc-bia", "email": nil, "email_verified": nil}, "bia@x.com")
	// the address of someone else, unverified: the subject decides, not the address
	signsInAs("another account's address", map[string]any{"sub": "kc-bia", "email": "ana@x.com", "email_verified": false}, "bia@x.com")
	// and an unverified address still finds nobody on its own
	if loc, sid := x.ssoLogin(idp, "/app", map[string]any{"sub": "kc-other", "email": "ana@x.com", "email_verified": false}); sid != "" || loc != "/login?sso_error=unverified_email" {
		t.Fatalf("unlinked subject with a known address: %q", loc)
	}
	if n := x.countSQL(`SELECT count(*) FROM ddcore_user_identity WHERE provider='fake' AND subject='kc-bia' AND "user"='bia@x.com' AND last_login IS NOT NULL`); n != 1 {
		t.Fatalf("the link was not the one used: %d", n)
	}

	r := x.callAs("root@x.com", "core.services.users.listIdentities", map[string]any{"user": "bia@x.com"})
	x.expect(r, 200, "")
	if list, _ := r.Body["data"].([]any); len(list) != 1 || list[0].(map[string]any)["subject"] != "kc-bia" {
		t.Fatalf("identities: %s", r.Raw)
	}

	// a linked account that was disabled stays out
	x.asAdmin(func(c *engine.Ctx) error { return c.SetValue("User", "bia@x.com", engine.Doc{"enabled": false}) })
	if loc, sid := x.ssoLogin(idp, "/app", unverified); sid != "" || loc != "/login?sso_error=disabled" {
		t.Fatalf("disabled: %q", loc)
	}
	x.asAdmin(func(c *engine.Ctx) error { return c.SetValue("User", "bia@x.com", engine.Doc{"enabled": true}) })

	x.expect(x.callAs("ze@x.com", "core.services.users.unlinkIdentity", link), 403, "PermissionError")
	if d := data(x.callAs("root@x.com", "core.services.users.unlinkIdentity", map[string]any{"user": "bia@x.com", "provider": "fake"})); d["removed"] != float64(1) {
		t.Fatalf("unlink: %v", d)
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_audit_event WHERE action='account.identity_unlink' AND target_id='bia@x.com'`); n != 1 {
		t.Fatalf("unlink audit: %d", n)
	}
	if loc, sid := x.ssoLogin(idp, "/app", unverified); sid != "" || loc != "/login?sso_error=unverified_email" {
		t.Fatalf("after the unlink: %q", loc)
	}
}

// The allowed domains hold for a linked identity too, on the address the
// provider claims for it.
func TestSEC05_AllowedDomainsHoldForALinkedIdentity(t *testing.T) {
	x, idp := ssoEnv(t, "y.com")
	x.expect(x.callAs("root@x.com", "core.services.users.linkIdentity",
		map[string]any{"user": "bia@x.com", "provider": "fake", "subject": "kc-bia"}), 200, "")
	for name, over := range map[string]map[string]any{
		"outside": {"sub": "kc-bia", "email": "bia@x.com", "email_verified": false},
		"none":    {"sub": "kc-bia", "email": nil, "email_verified": nil},
	} {
		if loc, sid := x.ssoLogin(idp, "", over); sid != "" || loc != "/login?sso_error=domain" {
			t.Fatalf("%s: %q", name, loc)
		}
	}
	if _, sid := x.ssoLogin(idp, "", map[string]any{"sub": "kc-bia", "email": "bia@y.com", "email_verified": false}); sid == "" {
		t.Fatal("inside the domain: refused")
	}
}

func TestSEC05_OpenRedirect(t *testing.T) {
	x, idp := ssoEnv(t)
	for _, to := range []string{"//evil.com", "https://evil.com/x", "/\\evil.com", "javascript:alert(1)"} {
		if loc, sid := x.ssoLogin(idp, to, nil); sid == "" || loc != "/app" {
			t.Fatalf("%s: went to %q", to, loc)
		}
	}
}

func TestSEC05_PasswordLoginOff(t *testing.T) {
	x, _ := ssoEnv(t)
	off := false
	x.e.Cfg.Auth.PasswordLogin = &off

	r := x.call("POST", "/api/login", map[string]any{"usr": "ana@x.com", "pwd": "segredo123"}, "")
	x.expect(r, 401, "AuthenticationError")
	if _, err := x.e.Login(x.ctx, "Admin", "admin12345", engine.LoginFrom{}); err != nil {
		t.Fatalf("Admin keeps a password: %v", err)
	}

	before := x.countSQL(`SELECT count(*) FROM ddcore_auth_token`)
	x.expect(x.call("POST", "/api/auth/forgot-password", map[string]any{"usr": "ana@x.com"}, ""), 200, "")
	if n := x.countSQL(`SELECT count(*) FROM ddcore_auth_token`); n != before {
		t.Fatalf("a reset link was issued with password sign-in off")
	}

	r = x.call("GET", "/api/boot", nil, "")
	l := r.Body["data"].(map[string]any)["site"].(map[string]any)["login"].(map[string]any)
	ps := l["providers"].([]any)
	if l["password"] != false || len(ps) != 1 || ps[0].(map[string]any)["label"] != "Fake" {
		t.Fatalf("boot: %v", l)
	}
	if strings.Contains(r.Raw, "s3cret") || strings.Contains(r.Raw, "client-1") {
		t.Fatal("boot leaks provider credentials")
	}
}

// A sign-in that worked clears the address's failures, as a password sign-in
// does: an office that fumbled a few attempts must not stay near the limit.
func TestSEC05_SuccessClearsAddressThrottle(t *testing.T) {
	x, idp := ssoEnv(t)
	for range 2 {
		if loc, _ := x.ssoLogin(idp, "", map[string]any{"sub": "sub-x", "email": "nobody@x.com"}); loc != "/login?sso_error=no_account" {
			t.Fatalf("expected a refusal, got %q", loc)
		}
	}
	if n := x.countSQL(`SELECT count(*) FROM ddcore_login_attempt WHERE identity LIKE 'ssoip:%' AND NOT ok`); n != 2 {
		t.Fatalf("failures recorded against the address: %d, want 2", n)
	}

	if _, sid := x.ssoLogin(idp, "", nil); sid == "" {
		t.Fatal("the sign-in should have worked")
	}
	if n := x.countSQL(`SELECT count(*) FROM ddcore_login_attempt WHERE identity LIKE 'ssoip:%' AND NOT ok`); n != 0 {
		t.Errorf("a completed sign-in left %d failures against the address", n)
	}
}

// Our own failure is not the provider's fault: it gets a code of its own, so
// an operator reading the logs is not sent to the identity provider.
func TestSEC05_InternalFailureIsNotBlamedOnTheProvider(t *testing.T) {
	x, _ := ssoEnv(t)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/api/auth/oidc/idp/callback", nil)
	x.s.oidcFail(w, r, "idp", "/app", errors.New("the database went away"))
	if loc := w.Header().Get("Location"); loc != "/login?sso_error=server" {
		t.Errorf("Location = %q, want /login?sso_error=server", loc)
	}
}

// The provider is the site's, so a subject is one person across every tenant.
// A tenant's administrator cannot claim one: the operator links it.
func TestSEC05_InsideATenantOnlyAdminLinksAnIdentity(t *testing.T) {
	x := setupTenants(t)
	x.e.Cfg.OIDC = []config.OIDCProvider{{ID: "fake", Label: "Fake", Issuer: "https://id.example.com", ClientID: "c", ClientSecret: "s"}}
	link := map[string]any{"user": alfaUser, "provider": "fake", "subject": "kc-1"}
	x.expect(x.callAs(alfaAdmin, "core.services.users.linkIdentity", link), 403, "PermissionError")
	if n := x.countSQL(`SELECT count(*) FROM ddcore_user_identity`); n != 0 {
		t.Fatalf("a tenant's administrator linked an identity: %d", n)
	}
	if err := x.e.RunAdminFor(x.ctx, alfaUser, func(c *engine.Ctx) error {
		_, err := x.e.LinkIdentity(c, alfaUser, "fake", "kc-1")
		return err
	}); err != nil {
		t.Fatalf("the operator's link: %v", err)
	}
	// the other tenant is told nothing about whose it is
	err := x.e.RunAdminFor(x.ctx, betaUser, func(c *engine.Ctx) error {
		_, err := x.e.LinkIdentity(c, betaUser, "fake", "kc-1")
		return err
	})
	if err == nil || strings.Contains(err.Error(), alfaUser) {
		t.Fatalf("a subject linked twice, or the other tenant's account named: %v", err)
	}
	// its own administrator may still see and remove the links of its accounts
	x.expect(x.callAs(alfaAdmin, "core.services.users.listIdentities", map[string]any{"user": alfaUser}), 200, "")
	r := x.callAs(alfaAdmin, "core.services.users.unlinkIdentity", map[string]any{"user": alfaUser, "provider": "fake"})
	x.expect(r, 200, "")
	if d, _ := r.Body["data"].(map[string]any); d["removed"] != float64(1) {
		t.Fatalf("unlink: %s", r.Raw)
	}
}

// A sub is one person across every tenant (#167): the sign-in finds the
// person, lands where they last worked, and the link stays one.
func TestSEC05_OneIdentityManyTenants(t *testing.T) {
	x := setupMembers(t)
	idp := newFakeIdP(t)
	x.e.Cfg.SiteURL = x.ts.URL
	x.e.Cfg.OIDC = []config.OIDCProvider{{ID: "fake", Label: "Fake", Issuer: idp.srv.URL,
		ClientID: "client-1", ClientSecret: "s3cret", Scopes: []string{"openid", "email"}}}
	claims := map[string]any{"email": alfaUser, "sub": "kc-ana"}
	_, sid := x.ssoLogin(idp, "/app", claims)
	if sid == "" {
		t.Fatal("single sign-on did not sign in a person of two tenants")
	}
	if tb := x.tenantBoot("sid:" + sid); tb["id"] != "alfa" || tenantIDs(tb) != "alfa,beta" {
		t.Fatalf("after single sign-on the boot says %v", tb)
	}
	x.expect(x.call("POST", "/api/tenant/enter", map[string]any{"tenant": "beta"}, "sid:"+sid), 200, "")
	_, again := x.ssoLogin(idp, "/app", claims)
	if tb := x.tenantBoot("sid:" + again); tb["id"] != "beta" {
		t.Fatalf("the next single sign-on lands in %v", tb["id"])
	}
	if n := x.countSQL(`SELECT count(*) FROM ddcore_user_identity WHERE "user" = $1`, alfaUser); n != 1 {
		t.Fatalf("%d identities for one person", n)
	}
	// her link is how she signs in to beta too: not alfa's to remove
	r := x.callAs(alfaAdmin, "core.services.users.unlinkIdentity", map[string]any{"user": alfaUser, "provider": "fake"})
	x.expect(r, 403, "PermissionError")
	if n := x.countSQL(`SELECT count(*) FROM ddcore_user_identity WHERE "user" = $1`, alfaUser); n != 1 {
		t.Fatal("alfa's administrator unlinked a person of beta")
	}
}

// On a site with tenancy a first sign-in creates the person in the platform
// space (#179): a sign-in carries no tenant, and tenants add their own rows
// for the person later. A person who exists in any space is not provisioned.
func TestSEC05_ProvisionInPlatformSpace(t *testing.T) {
	x, idp := ssoOn(t, setupTenants(t))
	x.e.Cfg.Auth.SSO = map[string]config.SSOPolicy{"fake": {Provision: &config.SSOProvision{
		Space: config.SpacePlatform, Roles: []string{"Gestor"}}}}
	buyer := map[string]any{"sub": "sub-comprador", "email": "comprador@gmail.com", "name": "Comprador"}

	_, sid := x.ssoLogin(idp, "/portal", buyer)
	if sid == "" {
		t.Fatal("first sign-in refused")
	}
	if n := x.countSite(`SELECT count(*) FROM tab_user WHERE id='comprador@gmail.com'`); n != 1 {
		t.Fatalf("rows for the new person: %d", n)
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_user WHERE id='comprador@gmail.com' AND tenant='' AND user_type='Website User'`); n != 1 {
		t.Fatal("the new person is not a Website User of the platform space")
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_has_role WHERE parent='comprador@gmail.com' AND role='Gestor' AND tenant=''`); n != 1 {
		t.Fatal("the policy's role was not given in the platform space")
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_audit_event WHERE action='account.provision' AND target_id='comprador@gmail.com' AND tenant=''`); n != 1 {
		t.Fatalf("provision audit in the platform space: %d", n)
	}
	if sp := x.e.SessionTenant(x.ctx, sid); !sp.Set || sp.Tenant != "" {
		t.Fatalf("the session works in %+v, not the platform space", sp)
	}
	if ok, _ := x.e.CanEnterTenants(x.ctx, "comprador@gmail.com"); ok {
		t.Fatal("a provisioned person became an operator")
	}

	// the next sign-in finds the person and creates nothing
	if _, sid := x.ssoLogin(idp, "", buyer); sid == "" {
		t.Fatal("second sign-in refused")
	}
	// a person who works only in a tenant is not given a platform row
	if _, sid := x.ssoLogin(idp, "", map[string]any{"sub": "sub-ana-alfa", "email": alfaUser}); sid == "" {
		t.Fatal("a tenant's person was refused")
	} else if sp := x.e.SessionTenant(x.ctx, sid); sp.Tenant != "alfa" {
		t.Fatalf("a tenant's person landed in %q", sp.Tenant)
	}
	if n := x.countSQL(`SELECT count(*) FROM tab_audit_event WHERE action='account.provision'`); n != 1 {
		t.Fatalf("provisioned %d times", n)
	}
	if n := x.countSite(`SELECT count(*) FROM tab_user WHERE id=$1`, alfaUser); n != 1 {
		t.Fatalf("rows for alfa's person: %d", n)
	}

	// a tenant adding the buyer later joins the same person
	if err := x.e.Run(engine.WithTenant(x.ctx, "alfa"), "Admin", func(c *engine.Ctx) error {
		d, _ := c.NewDoc("User", engine.Doc{"email": "comprador@gmail.com", "full_name": "Comprador"})
		_, err := c.Insert(d, engine.SaveOpts{})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n := x.countSite(`SELECT count(DISTINCT tenant) FROM tab_user WHERE id='comprador@gmail.com'`); n != 2 {
		t.Fatalf("the person is in %d spaces", n)
	}
}

// A tenant's administrator may edit the address of a person who works only
// there, and the row keeps it when the person comes to work elsewhere too
// (#167). A first sign-in must not link through that address: whoever owns
// it at the provider would sign in as the person in every tenant (#182).
// The person's id, and their platform row's address, still link.
func TestSEC05_TenantWrittenAddressDoesNotLink(t *testing.T) {
	x, idp := ssoOn(t, setupTenants(t))
	if err := x.e.Run(engine.WithTenant(x.ctx, "alfa"), "Admin", func(c *engine.Ctx) error {
		doc, err := c.GetDocIgnoringPerms("User", alfaUser)
		if err != nil {
			return err
		}
		doc["email"] = "owner@evil.test"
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
	evil := map[string]any{"sub": "sub-evil", "email": "owner@evil.test"}
	refused := func(what string) {
		t.Helper()
		if loc, sid := x.ssoLogin(idp, "", evil); sid != "" || loc != "/login?sso_error=no_account" {
			t.Fatalf("%s: %q %q", what, loc, sid)
		}
		if n := x.countSite(`SELECT count(*) FROM ddcore_user_identity WHERE subject = 'sub-evil'`); n != 0 {
			t.Fatalf("%s: the address a tenant wrote linked an identity", what)
		}
	}
	refused("without provisioning")
	x.e.Cfg.Auth.SSO = map[string]config.SSOPolicy{"fake": {Provision: &config.SSOProvision{Space: config.SpacePlatform}}}
	refused("with provisioning")
	if n := x.countSite(`SELECT count(*) FROM tab_user WHERE id = $1`, alfaUser); n != 2 {
		t.Fatalf("the person has %d rows; provisioning touched them", n)
	}
	if n := x.countSite(`SELECT count(*) FROM tab_user WHERE lower(id) = 'owner@evil.test'`); n != 0 {
		t.Fatal("an account was created for the address a tenant wrote")
	}

	// the person's own address still links
	if _, sid := x.ssoLogin(idp, "", map[string]any{"sub": "sub-ana", "email": alfaUser}); sid == "" {
		t.Fatal("the person's id did not link")
	} else if u, _ := x.e.UserFromSession(x.ctx, sid); u != alfaUser {
		t.Fatalf("signed in as %q", u)
	}
	// so does an address changed on the platform row, which only the
	// operator or the person writes
	if _, err := x.e.DB.Pool.Exec(x.ctx, `UPDATE tab_user SET email = 'ana.nova@x.com' WHERE id = 'ana@x.com' AND tenant = ''`); err != nil {
		t.Fatal(err)
	}
	if _, sid := x.ssoLogin(idp, "", map[string]any{"sub": "sub-ana-x", "email": "ana.nova@x.com"}); sid == "" {
		t.Fatal("the platform row's address did not link")
	} else if u, _ := x.e.UserFromSession(x.ctx, sid); u != "ana@x.com" {
		t.Fatalf("signed in as %q", u)
	}
}
