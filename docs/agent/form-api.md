# Form scripts (desk)

The file `doctypes/<snake>/<snake>.form.ts`, compiled by the server and loaded when the form opens.

```ts
import { defineForm, ddcore } from "@ddcore/desk-sdk";
import type { Entry } from "../../.ddcore/types";

defineForm<Entry>("Entry", {
  setup(frm) { frm.setQuery("category", () => ({ filters: { kind: frm.doc.kind } })); },
  refresh(frm) {
    frm.setDfProperty("settlements", "cannotAddRows", true);
    if (frm.isNew) return;
    frm.addIndicator(__("Balance: {0}", [ddcore.format.currency(frm.doc.balance)]), "red");
    frm.addButton(__("Record a payment"), () => settle(frm), __("Actions"));
    frm.setInnerGroupAsPrimary(__("Actions"));
  },
  onChange: { kind(frm) { frm.setValue("category", null); } },
  validate(frm) { /* return false to stop the save */ },
  afterSave(frm) {},
  afterDelete(frm) { /* the form's Delete succeeded; frm.doc is what was deleted */ },
});
```

## `frm`

`doc`, `doctype`, `meta`, `isNew`, `isDirty`, `docstatus`, `perm`, `getValue`, `setValue(field | {..}, value)`, `field(field)`,
`setDfProperty(field, prop, value)` (`hidden`, `readOnly`, `reqd`, `label`, `description`, `options`, `width`, `rows`, `cannotAddRows`, `cannotDeleteRows`,
`gridSort`, `gridSortable`, `gridExport`, `gridSelect`, `gridFilters`, `gridSearch`, `gridIndex`, `hideLabel`, `reportFilters`, and a Table's `loading`, see "A grid a script fills"), `refreshField(field)` (re-runs a Report field's report),
`setGridDfProperty(table, childField, prop, value)` (see "Grids: columns a script hides or relabels"), `setBanner(message | null, { color, actions })` (see "A notice at the top of the form"),
`setQuery(field, () => ({ filters, first, firstLabel }))`, `toggleDisplay/toggleReqd/toggleEnable`, `addButton(label, fn, group | { group, primary })`, `removeButton` (see "Buttons in the header"),
`setBackRoute(path | null, label?)` (see "The back button"),
`setPrimaryAction(label, fn)`, `setInnerGroupAsPrimary(group)`, `addIndicator(label, colour)`, `addChild(table, values)`, `removeChild(table, idx)`,
`setRowValue(table, row | rowId, field | {..}, value)`,
`addFieldButton(field, { label, icon, onClick, key })`, `removeFieldButton(field, key?)`,
`getSelectedRows(field)`, `clearSelection(field)`, `addGridAction(field, { label, onClick, condition, primary, key })`, `removeGridAction(field, key?)`,
`trigger(field)`, `save()`, `submit()`, `cancel()`, `reload()`, `discardChanges()`,
`call(method, args, { reload })` → calls the controller's `methods.<method>`, returns its result and, unless `reload` is `false`, reloads the doc (see "Calling a controller method"),
`onRealtime(event, handler)` → runs `handler(payload)` on each `ddcore.publish(event, …)` from the server while the form is open.

```ts
// a thread that shows new messages as they arrive; the server publishes
// ddcore.publish("my_app.chat", { session: doc.id }, { doctype: "Chat Session", id: doc.id })
defineForm("Chat Session", {
  onload(frm) {
    frm.onRealtime("my_app.chat", (p) => { if (p.session === frm.doc.id && !frm.isDirty) frm.reload(); });
  },
});
```

`isNew` is always `false` on a Single: before its first save the form already holds the declared
defaults, which are the settings in effect.

### Permissions on the document

`frm.perm` says what the user may do. On a saved document `write`, `delete`, `submit`, `cancel`,
`amend` and `share` are the server's answers for **that document**, after its owner (`ifOwner`), its
shares, its workflow state, the controller's `hasPermission` (an extension's too) and the user's
scopes. `create`, `export` and the rest, and everything on a new document, are the DocType's, as in
`frm.meta.permissions`.

The form follows it by itself: with `write` denied the fields are read-only and there is no Save, and
Delete, Submit, Cancel, Amend and Rename show only when they are allowed. A rule in `hasPermission`
needs no copy in the form script.

The answers come with the document, as `_perm` (see "HTTP API" in `cli`), and are renewed on each
save, transition, reload and `frm.call` that reloads. They are not part of `frm.doc`.

### Calling a controller method

`await frm.call(method, args, { reload })` resolves to what the method returned. `reload` defaults
to **`true`**: the form takes the document as the method left it, which drops unsaved edits, and
runs `refresh` again. Pass `{ reload: false }` for a method that only reads.

A call made from `refresh` must pass `{ reload: false }`. Without it, the call reloads the form,
the reload runs `refresh`, and `refresh` calls again, forever. The desk warns in the browser
console when it sees one.

```ts
defineForm("Plan", {
  async refresh(frm) {
    if (frm.isNew) return;
    const s = await frm.call("summary", {}, { reload: false });   // only reads
    frm.addIndicator(__("{0} pending", [s.pending]), "orange");
    frm.addButton(__("Recalculate"), () => frm.call("recalculate")); // changes the doc: reloads
  },
});
```

### Tool Singles

A Single declared `tool: true` (see "DocType properties" in `fieldtypes`) is a screen, not a
record. Its readers edit it, it is never saved, and it is never dirty unless the script asks for
it (see "A tool that edits a record" below). The script fills its fields
and rows and calls a service with what is on the form, and the primary button is the script's
own: Cmd/Ctrl+S runs it, after committing the field being typed, as it saves any other form. A Table declared `gridSelect: true` lets the reader tick the rows to act on, and the script
reads them with `frm.getSelectedRows` (see "Actions on a grid's selected rows"):

```ts
defineForm("Link Generator", {
  refresh(frm) {
    frm.addFieldButton("cpf", { icon: "search", label: __("Find Customer"), onClick: () => find(frm) });
    frm.setPrimaryAction(__("Generate Link"), async () => {
      const ids = frm.getSelectedRows("installments").map((r) => r.installment_id);
      const res = await ddcore.call("portal.services.desk.createLink", { customer: frm.doc.customer_code, ids });
      frm.setValue("link", res.url);
    });
  },
});
```

Use `ddcore.call`, never `frm.call`: a controller method sees the stored document, which for a
tool is only its defaults, and reloads the form from it.

#### A tool that edits a record

A tool whose content exists only on screen until its button is pressed would lose it all to a
click on the back button. `frm.markClean()` says that what is on screen is what the server has.
From then on the form is dirty when its `doc` differs: it shows "Not saved" and **Discard**, and
leaving it asks first. Call it after loading and after saving:

```ts
defineForm("Item Editor", {
  async onload(frm) {
    const id = new URLSearchParams(location.search).get("id");
    if (id) fill(frm, await ddcore.call("app.services.items.load", { id }));
    frm.markClean({ draftKey: id || "new" });
  },
  refresh(frm) {
    frm.setPrimaryAction(__("Save"), async () => {
      const { id } = await ddcore.call("app.services.items.save", payload(frm));
      frm.markClean({ draftKey: id });
    });
  },
});
```

- **`draftKey`** names the record on screen, since one tool edits many. With it, what the reader
  types is also kept as a draft, per user and key, as "Unsaved changes" describes, so a phone that
  reloads the tab loses nothing. A load that finds a draft made over other content than the one
  just marked clean asks whether to keep it. Without it there is only the prompt, which says the
  changes will be lost.
- The key stays until another is given; `null` stops keeping a draft. Each `markClean` drops the
  draft of the key in effect until then, so a new record that got its id from the save leaves none
  behind. A script that loads another record into the same form should look at `frm.isDirty` first.
