// @ddcore/desk-sdk — types for app client scripts (*.form.ts and client/*.ts).
// At runtime the ddcore bundler resolves this module to window.__ddcoreDesk,
// implemented in desk/src/lib/desk-sdk.ts.
import type { BaseDoc, FieldDef, FieldWidth, Filters } from "@ddcore/sdk";
export type { FieldWidth };

/**
 * A button rendered with a field — beside its input, in the toolbar of a Table
 * or Report field's grid, or under an HTML field's content: an action on
 * *this field*, where `addButton` puts an action on the document. The desk owns
 * the markup, so the label is escaped for you and the field's own
 * `hidden`/`dependsOn` decide whether the button is on screen at all.
 */
export interface FieldButton {
  /** visible text, or the accessible name and tooltip when `icon` is set */
  label: string;
  /** an icon name: renders the button icon-only, with `label` as its tooltip */
  icon?: string;
  /** a returned promise keeps the button disabled, with a spinner, until it settles; its error is shown */
  onClick: () => any;
  /** identity within the field; a second call with the same key replaces the button */
  key?: string;
}

/**
 * An action on the rows ticked in a `gridSelect` grid (a Table or a Report
 * field): a button in the grid's toolbar reading `label (n)`, shown while at
 * least one selected row on screen passes `condition`.
 */
export interface GridAction<R = any> {
  /** visible text; the desk appends the count of selected rows it applies to */
  label: string;
  /**
   * gets the selected rows on screen that pass `condition`, in screen order —
   * a Table's own row objects, so `frm.setRowValue` takes them as they are.
   * The grid's actions are disabled until it settles, a rejection is shown,
   * and either way the selection is cleared.
   */
  onClick: (rows: R[]) => any;
  /** which selected rows the action applies to; one that throws counts as false */
  condition?: (row: R) => boolean;
  primary?: boolean;
  /** identity within the field (the label when missing); a second call with the same key replaces the action */
  key?: string;
}

