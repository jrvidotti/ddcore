package engine

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/argon2"
	"golang.org/x/sync/singleflight"

	"github.com/jrvidotti/ddcore/internal/cerr"
	"github.com/jrvidotti/ddcore/internal/db"
)

// argon2Slots bounds how many Argon2 computations run at once. Each one holds
// 64 MiB for its duration, so an unbounded burst of logins or API-key checks
// is a burst of allocations the process cannot survive; past the bound,
// requests queue for a slot instead of allocating.
var argon2Slots = make(chan struct{}, max(2, runtime.GOMAXPROCS(0)))

// argon2Calls counts computations, so tests can tell a hash from a cache hit.
var argon2Calls atomic.Int64

func argon2Key(pw string, salt []byte) []byte {
	argon2Slots <- struct{}{}
	defer func() { <-argon2Slots }()
	argon2Calls.Add(1)
	return argon2.IDKey([]byte(pw), salt, 2, 64*1024, 2, 32)
}

// HashPassword returns an argon2id hash in PHC-like format.
func HashPassword(pw string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	h := argon2Key(pw, salt)
	return "argon2id$" + base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(h)
}

// decoyHash is what an unknown address is checked against, so that failing to
// find a user costs the same 64 MiB and the same fifty milliseconds as finding
// one. It hashes a value nobody can supply, and is computed once because
// computing it per request would itself be the cost being hidden.
var decoyHash = HashPassword(RandomToken())