- **Never from `refresh`** with a `draftKey`: `refresh` runs again after a draft is restored, and
  would mark the restored text as saved. The desk warns in the browser console.
- **Discard** and **Reload** go back to the content last marked clean.
- It throws on any other form.

### Field width and layout

A form is laid out by sizing its fields, not by splitting it into columns: a line is four slots
(quarters) wide, and `width?: "sm" | "md" | "lg" | "full"` in metadata — or
`frm.setDfProperty(field, "width", value)` at runtime — says how many of them the control takes.

| width | slots | of the line |
| --- | --- | --- |
| `sm`, `md` | 1 | 25% |
| `lg` | 2 | 50% |
| `full` | 4 | 100% |

- **Defaults by fieldtype:**
  - `sm`: `Date`, `Month`, `Time`, `Int`, `Percent`.
  - `md`: `Datetime`, `Float`, `Currency`.
  - `full`: `Text`, `Small Text`, `Text Editor`, `Markdown Editor`, `Code`, `JSON`, `Geolocation`, `Table`, `HTML`.
  - `lg`: every other type (`Data`, `Link`, `Select`, `Check`, `Attach`, `Password`, etc.).
- **Line packing:**
  Fields fill the line greedily, so `[Status 1/2][Start 1/4][End 1/4]` share one line. A field of
  `s` slots only starts at a multiple of `s`, so a half-line field never begins in the middle of a
  quarter: `[1/4][1/2]` renders as `[1/4][empty 1/4][1/2]`, and a half-line field that no longer
  fits moves to the next line.
- **Dialogs** pack onto a line of two slots, because a modal is too narrow for quarter-line
  controls: there `sm`/`md` is 50% and everything else fills the line.
- **Responsiveness:**
  Below `800px`, every cell collapses to 100% full width.

### Unsaved changes

The desk keeps what the reader typed and did not save in the browser, one draft per user and
record, for seven days. Leaving the form asks first — leave and keep the draft, stay, or
**Discard changes** (`Delete`, or ⌫ on a Mac) and leave; coming back to the record puts the draft
back and says so, and a record saved by someone else in the meantime asks whether to keep the
draft. **Discard changes** in the form's menu — `frm.discardChanges()` — throws the draft away
and goes back to the document as it was loaded, without asking the server for it again.

None of this needs anything from a form script, except on a tool Single, which opts in with
`frm.markClean` (see "A tool that edits a record"). What it does mean is that `refresh` runs again
after a draft is restored, on a `doc` that is already dirty.

### The options a Link lists first

`setQuery` limits what a Link or a Table MultiSelect searches, and can also say which options come
first, in `first`, a list of ids in the order wanted:

```ts
// the suppliers already known for the order's brand, then every other supplier
frm.setQuery("supplier", () => ({
  filters: { is_supplier: 1 },
  first: known.map((s) => s.id),
  firstLabel: __("Suppliers of this brand"),
}));
```

They are listed as soon as the field is focused, under `firstLabel`, and the other options follow
under **Others**; without `firstLabel` only the order changes. The filters, the typed text and the
reader's permissions hold for them as for the rest, so an id that does not pass is left out. The
function runs at each search: what a script looked up meanwhile is used by the next one.

`frm.setDfProperty(link, "quickCreate", false)` leaves out the **+** inside the input, for a field
with its own button to register the target.

### Buttons in the header

`addButton` puts an action on the document. With a group it goes into that menu; without one it is
a button of its own. Past three or four actions, put them in menus and leave out only what the
reader is expected to do next, highlighted:

```ts
frm.addButton(__("Link to Order"), () => link(frm), __("Order"));
frm.addButton(__("Unlink"), () => unlink(frm), __("Order"));
frm.addButton(__("Confirm Suggestion"), () => confirm(frm), { primary: true });
```

A `primary` button stands beside Save, which stays. `setPrimaryAction` is for a form with no Save
to keep, since it takes its place. In a group, `primary` highlights the menu, as
`setInnerGroupAsPrimary(group)` does.

### Buttons on a field

`addButton` is an action on the **document** and belongs in the toolbar. An action on a single
**field** — look this code up, pick one of the e-mails the query returned — reads right only next
to the input it fills, and that is `addFieldButton`:

```ts
frm.addFieldButton("email", {
  label: __("{0} e-mail(s) found", [emails.length]),
  onClick: () => pick("email", emails),
});
frm.addFieldButton("phone", { icon: "search", label: __("Look up"), onClick: () => lookup() });
frm.removeFieldButton("email");
```

Where the button goes depends on the field: beside the input on a field that has one; in the
toolbar above the grid, to the right, on a `Table` or a `Report` field; under the content on an
`HTML` field. That makes it the way to put an action next to a grid:

```ts
// a Report field listing the course's classes, and the button that creates one
frm.addFieldButton("classes", {
  label: __("New Class"),
  onClick: () => ddcore.route("/app/Training%20Class/new?course=" + encodeURIComponent(frm.doc.id)),
});
```

A `Report` field has no grid until its document is saved, so its buttons appear only then.

The button is rendered by the desk, so:

- the label is **text**, escaped by the desk — an app never writes HTML and never writes an `esc()`;
- `icon` (a name from the desk's icon set, listed under "Icons" in `report-api`) renders the button icon-only, with `label` as its tooltip
  and accessible name; without `icon` the label is the button's text;
- the field's own `hidden` and `dependsOn` decide whether the button is on screen, and a field the
  reader cannot see carries no button;
- `key` is the button's identity within the field. A second `addFieldButton` with the same key
  **replaces** it, which is what lets a label carrying a count be refreshed after each lookup;
  omit it and the field holds one button. `removeFieldButton(field, key)` removes that one,
  `removeFieldButton(field)` removes every button on the field.
- an `onClick` that returns a promise keeps its button disabled, with a spinner in it, until the
  promise settles. A "Reload" button cannot be clicked twice, and its error is shown.

Field buttons are cleared by the same `clearButtons()` that empties the toolbar at the start of
every `refresh` — declare in `refresh` whatever must survive a save or a reload.

### A grid a script fills

A Tool Single often fills a Table from a whitelisted call that takes a while. While it runs,
`frm.setDfProperty(table, "loading", true)` puts the grid in its loading state:
- with no rows, a spinner and "Loading..." replace "No rows";
- with rows (a reload), they stay on screen, dimmed and out of reach, until the new ones arrive;
- either way, the grid's field buttons, its actions on the selected rows and "Add row" are off.

`ddcore.call` also runs the bar at the top of the desk while it is out. Set the flag back in `finally`:

```ts
async function load(frm) {
  frm.setDfProperty("users", "loading", true);
  try {
    const res = await ddcore.call("app.services.users.listUsers", {});
    frm.doc.users = [];
    for (const r of res.rows) frm.addChild("users", r);
  } catch (e) {
    ddcore.ui.showError(e);
  } finally {
    frm.setDfProperty("users", "loading", false);
  }
}

defineForm("Users Tool", {
  onload(frm) { load(frm); }, // not awaited: the page opens at once, with the grid loading
  refresh(frm) {
    frm.addFieldButton("users", { icon: "refresh-cw", label: __("Reload"), onClick: () => load(frm) });
  },
});
```

An `onload` that **awaits** the call keeps the whole form on the desk's full-page spinner instead,
until it settles.

### Actions on a grid's selected rows

A Table or Report field declared `gridSelect: true` draws a checkbox per row and a "select all".
The script reads what is ticked with `frm.getSelectedRows(field)`, or puts actions on it in the
grid's toolbar with `frm.addGridAction`, the form's counterpart of a list's `actions`:

```ts
defineForm("TagOne Users", {
  refresh(frm) {
    frm.addGridAction("users", {
      label: __("Enable"),
      primary: true,
      condition: (row) => !row.enabled,
      onClick: async (rows) => {
        await ddcore.call("tagone.services.users.enable", { ids: rows.map((r) => r.user_id) });
        for (const r of rows) frm.setRowValue("users", r, "enabled", 1);
      },
    });
    frm.addGridAction("users", { label: __("Disable"), onClick: (rows) => disable(frm, rows) });
  },
});
```

- Only the rows **on screen** count: a row ticked and then hidden by `gridSearch` or `gridFilters`
  is neither returned nor acted on, as it is not exported. The rows come in screen order (after
  `gridSort` or a click on a header), and they are the grid's own row objects: a Table's rows go
  to `frm.setRowValue` as they are, a Report field's are its report's rows.
- The button reads `label (n)`, where `n` counts the selected rows that pass `condition` (every
  selected row when there is none), and it hides while no row passes. Only those rows reach
  `onClick`. A `condition` that throws counts as `false`.
- While `onClick` runs, the grid's action buttons are disabled; a rejection is shown to the user.
  Either way the selection is cleared when it settles. Nothing is reloaded: a script that changed
  the rows on the server updates them on screen itself (`setRowValue`, `refreshField` for a
  Report field).
- `key` is the action's identity within the field, the label when there is none: a second
  `addGridAction` with the same key replaces it. `removeGridAction(field, key)` removes one,
  `removeGridAction(field)` removes them all. Like field buttons they are cleared at the start of
  every `refresh`, so declare them there.
- Without `gridSelect` nothing can be ticked: `getSelectedRows` returns `[]` and no action shows.
  It also returns `[]` while the grid is not on screen (a hidden field, a Report field still
  loading). `frm.clearSelection(field)` unticks every row.
- The actions show whether or not the grid is editable, and beside "Delete selected" on a Table
  that has it. The button is only a shortcut: the method it calls must check permissions itself.

### Grids: columns a script hides or relabels

A Table's columns come from its child DocType, the same on every form. When what a column means
depends on the document — the months of a period, a price list's tiers —
`frm.setGridDfProperty(table, childField, prop, value)` overrides one property of one child field
on this form:

```ts
defineForm("Sales Plan", {
  refresh(frm) {
    // twelve month slots in the child; this plan covers four of them
    months(frm.doc).forEach((label, i) => frm.setGridDfProperty("lines", `plan_m${i + 1}`, "label", label));
    for (let i = months(frm.doc).length; i < 12; i++) frm.setGridDfProperty("lines", `plan_m${i + 1}`, "hidden", true);
  },
});
```

- `prop` is `hidden`, `label`, `description`, `readOnly`, or `displayScale` / `displayPrecision`
  (see "Showing a number in another scale").
- The grid, the row dialog and the export all follow: a hidden field leaves the three, and
  `hidden: false` brings a field the meta hides into the row dialog (into the grid too, when it
  is `inListView`).
- `label` and `description` are shown as given: wrap them in `__()`.
- It is display only. The server knows nothing of it: a hidden column still saves the value it
  holds, and `readOnly` here does not refuse a write.
- The overrides last while the form is open, across saves and reloads, like `setDfProperty`: set
  every slot on each `refresh` when they depend on the document.

### Showing a number in another scale

A budget of millions reads better in thousands. `displayScale` and `displayPrecision` change how
a `Currency`, `Float` or `Int` field is shown and typed, never what it stores:

```ts
frm.setDfProperty("planned_sales", "displayScale", 1000);       // 41828 shows as 41.8
frm.setDfProperty("planned_sales", "displayPrecision", 1);
frm.setGridDfProperty("lines", "planned_sales", "displayScale", 1000);   // the same, on a grid's column
frm.setGridDfProperty("lines", "planned_sales", "displayPrecision", 1);
```

- The field shows value ÷ scale with `displayPrecision` places (the field's own `precision` when
  left out), in its input, as a read-only value, in a grid's cell and in the row dialog.
- What is typed is rounded to those places, multiplied by the scale and then stored as the field
  always stores: typing `41.8` stores `41800`. `frm.doc`, `onChange` handlers, the server and a
  grid's export all see the stored number.
- A scale of `1` (or none) is the field as it is. Runtime only: neither property is part of a
  DocType's meta, so say on screen which scale is in use (an indicator, a label).

### A notice at the top of the form

`frm.setBanner(message, { color, actions })` puts a notice above the form's fields, which stays
in view while the form scrolls. Use it for a state of the document the reader should act on and
may otherwise miss — two totals that no longer agree — not for a result (`ddcore.ui.toast`) or a
status (`frm.addIndicator`):

```ts
frm.setBanner(__("Categories changed: change the stores in proportion?"), {
  color: "orange",
  actions: [{ label: __("Change stores"), primary: true, onClick: () => align(frm) }],
});
frm.setBanner(null);   // takes it away
```

- One notice per form: a second `setBanner` replaces the first.
- `color` is `blue` (the default), `orange`, `red`, `green`, `yellow`, `gray` or `purple`.
- While an action's `onClick` runs, the notice's buttons are disabled; a rejection is shown to
  the user. The notice stays until the script takes it away.
- It is cleared at the start of each `refresh`, like the form's buttons, so a notice that depends
  on the saved document is set there, and one that depends on what is being typed in an
  `onChange`.

### Grids: row changes and cell clicks

`onChange` on a **Table** is keyed by the table's fieldname, not the child field, and fires for a
change in any of its rows — an edit in the grid, the row dialog, or `setRowValue`:

```ts
onChange: {
  attendance(frm, cdt, cdn, row, changed) {
    // cdt: the child DocType ("Training Class Attendance")
    // cdn: the row's id — undefined for a row not saved yet
    // row: the row itself, the object in frm.doc.attendance
    // changed: the child fields that changed — ["grade"] after an edit in its cell
    if (row) frm.setValue("present", frm.doc.attendance.filter((r) => r.in_class).length);
  },
},
```

Adding or removing a row fires it too, with no `cdt`, `cdn`, `row` or `changed`. An edit in a
cell changes one field; the row dialog and `setRowValue` pass every field whose value they
changed (possibly none, for a dialog applied as it was). The row dialog fires it once, on
**Apply**.

When what to do depends on *which* field of the row changed, give that field its own handler in
`grids.<table>.onChange.<child field>(frm, row)`. It runs for each changed field, before the
table's `onChange`, so a total computed there sees the row as the field handlers left it:

```ts
defineForm<TrainingClass>("Training Class", {
  grids: {
    attendance: {
      onChange: {
        in_class(frm, row) {
          if (!row.in_class) frm.setRowValue("attendance", row, { attended: 0, grade: null });
        },
        attended(frm, row) {
          if (row.attended && !row.in_class) frm.setRowValue("attendance", row, "in_class", 1);
        },
        grade(frm, row) {
          if (row.grade != null && !row.in_class) frm.setRowValue("attendance", row, { in_class: 1, attended: 1 });
        },
      },
    },
  },
});
```

In the **row dialog** these field handlers run as the reader edits, not on Apply: `row` is the
dialog's working copy of the row, and a `setRowValue` on it (or on its row's `id`) changes the
copy, which the dialog shows at once — typing a growth there recomputes the target in the same
dialog. `frm.doc.<table>` still holds the row as it was until **Apply** copies the dialog back
and fires the table's `onChange` with every field that changed; **Cancel** throws the copy away,
and a `setRowValue` on it after that changes nothing. So compute a total over the rows in the
table's `onChange`, which sees the applied row, not in a field handler.

A `setRowValue` inside a handler fires the handlers of the fields it sets, so set a field only
when it must change — as above — or two handlers can undo each other forever. `setRowValue`
leaves a field already holding the value alone and fires nothing for it.

