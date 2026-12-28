package db

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/jrvidotti/ddcore/internal/meta"
)

// InternalSchema are the framework tables that are not DocTypes.
var InternalSchema = `
CREATE TABLE IF NOT EXISTS ddcore_notification (
  id text PRIMARY KEY, rule text NOT NULL, recipient text NOT NULL,
  reference_doctype text NOT NULL, reference_id text NOT NULL, identity text NOT NULL,
  title text NOT NULL DEFAULT '', message text NOT NULL DEFAULT '', desk boolean NOT NULL,
  read boolean NOT NULL DEFAULT false, creation timestamptz NOT NULL DEFAULT clock_timestamp(),
  email_delivery text,
  UNIQUE(rule, reference_doctype, reference_id, recipient, identity));
DROP INDEX IF EXISTS ddcore_notification_inbox;
CREATE INDEX IF NOT EXISTS ddcore_notification_inbox_unread_first ON ddcore_notification(recipient, read, creation DESC, id DESC) WHERE desk;
CREATE TABLE IF NOT EXISTS ddcore_notification_due (
  rule text NOT NULL, reference_doctype text NOT NULL, reference_id text NOT NULL, due timestamptz NOT NULL,
  PRIMARY KEY (rule, reference_doctype, reference_id, due));
CREATE INDEX IF NOT EXISTS ddcore_notification_email ON ddcore_notification(email_delivery) WHERE email_delivery IS NOT NULL;
ALTER TABLE ddcore_notification ADD COLUMN IF NOT EXISTS resolved timestamptz;
ALTER TABLE ddcore_notification ADD COLUMN IF NOT EXISTS url text NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS ddcore_session (
  sid text PRIMARY KEY, "user" text NOT NULL, created timestamptz NOT NULL DEFAULT now(),
  last_seen timestamptz NOT NULL DEFAULT now(), expires timestamptz NOT NULL, data jsonb);
ALTER TABLE ddcore_session ADD COLUMN IF NOT EXISTS ip text;
ALTER TABLE ddcore_session ADD COLUMN IF NOT EXISTS user_agent text;
CREATE INDEX IF NOT EXISTS ddcore_session_user ON ddcore_session("user");
CREATE INDEX IF NOT EXISTS ddcore_session_expires ON ddcore_session(expires);
CREATE TABLE IF NOT EXISTS ddcore_series (prefix text PRIMARY KEY, current bigint NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS ddcore_job (
  id bigserial PRIMARY KEY, method text NOT NULL, args jsonb, queue text NOT NULL DEFAULT 'default',
  status text NOT NULL DEFAULT 'queued', "user" text, enqueued timestamptz NOT NULL DEFAULT now(),
  run_after timestamptz NOT NULL DEFAULT now(), started timestamptz, finished timestamptz,
  attempts int NOT NULL DEFAULT 0, max_attempts int NOT NULL DEFAULT 3, error text, result jsonb);
ALTER TABLE ddcore_job ADD COLUMN IF NOT EXISTS lease_until timestamptz;
ALTER TABLE ddcore_job ADD COLUMN IF NOT EXISTS timeout_seconds int NOT NULL DEFAULT 300;
ALTER TABLE ddcore_job ADD COLUMN IF NOT EXISTS request_id text;
ALTER TABLE ddcore_job ADD COLUMN IF NOT EXISTS cancel_requested timestamptz;
ALTER TABLE ddcore_job ADD COLUMN IF NOT EXISTS cancelled_by text;
ALTER TABLE ddcore_job ADD COLUMN IF NOT EXISTS retry_of bigint;
ALTER TABLE ddcore_job ADD COLUMN IF NOT EXISTS retried_as bigint;
ALTER TABLE ddcore_job ADD COLUMN IF NOT EXISTS backoff text NOT NULL DEFAULT 'fixed';
-- Lifecycle callbacks: method paths run in transactions of their own, so a
-- document can show that its job is running, or that it failed.
ALTER TABLE ddcore_job ADD COLUMN IF NOT EXISTS on_start text;
ALTER TABLE ddcore_job ADD COLUMN IF NOT EXISTS on_failure text;
-- Dedup key of enqueue's uniqueKey option: while a job with the key is queued,
-- another enqueue with the same key is a no-op.
ALTER TABLE ddcore_job ADD COLUMN IF NOT EXISTS unique_key text;
-- The user a job acts as, from enqueue's runAs option. NULL is a job that runs
-- as "user" with permissions ignored.
ALTER TABLE ddcore_job ADD COLUMN IF NOT EXISTS run_as text;
-- How many times a worker began the job, a run that was given back included.
-- attempts is what retries are counted in, and a give-back returns it; this
-- never goes down, so a job can tell a second run from its first.
ALTER TABLE ddcore_job ADD COLUMN IF NOT EXISTS starts int NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS ddcore_job_status ON ddcore_job(status, run_after);
CREATE INDEX IF NOT EXISTS ddcore_job_lease ON ddcore_job(status, lease_until);
-- The retention sweep and the administrative list both read by status and age;
-- one index serves both. Every index here is also paid on each lease renewal
-- and each status transition, so the set stays deliberately small.
CREATE INDEX IF NOT EXISTS ddcore_job_retention ON ddcore_job(status, finished);
-- Partial: jobs the scheduler enqueued have no request behind them and would
-- otherwise dominate the index.
CREATE INDEX IF NOT EXISTS ddcore_job_request ON ddcore_job(request_id) WHERE request_id IS NOT NULL;
-- Partial on queued rows only: a claimed job frees its key, so work arriving
-- while it runs queues a new job instead of being lost. The index is tiny and
-- only touched when a keyed job enters or leaves the queue.
CREATE UNIQUE INDEX IF NOT EXISTS ddcore_job_unique ON ddcore_job(unique_key)
  WHERE unique_key IS NOT NULL AND status = 'queued';
CREATE TABLE IF NOT EXISTS ddcore_patch (app text NOT NULL, name text NOT NULL, executed timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(app, name));
CREATE TABLE IF NOT EXISTS ddcore_migration (id bigserial PRIMARY KEY, executed timestamptz NOT NULL DEFAULT now(), ddl text NOT NULL);
CREATE TABLE IF NOT EXISTS ddcore_installed_app (app text PRIMARY KEY, installed timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS ddcore_rename (
  kind text NOT NULL, doctype text NOT NULL, old_name text NOT NULL, new_name text NOT NULL,
  executed timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(kind, doctype, old_name));
CREATE TABLE IF NOT EXISTS ddcore_default (
  "user" text NOT NULL, key text NOT NULL, value jsonb, PRIMARY KEY("user", key));
CREATE TABLE IF NOT EXISTS ddcore_login_attempt (
  id bigserial PRIMARY KEY, identity text NOT NULL, ip text NOT NULL DEFAULT '',
  ok boolean NOT NULL DEFAULT false, created timestamptz NOT NULL DEFAULT now());
CREATE INDEX IF NOT EXISTS ddcore_login_attempt_identity ON ddcore_login_attempt(identity, created DESC);
CREATE INDEX IF NOT EXISTS ddcore_login_attempt_ip ON ddcore_login_attempt(ip, created DESC);
CREATE TABLE IF NOT EXISTS ddcore_auth_token (
  token_hash text PRIMARY KEY, kind text NOT NULL, "user" text NOT NULL,
  created timestamptz NOT NULL DEFAULT now(), expires timestamptz NOT NULL,
  used timestamptz, created_by text, ip text);
CREATE INDEX IF NOT EXISTS ddcore_auth_token_user ON ddcore_auth_token("user", kind);
CREATE INDEX IF NOT EXISTS ddcore_auth_token_expires ON ddcore_auth_token(expires);
-- Single sign-on. A state row lives for the ten minutes between sending the
-- browser to the provider and its return, and is spent once. An identity binds
-- a provider's stable subject to a User, so a later change of address at the
-- provider does not move the person to another account.
CREATE TABLE IF NOT EXISTS ddcore_oidc_state (
  state_hash text PRIMARY KEY, provider text NOT NULL, nonce text NOT NULL, verifier text NOT NULL,
  redirect text NOT NULL DEFAULT '', ip text, created timestamptz NOT NULL DEFAULT now(), expires timestamptz NOT NULL);
CREATE INDEX IF NOT EXISTS ddcore_oidc_state_expires ON ddcore_oidc_state(expires);
CREATE TABLE IF NOT EXISTS ddcore_user_identity (
  provider text NOT NULL, subject text NOT NULL, "user" text NOT NULL, email text NOT NULL DEFAULT '',
  created timestamptz NOT NULL DEFAULT now(), last_login timestamptz,
  PRIMARY KEY (provider, subject));
CREATE INDEX IF NOT EXISTS ddcore_user_identity_user ON ddcore_user_identity("user");
-- A person: what one user id is across every space of the site (#167). On a
-- site with tenancy one id may have a User row in several tenants; the
-- password is the person's, not a row's, and so is the tenant they last
-- worked in. Never readable by tenant code (EnsureTenancy revokes it).
CREATE TABLE IF NOT EXISTS ddcore_person (
  id text PRIMARY KEY, password_hash text NOT NULL DEFAULT '', password_changed timestamptz,
  last_tenant text, modified timestamptz NOT NULL DEFAULT now());
-- The space an invitation or a reset link was issued in: an invitation
-- completes the row of that space, and a link a tenant issued stops working
-- once the person works elsewhere too.
ALTER TABLE ddcore_auth_token ADD COLUMN IF NOT EXISTS tenant text;
-- The tenant whose administrator chose the password, NULL when the person
-- or the operator did: a password a tenant chose is dropped when the person
-- comes to work elsewhere too, since that tenant still knows it.
ALTER TABLE ddcore_person ADD COLUMN IF NOT EXISTS set_in text;
-- A sign-in code mailed to an address (#180): one live code per address,
-- spent by the right code, burnt after a few wrong ones. Site-wide, since a
-- sign-in comes before any tenant, and out of tenant code's reach. person is
-- whom the code signs in, '' when nobody had the address when it was asked for.
CREATE TABLE IF NOT EXISTS ddcore_login_code (
  email text PRIMARY KEY, person text NOT NULL DEFAULT '', salt text NOT NULL, code_hash text NOT NULL,
  redirect text NOT NULL DEFAULT '', attempts int NOT NULL DEFAULT 0, ip text,
  created timestamptz NOT NULL DEFAULT now(), expires timestamptz NOT NULL);
CREATE INDEX IF NOT EXISTS ddcore_login_code_expires ON ddcore_login_code(expires);
CREATE TABLE IF NOT EXISTS ddcore_vault (
  name text PRIMARY KEY, ciphertext bytea NOT NULL, nonce bytea NOT NULL,
  created timestamptz NOT NULL DEFAULT now(), updated timestamptz NOT NULL DEFAULT now());
-- The fingerprint of the master key a secret is encrypted under (#134), so a
-- rotation knows which rows still need the previous key. NULL is a row written
-- before fingerprints: under whichever key opens it.
ALTER TABLE ddcore_vault ADD COLUMN IF NOT EXISTS key_id text;
-- The import ledger (DAT-01). It is what makes a load resumable and idempotent:
-- the cursor says where a run stopped, and the record rows say what is already
-- in, so a second run over the same export writes nothing.
CREATE TABLE IF NOT EXISTS ddcore_import_run (
  id text PRIMARY KEY, dir text NOT NULL, manifest_sha text NOT NULL DEFAULT '', mapping_sha text NOT NULL DEFAULT '',
  status text NOT NULL DEFAULT 'running', actor text NOT NULL DEFAULT '', dry_run boolean NOT NULL DEFAULT false,
  started timestamptz NOT NULL DEFAULT now(), finished timestamptz,
  cursor jsonb NOT NULL DEFAULT '{}'::jsonb, counts jsonb NOT NULL DEFAULT '{}'::jsonb,
  lease_until timestamptz, message text);
-- The tenant a run loads into ('' is the platform space). The run rows are the
-- operator's and are not confined; the record rows below are the tenant's.
ALTER TABLE ddcore_import_run ADD COLUMN IF NOT EXISTS tenant text NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS ddcore_import_record (
  run_id text NOT NULL, source_doctype text NOT NULL, source_id text NOT NULL,
  doctype text NOT NULL, id text NOT NULL, line_sha text NOT NULL DEFAULT '',
  status text NOT NULL, creation timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (source_doctype, source_id));
CREATE UNIQUE INDEX IF NOT EXISTS ddcore_import_record_target ON ddcore_import_record(doctype, id);
CREATE INDEX IF NOT EXISTS ddcore_import_record_run ON ddcore_import_record(run_id);
CREATE TABLE IF NOT EXISTS ddcore_import_error (
  id bigserial PRIMARY KEY, run_id text NOT NULL, doctype text NOT NULL, source_id text NOT NULL DEFAULT '',
  line int NOT NULL DEFAULT 0, phase text NOT NULL DEFAULT 'record', message text NOT NULL,
  creation timestamptz NOT NULL DEFAULT now());
CREATE INDEX IF NOT EXISTS ddcore_import_error_run ON ddcore_import_error(run_id);
` + OpsSchema