func CheckPassword(hash, pw string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 3 || parts[0] != "argon2id" {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	got := argon2Key(pw, salt)
	return subtle.ConstantTimeCompare(got, want) == 1
}

// LoginFrom describes where a sign-in came from. It is recorded on the session
// so a person reading their own session list can recognise a device — and
// recognise one they do not.
type LoginFrom struct {
	IP        string
	UserAgent string
}

// Login checks credentials and creates a session, returning the sid.
//
// The throttle comes first, before the lookup and before any hashing. That is
// the order the cost demands as much as the policy: CheckPassword runs Argon2
// at 64 MiB per call, so an unthrottled login endpoint is a memory-exhaustion
// vector that needs no credentials at all.
func (e *Engine) Login(ctx context.Context, user, password string, from LoginFrom) (string, error) {
	identity := strings.TrimSpace(user)
	if err := e.guardLogin(ctx, identity, from.IP); err != nil {
		return "", err
	}
	sid, err := e.login(ctx, identity, password, from)
	// Recorded outside Ctx.Run on purpose — see the comment in throttle.go.
	// An attempt written inside the transaction would be rolled back by the
	// error it is counting.
	e.recordLogin(ctx, identity, from.IP, err == nil)
	return sid, err
}

func (e *Engine) login(ctx context.Context, user, password string, from LoginFrom) (string, error) {
	var sid string
	// A system ctx: nobody is signed in yet, so there is no tenant to look
	// in. What is typed names a person, whose id is the same in every space
	// they work in (#167); the password is the person's.
	err := e.RunSystem(ctx, "Admin", func(c *Ctx) error {
		rows, err := db.Select(ctx, c.Tx, `SELECT id FROM tab_user WHERE lower(id) = lower($1) OR lower(email) = lower($1)
			GROUP BY id ORDER BY bool_or(lower(id) = lower($1)) DESC`, strings.TrimSpace(user))
		if err != nil {
			return err
		}
		// An id typed as it is names its person, whatever address some other
		// row claims: one tenant must not lock a person out by giving
		// somebody else their address.
		if len(rows) > 1 && strings.EqualFold(db.Str(rows[0]["id"]), strings.TrimSpace(user)) {
			rows = rows[:1]
		}
		if len(rows) != 1 {
			// Hash anyway. Returning early for an unknown address would make
			// it answer in a millisecond while a real one takes fifty, and
			// that difference is a working account-enumeration oracle.
			if len(rows) > 1 {
				e.Log.Warn("sign-in: what was typed names more than one person", "typed", user)
			}
			CheckPassword(decoyHash, password)
			return cerr.Auth("Invalid username or password")
		}
		name := db.Str(rows[0]["id"])
		hash, err := c.personHash(name)
		if err != nil {
			return err
		}
		if !CheckPassword(hash, password) {
			return cerr.Auth("Invalid username or password")
		}
		// Checked after the password on purpose: saying "disabled" to
		// someone who has not proved they own the account would hand them
		// the fact that it exists. Disabled means no enabled row in an
		// enabled space is left; a tenant switched off is not something to
		// tell a stranger about either.
		ms, err := c.memberships(name)
		if err != nil {
			return err
		}
		if !anyEnabled(ms) {
			return cerr.Auth("User is disabled")
		}
		space, err := e.LandingSpace(ctx, name)
		if err != nil {
			return err
		}
		if !e.Cfg.Auth.AllowPasswordLogin() && name != "Admin" {
			// After the password, for the same reason as "disabled" above.
			return cerr.Auth("Password sign-in is disabled. Use single sign-on.")
		}
		sid, err = e.createSession(c, name, space, SignInPassword, from, false)
		return err
	})
	return sid, err
}

// LoginSpace is the space a session works in, once Login has opened it: what
// the sign-in answer reads the user's type and home page in.
func (e *Engine) LoginSpace(ctx context.Context, sid string) context.Context {
	if sp := e.SessionTenant(ctx, sid); sp.Set {
		return WithTenant(ctx, sp.Tenant)
	}
	return ctx
}

// How a session was signed in to (#183), as ddcore.session.signInMethod
// reports it. A single sign-on is "sso:<provider>" and an app's credential
// provider "credentials:<provider>".
const (
	SignInPassword      = "password"
	SignInEmailCode     = "email_code"
	SignInAPIKey        = "api_key"
	SignInImpersonation = "impersonation"
)

// SignInSSO and SignInCredentials name a sign-in through a provider.
func SignInSSO(provider string) string         { return "sso:" + provider }
func SignInCredentials(provider string) string { return "credentials:" + provider }

// createSession opens a session for a user whose identity the caller has
// already established — by password or by a provider's signed token — in
// the space tenant. A bound session stays there: one a tenant's credential
// provider opened, since the tenant decides who that provider signs in.
// method is how they signed in, which the session keeps so server code can
// ask for a recent sign-in before a sensitive action (#183).
func (e *Engine) createSession(c *Ctx, user, tenant, method string, from LoginFrom, bound bool) (string, error) {
	sid := RandomToken()
	data := map[string]any{"method": method}
	if c.Tenancy() {
		data["tenant"] = tenant
		if bound {
			data["bound"] = tenant
		}
	}
	payload := mustJSON(data)
	if _, err := c.Tx.Exec(c.Ctx, `INSERT INTO ddcore_session (sid, "user", expires, ip, user_agent, data)
		VALUES ($1, $2, now() + $3::interval, $4, $5, $6)`,
		sid, user, intervalOf(e.Cfg.Auth.SessionTTL()), from.IP, truncate(from.UserAgent, 400), payload); err != nil {
		return "", err
	}
	if c.Tenancy() {
		if err := c.siteQ(func(q db.Querier) error {
			if _, err := q.Exec(c.Ctx, `UPDATE tab_user SET last_login = now() WHERE id = $1 AND tenant = $2`, user, tenant); err != nil {
				return err
			}
			return rememberSpace(c.Ctx, q, user, tenant)
		}); err != nil {
			return "", err
		}
		c.AfterCommit(func() { e.Cache.Del("landing:" + user) })
		return sid, nil
	}
	if _, err := c.Tx.Exec(c.Ctx, `UPDATE tab_user SET last_login = now() WHERE id = $1`, user); err != nil {
		return "", err
	}
	return sid, nil
}

// apiKeyKey marks a request its API key authenticated, whatever cookie it
// also carried.
type apiKeyKey struct{}

// WithAPIKey records that the request under ctx was authenticated by an API
// key, not by a session.
func WithAPIKey(ctx context.Context) context.Context {
	return context.WithValue(ctx, apiKeyKey{}, true)
}

func byAPIKey(ctx context.Context) bool { v, _ := ctx.Value(apiKeyKey{}).(bool); return v }

// SignIn is when and how the session a request arrived on was signed in to
// (#183). At is zero and Method empty when there is no such sign-in to speak
// of: a job, Guest, an API key, an impersonation. Method is also empty for a
// session opened before it was recorded.
type SignIn struct {
	At     time.Time
	Method string
}

// SignInOf answers for the ctx: the session it arrived on, unless an API key
// authenticated it or an administrator is impersonating — that session's
// sign-in was the administrator's, and must not count as the person's.
func (c *Ctx) SignInOf() SignIn {
	switch {
	case c.Request == nil || c.User == "" || c.User == "Guest":
		return SignIn{}
	case c.ImpersonatedBy != "":
		return SignIn{Method: SignInImpersonation}
	case MCPSignIn(c.Ctx) != "":
		// the users' MCP: "mcp:api_key" or "mcp:sso:<provider>" (#184)
		return SignIn{Method: MCPSignIn(c.Ctx)}
	case byAPIKey(c.Ctx):
		return SignIn{Method: SignInAPIKey}
	case c.Sid == "":
		return SignIn{}
	}
	return c.E.sessionSignIn(c.Ctx, c.Sid, c.User)
}

// sessionSignIn reads when session sid of user was opened, and how. Neither
// changes in a session's life, so it is kept for a minute per session.
func (e *Engine) sessionSignIn(ctx context.Context, sid, user string) SignIn {
	key := "sidsignin:" + sid
	if v, ok := e.Cache.Get(key); ok {
		return v.(SignIn)
	}
	var out SignIn
	var method *string
	if err := e.DB.Pool.QueryRow(ctx, `SELECT created, data->>'method' FROM ddcore_session
		WHERE sid = $1 AND "user" = $2 AND expires > now()`, sid, user).Scan(&out.At, &method); err != nil {
		return SignIn{}
	}
	if method != nil {
		out.Method = *method
	}
	e.Cache.Set(key, out, time.Minute)
	return out
}

func (e *Engine) Logout(ctx context.Context, sid string) {
	if _, err := e.endSessions(ctx, e.DB.Pool, sid); err != nil {
		e.Log.Warn("could not end a session", "err", err)
	}
}

// UserFromSession resolves a session id into a user name.
func (e *Engine) UserFromSession(ctx context.Context, sid string) (string, error) {
	if sid == "" {
		return "", nil
	}
	if v, ok := e.Cache.Get("sid:" + sid); ok {
		return v.(string), nil
	}
	rows, err := db.Select(ctx, e.DB.Pool, `SELECT "user" FROM ddcore_session WHERE sid = $1 AND expires > now()`, sid)
	if err != nil || len(rows) == 0 {
		return "", err
	}
	u := db.Str(rows[0]["user"])
	e.Cache.Set("sid:"+sid, u, time.Minute)
	go e.DB.Pool.Exec(context.Background(), `UPDATE ddcore_session SET last_seen = now() WHERE sid = $1`, sid)
	return u, nil
}

// apiKeyEntry is what "apikey:<key>" caches: the key row, and the digest of
// the secret that last passed Argon2 against it. Keeping the digest inside the
// entry is what ties its lifetime to the row's: everything that drops the
// entry — the API Key controller, disabling the user, a revocation — forgets
// the verification with it, and remembering one never extends the TTL.
type apiKeyEntry struct {
	row      map[string]any
	verified atomic.Pointer[[32]byte]
}

// secretMAC keys the digest of a verified secret. It is random per process,
// so the digest is neither the stored hash nor anything that can be attacked
// offline outside this process.
var secretMAC = func() []byte {
	b := make([]byte, 32)
	rand.Read(b)
	return b
}()

// apiKeyChecks collapses concurrent checks of the same key and secret into one
// Argon2 run. Without it, every request that arrives while a cold entry is
// being verified — fifty clients sharing a key, each minute — hashes too.
var apiKeyChecks singleflight.Group

func secretDigest(secret string) [32]byte {
	m := hmac.New(sha256.New, secretMAC)
	m.Write([]byte(secret))
	var d [32]byte
	copy(d[:], m.Sum(nil))
	return d
}

// UserFromAPIKey validates "key:secret". The key row is cached for 60s and
// dropped when the API Key doc or its user changes. The secret is checked
// with Argon2 once per cached row: after that, a secret whose keyed digest
// matches the one that verified is accepted without hashing, which is what
// keeps a key from costing 64 MiB and tens of milliseconds per request.
func (e *Engine) UserFromAPIKey(ctx context.Context, token string) (string, error) {
	u, _, err := e.APIKeyOwner(ctx, token)
	return u, err
}

// APIKeyOwner is UserFromAPIKey with the space the key belongs to: a key is
// a row of one membership (#167), and works in that space only.
func (e *Engine) APIKeyOwner(ctx context.Context, token string) (string, string, error) {
	key, secret, ok := strings.Cut(token, ":")
	if !ok {
		return "", "", nil
	}
	var entry *apiKeyEntry
	if v, ok := e.Cache.Get("apikey:" + key); ok {
		entry = v.(*apiKeyEntry)
	} else {
		// Across spaces: the key is all the caller has shown so far. Its id
		// is random, so it names one row whichever tenant holds it.
		// The user's row is the one in the key's own space.
		var rows []map[string]any
		on, err := e.tenancy(ctx)
		if err != nil {
			return "", "", err
		}
		query := `SELECT k."user", '' AS tenant, k.secret_hash, k.enabled, k.expires, u.enabled AS user_enabled
			FROM tab_api_key k JOIN tab_user u ON u.id = k."user" WHERE k.id = $1`
		if on {
			// an operator's key made inside a tenant they have no row in
			// answers to their platform row
			query = `SELECT k."user", k.tenant, k.secret_hash, k.enabled, k.expires, u.enabled AS user_enabled
				FROM tab_api_key k JOIN tab_user u ON u.id = k."user" AND (u.tenant = k.tenant OR (u.tenant = ''
				  AND NOT EXISTS (SELECT 1 FROM tab_user x WHERE x.id = k."user" AND x.tenant = k.tenant)))
				WHERE k.id = $1`
		}
		err = e.System(ctx, func(q db.Querier) (err error) {
			rows, err = db.Select(ctx, q, query, key)
			return err
		})
		if err != nil || len(rows) == 0 {
			return "", "", err
		}
		entry = &apiKeyEntry{row: rows[0]}
		e.Cache.Set("apikey:"+key, entry, time.Minute)
	}
	row := entry.row
	if en, ok := row["enabled"].(bool); ok && !en {
		return "", "", nil
	}
	// a key belonging to a disabled user is invalid
	if en, ok := row["user_enabled"].(bool); ok && !en {
		return "", "", nil
	}
	// An expiry inside the 60s cache window is honoured up to a minute late —
	// the same property `enabled` already has, and the reason the User
	// controller drops apikey: cache entries by hand when it disables someone.
	// A key that expires on a schedule does not need that urgency.
	if exp, ok := asTime(row["expires"]); ok && !exp.IsZero() && time.Now().After(exp) {
		return "", "", nil
	}
	// A secret that already verified against this cached row skips Argon2.
	// It is checked before the failure brake on purpose: only the real secret
	// matches, so the owner keeps working while someone else trips the brake
	// with junk.
	digest := secretDigest(secret)
	if v := entry.verified.Load(); v != nil && hmac.Equal(digest[:], v[:]) {
		return db.Str(row["user"]), db.Str(row["tenant"]), nil
	}
	// Anything else is Argon2-verified, which makes a loop with a real key id
	// and a junk secret the same 64 MiB amplifier the login endpoint was.
	// Brake it before hashing.
	//
	// The counter lives in the process-local cache rather than in Postgres,
	// and that is the right trade here: this is a cost brake, not a security
	// boundary — the boundary is the secret itself — and a row written per bad
	// request would be worse than the problem it answers.
	fails := "apikeyfail:" + key
	if n, ok := e.Cache.Get(fails); ok && n.(int) >= 20 {
		return "", "", nil
	}
	valid, _, _ := apiKeyChecks.Do(key+"\x00"+string(digest[:]), func() (any, error) {
		return CheckPassword(db.Str(row["secret_hash"]), secret), nil
	})
	if !valid.(bool) {
		n, _ := e.Cache.Get(fails)
		count, _ := n.(int)
		e.Cache.Set(fails, count+1, time.Minute)
		return "", "", nil
	}
	entry.verified.Store(&digest)
	e.Cache.Del(fails)
	// Stamped when Argon2 runs, so at most once a minute per key rather than
	// once per request: minute precision is all "last used" needs.
	go e.System(context.Background(), func(q db.Querier) error {
		_, err := q.Exec(context.Background(), `UPDATE tab_api_key SET last_used = now() WHERE id = $1`, key)
		return err
	})
	return db.Str(row["user"]), db.Str(row["tenant"]), nil
}

// CreateAPIKey issues a key for a user and returns "key:secret".
func (e *Engine) CreateAPIKey(ctx context.Context, user, label string) (string, error) {
	out, err := e.IssueAPIKey(ctx, user, label, 0, "")
	if err != nil {
		return "", err
	}
	return out["key"].(string) + ":" + out["secret"].(string), nil
}

// IssueAPIKey is CreateUserAPIKey outside a request, as Admin in the user's
// own space: what `ddcore apikey` runs, so the operator's keys reach the
// audit log by the same path as the ones app code issues.
func (e *Engine) IssueAPIKey(ctx context.Context, user, label string, days int, prefix string) (map[string]any, error) {
	var out map[string]any
	err := e.RunAdminFor(ctx, user, func(c *Ctx) (err error) {
		out, err = e.CreateUserAPIKey(c, user, label, days, prefix)
		return err
	})
	if errors.Is(err, errNoSuchUser) {
		return nil, cerr.Validation("User {0} does not exist", user)
	}
	return out, err
}

// CreateAPIKeyFor mints a key on an existing transaction, and is the shape the
// self-service service needs. days of 0 falls back to the site's apiKeyDays,
// which is itself 0 for "never expires".
//
// The secret is returned once and never again: only its hash is stored, which
// is the same reason a lost key has to be replaced rather than looked up.
//
// A prefix makes the id "<prefix>.<random>", so whoever holds a key can tell
// what it belongs to (a tenant, an integration) without asking the database.
// It has a tenant id's shape: no ":" (the token splits on the first one) and
// nothing that needs escaping. The random part stays, so the id still names
// one row across spaces.
func (e *Engine) CreateAPIKeyFor(c *Ctx, user, label string, days int, prefix string) (map[string]any, error) {
	secret := RandomToken()
	doc := Doc{"user": user, "label": label, "secret_hash": HashPassword(secret), "enabled": true}
	if prefix = strings.TrimSpace(prefix); prefix != "" {
		if !db.ValidTenantID(prefix) {
			return nil, cerr.Validation("Invalid API key prefix {0}: lowercase letters, digits, - and _, starting with a letter or digit, at most 63 characters", prefix)
		}
		doc["id"] = prefix + "." + randomID()
	}
	if days <= 0 {
		days = e.Cfg.Auth.APIKeyDays
	}
	var expires any
	if days > 0 {
		expires = time.Now().Add(time.Duration(days) * 24 * time.Hour)
		doc["expires"] = expires
	}
	d, err := c.NewDoc("API Key", doc)
	if err != nil {
		return nil, err
	}
	saved, err := c.Insert(d, SaveOpts{IgnorePermissions: true})
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"id": saved.ID(), "token": saved.ID() + ":" + secret, "expires": expires,
	}, nil
}

