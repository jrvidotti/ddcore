package engine

import (
	"context"
	"crypto/rand"
	"errors"
	"math/big"
	"strings"
	"time"

	"github.com/jrvidotti/ddcore/internal/cerr"
	"github.com/jrvidotti/ddcore/internal/config"
	"github.com/jrvidotti/ddcore/internal/db"
)

// Sign-in with a one-time code sent by e-mail (#180).
//
// The visitor types an address, receives a short code there and types it
// back; they are then signed in as the person, the way a password or single
// sign-on signs them in: in the space they last worked in, free to move
// between their own tenants. The framework owns everything that makes that
// safe — the code's storage, its single use, the throttle and the audit.
//
// A code is short on purpose, so it cannot resist a guess on its own. What
// does: one live code per address, a few minutes of life, config.EmailCodeTries
// wrong tries before it is burnt, the sign-in throttle (shared with
// passwords, per address and per client address) in front of every try, and
// a table no tenant code can read. Its hash is salted per row, but a dump of
// the table would still give up a live code to a million hashes: the table is
// the site's (siteOnlyTables) for that reason.

// emailCodeErr is the one answer to a code that does not sign anyone in:
// wrong, expired, spent, superseded or never issued look the same.
func emailCodeErr() error { return cerr.Auth("Invalid or expired code. Ask for a new one.") }