// OpsSchema holds the operational ledgers (PRD-01/PRD-02). It is separate from
// InternalSchema because maintenance and backup commands create it on a
// database that may never have been migrated by this binary.
const OpsSchema = `
CREATE TABLE IF NOT EXISTS ddcore_site_version (
  id bigserial PRIMARY KEY, migrated timestamptz NOT NULL DEFAULT now(),
  core text NOT NULL, apps jsonb NOT NULL DEFAULT '{}');
CREATE TABLE IF NOT EXISTS ddcore_maintenance (
  id int PRIMARY KEY DEFAULT 1 CHECK (id = 1), enabled boolean NOT NULL DEFAULT false,
  reason text NOT NULL DEFAULT '', since timestamptz, actor text NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS ddcore_scheduler_tick (
  entry text NOT NULL, tick timestamptz NOT NULL, PRIMARY KEY (entry, tick));
CREATE TABLE IF NOT EXISTS ddcore_backup_log (
  id bigserial PRIMARY KEY, kind text NOT NULL DEFAULT 'backup', started timestamptz NOT NULL,
  finished timestamptz, location text NOT NULL DEFAULT '', bytes bigint NOT NULL DEFAULT 0,
  ok boolean NOT NULL DEFAULT false, error text NOT NULL DEFAULT '');
`

