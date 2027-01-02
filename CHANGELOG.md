# Changelog

Changes that matter to an app built on ddcore, newest first. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/); versions follow the policy in
[`docs/agent/conventions.md`](docs/agent/conventions.md). Anything under **Breaking** carries the
upgrade path, and apps should keep their `ddcore:` range below that release until they have
taken it.

This file holds `Unreleased` and the current minor series. Each older series has its own file
under [`docs/changelog/`](docs/changelog/): [0.34](docs/changelog/0.34.md), [0.33](docs/changelog/0.33.md), [0.32](docs/changelog/0.32.md), [0.31](docs/changelog/0.31.md), [0.30](docs/changelog/0.30.md), [0.29](docs/changelog/0.29.md), [0.28](docs/changelog/0.28.md), [0.27](docs/changelog/0.27.md), [0.26](docs/changelog/0.26.md), [0.25](docs/changelog/0.25.md), [0.24](docs/changelog/0.24.md), [0.23](docs/changelog/0.23.md), [0.22](docs/changelog/0.22.md), [0.21](docs/changelog/0.21.md), [0.20](docs/changelog/0.20.md), [0.19](docs/changelog/0.19.md), [0.18](docs/changelog/0.18.md), [0.17](docs/changelog/0.17.md), [0.16](docs/changelog/0.16.md), [0.15](docs/changelog/0.15.md), [0.14](docs/changelog/0.14.md), [0.13](docs/changelog/0.13.md), [0.12](docs/changelog/0.12.md), [0.11](docs/changelog/0.11.md), [0.10](docs/changelog/0.10.md), [0.9](docs/changelog/0.9.md), [0.8](docs/changelog/0.8.md), [0.7](docs/changelog/0.7.md), [0.6](docs/changelog/0.6.md), [0.5](docs/changelog/0.5.md), [0.4](docs/changelog/0.4.md), [0.3](docs/changelog/0.3.md), [0.2](docs/changelog/0.2.md), [0.1](docs/changelog/0.1.md).
The binary serves them all: `ddcore://changelog` is this file, `ddcore://changelog/<minor>` an
older series, and `whats_new` reads across every one of them.

<!-- #region releases -->
## Unreleased

## 0.35.14 — 2027-01-02

### Changed

- **A card in a list is easier to select by touch.** The card's whole top left corner ticks it, at least 44 by 44 pixels, where only
  the 18 pixel box did and a tap beside it opened the document. On a touch screen the box itself is 24 pixels.

## 0.35.13 — 2027-01-01

### Added