export interface Frm<T extends BaseDoc = BaseDoc> {
  doc: T;
  doctype: string;
  meta: { doctype: any; children: Record<string, any>; permissions: Record<string, boolean> };
  /** `false` on a Single, even before its first save. */
  readonly isNew: boolean;
  /** whether there is something unsaved; always `false` on a tool Single until it calls `markClean` */
  readonly isDirty: boolean;
  readonly docstatus: number;
  /**
   * what the user may do: on a saved document `write`, `delete`, `submit`, `cancel`, `amend` and
   * `share` are the answers for that document (owner, shares, workflow state, the controller's
   * `hasPermission`, scopes); the rest, and all of a new document's, are the DocType's
   */
  readonly perm: Record<string, boolean>;
  isNewDoc(): boolean;
  getValue(field: string): any;
  setValue(field: string | Record<string, any>, value?: any): this;
  set(field: string, value: any): this;
  field(fieldname: string): FieldDef | undefined;
  /** overrides a field's metadata for this form, e.g. `hidden`, `readOnly`, `reqd`, `label`, `description` */
  setDfProperty(fieldname: string, prop: DfProperty, value: any): void;
  /**
   * overrides a property of one child field of a Table for this form: `hidden` takes its column
   * off the grid, its field off the row dialog and its column off the export; `label`,
   * `description` and `readOnly` change them in all three
   */
  setGridDfProperty(table: string, fieldname: string, prop: GridDfProperty, value: any): void;
  /**
   * puts a notice at the top of the form, in view while the form scrolls, with the actions it
   * offers; `null` takes it away, and so does each refresh
   */
  setBanner(message: string | null, opts?: FormBannerOptions): void;
  /** limits what a Link or a Table MultiSelect field searches, and which options it lists first; `fn` runs at each search */
  setQuery(fieldname: string, fn: () => LinkQuery): void;
  /** re-runs a Report field's report; it also re-runs by itself after a save or a reload */
  refreshField(fieldname: string): void;
  toggleDisplay(fieldname: string, show: boolean): void;
  toggleReqd(fieldname: string, reqd: boolean): void;
  toggleEnable(fieldname: string, enable: boolean): void;
  /**
   * puts an action on the document in the header: in the menu `group` (a text says the group
   * alone), or as a button of its own. `primary` highlights the button and puts it beside Save,
   * which stays, or highlights the menu it is in.
   */
  addButton(label: string, action: () => any, opts?: string | { group?: string; primary?: boolean }): this;
  removeButton(label: string): void;
  /**
   * points the header's back button (the chevron left of the title) at `path`, with `label`
   * as its tooltip (default "Back"); null hides it. By default it goes to the DocType's list,
   * or to the workspace for a Single. It stays as set across refreshes.
   */
  setBackRoute(path: string | null, label?: string): this;
  /** attaches a button to a field's control; adding twice with the same `key` replaces it */
  addFieldButton(fieldname: string, button: FieldButton): this;
  /** removes one button by `key`, or every button on the field when no key is given */
  removeFieldButton(fieldname: string, key?: string): void;
  /**
   * the rows ticked in a `gridSelect` grid (Table or Report field) that are still
   * on screen after its search and filters, in screen order; none while the grid is not shown
   */
  getSelectedRows<R = any>(fieldname: string): R[];
  /** unticks every row of a `gridSelect` grid */
  clearSelection(fieldname: string): void;
  /** adds an action on a `gridSelect` grid's selected rows; adding twice with the same `key` (or label) replaces it */
  addGridAction<R = any>(fieldname: string, action: GridAction<R>): this;
  /** removes one action by `key` (or label), or every action on the field when none is given */
  removeGridAction(fieldname: string, key?: string): void;
  setPrimaryAction(label: string, action: () => any): void;
  setInnerGroupAsPrimary(group: string): void;
  addIndicator(label: string, color?: string): void;
  addChild(fieldname: string, values?: Record<string, any>): any;
  removeChild(fieldname: string, idx: number): void;
  /**
   * sets fields of one row of a Table, found by the row object or its id: the
   * grid, the dirty state and the table's onChange follow, as after an edit in the grid
   */
  setRowValue(table: string, row: any, field: string | Record<string, any>, value?: any): this;
  trigger(fieldname: string, cdt?: string, cdn?: string, row?: any, changed?: string[]): Promise<void>;
  save(): Promise<boolean>;
  submit(): Promise<boolean>;
  cancel(): Promise<boolean>;
  reload(): Promise<void>;
  /** throws the unsaved edits away and goes back to the document as it was loaded */
  discardChanges(): Promise<void>;
  /**
   * tool Singles only: says that what is on screen is what the server has. Call it after loading
   * and after saving, not from `refresh`. From then on the form is dirty when its doc differs, and
   * leaving it asks first. `draftKey` (the id of the record being edited) also keeps what was typed
   * as a draft under that key, until another key is given; `null` stops keeping one
   */
  markClean(opts?: { draftKey?: string | null }): this;
  /**
   * calls a controller method (POST /api/resource/:doctype/:id/:method) and returns its result.
   * `reload` defaults to true: the form takes the answered doc and runs `refresh` again, so a
   * call made from `refresh` needs `{ reload: false }` or it loops forever
   */
  call(method: string, args?: Record<string, any>, opts?: { freeze?: boolean; reload?: boolean }): Promise<any>;
  /**
   * runs handler on each `event` the server sends with `ddcore.publish`, for as
   * long as this form is open: the handler is dropped when the form closes
   */
  onRealtime(event: string, handler: (payload: any) => void): this;
}

/**
 * what `frm.setDfProperty` changes: any field property, plus the grid's runtime-only flags.
 * `loading` puts a Table's grid in its loading state while a script fetches its rows: a
 * spinner in place of "No rows", or the rows on screen dimmed, with its actions disabled.
 * `displayScale` shows a Currency, Float or Int as value ÷ scale and stores what is typed × scale
 * (1000: thousands), with `displayPrecision` places on screen; what is stored does not change.
 * `quickCreate: false` leaves out the "+" inside a Link, for an app with its own way to create the target
 */
export type DfProperty = keyof FieldDef | "quickCreate" | "cannotAddRows" | "cannotDeleteRows" | "loading" | "displayScale" | "displayPrecision";

/** what `frm.setGridDfProperty` changes on a child field */
export type GridDfProperty = "hidden" | "label" | "description" | "readOnly" | "displayScale" | "displayPrecision";

export interface FormBannerOptions {
  /** `blue` (the default), `orange`, `red`, `green`, `yellow`, `gray` or `purple` */
  color?: string;
  /** buttons at the end of the notice; they are disabled while one of them runs */
  actions?: { label: string; onClick: () => any; primary?: boolean }[];
}