type column struct {
	name, typ string
	notNull   bool
	// field is nil for the standard columns: they are the framework's, not an
	// app's, and no declaration governs how they change.
	field *meta.Field
}

func stdColumns(d *meta.DocType) []column {
	cols := []column{
		{name: "id", typ: "text", notNull: true}, {name: "owner", typ: "text"},
		{name: "creation", typ: "timestamptz"}, {name: "modified", typ: "timestamptz"},
		{name: "modified_by", typ: "text"}, {name: "docstatus", typ: "smallint", notNull: true},
	}
	if d.IsChild {
		cols = append(cols, column{name: "parent", typ: "text"}, column{name: "parenttype", typ: "text"},
			column{name: "parentfield", typ: "text"}, column{name: "idx", typ: "integer", notNull: true})
	}
	if d.TenantOwned {
		cols = append(cols, column{name: meta.TenantColumn, typ: "text", notNull: true})
	}
	return cols
}

func wantedColumns(d *meta.DocType) []column {
	cols := stdColumns(d)
	for _, f := range d.DataFields() {
		cols = append(cols, column{name: f.Fieldname, typ: meta.ColumnType(f.Fieldtype), field: f})
	}
	return cols
}

func colDefault(c column) string {
	switch c.name {
	case "docstatus":
		return " DEFAULT 0"
	case "idx":
		return " DEFAULT 0"
	case meta.TenantColumn:
		// only ever a standard column here: a field of that name is refused
		// on a tenant-owned DocType, and takes no default anywhere else
		if c.field == nil {
			return " DEFAULT " + TenantExpr
		}
	}
	return ""
}

// addDefault is what ADD COLUMN says after the type. The tenant column is the
// one standard column a table can gain after it was created, and the one that
// cannot be NULL: its default fills the rows already there with the platform
// space, which is where they were.
func addDefault(c column) string {
	if c.name == meta.TenantColumn && c.field == nil {
		return " NOT NULL" + colDefault(c)
	}
	return colDefault(c)
}

func createTable(d *meta.DocType) string {
	var defs []string
	for _, c := range wantedColumns(d) {
		def := Ident(c.name) + " " + c.typ
		if c.notNull {
			def += " NOT NULL"
		}
		def += colDefault(c)
		if c.name == "id" && !d.TenantKeyed() {
			def += " PRIMARY KEY"
		}
		defs = append(defs, def)
	}
	if d.TenantKeyed() {
		defs = append(defs, "PRIMARY KEY (tenant, id)")
	}
	if d.IsSingle {
		defs = append(defs, "CONSTRAINT ddcore_single_identity CHECK (id = 'singleton' AND docstatus = 0)")
	}
	return fmt.Sprintf("CREATE TABLE %s (\n  %s\n);", Ident(d.TableName()), strings.Join(defs, ",\n  "))
}

// index is one wanted index, kept in a comparable shape so Plan can tell an
// existing index apart from the desired one (and not only by its name).
type index struct {
	name  string
	table string
	// suffix is what the name was built from (meta.IndexName): a fieldname,
	// "modified", "parent" or a key's IndexSuffix. Kept because a long name
	// carries a hash in its place and cannot be read back.
	suffix    string
	unique    bool
	cols      string // "col, other desc" — normalised
	predicate string // "" when the index covers every row
}

func (i index) ddl() string {
	kind := "INDEX"
	if i.unique {
		kind = "UNIQUE INDEX"
	}
	s := fmt.Sprintf("CREATE %s %s ON %s (%s)", kind, Ident(i.name), Ident(i.table), i.cols)
	if i.predicate != "" {
		s += " WHERE " + i.predicate
	}
	return s + ";"
}

// UniquePredicate keeps empty strings out of a unique index — but only for
// text columns: `col <> ''` on a numeric or date column breaks the migration
// (B14). A bulk upsert repeats it in ON CONFLICT so Postgres infers the index.
func UniquePredicate(col, colType string) string {
	q := Ident(col)
	if colType == "text" {
		return fmt.Sprintf("%s IS NOT NULL AND %s <> ''", q, q)
	}
	return fmt.Sprintf("%s IS NOT NULL", q)
}

// fieldIndex is the index a field wants, written in terms of the column name
// given. wantedIndexes passes the fieldname; the rename path passes the *old*
// fieldname, so an index that was only renamed compares equal to the definition
// Postgres still reports and is not needlessly dropped and rebuilt.
func fieldIndex(f *meta.Field, col string) (index, bool) {
	switch {
	case f.Unique:
		return index{unique: true, cols: Ident(col), predicate: UniquePredicate(col, meta.ColumnType(f.Fieldtype))}, true
	case f.SearchIndex || f.Fieldtype == "Link" || f.Fieldtype == "Dynamic Link":
		return index{cols: Ident(col)}, true
	}
	return index{}, false
}

// uniqueKeyIndex is the partial unique index a compound business key wants.
// Every component has to hold a value for the row to be constrained, which is
// the same rule a `unique` field follows — so an incomplete key never blocks a
// draft, and the predicate stays column-type aware (B14).
//
// col maps a fieldname to the column name to write it under. wantedIndexes
// passes the fieldname; the rename path passes the *old* column, so an index
// Postgres has already carried across a RENAME COLUMN compares equal to the
// definition still on record and is not dropped and rebuilt for nothing.
func uniqueKeyIndex(d *meta.DocType, k meta.UniqueKey, col func(string) string) (index, bool) {
	cols := make([]string, 0, len(k.Fields))
	preds := make([]string, 0, len(k.Fields))
	for _, fn := range k.Fields {
		f := d.Field(fn)
		if !meta.HasColumnField(f) {
			// Refused by Registry.Validate, so unreachable with a loaded meta.
			// Skipping beats emitting DDL for a key that names no column.
			return index{}, false
		}
		c := col(fn)
		cols = append(cols, Ident(c))
		preds = append(preds, UniquePredicate(c, meta.ColumnType(f.Fieldtype)))
	}
	return index{unique: true, cols: strings.Join(cols, ", "), predicate: strings.Join(preds, " AND ")}, true
}

// sameColumn is the identity mapping uniqueKeyIndex takes when nothing was renamed.
func sameColumn(fieldname string) string { return fieldname }

func wantedIndexes(d *meta.DocType) map[string]index {
	t := d.TableName()
	idx := map[string]index{}
	add := func(suffix string, i index) {
		i = tenantIndex(d, i)
		i.name, i.table, i.suffix = meta.IndexName(t, suffix), t, suffix
		idx[i.name] = i
	}
	if d.IsChild {
		add("parent", index{cols: "parent, parentfield, idx"})
	} else {
		add("modified", index{cols: "modified DESC"})
	}
	for _, f := range d.DataFields() {
		if i, ok := fieldIndex(f, f.Fieldname); ok {
			add(f.Fieldname, i)
		}
	}
	for _, k := range d.UniqueKeys {
		if i, ok := uniqueKeyIndex(d, k, sameColumn); ok {
			add(k.IndexSuffix(), i)
		}
	}
	return idx
}

