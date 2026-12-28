package engine

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/jrvidotti/ddcore/internal/cerr"
	"github.com/jrvidotti/ddcore/internal/config"
	"github.com/jrvidotti/ddcore/internal/db"
	"github.com/jrvidotti/ddcore/internal/meta"
)

// Single sign-on through OpenID Connect.
//
// The flow is the authorization code flow with PKCE, and every provider —
// Google, a self-hosted PocketID — goes through the same code: they differ only
// in their issuer. The provider proves who the person is; it never decides
// that they may use this site. A User must already exist — with the verified
// address, or linked to the provider's subject by an administrator
// (identity.go) — so an account at the provider is not an account here.

// OIDCStateTTL is how long a person has between leaving for the provider and
// coming back.
const OIDCStateTTL = 10 * time.Minute

// Reasons a sign-in through a provider is refused. They are short codes rather
// than messages because the browser is redirected with them in the query
// string, and the desk turns each into a translated sentence.
const (
	OIDCErrState      = "state"
	OIDCErrProvider   = "provider"
	OIDCErrUnverified = "unverified_email"
	OIDCErrNoAccount  = "no_account"
	OIDCErrDisabled   = "disabled"
	OIDCErrDomain     = "domain"
	OIDCErrThrottled  = "throttled"
	// Ours, not the provider's: a database that went away, a bug. The desk
	// shows the same general sentence, but the log and the audit detail no
	// longer send an operator to look at the identity provider.
	OIDCErrServer = "server"
)

// OIDCError is a refused sign-in. Code is safe to show; Err is for the log.
type OIDCError struct {
	Code string
	Err  error
}

func (e *OIDCError) Error() string {
	if e.Err != nil {
		return "oidc " + e.Code + ": " + e.Err.Error()
	}
	return "oidc " + e.Code
}

func (e *OIDCError) Unwrap() error { return e.Err }

func oidcErr(code string, err error) *OIDCError { return &OIDCError{Code: code, Err: err} }

type oidcClient struct {
	key      string
	cfg      config.OIDCProvider
	provider *oidc.Provider
	verifier *oidc.IDTokenVerifier
	oauth    oauth2.Config
}

// oidcHTTP bounds every call to a provider. Discovery, keys and the code
// exchange all sit on a request a person is waiting for.
var oidcHTTP = &http.Client{Timeout: 10 * time.Second}

func oidcCtx(ctx context.Context) context.Context {
	return oidc.ClientContext(ctx, oidcHTTP)
}

// OIDCProvider returns the configured provider with this id.
func (e *Engine) OIDCProvider(id string) (config.OIDCProvider, bool) {
	for _, p := range e.Cfg.OIDC {
		if p.ID == id {
			return p, true
		}
	}
	return config.OIDCProvider{}, false
}

// OIDCCallbackURL is the redirect URI to register at the provider.
func (e *Engine) OIDCCallbackURL(id string) string {
	return strings.TrimSuffix(e.Cfg.SiteURL, "/") + "/api/auth/oidc/" + url.PathEscape(id) + "/callback"
}

// oidcClientFor discovers a provider once and keeps it. A failed discovery is
// not kept, so a provider that was down at boot is tried again on the next
// sign-in rather than staying broken until a restart.
func (e *Engine) oidcClientFor(ctx context.Context, id string) (*oidcClient, error) {
	p, ok := e.OIDCProvider(id)
	if !ok {
		return nil, oidcErr(OIDCErrProvider, errors.New("unknown provider "+id))
	}
	key := p.Issuer + "\x00" + p.ClientID + "\x00" + p.ClientSecret + "\x00" + strings.Join(p.Scopes, " ") + "\x00" + e.Cfg.SiteURL
	e.oidcMu.Lock()
	cl := e.oidc[id]
	e.oidcMu.Unlock()
	if cl != nil && cl.key == key {
		return cl, nil
	}
	prov, err := oidc.NewProvider(oidcCtx(ctx), p.Issuer)
	if err != nil {
		return nil, oidcErr(OIDCErrProvider, err)
	}
	cl = &oidcClient{
		key: key, cfg: p, provider: prov,
		verifier: prov.Verifier(&oidc.Config{ClientID: p.ClientID}),
		oauth: oauth2.Config{
			ClientID: p.ClientID, ClientSecret: p.ClientSecret,
			Endpoint: prov.Endpoint(), RedirectURL: e.OIDCCallbackURL(id), Scopes: p.Scopes,
		},
	}
	e.oidcMu.Lock()
	if e.oidc == nil {
		e.oidc = map[string]*oidcClient{}
	}
	e.oidc[id] = cl
	e.oidcMu.Unlock()
	return cl, nil
}