export interface FormHandlers<T extends BaseDoc = BaseDoc> {
  setup?: (frm: Frm<T>) => void;
  onload?: (frm: Frm<T>) => void;
  refresh?: (frm: Frm<T>) => void;
  validate?: (frm: Frm<T>) => void | boolean;
  beforeSave?: (frm: Frm<T>) => void;
  afterSave?: (frm: Frm<T>) => void;
  /** after the record is deleted from the form, while frm.doc still holds what it was */
  afterDelete?: (frm: Frm<T>) => void;
  /**
   * keyed by fieldname. On a Table it fires for a change in any of its rows:
   * cdt is the child DocType, cdn the row's id (none before its first save) and
   * row the row itself and changed the child fields that changed; adding or
   * removing a row fires it with none of them
   */
  onChange?: { [K in keyof T & string]?: (frm: Frm<T>) => void } & Record<string, (frm: Frm<T>, cdt?: string, cdn?: string, row?: any, changed?: string[]) => void>;
  /**
   * per Table field, keyed by the child fieldname: `onCellClick` runs when a
   * read-only cell of that field is clicked, `onChange` when that field of a row
   * changes (before the table's own onChange) — in the row dialog, as the reader
   * edits, on the dialog's copy of the row, with the table's onChange on Apply. `onRowClick` runs when a row is
   * clicked outside an editable control, a link, a button or a cell with its
   * own `onCellClick`. A Report field takes `onCellClick` (keyed by the
   * report's column) and `onRowClick` too, with the row as the report returned
   * it. A handler may be async; its error is shown
   */
  grids?: Record<string, {
    onCellClick?: Record<string, (frm: Frm<T>, row: any) => void | Promise<void>>;
    onRowClick?: (frm: Frm<T>, row: any) => void | Promise<void>;
    onChange?: Record<string, (frm: Frm<T>, row: any) => void>;
  }>;
}

/** what a field's `setQuery` answers */
export interface LinkQuery {
  filters?: Filters;
  /** ids to list before the other options, in this order; the filters, the typed text and the reader's permissions hold for them too */
  first?: string[];
  /** the heading over them in the list; the rest then goes under "Others" */
  firstLabel?: string;
  /**
   * a dialog's `Tree MultiSelect` only: which of the nodes shown take a tick. `filters` choose the
   * nodes shown, with the ancestors that lead to them; the others are only branches to open
   */
  selectable?: Filters;
}

export interface DialogHandle {
  values: Record<string, any>;
  setValue(f: string, v: any): void;
  getValue(f: string): any;
  setHtml(f: string, html: string): void;
  setDfProperty(fieldname: string, prop: string, value: any): void;
  /**
   * limits what a Link or a Table MultiSelect field searches, as `frm.setQuery` does on a form;
   * `fn` runs at each search, with the dialog's values at that moment. On a Tree MultiSelect it
   * chooses the nodes shown and, with `selectable`, the ones that take a tick, and runs again when
   * another field's value changes. It may return a promise
   */
  setQuery(fieldname: string, fn: (values: Record<string, any>) => LinkQuery | Promise<LinkQuery>): void;
  hide(): void;
  show(): void;
  busy: boolean;
}

/**
 * What a dialog's `File` field puts in `values`: the file the user chose,
 * base64-encoded. Nothing is uploaded and no `File` document is created.
 */
export interface DialogFile {
  name: string;
  /** Size in bytes. */
  size: number;
  /** MIME type as the browser reports it; may be empty. */
  type: string;
  base64: string;
}

/**
 * A dialog field: any DocType field, or one of the dialog-only ones. A `File`
 * hands the chosen file to the script as a `DialogFile` (or `null`) instead of
 * storing it; `options` is the accept list (`".pfx,.p12"`) and `maxBytes` the
 * size cap, 5 MB when left out. A `Tree MultiSelect` shows the tree DocType
 * named in `options` with a checkbox per node, and its value is the list of
 * ticked ids; `dialog.setQuery` limits what it offers.
 */
export type DialogField = Omit<FieldDef, "fieldtype"> & {
  fieldtype: FieldDef["fieldtype"] | "File" | "Tree MultiSelect";
  maxBytes?: number;
};

/** A dialog's extra, non-destructive button (see `DialogSpec.actions`). */
export interface DialogAction {
  label: string;
  /** an Icon name shown before the label */
  icon?: string;
  /** a returned promise keeps the dialog's buttons disabled until it settles; its error is shown */
  action: (values: Record<string, any>, dialog: DialogHandle) => any;
}

export interface DialogSpec {
  title: string;
  fields?: DialogField[];
  values?: Record<string, any>;
  primaryLabel?: string;
  /** the label of the button that closes the dialog without acting ("Cancel" when left out) */
  secondaryLabel?: string;
  /** leave out that button, for a dialog whose primary action already closes it */
  hideSecondary?: boolean;
  primaryAction?: (values: Record<string, any>, dialog: DialogHandle) => any;
  dangerLabel?: string;
  dangerAction?: (values: Record<string, any>, dialog: DialogHandle) => any;
  /** the Delete key runs the danger action too, and its button shows the key */
  dangerShortcut?: boolean;
  /**
   * extra non-destructive buttons, between the close button and the primary
   * one, in this order. Unlike the primary action they check no required
   * field, and none closes the dialog by itself: call `dialog.hide()`
   */
  actions?: DialogAction[];
  onChange?: (fieldname: string, values: Record<string, any>, dialog: DialogHandle) => void;
  /** text shown above the fields; markup only with `html: true` */
  message?: string;
  /**
   * `message` is markup, not text. Every value placed in it must go through
   * `escapeHtml`: a document's data is what someone typed (#170).
   */
  html?: boolean;
  size?: "sm" | "md" | "lg";
}