var idxDefRe = regexp.MustCompile(`(?is)^CREATE\s+(UNIQUE\s+)?INDEX\s+\S+\s+ON\s+\S+\s+USING\s+\w+\s*\((.*?)\)\s*(?:WHERE\s+(.*))?$`)

// sameIndex compares an existing pg_indexes.indexdef with a wanted index,
// ignoring the formatting Postgres applies (parênteses, casts, aspas).
func sameIndex(indexdef string, want index) bool {
	m := idxDefRe.FindStringSubmatch(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(indexdef), ";")))
	if m == nil {
		return false
	}
	if (m[1] != "") != want.unique {
		return false
	}
	return normalizeSQL(m[2]) == normalizeSQL(want.cols) && normalizeSQL(m[3]) == normalizeSQL(want.predicate)
}

var spaceRe = regexp.MustCompile(`\s+`)

func normalizeSQL(s string) string {
	s = strings.ToLower(s)
	s = strings.NewReplacer("::text", "", "(", "", ")", "", `"`, "").Replace(s)
	return strings.TrimSpace(spaceRe.ReplaceAllString(s, " "))
}

// Kind is what a planned statement does. Migrate needs it because the order in
// which the statements run is not the order in which they were discovered: a
// drop waits for the patches that may still read the column.
type Kind int

const (
	KindCreateTable Kind = iota
	KindRenameTable
	KindRenameIndex
	KindRenameColumn
	KindAddColumn
	KindAlterType
	KindCreateIndex
	KindDropIndex
	KindPrimaryKey
	KindRowSecurity
	KindDropColumn
	KindDropTable
	// KindShare takes row-level security off the table of a DocType that is
	// no longer tenant-owned.
	KindShare
)

// Statement is one planned DDL statement and enough about it to report it, to
// order it and to know whether it throws data away.
type Statement struct {
	SQL     string
	Kind    Kind
	Doctype string
	Table   string
	Column  string
	// OldName is the previous table or column name on a rename.
	OldName string
	// Destructive marks the statements that lose data: they only ever appear
	// under prune, and Migrate runs them after the patches.
	Destructive bool
	// Internal marks a statement of the framework's own schema (PlanInternal):
	// EnsureInternal runs it, before the patches, not Apply.
	Internal bool
}

// SQL is the statements' text, for a caller that only wants to print or run them.
func SQL(sts []Statement) []string {
	out := make([]string, len(sts))
	for i, st := range sts {
		out[i] = st.SQL
	}
	return out
}

// Label is how a statement reads in a report: the verb, not the SQL.
func (k Kind) Label() string {
	switch k {
	case KindCreateTable:
		return "create"
	case KindRenameTable, KindRenameColumn:
		return "rename"
	case KindRenameIndex:
		return "rename index"
	case KindAddColumn:
		return "add"
	case KindAlterType:
		return "convert"
	case KindCreateIndex:
		return "index"
	case KindDropIndex:
		return "drop index"
	case KindPrimaryKey:
		return "rekey"
	case KindRowSecurity:
		return "secure"
	case KindShare:
		return "share"
	case KindDropColumn, KindDropTable:
		return "drop"
	}
	return "?"
}

// Report prints the plan in the order Migrate applies it, with the destructive
// statements under their own heading — the ones that need --prune and that run
// after the patches.
func Report(sts []Statement) string {
	if len(sts) == 0 {
		return "-- nothing to do\n"
	}
	var internal, rest []Statement
	for _, st := range sts {
		if st.Internal {
			internal = append(internal, st)
		} else {
			rest = append(rest, st)
		}
	}
	keep, drop := Destructive(rest)
	var b strings.Builder
	line := func(st Statement) {
		where := st.Table
		if st.Column != "" {
			where += "." + st.Column
		}
		if st.OldName != "" {
			where = st.OldName + " → " + where
		}
		fmt.Fprintf(&b, "  %-12s %s\n", st.Kind.Label(), where)
		fmt.Fprintf(&b, "               %s\n", st.SQL)
	}
	if len(internal) > 0 {
		b.WriteString("framework (before the patches)\n")
		for _, st := range internal {
			line(st)
		}
	}
	if len(keep) > 0 {
		b.WriteString("expand\n")
		for _, st := range keep {
			line(st)
		}
	}
	if len(drop) > 0 {
		b.WriteString("contract (after the patches)\n")
		for _, st := range drop {
			line(st)
		}
	}
	return b.String()
}

// Destructive splits the plan into the statements that keep the data and the
// statements that throw it away.
func Destructive(sts []Statement) (keep, drop []Statement) {
	for _, st := range sts {
		if st.Destructive {
			drop = append(drop, st)
		} else {
			keep = append(keep, st)
		}
	}
	return keep, drop
}

// catalog is the database as Plan found it, mutated as renames are planned so
// that everything downstream — the column diff, the index diff, prune — sees
// the post-rename shape and stays idempotent on the next run.
type catalog struct {
	singles map[string]bool
	cols    map[string]map[string]string // table -> column -> type
	idx     map[string]idxRow            // index name -> the table it is on and its definition
	// what tenancy adds to a table: its primary key as it stands, whether
	// row-level security is on, and whether the tenant policy is there
	pk      map[string]pkRow
	secured map[string]bool
	policy  map[string]bool
}

type pkRow struct{ name, def string }

// idxRow keeps the owning table beside the definition. The table matters:
// index names were "<table>_<suffix>" before #149, so "tab_pedido_" is a
// prefix of "tab_pedido_item_modified" — an index belonging to a different
// DocType entirely. Renaming by name alone would take it along.
type idxRow struct{ table, def string }

