// Package engine ties meta, db and the JS runtime together: it owns the
// Document lifecycle, permissions, queries and the bridge the TS code calls.
package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jrvidotti/ddcore/internal/cerr"
	"github.com/jrvidotti/ddcore/internal/config"
	"github.com/jrvidotti/ddcore/internal/db"
	"github.com/jrvidotti/ddcore/internal/js"
	"github.com/jrvidotti/ddcore/internal/mail"
	"github.com/jrvidotti/ddcore/internal/meta"
	"github.com/jrvidotti/ddcore/internal/num"
	"github.com/jrvidotti/ddcore/internal/richtext"
	"github.com/jrvidotti/ddcore/internal/storage"
)

type Config struct {
	DSN  string
	Apps []js.App // in load order; core is prepended automatically
	// DDCore is the site's range of ddcore releases (ddcore.json `ddcore`),
	// checked on every load next to each app's own. Empty checks nothing.
	DDCore string
	// DDCoreFile, when set, is the ddcore.json the range is read from again on
	// each load, in place of DDCore: a development process outlives a `git
	// pull` that raises it. The other settings still need a restart.
	DDCoreFile string
	Workers    int // job workers
	Scheduler  bool
	Dev        bool
	Test       bool // include *.test.ts and mark runtime as test
	// Tenancy is ddcore.json's `tenancy`: several tenants in one database.
	Tenancy bool
	// TenantRole is DDCORE_TENANT_ROLE; empty means db.DefaultTenantRole.
	TenantRole string
	// PoolMaxConns is ddcore.json's poolMaxConns (or DDCORE_POOL_MAX_CONNS):
	// the size of the pool requests run on. Zero leaves it to the DSN.
	PoolMaxConns int
	// EnterTenant is the tenant a one-shot command works in (`ddcore --tenant
	// alfa eval …`): work that names no tenant itself enters this one, as an
	// operator would. Never set by a process that serves requests.
	EnterTenant string
	Port        int
	Lang        string
	Currency    string
	// CurrencyPrecision is how many decimal places a Currency field is rounded
	// to. Zero means "not set": New resolves it from Currency.
	CurrencyPrecision *int
	Rounding          num.Rounding
	Timezone          string
	// SiteTitle is ddcore.json's `title`: the site's name when it is not its
	// app's title. Empty leaves the name to the apps.
	SiteTitle string
	// AdminPassword is DDCORE_ADMIN_PASSWORD: what a migration gives an Admin
	// that has no password yet, instead of generating one. Empty generates.
	AdminPassword string
	DataDir       string // uploads
	// Root is the directory holding ddcore.json: the checkout the apps and
	// their translation catalogues live in. Empty when the engine was built
	// by hand (tests, embedders), in which case nothing that rewrites a
	// checkout is available.
	Root          string
	ExportMaxRows int // cap for GET /api/export; 0 = DefaultExportMaxRows
	ImportMaxRows int // cap for POST /api/data-import; 0 = DefaultImportMaxRows
	LogLevel      slog.Level
	// Auth is the site's access policy. The zero value is not a policy —
	// New fills it from config.DefaultAuth so a Config built by hand (tests,
	// embedders) still locks out and still expires a session.
	Auth config.AuthPolicy
	// Ops is the site's operational policy, filled from config.DefaultOps for
	// the same reason: a zero backlog threshold would warn about every job.
	Ops config.OpsPolicy
	// LogJSON writes the log as JSON objects instead of text. A collector that
	// has to regex a text line cannot group by request id, which is most of
	// what the id is for.
	LogJSON bool
	// LogOut is where the log is written. Nil means os.Stdout, which is what a
	// platform reads as ordinary output; stderr, slog's own default, is what it
	// reads as an error. Only a process whose stdout already carries something
	// else — `ddcore mcp` speaks JSON-RPC over it — sets this, and it sets it
	// to os.Stderr.
	LogOut io.Writer
	// Mail says where a recovery or invitation link goes.
	Mail config.Mail
	// Webhooks switches outgoing webhooks off for a deployment that must have
	// no external effects. The zero value sends.
	Webhooks config.Webhooks
	// Storage says where uploaded bytes live; the zero value is DataDir/files.
	Storage config.Storage
	// SiteURL is the public base those links are built from, already
	// defaulted to localhost by config.PublicURL.
	SiteURL string
	// TrustProxy makes the API believe X-Forwarded-For.
	TrustProxy bool
	// ClientIPHeader is the header the client's address is read from first
	// when TrustProxy is on (config.File.ClientIPHeader); empty keeps
	// True-Client-IP, X-Real-IP, X-Forwarded-For.
	ClientIPHeader string
	// CORS is which other origins may call the methods that opt in.
	CORS config.CORS
	// Login is the sign-in screen's notice and demo account, served to
	// visitors by /api/boot.
	Login config.LoginPage
	// Feedback is the desk's Feedback dialog: on or off, and who is mailed.
	Feedback config.Feedback
	// AI is the language-model provider behind ddcore.ai and the Feedback
	// assistant.
	AI config.AI
	// OIDC lists the single sign-on providers. Their callback addresses are
	// built from SiteURL.
	OIDC []config.OIDCProvider
	// MCP is the users' MCP server (/api/mcp): on or off, and the provider
	// whose access tokens sign people in to it.
	MCP config.MCP
	// Portal bounds what Website Users write through the portals (OPS-10).
	Portal config.PortalPolicy
	// Map is where a Geolocation field's map draws its tiles from, served to
	// the desk by /api/boot. Empty is OpenStreetMap (MapTiles.WithDefaults).
	Map config.MapTiles
	// EnforceMaintenance makes this process honour maintenance mode: refuse
	// writes, stop claiming jobs, skip scheduled runs. A server sets it; the
	// CLI does not, and that is the bypass an operator works through.
	EnforceMaintenance bool
	// AllowOlderBinary lets this binary open a database a newer core or app
	// version migrated — the deliberate rollback. See CheckSiteVersion.
	AllowOlderBinary bool
	// DeferDB makes an unreachable database not fatal: New returns an engine
	// with a nil DB and Connect tries again later. The MCP server sets it, so
	// an agent can still read the docs and edit metadata while Postgres is
	// down, and the first tool that needs the database connects it.
	DeferDB bool
}

// AppMeta is what defineApp produced, minus functions.
type AppMeta struct {
	Name            string                      `json:"name"`
	Title           string                      `json:"title"`
	Description     string                      `json:"description"`
	Requires        []string                    `json:"requires"`
	Version         string                      `json:"version"`
	Ddcore          string                      `json:"ddcore"`
	Scheduler       map[string]any              `json:"scheduler"`
	Desk            map[string]any              `json:"desk"`
	Portal          map[string]any              `json:"portal"`
	Roles           []string                    `json:"roles"`
	Fixtures        map[string][]map[string]any `json:"fixtures"`
	HasAfterInstall bool                        `json:"hasAfterInstall"`
	HasAfterMigrate bool                        `json:"hasAfterMigrate"`
	// HasOnTenantCreate: the app seeds each new tenant (tenancy).
	HasOnTenantCreate bool `json:"hasOnTenantCreate"`
	// HasOnBoot: the app acts on its deployment once the process is up.
	HasOnBoot bool `json:"hasOnBoot"`
	// Space is the default `space` of the app's DocTypes: "tenant" keeps
	// every one of them out of the platform space unless it says otherwise
	// (#105). Only "tenant" is accepted.
	Space string `json:"space,omitempty"`
	// Tests.Space is where `ddcore test` runs the app's tests on a site with
	// tenancy: "tenant" puts each one inside the run's scratch tenant (#107),
	// "platform" in the platform space. Without it, it follows Space.
	Tests struct {
		Space string `json:"space,omitempty"`
	} `json:"tests"`
	Dir string `json:"-"`
	// WWW is the app's static sites by URL prefix, as declared; State.WWW
	// holds them validated (#68).
	WWW map[string]json.RawMessage `json:"www"`
	// Auth.Providers is the app's credential sign-in providers by id, as
	// declared; State.credentials holds them validated (#115).
	Auth struct {
		Providers map[string]credentialDecl `json:"providers"`
	} `json:"auth"`
}