/** A persisted notification visible to the current authenticated user. */
export interface DeskNotification {
  id: string;
  title: string;
  message: string;
  creation: string;
  read: boolean;
  reference_doctype: string;
  reference_id: string;
  /** the path of this site the rule's `desk.url` named; absent, the notification opens its document */
  url?: string;
}
export interface NotificationListOptions { limit?: number; offset?: number; read?: boolean }
export interface NotificationPage { data: DeskNotification[]; total: number }

/** A ToDo document representing an assignment or pending task. */
export interface ToDoDoc {
  id: string;
  status: "Open" | "Closed" | "Cancelled";
  priority: "Low" | "Medium" | "High" | "Urgent";
  date?: string;
  allocated_to: string;
  assigned_by: string;
  description?: string;
  reference_type?: string;
  reference_id?: string;
  creation?: string;
  modified?: string;
}
/** One user's share on one document (SEC-03). */
export interface DocShare {
  id: string;
  user: string;
  share_doctype: string;
  share_id: string;
  read: boolean;
  write: boolean;
  share: boolean;
  override_scope: boolean;
  owner: string;
}
export interface DocSharesInfo {
  shares: DocShare[];
  canShare: boolean;
  canOverrideScope: boolean;
}
export interface ShareArgs {
  user: string;
  write?: boolean;
  share?: boolean;
  overrideScope?: boolean;
}
export interface AssignArgs {
  allocated_to: string;
  date?: string;
  priority?: "Low" | "Medium" | "High" | "Urgent";
  description?: string;
}
export interface PendingWorkOptions {
  limit?: number;
  offset?: number;
  status?: string;
  scope?: "assigned_to_me" | "assigned_by_me";
  priority?: string;
  /** Inclusive bounds on the due date. */
  date_from?: string;
  date_to?: string;
  /** 1 keeps only the tasks without a due date. */
  no_date?: number;
  /** 1 keeps the tasks without a due date too, alongside date_from/date_to. */
  undated?: number;
  /** The counterpart: the assigner in assigned_to_me, the assignee in assigned_by_me. */
  user?: string;
  /** Matches the description and the referenced document. */
  q?: string;
  /** "field asc|desc" on date, priority, status, description, creation, modified, allocated_to or assigned_by. */
  order_by?: string;
}
export interface PendingWorkPage {
  data: ToDoDoc[];
  total: number;
  /** Link titles of the page's rows (the users), by doctype then id. */
  titles?: Record<string, Record<string, string>>;
}

/** The signed-in user, as the desk's boot loaded it. */
export interface DeskSession {
  user: string;
  fullName: string;
  roles: string[];
  lang: string;
  /** The administrator working as `user`, while one is impersonating them. */
  impersonatedBy?: string;
}