func loadCatalog(ctx context.Context, q Querier) (*catalog, error) {
	c := &catalog{singles: map[string]bool{}, cols: map[string]map[string]string{}, idx: map[string]idxRow{},
		pk: map[string]pkRow{}, secured: map[string]bool{}, policy: map[string]bool{}}
	sec, err := Select(ctx, q, `SELECT rel.relname AS tablename, rel.relrowsecurity AS secured,
		coalesce(con.conname, '') AS pkname, coalesce(pg_get_constraintdef(con.oid), '') AS pkdef,
		EXISTS (SELECT 1 FROM pg_policy p WHERE p.polrelid = rel.oid AND p.polname = '`+TenantPolicy+`') AS policy
		FROM pg_class rel JOIN pg_namespace ns ON ns.oid = rel.relnamespace
		LEFT JOIN pg_constraint con ON con.conrelid = rel.oid AND con.contype = 'p'
		WHERE ns.nspname = current_schema() AND rel.relkind = 'r' AND rel.relname LIKE 'tab\_%'`)
	if err != nil {
		return nil, err
	}
	for _, r := range sec {
		t := Str(r["tablename"])
		c.secured[t], c.policy[t] = r["secured"] == true, r["policy"] == true
		if name := Str(r["pkname"]); name != "" {
			c.pk[t] = pkRow{name: name, def: Str(r["pkdef"])}
		}
	}
	rows, err := Select(ctx, q, `SELECT table_name, column_name, data_type, character_maximum_length, numeric_precision, numeric_scale
		FROM information_schema.columns WHERE table_schema = current_schema() AND table_name LIKE 'tab\_%'`)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		t := r["table_name"].(string)
		if c.cols[t] == nil {
			c.cols[t] = map[string]string{}
		}
		typ := r["data_type"].(string)
		switch typ {
		case "timestamp with time zone":
			typ = "timestamptz"
		case "time without time zone":
			typ = "time"
		case "numeric":
			typ = fmt.Sprintf("numeric(%v,%v)", r["numeric_precision"], r["numeric_scale"])
		}
		c.cols[t][r["column_name"].(string)] = typ
	}
	idxRows, err := Select(ctx, q, `SELECT indexname, indexdef, tablename FROM pg_indexes WHERE schemaname = current_schema() AND tablename LIKE 'tab\_%'`)
	if err != nil {
		return nil, err
	}
	for _, r := range idxRows {
		c.idx[r["indexname"].(string)] = idxRow{table: Str(r["tablename"]), def: Str(r["indexdef"])}
	}
	checks, err := Select(ctx, q, `SELECT rel.relname AS tablename FROM pg_constraint con JOIN pg_class rel ON rel.oid = con.conrelid JOIN pg_namespace ns ON ns.oid = rel.relnamespace WHERE ns.nspname = current_schema() AND con.conname = 'ddcore_single_identity' AND con.contype = 'c'`)
	if err != nil {
		return nil, err
	}
	for _, r := range checks {
		c.singles[Str(r["tablename"])] = true
	}
	return c, nil
}

// renameIndex moves one index, if it is there and the new name is free.
func (c *catalog) renameIndex(old, name string) []Statement {
	row, ok := c.idx[old]
	if !ok {
		return nil
	}
	if _, taken := c.idx[name]; taken {
		return nil
	}
	c.idx[name] = row
	delete(c.idx, old)
	return []Statement{{
		SQL:  fmt.Sprintf("ALTER INDEX %s RENAME TO %s;", Ident(old), Ident(name)),
		Kind: KindRenameIndex, OldName: old,
	}}
}

