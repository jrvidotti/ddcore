# Migrations: renames, conversions and patches

`ddcore migrate` brings the database to the meta. It is additive by default, it never
guesses at a conversion that could lose data, and it runs everything in **one
transaction** — a failure anywhere leaves the database exactly as it was.

## The order, and why it matters

| # | Step |
|---|---|
| 1 | the framework's own tables (`ddcore_patch`, `ddcore_rename`, …) |
| 2 | `beforeSchema` patches — the old shape is still in place |
| 3 | the plan, computed **after** step 2 |
| 4 | the additive DDL: renames, new tables and columns, declared conversions, indexes |
| 5 | the reference sweep for each DocType renamed in step 4 |
| 6 | installing new apps (roles, `afterInstall`), then fixtures |
| 7 | `afterSchema` patches — where a backfill lives |
| 8 | the drops, under `--prune`, planned and run **last**, against what the patches left |
| 9 | `afterMigrate` |

`afterMigrate` is not a boot hook: it runs inside the migration's transaction, before the
server answers, on every `ddcore migrate`, and not at all when the boot does not migrate
(`DDCORE_AUTO_MIGRATE=0`). Work that needs the server up, or has to run on every start, goes in
`onBoot` (see `conventions`).

Two of those placements are load-bearing. A `beforeSchema` patch can make the data fit
what the DDL is about to do, and the plan is computed after it so a patch that changes
the schema by hand is never overruled by a stale plan — **the planner is never a dead
end**. And the drops run after the patches, so a backfill can still read the column the
same migration removes. They are also *planned* after the patches: an orphan a patch already
dropped is not dropped twice, and one a patch wrote into is refused rather than emptied.

`ddcore migrate --dry-run` prints the plan in that order: the framework's own tables,
columns and indexes that a new binary adds (step 1) under `framework (before the patches)`,
then the app's DDL under `expand`, with the destructive statements under their own heading.
The `ok:` line of a real run counts all of them, and `ddcore doctor` reports them as pending
DDL. A dry run cannot run patches, so its drops are computed against the
database as it stands: under `--prune`, an orphan a pending `afterSchema` patch drops or
empties may show up as a drop, or as a refusal, that the real run will not make.
`ddcore doctor` adds what the meta no longer declares, which patches are pending, and which
rename declarations this database no longer needs.

## Renaming a field

Declare where it came from. The column is renamed, with its index, and the data stays put.

```ts
{ fieldname: "due_date", fieldtype: "Date", label: "Due date", renamedFrom: "vencimento" }
```

Without the declaration this is two unrelated facts to the planner — a new field and a
column nobody claims — so it adds an empty `due_date` and leaves `vencimento` orphaned.

A chain, for a database that skipped a release: `renamedFrom: ["a", "b"]`, oldest first.

Renaming `a` to `b` and giving the freed name to a **new** field in the same release works:
the rename runs before the add.

So does a chain across fields in one release, where the new name of one field is the old name
of another — `line` becomes `department` and `department` becomes `section`:

```ts
{ fieldname: "department", fieldtype: "Data", label: "Department", renamedFrom: "line" },
{ fieldname: "section", fieldtype: "Data", label: "Section", renamedFrom: "department" },
```

The renames run in the order the data needs — `department → section`, then
`line → department` — whatever order the fields are declared in. A swap (`a → b` with `b → a`)
or any longer cycle has no such order: one of the names is always taken, so the meta refuses to
load. Go through a third name, with a release in between.

`renamedFrom` does not follow the places that name a field by string — `titleField`,
`sortField`, `searchFields`, `uniqueKeys`, `fetchFrom`, a form script. Change those yourself;
the meta refuses to load while any of them points at a field that is gone.

`uniqueKeys` is the one on that list where editing it is all you have to do: the rename is
planned as a rename, Postgres carries the key's index across it, and nothing is rebuilt.

## Renaming a DocType

```ts
defineDoctype({ name: "Rental Contract", renamedFrom: "Contrato", … })
```