export interface DeskAPI {
  notifications: {
    list(options?: NotificationListOptions): Promise<NotificationPage>;
    count(): Promise<number>;
    setRead(id: string, read: boolean): Promise<DeskNotification>;
  };
  assignments: {
    assign(doctype: string, id: string, args: AssignArgs): Promise<ToDoDoc>;
    complete(id: string): Promise<ToDoDoc>;
    revoke(id: string): Promise<{ success: boolean }>;
    reopen(id: string): Promise<ToDoDoc>;
    forDoc(doctype: string, id: string): Promise<ToDoDoc[]>;
    pending(options?: PendingWorkOptions): Promise<PendingWorkPage>;
  };
  /** Document sharing (SEC-03). Read is always granted; the server checks the sharer. */
  shares: {
    forDoc(doctype: string, id: string): Promise<DocSharesInfo>;
    add(doctype: string, id: string, args: ShareArgs): Promise<DocShare>;
    remove(doctype: string, id: string, user: string): Promise<{ ok: boolean }>;
  };
  /** Global search (OPS-08): documents the user can read whose id, title or search fields contain txt. */
  search: {
    global(txt: string, limit?: number): Promise<GlobalSearchHit[]>;
  };
  /**
   * Events the server sends with `ddcore.publish`. `on` returns the function
   * that removes the handler; nothing removes it by itself, so a form script
   * uses `frm.onRealtime`, which is dropped when the form closes.
   */
  realtime: {
    on(event: string, handler: (payload: any) => void): () => void;
    off(event: string, handler: (payload: any) => void): void;
  };
  _(s: string, args?: any[]): string;
  __(s: string, args?: any[]): string;
  /**
   * Who is signed in, as of the desk's boot: the user id, the full name, the
   * roles and the language. It mirrors the server's `ddcore.session`; it only
   * decides what the desk shows, and the server still checks every request.
   */
  readonly session: DeskSession;
  /** Whether the signed-in user has the role (`ddcore.session.roles` includes it). */
  hasRole(role: string): boolean;
  /**
   * Works as another user from now on: the page reloads into that user's
   * desk (or portal), with a banner to stop. Admin and System Manager only;
   * everything done meanwhile is recorded as the user, tagged with the
   * administrator in `impersonated_by`.
   */
  impersonate(user: string): Promise<void>;
  /** Calls a whitelisted method (POST /api/method/:path); the bar at the top of the desk runs while it is out. */
  call(path: string, args?: Record<string, any>): Promise<any>;
  /** Runs a `defineReport` (GET /api/report/:name): its columns and rows, and whether the user may export them. */
  report(name: string, filters?: Record<string, any>): Promise<{ meta: { canExport?: boolean; [k: string]: any }; result: { columns: any[]; rows: any[]; [k: string]: any } }>;
  db: {
    getValue(doctype: string, id: string | Record<string, any>, field: string): Promise<any>;
    getValue(doctype: string, id: string | Record<string, any>, fields: string[]): Promise<Record<string, any> | null>;
    /**
     * The rows the user may read, through `GET /api/resource`. `limit` left out is a page of 20;
     * `limit: 0` is every matching row, with no cap, as on the server. A negative limit is refused.
     */
    getList(doctype: string, args?: { filters?: Filters; fields?: string[]; orderBy?: string; limit?: number; start?: number }): Promise<any[]>;
    count(doctype: string, filters?: Filters): Promise<number>;
    getSingle(doctype: string): Promise<any>;
    getDoc(doctype: string, id: string): Promise<any>;
    setValue(doctype: string, id: string, values: Record<string, any>): Promise<any>;
    insert(doc: Record<string, any> & { doctype: string }): Promise<any>;
  };
  ui: {
    Dialog(spec: DialogSpec): DialogHandle;
    dialog(spec: DialogSpec): DialogHandle;
    /**
     * The messages of `msgprint`, `alert`, `confirm` and `toast` are **text**:
     * `__("Delete {0}?", [frm.doc.title])` is safe whatever the title holds.
     * `html: true` renders the message as markup instead; escape every value
     * in it with `escapeHtml`.
     */
    msgprint(message: string, opts?: { title?: string; indicator?: string; html?: boolean }): void;
    alert(message: string): void;
    /** `destructive`: the confirm button is a danger one and "No" is the primary, so Enter keeps the data and Delete confirms. */
    confirm(message: string, title?: string, opts?: { destructive?: boolean; html?: boolean }): Promise<boolean>;
    prompt(title: string, fields: DialogField[], primaryLabel?: string): Promise<Record<string, any> | null>;
    showError(e: any): void;
    toast(message: string, opts?: { title?: string; indicator?: string; timeout?: number; html?: boolean }): void;
    /**
     * Opens the Feedback modal of the user menu, with the type and title
     * filled in when given. Does nothing on a site where feedback is off.
     */
    openFeedback(opts?: { type?: "Bug" | "Improvement" | "Feature Request"; title?: string }): void;
  };
  format: {
    currency(v: any, precision?: number): string;
    /**
     * Rounds a value exactly the way the server is about to store it: the
     * site's currency precision and its rounding rule.
     */
    roundCurrency(v: any, precision?: number): number;
    date(v: any): string;
    number(v: any, precision?: number): string;
    value(v: any, field?: Partial<FieldDef>): string;
    /**
     * Indicator colour for a status value: the field's `optionColors` first,
     * then the framework's canonical statuses, then a stable hash. Pass the
     * field so a declared colour wins.
     */
    statusColor(v: string, field?: Partial<FieldDef>): string;
  };
  datetime: { today(): string; addMonths(d: string, n: number): string; addDays(d: string, n: number): string; dateDiff(a: string, b: string): number; monthDiff(a: string, b: string): number; monthStart(d?: string): string; monthEnd(d?: string): string };
  files: {
    /**
     * The URL of a small variant of a public image, for a list or a card:
     * `/files/<name>.png?w=128`. `width` is rounded up to the sizes the server
     * makes (64, 128, 256, 512; past 512 it is 512) — pass twice the CSS size
     * for a sharp picture on a retina screen. Any other URL (a private file,
     * not an image, empty) comes back unchanged.
     */
    thumbUrl(fileUrl: string | null | undefined, width: number): string;
  };
  meta(doctype: string): Promise<any>;
  route(path: string): Promise<void>;
  setRoute(...parts: string[]): Promise<void>;
}

