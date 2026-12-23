# Changelog

Changes that matter to an app built on ddcore, newest first. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/); versions follow the policy in
[`docs/agent/conventions.md`](docs/agent/conventions.md). Anything under **Breaking** carries the
upgrade path, and apps should keep their `ddcore:` range below that release until they have
taken it.

This file holds `Unreleased` and the current minor series. Each older series has its own file
under [`docs/changelog/`](docs/changelog/): [0.33](docs/changelog/0.33.md), [0.32](docs/changelog/0.32.md), [0.31](docs/changelog/0.31.md), [0.30](docs/changelog/0.30.md), [0.29](docs/changelog/0.29.md), [0.28](docs/changelog/0.28.md), [0.27](docs/changelog/0.27.md), [0.26](docs/changelog/0.26.md), [0.25](docs/changelog/0.25.md), [0.24](docs/changelog/0.24.md), [0.23](docs/changelog/0.23.md), [0.22](docs/changelog/0.22.md), [0.21](docs/changelog/0.21.md), [0.20](docs/changelog/0.20.md), [0.19](docs/changelog/0.19.md), [0.18](docs/changelog/0.18.md), [0.17](docs/changelog/0.17.md), [0.16](docs/changelog/0.16.md), [0.15](docs/changelog/0.15.md), [0.14](docs/changelog/0.14.md), [0.13](docs/changelog/0.13.md), [0.12](docs/changelog/0.12.md), [0.11](docs/changelog/0.11.md), [0.10](docs/changelog/0.10.md), [0.9](docs/changelog/0.9.md), [0.8](docs/changelog/0.8.md), [0.7](docs/changelog/0.7.md), [0.6](docs/changelog/0.6.md), [0.5](docs/changelog/0.5.md), [0.4](docs/changelog/0.4.md), [0.3](docs/changelog/0.3.md), [0.2](docs/changelog/0.2.md), [0.1](docs/changelog/0.1.md).
The binary serves them all: `ddcore://changelog` is this file, `ddcore://changelog/<minor>` an
older series, and `whats_new` reads across every one of them.

<!-- #region releases -->
## Unreleased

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

## 0.34.8 — 2026-12-21

### Added