The table is renamed with every index it owns, including the primary key — and, on a site
with tenancy, its row-level security policy — and then every
stored reference to the old **name** is repointed: child `parenttype`, every `Dynamic
Link` discriminator, and the framework's own references — File, Comment, Version, ToDo,
Document Share, Email Delivery, Webhook Delivery, Audit Event, notifications and the import
ledger. A `Link`'s target comes from the meta, so it follows on its own —
and the meta refuses to load while a `Link` still points at the old name, which is what
stops a rename from being half done.

**Not swept, deliberately:** a queued job's `args`, which may embed the old name — drain
the queue before migrating; and `tab_version.data`, whose historical diffs embed it,
because rewriting history would be worse than leaving it.

## Changing a business key

A `uniqueKeys` entry is one partial unique index, named after the key rather than after its
fields — which is what decides the cost of each kind of change.

| Change | What migrate does |
|---|---|
| add a key | one `CREATE UNIQUE INDEX` |
| remove a key | the index is dropped, and **`--prune` is not needed** — dropping an index loses no row |
| rename the key | the old index is dropped and a new one created; no data moves |
| edit or reorder `fields` | drop and recreate under the same name |
| rename a *component field* | neither: the index follows the column |

Adding a key to a table that already holds duplicates is the one case with no guard in front
of it. `CREATE UNIQUE INDEX` fails with Postgres's own message — `could not create unique
index … Key (…)=(…) is duplicated` — and, because the whole migration is one transaction,
nothing at all is applied. Find them first:

```sql
SELECT customer, number, count(*)
  FROM tab_invoice
 WHERE customer IS NOT NULL AND customer <> ''
   AND number   IS NOT NULL AND number   <> ''
 GROUP BY customer, number HAVING count(*) > 1;
```

The `WHERE` matters: it is the index's own predicate, so a row with an empty component is not
a duplicate and will not block the index.

## Index names

A field's index (`unique`, `searchIndex`, a Link) is `<table>__<fieldname>`, a key's is
`<table>__uk_<name>`, and the table's own are `<table>__modified` (`<table>__parent` on a child
table). The primary key keeps the name Postgres gives it, `<table>_pkey`.

The double underscore is the separator because no table name holds one (the snake case of a
DocType name never does), and Postgres keeps tables and indexes in a single namespace: with one
`_`, the index of `Product.model` was `tab_product_model`, the table of a `Product Model`
DocType, and migrate failed with `42P07` (#149). The first `__` of an index name is where its
table ends, so no two tables' indexes share a name either.

Postgres keeps 63 bytes of a name, so a longer one becomes its first 54 bytes, `_` and 8 hex
digits of a hash of the whole name — the same every run, and distinct for two fields that share
a long prefix.

A database migrated by an older release holds its indexes under the names that release gave
them: `<table>_<fieldname>` before #149, or the 63 bytes Postgres cut a long name to before
#144. The next migrate renames each (`rename index` in the plan) instead of building it again —
a change to the catalog that leaves the rows and the index alone — and runs those renames before
it creates any table, so a release that adds `Product Model` beside an old `tab_product_model`
index migrates in one run. SQL of your own that names an index (a patch, a `DROP INDEX`) has to
use the new name.

## Changing a fieldtype

A change is made without asking only when the new column type holds every value the old
one had, for every row, without consulting the data:

| From → to | Example | |
|---|---|---|
| anything → `text` | Currency → Data | automatic |
| `bigint` → `double precision` | Int → Float | automatic |
| `bigint` → `numeric(21,9)` | Int → Currency | automatic; overflows loudly past 10¹² |
| `double precision` → `numeric(21,9)` | Float → Currency | automatic |
| `text` → anything | Data → Currency | **refused** |
| `numeric(21,9)` → `double precision` | Currency → Float | **refused** — loses exactness |
| `timestamptz` ↔ `date` | Datetime ↔ Date | **refused** — timezone-dependent |
| no cast at all | Currency → Check, Date → Time | **refused** |

A refusal stops the whole migration and applies nothing. It is not pedantry: `text` to
`numeric` aborts on the first row Postgres cannot parse, and an aborted `ALTER` on a table
you cannot lock is an outage with no route forward.

To accept Postgres's own cast on data you have checked:

```ts
{ fieldname: "quantity", fieldtype: "Int", label: "Quantity", convert: { from: "Data" } }
```

`from` names the fieldtype whose column the database still has, so the declaration cannot
quietly authorise a different conversion two releases later. It carries no SQL: a
conversion a plain cast cannot express is what the route below is for.

## Expand → backfill → validate → contract

When the conversion is not a cast — money written as `"R$ 1.250,00"`, a `Select` whose
values changed meaning, a `Link` retargeted — move the data across releases instead.

**Release 1 — expand.** The new field arrives beside the old one. Nothing is removed.

```ts
{ fieldname: "amount_text", fieldtype: "Data",     label: "Amount", hidden: true, readOnly: true },
{ fieldname: "amount",      fieldtype: "Currency", label: "Amount" },
```

**Release 1 — backfill.** `patches/0004_backfill_amount.ts`:

```ts
import { definePatch } from "@ddcore/sdk";