export interface GlobalSearchHit {
  doctype: string;
  /** The DocType's translated label. */
  label: string;
  id: string;
  /** The title field's value, or the id. */
  title: string;
}

export declare function defineForm<T extends BaseDoc = BaseDoc>(doctype: string, handlers: FormHandlers<T>): void;
export type DeskViewMode = "list" | "calendar" | "cards" | "kanban" | "gantt" | "tree";

export interface CalendarNewOption {
  /** DocType the day's **+** creates a record in */
  doctype: string;
  /** Its Date or Datetime field set to the day */
  field: string;
  /** Optional: a second field set to the same day (a Datetime one to its last minute), e.g. an end date */
  endField?: string;
  /** Menu entry, shown as given — wrap it in `__()` (defaults to the DocType's label) */
  label?: string;
}

export interface CalendarViewOptions<T extends BaseDoc = BaseDoc> {
  /** Required: Date or Datetime field to plot records on the calendar */
  field: keyof T & string;
  /** Optional: Datetime or Date field for range spans */
  endField?: keyof T & string;
  /** Field shown as label inside the calendar chip (defaults to titleField or id) */
  titleField?: keyof T & string;
  /** Field determining chip color (e.g. "status", uses optionColors automatically) */
  colorField?: keyof T & string;
  /**
   * What the **+** in a day's corner creates, in place of a record of this DocType with `field`
   * set to the day. One option links straight to it; several open a menu. An option shows only
   * when the user may create its DocType, and the **+** hides when none remains.
   */
  newOptions?: CalendarNewOption[];
}

export interface CardViewOptions<T extends BaseDoc = BaseDoc> {
  /** Field shown as the card title (defaults to titleField or id) */
  title?: keyof T & string;
  /** Field shown under the title */
  subtitle?: keyof T & string;
  /** Date or Datetime shown in the footer (defaults to the first visible one) */
  dateField?: keyof T & string;
  /**
   * Attach Image (or Attach) field shown as a square thumbnail beside the title
   * (defaults to the DocType's `imageField`). When it is empty, fails to load or
   * is above the reader's permission level, the card shows the title's initials.
   */
  image?: keyof T & string;
  /** Indicator beside the title (defaults to the list's `indicator`, then `status`) */
  indicator?: (row: T) => { label: string; color: string } | null | undefined;
  /** Badges in the footer (defaults to the list's `badges`) */
  badges?: (row: T) => { label: string; color: string }[] | null | undefined;
}

export interface KanbanViewOptions<T extends BaseDoc = BaseDoc> {
  /** Required: the Select field whose values are the columns; dragging a card writes it. */
  field: keyof T & string;
  /** Columns in order; defaults to the field's options. */
  columns?: string[];
  /** Field shown as the card title (defaults to titleField or id) */
  titleField?: keyof T & string;
  /** Field shown under the title */
  subtitleField?: keyof T & string;
  /** Field determining the card's indicator color (defaults to the column field) */
  colorField?: keyof T & string;
}

export interface GanttViewOptions<T extends BaseDoc = BaseDoc> {
  /** Required: Date or Datetime field where a bar starts */
  startField: keyof T & string;
  /** Required: Date or Datetime field where a bar ends; rows without one are not drawn */
  endField: keyof T & string;
  /** Field shown as the row label (defaults to titleField or id) */
  titleField?: keyof T & string;
  /** Field determining bar color (e.g. "status", uses optionColors automatically) */
  colorField?: keyof T & string;
  /** Numeric field from 0 to 100 drawn as progress inside the bar */
  progressField?: keyof T & string;
}

export interface TreeViewOptions<T extends BaseDoc = BaseDoc> {
  /**
   * The node label: a template such as "{acronym} - {title}" (its placeholders
   * are fetched; an empty one renders as nothing, with the empty brackets and
   * end separators it leaves) or a function of the row, which sees `id`, the
   * title field and `fields`. Defaults to the title field.
   */
  title?: string | ((row: T) => string);
  /** Extra fields a `title` function reads. */
  fields?: (keyof T & string)[];
  /** Order within each level, e.g. "title asc"; replaces the default groups-first order. */
  orderBy?: string;
}

/** What a list action's `onClick` receives besides the ids. */
export interface ListActionContext<T extends BaseDoc = BaseDoc> {
  doctype: string;
  /** The loaded values of the rows the action applies to, in list order. */
  rows: T[];
  /** Reloads the list; it also reloads, with the selection cleared, once `onClick` settles. */
  refresh(): void;
}