`frm.setRowValue(table, row, field, value)` — or `(table, row, { field: value, … })` — changes a
row so that everything follows as if the reader had edited it: the grid shows the value, the form
turns dirty, the handlers of the fields it changed run and the table's `onChange` fires once. `row` is the row object or its `id`; a row
that is not in the table throws. Assigning to `frm.doc.<table>[i].<field>` directly also updates
the grid, but fires no `onChange`.

`grids.<table>.onCellClick.<child field>` makes a cell act on a click. The cell renders as a
button showing its usual value, and the handler receives the row clicked — the row itself, even
when the grid is sorted or filtered:

```ts
defineForm<TrainingClass>("Training Class", {
  grids: {
    attendance: {
      onCellClick: {
        employee(frm, row) {
          if (frm.docstatus === 0) frm.setRowValue("attendance", row, "in_class", row.in_class ? 0 : 1);
        },
      },
    },
  },
});
```

Only cells shown as text take the click: a read-only column, or every cell of a
`gridEditMode: "dialog"` grid. An editable cell keeps its control. The whole cell takes the click,
its padding and an empty value included, not only the text. The handler runs on a submitted or
read-only form as well, so check before changing anything, as above. Handlers from several
scripts for the same cell all run.

`grids.<table>.onRowClick(frm, row)` acts on a click anywhere on a row: the row shows a pointer,
and a click on it runs the handler with the row clicked. A click that lands on something with a
click of its own does not reach it: an editable cell's control, a link, a button, a cell with an
`onCellClick`, the row's edit and remove buttons, a `gridSelect` checkbox. Neither does the end of
a drag that selected text. Like `onCellClick`, it runs on a submitted or read-only form too. To
tick a row from anywhere on it:

```ts
defineForm<PortalLinkGenerator>("Portal Link Generator", {
  grids: {
    installments: {                       // every column read-only but the Check `selected`
      onRowClick(frm, row) {
        frm.setRowValue("installments", row, "selected", row.selected ? 0 : 1);
      },
    },
  },
});
```

A click on the `selected` checkbox itself ticks it through its control, and the handler does not
run, so the two never undo each other. The row takes no keyboard focus: what `onRowClick` does
should also be reachable from a control in the row (the Check above, a cell with `onCellClick`).

A `Report` field takes `onCellClick` too, keyed by the report's column `fieldname`. Every
non-empty cell of that column becomes a button (a Link cell no longer navigates); an empty cell
takes no click. `onRowClick` works on a Report field as well, with the row as the report returned
it; a Link cell still navigates. The handler receives the row as the report returned it. A handler may be async,
and an error it throws or rejects with is shown. `frm.call(method, args)`, which
reloads the form, or `frm.refreshField(field)` re-runs the report:

```ts
defineForm<Charge>("Charge", {
  grids: {
    transactions: {                       // a Report field; its report returns an `action` column
      onCellClick: {
        async action(frm, row) {
          // the message is text, so the row's values need no escaping
          if (!(await ddcore.ui.confirm(__("{0} {1}?", [row.action, row.id])))) return;
          await frm.call("rowAction", { id: row.id });
        },
      },
    },
  },
});
```

## `ddcore` in the desk

- `ddcore.call("app.services.file.fn", args)` — a whitelisted function; the bar at the top of the desk runs while it is out
- `ddcore.report(name, filters)` — runs a `defineReport`: `{ meta, result: { columns, rows } }`
- `ddcore.session` — `{ user, fullName, roles, lang, impersonatedBy? }`; `impersonatedBy` is the
  administrator while one is working as `user`. `ddcore.impersonate(user)` starts that (Admin or
  System Manager; the page reloads as the user) — see "Impersonation" in `auth`
- `ddcore.db.getValue/getList/count/getDoc/setValue/insert` (asynchronous: `await` them).
  `getList(doctype, { filters, fields, orderBy, limit, start })` returns the rows the user may
  read. Without `limit` it returns a page of **20**, unlike the server's `getList`, which returns
  every row; `limit: 0` returns every matching row, with no cap, and a negative limit is refused.
  A bulk action that acts on "all of them" passes `limit: 0`.
- `ddcore.ui.Dialog({ title, fields, values, primaryLabel, primaryAction(values, dlg), secondaryLabel, hideSecondary, dangerLabel, dangerAction(values, dlg), dangerShortcut, actions, onChange(field, values, dlg), size })` → `dlg.show()/hide()/setValue/getValue/setHtml(htmlField, html)/setDfProperty(field, property, value)/setQuery(field, (values) => ({ filters, first, firstLabel, selectable }))`.
  `secondaryLabel` names the button that closes the dialog without acting (**Cancel** when left
  out); `hideSecondary: true` leaves it out. `dangerAction` is for what loses something: its
  button is red, on the left.
- `dlg.setQuery(field, (values) => ({ filters }))` limits what a dialog's `Link` or
  `Table MultiSelect` searches, with the answer `frm.setQuery` takes. It runs at each search and
  receives the dialog's values at that moment, so a filter can depend on another field. It may
  return a promise, to ask the server first. Like the form's, it only narrows what is offered: the
  server still has to check what it receives. On a `Tree MultiSelect` it also takes `selectable`
  (below).
  ```ts
  const dlg = ddcore.ui.Dialog({
    title: __("Register Group"),
    fields: [
      { fieldname: "name", fieldtype: "Data", label: "Name", reqd: true },
      { fieldname: "parent", fieldtype: "Link", options: "Product Category", label: "Classification", reqd: true },
    ],
    async primaryAction(values, dlg) { await frm.call("registerGroup", values); dlg.hide(); },
  });
  dlg.setQuery("parent", () => ({ filters: { level: "Classification", active: 1 } }));
  dlg.show();
  ```
- `actions: [{ label, icon?, action(values, dlg) }]` adds non-destructive buttons between the
  close button and the primary one, in order. An action receives the dialog's values and the
  dialog; while one that returns a promise runs, every action button of the dialog is disabled,
  and its error is shown. Unlike `primaryAction`, an action checks no `reqd` field and has no
  key: Enter stays the primary's. None closes the dialog by itself, so call `dlg.hide()` when it
  is done:
  ```ts
  ddcore.ui.Dialog({
    title: __("Payment Link"),
    fields: [{ fieldname: "link", fieldtype: "Data", label: "Payment Link", readOnly: true }],
    values: { link: url },
    primaryLabel: __("Copy Link"),
    async primaryAction(_v, dlg) { await navigator.clipboard.writeText(url); dlg.hide(); },
    actions: [
      { label: __("Send by WhatsApp"), icon: "message-circle", action(_v, dlg) { dlg.hide(); sendDialog(url); } },
    ],
  }).show();
  ```
- A dialog's `fields` are DocType fields plus two types that exist only there. **`File`**: a file picker whose value is the file itself, `{ name, size, type, base64 }` (or `null`), handed to the script. **Nothing is uploaded and no `File` document is created**, which is what a credential needs; a file to keep is an `Attach`. `options` is the accept list (`".pfx,.p12"`) and `maxBytes` the size cap, 5 MB when left out: a larger file is refused before it is read. A DocType cannot declare it.
  ```ts
  ddcore.ui.Dialog({
    title: __("Replace Certificate"),
    fields: [
      { fieldname: "file", fieldtype: "File", label: "Certificate (.pfx)", options: ".pfx,.p12", reqd: true },
      { fieldname: "password", fieldtype: "Password", label: "Password" },
    ],
    async primaryAction(values, dlg) {
      await frm.call("replaceCertificate", { pfx: values.file.base64, password: values.password });
      dlg.hide();
    },
  }).show();
  ```
  The server method checks it with `ddcore.crypto.pfxInfo` before storing it in the vault. See `controller-api`.