export default definePatch({
  description: "amount_text (Data) → amount (Currency)",
  execute(ctx) {
    ctx.sql(`UPDATE tab_invoice
                SET amount = NULLIF(regexp_replace(amount_text, '[^0-9.-]', '', 'g'), '')::numeric
              WHERE amount_text IS NOT NULL AND amount IS NULL`);
  },
});
```

No `phase`: the default `afterSchema` is right, because the column has to exist first.

**Release 2 — validate and contract.** `amount_text` leaves the meta, and a `beforeSchema`
patch refuses to let the release proceed while any row is unconverted:

```ts
import { definePatch } from "@ddcore/sdk";

export default definePatch({
  phase: "beforeSchema",
  description: "validate the backfill, then retire amount_text",
  execute(ctx) {
    const left = ctx.sql(`SELECT count(*)::int AS n FROM tab_invoice
                           WHERE amount_text IS NOT NULL AND amount IS NULL`)[0].n;
    if (left) ddcore.throw(`${left} invoice(s) still have no amount`);
    ctx.sql(`ALTER TABLE tab_invoice DROP COLUMN amount_text`);
  },
});
```

Because it all runs in one transaction, a failed validation rolls the drop back with
everything else. There is no half-migrated state to recover from — and validation gating
contraction costs no machinery at all.

Note the patch drops the column itself rather than leaving it to `--prune`. That is the
contract step: `--prune` refuses to drop anything that still holds data, so discarding
data a backfill has already copied is a deliberate act, recorded in `ddcore_patch` with
the author's name on it, not a side effect of a flag.

### Contract in the same release

When every site is deployed with one `ddcore migrate` per release and the backfill and the
contraction have to ship together, make **both** patches `afterSchema` and let the filename
order them:

```
patches/0003_backfill_amount.ts      afterSchema — copies amount_text into amount
patches/0004_retire_amount_text.ts   afterSchema — validates, then drops amount_text
```

Not `beforeSchema` for the contraction: step 2 runs before step 7, so it would drop the
column before the backfill had read it. The result is the same with or without `--prune` —
prune plans its drops after both patches, finds `amount_text` gone, and has nothing to do.
Two releases remain the safer route when a site may skip one, or when the backfill is large
enough to enqueue.

## Patches

`patches/NNNN_name.ts`, discovered by the path and run once, in filename order, recorded in
`ddcore_patch` by `(app, name)`.

```ts
import { definePatch } from "@ddcore/sdk";