// OIDCDiscover checks that a provider answers, for `ddcore doctor`.
func (e *Engine) OIDCDiscover(ctx context.Context, id string) error {
	_, err := e.oidcClientFor(ctx, id)
	return err
}

// SafeRedirect keeps a post-sign-in destination on this site. Only a path is
// accepted: "//host" and "/\host" are addresses on another site to a browser,
// and a sign-in that ends somewhere else is a phishing page's best friend.
func SafeRedirect(to string) string {
	if !isSitePath(to) {
		return "/app"
	}
	return to
}

// isSitePath reports whether a browser given to stays on this site: an
// absolute path, and not one of the spellings it reads as another host.
func isSitePath(to string) bool {
	if !strings.HasPrefix(to, "/") || strings.HasPrefix(to, "//") || strings.HasPrefix(to, "/\\") ||
		strings.ContainsAny(to, "\r\n\t") {
		return false
	}
	u, err := url.Parse(to)
	return err == nil && u.Scheme == "" && u.Host == ""
}

// OIDCPendingRedirect is where the sign-in with this state started, or "" when
// no such sign-in is on record. It reads the state without spending it: a
// failure answered before the state is checked (no cookie, the provider's own
// error, the address throttle) must not cancel a sign-in someone else can
// still finish, and the redirect is a path on this site, checked when it was
// stored, so it tells the caller nothing worth guarding (#171).
func (e *Engine) OIDCPendingRedirect(ctx context.Context, id, state string) string {
	if state == "" {
		return ""
	}
	rows, err := db.Select(ctx, e.DB.Pool, `SELECT redirect FROM ddcore_oidc_state WHERE state_hash = $1 AND provider = $2`,
		hashToken(state), id)
	if err != nil || len(rows) == 0 {
		return ""
	}
	return SafeRedirect(db.Str(rows[0]["redirect"]))
}