- **`Tree MultiSelect`** ticks several nodes of a tree DocType (see `trees`), named in `options`:
  the tree with a checkbox per node, branches to open and close, and a search box. Its value is
  the list of ticked ids, in the tree's order (`[]` when none is), and `default` or `values` take
  one. Ticking a branch ticks every node in it that can be ticked; a branch partly ticked shows a
  dash, and ticking it ticks the rest. The search, case- and accent-insensitive, matches the title
  and the id: it shows the matches with the branches that lead to them, opened, and what each
  matched branch holds; ticking a branch then ticks only what is on screen, and a tick the search
  hides stays. `reqd` refuses an empty list.
  `dlg.setQuery(field, (values) => ({ filters, selectable }))` limits what it offers: `filters`
  choose the nodes shown, and the branches that lead to them stay as headers; `selectable` chooses
  which of the shown nodes take a tick — the others only open. Without it every node shown by the
  filters takes one. The query runs when the dialog opens and again when another field's value
  changes, and a tick it no longer offers is taken out of the value.
  ```ts
  const dlg = ddcore.ui.Dialog({
    title: __("Include groups"),
    fields: [
      { fieldname: "brand", fieldtype: "Link", options: "Brand", label: "Brand", reqd: true },
      { fieldname: "groups", fieldtype: "Tree MultiSelect", options: "Product Category", label: "Groups", reqd: true },
    ],
    async primaryAction(values, dlg) {
      await frm.call("includeGroups", { brand: values.brand, groups: values.groups }); // ["CAT-001", "CAT-042"]
      dlg.hide();
    },
  });
  dlg.setQuery("groups", async (v) => {
    // the groups this brand already bought, from a whitelisted method of the app
    const bought: string[] = v.brand ? await ddcore.call("app.services.groups.bought", { brand: v.brand }) : [];
    return { filters: [["active", "=", 1]], selectable: [["level", "=", "Group"], ["id", "not in", bought]] };
  });
  dlg.show();
  ```
  The tree is read once through the list path, so the user sees only what they may read, and a
  node whose parent they may not read is a root. It reads at most 5000 nodes, and says so past
  that: it is meant for hundreds to a few thousand. Only a dialog has it for now; a DocType cannot
  declare it.
- `ddcore.ui.msgprint(msg, { title, indicator, html? })`, `ddcore.ui.toast(msg, { title, indicator, timeout, html? })`, `ddcore.ui.confirm(msg, title?, { destructive?, html? })` (with `destructive: true` the confirm button is red and "No" is the primary, so Enter keeps the data and `Delete` — ⌫ on a Mac — confirms), `ddcore.ui.prompt(title, fields)`, `ddcore.ui.showError(e)`
- The message of `msgprint`, `alert`, `toast`, `confirm` and a dialog's `message` is **text**: a
  document's data goes in as it is, and `<img onerror=…>` in a name shows as those characters.
  Server messages (`ddcore.throw`, `ddcore.msgprint`) are text too. For markup, pass `html: true`
  (on a dialog spec, next to `message`) and escape every value in it with `escapeHtml`:
  ```ts
  import { ddcore, escapeHtml } from "@ddcore/desk-sdk";

  ddcore.ui.toast(__("CREF {0} copied", [frm.doc.cref]));                 // text: nothing to escape
  await ddcore.ui.confirm(__("Verify {0}?", [`<b>${escapeHtml(frm.doc.full_name)}</b>`]), undefined, { html: true });
  ```
- `ddcore.session` → `{ user, fullName, roles, lang }`, the signed-in user as the desk loaded it,
  and `ddcore.hasRole(role)`. They mirror the server's `ddcore.session` and decide what the desk
  *shows*: a button for the roles the server will accept. They grant nothing, so the method the
  button calls still checks on the server.
  ```ts
  defineForm("Portal Payment", {
    refresh(frm) {
      if (ddcore.hasRole("Portal Manager")) frm.addButton(__("Resolve Manually"), () => frm.call("resolveManually"));
    },
  });
  ```
- `ddcore.format.currency/date/number/value/statusColor`, `ddcore.datetime.today/addMonths/addDays/dateDiff/monthDiff/monthStart/monthEnd`
- `ddcore.search.global(txt, limit?)` — the documents the global search palette lists. See `search`
- `ddcore.files.thumbUrl(fileUrl, width)` — the URL of a small variant of a public image, for a
  list or a card: `width` rounded up to 64, 128, 256 or 512 (ask for twice the CSS size); any other
  URL unchanged. See `storage`, *Thumbnails*. An `Attach Image` cell of a list, a report or a form grid
  already draws one (see `fieldtypes`, "Form grids")
- `ddcore.realtime.on(event, handler)` → an `off()` function; `ddcore.realtime.off(event, handler)`. Events sent with
  `ddcore.publish` (see `controller-api`), outside a form — in a form, `frm.onRealtime` drops the handler when the form closes
- `ddcore.route(path)` — navigates the Desk to a path; `ddcore.setRoute(...parts)` — the same from
  path segments under the current workspace: the first is a name and goes in as its route name,
  the rest are encoded as they are. See "Navigation" below
- `__("text", [args])` — translation; the key is its English text. See `i18n`.

### Navigation

An app passes the **short** route and never needs to know which workspace a DocType lives in:

| Route | Opens |
| --- | --- |
| `/app/<DocType>` | the list (the form, for a Single) |
| `/app/<DocType>/<id>` | the document |
| `/app/<DocType>/new` | a new document |

The Desk redirects each of them to `/app/<Workspace>/<DocType>…`, the workspace that owns the
DocType, and the query string and the hash travel with the redirect.

A DocType, a workspace or a report goes into the path as its **route name**: the name without
its spaces, case kept — `Training Class` is `/app/TrainingClass`, the report `Open Tasks` is
`/app/<Workspace>/report/OpenTasks`. The name as it is (`/app/Training%20Class`) still opens and
is redirected to the route name, so a link written before this rule keeps working. A record id is
never changed: it goes in whole, percent-encoded. `/api` paths take the real name, spaces included.

- **Prefilling a new document** — `/app/<DocType>/new?field=value` sets every query key that names
  a field of the DocType on the new document; any other key is ignored. A button on a Course that
  opens a Training Class for it:

  ```ts
  frm.addButton(__("New Class"), () =>
    ddcore.route(`/app/TrainingClass/new?course=${encodeURIComponent(frm.doc.id)}`));
  ```

- **Opening a filtered list** — `/app/<DocType>?field=value` opens the list with that filter
  applied, the same query string the list writes as the user filters. It is what a workspace
  card's `route:` takes (see `report-api`).

Encode every value and every record id with `encodeURIComponent`.

### The back button

The form's header has a back button, a chevron left of the title. With no script involved it goes
to the DocType's **list**, with the filters, page and view the list was left on in this tab; a
**Single** has no list and goes to its workspace. `frm.setBackRoute(path, label?)` points it
elsewhere, `label` its tooltip (default "Back"), and `frm.setBackRoute(null)` hides it. It is not
reset by `refresh`: set it once and it stays until set again. A tool Single opened from another
document leads back to it, as navigation rather than an action in the toolbar:

```ts
defineForm("OTB Plan Group", {
  onload(frm) {
    const plan = new URLSearchParams(location.search).get("plan");
    if (plan) frm.setBackRoute(`/app/OTBPlan/${encodeURIComponent(plan)}`, __("Back to Plan"));
  },
});
```

The button navigates like a link, so unsaved changes still ask before leaving.

### Dates and times