- **`onDelete` on a Link and a Dynamic Link.** The field says what deleting its target does to the row that holds it: `"block"`,
  the default, refuses the delete as before; `"setNull"` empties the field (a Dynamic Link's type field too); `"cascade"` deletes
  the document as well, with its hooks. Everything that blocks is checked before anything changes. An `onTrash` written only to
  clear or delete what points at a document can go. See "Deleting a document others link to" in `controller-api`. (#213)
- **The desk says what a delete does before doing it.** The dialog counts the documents that will go along and the ones that will
  lose their link, and names what blocks. REST has it as `POST /api/resource/<DocType>/<id>/delete_preview`. (#213)

### Changed

- **A document that links to itself can be deleted.** Its own link used to refuse the delete.

## 0.35.12 — 2026-12-31

### Changed

- **A Check filter on a list has a third state.** A click goes from no filter to yes, to no, and back to no filter, where it
  used to stay between yes and no until "Clear filters". No is drawn as a box with an x, and the label says which one is in
  force ("Is supplier: No"), so it no longer looks like no filter. A report's Check filter keeps its two states. See `form-api`.

## 0.35.11 — 2026-12-31

### Fixed

- **A sidebar link with a filter is highlighted.** An item whose `route` carries a query (`/app/Order?status=Open`) is lit
  while the page has those parameters, also through the short `/app/<DocType>` route, and only the most specific item is lit,
  not the plain list as well. On a record's form, or without the filter, it stays lit when it is the menu's only link to that
  DocType. See `report-api`.

## 0.35.10 — 2026-12-30

### Added

- **A list can limit what a Link filter offers.** `defineListView(…, { filterQueries: { supplier: () => ({ filters }) } })`
  takes the answer `frm.setQuery` takes, for a standard filter that is a Link or a table of Links. See `form-api`. (#212)

## 0.35.9 — 2026-12-30

### Changed

- **The form follows the permissions on its document.** A document whose `write` is denied by a controller's (or an
  extension's) `hasPermission`, `ifOwner`, a scope or the workflow state opens read-only and without Save, instead of failing on
  save; one shared for writing opens editable. Delete, Submit, Cancel, Amend and Rename follow too. `frm.perm` holds the answers
  for the document, and REST answers them as `_perm` with each saved document. `hasPermission` is now asked about these
  actions on each read of a document. Nothing to declare; a form script that repeated the rule can drop it. See `form-api`. (#211)

## 0.35.8 — 2026-12-29

### Changed

- **A list keeps each text on one line.** A Data, Link or other text column too long for the space the table has is cut with an
  ellipsis, and the whole text shows on hover (a Link's with its id after it). Dates, numbers and indicators are never cut.
  A Select tells its whole choice on hover too. (#210)
- **The desk shows a hot reload that was refused.** `ddcore dev` used to say it only in its log, while the desk went on with
  the previous apps. Now the reason stays on every page until a reload succeeds. (#209)

### Fixed

- **A list opened with one of its `filterOptions` shows the choice's label.** A link such as `?status=overdue` left the raw
  value (`overdue`) in the filter instead of its label. (#210)
- **`ddcore dev` notices a new `ddcore` range.** The site's range in `ddcore.json` is read again on each reload, and a change
  to it reloads, so a pull that raises it no longer runs the new apps on the old binary without a word. `ddcore mcp` does
  the same. See `conventions`. (#209)

## 0.35.7 — 2026-12-29

### Added

- **A form can highlight one button and keep Save.** `frm.addButton(label, fn, { primary: true })` draws it as primary, beside
  Save; `{ group }` names the menu, and a text still does. See `form-api`. (#208)

### Changed

- **A form's header keeps its actions together.** Beside a long title they go to the next row as a block, aligned to the
  right, where they used to split between the two rows. On a phone their menus no longer open past the left edge. (#208)

## 0.35.6 — 2026-12-28

### Changed

- **The docs say how a text filter compares.** `like` and `not like` ignore case and accents, and `=` does not. It always
  worked this way; an app that swapped accented letters for `_` can drop that. See `controller-api`. (#206)
- **The docs warn that a numbered id is a lock.** An insert that takes a number from a series or a `{###}` format holds that
  counter until the transaction ends, so an app that alternates `ddcore.db.lock` and inserts can deadlock. Take every lock
  before the first insert. See `controller-api`. (#207)

## 0.35.5 — 2026-12-28

### Added

- **A translation can hold for one DocType or field.** A catalogue row keyed `Helpdesk Ticket.status:Closed` (or
  `Helpdesk Ticket:Tickets`, for the DocType's own label) wins over the plain key there and nowhere else, for a state that
  agrees in gender or a word two apps mean differently. `i18n extract` lists as `conflict` the keys two apps translate
  differently, without failing `--check`. Existing catalogues read as before. See `i18n`. (#201)
- **A document between two values of a scope can be reached from both.** `scopeMatch: { Unit: "any" }` on a DocType with two
  or more Links to `Unit` lets a user scoped to either one reach the document, where the default asks for every Link to be in
  scope. It holds for lists, direct reads, notifications and writes. Without it nothing changes. See `scopes`. (#205)
- **A notification rule says where its notice opens.** `desk.url` in `defineNotification` returns a path of this site, such
  as a page served by `www`, and the inbox opens it instead of the document. An address on another site is refused, and
  the recipient must still be able to read the document. Without it nothing changes. Run `ddcore migrate`. See
  `notifications`. (#202)

### Fixed

- **`setValue` and `dbSet` read `creation` and `modified` on the site's clock.** A value without an offset was read as UTC,
  so a backdated document landed hours away from where a filter on the same text looked for it. An offset still keeps its
  instant, and a text that is not a date is now a `ValidationError`. Code that worked around it by writing the offset keeps
  working. (#203)

## 0.35.4 — 2026-12-24

### Changed

- **The sidebar is denser.** Its items take 30px instead of 36px, and the headings less room, so more of a long workspace
  shows without scrolling. The phone's drawer keeps the taller rows.

## 0.35.3 — 2026-12-23

### Added

- **An app can put links in the sidebar's footer.** `desk.links` in `defineApp` lists entries shown under Notifications
  and To-Do in every workspace, for what anyone in the desk may need, such as an app or a manual served by `www`. They
  take the keys of a workspace's `sidebar` item, `newTab` and `space` included. Without `links` nothing changes. See
  `conventions`, "What the app puts on the desk". (#204)

## 0.35.2 — 2026-12-23

### Added

- **A workspace link can open in a new tab.** `newTab: true` on a `sidebar` item, a `shortcuts` entry or an item of a
  `links` group, for an app or a manual served by `www` that should open beside the desk. Without it nothing changes.
  See `report-api`. (#200)

## 0.35.1 — 2026-12-23

### Added

- **The sign-in page can wear a tenant's look.** With the new **Use on the Sign-in Page** on in its `Site Tenant` (off by
  default), a tenant's logo, colours and fonts show at `/login?tenant=<slug>`, and in a browser that last worked in that
  tenant. Its look files are then public. A tenant without it, or that does not exist, shows the site's own look. Run
  `ddcore migrate`. See `tenancy`, "A tenant's look".

## 0.35.0 — 2026-12-23

### Added

- **A tenant can have its own look.** The Appearance section of `Site Tenant` holds the Desk's colours, sidebar, logo,
  browser icon, fonts and text size inside that tenant, laid over the site's `desk.theme` field by field. The sign-in page
  and the platform space keep the site's. Its files are served to that tenant's sessions only. See `tenancy`, "A tenant's
  look".
- **`desk.theme` reaches further.** New optional keys: `colors.link`, `title`, `selected`, `onSelected` and `control`,
  `sidebar` (`bg`, `text`, `active`, `onActive`), `radius` and `shadow`. See `conventions`.
- **A workspace's own page is in the sidebar**, as "Dashboard", when it has anything to show and the app's `sidebar` does
  not already list it.

### Changed

- **The Desk was redrawn.** Pages use the whole window (they stopped at 1400px), with larger titles, 36px controls,
  roomier rows and captions in sentence case; number cards share one strip, and shortcuts are a list beside the charts.
  `--primary` now marks the main action, the active item and the focus; links read `--link`, and what is pressed
  `--selected`. The class names an app's screens use (`.btn`, `.card`, `.input`, `.indicator`, `table.grid`) are the same,
  but not their sizes: look at a form script or `desk.include` that fixes a height or a width around them.

<!-- #endregion releases -->