/** A button over the rows selected in the List or Cards view. */
export interface ListAction<T extends BaseDoc = BaseDoc> {
  /** Button text, shown as given — wrap it in `__()`. The desk appends the count of rows it applies to. */
  label: string;
  /**
   * Per-row filter: the button shows while at least one selected row passes, and only those rows
   * reach `onClick`. A condition that throws counts as `false`.
   */
  condition?: (row: T) => boolean;
  /** `true` draws the button as primary. */
  primary?: boolean;
  /**
   * Runs on a click, with the button disabled until it settles. A rejection is shown to the user;
   * either way the selection is cleared and the list reloads.
   */
  onClick(ids: string[], list: ListActionContext<T>): any | Promise<any>;
}

/** What a toolbar action's `onClick` receives. */
export interface ListToolbarContext {
  doctype: string;
  /** The filters the current view loads with, as `[field, op, value]` triples (a calendar or Gantt adds its window); the search box is left out. */
  filters: [string, string, any][];
  /** Reloads the list; it also reloads once `onClick` settles. */
  refresh(): void;
}

/** A button on the list toolbar that needs no selection, e.g. "Pay out all". */
export interface ListToolbarAction {
  /** Button text, shown as given — wrap it in `__()`. */
  label: string;
  /** Whether to show the button, asked when the list renders (e.g. `() => ddcore.hasRole("Manager")`). A condition that throws counts as `false`. */
  condition?: () => boolean;
  /** `true` draws the button as primary. */
  primary?: boolean;
  /**
   * Runs on a click, with the list's action buttons disabled until it settles. A rejection is
   * shown to the user; either way the list reloads, keeping the selection.
   */
  onClick(list: ListToolbarContext): any | Promise<any>;
}

/** Adjustments for a DocType's list view (see docs/agent/form-api.md). */
/**
 * A total shown above a list's rows, computed by the server over every row the list's filters
 * match — not only the page on screen — and recomputed whenever the list reloads.
 */
export interface ListSummaryCard {
  /** Shown as given — wrap it in `__()`. */
  label: string;
  /** `"count"` (the default) or `"sum:<fieldname>"`, as a workspace number card takes. */
  aggregate?: "count" | `sum:${string}`;
  /**
   * Narrows this card to part of the rows, on top of the list's filters: `[field, op, value]`
   * triples, or `{ field: value }` for equalities.
   */
  filters?: [string, string, any][] | Record<string, any>;
  /** How the value is formatted; left out, `Int` for a count and the summed field's type for a sum. */
  datatype?: "Currency" | "Int" | "Float" | "Data" | "Date" | "Datetime";
  /** Colours the value, as a report's summary does. */
  indicator?: "red" | "green" | "orange" | "blue";
}