// SetPassword sets a user's password directly, and ends their other sessions.
//
// This is raw SQL by design — it must work for a user nobody may write, and
// during recovery there is no session to act as — so User.onUpdate does not
// run and the revocation has to happen here. It is the path `ddcore user
// passwd`, a recovery token and an invitation all take, and every one of them
// is a moment where the old sessions should stop being trusted.
//
// exceptSid spares one session: the person changing their own password keeps
// the tab they typed it in. Pass "" to end them all, which is what a recovery
// does, because the account may be the thing that was compromised.
func (e *Engine) SetPassword(ctx context.Context, user, password string) error {
	return e.SetPasswordExcept(ctx, user, password, "")
}

func (e *Engine) SetPasswordExcept(ctx context.Context, user, password, exceptSid string) error {
	return e.setPasswordBy(ctx, user, password, exceptSid, nil)
}

// setPasswordBy is SetPasswordExcept recording who chose the password (see
// setPersonHash).
func (e *Engine) setPasswordBy(ctx context.Context, user, password, exceptSid string, setIn *string) error {
	hash, err := e.HashNewPassword(user, password)
	if err != nil {
		return err
	}
	return e.RunSystem(ctx, "Admin", func(c *Ctx) error {
		ms, err := c.memberships(user)
		if err != nil {
			return err
		}
		if len(ms) == 0 {
			return cerr.NotFound("User {0} does not exist", user)
		}
		if err := c.setPersonHash(user, hash, setIn); err != nil {
			return err
		}
		if _, err := e.DropSessions(ctx, c.Tx, user, exceptSid); err != nil {
			return err
		}
		// A changed password also clears the lockout: the person who just
		// proved they can set it should not then be told to wait.
		e.ClearAttempts(ctx, throttleKey("login", user))
		return nil
	})
}