type Whitelisted struct {
	Path string         `json:"path"`
	Opts map[string]any `json:"opts"`
}

type Patch struct {
	App  string `json:"app"`
	Name string `json:"name"`
	Path string `json:"path"`
	// Phase is "beforeSchema" or "afterSchema" (the default). It is what makes
	// expand → backfill → contract possible: before the DDL a patch can make
	// the data fit what the schema change is about to do.
	Phase       string `json:"phase,omitempty"`
	Description string `json:"description,omitempty"`
}

// BeforeSchema reports whether this patch runs ahead of the DDL.
func (p Patch) BeforeSchema() bool { return p.Phase == "beforeSchema" }

// Snapshot is the JS registry as seen from Go.
type Snapshot struct {
	Doctypes   map[string]json.RawMessage `json:"doctypes"`
	Reports    map[string]map[string]any  `json:"reports"`
	Workspaces map[string]map[string]any  `json:"workspaces"`
	// MailTemplates arrives without its `subject` and `body` functions: Go
	// never renders a template, it only needs to know one exists and whether
	// its arguments may be stored.
	MailTemplates  map[string]MailTemplate    `json:"mailTemplates"`
	PrintTemplates map[string]PrintTemplate   `json:"printTemplates"`
	Notifications  map[string]js.Notification `json:"notifications"`
	Workflows      map[string]js.Workflow     `json:"workflows"`
	Portals        map[string]Portal          `json:"portals"`
	Apps           map[string]*AppMeta        `json:"apps"`
	Whitelisted    []Whitelisted              `json:"whitelisted"`
	Patches        []Patch                    `json:"patches"`
	Extensions     []*meta.Extension          `json:"extensions"`
}

// PrintTemplate is a declared document print format, as Go sees it.
type PrintTemplate struct {
	Name       string `json:"name"`
	Doctype    string `json:"doctype"`
	Label      string `json:"label"`
	App        string `json:"app"`
	SourceFile string `json:"sourceFile"`
}

// MailTemplate is a declared message, as Go sees it.
type MailTemplate struct {
	Name       string `json:"name"`
	App        string `json:"app"`
	SourceFile string `json:"sourceFile"`
	// Sensitive templates carry a credential in their arguments, so those
	// arguments are never written to the delivery record. See docs/agent/mail.md.
	Sensitive bool `json:"sensitive"`
}

// State is everything Load produces: meta, snapshot, apps, runtime pool, and
// translations catalog. It is immutable once published; a reload builds
// a new one and swaps the pointer atomically, so that no caller observes new
// metadata with an old pool (B08).
type State struct {
	Notifications     []js.Notification
	Workflows         map[string]*js.Workflow
	WorkflowByDocType map[string]*js.Workflow
	// Portals are the declared self-service portals (OPS-10), by name.
	Portals map[string]Portal
	// Title is the name ddcore.json gave the site, which wins over the apps'
	// titles. Empty on a site that configured none.
	Title       string
	Meta        *meta.Registry
	Snap        *Snapshot
	Apps        []js.App
	Pool        *js.Pool
	I18n        *I18n
	Loaded      time.Time
	whitelisted map[string]map[string]any
	// www is the apps' static sites by first path segment; see State.WWW.
	www map[string]WWWSite
	// credentials is the apps' credential sign-in providers by id.
	credentials map[string]CredentialProvider
	// Branding is the site's theme and logo files, from the apps' desk
	// blocks (#128); read it through Brand().
	Branding *Brand
	// metaCache holds the translated copies of DocTypes, per language. It
	// needs no invalidation: a reload builds a new State and this dies with
	// the old one.
	metaCache metaCache
}

// Version is the core's version, reported by /api/boot, by the MCP server and
// by an export manifest — which is the one that matters later, because a
// reconciliation needs to know what produced the file.
// It can be overridden at build time via -ldflags "-X github.com/jrvidotti/ddcore/internal/engine.Version=..."
var Version = "0.35.14"

type Engine struct {
	Cfg    Config
	DB     *db.DB
	Log    *slog.Logger
	Events *Hub
	Cache  *Cache

	cur   atomic.Pointer[State]
	sched atomic.Pointer[scheduler]
	// tenancyReady is set once the database is known to have had tenancy
	// applied; see Engine.tenancy.
	tenancyReady atomic.Bool
	// ready memoises the database probe; see Engine.Ready.
	ready    atomic.Pointer[readyCache]
	locOnce  sync.Once
	loc      *time.Location
	castOnce sync.Once
	casts    castOpts
	mailOnce sync.Once
	mailer   mail.Sender
	// bootOnce keeps Boot to once per process; see Boot.
	bootOnce sync.Once
	store    storage.Store
	// oidc caches discovered providers; see oidcClientFor.
	oidcMu sync.Mutex
	oidc   map[string]*oidcClient
	// extDB keeps one pool per external database; see externalPool.
	extDBMu sync.Mutex
	extDB   map[string]*extPool
	maint   maintenanceCache
	// reloadErr is why the last hot reload was refused; see ReloadFailed.
	reloadErr atomic.Pointer[ReloadError]
	// cacheListening, when set, is called each time WatchCache starts
	// listening: how a test knows a broadcast will reach it.
	cacheListening func()
}

// Storage is where the bytes of File documents are kept.
func (e *Engine) Storage() storage.Store { return e.store }

// Current returns the state this moment sees. Each request captures it once
// and uses that same reference until the end.
func (e *Engine) Current() *State { return e.cur.Load() }