// renameTableIndexes moves every index that is actually on oldTable, including
// the primary key — an index no wanted-index pass ever names, and the one that
// would collide on the next rename if it were left behind.
//
// suffixes are the ones the DocType's indexes may have been named from. A long
// name carries a hash where its suffix was (meta.IndexName), so it is matched
// against them, under the name and the names earlier schemes gave it, rather
// than read back; each moves to meta.IndexName, which also brings a name an
// earlier scheme gave over to the current one (#149). The primary key takes
// the name Postgres would give it on the new table. Any other name derived
// from the table keeps whatever follows "<oldTable>__" or "<oldTable>_", and
// its separator. Every new name is made to fit, so a rename to a longer table
// name cannot produce a name Postgres would truncate.
func (c *catalog) renameTableIndexes(oldTable, newTable string, suffixes []string) []Statement {
	pk := c.pk[oldTable].name
	known := map[string]string{}
	for _, s := range suffixes {
		known[meta.IndexName(oldTable, s)] = s
		for _, legacy := range meta.LegacyIndexNames(oldTable, s) {
			if legacy != pk { // a field named "pkey" is not the primary key
				known[legacy] = s
			}
		}
	}
	var names []string
	for name, row := range c.idx {
		if row.table == oldTable {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	var out []Statement
	for _, name := range names {
		row := c.idx[name]
		row.table = newTable
		c.idx[name] = row
		var to string
		if suffix, ok := known[name]; ok {
			to = meta.IndexName(newTable, suffix)
		} else if name == pk {
			to = meta.PrimaryKeyName(newTable)
		} else if rest, ok := strings.CutPrefix(name, oldTable+"__"); ok {
			to = meta.IndexName(newTable, rest)
		} else if rest, ok := strings.CutPrefix(name, oldTable+"_"); ok {
			to = meta.LegacyIndexNames(newTable, rest)[0]
		} else {
			continue // not derived from the table name: nothing to rename
		}
		out = append(out, c.renameIndex(name, to)...)
	}
	return out
}

// indexSuffixes is every suffix one of d's indexes may carry in its name,
// including the fieldnames a field was renamed from: a table rename runs before
// the column renames, so those indexes still answer to the old fieldname.
func indexSuffixes(d *meta.DocType) []string {
	out := []string{"parent", "modified"}
	for _, f := range d.DataFields() {
		out = append(out, f.Fieldname)
		out = append(out, f.RenamedFrom...)
	}
	for _, k := range d.UniqueKeys {
		out = append(out, k.IndexSuffix())
	}
	return out
}

// fieldIndexName finds, in the catalog, the index a field's column carries
// under col: the name meta.IndexName gives it, or one an earlier scheme gave
// it (meta.LegacyIndexNames). "" when it has none.
func (c *catalog) fieldIndexName(table, col string) string {
	if name := meta.IndexName(table, col); c.hasIndexOn(name, table) {
		return name
	}
	return c.legacyIndexName(table, col)
}

// legacyIndexName finds the index a migrate before #149 (or before #144) left
// on table for suffix, and "" when there is none. The primary key is never
// one: under the old scheme a field named "pkey" would have shared its name.
func (c *catalog) legacyIndexName(table, suffix string) string {
	for _, legacy := range meta.LegacyIndexNames(table, suffix) {
		if legacy != c.pk[table].name && c.hasIndexOn(legacy, table) {
			return legacy
		}
	}
	return ""
}

// adoptLegacyIndexes renames the indexes an earlier naming scheme left behind
// to the names wantedIndexes gives them, so the index diff finds them in place
// instead of building each a second time. Renaming touches only the catalog,
// not the rows.
//
// It runs before any table is created: under the old scheme Product.model's
// index was named tab_product_model, which is the table a Product Model
// DocType added in the same release would create (#149).
func (c *catalog) adoptLegacyIndexes(reg *meta.Registry, names []string) []Statement {
	var out []Statement
	for _, n := range names {
		d := reg.DocTypes[n]
		t := d.TableName()
		if _, has := c.cols[t]; !has {
			continue
		}
		idx := wantedIndexes(d)
		keys := make([]string, 0, len(idx))
		for k := range idx {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if c.hasIndexOn(k, t) {
				continue
			}
			if legacy := c.legacyIndexName(t, idx[k].suffix); legacy != "" {
				st := c.renameIndex(legacy, k)
				for i := range st {
					st[i].Doctype, st[i].Table = d.Name, t
				}
				out = append(out, st...)
			}
		}
	}
	return out
}

func (c *catalog) hasIndexOn(name, table string) bool {
	row, ok := c.idx[name]
	return ok && row.table == table
}

// planRenames turns the declared renamedFrom into RENAME statements, and is why
// a rename keeps its data: without it the new name is an empty ADD COLUMN and
// the old one is either orphaned or, under prune, dropped in the same run.
//
// It runs before the diff and mutates the catalog, so tables come before
// columns — a DocType that was renamed *and* renamed a field needs the column
// rename to address the table by its new name. renamedIdx reports, per index
// name, the column it was built on, so the index diff can tell a rename apart
// from a change of definition; renamedCols reports the same fact per table and
// fieldname, which is what a compound key — an index no single field owns —
// needs in order to be compared against the definition the catalog still holds.
func planRenames(c *catalog, reg *meta.Registry, names []string) (tables, columns []Statement, renamedIdx map[string]string, renamedCols map[string]map[string]string, refusals []Refusal) {
	renamedIdx = map[string]string{}
	renamedCols = map[string]map[string]string{}
	for _, n := range names {
		d := reg.DocTypes[n]
		t := d.TableName()
		if _, newExists := c.cols[t]; newExists {
			// The new table is already there: the rename has run. That is
			// indistinguishable from someone having created it by hand, so
			// this is a skip and not a refusal — the leftover old table is
			// reported as an orphan instead.
			continue
		}
		for _, prev := range d.RenamedFrom {
			ot := "tab_" + meta.Snake(prev)
			cols, oldExists := c.cols[ot]
			if !oldExists || ot == t {
				continue
			}
			tables = append(tables, Statement{
				SQL:  fmt.Sprintf("ALTER TABLE %s RENAME TO %s;", Ident(ot), Ident(t)),
				Kind: KindRenameTable, Doctype: d.Name, Table: t, OldName: prev,
			})
			c.singles[t] = c.singles[ot]
			delete(c.singles, ot)
			c.cols[t] = cols
			delete(c.cols, ot)
			// Postgres does not rename a table's indexes with it, and the
			// primary key is one of them — an index wantedIndexes never names.
			tables = append(tables, c.renameTableIndexes(ot, t, indexSuffixes(d))...)
			// What tenancy put on the table travels with it: row-level
			// security, the policy and the key. The key's constraint is
			// renamed with its index, when that index was renamed.
			c.secured[t], c.policy[t] = c.secured[ot], c.policy[ot]
			delete(c.secured, ot)
			delete(c.policy, ot)
			if pk, ok := c.pk[ot]; ok {
				if _, left := c.idx[pk.name]; !left {
					pk.name = meta.PrimaryKeyName(t)
				}
				c.pk[t] = pk
				delete(c.pk, ot)
			}
			break
		}
	}
	for _, n := range names {
		d := reg.DocTypes[n]
		t := d.TableName()
		cols := c.cols[t]
		if cols == nil {
			continue // a table being created has nothing to rename
		}
		for _, mv := range columnRenames(d.DataFields(), cols) {
			f, prev := mv.field, mv.from
			columns = append(columns, Statement{
				SQL:  fmt.Sprintf("ALTER TABLE %s RENAME COLUMN %s TO %s;", Ident(t), Ident(prev), Ident(f.Fieldname)),
				Kind: KindRenameColumn, Doctype: d.Name, Table: t, Column: f.Fieldname, OldName: prev,
			})
			if renamedCols[t] == nil {
				renamedCols[t] = map[string]string{}
			}
			renamedCols[t][f.Fieldname] = prev
			if old := c.fieldIndexName(t, prev); old != "" {
				name := meta.IndexName(t, f.Fieldname)
				if st := c.renameIndex(old, name); st != nil {
					columns = append(columns, st...)
					renamedIdx[name] = prev
				}
			}
		}
	}
	return tables, columns, renamedIdx, renamedCols, refusals
}

type columnRename struct {
	field *meta.Field
	from  string
}

// columnRenames decides which declared renames of one table run, in the order
// they have to run, and applies them to cols.
//
// A field whose column already exists has normally been renamed already. And
// necessarily that is a skip rather than a refusal: a release that renames
// a → b and gives the freed name to a new field leaves exactly this shape
// behind, so there is nothing to tell the two apart afterwards.
//
// The exception is a chain inside one release — department → section and
// line → department (#197). Before it runs, department's column exists, but
// it is the old column, the one section is about to take. So a field whose
// column is the source of another field's pending rename waits for that rename
// and is looked at again afterwards; the declared order of the fields does not
// matter. Only a cycle could keep a field waiting for ever, and the meta
// refuses those (validateFieldRenames): a field still waiting when nothing can
// move is left as it is.
func columnRenames(fields []*meta.Field, cols map[string]string) []columnRename {
	// source is the column a field would be renamed from once its own name is
	// free: the first of its old names still in the table.
	source := func(f *meta.Field) string {
		for _, prev := range f.RenamedFrom {
			if _, ok := cols[prev]; ok && prev != f.Fieldname {
				return prev
			}
		}
		return ""
	}
	pending := append([]*meta.Field(nil), fields...)
	var out []columnRename
	for moved := true; moved; {
		moved = false
		// claimed is every column another undecided field may still take.
		claimed := map[string]bool{}
		for _, f := range pending {
			if src := source(f); src != "" {
				claimed[src] = true
			}
		}
		next := pending[:0:0]
		for _, f := range pending {
			if _, exists := cols[f.Fieldname]; exists {
				if claimed[f.Fieldname] {
					next = append(next, f) // its name is about to be freed
				} else {
					moved = true // already renamed, or never was
				}
				continue
			}
			moved = true
			src := source(f)
			if src == "" {
				continue // an add, which the diff plans
			}
			out = append(out, columnRename{f, src})
			cols[f.Fieldname] = cols[src]
			delete(cols, src)
		}
		pending = next
	}
	return out
}

// safeWidening is the set of column-type changes migrate applies on its own,
// because the target holds every value of the source for every row without
// consulting anything outside the column.
//
// Everything absent is destructive, and that includes the pairs Postgres cannot
// cast at all (numeric to boolean, date to time, text to jsonb): today those
// produce a raw "cannot cast type" with no route forward. Refusing them is how
// an unactionable error becomes an actionable one.
var safeWidening = map[[2]string]bool{
	// every type this framework uses renders into text
	{"bigint", "text"}: true, {"double precision", "text"}: true, {"numeric(21,9)", "text"}: true,
	{"boolean", "text"}: true, {"date", "text"}: true, {"timestamptz", "text"}: true,
	{"time", "text"}: true, {"jsonb", "text"}: true,
	// Int → Float. Formally lossy above 2^53, but an app's numbers are goja
	// float64: an Int that ever passed through the app is already within range.
	{"bigint", "double precision"}: true,
	// Int → Currency. Exact; overflows above 10^12, and Postgres raises on
	// overflow rather than truncating. A loud abort is not data loss.
	{"bigint", "numeric(21,9)"}: true,
	// Float → Currency. Rounds at nine decimals, past float64's meaningful
	// precision, and Currency is the precision-correct target.
	{"double precision", "numeric(21,9)"}: true,
}

// Refusal is a change Plan will not make on its own, with the reason and what
// the author can do instead.
type Refusal struct {
	Table, Column, Reason, Remedy string
}

// RefusedError carries every refusal in one plan. Migrate reports them together
// and applies nothing: a half-applied schema is what this is here to prevent.
type RefusedError struct{ Refusals []Refusal }

func (e *RefusedError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "migrate refused %d change(s) — nothing was applied.\n", len(e.Refusals))
	for _, r := range e.Refusals {
		where := r.Table
		if r.Column != "" {
			where += "." + r.Column
		}
		fmt.Fprintf(&b, "\n  %s: %s\n    → %s\n", where, r.Reason, r.Remedy)
	}
	return b.String()
}

// alterType decides whether a column-type change may happen at all: safe on its
// own per safeWidening, allowed when the author declared convert, refused
// otherwise.
func alterType(d *meta.DocType, t string, c column, cur string) (Statement, *Refusal) {
	st := Statement{
		Kind: KindAlterType, Doctype: d.Name, Table: t, Column: c.name,
		SQL: fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s TYPE %s USING %s::%s;",
			Ident(t), Ident(c.name), c.typ, Ident(c.name), c.typ),
	}
	// c.field == nil is a standard column: the framework owns its type and no
	// declaration governs it.
	if c.field == nil || safeWidening[[2]string{cur, c.typ}] {
		return st, nil
	}
	cv := c.field.Convert
	if cv == nil {
		return st, &Refusal{Table: t, Column: c.name,
			Reason: fmt.Sprintf("the column is %s and %s wants %s, which cannot be done without knowing the data", cur, c.field.Fieldtype, c.typ),
			Remedy: "declare convert: { from: \"<the fieldtype the column still holds>\" } to accept Postgres's own cast, or route it through expand → backfill → validate → contract (`ddcore docs migrations`)"}
	}
	if from := meta.ColumnType(cv.From); from != cur {
		return st, &Refusal{Table: t, Column: c.name,
			Reason: fmt.Sprintf("convert.from is %q, whose column is %s, but the column is %s", cv.From, from, cur),
			Remedy: "point convert.from at the fieldtype the database still holds, or delete the declaration if the conversion already happened"}
	}
	return st, nil
}

