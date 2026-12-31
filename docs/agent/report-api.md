# Reports, workspaces, cards and charts

```ts
import { defineReport, _ } from "@ddcore/sdk";
export default defineReport({
  name: "Contracts Due", description: "Contracts that end within the chosen number of days.", refDoctype: "Contract", roles: ["Manager"],
  filters: [{ fieldname: "days", label: "Days", fieldtype: "Int", default: 90, reqd: true }, { fieldname: "property", fieldtype: "Link", options: "Property", label: "Property" }],
  execute(filters, ctx) {
    const rows = ddcore.db.getList("Contract", { filters: {/* … */}, fields: [/* … */], limit: 10000 });
    return {
      columns: [{ fieldname: "id", label: _("Contract"), fieldtype: "Link", options: "Contract", width: 140 }, /* … */],
      rows,
      summary: [{ label: _("Total"), value: 10, datatype: "Currency", indicator: "red" }],
      chart: { type: "bar", labels: [/* … */], datasets: [{ name: _("Revenue"), values: [/* … */] }] },
      charts: [{ type: "line", title: _("Default rate"), format: "Percent", labels: [/* … */],
        datasets: [{ name: _("INAD90"), values: [11.99, null] }, { name: _("A year earlier"), values: [10.28, 10.64], color: "gray" }] }],
    };
  },
});
```
Date filter defaults: `"Today"`, `"month_start"`, `"month_end"`, `"-11m"` (the first of the month, N months ago).
A summary card's `datatype` is `Currency`, `Int`, `Float`, `Percent`, `Data`, `Date` or `Datetime`,
and the card is formatted like a cell of that type (`Percent` takes `11.99`, not `0.1199`); without
one, a number is shown as a number and anything else as text.

A chart (`chart`, plus any in `charts`, drawn after it — two side by side when there is room) is
`{ type, title?, labels, datasets, stacked?, format? }`:
- `type`: `bar`, `line`, `pie`, `donut` or `heatmap`. A pie or donut draws its first dataset, one
  slice per label; a slice with no value, 0 or a negative takes no room. A heatmap is described below.
- A value may be `null`: a point not known yet, not 0. The line breaks there and no bar is drawn.
- `stacked: true` stacks a bar chart's datasets in one column per label.
- `format`: `Percent`, `Currency`, `Float` or `Int` — the axis and the tooltip print values as a cell
  of that type (the axis shows a currency in short form, `R$ 7,6 mi`). A dataset's own `format`
  overrides it in that series' tooltip.
- A dataset's `color` is one of `blue`, `green`, `orange`, `red`, `purple`, `gray`, `yellow`; a
  series without one takes the next colour no other series named, and gray is never handed out,
  so it is the colour for a reference series.

A `heatmap` is a matrix: a column per label, a row per dataset (top to bottom, the dataset's
`name` on the left), and each cell shaded by its value.
- The scale runs from the lowest known value to the highest. `min` and `max` set its ends, and a
  value beyond one is drawn as that end.
- `color` (one of the colours above, `blue` by default) is the scale's hue. It is mixed into the
  page's surface, so it reads in any `desk.theme`.
- A `null` is an empty cell, not 0.
- A cell prints its value, in short form, when there is room. The tooltip names the row and the
  column and prints the value in `format`, and a legend shows the scale's ends.
- Its `drill` is one array per dataset with one entry per label (`drill[row][col]`).
- `stacked` does not apply. The chart is as tall as its rows.