// New connects to the database and loads all apps.
func New(ctx context.Context, cfg Config) (*Engine, error) {
	if cfg.Lang == "" {
		cfg.Lang = "en"
	}
	if cfg.Currency == "" {
		cfg.Currency = "USD"
	}
	if cfg.Timezone == "" {
		cfg.Timezone = "UTC"
	}
	// A Config assembled by hand — every test does — would otherwise carry a
	// zero policy, which is not "no policy" but a session that expires
	// immediately and a lockout after zero attempts. Fill the gaps one field
	// at a time so an embedder can still override just one of them.
	def := config.DefaultAuth()
	if cfg.Auth.SessionDays <= 0 {
		cfg.Auth.SessionDays = def.SessionDays
	}
	if cfg.Auth.MinPasswordLength <= 0 {
		cfg.Auth.MinPasswordLength = def.MinPasswordLength
	}
	if cfg.Auth.MaxLoginAttempts <= 0 {
		cfg.Auth.MaxLoginAttempts = def.MaxLoginAttempts
	}
	if cfg.Auth.LockoutMinutes <= 0 {
		cfg.Auth.LockoutMinutes = def.LockoutMinutes
	}
	if cfg.Auth.ResetMinutes <= 0 {
		cfg.Auth.ResetMinutes = def.ResetMinutes
	}
	if cfg.Auth.InviteHours <= 0 {
		cfg.Auth.InviteHours = def.InviteHours
	}
	if cfg.Mail.Transport == "" {
		cfg.Mail.Transport = config.MailLog
	}
	cfg.Mail.Dev = cfg.Dev
	cfg.Ops = cfg.Ops.WithDefaults()
	e := &Engine{Cfg: cfg, Log: slog.New(logHandler(cfg)), Events: NewHub(), Cache: NewCache()}
	store, err := storage.New(ctx, cfg.Storage, cfg.DataDir)
	if err != nil {
		return nil, err
	}
	e.store = store
	var dbErr error
	if cfg.DSN != "" {
		d, err := e.openDB(ctx)
		switch {
		case err == nil:
			e.DB = d
		case !cfg.DeferDB:
			return nil, err
		default:
			dbErr = err
		}
	}
	if err := e.Load(); err != nil {
		// nobody gets the engine back to close it: an app that fails to load
		// must not keep the database's connections open behind it
		if e.DB != nil {
			e.DB.Close()
		}
		return nil, err
	}
	if e.DB != nil {
		if err := e.CheckSiteVersion(ctx); err != nil {
			e.DB.Close()
			return nil, err
		}
	}
	if dbErr != nil {
		e.Log.Warn("database unreachable: running without it until it answers", "err", db.RedactError(dbErr))
	}
	return e, nil
}

// Connect opens the database an engine built with DeferDB could not reach at
// boot, and runs the same site-version check New would have. It does nothing
// when the engine already has one. The caller serializes it: DB is a plain
// field, and nothing else may read it until Connect returns.
func (e *Engine) Connect(ctx context.Context) error {
	if e.DB != nil {
		return nil
	}
	if e.Cfg.DSN == "" {
		return fmt.Errorf("dsn not configured: run `ddcore init` or set DDCORE_DSN")
	}
	d, err := e.openDB(ctx)
	if err != nil {
		return err
	}
	e.DB = d
	if err := e.CheckSiteVersion(ctx); err != nil {
		e.DB = nil
		d.Close()
		return err
	}
	return nil
}

// buildPool compiles the apps and returns a fresh pool plus the registry
// snapshot the runtime produced. The bundles load in the order given, except
// that an app importing another app's module loads after it — which matters on
// the first pass of Load, taken before `requires` has been read. The bundles
// come back too, for what each one imports.
func (e *Engine) buildPool(apps []js.App) (*js.Pool, *Snapshot, []*js.Bundle, error) {
	var bundles []*js.Bundle
	for _, a := range apps {
		b, err := js.BuildServer(a, e.Cfg.Test, apps...)
		if err != nil {
			return nil, nil, nil, err
		}
		bundles = append(bundles, b)
	}
	bundles, err := js.OrderByImports(bundles)
	if err != nil {
		return nil, nil, nil, err
	}
	pool, err := js.NewPool(e, bundles, e.Cfg.Workers+4, e.Cfg.Test)
	if err != nil {
		return nil, nil, nil, err
	}
	rt, err := pool.Acquire()
	if err != nil {
		pool.Close()
		return nil, nil, nil, err
	}
	raw, err := rt.Meta()
	pool.Release(rt)
	if err != nil {
		pool.Close()
		return nil, nil, nil, err
	}
	var snap Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		pool.Close()
		return nil, nil, nil, fmt.Errorf("meta: %w", err)
	}
	return pool, &snap, bundles, nil
}

// checkImports refuses an app that imports another app's module without
// declaring it in `requires`. The import already works — buildPool loads the
// imported app first — but only `requires` makes that order a stated fact:
// what installs, migrates and extends in dependency order, and what tells a
// reader of ddcore.app.ts that the app does not stand alone.
func checkImports(bundles []*js.Bundle, metas map[string]*AppMeta) error {
	for _, b := range bundles {
		for _, from := range b.Imports {
			m := metas[b.App]
			if m == nil || !slices.Contains(m.Requires, from) {
				return fmt.Errorf("app %s imports a module of app %s: add %q to requires in its ddcore.app.ts", b.App, from, from)
			}
		}
	}
	return nil
}

// checkAppNames refuses a load where an app is registered under a namespace
// other than the one its manifest declares.
//
// js.AppName reads that name out of ddcore.app.ts before the bundle exists, so
// it is a guess; this is the same name after defineApp really ran. Letting the
// two drift apart would rename an app silently — its whitelisted methods, its
// scheduler targets and the module paths recorded in patch history all carry
// the namespace — so the mismatch is a configuration error, not a warning.
func checkAppNames(apps []js.App, snap *Snapshot) error {
	for _, a := range apps {
		am := snap.Apps[a.Name]
		if am == nil || am.Name == "" || am.Name == a.Name {
			continue
		}
		return fmt.Errorf("app in %s declares name %q but was loaded as %q", a.Dir, am.Name, a.Name)
	}
	return nil
}

// orderApps validates `requires` and returns the apps in dependency order.
// Core is always first. An app requiring a missing app, or a cycle, is a
// configuration error and must not lead to installation in inconsistent order.
func orderApps(apps []js.App, metas map[string]*AppMeta) ([]js.App, error) {
	byName := map[string]js.App{}
	for _, a := range apps {
		byName[a.Name] = a
	}
	var out []js.App
	state := map[string]int{} // 0 unvisited, 1 visiting, 2 done
	var visit func(name string, path []string) error
	visit = func(name string, path []string) error {
		switch state[name] {
		case 2:
			return nil
		case 1:
			return fmt.Errorf("circular dependency between apps: %s", strings.Join(append(path, name), " → "))
		}
		state[name] = 1
		if m := metas[name]; m != nil {
			reqs := append([]string(nil), m.Requires...)
			sort.Strings(reqs)
			for _, r := range reqs {
				if _, ok := byName[r]; !ok {
					return fmt.Errorf("app %s requires %s, which is not installed", name, r)
				}
				if err := visit(r, append(path, name)); err != nil {
					return err
				}
			}
		}
		state[name] = 2
		out = append(out, byName[name])
		return nil
	}
	for _, a := range apps {
		if err := visit(a.Name, nil); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func sameAppOrder(a, b []js.App) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name {
			return false
		}
	}
	return true
}

// Load (re)compiles the apps and rebuilds the runtime pool and meta.
func (e *Engine) Load() error {
	st, err := e.buildState()
	if err != nil {
		return err
	}
	// nothing below may fail: the swap installs st's pool, and an error
	// returned after it would leave callers thinking the old state stands
	old := e.cur.Swap(st)
	e.reloadErr.Store(nil)
	if old != nil && old.Pool != nil {
		// runtimes still in use return to the old pool and are discarded there
		old.Pool.Close()
	}
	e.Log.Info("apps loaded", "apps", len(st.Apps), "doctypes", len(st.Meta.DocTypes))
	if s := e.sched.Load(); s != nil {
		// its entries were built from the apps just replaced; without this a
		// scheduler block added or changed by a reload never fires (#23)
		e.StartScheduler(s.ctx)
	}
	return nil
}