// emailCodeKey is how an address is written in the code table and counted by
// the throttle: what was typed, trimmed and lowercased.
func emailCodeKey(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

// newEmailCode draws n random digits.
func newEmailCode(n int) (string, error) {
	max := big.NewInt(10)
	var b strings.Builder
	for range n {
		d, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b.WriteByte(byte('0' + d.Int64()))
	}
	return b.String(), nil
}

func emailCodeHash(salt, email, code string) string {
	return hashToken(salt + "\x00" + email + "\x00" + code)
}

// EmailCodeRequest is what a request for a code did. Code is filled in only
// when mail is not really delivered (development), as a recovery link is.
type EmailCodeRequest struct {
	TTL  time.Duration
	Code string
	Sent bool
}

// RequestEmailCode mails a sign-in code when the address may sign somebody
// in: an enabled person found by it, or — with auth.emailCode.provision —
// nobody yet. It answers the same way whatever it found; the caller must not
// tell the difference to anyone either.
//
// A person's code goes to the person's own address, their id, never to the
// address typed, as a recovery link does. The User row's email column is a
// tenant's to write for a person who works only there, and it stays behind
// when the person comes to work elsewhere too (#167): mailing what was typed
// would let that tenant's administrator sign in as the person everywhere.
// The code also records whom it signs in, so the sign-in does not resolve
// the address again.
func (e *Engine) RequestEmailCode(ctx context.Context, email, redirect, ip string) (*EmailCodeRequest, error) {
	pol := e.Cfg.Auth.EmailCode
	if !pol.Enabled {
		return nil, cerr.NotFound("Sign-in with a code by e-mail is not enabled")
	}
	key := emailCodeKey(email)
	if key == "" || !validEmail(key) {
		return nil, cerr.Validation("{0} is not a valid email address", strings.TrimSpace(email)).WithTitleKey("Invalid email")
	}
	out := &EmailCodeRequest{TTL: pol.TTL()}
	var person, mailTo, space string
	if user, found := e.FindUserForRecovery(ctx, key); found {
		if !validEmail(user) {
			return out, nil // Admin: no mailbox of its own, and a password
		}
		// mailed from the space the person would sign in to, as a recovery is
		s, err := e.LandingSpace(ctx, user)
		if err != nil {
			return out, nil
		}
		person, mailTo, space = user, user, s
	} else if pol.Provision != nil && !Undeliverable(key) && !e.personExists(ctx, key) {
		mailTo = key // nobody has the address: the code may create the account
	}
	if mailTo == "" {
		return out, nil
	}
	code, err := newEmailCode(pol.CodeLength())
	if err != nil {
		return nil, err
	}
	salt := RandomToken()
	// A new code replaces the address's last one, live or not, and its tries.
	if err := e.System(ctx, func(q db.Querier) error {
		_, err := q.Exec(ctx, `INSERT INTO ddcore_login_code (email, person, salt, code_hash, redirect, ip, expires)
			VALUES ($1, $2, $3, $4, $5, $6, now() + $7::interval)
			ON CONFLICT (email) DO UPDATE SET person = EXCLUDED.person, salt = EXCLUDED.salt, code_hash = EXCLUDED.code_hash,
			  redirect = EXCLUDED.redirect, ip = EXCLUDED.ip, attempts = 0, created = now(), expires = EXCLUDED.expires`,
			key, person, salt, emailCodeHash(salt, key, code), SafeRedirectOrEmpty(redirect), ip, intervalOf(pol.TTL()))
		return err
	}); err != nil {
		return nil, err
	}
	if err := e.Run(WithTenant(ctx, space), "Admin", func(c *Ctx) error {
		return c.SendTemplate(pol.MailTemplate(), mailTo, map[string]any{
			"code": code, "minutes": int(pol.TTL() / time.Minute),
		})
	}); err != nil {
		return nil, err
	}
	out.Sent = true
	if !e.MailDelivers() {
		out.Code = code
	}
	return out, nil
}

// personExists reports whether anyone on the site signs in as email, enabled
// or not, in any space: such an address is never provisioned.
func (e *Engine) personExists(ctx context.Context, email string) bool {
	n := 1
	if err := e.System(ctx, func(q db.Querier) error {
		return q.QueryRow(ctx, `SELECT count(*) FROM tab_user WHERE lower(id) = $1 OR lower(email) = $1`, email).Scan(&n)
	}); err != nil {
		return true
	}
	return n > 0
}

// spendEmailCode checks code against the address's live one. The right code
// is spent — one winner however many try it at once — and returns the page
// the sign-in was asked from; a wrong one counts against the code, which is
// burnt at its last try. It writes outside any transaction, so a refusal's
// rollback cannot undo the count.
func (e *Engine) spendEmailCode(ctx context.Context, email, code string) (person, redirect string, ok bool, err error) {
	code = strings.TrimSpace(code)
	err = e.System(ctx, func(q db.Querier) error {
		rows, err := db.Select(ctx, q, `SELECT salt FROM ddcore_login_code WHERE email = $1 AND expires > now()`, email)
		if err != nil || len(rows) == 0 {
			return err
		}
		salt := db.Str(rows[0]["salt"])
		if code != "" {
			rows, err = db.Select(ctx, q, `DELETE FROM ddcore_login_code
				WHERE email = $1 AND salt = $2 AND code_hash = $3 AND expires > now() RETURNING person, redirect`,
				email, salt, emailCodeHash(salt, email, code))
			if err != nil {
				return err
			}
			if len(rows) > 0 {
				person, redirect, ok = db.Str(rows[0]["person"]), db.Str(rows[0]["redirect"]), true
				return nil
			}
		}
		// two statements: one statement cannot update a row and then delete it
		rows, err = db.Select(ctx, q, `UPDATE ddcore_login_code SET attempts = attempts + 1
			WHERE email = $1 AND salt = $2 RETURNING attempts >= $3 AS burnt`, email, salt, config.EmailCodeTries)
		if err != nil || len(rows) == 0 {
			return err
		}
		if rows[0]["burnt"] == true {
			_, err = q.Exec(ctx, `DELETE FROM ddcore_login_code WHERE email = $1 AND salt = $2`, email, salt)
		}
		return err
	})
	return person, redirect, ok, err
}

// EmailCodeLogin signs in with a code RequestEmailCode mailed. It returns
// the new session and the page the code was asked from ("" when none).
//
// The throttle is a password sign-in's, under the same keys: a code and a
// password are two ways to guess the same account, so switching between them
// resets nothing, and unlocking the account lifts both.
func (e *Engine) EmailCodeLogin(ctx context.Context, email, code string, from LoginFrom) (sid, redirect string, err error) {
	pol := e.Cfg.Auth.EmailCode
	if !pol.Enabled {
		return "", "", cerr.NotFound("Sign-in with a code by e-mail is not enabled")
	}
	key := emailCodeKey(email)
	if err := e.guardLogin(ctx, key, from.IP); err != nil {
		return "", "", err // a throttled attempt is not audited, as with single sign-on
	}
	var user, reason string
	var landed *string
	defer func() {
		e.recordLogin(ctx, key, from.IP, err == nil)
		outcome, detail := "Allowed", map[string]any{"email": key}
		if err != nil {
			outcome = "Denied"
			if reason == "" {
				reason = "error"
			}
			detail["reason"] = reason
		}
		actor := user
		if actor == "" {
			actor = "Guest"
		}
		// where the person signed in, else the platform space: a refused
		// code has no tenant to be filed in
		tenant := ""
		if landed != nil {
			tenant = *landed
		}
		if aerr := e.InSpace(ctx, tenant, func(q db.Querier) error {
			return e.RecordAuditOn(ctx, q, actor, "account.login_email_code", outcome, "User", user, from.IP, "", detail)
		}); aerr != nil {
			e.Log.Warn("could not record a sign-in", "err", aerr)
		}
	}()

	person, redirect, ok, err := e.spendEmailCode(ctx, key, code)
	if err != nil {
		return "", "", err
	}
	if !ok {
		reason = "invalid"
		return "", "", emailCodeErr()
	}

	if person == "" {
		// Asked for an address nobody had, so the code went to that address:
		// it proves only that mailbox. Someone whose id it is now is signed
		// in; a row that merely holds it in its email column is not.
		var rows []map[string]any
		if err := e.System(ctx, func(q db.Querier) (err error) {
			rows, err = db.Select(ctx, q, `SELECT DISTINCT id FROM tab_user WHERE lower(id) = $1`, key)
			return err
		}); err != nil {
			return "", "", err
		}
		if len(rows) > 0 {
			person = db.Str(rows[0]["id"])
		}
	}
	switch {
	case strings.EqualFold(person, "Guest"):
		reason = "no_account"
		return "", "", emailCodeErr()
	case person == "":
		if pol.Provision == nil {
			reason = "no_account"
			return "", "", emailCodeErr()
		}
		// Nobody has the address and the site said a code may create the
		// account: in the platform space, the only one a sign-in has (#179).
		space := ""
		landed = &space
		err = e.Run(WithTenant(ctx, ""), "Admin", func(c *Ctx) error {
			u, err := e.provisionUser(c, map[string]any{"method": "emailCode"}, key, "", *pol.Provision)
			if errors.Is(err, errPersonExists) {
				reason = "no_account"
				return emailCodeErr()
			}
			if err != nil {
				return err
			}
			user = u
			sid, err = e.createSession(c, u, c.Tenant, SignInEmailCode, from, false)
			return err
		})
		if err != nil {
			user = ""
			return "", "", err
		}
		return sid, redirect, nil
	}

	user = person
	ms, err := e.Memberships(ctx, user)
	if err != nil {
		return "", "", err
	}
	if len(ms) == 0 {
		reason = "no_account" // deleted since the code was asked for
		return "", "", emailCodeErr()
	}
	if !anyEnabled(ms) {
		reason = "disabled"
		return "", "", cerr.Auth("User is disabled")
	}
	space, err := e.LandingSpace(ctx, user)
	if err != nil {
		if cerr.From(err).Status == 401 {
			reason = "disabled"
		}
		return "", "", err
	}
	landed = &space
	err = e.RunSystem(ctx, "Admin", func(c *Ctx) error {
		sid, err = e.createSession(c, user, space, SignInEmailCode, from, false)
		return err
	})
	if err != nil {
		return "", "", err
	}
	return sid, redirect, nil
}

// SafeRedirectOrEmpty is SafeRedirect that keeps "nothing asked" as "".
func SafeRedirectOrEmpty(p string) string {
	if strings.TrimSpace(p) == "" {
		return ""
	}
	return SafeRedirect(p)
}