export default definePatch({
  phase: "beforeSchema",        // or "afterSchema", the default
  description: "one line, shown by migrate and doctor",
  execute(ctx) { ctx.sql("UPDATE …", ["arg"]); },
});
```

A bare `export function execute(ctx)` still works and is `afterSchema`.

- **`ctx.sql` is the only write-SQL in the framework**, and it exists only inside a patch.
  `ddcore.db.sql` is read-only everywhere else. A backfill must not be a row-by-row walk
  through the lifecycle: that rewrites `modified` on every row and writes a Version per
  row, an audit trail saying a person edited data a migration moved.
- **A patch does bounded work.** It holds the migration's locks for its whole duration. If
  the backfill is large, enqueue it (`ddcore.enqueue`) and let the next release's
  `beforeSchema` validation refuse to contract until it has finished.
- **Nothing at module scope.** A patch module is loaded with every other file; only
  `execute` is deferred to the migration.
- **Never delete a patch file.** It is the history, and `ddcore_patch` is what stops it
  running twice.
- **A first install records patches without running them.** A patch describes a change to
  data a new database does not have; seeding is what `afterInstall` and fixtures are for.

## Retiring a declaration

`renamedFrom` and `convert` go inert once they have been applied — they plan nothing when
the old state is gone. Deleting one **too early** is what breaks a site that has not
migrated yet: the old column becomes undeclared.

`ddcore doctor` answers this for the database in front of it:

```
renames:    2 applied, 2 retirable in this database
              Project.budget renamedFrom "orcamento"  → renamedFrom retirable here; …
```

No checkout can know about other sites, so the rule is: **keep the declaration until every
deployed site reports it retirable**, then delete it. And if you get it wrong, `--prune`
refuses to drop a column that still holds data and names it, rather than emptying it.

## `--prune`

Drops the columns and tables the meta no longer declares — and only the empty ones. A
non-empty one is refused, with the column named and two ways forward: declare the rename,
or drop it yourself in a patch. Emptiness is checked after the `afterSchema` patches, so a
patch that drops or empties the orphan in the same run is what the check sees. `ddcore
doctor` lists the orphans either way.

`ddcore dev --auto-migrate` never prunes.

## Single DocTypes

`isSingle: true` creates a normal table with a fixed `singleton` primary key and a
CHECK constraint on identity and draft status. Field additions, declared field
renames, conversions, child tables and declared DocType renames use the normal
migration machinery. A DocType rename keeps the document identity `singleton`.

Switching an existing table between regular and Single metadata is refused. Plan
an explicit data migration instead; the framework never chooses a settings record
from existing rows or silently discards records. Migration remains idempotent.

## The 0.17 key rename: `name` → `id`

From 0.17 the document key column is `id`. On a database written by an earlier release,
`ddcore migrate` renames `name` to `id` on every `tab_*` table (and on `ddcore_notification`)
before anything else reads the database — before step 1, the `beforeSchema` patches and the
plan — so every patch, `beforeSchema` or `afterSchema`, already sees `id`. `--dry-run` shows
the plan as it would be after that rename. It is `ALTER TABLE … RENAME COLUMN`: the primary key,
the Single CHECK constraint and every index follow the column in place, and no data moves.
On a database that already has `id`, it does nothing.

The core's reference columns move through ordinary `renamedFrom` declarations on the core
DocTypes: `reference_name` → `reference_id` (Comment, ToDo, Email Delivery, Webhook Delivery,
notifications), `share_name` → `share_id` (Document Share), `attached_to_name` →
`attached_to_id` (File), `target_name` → `target_id` (Audit Event), and Version's `docname`
→ `doc_id`.

There is no alias. `upgrade-0.17` is the checklist for moving an app's source across. In short, an app's own code and patches say `id` where they said `name`: `doc.id`,
filters and `fields` on `id`, `titleField: "id"`, `idGeneration` for `naming`, `idLabel` for
`nameLabel`, an `id_series` field for `naming_series`, `{id}` in a Vault key template. After
the rename `name` is an ordinary fieldname: a DocType may declare one, and it is not the key.
A pending patch whose SQL still says `name` fails on 0.17; change it to `id`.

`ddcore export` writes the key as an `id` column from 0.17 on; a consumer of an older export
reads its `name` column instead. To carry a 0.16 site across, restore its backup with
`ddcore restore`, which migrates it.