// intervalOf renders a duration for Postgres. Seconds keep one unit for every
// TTL the policy can express, so nothing converts days twice.
func intervalOf(d time.Duration) string {
	return strconv.FormatInt(int64(d/time.Second), 10) + " seconds"
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// DropSessions ends a user's sessions and returns how many it ended. A
// non-empty exceptSid is spared, which is what lets someone change their own
// password without being thrown out of the tab they typed it in.
//
// The cached sid has to go with the row, in this process and the others:
// UserFromSession answers from a one-minute cache, so deleting the row alone
// would leave a revoked session working for up to a minute.
func (e *Engine) DropSessions(ctx context.Context, q db.Querier, user, exceptSid string) (int, error) {
	return e.dropSessionsIn(ctx, q, user, exceptSid, nil)
}

// DropSessionsIn is DropSessions for the sessions working in one space
// (#167): what disabling or deleting a person's row in a tenant ends, while
// their sessions elsewhere go on. A session that recorded no space yet is
// taken to be in any, and one that reached the space through X-Tenant is
// in it too (#181).
func (e *Engine) DropSessionsIn(ctx context.Context, q db.Querier, user, tenant string) (int, error) {
	return e.dropSessionsIn(ctx, q, user, "", &tenant)
}

func (e *Engine) dropSessionsIn(ctx context.Context, q db.Querier, user, exceptSid string, tenant *string) (int, error) {
	rows, err := db.Select(ctx, q, `DELETE FROM ddcore_session WHERE "user" = $1 AND sid <> $2
		AND (`+sessionInSpace("$3")+`) RETURNING sid`, user, exceptSid, tenant)
	if err != nil {
		return 0, err
	}
	sids := make([]string, len(rows))
	for i, r := range rows {
		sids[i] = db.Str(r["sid"])
	}
	if err := e.endImpersonationsOf(ctx, q, user, tenant); err != nil {
		return 0, err
	}
	return len(sids), e.forgetSessions(ctx, q, sids)
}

// sessionInSpace is the condition a ddcore_session row meets when it works
// in the space the text parameter p names, or p is NULL: the space it
// entered, none recorded yet, or one it reached through X-Tenant (#181).
func sessionInSpace(p string) string {
	return p + `::text IS NULL OR coalesce(data->>'tenant', ` + p + `) = ` + p +
		` OR (jsonb_typeof(data->'spaces') = 'array' AND data->'spaces' ? ` + p + `)`
}

// endSessions deletes a session and forgets it.
func (e *Engine) endSessions(ctx context.Context, q db.Querier, sid string) (int, error) {
	tag, err := q.Exec(ctx, `DELETE FROM ddcore_session WHERE sid = $1`, sid)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), e.forgetSessions(ctx, q, []string{sid})
}

// forgetSessions drops cached sids here and in the other processes, which
// answer from their own one-minute cache.
func (e *Engine) forgetSessions(ctx context.Context, q db.Querier, sids []string) error {
	keys := make([]string, len(sids))
	for i, sid := range sids {
		keys[i] = "sid:" + sid
		e.Cache.Del(keys[i])
	}
	return broadcastInvalidation(ctx, q, keys, nil)
}

// RandomToken returns a 48-char hex token (session ids, API secrets, file
// names).
func RandomToken() string {
	b := make([]byte, 24)
	rand.Read(b)
	return hex.EncodeToString(b)
}