`ddcore.datetime` works in **civil dates** (`"YYYY-MM-DD"`) with exactly the semantics of
`ddcore.utils` on the server: `today()` is the day in the **site's** timezone — the same day the
server calls today, which is what makes `due_date < today()` agree on both sides — and
`addMonths` clamps the day to the end of the target month: `addMonths("2026-01-31", 1) === "2026-02-28"`.

`dateDiff(a, b)` is the whole days from `b` to `a` and `monthDiff(a, b)` the calendar months, the
day ignored — `dateDiff("2026-05-10", "2026-05-01") === 9`, `monthDiff("2026-02-01", "2026-01-31") === 1`
— so an `onChange` can show what the controller's `validate` is about to compute:

```ts
end_date(frm) {
  frm.setValue("total_days", ddcore.datetime.dateDiff(frm.doc.end_date, frm.doc.start_date) + 1);
}
```

`Datetime` fields, by contrast, are **instants**: they travel as ISO UTC and the control shows and
accepts them in the site's timezone. Never slice the string (`v.slice(0, 16)`) to fill a
`datetime-local` — that shows UTC as if it were local time; use `$lib/datetime`
(`toDatetimeLocal`/`fromDatetimeLocal`).

Never format a date, a number or a currency by hand: `ddcore.format.*` derives the order, the
separators and the symbol from the reader's language and the site's currency.

## `defineListView`

The list's title comes from the DocType's `label`, with its `description` under it when there
is one; the **New** button follows the reader's `create` permission and the DocType's
`allowCreate` (see "DocType properties" in `fieldtypes`).

Adjusts a DocType's list from a global script (`client/*.ts`):

```ts
import { defineListView, ddcore } from "@ddcore/desk-sdk";

defineListView("Entry", {
  columns: ["contract", "period", "amount", "balance"], // in place of the meta's inListView
  filters: { status: "Open" },          // initial filters (the URL's query string still wins)
  orderBy: "due_date asc",
  pageSize: 50,
  formatters: { amount: (v, row) => ddcore.format.currency(v) }, // the cell's text
  indicator: (row) => (row.balance > 0 ? { label: __("Open"), color: "red" } : { label: __("Settled"), color: "green" }),
  docstatusFilter: false,               // hides the "Document status" filter of a submittable DocType
  filtersCollapsed: false,              // opens the filter card by default (it starts hidden)
  modifiedColumn: false,                // hides the trailing "Modified" column
  idColumn: false,                      // hides (or `true` shows) the leading document-id column
  columnChooser: false,                 // hides the Columns menu, where each user hides and adds columns
  plainLinks: ["contract"],             // Link columns shown as the title in text, not as a link
  cellLinks: { open_count: (v, row) => "/app/Finance/Entry?contract=" + encodeURIComponent(row.id) }, // a cell that links elsewhere
  rangeFilters: ["due_date"],           // a Date or Datetime filtered by a from and a to day
  filterQueries: { contract: () => ({ filters: { active: 1 } }) }, // what a Link filter offers
});
```

Every key is optional. `formatters` returns **text** (not HTML); `indicator` replaces the default
status column and may return `null` to show nothing on that row. `docstatusFilter: false` suits a
submittable DocType whose `status` field already separates draft, submitted and cancelled — the
docstatus filter would only repeat it.

The filter card (search, document status, the `inStandardFilter` fields, "Clear filters") sits
behind a **Filters** button in the list's header and starts hidden, so a Calendar, Kanban or Gantt
view keeps the screen. The button counts the filters in force — `filters` defaults and a day
picked on the calendar included — so a hidden filter still shows. Each user's choice is kept per
DocType in the browser; `filtersCollapsed: false` only changes where a user who has not chosen
yet starts.

A `Check` in the card has three states, and a click moves to the next: no filter (an empty box),
yes (checked, `?paid=true`), no (a box with an x, `?paid=false`), then no filter again. The label
says the one in force. A report's `Check` filter is an option of the report, on or off, and keeps
two states.

A `Table` or `Table MultiSelect` can be a standard filter too, when its child has exactly one
Link (`migrate` refuses `inStandardFilter` on any other table): the card shows a Link to that
Link's target, and the list keeps the documents with a row holding the value picked — the
filter `["<Child>.<link>", "=", value]`. The User list filters by role this way:

```ts
{ fieldname: "roles", fieldtype: "Table", label: "Roles", options: "Has Role", inStandardFilter: true }
```

`filterQueries` limits what the Link of a standard filter offers, a table's included, with the answer `frm.setQuery` takes
(`filters`, `first`, `firstLabel`; see "The options a Link lists first"). It runs at each search and may return a promise. Only
the choices are limited: a value that came in the URL is still applied, and the reader's permissions hold as usual.

```ts
// the documents are all of a head office, so the branches would find nothing
defineListView<Invoice>("Invoice", { filterQueries: { supplier: () => ({ filters: { is_head_office: 1 } }) } });
```

The search box matches, as a substring, the id, the `titleField`, the `searchFields`, the Links
that are `inListView` or `inStandardFilter`, and every column on screen of a text type (`Data`,
`Email`, the text and editor types, `Select`, `Autocomplete`, `Barcode`, `Link`, `Dynamic Link`) —
so a column a user adds with the Columns menu is searchable too. A `Link` also matches its target's
title; a `Select` matches its stored (English) value, not the translated label. Numbers, dates and
checks are left to the filters.

Next to it, a **Columns** button (in the List view) lets each user hide a column — the id and
**Modified** ones included — and add any other field they may read: not a layout field, a table,
a `hidden` or computed field, a `Password`, `Vault`, `Signature` or `Geolocation`. The columns
shown come first, in screen order, and a field checked joins them at the end; they are dragged
into another order (or moved with Alt+Up/Down), the id staying first and **Modified** last. The choice is kept
in the browser per user, tenant and DocType (tenants share one origin), a field the DocType no
longer offers drops out of it, and **Reset to default** forgets it. So `columns`, `idColumn` and
`modifiedColumn` are where a user starts, not what every user sees; `columnChooser: false` takes
the menu away and the app's columns are all there is. The list's CSV export carries the id, always
and first, then the columns on screen (see `export`).

Left out, `idColumn` follows the id. The list hides the column on its own when the id is a hash
(`idGeneration: { hash: true }`, or no rule at all), unless the list has no other column, and when
the title field is a column and is the id (`idGeneration: { field }` equal to `titleField`).
`idColumn: true` brings a hash back; `idColumn: false` hides an id that means nothing to a reader
for another reason, such as a code already shown in another column. With the column hidden, the
row stays clickable and the title field's cell links to the document. To relabel the
column instead of hiding it, set `idLabel` on the DocType (see `fieldtypes`).

A Link column links to the document it names, so a click on it leaves the row. When the rows are
easily mistaken for what they link to — the classes of a course, each showing its course —
`plainLinks: ["course"]` shows that column as the course's title in plain text, and a click on it
opens the class like the rest of the row. Only Link and Dynamic Link columns are affected.

A text too long for its column is cut with an ellipsis, on one line, and shows whole on hover; a
Link shows its title and id. The columns share the room there is, each up to 40 characters. Dates,
numbers and indicators are never cut.

The other way round, `cellLinks` makes a cell a link to somewhere else than the row: a function
per column returns, from the cell's value and the row, a desk path, and the cell becomes a link
to it while the rest of the row still opens the document. A count stored on a job title, linking
to that title's active employees:

```ts
defineListView<JobTitle>("Job Title", {
  cellLinks: {
    active_employees: (_v, row) => "/app/HR/Employee?job_title=" + encodeURIComponent(row.id) + "&status=Active",
  },
});
```