```ts
chart: {
  type: "heatmap", title: _("Receipts by weekday and hour"), format: "Int", color: "blue",
  labels: ["08", "09", "10", "11"],                         // columns
  datasets: [                                               // rows, top to bottom
    { name: _("Sunday"), values: [30, 73, 104, null] },
    { name: _("Monday"), values: [103, 178, 208, 218] },
  ],
  drill: [[{ weekday: 0, hour: 8 }, /* … */], /* one array per row */],
},
```
Route: `/app/report/<name>`; API: `GET /api/report/<name>?filters={...}`, and
`GET /api/report/<name>?meta=1` for the meta alone (label, filters, defaults) without running
`execute`, behind the same permission checks. The report page reads the meta first, so `execute`
always gets the filters the page sends: each filter's `default` (resolved: `Today`,
`month_start`…) or what the URL sets. It may refuse an empty required filter with
`ddcore.throw`: the page shows the error and keeps the filter card.
The report page keeps its filters in the URL, one query parameter per filter fieldname
(`/app/report/Rates?risk_band=6&group_by=Age%20Range`): a filter changed on the page rewrites
it, and a link opens the report on that cut. A parameter the report has no filter for is
ignored, a filter left out takes its `default`, and an empty one (`risk_band=`) stays empty.
The report page sorts by a click on a column header and exports CSV or XLSX.
It takes the whole width of the window. A column's `width` is its least one, in pixels: leave it
out of a numeric column, which is then as wide as its content (any other column without one is at
least 100). The room left over is shared out among the columns, and a label wraps when its column
is short of room.
A filter is a field (`fieldname`, `label`, `fieldtype`, `options`, `default`, `reqd`), and its
`description` is drawn under its input, as in a form. The filter row is aligned by the top —
labels on one line, inputs on one line — so a description or an error below one filter leaves its
neighbours where they are; a `Check` lines its box up with the other inputs. A long description
that would make the card uneven takes `descriptionPlacement: "tooltip"`, as a form field does:
it moves behind an info icon after the label (in the card and in the table's toolbar alike).
Any other value than `"below"` or `"tooltip"` fails the load.
A filter that shapes the table rather than the cut being read — how rows are grouped, how many
are shown — takes `placement: "table"`: the page draws it in the toolbar above the table, its
label beside the input and beside the export, instead of in the filter card. It is still a
filter in every other way (the URL, `default`, a `drill` setting it), and a form's Report field,
which shows no filters, ignores it. Until a result draws the table it stays in the card. Any
other `placement` fails the load. While only these filters change, the table keeps the tallest
height it has had, so a grouping with fewer rows does not shorten the page and pull the scroll up;
a change to any other filter, or a drill, lets it go.

```ts
filters: [
  { fieldname: "year", label: "Year", fieldtype: "Int" },
  { fieldname: "group_by", label: "Group By", fieldtype: "Select", options: "Store\nBrand", default: "Store", placement: "table" },
  { fieldname: "top", label: "Rows", fieldtype: "Select", options: "10\n20\nAll", default: "10", placement: "table" },
],
```

The footer adds up every numeric column but `Percent`, over the rows on screen. When a sum means
nothing (percentage-point changes, people counted in more than one group), return `totals`: the
footer draws that row instead, one value per column fieldname, and leaves a column it omits
empty; a text value in the first column replaces the "Total" label, and `totals: {}` draws no
footer. The export takes the same row. In a form's Report field, the report's `totals` is left
out while the grid's search or filters hide rows, since it counts all of them.

Subtotal rows: a row carrying `subtotal: true` (not a column, like `drill`) closes the group of
records before it, back to the previous subtotal. It is drawn like the footer (bold, a top
border), and its cells are text: a `Link` cell holds the label, drawn and exported as written,
not as a link to a document. A header sort orders the records within each group and keeps each
subtotal after its group; the footer's sum, "select all" and the selection leave subtotals out;
the export keeps them in place. In a form's Report field the search and the filters look at the
records only, and a subtotal stays while every record of its group does. Only `true` counts, so a
column named `subtotal` holding a number does not turn rows into subtotals.

```ts
rows: [
  { unit: "U1", employee: "E1", participation: 100 },
  { unit: "U1", employee: "E2", participation: 0 },
  { unit: _("Total {0}: {1} of {2} took part", [unit.title, 1, 2]), participation: 50, subtotal: true },
],
```

Drill-down: a row carrying `drill` (filter fieldname → value) is clickable on the report page,
and a click reopens the report with those filters over the ones the user set. A chart takes
`drill` too, one entry per label (`null` for a label with no drill-down), for its bars, points
or slices. The click goes through the URL, so Back returns to the previous cut. Only the
report's own filters are taken, and `null` empties one. `drill` is not a column, and a
workspace chart or a form's Report field ignores it.

```ts
execute(f) {
  const next = f.group_by === "Risk Band" ? "Age Range" : null;
  const rows = groups.map((g) => ({ group: g.label, rate: g.rate, customers: g.customers,
    drill: next && { risk_band: g.band, group_by: next } }));
  return {
    columns: [/* … */], rows,
    totals: { group: _("All customers"), rate: overall.rate, customers: overall.customers },
    chart: { type: "bar", labels: rows.map((r) => r.group), datasets: [{ name: _("Rate"), values: rows.map((r) => r.rate) }],
      drill: rows.map((r) => r.drill) },
  };
},
```
A column draws its values as indicators when it carries a Select's `optionColors` or
`optionIcons` (and `optionIconOnly`), as a field does (see `fieldtypes`); a column named
`status` is an indicator either way.
An `Attach Image` column draws its value — a file URL, `/files/…` or `/private/files/…` — as a
thumbnail (the variant `ddcore.files.thumbUrl` names, loaded as it scrolls into view) that opens
the image in a new tab without counting as a click on the row; an empty value draws nothing, and
an export carries the URL. A private file is fetched with the user's session, so the File's read
access applies: `{ fieldname: "photo", label: _("Photo"), fieldtype: "Attach Image", width: 64 }`.
A `Report` field shows a report inside a form, its filters taken from the document
(`reportFilters: { course: "id" }`); see `fieldtypes`, "Form grids".

A report's `name`, its column labels and its chart labels are all human-facing: `label:` in the
definition is a catalogue key the server translates (a report's `label` defaults to its `name`,
which is then the key), and anything built inside `execute` goes
through `_()`. A status is its own key — `_(row.status)` — because a Select value is canonical
English. See `i18n`.

`description:` is one more line of that kind: a catalogue key, translated like `label`, drawn under
the report's title. Say what the report shows and how to read it.

```ts
import { defineWorkspace } from "@ddcore/sdk";
export default defineWorkspace({
  name: "Sales", label: "Sales", icon: "briefcase", roles: ["Manager"],
  sidebar: [{ label: "Overview", route: "/app/workspace/Sales", icon: "layout-dashboard" }, { label: "Contracts", doctype: "Contract", icon: "notepad-text" }, { label: "Records" /* no link = a heading */ }, { label: "Report X", report: "Report X" }],
  shortcuts: [{ label: "Contracts", doctype: "Contract", icon: "notepad-text" }],
  numberCards: [
    { name: "active", label: "Active Contracts", doctype: "Contract", filters: { status: "Active" }, color: "green", route: "/app/Contract?status=Active" },
    { name: "overdue", label: "Total Overdue", doctype: "Entry", filters: { status: "Overdue" }, aggregate: "sum:balance", color: "red" },
    { name: "month", label: "Received This Month", method() { return { value: 10, formatted: ddcore.utils.formatCurrency(10) }; } },
  ],
  charts: [{ name: "revenue", label: "Monthly Revenue", type: "bar", method() { return { type: "bar", labels: [/* … */], datasets: [{ name: _("Revenue"), values: [/* … */] }] }; } }],
  links: [{ label: "Records", items: [{ label: "People", doctype: "Person" }] }],
});
```

A workspace chart's `method()` returns the same chart a report does; its `type` is the
definition's when the result has none.

What guards a card and a chart:

- The workspace `roles` gate the workspace in boot and its `/api/workspace/{name}/card|chart`
  endpoints; a workspace without `roles` is open to every signed-in user. A desk user whose
  roles open none of the space's workspaces lands on a page that says so, names the account
  and offers Sign out (boot's `workspacesDenied`); give every desk role a workspace.
- A `doctype` card also checks `read` on its DocType, and counts with the user's permissions.
- Boot sends each reader only the entries they may open: a `sidebar`, `shortcuts`, `links`,
  `numberCards` or `charts` entry whose `doctype` or `refDoctype` the reader cannot read, or whose
  `report` their roles do not open, is left out, and so is a sidebar heading or a `links` group
  that had entries and is left with none. An entry has no `roles` of its own: its DocType's
  permissions and its report's `roles` decide.
- A card or chart `method()` runs **as the calling user with no DocType check**: the workspace
  `roles` are its only gate. `ddcore.db.getList` inside it still applies the user's permissions,
  but `ddcore.db.sql` and `getAll` do not, so a role the workspace lets in sees numbers its
  DocType permissions would hide. Declare the DocType the method reads with `refDoctype`, and
  the card or chart answers 403 to a user without read on it:
  ```ts
  numberCards: [{ name: "logins", label: "Logins", refDoctype: "Portal Login Log",
    method() { return { value: ddcore.db.sql("select count(*) n from tab_portal_login_log")[0].n }; } }],
  ```
  A method that reads several DocTypes, or decides per document, checks inside with
  `ddcore.hasPermission(doctype, "read")` (see `controller-api`) and returns nothing it may not.

<!-- icons:begin — generated from desk/icons/icons.json by `go test ./desk/icons -update` -->
Icons: a subset of lucide, the only names the desk draws: `activity`, `alarm-clock`, `alert-triangle`, `archive`, `archive-restore`, `arrow-down`, `arrow-left`, `arrow-left-right`, `arrow-right`, `arrow-up`, `arrow-up-down`, `arrow-up-right`, `at-sign`, `award`, `baby`, `badge-check`, `badge-percent`, `ban`, `banknote`, `bar-chart-3`, `barcode`, `bed`, `bell`, `bell-off`, `bell-ring`, `bike`, `bold`, `book`, `book-open`, `bookmark`, `bot`, `box`, `boxes`, `briefcase`, `brush`, `bug`, `building`, `building-2`, `bus`, `calculator`, `calendar`, `calendar-check`, `calendar-clock`, `calendar-days`, `calendar-plus`, `camera`, `car`, `chart-area`, `chart-bar`, `chart-gantt`, `chart-line`, `chart-pie`, `check`, `check-square`, `chevron-down`, `chevron-left`, `chevron-right`, `chevron-up`, `chevrons-down-up`, `chevrons-up-down`, `church`, `circle`, `circle-alert`, `circle-check`, `circle-dollar-sign`, `circle-question-mark`, `circle-stop`, `circle-x`, `clipboard`, `clipboard-check`, `clipboard-list`, `clock`, `cloud`, `cloud-download`, `cloud-upload`, `code`, `coffee`, `cog`, `coins`, `compass`, `contact`, `copy`, `cpu`, `credit-card`, `cross`, `database`, `dollar-sign`, `download`, `droplet`, `dumbbell`, `eraser`, `euro`, `external-link`, `eye`, `face-slightly-smiling`, `factory`, `file`, `file-archive`, `file-check`, `file-pen`, `file-plus`, `file-search`, `file-spreadsheet`, `file-text`, `file-x`, `files`, `filter`, `fingerprint-pattern`, `flag`, `flame`, `flower`, `folder`, `folder-open`, `folder-plus`, `folder-tree`, `gauge`, `gift`, `git-branch`, `globe`, `graduation-cap`, `grip-vertical`, `hammer`, `hand-coins`, `hand-heart`, `hand-helping`, `handshake`, `hard-drive`, `heading-2`, `heading-3`, `heart`, `heart-handshake`, `heart-pulse`, `history`, `home`, `hospital`, `hotel`, `hourglass`, `house`, `id-card`, `image`, `inbox`, `info`, `italic`, `kanban`, `key`, `key-round`, `keyboard`, `landmark`, `laptop`, `layers`, `layout-dashboard`, `layout-grid`, `layout-list`, `leaf`, `library`, `lightbulb`, `link`, `link-2`, `list`, `list-checks`, `list-filter`, `list-ordered`, `list-tree`, `locate-fixed`, `lock`, `lock-open`, `log-in`, `log-out`, `mail`, `mail-open`, `map`, `map-pin`, `maximize-2`, `medal`, `megaphone`, `menu`, `message-circle`, `message-square`, `messages-square`, `mic`, `minimize-2`, `minus`, `monitor`, `moon`, `more-horizontal`, `move`, `music`, `navigation`, `network`, `newspaper`, `notebook`, `notepad-text`, `octagon-alert`, `package`, `package-check`, `package-plus`, `palette`, `panel-left`, `panel-right`, `paperclip`, `pause`, `pen`, `pencil`, `pentagon`, `percent`, `phone`, `phone-call`, `piggy-bank`, `pill`, `pipette`, `plane`, `play`, `plug`, `plus`, `power`, `printer`, `qr-code`, `quote`, `receipt`, `receipt-text`, `refresh-cw`, `repeat`, `rotate-ccw`, `rotate-cw`, `route`, `rss`, `save`, `scale`, `scan-barcode`, `scan-line`, `school`, `scissors`, `scroll-text`, `search`, `send`, `server`, `settings`, `share`, `share-2`, `sheet`, `shield`, `shield-alert`, `shield-check`, `ship`, `shirt`, `shopping-bag`, `shopping-cart`, `signature`, `sliders-horizontal`, `smartphone`, `sparkles`, `spline`, `square`, `square-kanban`, `stamp`, `star`, `stethoscope`, `sticky-note`, `store`, `strikethrough`, `sun`, `syringe`, `table`, `tag`, `target`, `terminal`, `thumbs-down`, `thumbs-up`, `ticket`, `timer`, `trash`, `tree-pine`, `trending-down`, `trending-up`, `trophy`, `truck`, `undo-2`, `unlink`, `upload`, `user`, `user-check`, `user-cog`, `user-minus`, `user-pen`, `user-plus`, `user-round`, `user-x`, `users`, `users-round`, `utensils`, `video`, `wallet`, `wand-sparkles`, `warehouse`, `webhook`, `wifi`, `workflow`, `wrench`, `x`, `zap`, `zoom-in`, `zoom-out`.
Other lucide names for some of them work too: `alert-circle` (`circle-alert`), `chart-column` (`bar-chart-3`), `check-circle` (`circle-check`), `circle-help` (`circle-question-mark`), `edit-2` (`pen`), `ellipsis` (`more-horizontal`), `fingerprint` (`fingerprint-pattern`), `help-circle` (`circle-question-mark`), `line-chart` (`chart-line`), `pie-chart` (`chart-pie`), `smile` (`face-slightly-smiling`), `square-check-big` (`check-square`), `triangle-alert` (`alert-triangle`), `unlock` (`lock-open`), `x-circle` (`circle-x`).
Any other name in a workspace, a sidebar item, a shortcut or a DocType's `icon` fails the load.
<!-- icons:end -->
A lucide icon the list lacks is a one-line addition to ddcore: ask for it in an issue.

`desk.home` in `ddcore.app.ts` sets the initial workspace.

A `sidebar` item whose `route` carries a query (`/app/Order?status=Open`) opens the list filtered, and is
highlighted while the page has those parameters. The most specific item wins, so the plain list's item is
not lit with it. On a record's form a filtered item is lit only when it is the sidebar's one link to that
DocType: with several filtered items, add a plain one to be lit there.

`newTab: true` on a `sidebar` item, a `shortcuts` entry or an item of a `links` group opens it in a
new browser tab, and the sidebar item and the shortcut show an `external-link` icon. Use it for what
is not the desk, such as an app or a manual served by `www`, so the reader keeps the list or form
they were on. Without it the link opens in the same tab.

```ts
sidebar: [{ label: "Purchasing App", route: "/purchasing", icon: "smartphone", newTab: true }],
```

A link for every desk user, in every workspace, goes in the sidebar's footer instead: `desk.links`
in `ddcore.app.ts` (see `conventions`, "What the app puts on the desk").

On a site with tenancy, `space: "platform"` or `space: "tenant"` on the workspace itself, or on
one of its `sidebar`, `shortcuts` or `numberCards` entries, shows it only in that space: the
platform space (where the operator manages tenants and what they share) or inside a tenant.
Without `space` it shows in both, except for an entry that opens a tenant-only DocType
(`space: "tenant"` on the DocType or its app). That covers an entry whose `doctype`, a card's
`refDoctype`, or the `refDoctype` of its `report` is such a DocType. It shows inside a tenant
only, and so does a grouped `links` item. An explicit `space` on the entry still wins. Without
tenancy the field is ignored. Boot leaves out what belongs to the other space, and its number
cards answer 404 there. Any other value fails the load. A workspace with no `space` of its own
stays in both spaces even when all of its entries drop out of one, so give a business workspace
`space: "tenant"` too. See `tenancy`.

```ts
export default defineWorkspace({
  name: "Back Office", label: "Back Office",
  sidebar: [
    { label: "Tenants", doctype: "Site Tenant", space: "platform" },
    { label: "Charges", doctype: "Charge", space: "tenant" }, // or space: "tenant" on Charge itself
    { label: "Banks", doctype: "Bank" }, // a shared reference table: both spaces read it
  ],
});
```

In a workspace, `label`, `title`, `description` and `category` are catalogue keys and are
translated by the server; `name`, `route`, `doctype`, `report` and `icon` are identifiers and
are left alone.