- **A users' MCP connector can be pinned to a tenant in its address, and says where it works.** `/api/mcp?tenant=<slug>`
  works as `X-Tenant` does, for a client that cannot send a header; the protected-resource document names that address
  as the resource. The new `whoami` tool, and the server's instructions, say who the connection is signed in as and the
  space its calls work in, with the tenants the person may name. A call refused for running in the platform space names
  `X-Tenant` and `?tenant=`. See `mcp`. (#188)
- **An `Attach Image` column draws a thumbnail.** In a report's table, on its page and in a form's Report field, and in a
  form's `Table` grid (a read-only cell, or any cell of a `gridEditMode: "dialog"` grid), an `Attach Image` value is a
  small thumbnail, the same `?w=` variant `ddcore.files.thumbUrl` asks for, loaded as it scrolls into view. A click
  opens the image in a new tab, not the row; an empty value draws nothing. A private file is fetched with the user's
  session, so the File's read access applies, and one that does not load draws an image icon in its place. An editable
  cell keeps its upload control, a cell `onCellClick` takes stays a button, and an export still carries the URL. In a
  report: `{ fieldname: "photo", label: _("Photo"), fieldtype: "Attach Image", width: 64 }`. See `report-api` and
  `fieldtypes`. (#199)
- **A dialog can tick several nodes of a tree (#198).** A `ddcore.ui.Dialog` field of type `Tree MultiSelect`, with
  a tree DocType in `options`, shows the tree with a checkbox per node, branches to open and a search, and its value is
  the list of ticked ids. Ticking a branch ticks what it holds. `dlg.setQuery` chooses the nodes shown (`filters`) and,
  with the new `selectable`, the ones that take a tick; it runs again when another field of the dialog changes. Dialog
  only for now. See `form-api` and `trees`.
- **A dialog's `setQuery` may return a promise**, to ask the server what to offer before a Link, a Table MultiSelect or
  a Tree MultiSelect searches (#198).

### Fixed

- **A chain of field renames in one release keeps its data, in any declared order.** With `department` renamed from
  `line` and `section` from `department`, migrate took the existing `department` column for one already renamed when
  `department` was declared first: `section` got its data, the new `department` was an empty column and the data stayed
  in an orphaned `line`, with migrate answering `ok`. The renames of a table now run in the order the data needs, and a
  cycle of renames longer than a swap is refused when the meta loads, as a swap already was. `ddcore doctor` also counts
  a field rename as retirable when its old name now belongs to another field. See `migrations`. (#197)
- **An operator's provider token on the users' MCP works where the desk lands them.** It always worked in the platform
  space, where an app's DocTypes answered "lives inside a tenant: enter one". With no `X-Tenant` it now lands where any
  other person's token does: the tenant they last worked in on the desk. (#188)
- **An operator whose desk was last in a tenant can sign in with single sign-on again.** The sign-in looked for their
  account in that tenant, where an operator has none, and answered `no_account`; it now reads it in the platform space
  and opens the session in the tenant. (#188)

## 0.34.7 — 2026-12-20

### Changed

- **A report takes the whole width of the window, and its columns fit their content.** The report page no longer stops
  at 1400px. In a report's table, on its page and in a form's Report field, a label wraps when its column is short of
  room, and a numeric column without `width` is as wide as its content instead of at least 100px. A declared `width` is
  still the column's least one: leave it out to let a number fit. See `report-api`.

## 0.34.6 — 2026-12-20

### Added

- **A Link can list some options first.** `frm.setQuery` and `dlg.setQuery` take `first`, the ids to put before the other
  options of a Link or a Table MultiSelect, and `firstLabel`, the heading over them. See "The options a Link lists first"
  in `form-api`.
- **`frm.setDfProperty(link, "quickCreate", false)`** leaves out the "+" inside a Link, for a field whose app has its own
  way to create the target.

### Fixed

- **A field's list stays with the field when the iPhone's keyboard is open.** Safari on iOS pans the page to keep the
  field above the keyboard, and the options of a Link, a Table MultiSelect or an autocomplete, and the date and colour
  pickers, were then placed as far above it as the page had moved, often out of sight, so a search looked as if it had
  found nothing. They now follow the part of the page that is visible, and never open under the keyboard.

## 0.34.5 — 2026-12-20

### Fixed

- **Tapping a field on an iPhone no longer zooms the page in (#195).** iOS zooms on a focused
  control whose text is under 16px, and the desk's is 14px or less. On touch devices every control
  that takes text is now 16px, in the desk, the sign-in and the portals, over any size a component
  or an app's stylesheet sets, and an editable grid gives its columns more room to match. With a
  mouse nothing changes, and pinch zoom stays. See "The desk's look" in `conventions`.
- **A Link search ignores the spaces around the typed text (#196).** `noteb ` found nothing where
  `noteb` found "NOTEBOOK", and a phone's keyboard leaves that space after each word it suggests.
  It applies to `GET /api/search/link` and the portal's search too; inner spaces still count.
- **A Link or Table MultiSelect says when its search failed (#196).** With no connection or a server
  error the list just closed, as if the record did not exist. The dropdown now says that the search
  failed, and the next keystroke tries again. A late failure of an older search changes nothing.

## 0.34.4 — 2026-12-19

### Added

- **A tool Single can warn about unsaved typing and keep it (#194).** `frm.markClean()`, called
  after loading and after saving, says that what is on screen is what the server has: from then on
  the form is dirty when its doc differs, with "Not saved", **Discard** and the prompt on leaving.
  `frm.markClean({ draftKey: id })` also keeps a draft per user and key. A tool that does not call
  it is never dirty, as before. See "A tool that edits a record" in `form-api`.

### Fixed

- **Switching tabs inside a form with unsaved changes no longer asks whether to leave it.** The tab
  goes to the URL as `?tab=`, which the prompt took for leaving.

## 0.34.3 — 2026-12-19

### Added

- **A dialog's Link can be filtered (#193).** `dlg.setQuery(field, (values) => ({ filters }))` on a
  `ddcore.ui.Dialog` limits what a `Link` or a `Table MultiSelect` searches, as `frm.setQuery` does
  on a form. It runs at each search with the dialog's current values. See `form-api`.

### Fixed

- **A `Table MultiSelect` works in a `ddcore.ui.Dialog` (#193).** It offered nothing to choose,
  because a dialog has no parent DocType to find the child's Link through. With `reqd`, an emptied
  one is now refused by the primary action, like any other empty field.

## 0.34.2 — 2026-12-19

### Fixed

- **`_linkTitles` no longer gives away a link the user may not read.** For a Link with a `permlevel`
  the user has no read on, the document left the field out but `_linkTitles` still carried the linked
  id and its title, child rows included. It affected `GET /api/resource/{doctype}/{id}` and the
  workflow actions, and, in 0.34.1, the answer of a controller method.

## 0.34.1 — 2026-12-19

### Changed

- **The desk warns in the console about a `frm.call` that would loop (#192).** `reload` defaults to
  `true`, so a call made from `refresh` reloads the form and runs `refresh` again. The warning names
  the method, once per open form; pass `{ reload: false }`. `form-api` now states the default.

### Fixed

- **`frm.call` keeps the form's workflow (#192).** The document in a controller method's answer came
  without `_workflow`, so the form lost its state and actions and showed the plain Submit button
  until it was opened again. It now carries `_workflow` and `_linkTitles`, as a GET does, so the
  title of a link the method changed shows too. An app that worked around it with
  `{ reload: false }` followed by `frm.reload()` can drop that.

## 0.34.0 — 2026-12-19

### Breaking

- **A `User Permission` that would not work is refused, and the document it allows cannot be
  deleted (#191).** Before, a typo in `allow` or `applicable_for` saved a rule that restricted
  nothing, and the user still saw everything. Every write path (form, REST, code, `dbSet`, import)
  now refuses:
  - an `allow` or `applicable_for` that is not a DocType;
  - a `for_value` that does not exist;
  - an `applicable_for` that has no link to `allow`;
  - a second copy of the same rule.

  Deleting a document that a rule allows is refused too: dropping a user's last rule along with it
  would leave them unrestricted. Upgrade path: run `ddcore doctor`, which lists the stored rules
  that do not work, and correct or delete them; stored rules are not changed by the upgrade. Code
  and tests that create a rule before the document it allows should create the document first, or
  pass `ignoreLinks: true`. See `scopes`.

### Added

- **The `User Permission` form has pickers (#191).** The DocType and "Applicable For" are lists, by
  label, and the document is searched by title. The list and the form's header show the document's
  title instead of its id.
- **A DocType picker for any app (#191).** `options: "DocType"` on a `Data` field makes it a list
  of DocTypes, checked on save. `emptyLabel` names the empty choice of one, or of a `Select`
  ("All DocTypes"). See `fieldtypes`.
- **`ddcore doctor` lists the `User Permission`s that do not work (#191)**, in every tenant.

### Fixed

- **Merging a shared document could lift a user's scope in another tenant (#191).** On a site with
  tenancy, a person restricted in two tenants, to each of the two merged documents, lost the rule in
  one of them and saw everything there. Each tenant keeps its own rules now, and a rename or a merge
  drops the cached scopes of every tenant it touches.
- **Renaming a DocType carries the `User Permission`s that name it (#191).** They kept the old
  name, and so restricted nothing.
- **The form's header no longer offers to type over a `titleField` that is a Link**, whose value is
  an id, and shows the linked document's title.

<!-- #endregion releases -->