// buildState compiles the apps and builds the state Load publishes, without
// publishing it.
func (e *Engine) buildState() (_ *State, err error) {
	apps := append([]js.App{CoreApp()}, e.Cfg.Apps...)
	site, err := e.siteRange()
	if err != nil {
		return nil, err
	}
	pool, snap, bundles, err := e.buildPool(apps)
	if err != nil {
		// apps written for another release may not even compile on this one:
		// the range is the cause, and the error that says what to do
		if _, cerr := checkCoreCompat(&Snapshot{}, site, Version); cerr != nil {
			return nil, cerr
		}
		return nil, err
	}
	// every error return below closes the pool it built
	defer func() {
		if err != nil && pool != nil {
			pool.Close()
		}
	}()
	if err := checkAppNames(apps, snap); err != nil {
		return nil, err
	}
	if skipped, err := checkCoreCompat(snap, site, Version); err != nil {
		return nil, err
	} else if skipped {
		e.Log.Warn("core version is not a release; ddcore ranges are not enforced", "version", Version)
	}
	for _, n := range predatesIDKey(snap, Version) {
		e.Log.Warn("app declares a ddcore range from before 0.17, when the document key became `id`; check its code and patches, then raise the range", "app", n, "ddcore", snap.Apps[n].Ddcore)
	}
	// `requires` is only known after reading metadata: validate and, if the
	// declared order violates dependencies, recompile in correct order.
	ordered, err := orderApps(apps, snap.Apps)
	if err != nil {
		return nil, err
	}
	if err := checkImports(bundles, snap.Apps); err != nil {
		return nil, err
	}
	if !sameAppOrder(apps, ordered) {
		pool.Close()
		apps = ordered
		if pool, snap, _, err = e.buildPool(apps); err != nil {
			return nil, err
		}
	}

	reg := meta.NewRegistry()
	for name, dj := range snap.Doctypes {
		// the tenants' own DocType exists only where there are tenants: a site
		// without tenancy gets no table, no form and no reserved name
		if name == meta.TenantDocType && !e.Cfg.Tenancy {
			continue
		}
		var d meta.DocType
		if err := json.Unmarshal(dj, &d); err != nil {
			return nil, fmt.Errorf("DocType %s: %w", name, err)
		}
		if d.Label == "" {
			d.Label = d.Name
		}
		if err := reg.Add(&d); err != nil {
			return nil, err
		}
	}
	// before the extensions, so the parent Link and `is_group` a tree DocType
	// does not declare itself are ordinary fields by the time anything else
	// looks at them: an extension may relabel them, and the schema planner,
	// the typings and the extractor see them like any other.
	reg.ApplyTrees()
	// likewise `source_doctype` on a virtual DocType (DAT-07).
	reg.ApplyVirtual()
	// before Validate, so a field an extension adds is checked like any other:
	// reserved names, duplicates, a Link that points nowhere.
	graph := meta.Apps{Requires: map[string][]string{}}
	for _, a := range apps {
		graph.Order = append(graph.Order, a.Name)
		if am := snap.Apps[a.Name]; am != nil {
			graph.Requires[a.Name] = am.Requires
		}
	}
	if err := reg.ApplyExtensions(snap.Extensions, graph); err != nil {
		return nil, err
	}
	// before Validate: User.language is a Select whose options are the site's
	// languages, and Validate refuses a Select with no options list.
	i18n, err := LoadI18n(apps, e.Cfg.Lang)
	if err != nil {
		return nil, err
	}
	applyLanguageOptions(reg, i18n)
	// after the extensions, which may add the Table field that makes a child
	// DocType some tenant-owned DocType's; before Validate, which reserves the
	// `tenant` column name.
	reg.ApplyTenancy(e.Cfg.Tenancy)
	appSpace, err := appSpaces(snap.Apps)
	if err != nil {
		return nil, err
	}
	reg.ApplySpaces(appSpace)
	if err := reg.Validate(); err != nil {
		return nil, err
	}
	if err := tenantOnlyFixtures(reg, snap.Apps); err != nil {
		return nil, err
	}
	if err := checkReportFields(reg, snap.Reports); err != nil {
		return nil, err
	}
	if err := checkReportFilters(snap.Reports); err != nil {
		return nil, err
	}
	if err := checkEmailCodeTemplate(e.Cfg.Auth.EmailCode, snap.MailTemplates); err != nil {
		return nil, err
	}
	notifications := make([]js.Notification, 0, len(snap.Notifications))
	for _, name := range sortedNotificationNames(snap.Notifications) {
		rule := snap.Notifications[name]
		if err := rule.ValidateTarget(reg, func(name string) bool { _, ok := snap.MailTemplates[name]; return ok }); err != nil {
			return nil, err
		}
		notifications = append(notifications, rule)
	}
	for _, a := range apps {
		if am, ok := snap.Apps[a.Name]; ok {
			am.Dir = a.Dir
		} else {
			snap.Apps[a.Name] = &AppMeta{Name: a.Name, Title: a.Name, Dir: a.Dir}
		}
		// a form script belongs to the DocType's own app or to one extending
		// it; the desk loads every one of them, and their handlers accumulate
		files := js.ListFiles(a, ".form.ts")
		for _, d := range reg.DocTypes {
			if d.App != a.Name && !containsFold(d.ExtendedBy, a.Name) {
				continue
			}
			if FormScript(files, d) != "" && !containsFold(d.FormApps, a.Name) {
				d.FormApps = append(d.FormApps, a.Name)
			}
		}
	}
	// the runtimes loaded their own app's meta; hand them the merged one, so
	// `ddcore.getMeta` in TS sees what the database and the desk see
	merged, err := mergedMeta(reg)
	if err != nil {
		return nil, err
	}
	if err := pool.SetMeta(merged); err != nil {
		return nil, err
	}
	wl := map[string]map[string]any{}
	for _, w := range snap.Whitelisted {
		wl[w.Path] = w.Opts
	}
	for _, name := range sortedWorkflowNames(snap.Workflows) {
		if err := snap.Workflows[name].ValidateTarget(reg); err != nil {
			return nil, err
		}
	}
	workflows := make(map[string]*js.Workflow, len(snap.Workflows))
	workflowsByDocType := make(map[string]*js.Workflow, len(snap.Workflows))
	for k := range snap.Workflows {
		wf := snap.Workflows[k]
		// the state is shown to, and moved by, everyone the workflow serves
		if d, ok := reg.Get(wf.Doctype); ok {
			if f := d.Field(wf.StateField); f != nil && f.Permlevel > 0 {
				return nil, fmt.Errorf("workflow %q: state field %q has permlevel %d; it must be permlevel 0", wf.Name, wf.StateField, f.Permlevel)
			}
		}
		workflows[k] = &wf
		if wf.Doctype != "" {
			workflowsByDocType[wf.Doctype] = &wf
		}
	}
	portals := make(map[string]Portal, len(snap.Portals))
	for _, name := range sortedPortalNames(snap.Portals) {
		p := snap.Portals[name]
		if err := p.ValidateTarget(reg, wl); err != nil {
			return nil, err
		}
		for _, other := range portals {
			if other.Slug() == p.Slug() {
				return nil, fmt.Errorf("portal %q: its URL name %q is taken by portal %q", p.Name, p.Slug(), other.Name)
			}
		}
		portals[name] = p
	}
	// two names the Desk would write as one path segment
	for _, c := range []struct {
		kind  string
		names []string
	}{{"doctype", reg.Names()}, {"workspace", mapNames(snap.Workspaces)}, {"report", mapNames(snap.Reports)}} {
		if err := routeNameClash(c.kind, c.names); err != nil {
			return nil, err
		}
	}
	if err := workspaceSpaceError(snap.Workspaces); err != nil {
		return nil, err
	}
	if err := iconError(reg, snap.Workspaces); err != nil {
		return nil, err
	}
	if err := deskLinksError((&State{Apps: apps}).AppOrder(), snap); err != nil {
		return nil, err
	}
	www, err := buildWWW(apps, snap)
	if err != nil {
		return nil, err
	}
	credentials, err := buildCredentialProviders(apps, snap, reg, e.Cfg.OIDC)
	if err != nil {
		return nil, err
	}
	brand, err := buildBrand(apps, snap)
	if err != nil {
		return nil, err
	}
	return &State{
		Title:             e.Cfg.SiteTitle,
		Portals:           portals,
		Notifications:     notifications,
		Workflows:         workflows,
		WorkflowByDocType: workflowsByDocType,
		Meta:              reg,
		Snap:              snap,
		Apps:              apps,
		Pool:              pool,
		I18n:              i18n,
		Loaded:            time.Now(),
		whitelisted:       wl,
		www:               www,
		credentials:       credentials,
		Branding:          brand,
	}, nil
}