// hasData reports whether dropping this would actually lose something. It is
// the only query Plan makes beyond the catalog, and only under prune, where the
// candidates are few.
func hasData(ctx context.Context, q Querier, table, col string) (bool, error) {
	sql := fmt.Sprintf("SELECT 1 FROM %s LIMIT 1", Ident(table))
	if col != "" {
		sql = fmt.Sprintf("SELECT 1 FROM %s WHERE %s IS NOT NULL LIMIT 1", Ident(table), Ident(col))
	}
	rows, err := Select(ctx, q, sql)
	return len(rows) > 0, err
}

// Plan computes the DDL needed to bring the database to the meta.
//
// It never drops tables or columns unless prune is set, it refuses a conversion
// the author has not declared, and it refuses to drop something that still
// holds data — which is what makes a rename declaration safe to delete: get it
// wrong and the migration stops and says so, instead of emptying a column.
//
// The order of the result is the order Migrate applies it: renames, the
// additive DDL, the indexes, the tenant column of a table made shared (once the
// indexes that led with it are rebuilt), and last the drops, which run after the patches so
// a backfill can still read the column the same migration is about to remove.
// Migrate asks for the drops in a second Plan, after the afterSchema patches,
// so the emptiness check and the list of orphans see what those patches left.
func Plan(ctx context.Context, q Querier, reg *meta.Registry, prune bool) ([]Statement, error) {
	cat, err := loadCatalog(ctx, q)
	if err != nil {
		return nil, err
	}
	// A virtual DocType has no table. Leaving it out of wantedTables is also
	// what turns the table of a DocType that became virtual into an orphan,
	// which prune drops when empty and refuses to drop when it holds rows.
	var names []string
	for _, n := range reg.Names() {
		if !reg.DocTypes[n].IsVirtual() {
			names = append(names, n)
		}
	}
	renameTables, renameCols, renamedIdx, renamedCols, refusals := planRenames(cat, reg, names)
	adopt := cat.adoptLegacyIndexes(reg, names)

	var add, alter, indexes, unshare, drops []Statement
	wantedTables := map[string]bool{}
	for _, n := range names {
		d := reg.DocTypes[n]
		t := d.TableName()
		wantedTables[t] = true
		cols, has := cat.cols[t]
		if has && cat.singles[t] != d.IsSingle {
			return nil, fmt.Errorf("%s: changing between Single and regular DocTypes requires an explicit data migration", d.Name)
		}
		if !has {
			add = append(add, Statement{SQL: createTable(d), Kind: KindCreateTable, Doctype: d.Name, Table: t})
		} else {
			// A DocType made shared after tenancy was applied: its table
			// sheds what tenancy gave it, unless some of its rows are a
			// tenant's (#109). The column leaves the catalog either way, so
			// prune does not refuse it as a column that still holds data.
			if reg.Tenancy && !d.TenantOwned {
				if _, ok := cols[meta.TenantColumn]; ok {
					switch where, n, err := tenantRows(ctx, q, t); {
					case err != nil:
						return nil, err
					case d.Field(meta.TenantColumn) != nil:
						refusals = append(refusals, Refusal{Table: t, Column: meta.TenantColumn,
							Reason: "the DocType is shared now, and declares a field named like the column tenancy gave its table",
							Remedy: "rename the field: the column is dropped once the DocType is shared"})
					case n > 0:
						refusals = append(refusals, Refusal{Table: t,
							Reason: fmt.Sprintf("the DocType is shared now, but %d row(s) belong to a tenant (%s); a shared DocType's documents are the platform space's", n, where),
							Remedy: "move those rows to the platform space or delete them in a beforeSchema patch (`ddcore docs migrations`), or take shared off the DocType"})
					default:
						a, l := planSharing(cat, d)
						alter = append(alter, a...)
						unshare = append(unshare, l...)
					}
					delete(cols, meta.TenantColumn)
				} else {
					a, _ := planSharing(cat, d)
					alter = append(alter, a...)
				}
			}
			wanted := map[string]bool{}
			for _, c := range wantedColumns(d) {
				wanted[c.name] = true
				cur, ok := cols[c.name]
				switch {
				case !ok:
					add = append(add, Statement{
						SQL:  fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s%s;", Ident(t), Ident(c.name), c.typ, addDefault(c)),
						Kind: KindAddColumn, Doctype: d.Name, Table: t, Column: c.name,
					})
				case cur != c.typ:
					st, refusal := alterType(d, t, c, cur)
					if refusal != nil {
						refusals = append(refusals, *refusal)
						continue
					}
					alter = append(alter, st)
				}
			}
			if prune {
				var extra []string
				for c := range cols {
					if !wanted[c] {
						extra = append(extra, c)
					}
				}
				sort.Strings(extra)
				for _, c := range extra {
					full, err := hasData(ctx, q, t, c)
					if err != nil {
						return nil, err
					}
					if full {
						refusals = append(refusals, Refusal{Table: t, Column: c,
							Reason: "dropping a column that still holds data",
							Remedy: "if the field was renamed, declare renamedFrom on the new field; if the data really is to be discarded, drop the column yourself in a patch"})
						continue
					}
					drops = append(drops, Statement{
						SQL:  fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s;", Ident(t), Ident(c)),
						Kind: KindDropColumn, Doctype: d.Name, Table: t, Column: c, Destructive: true,
					})
				}
			}
		}
		alter = append(alter, planTenancy(cat, d, has)...)
		idx := wantedIndexes(d)
		keys := make([]string, 0, len(idx))
		for k := range idx {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			want := idx[k]
			row, exists := cat.idx[k]
			if !exists {
				indexes = append(indexes, Statement{SQL: want.ddl(), Kind: KindCreateIndex, Doctype: d.Name, Table: t})
				continue
			}
			// An index that was only renamed still reports its old column, so
			// compare it against its own old definition rather than rebuilding
			// it — which on a large table is the expensive way to change nothing.
			if old, renamed := renamedIdx[k]; renamed {
				if f := d.Field(want.suffix); f != nil {
					if oldIdx, ok := fieldIndex(f, old); ok {
						want = tenantIndex(d, oldIdx)
					}
				}
			}
			// A compound key's index belongs to no single field, so renamedIdx
			// cannot speak for it. Render it against the column names the
			// catalog still holds — the ones Postgres carried the index across
			// the RENAME COLUMN from — so a renamed component does not cost a
			// rebuild, and with nothing renamed this is the identity.
			if suffix := idx[k].suffix; strings.HasPrefix(suffix, "uk_") {
				if uk := d.UniqueKey(strings.TrimPrefix(suffix, "uk_")); uk != nil {
					if old, ok := uniqueKeyIndex(d, *uk, func(fn string) string {
						if was, renamed := renamedCols[t][fn]; renamed {
							return was
						}
						return fn
					}); ok {
						want = tenantIndex(d, old)
					}
				}
			}
			// Same name does not imply same definition: searchIndex ↔ unique
			// changes the nature of the index without changing its name (B14).
			if !sameIndex(row.def, want) {
				indexes = append(indexes,
					Statement{SQL: fmt.Sprintf("DROP INDEX %s;", Ident(k)), Kind: KindDropIndex, Doctype: d.Name, Table: t},
					Statement{SQL: idx[k].ddl(), Kind: KindCreateIndex, Doctype: d.Name, Table: t})
			}
		}
		// A key the meta no longer declares leaves an index the loop above
		// never names — it walks the wanted names only — and prune covers
		// columns and tables, not indexes. Left alone it would go on enforcing
		// a constraint nothing declares. The `uk_` infix is this feature's own
		// namespace and idxRow carries the owning table, so "tab_pedido_" can
		// never reach into "tab_pedido_item_". Dropping an index loses no row,
		// so this needs neither prune nor a destructive flag.
		var stale []string
		for name, row := range cat.idx {
			if _, wanted := idx[name]; wanted || row.table != t {
				continue
			}
			// identRe as well as the prefix: Ident panics on anything else,
			// and migrate refusing to run is a worse answer than leaving a
			// hand-made index alone.
			// "_uk_" is the infix a migrate before #149 named keys with; a
			// key still declared was renamed by adoptLegacyIndexes already.
			if (strings.HasPrefix(name, t+"__uk_") || strings.HasPrefix(name, t+"_uk_")) && identRe.MatchString(name) {
				stale = append(stale, name)
			}
		}
		sort.Strings(stale)
		for _, name := range stale {
			indexes = append(indexes, Statement{
				SQL:  fmt.Sprintf("DROP INDEX %s;", Ident(name)),
				Kind: KindDropIndex, Doctype: d.Name, Table: t,
			})
		}
	}
	if prune {
		var extra []string
		for t := range cat.cols {
			if !wantedTables[t] {
				extra = append(extra, t)
			}
		}
		sort.Strings(extra)
		for _, t := range extra {
			full, err := hasData(ctx, q, t, "")
			if err != nil {
				return nil, err
			}
			if full {
				refusals = append(refusals, Refusal{Table: t,
					Reason: "dropping a table that still holds rows",
					Remedy: "if the DocType was renamed, declare renamedFrom on it; if the rows really are to be discarded, drop the table yourself in a patch"})
				continue
			}
			drops = append(drops, Statement{
				SQL:  fmt.Sprintf("DROP TABLE %s;", Ident(t)),
				Kind: KindDropTable, Table: t, Destructive: true,
			})
		}
	}
	if len(refusals) > 0 {
		return nil, &RefusedError{Refusals: refusals}
	}
	plan := make([]Statement, 0, len(renameTables)+len(renameCols)+len(adopt)+len(add)+len(alter)+len(indexes)+len(unshare)+len(drops))
	for _, group := range [][]Statement{renameTables, renameCols, adopt, add, alter, indexes, unshare, drops} {
		plan = append(plan, group...)
	}
	return plan, nil
}