The target list reads its filters from the query string (each `field=value` an equality, as a
shared link restores them), and the desk puts the current `?tenant=` back on its own, so the path
needs neither. An empty return (`null`, `""`) leaves the cell as plain text — say, for a count of
zero — and so does a function that throws. It wins over a Link column's own link, shows the
cell's text (`formatters` included), and reads only what the row loaded: a field that is not a
column goes in `fields`. It applies to the List view; the Cards view keeps its fields as text.

Most lists need no `indicator` at all: declare `optionColors` on the status field and the desk
colours and translates it on its own. Reach for `indicator` only when the label is not a field
value — and never key a colour on text a reader sees, since that changes with the language.

Badges and extra filter choices go together when a status has sub-states that are not a value of the
field — say, open entries that are also overdue:

```ts
defineListView<Entry>("Entry", {
  fields: ["overdue_count"],            // fetched though not a column
  badges: (row) => (row.overdue_count ? [{ label: __("Overdue"), color: "red" }] : []),
  filterOptions: {
    status: [{ value: "overdue", label: __("Overdue"), filters: [["status", "=", "Open"], ["overdue_count", ">=", 1]] }],
  },
});
```

`badges` are drawn after the status, in the same cell. `filterOptions` appends choices after a
divider to that field's standard filter; choosing one sends its `filters` instead of an equality, and
the URL carries its `value` (`?status=overdue`). Filters only reach columns, so a sub-state computed
from other documents has to be stored on the document to be filterable.

### Date ranges

A Date or Datetime standard filter picks one day. `rangeFilters` names the fields filtered by a
period instead: each shows in the filter card — a standard filter or not — as two day pickers,
`<label> from` and `<label> to`, and either may be left empty for an open-ended period:

```ts
defineListView<Entry>("Entry", { rangeFilters: ["due_date", "posted_at"] });
```

The URL carries `field=from..to` (`?due_date=2026-10-01..2026-10-31`, `?due_date=2026-10-01..`,
`?due_date=..2026-10-31`), and a bare day, as an older link or a day picked on the calendar
writes it, still means that day alone. The bounds are inclusive: a Date compares the days
themselves, a Datetime runs from the first day's first instant to the last day's last one, in
the site's timezone. A name that is not a Date or Datetime field of the DocType is ignored.

### Actions on the selected rows

`actions` adds buttons over the rows a user ticks in the List or Cards view. They show next to
"Delete (n)" while at least one selected row applies:

```ts
defineListView<MessageTemplate>("Message Template", {
  fields: ["approval_status"],          // what `condition` reads, when it is not a column
  actions: [{
    label: __("Submit for approval"),
    condition: (row) => row.approval_status !== "Submitted",
    async onClick(ids, list) {
      await ddcore.call("oblata.services.whatsapp_templates.submitTemplates", { ids });
      ddcore.ui.toast(__("{0} submitted", [ids.length]), { indicator: "green" });
    },
  }],
});
```

The button reads `label (n)`, where `n` counts the selected rows that pass `condition` (every
selected row when there is none), and it hides while no row passes. Only those rows reach
`onClick`: their `id`s first, then `list` with `rows` (the loaded values, in list order),
`doctype` and `refresh()`. A `condition` that throws counts as `false`. `primary: true` draws the
button as primary.

While `onClick` runs, the list's action buttons are disabled; a rejection is shown to the user.
Either way the selection is cleared and the list reloads, so `onClick` needs no `refresh()` of its
own. The rows are the ones on screen, loaded with the list's columns and `fields` — fetch anything
else by id. The button is only a shortcut: the method it calls must check permissions itself.

### Actions on the whole list

`toolbarActions` adds buttons to the list toolbar that need no selection — "Pay out all", "Sync
now". They show in every view, before the "Delete (n)" and Filters buttons:

```ts
defineListView("Portal Store", {
  toolbarActions: [{
    label: __("Pay out all"),
    condition: () => ddcore.hasRole("Portal Manager"),
    async onClick(list) {
      const n = await ddcore.call("portal.services.payouts.payOutAll", { filters: list.filters });
      ddcore.ui.toast(__("{0} paid out", [n]), { indicator: "green" });
    },
  }],
});
```

`onClick` gets `list` with `doctype`, `filters` (the `[field, op, value]` triples the current
view loads with, the search box left out) and `refresh()`. To act on every row those filters
match, fetch them with `limit: 0` — `ddcore.db.getList(list.doctype, { filters: list.filters,
fields: ["id"], limit: 0 })` — or pass `filters` to a server method that reads them itself; the
default page of 20 would act on part of the rows. `condition` takes no row: it decides
whether the button shows when the list renders, and one that throws hides it. `primary: true`
draws the button as primary. While `onClick` runs the list's action buttons are disabled, a
rejection is shown to the user, and the list reloads afterwards, keeping the selection. As with
`actions`, the method it calls must check permissions itself.

### Totals above the list

`summary` puts cards above the rows, like a report's summary — a count, or the sum of a field —
over **every row the filters match**, not only the page on screen:

```ts
defineListView("Ledger Entry", {
  summary: [
    { label: __("Total"), aggregate: "sum:amount" },
    { label: __("Receipts"), aggregate: "sum:amount", filters: { entry_type: "Receipt" }, indicator: "green" },
    { label: __("Fees"), aggregate: "sum:amount", filters: [["entry_type", "in", ["Platform Fee", "Card Fee"]]] },
    { label: __("Entries") },
  ],
});
```

- `aggregate` is `"count"` (the default) or `"sum:<fieldname>"`, as a workspace number card takes.
- `filters` narrows one card on top of the list's filters and search: `[field, op, value]` triples,
  or `{ field: value }` for equalities.
- `datatype` formats the value (`Currency`, `Int`, `Float`, …); left out, a count is an `Int` and a
  sum takes the summed field's type. `indicator` (`red`, `green`, `orange`, `blue`) colours it.
- `label` is shown as given: wrap it in `__()`.

Each card is one aggregate query to the list API, sent with the rows and again whenever the list
reloads (a filter, the search, a `list_update`). It runs as the reader, so it sees the rows the
list shows: permissions, scopes and the tenant apply, and summing a field the reader may not read
is refused. A card that fails shows a dash, and the list and the other cards load as usual. The
cards show in every view but the Tree, over what that view loads — the month on screen in the
Calendar, say.

### Views: Tree, Calendar, Kanban, Gantt and Cards

Besides the table, a list can offer other views of the same filtered rows. A segmented switcher in
the list header shows the views, and the choice is kept in the URL (`?view=kanban`) and per DocType
in the browser. A view appears once it is configured: `calendar` needs its `field`, `kanban` its
`field`, and `gantt` both `startField` and `endField`; `list` and `cards` are always available.
`tree` needs nothing configured here but a DocType declared `isTree`, and comes first for one, so
a hierarchy opens as a hierarchy (see `trees`); its `tree` option composes the node label and
sets the order (`tree: { title: "{acronym} - {title}", orderBy: "title asc" }`). `views` sets the order, or a subset, and is
filtered by the same rule — a view listed there but never configured is dropped rather than shown
as a button that falls back to the table:

```ts
defineListView<Task>("Task", {
  views: ["list", "calendar", "kanban", "gantt", "cards"], // default: list, then each configured view, then cards
  calendar: { field: "start_date", endField: "due_date", titleField: "title", colorField: "status" },
  kanban: { field: "priority", columns: ["High", "Medium", "Low"], titleField: "title", subtitleField: "project", colorField: "status" },
  gantt: { startField: "start_date", endField: "due_date", titleField: "title", colorField: "status", progressField: "percent_done" },
  card: { title: "title", subtitle: "project", dateField: "due_date", image: "cover" },
});
```