export interface ListViewOptions<T extends BaseDoc = BaseDoc> {
  /**
   * Allowed views for this DocType; defaults to ["list", "cards"] plus
   * "calendar", "kanban" and "gantt" for each one configured. A tree DocType
   * (`isTree`) gets "tree" as well, first and so by default.
   */
  views?: DeskViewMode[];
  calendar?: CalendarViewOptions<T>;
  card?: CardViewOptions<T>;
  kanban?: KanbanViewOptions<T>;
  gantt?: GanttViewOptions<T>;
  tree?: TreeViewOptions<T>;
  /** Displayed columns, overriding `inListView` from meta. */
  columns?: (keyof T & string)[];
  /** Initial filters; URL query string still takes precedence. */
  filters?: Partial<Record<keyof T & string, any>>;
  /** Initial sorting, e.g. "due_date asc". */
  orderBy?: string;
  /** Initial page size. */
  pageSize?: number;
  /** Cell text formatter (plain text, not HTML). */
  formatters?: Partial<Record<keyof T & string, (value: any, row: T) => string>>;
  /** Replaces the status column; return null to show nothing. */
  indicator?: (row: T) => { label: string; color: string } | null | undefined;
  /** `false` hides the docstatus filter of a submittable DocType. Default `true`. */
  docstatusFilter?: boolean;
  /**
   * `false` opens the filter card when a user has not chosen yet. Default `true`: the card
   * stays behind the list's Filters button, whose badge counts the filters in force, and the
   * button remembers each user's choice per DocType in the browser.
   */
  filtersCollapsed?: boolean;
  /** `false` hides the trailing "Modified" column. Default `true`. */
  modifiedColumn?: boolean;
  /**
   * Shows (`true`) or hides (`false`) the leading document-id column. Left
   * out, the column is hidden when the id is a hash (or the title field is
   * the id and a column) and shown otherwise. Hidden, the row stays
   * clickable, and the title field's cell links to the document.
   */
  idColumn?: boolean;
  /**
   * `false` hides the list's Columns menu, where each user hides and adds columns (kept in their
   * browser, per tenant and DocType, until "Reset to default"). Default `true`: the app's
   * `columns`, `idColumn` and `modifiedColumn` are then only where a user starts.
   */
  columnChooser?: boolean;
  /**
   * Link columns shown as the linked document's title, as text rather than a link, so a click
   * on the cell opens the row's own document. For a list whose rows are easily mistaken for the
   * document they link to — the classes of a course, say.
   */
  plainLinks?: (keyof T & string)[];
  /**
   * Columns whose cell links to the URL the function returns for the row — a desk path such as
   * `"/app/HR/Employee?job_title=" + encodeURIComponent(row.id)`, whose query string filters that
   * list — in place of opening the row's document. An empty return (or a throw) leaves the cell
   * plain text. It wins over a Link column's own link. List view only.
   */
  cellLinks?: Partial<Record<keyof T & string, (value: any, row: T) => string | null | undefined>>;
  /** Fields fetched beyond the columns, for `indicator`, `badges`, `formatters` and `cellLinks`. */
  fields?: (keyof T & string)[];
  /** Extra indicators shown after the status, in the same cell. */
  badges?: (row: T) => { label: string; color: string }[] | null | undefined;
  /**
   * Choices appended after a divider to a standard Select filter, keyed by fieldname. Choosing
   * one applies its `filters` in place of `[field, "=", value]`.
   */
  filterOptions?: Partial<Record<keyof T & string, { value: string; label: string; filters: [string, string, any][] }[]>>;
  /**
   * What the Link of a standard filter offers, keyed by fieldname, as `frm.setQuery` does on a form. It
   * limits the choices only: the list still filters by the one picked, a value in the URL included.
   */
  filterQueries?: Partial<Record<keyof T & string, () => LinkQuery | Promise<LinkQuery>>>;
  /**
   * Date and Datetime fields filtered by a from and a to day instead of a single one, each
   * shown in the filter card (standard filter or not). Either side may be left empty; the URL
   * carries `field=from..to`, and a bare day still means that day alone.
   */
  rangeFilters?: (keyof T & string)[];
  /** Buttons shown next to "Delete (n)" while rows are selected in the List or Cards view. */
  actions?: ListAction<T>[];
  /** Buttons on the list toolbar, in every view, that run with or without a selection. */
  toolbarActions?: ListToolbarAction[];
  /** Totals above the rows, over everything the filters match; see `ListSummaryCard`. */
  summary?: ListSummaryCard[];
}

export declare function defineListView<T extends BaseDoc = BaseDoc>(doctype: string, opts: ListViewOptions<T>): void;

/** A read-only line on a profile section, laid out like the Account card's. */
export interface ProfileSectionInfo {
  /** Shown as given — wrap it in `__()`. */
  label: string;
  value: any;
}

/**
 * A card an app adds to the profile page (`/app/profile` and `/portal/profile`), after the
 * Password card. Register it from a `desk.include` or `portal.include` script; every string is
 * shown as given, so wrap each one in `__()`.
 */
export interface ProfileSection<D = any> {
  /** Unique key; registering the same id again replaces the section. */
  id: string;
  title: string;
  /**
   * The card's data, handed to `info` and `submit`. `null` or `undefined` hides the card, for
   * a person it does not apply to; a throw shows the message on the card. Left out, the card
   * always shows.
   */
  load?: () => D | null | undefined | Promise<D | null | undefined>;
  /** Read-only lines above the fields. */
  info?: (data: D) => ProfileSectionInfo[];
  /** A muted note above the button. */
  description?: string;
  /** Rendered as in a form; a `reqd` field left empty stops the submit. */
  fields?: FieldDef[];
  /** The button's text; `Save` when left out. */
  primaryLabel?: string;
  /**
   * Runs on the button. A throw, or a rejected `ddcore.call`, shows its message on the card;
   * a success clears the fields and runs `load` again.
   */
  submit?: (values: Record<string, any>, data: D) => any;
  /** A green toast after a successful submit. */
  successMessage?: string;
}

export declare function defineProfileSection<D = any>(section: ProfileSection<D>): void;
export declare const ddcore: DeskAPI;
/**
 * Escapes `& < > " '` so a value can go into markup: a message passed with
 * `html: true`, or a dialog's HTML field (`setHtml`).
 */
export declare function escapeHtml(s: unknown): string;
export declare const _: DeskAPI["_"];

declare global {
  const __: (s: string, args?: any[]) => string;
}