// OIDCStart begins a sign-in: it records a state, a nonce and a PKCE verifier
// and returns the provider's address to send the browser to, with the state
// the caller must also bind to the browser.
func (e *Engine) OIDCStart(ctx context.Context, id, redirect, ip string) (authURL, state string, err error) {
	cl, err := e.oidcClientFor(ctx, id)
	if err != nil {
		return "", "", err
	}
	state, nonce, verifier := RandomToken(), RandomToken(), oauth2.GenerateVerifier()
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO ddcore_oidc_state (state_hash, provider, nonce, verifier, redirect, ip, expires)
		VALUES ($1, $2, $3, $4, $5, $6, now() + $7::interval)`,
		hashToken(state), id, nonce, verifier, SafeRedirect(redirect), ip, intervalOf(OIDCStateTTL)); err != nil {
		return "", "", err
	}
	return cl.oauth.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), state, nil
}

// OIDCCallback finishes a sign-in and returns the new session and where to
// send the browser. cookieState is the state the browser carried in its own
// cookie: the one in the query string alone proves nothing, since anyone can
// hand a victim a link carrying the attacker's state and code. On a failure
// redirect is where the sign-in started, or "" while that is not known yet
// (#171).
func (e *Engine) OIDCCallback(ctx context.Context, id, code, state, cookieState string, from LoginFrom) (sid, redirect string, err error) {
	ipKey := throttleKey("ssoip", from.IP)
	p := e.Cfg.Auth
	if from.IP != "" {
		if err := e.CheckThrottle(ctx, ipKey, p.MaxLoginAttempts*5, p.LockoutWindow()); err != nil {
			return "", redirect, oidcErr(OIDCErrThrottled, err)
		}
	}
	var user, email, subject string
	var landed *string
	var groups []string
	var hasGroups bool
	defer func() {
		if from.IP != "" {
			e.RecordAttempt(ctx, ipKey, from.IP, err == nil)
		}
		detail := map[string]any{"provider": id}
		if email != "" {
			detail["email"] = email
		}
		if subject != "" {
			// what an administrator links by hand when the provider does not
			// vouch for the address
			detail["subject"] = subject
		}
		if hasGroups {
			detail["groups"] = groups
		}
		outcome := "Allowed"
		var oe *OIDCError
		if errors.As(err, &oe) {
			outcome = "Denied"
			detail["reason"] = oe.Code
			if oe.Code == OIDCErrThrottled {
				return
			}
		} else if err != nil {
			outcome = "Denied"
			detail["reason"] = "error"
		}
		actor := user
		if actor == "" {
			actor = "Guest"
		}
		// in the space the account signed in to, where its administrators
		// read it; a refusal, where the person is if they are in one space
		tenant := landed
		if tenant == nil && user != "" {
			if ms, err := e.Memberships(ctx, user); err == nil {
				if t, err := soleSpace(ms, user); err == nil {
					tenant = &t
				}
			}
		}
		if tenant == nil {
			tenant = new(string)
		}
		if aerr := e.InSpace(ctx, *tenant, func(q db.Querier) error {
			return e.RecordAuditOn(ctx, q, actor, "account.login_sso", outcome, "User", user, from.IP, "", detail)
		}); aerr != nil {
			e.Log.Warn("could not record a sign-in", "err", aerr)
		}
		if err != nil {
			e.Log.Info("single sign-on refused", "provider", id, "err", err)
		}
	}()

	if state == "" || cookieState == "" || subtle.ConstantTimeCompare([]byte(state), []byte(cookieState)) != 1 {
		return "", redirect, oidcErr(OIDCErrState, errors.New("state does not match the browser's"))
	}
	// Spent before anything else can fail, so a state is good for one try.
	rows, err := db.Select(ctx, e.DB.Pool, `DELETE FROM ddcore_oidc_state WHERE state_hash = $1
		RETURNING provider, nonce, verifier, redirect, expires > now() AS live`, hashToken(state))
	if err != nil {
		return "", redirect, err
	}
	if len(rows) > 0 {
		// a path on this site, checked when it was stored: an expired
		// sign-in may still be sent back to the page that started it
		redirect = SafeRedirect(db.Str(rows[0]["redirect"]))
	}
	if len(rows) == 0 || rows[0]["live"] != true || db.Str(rows[0]["provider"]) != id {
		return "", redirect, oidcErr(OIDCErrState, errors.New("unknown, expired or foreign state"))
	}
	cl, err := e.oidcClientFor(ctx, id)
	if err != nil {
		return "", redirect, err
	}
	octx := oidcCtx(ctx)
	tok, err := cl.oauth.Exchange(octx, code, oauth2.VerifierOption(db.Str(rows[0]["verifier"])))
	if err != nil {
		return "", redirect, oidcErr(OIDCErrProvider, err)
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return "", redirect, oidcErr(OIDCErrProvider, errors.New("no id_token in the token response"))
	}
	idt, err := cl.verifier.Verify(octx, raw)
	if err != nil {
		return "", redirect, oidcErr(OIDCErrProvider, err)
	}
	if subtle.ConstantTimeCompare([]byte(idt.Nonce), []byte(db.Str(rows[0]["nonce"]))) != 1 {
		return "", redirect, oidcErr(OIDCErrState, errors.New("nonce mismatch"))
	}
	subject = idt.Subject
	var claims struct {
		Email         string `json:"email"`
		EmailVerified any    `json:"email_verified"`
		Name          string `json:"name"`
	}
	if err := idt.Claims(&claims); err != nil {
		return "", redirect, oidcErr(OIDCErrProvider, err)
	}
	pol := e.Cfg.Auth.SSO[id]
	if len(pol.GroupRoles) > 0 {
		var all map[string]any
		if err := idt.Claims(&all); err != nil {
			return "", redirect, oidcErr(OIDCErrProvider, err)
		}
		groups, hasGroups = claimStrings(all[pol.Claim()])
	}
	email = strings.ToLower(strings.TrimSpace(claims.Email))
	// Some providers send the flag as the string "true". Anything else —
	// missing included — is unverified: an address the provider has not
	// checked is one anybody could have typed. Such an address never finds an
	// account; a subject an administrator linked beforehand still does.
	verified := claims.EmailVerified == true || claims.EmailVerified == "true"
	emailOK := email != "" && verified
	domainOK := func() bool {
		if len(cl.cfg.AllowedDomains) == 0 {
			return true
		}
		_, domain, _ := strings.Cut(email, "@")
		return slices.Contains(cl.cfg.AllowedDomains, domain)
	}
	if emailOK && !domainOK() {
		return "", redirect, oidcErr(OIDCErrDomain, nil)
	}

	// Nobody is signed in yet, so the person is looked for across the site
	// first; the rest — linking the identity, mapping groups to roles, opening
	// the session — is then done in the space they land in (#167). A person
	// is one id in every space, so the identity names them once.
	account, err := e.identityAccount(ctx, id, idt.Subject, email, emailOK)
	if err != nil {
		return "", redirect, err
	}
	space := ""
	if account != "" {
		if space, err = e.LandingSpace(ctx, account); err != nil {
			user = account
			if cerr.From(err).Status == 401 {
				return "", redirect, oidcErr(OIDCErrDisabled, nil)
			}
			return "", redirect, err
		}
	}
	landed = &space
	home, err := e.signInSpace(ctx, account, space)
	if err != nil {
		return "", redirect, err
	}
	err = e.Run(WithTenant(ctx, home), "Admin", func(c *Ctx) error {
		var linked bool
		user, linked, err = e.resolveIdentity(c, id, idt.Subject, account, emailOK)
		var oe *OIDCError
		if err != nil && pol.Provision != nil && emailOK && account == "" && errors.As(err, &oe) && oe.Code == OIDCErrNoAccount {
			// Nobody has this address and the site said a sign-in may create
			// the account (#168). The address is verified and passed the
			// domain list above; the identity is linked below as for anyone.
			user, err = e.provisionUser(c, map[string]any{"provider": id, "subject": idt.Subject}, email, claims.Name, *pol.Provision)
			if errors.Is(err, errPersonExists) {
				err = oidcErr(OIDCErrNoAccount, err)
			}
			linked = false
		}
		if err != nil {
			return err
		}
		// The list holds on every sign-in. With a verified address it was
		// checked above; a linked identity whose address is not vouched for
		// is held to it here, on what the provider claims.
		if !emailOK && !domainOK() {
			return oidcErr(OIDCErrDomain, nil)
		}
		if !linked {
			if err := e.recordIdentityLink(c, id, idt.Subject, user, email, from.IP, nil); err != nil {
				return err
			}
		} else if _, err := c.Tx.Exec(ctx, `UPDATE ddcore_user_identity
			SET last_login = now(), email = CASE WHEN $3 = '' THEN email ELSE $3 END
			WHERE provider = $1 AND subject = $2`, id, idt.Subject, email); err != nil {
			return err
		}
		shared, err := c.sharedPerson(user)
		if err != nil {
			return err
		}
		if len(pol.GroupRoles) > 0 && shared {
			// A person in several tenants: whose roles would the groups be?
			// Mapping them into every row would let one tenant's
			// administrator, through the groups, make the person anything in
			// another. Their roles are each tenant's to give (#167).
			e.Log.Warn("single sign-on: groups not mapped to roles for a person in more than one space", "provider", id, "user", user)
		} else if len(pol.GroupRoles) > 0 {
			if !hasGroups && !pol.MissingGroupsAreNone() {
				// A missing claim is not "in no group": the provider may just
				// not have been asked. Taking every mapped role away on that
				// guess would lock people out of their work — unless the site
				// said this provider leaves an empty claim out (missingGroups).
				e.Log.Warn("single sign-on: no groups claim, mapped roles left as they were", "provider", id, "claim", pol.Claim(), "user", user)
			} else if err := e.applyGroupRoles(c, pol, user, groups); err != nil {
				return err
			}
		}
		sid, err = e.createSession(c, user, space, SignInSSO(id), from, false)
		return err
	})
	if err != nil {
		return "", redirect, err
	}
	e.ClearAttempts(ctx, throttleKey("login", user))
	if from.IP != "" {
		// As a password sign-in does: the address is a shared one, so its
		// failures must not outlive a sign-in that plainly worked.
		e.ClearAttempts(ctx, ipKey)
	}
	return sid, redirect, nil
}

// identityAccount is the person a provider's subject is, looked for across
// the site before anyone is signed in: the User the identity was linked to,
// or else, when the provider vouches for the address (emailOK), the one it
// links to under linkableAddressSQL. "" when there is nobody.
func (e *Engine) identityAccount(ctx context.Context, provider, subject, email string, emailOK bool) (string, error) {
	var account string
	tenancy, err := e.tenancy(ctx)
	if err != nil {
		return "", err
	}
	err = e.System(ctx, func(q db.Querier) error {
		return q.QueryRow(ctx, `SELECT coalesce(
			(SELECT i."user" FROM ddcore_user_identity i WHERE i.provider = $1 AND i.subject = $2
			   AND EXISTS (SELECT 1 FROM tab_user u WHERE u.id = i."user")),
			(SELECT id FROM tab_user WHERE $4 AND `+linkableAddressSQL("$3", tenancy)+` ORDER BY (lower(email) = $3) DESC LIMIT 1),
			'')`, provider, subject, email, emailOK).Scan(&account)
	})
	return account, err
}

// recordIdentityLink records that the provider's subject signs in as user, and
// audits it as account.identity_link with extra in its detail.
func (e *Engine) recordIdentityLink(c *Ctx, provider, subject, user, email, ip string, extra map[string]any) error {
	if _, err := c.Tx.Exec(c.Ctx, `INSERT INTO ddcore_user_identity (provider, subject, "user", email, last_login)
		VALUES ($1, $2, $3, $4, now())`, provider, subject, user, email); err != nil {
		return err
	}
	detail := map[string]any{"provider": provider, "email": email, "subject": subject}
	for k, v := range extra {
		detail[k] = v
	}
	return e.RecordAuditOn(c.Ctx, c.Tx, user, "account.identity_link", "Allowed", "User", user, ip, "", detail)
}

// linkableAddressSQL is the condition, over tab_user, under which a verified
// address arg finds an account to link a first sign-in to: the User whose
// e-mail it is, or failing that whose id. On a site with tenancy the e-mail
// counts only on the platform space's row (#182): a tenant's administrator
// may edit the e-mail of a person who works only in that tenant, and the row
// keeps it when the person comes to work elsewhere too (#167). Linking
// through it would hand whoever owns that address at the provider the
// person's sign-in in every tenant — the way a password a tenant chose would,
// which is why that password is dropped. The id is the address the person
// was created with, and the platform row only the operator or the person
// writes.
func linkableAddressSQL(arg string, tenancy bool) string {
	if !tenancy {
		return "(lower(email) = " + arg + " OR lower(id) = " + arg + ")"
	}
	return "(lower(id) = " + arg + " OR (lower(email) = " + arg + " AND " + meta.TenantColumn + " = ''))"
}

// resolveIdentity finds the User a provider's subject signs in as: the one it
// was linked to before — by a sign-in or by an administrator — or else
// account, the person the site-wide lookup found by the verified address
// (linkableAddressSQL). emailOK says the address is present and the provider
// vouches for it; without that only a link finds an account.
func (e *Engine) resolveIdentity(c *Ctx, provider, subject, account string, emailOK bool) (user string, linked bool, err error) {
	rows, err := db.Select(c.Ctx, c.Tx, `SELECT u.id, u.enabled FROM ddcore_user_identity i
		JOIN tab_user u ON u.id = i."user" WHERE i.provider = $1 AND i.subject = $2`, provider, subject)
	if err != nil {
		return "", false, err
	}
	linked = len(rows) > 0
	if !linked {
		if !emailOK {
			return "", false, oidcErr(OIDCErrUnverified, nil)
		}
		// The address was matched once, across the site, under the rule of
		// linkableAddressSQL; here only the person's row in this space is
		// read, never the address again.
		rows, err = db.Select(c.Ctx, c.Tx, `SELECT id, enabled FROM tab_user WHERE id = $1`, account)
		if err != nil {
			return "", false, err
		}
		// The identity row may point at a User that was deleted; it is
		// replaced below rather than trusted.
		if _, err := c.Tx.Exec(c.Ctx, `DELETE FROM ddcore_user_identity WHERE provider = $1 AND subject = $2`, provider, subject); err != nil {
			return "", false, err
		}
	}
	if len(rows) == 0 {
		return "", false, oidcErr(OIDCErrNoAccount, nil)
	}
	name := db.Str(rows[0]["id"])
	if name == "Guest" {
		return "", false, oidcErr(OIDCErrNoAccount, nil)
	}
	if en, ok := rows[0]["enabled"].(bool); ok && !en {
		return name, linked, oidcErr(OIDCErrDisabled, nil)
	}
	return name, linked, nil
}

// errPersonExists is provisionUser's refusal of an address that turned out
// to be an existing person's: a tenant added them since the site was
// searched, or the address is held by a tenant's row the search does not
// link through (linkableAddressSQL). Nobody is created and nobody signed in.
var errPersonExists = errors.New("the address belongs to a person elsewhere on the site; not provisioned")

// provisionUser creates the User a first sign-in found no account for
// (#168): enabled, with no password, of the policy's type and roles. The
// caller has checked that the address is the person's — a provider vouched
// for it, or a code mailed to it came back — and that nobody on the site has
// it. via says how they signed in, for the account.provision record.
//
// On a site with tenancy the row is the platform space's (#179): a sign-in
// carries no tenant, and tenants add their own rows for the person later.
func (e *Engine) provisionUser(c *Ctx, via map[string]any, email, name string, pv config.SSOProvision) (string, error) {
	if c.Tenancy() && c.Tenant != "" {
		return "", fmt.Errorf("a sign-in creates an account in the platform space, not in tenant %q", c.Tenant)
	}
	fullName := strings.TrimSpace(name)
	if fullName == "" {
		fullName, _, _ = strings.Cut(email, "@")
	}
	if r := []rune(fullName); len(r) > 140 {
		fullName = string(r[:140])
	}
	roles := []any{}
	for _, r := range pv.Roles {
		if r = strings.TrimSpace(r); r != "" {
			roles = append(roles, map[string]any{"role": r})
		}
	}
	doc, err := c.NewDoc("User", Doc{"email": email, "full_name": fullName, "enabled": true, "user_type": pv.Type(), "roles": roles})
	if err != nil {
		return "", err
	}
	saved, err := c.Insert(doc, SaveOpts{IgnorePermissions: true})
	if err != nil {
		return "", err
	}
	user := saved.ID()
	// The site was searched for the address before this transaction began.
	// A tenant that added the same person since would have had this row
	// join them (#167), handing an existing person the policy's roles here:
	// an existing person is never provisioned. Rolled back; their next
	// sign-in finds them.
	ms, err := c.memberships(user)
	if err != nil {
		return "", err
	}
	if elsewhere(ms, c.Tenant) {
		return "", fmt.Errorf("%s: %w", email, errPersonExists)
	}
	detail := map[string]any{"userType": pv.Type(), "roles": pv.Roles}
	for k, v := range via {
		detail[k] = v
	}
	if err := c.Audit("account.provision", "User", user, detail); err != nil {
		return "", err
	}
	return user, nil
}

// claimStrings reads a claim that should be a list of strings. ok is false
// when the claim is absent; a single string counts as a list of one.
func claimStrings(v any) (out []string, ok bool) {
	switch t := v.(type) {
	case nil:
		return nil, false
	case string:
		return []string{t}, true
	case []any:
		for _, x := range t {
			if s, isStr := x.(string); isStr && s != "" {
				out = append(out, s)
			}
		}
		return out, true
	}
	return nil, true
}

// applyGroupRoles sets the User's mapped roles from the provider's groups and
// leaves every other role alone. It saves through the User document so the
// controller audits each role.assign and role.revoke and drops the roles
// cache, and it flags the save so it is not pushed back to the provider.
// Admin is never touched: the account that fixes a bad mapping must not be
// the one it breaks.
func (e *Engine) applyGroupRoles(c *Ctx, pol config.SSOPolicy, user string, groups []string) error {
	if user == "Admin" {
		return nil
	}
	want := pol.RolesFor(groups)
	if len(want) > 0 {
		names := make([]string, 0, len(want))
		for r := range want {
			names = append(names, r)
		}
		rows, err := db.Select(c.Ctx, c.Q(), `SELECT id FROM tab_role WHERE id = ANY($1)`, names)
		if err != nil {
			return err
		}
		exists := map[string]bool{}
		for _, r := range rows {
			exists[db.Str(r["id"])] = true
		}
		for _, r := range names {
			if !exists[r] {
				e.Log.Warn("single sign-on: a group maps to a role that does not exist", "role", r, "user", user)
				delete(want, r)
			}
		}
	}
	managed := pol.ManagedRoles()
	doc, err := c.GetDocIgnoringPerms("User", user)
	if err != nil {
		return err
	}
	list, _ := doc["roles"].([]any)
	var kept []any
	have := map[string]bool{}
	changed := false
	for _, row := range list {
		r := ""
		switch m := row.(type) {
		case map[string]any:
			r = db.Str(m["role"])
		case Doc:
			r = db.Str(m["role"])
		}
		if managed[r] && !want[r] {
			changed = true
			continue
		}
		have[r] = true
		kept = append(kept, row)
	}
	add := make([]string, 0)
	for r := range want {
		if !have[r] {
			add = append(add, r)
		}
	}
	sort.Strings(add)
	for _, r := range add {
		kept = append(kept, map[string]any{"role": r})
		changed = true
	}
	if !changed {
		return nil
	}
	if kept == nil {
		kept = []any{}
	}
	doc["roles"] = kept
	prev := c.Flags[idpSyncingFlag]
	if c.Flags == nil {
		c.Flags = map[string]any{}
	}
	c.Flags[idpSyncingFlag] = true
	defer func() { c.Flags[idpSyncingFlag] = prev }()
	_, err = c.Save(doc, SaveOpts{IgnorePermissions: true})
	return err
}