- **Calendar:** clicking a day lists the records the grid draws on it (a `Datetime` field matches
  the whole day in the site's time zone): those whose `field` falls on the day and, with
  `endField`, those that started earlier and end on it or later. The day stays a filter of its
  own, `?calendar_day=YYYY-MM-DD`, shown as a removable **Day** in the filter card. The **+** in a day's corner,
  shown on hover, opens a new record with the field set to that day. A calendar on `creation` or
  `modified` has the **+** only. With `endField` (a Date or Datetime), each record is drawn as a
  bar across every day from `field` to `endField`, and the bar wraps at the end of each week. A
  record keeps its row within the week, and it shows on the calendar from the first day to the last
  of the span, including one that started before the month shown. A record with no end (or an
  end before its start) takes its start day alone.

  `calendar.newOptions` points the day's **+** elsewhere — for a calendar that gathers other
  DocTypes' records into a read-only or virtual DocType, whose own **+** would never show. Each
  option names the `doctype` to create, its Date or Datetime `field` set to the day, an optional
  `endField` set to the same day (a Datetime one to its last minute) and a `label` (shown as
  given, so wrap it in `__()`; the DocType's label when omitted). An option shows only when the user may create its
  DocType; one left links straight to its form, several open a menu, and with none the **+** is
  hidden. The list's own DocType can be one of them.

  ```ts
  calendar: {
    field: "start_date", endField: "end_date",
    newOptions: [
      { label: __("Campaign"), doctype: "Campaign", field: "start_date", endField: "end_date" },
      { label: __("Diary"), doctype: "Marketing Log", field: "log_date" },
    ],
  },
  ```
- **Cards** is the default on a phone.
  - `title` defaults to the DocType's `titleField`, then `id`. `dateField` defaults to the first
    visible Date or Datetime field.
  - `image` names an **Attach Image** (or **Attach**) field, and defaults to the DocType's
    `imageField` (see `fieldtypes`).
    - Each card then shows it beside the title as a square thumbnail, cropped to fill.
    - Thumbnails load lazily. A `/private/files/…` image follows the File's read access, like any
      other private file.
  - A card whose image is empty or fails to load shows an avatar instead:
    - it holds the title's initials, from the first letter of the first and last words
      ("MARIA DA SILVA" → `MS`, "Acme" → `A`);
    - its colour is derived from the title, so the same title always gets the same colour;
    - it also appears when the field is above the reader's permission level.
- **Calendar** plots each row on the day of `field` (Date or Datetime) and loads the visible month.
- **Kanban** makes a column of each value of a **Select** `field`.
  - Columns follow `columns` or the field's options, with their translated labels and `optionColors`.
  - A value outside those still gets a column, so no card is hidden, and rows with no value go to "(empty)".
  - `titleField` defaults to the DocType's `titleField`, then `id`; `colorField` defaults to `field`,
    and a card shows an indicator only when `colorField` names another field.
  - A `field` the DocType does not have — or one above the reader's permission level — renders
    "The Kanban field {0} is not a field of {1}". Nothing enforces **Select**: another fieldtype still
    renders, with the columns built from the loaded rows alone.
  - Dragging a card to another column saves the field at once, sending the row's `modified`, so a
    stale card is refused. The card moves back if the server refuses the save (permission, workflow,
    validation, or a concurrent change).
  - Cards are draggable only when the user may write the DocType and the field is not read-only
    (declared, or above the user's permission level); submitted documents never move.
  - Group by a field the user edits: a field a controller computes is usually `readOnly`, and its
    board is read-only.
- **Gantt** draws a bar from `startField` to `endField` (Date or Datetime; `creation` works too).
  - Scales are Day, Week and Month, with previous, today and next navigation; clicking a bar opens the document.
    Week is the default and shows 12 weeks; Day shows 21 days, Month 12 months. The window starts one week —
    one month, at the Month scale — before the anchor's, and previous/next move 7 days, 4 weeks or 3 months.
  - Rows order by `startField asc` unless `orderBy` says otherwise. `titleField` defaults to the DocType's
    `titleField`, then `id`, and `colorField` to `status`.
  - The view loads only rows overlapping the window, a row without an end date is not drawn, and an end
    before the start is clamped to the start.
  - `progressField` (0–100) shades the bar. The view is read-only: bars are not dragged.

**Colour.** `colorField` usually names a **Select**, and the view paints each record with the
indicator colour of its value: the field's `optionColors`, then the framework's canonical statuses,
then a colour derived from the text. When `colorField` names a **Color** field, the record is painted
with the colour it holds instead — a calendar entry and a Gantt bar take its hue (lightened behind
the text, darkened for the text and the dot), and a Kanban card takes it as a coloured left edge
rather than an indicator showing the hex. A record whose Color field is empty keeps the neutral grey.
This is what lets a user pick any colour for a record (a campaign, a project) with the Color field's
picker and see it on the boards.

Kanban, Gantt and Calendar load up to 500 rows matching the filters instead of a page. When more
match, Kanban and Gantt say so and ask for narrower filters.

A DocType may have **several** form scripts: its owner's `<snake>.form.ts`, plus one per app extending it
(`extensions/<snake>.form.ts` — see `extending`). Their handlers accumulate, in app load order; every `refresh`,
`validate` and `onChange` runs. `defineListView` is the exception: one per DocType, and the last registration wins.

Global scripts (`client/*.ts`, listed under `desk.include` in `ddcore.app.ts`) run across the whole desk: masks, shortcuts, `defineForm` for several DocTypes.
Date field inputs carry `data-fieldname` and `data-fieldtype` for masks applied by event delegation.

## `defineProfileSection`

An app adds its own card to the profile page — `/app/profile` and `/portal/profile` — from a global
script: `desk.include` for the desk, `portal.include` for the portal (see `portal`). A Website User
loads only the portal's includes, so a card meant for them is registered there. Cards come after the
Password card, in the order they were registered; several apps may each add theirs, and registering
an `id` again replaces that card.

```ts
// client/profile.ts, listed under desk.include in ddcore.app.ts
import { defineProfileSection, ddcore } from "@ddcore/desk-sdk";

defineProfileSection<{ strength: string }>({
  id: "tagone_password",
  title: __("TagOne password"),
  // null hides the card: this person does not sign in through TagOne
  load: () => ddcore.call("tagone.services.profile.myTagonePassword"),
  info: (d) => [{ label: __("Password strength at last sign-in"), value: d.strength }],
  description: __("Changes your password in TagOne."),
  fields: [
    { fieldname: "password", fieldtype: "Password", label: __("New password"), reqd: true },
    { fieldname: "confirm", fieldtype: "Password", label: __("Confirm the new password"), reqd: true },
  ],
  primaryLabel: __("Change TagOne password"),
  successMessage: __("TagOne password changed."),
  submit: (values) => {
    if (values.password !== values.confirm) throw new Error(__("The two passwords do not match"));
    return ddcore.call("tagone.services.profile.changeMyTagonePassword", { password: values.password });
  },
});
```

- Every string is shown as given, so wrap each one in `__()`.
- `load` runs when the page opens. Its result goes to `info` and `submit`. `null` or `undefined`
  hides the card; a throw shows its message on the card instead of the info and fields. With no
  `load`, the card always shows.
- `fields` are rendered as in a form. A `reqd` field left empty stops the submit with
  "Fill in {0}".
- A throw from `submit`, or a rejected `ddcore.call`, shows its message on the card, as the Password
  card shows a wrong current password. A success clears the fields, shows `successMessage` as a toast
  when there is one, and runs `load` again.
- A card with no `fields` and no `submit` shows only its info and description.
- The core's Password card shows only when the person has a local password. `getMyProfile` answers
  `hasPassword`. Someone who signs in only through a credential provider or SSO has none, so a card
  like the one above is the only password card they see.
- Includes are loaded once per page load, so a change to the script shows after the browser reloads.