// WorkflowFor returns the workflow defined for the given doctype, or nil if none.
func (s *State) WorkflowFor(doctype string) *js.Workflow {
	if s == nil || s.WorkflowByDocType == nil {
		return nil
	}
	return s.WorkflowByDocType[doctype]
}

// mergedMeta is the JSON of every DocType an extension touched, keyed by name:
// what the runtimes have to replace to agree with Go about the meta.
func mergedMeta(reg *meta.Registry) (map[string]json.RawMessage, error) {
	out := map[string]json.RawMessage{}
	for name, d := range reg.DocTypes {
		if len(d.ExtendedBy) == 0 {
			continue
		}
		b, err := json.Marshal(d)
		if err != nil {
			return nil, fmt.Errorf("DocType %s: %w", name, err)
		}
		out[name] = b
	}
	return out, nil
}

// AppOrder returns app names in load order.
func (s *State) AppOrder() []string {
	var out []string
	for _, a := range s.Apps {
		out = append(out, a.Name)
	}
	return out
}

// brandApps is the order in which the apps get to say what the site is: its
// name, the workspace it opens on, its mark. The core never does. An app that
// another installed app `requires` is a library, and it always loads before the
// app that needs it — so load order alone would hand the site to the library.
// The apps nobody requires come first, in load order, and the required ones
// after them, so a site made only of libraries still gets a name.
func (s *State) brandApps() []*AppMeta {
	required := map[string]bool{}
	for _, a := range s.Apps {
		if m := s.Snap.Apps[a.Name]; m != nil {
			for _, r := range m.Requires {
				required[r] = true
			}
		}
	}
	var own, libs []*AppMeta
	for _, a := range s.Apps {
		m := s.Snap.Apps[a.Name]
		if m == nil || a.Name == "core" {
			continue
		}
		if required[a.Name] {
			libs = append(libs, m)
		} else {
			own = append(own, m)
		}
	}
	return append(own, libs...)
}

// SiteTitle is what the site is called wherever a person is told: the sidebar's
// heading, the browser tab, a recovery e-mail, the health report. It is the
// `title` ddcore.json declares, for a site that wants a name of its own;
// without one, the title of the first app in brandApps order — the site's own
// app, not a library it requires — and the core's own title when there is no
// other app.
//
// It is resolved here, once, rather than by each reader: the name has to be the
// same word in the desk, in the mail and in /health, and two derivations that
// "should" agree is the bug nobody finds. The value is a catalogue key, like any
// label; the caller translates it into the language of whoever is reading.
func (s *State) SiteTitle() string {
	if s.Title != "" {
		return s.Title
	}
	for _, m := range s.brandApps() {
		if m.Title != "" {
			return m.Title
		}
	}
	if m := s.Snap.Apps["core"]; m != nil {
		return m.Title
	}
	return ""
}

// SiteDesk is the site-wide value of a `desk` key that only one app can decide
// — `home`, `logo` — picked the way SiteTitle picks the name, so the mark and
// the landing workspace belong to the same app the heading names whenever that
// app declares them.
//
// The first app that declares the key decides, whatever form its value takes:
// an app whose `logo` is an image (#128) has no letter, and a library's letter
// must not stand in for it.
func (s *State) SiteDesk(key string) string {
	for _, m := range s.brandApps() {
		v, ok := m.Desk[key]
		if !ok || v == nil || v == "" {
			continue
		}
		str, _ := v.(string)
		return str
	}
	return ""
}

func (s *State) App(name string) js.App {
	for _, a := range s.Apps {
		if a.Name == name {
			return a
		}
	}
	return js.App{}
}

func (s *State) Whitelisted(path string) (map[string]any, bool) {
	o, ok := s.whitelisted[path]
	return o, ok
}