// Apply runs the given statements, recording each one in ddcore_migration.
func Apply(ctx context.Context, q Querier, sts []Statement) error {
	for _, st := range sts {
		if _, err := q.Exec(ctx, st.SQL); err != nil {
			return fmt.Errorf("%w\nDDL: %s", err, st.SQL)
		}
		if err := Record(ctx, q, []Statement{st}); err != nil {
			return err
		}
	}
	return nil
}

// Record writes statements that ran some other way in ddcore_migration: the
// framework's own, which EnsureInternal runs as one script.
func Record(ctx context.Context, q Querier, sts []Statement) error {
	for _, st := range sts {
		if _, err := q.Exec(ctx, "INSERT INTO ddcore_migration (ddl) VALUES ($1)", st.SQL); err != nil {
			return err
		}
	}
	return nil
}

// EnsureInternal creates the framework's own tables, the ones that are not
// DocTypes. It is separate from Apply because it has to be in place before
// anything else in a migration runs, patches included.
func EnsureInternal(ctx context.Context, q Querier) error {
	_, err := q.Exec(ctx, InternalSchema)
	return err
}

// EnsureOps creates only the operational ledgers. Maintenance, backup and
// restore call it so they work on a database migrated by an older binary.
// On a site with tenancy q has to be the system pool: the confined role may
// use these tables but not create in public, and CREATE TABLE IF NOT EXISTS
// is refused on that before the table is found to exist.
func EnsureOps(ctx context.Context, q Querier) error {
	_, err := q.Exec(ctx, OpsSchema)
	return err
}

// SetMaintenanceFlag writes the maintenance flag: the engine's SetMaintenance
// and a restore, which has no engine to ask, share it. The table is created on
// the system pool (see EnsureOps, #112), the row is written on the request pool, and
// `since` keeps the moment the pause began when it is switched on again. The
// reason is blank when the flag is off.
func SetMaintenanceFlag(ctx context.Context, d *DB, on bool, reason, actor string) error {
	if err := EnsureOps(ctx, d.Sys); err != nil {
		return err
	}
	if !on {
		reason = ""
	}
	_, err := d.Pool.Exec(ctx, `INSERT INTO ddcore_maintenance (id, enabled, reason, since, actor)
		VALUES (1, $1, $2, CASE WHEN $1 THEN now() END, $3)
		ON CONFLICT (id) DO UPDATE SET enabled = EXCLUDED.enabled, reason = EXCLUDED.reason,
		since = CASE WHEN EXCLUDED.enabled AND ddcore_maintenance.enabled THEN ddcore_maintenance.since ELSE EXCLUDED.since END,
		actor = EXCLUDED.actor`, on, reason, actor)
	return err
}