func (s *State) WhitelistedPaths() []string {
	var out []string
	for p := range s.whitelisted {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func (s *State) DocType(name string) (*meta.DocType, error) {
	d, ok := s.Meta.Get(name)
	if !ok {
		return nil, cerr.NotFound("DocType {0} does not exist", name)
	}
	return d, nil
}

// ------------------------------------------------------------------ context

type Message struct {
	Message   string `json:"message"`
	Title     string `json:"title,omitempty"`
	Indicator string `json:"indicator,omitempty"`
	Alert     bool   `json:"alert,omitempty"`
}

// Ctx is one unit of work: a user, a transaction and (lazily) a JS runtime.
type Ctx struct {
	E *Engine
	// St is the engine state captured when the ctx was created: meta, pool, and
	// translations do not change in the middle of a request, even with reload (B08).
	St   *State
	Ctx  context.Context
	User string
	// Tenant is the space this ctx works in on a site with tenancy: a
	// tenant's id, or empty for the platform space. runOnce resolves it from
	// the user (and from WithTenant, for the platform's own users) and
	// confines the transaction to it; see tenancy.go.
	Tenant   string
	Lang     string
	Tx       pgx.Tx
	Request  map[string]any
	Messages []Message
	Flags    map[string]any
	// Sid is the session this request arrived on, and is deliberately not in
	// Request: Request crosses into TS as ddcore.session.request, and a raw
	// sid is a bearer token. App code gets only TokenHandle(Sid), which is
	// enough to mark "this is the session you are using" and useless to steal.
	Sid string
	// ReqID ties this unit of work to the access log line, the Error Log row
	// and the X-Request-Id the caller saw. It is the opposite of Sid: safe to
	// show, and useless to anyone who cannot already read the logs. Empty when
	// no request is behind the work — a migration, a test, a CLI command.
	ReqID string
	// ImpersonatedBy is the administrator whose session works as User, from
	// WithImpersonator; empty when nobody is impersonating. Audit events and
	// Versions carry it as impersonated_by.
	ImpersonatedBy string

	roles        []string
	userPerms    []UserPerm
	shares       []DocShare
	sharesLoaded bool
	sharesDirty  bool
	rt           *js.Runtime
	savepoint    int
	roSavepoint  int
	// scopeAncestors memoises a tree value's ancestors while a User Permission
	// scope is being checked row by row (DAT-07).
	scopeAncestors map[string][]string
	afterCommit    []func()
	// afterRollback undoes what the transaction cannot: bytes written to
	// the store for a File row that is never committed.
	afterRollback []func()
	// txOwner is the ctx that began the transaction a user ctx borrows; its
	// afterRollback is the one runOnce drains.
	txOwner *Ctx
	// rollbackMarks is len(afterRollback) at each Begin, so RollbackTo undoes
	// only what its savepoint saw.
	rollbackMarks []int
	// savepoints is the stack of open savepoints of the transaction, on the
	// ctx that owns it, so a ctx borrowing the transaction nests under them.
	savepoints []savepointMark
	// deleting are the documents whose delete is under way, on the ctx that
	// owns the transaction: a cascade that leads back to one stops there.
	deleting             map[deleteKey]int
	inWorkflowTransition bool
	// workflowAction is the transition being saved, for the notifications of
	// that document's write (#151)
	workflowAction *WorkflowAction
	// portal puts the request in portal mode (OPS-10); a Website User is in it
	// regardless. userType and portalIdent memoise what that mode reads.
	portal      bool
	userType    string
	portalIdent map[string][]Doc
	// asUserParent is the ctx that ddcore.runAs, or a test's ddcore.test.asUser,
	// switched away from.
	asUserParent *Ctx
	// tenantParent is the ctx that entered the tenant this one works in.
	tenantParent *Ctx
	// testTenant is the scratch tenant a `ddcore test` run created, and
	// testTenantApps the apps whose tests run inside it (#107). Only the run's
	// root ctx holds them; the rest reach it through owner().
	testTenant     string
	testTenantApps map[string]bool
	// sourceTenant is the tenant whose server code this platform-space ctx
	// writes for: a DocType tenants reach through server code only (#108).
	// Its Version and audit rows say so.
	sourceTenant string
	// system lifts the ctx out of row-level security for its whole
	// transaction; only RunSystem and Migrate set it.
	system bool
	// confinedNow is whether a system ctx is inside confined(): its
	// transaction holds the confined role until confined returns.
	confinedNow bool
	// migrating is whether this ctx's transaction is a migration's. Only the
	// root ctx holds it; the ctxs that borrow the transaction reach it through
	// owner(). A side lookup on another connection would wait for the locks
	// the migration's DDL holds until it commits, so inside one those lookups
	// read on the transaction (#111).
	migrating bool
	// spaced is whether Tenant was decided already, by a parent ctx that
	// shares its transaction; runOnce resolves it otherwise.
	spaced bool
	// rtLent is whether rt belongs to a ctx further up the stack, lent for
	// one write (an Error Log row): release leaves it to its owner.
	rtLent bool
}

func (e *Engine) NewCtx(ctx context.Context, user string) *Ctx {
	if user == "" {
		user = "Guest"
	}
	// ReqID is read from the context rather than passed in: every caller that
	// has a request already carries it there, and deriving it here means no
	// entry point can forget to correlate.
	// Tenant is what ctx names until a transaction settles it: enough for the
	// few reads a ctx makes before it has one.
	tenant, _ := TenantFrom(ctx)
	return &Ctx{E: e, St: e.Current(), Ctx: ctx, User: user, Tenant: tenant, Lang: e.Cfg.Lang, ReqID: RequestIDFrom(ctx),
		ImpersonatedBy: ImpersonatorFrom(ctx), Flags: map[string]any{}}
}

// Run executes fn inside a transaction with a fresh Ctx; commits on success.
func (e *Engine) Run(ctx context.Context, user string, fn func(c *Ctx) error) (err error) {
	c := e.NewCtx(ctx, user)
	return c.Run(fn)
}

func (c *Ctx) Run(fn func(c *Ctx) error) error {
	flags := maps.Clone(c.Flags)
	err := c.runOnce(fn)
	if !db.StaleCachedPlan(err) {
		return err
	}
	// A migration changed a table under statements this pool prepared before
	// it — in another process, or this one's reset raced the request. pgx drops
	// only the statement that failed, on the connection it failed on, so every
	// other connection would fail the same way once; closing them all makes
	// this the only request that notices. The failed statement aborted the
	// transaction, so what is retried is the whole of it, from a clean ctx.
	c.E.Log.Warn("prepared statement outlived a schema change; retrying the transaction", "err", err)
	c.E.DB.Pool.Reset()
	if c.E.DB.Sys != c.E.DB.Pool {
		c.E.DB.Sys.Reset()
	}
	c.Tx = nil
	c.Messages = nil
	c.Flags = flags
	c.shares, c.sharesLoaded, c.sharesDirty = nil, false, false
	c.savepoint, c.roSavepoint = 0, 0
	c.scopeAncestors = nil
	c.afterCommit = nil
	c.afterRollback = nil
	c.savepoints = nil
	c.inWorkflowTransition = false
	c.workflowAction = nil
	return c.runOnce(fn)
}

func (c *Ctx) runOnce(fn func(c *Ctx) error) (err error) {
	tx, err := c.E.DB.Pool.Begin(c.Ctx)
	if err != nil {
		return err
	}
	c.Tx = tx
	if err := c.enterSpace(); err != nil {
		tx.Rollback(c.Ctx)
		c.Tx = nil
		return err
	}
	done := false
	defer func() {
		// Also covers panics and runtime.Goexit (t.Fatal inside fn).
		if !done {
			tx.Rollback(c.Ctx)
			c.release()
			c.rolledBack()
		}
	}()
	err = fn(c)
	if err != nil {
		tx.Rollback(c.Ctx)
		c.release()
		done = true
		c.rolledBack()
		return err
	}
	committed := false
	if c.Flags["rollback"] == true {
		err = tx.Rollback(c.Ctx)
	} else {
		err = tx.Commit(c.Ctx)
		committed = err == nil
	}
	c.release()
	done = true
	// afterCommit callbacks only run when an actual commit occurred: an
	// explicit rollback must not publish events for changes that never happened.
	if committed {
		for _, f := range c.afterCommit {
			f()
		}
		c.afterRollback = nil
	} else {
		c.rolledBack()
	}
	c.afterCommit = nil
	return err
}

// rolledBack runs the afterRollback callbacks, newest first, and forgets them.
func (c *Ctx) rolledBack() {
	fns := c.afterRollback
	c.afterRollback = nil
	c.afterCommit = nil
	for i := len(fns) - 1; i >= 0; i-- {
		fns[i]()
	}
}

func (c *Ctx) release() {
	if c.rt != nil && !c.rtLent {
		// returns to the pool that created the VM, not the current pool (B08)
		c.rt.Release()
		c.rt = nil
	}
}

// RT returns the JS runtime bound to this ctx.
func (c *Ctx) RT() (*js.Runtime, error) {
	if c.rt == nil {
		rt, err := c.St.Pool.Acquire()
		if err != nil {
			return nil, err
		}
		rt.Ctx = c
		rt.SetLang(c.Lang)
		c.rt = rt
	}
	return c.rt, nil
}

// AfterCommit runs f once the transaction commits. Like AfterRollback, it
// registers on the ctx that owns the transaction: a ctx acting as another user
// shares it, and only the owner's list is run at commit.
func (c *Ctx) AfterCommit(f func()) {
	o := c.owner()
	o.afterCommit = append(o.afterCommit, f)
}

// AfterRollback runs f if the transaction, or the savepoint f was registered
// in, is rolled back. Without a transaction there is nothing to roll back and
// f never runs.
func (c *Ctx) AfterRollback(f func()) {
	if c.Tx != nil {
		o := c.owner()
		o.afterRollback = append(o.afterRollback, f)
	}
}

func (c *Ctx) owner() *Ctx {
	if c.txOwner != nil {
		return c.txOwner
	}
	return c
}

func (c *Ctx) Q() db.Querier {
	if c.Tx != nil {
		return c.Tx
	}
	// without a transaction, single statements in the ctx's space
	if c.Tenant != "" {
		return c.space()
	}
	return c.E.DB.Pool
}

func (c *Ctx) IgnorePermissions() bool { return c.Flags["ignorePermissions"] == true }

// WithIgnorePermissions runs fn with permission checks disabled.
func (c *Ctx) WithIgnorePermissions(fn func() error) error {
	old := c.Flags["ignorePermissions"]
	c.Flags["ignorePermissions"] = true
	defer func() { c.Flags["ignorePermissions"] = old }()
	return fn()
}

// WorkflowFor returns the workflow defined for the given doctype, or nil if none.
func (c *Ctx) WorkflowFor(doctype string) *js.Workflow {
	if c == nil || c.St == nil {
		return nil
	}
	return c.St.WorkflowFor(doctype)
}

// WithWorkflowTransition runs fn with inWorkflowTransition set to true.
func (c *Ctx) WithWorkflowTransition(fn func() error) error {
	old := c.inWorkflowTransition
	c.inWorkflowTransition = true
	defer func() { c.inWorkflowTransition = old }()
	return fn()
}

func (c *Ctx) Msgprint(m Message) { c.Messages = append(c.Messages, m) }

// T translates a string.
func (c *Ctx) T(s string, args ...any) string { return c.St.I18n.T(c.Lang, s, args...) }

// Now is the current instant in the site's timezone. The instant is the same
// everywhere; what the site's zone decides is which wall clock it is read on,
// and that is what an app means when it asks the framework what time it is.
func (c *Ctx) Now() time.Time { return time.Now().In(c.E.Location()) }

// Today is the current civil date in the *site's* timezone, not the process's.
// It is the same day the desk calls today, which is what makes a comparison
// like `due_date < today()` give one answer on both sides of the wire.
func (c *Ctx) Today() string { return time.Now().In(c.E.Location()).Format("2006-01-02") }

// CurrencyPrecision is how many decimal places a Currency value is rounded to
// on this site: the currency's own minor unit (2 for USD, 0 for JPY), unless
// ddcore.json overrides it.
func (e *Engine) CurrencyPrecision() int {
	if e.Cfg.CurrencyPrecision != nil {
		return *e.Cfg.CurrencyPrecision
	}
	return num.MinorUnits(e.Cfg.Currency)
}

// castOpts are everything castValue needs that is a property of the site
// rather than of the request. Resolved once: castAll runs per field per row per
// save, and re-deriving a timezone and an ISO minor unit inside that loop is a
// cost an import would feel.
func (e *Engine) castOpts() castOpts {
	e.castOnce.Do(func() {
		e.casts = castOpts{loc: e.Location(), currencyPrec: e.CurrencyPrecision(), rounding: e.Cfg.Rounding}
	})
	return e.casts
}

// Location is the site's timezone, resolved once. An unloadable zone name
// falls back to UTC rather than to the machine's local time: where a server
// happens to be running is not a business fact.
func (e *Engine) Location() *time.Location {
	e.locOnce.Do(func() {
		loc, err := time.LoadLocation(e.Cfg.Timezone)
		if err != nil {
			e.Log.Warn("unknown timezone, falling back to UTC", "timezone", e.Cfg.Timezone, "err", err)
			loc = time.UTC
		}
		e.loc = loc
	})
	return e.loc
}

// Savepoint helpers used by tests.
func (c *Ctx) Begin() error {
	c.rollbackMarks = append(c.rollbackMarks, len(c.owner().afterRollback))
	c.savepoint++
	_, err := c.Tx.Exec(c.Ctx, fmt.Sprintf("SAVEPOINT sp%d", c.savepoint))
	return err
}

func (c *Ctx) RollbackTo() error {
	if c.savepoint == 0 {
		return nil
	}
	_, err := c.Tx.Exec(c.Ctx, fmt.Sprintf("ROLLBACK TO SAVEPOINT sp%d", c.savepoint))
	c.savepoint--
	// the rollback took back any change of space made since the savepoint
	if err == nil {
		err = c.applySpace()
	}
	if n := len(c.rollbackMarks); n > 0 {
		o, mark := c.owner(), c.rollbackMarks[n-1]
		c.rollbackMarks = c.rollbackMarks[:n-1]
		undo := o.afterRollback[mark:]
		o.afterRollback = o.afterRollback[:mark]
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
	}
	return err
}

// WithSavepoint runs fn inside a savepoint of the current transaction. When fn
// fails, its writes, messages, cached documents and after-commit callbacks are
// undone and the transaction stays usable, so a best-effort side effect can
// fail without taking the caller's work down with it.
func (c *Ctx) WithSavepoint(fn func() error) error {
	if c.Tx == nil {
		return fn()
	}
	if err := c.SavepointBegin(); err != nil {
		return err
	}
	if err := fn(); err != nil {
		if rbErr := c.SavepointRollback(); rbErr != nil {
			c.E.Log.Warn("could not roll back to savepoint", "err", rbErr)
		}
		return err
	}
	return c.SavepointRelease()
}

// BestEffort runs a side effect in a savepoint: a failure is rolled back and
// logged as "<what> failed" with kv, and the caller's work still commits.
func (c *Ctx) BestEffort(what string, kv []any, fn func() error) {
	if err := c.WithSavepoint(fn); err != nil {
		c.E.Log.Warn(what+" failed", append(kv, "err", err)...)
	}
}

// AddTimelineComment records a Workflow comment, written as plain text, on a document.
func (c *Ctx) AddTimelineComment(doctype, id, text string, opts SaveOpts) error {
	comment, err := c.NewDoc("Comment", Doc{
		"comment_type":      "Workflow",
		"reference_doctype": doctype,
		"reference_id":      id,
		"content":           richtext.FromPlainText(text),
	})
	if err != nil {
		return err
	}
	_, err = c.Insert(comment, opts)
	return err
}

// savepointMark is what the transaction held when a savepoint began, so that
// rolling back to it undoes only what came after.
type savepointMark struct {
	name                                 string
	ctx                                  *Ctx
	afterCommit, afterRollback, messages int
}

// SavepointBegin opens a savepoint of the current transaction, the first half
// of WithSavepoint and of ddcore.db.savepoint. The bridge between TS and Go
// carries JSON only, so the TS side brackets its block with this and either
// SavepointRelease or SavepointRollback, as runAs does with enter and exit.
func (c *Ctx) SavepointBegin() error {
	if c.Tx == nil {
		return cerr.Validation("ddcore.db.savepoint requires a transaction")
	}
	o := c.owner()
	// named by depth on the owner, which every ctx borrowing the transaction
	// shares: unique while nested, and apart from the ddcore_ro savepoints of
	// read-only SQL and the test helpers' sp savepoints
	name := fmt.Sprintf("ddcore_sp%d", len(o.savepoints)+1)
	if _, err := c.Tx.Exec(c.Ctx, "SAVEPOINT "+name); err != nil {
		return err
	}
	o.savepoints = append(o.savepoints, savepointMark{name: name, ctx: c,
		afterCommit: len(o.afterCommit), afterRollback: len(o.afterRollback), messages: len(c.Messages)})
	return nil
}

// popSavepoint takes the innermost savepoint off the stack.
func (c *Ctx) popSavepoint() (savepointMark, error) {
	o := c.owner()
	n := len(o.savepoints)
	if n == 0 {
		return savepointMark{}, cerr.Internal("no savepoint is open")
	}
	m := o.savepoints[n-1]
	o.savepoints = o.savepoints[:n-1]
	return m, nil
}

// SavepointRelease keeps what the innermost savepoint's block did, as part of
// the enclosing transaction.
func (c *Ctx) SavepointRelease() error {
	m, err := c.popSavepoint()
	if err != nil {
		return err
	}
	_, err = c.Tx.Exec(c.Ctx, "RELEASE SAVEPOINT "+m.name)
	return err
}

// SavepointRollback undoes the innermost savepoint's block and leaves the
// transaction usable: the writes, and with them the change of space, go back
// to the savepoint; the block's after-commit callbacks (events, cache
// invalidations) and messages are dropped, its after-rollback undos run, and
// what this ctx memoised from the database is read again.
func (c *Ctx) SavepointRollback() error {
	m, err := c.popSavepoint()
	if err != nil {
		return err
	}
	_, err = c.Tx.Exec(c.Ctx, "ROLLBACK TO SAVEPOINT "+m.name)
	if err == nil {
		if _, relErr := c.Tx.Exec(c.Ctx, "RELEASE SAVEPOINT "+m.name); relErr != nil {
			c.E.Log.Warn("could not release savepoint", "savepoint", m.name, "err", relErr)
		}
		if spErr := c.applySpace(); spErr != nil {
			c.E.Log.Warn("could not restore the tenant after a savepoint", "savepoint", m.name, "err", spErr)
		}
	}
	o := c.owner()
	if m.afterCommit <= len(o.afterCommit) {
		o.afterCommit = o.afterCommit[:m.afterCommit]
	}
	if m.afterRollback <= len(o.afterRollback) {
		undo := o.afterRollback[m.afterRollback:]
		o.afterRollback = o.afterRollback[:m.afterRollback]
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
	}
	if m.messages <= len(m.ctx.Messages) {
		m.ctx.Messages = m.ctx.Messages[:m.messages]
	}
	for _, x := range []*Ctx{c, m.ctx} {
		// a share written in the block may be in the memo; read past the
		// process cache, which the dropped invalidation never reached
		x.sharesLoaded, x.sharesDirty = false, true
	}
	return err
}

// ---------------------------------------------------------------- app files

// AppDir returns the directory of an app (for reading form scripts etc.).
func (e *Engine) AppDir(name string) string {
	return e.Current().App(name).Dir
}

// RunTests executes the app tests inside one rolled-back transaction.
// WithLocalFiles is the configuration with its uploads on the local disk under
// dir, whatever storage the site configures. The test runners (`ddcore test`,
// the MCP run_tests) hand it a temporary directory: a test's files go nowhere
// near the site's bucket, where each one cost a round trip and outlived the
// transaction the test rolled back (#174).
func (c Config) WithLocalFiles(dir string) Config {
	c.Storage = config.Storage{Backend: config.StorageLocal}
	c.DataDir = dir
	return c
}

func (e *Engine) RunTests(ctx context.Context, filter, app string) ([]js.TestResult, error) {
	if !e.Cfg.Test {
		return nil, fmt.Errorf("the engine was not loaded in test mode")
	}
	var out []js.TestResult
	err := e.Run(ctx, "Admin", func(c *Ctx) error {
		c.Flags["rollback"] = true
		// Tests run in the source language, whatever the site is set to. An
		// assertion is about a message's *key*; making it depend on
		// ddcore.json:lang means flipping the site language breaks the suite,
		// which is exactly what it did.
		c.Lang = "en"
		rt, err := c.RT()
		if err != nil {
			return err
		}
		if err := c.createTestTenant(app); err != nil {
			return err
		}
		out, err = rt.RunTests(filter, app)
		return err
	})
	return out, err
}

// TestSpace is where the app's tests run on a site with tenancy: its
// `tests.space`, or "tenant" for an app whose DocTypes live inside a tenant.
func (a *AppMeta) TestSpace() string {
	if a.Tests.Space != "" {
		return a.Tests.Space
	}
	if a.Space == meta.SpaceTenant {
		return SpaceTenant
	}
	return SpacePlatform
}

// Eval runs a TS snippet as Admin; returns its JSON result and logs.
func (e *Engine) Eval(ctx context.Context, code string, commit bool) (json.RawMessage, []string, error) {
	var out json.RawMessage
	var logs []string
	err := e.Run(ctx, "Admin", func(c *Ctx) error {
		c.Flags["rollback"] = !commit
		c.Flags["captureLogs"] = true
		c.Flags["logs"] = []string{}
		rt, err := c.RT()
		if err != nil {
			return err
		}
		out, err = rt.Eval(code)
		logs, _ = c.Flags["logs"].([]string)
		return err
	})
	return out, logs, err
}

func sortedWorkflowNames(workflows map[string]js.Workflow) []string {
	names := make([]string, 0, len(workflows))
	for name := range workflows {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func sortedNotificationNames(rules map[string]js.Notification) []string {
	names := make([]string, 0, len(rules))
	for name := range rules {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// checkReportFields refuses a Report field whose report does not exist. The
// Registry cannot tell: reports live in the JS registry, not the meta.
func checkReportFields(reg *meta.Registry, reports map[string]map[string]any) error {
	var errs []string
	for _, d := range reg.DocTypes {
		for _, f := range d.Fields {
			if f.Fieldtype != "Report" || f.OptionsString() == "" {
				continue
			}
			if _, ok := reports[f.OptionsString()]; !ok {
				errs = append(errs, fmt.Sprintf("%s: field %q points at report %q, which does not exist", d.Name, f.Fieldname, f.OptionsString()))
			}
		}
	}
	if len(errs) == 0 {
		return nil
	}
	sort.Strings(errs)
	return fmt.Errorf("invalid meta:\n  %s", strings.Join(errs, "\n  "))
}

// checkReportFilters refuses a report filter whose `placement` or `descriptionPlacement` the
// report page does not know: a typo would otherwise leave the filter, or its description, where
// it was without a word.
func checkReportFilters(reports map[string]map[string]any) error {
	var errs []string
	for name, rep := range reports {
		filters, _ := rep["filters"].([]any)
		for _, raw := range filters {
			f, _ := raw.(map[string]any)
			if p, ok := f["placement"]; ok && p != nil && p != "table" {
				errs = append(errs, fmt.Sprintf("report %q: filter %q has placement %v; the only placement is \"table\"", name, f["fieldname"], p))
			}
			if p, ok := f["descriptionPlacement"]; ok && p != nil {
				if s, isStr := p.(string); !isStr || !meta.ValidDescriptionPlacement(s) {
					errs = append(errs, fmt.Sprintf("report %q: filter %q has descriptionPlacement %v; it must be \"below\" or \"tooltip\"", name, f["fieldname"], p))
				}
			}
		}
	}
	if len(errs) == 0 {
		return nil
	}
	sort.Strings(errs)
	return fmt.Errorf("invalid meta:\n  %s", strings.Join(errs, "\n  "))
}

// checkEmailCodeTemplate holds the template a sign-in code is mailed with to
// what the core's own is: it exists and is sensitive, since its arguments
// sign the reader in (#180).
func checkEmailCodeTemplate(pol config.EmailCodePolicy, templates map[string]MailTemplate) error {
	if !pol.Enabled {
		return nil
	}
	name := pol.MailTemplate()
	t, ok := templates[name]
	switch {
	case !ok:
		return fmt.Errorf("auth.emailCode.template: no mail template %q is declared", name)
	case !t.Sensitive:
		return fmt.Errorf("auth.emailCode.template: %q (%s) must be declared sensitive: true, since it mails a sign-in code", name, t.SourceFile)
	}
	return nil
}
