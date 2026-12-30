import { seg, appPrefix } from "./routes";
// FormController — the `frm` object form scripts receive. Holds the doc as
// reactive state, tracks dirtiness and exposes the API described in
// @ddcore/desk-sdk (setValue, addButton, call, setQuery...).
import type { FieldButton, GridAction, LinkQuery } from "@ddcore/desk-sdk";
import { api } from "./api";
import { subscribe } from "./events";
import { getMeta, newDoc, type Meta, type Field, isLayout } from "./meta";
import { evalExpr } from "./expr";
import { toast, showError, ui } from "./ui.svelte";
import { __ } from "./boot.svelte";
import { goto } from "$app/navigation";
import { validateEmailFields } from "./email";
import { registerTitles } from "./titles.svelte";
import { dynamicLinksOf } from "./doctype-selector";
import { getRememberedWorkspace } from "./components/sidebar-workspace";

function recordBase(frm: { basePath: string; doctype: string }): string {
  return frm.basePath || `${currentWsPrefix()}/${seg(frm.doctype)}`;
}

function currentWsPrefix(): string {
  return appPrefix(getRememberedWorkspace());
}

export interface FormHandlers {
  setup?: (frm: FormController) => void;
  onload?: (frm: FormController) => void;
  refresh?: (frm: FormController) => void;
  validate?: (frm: FormController) => void | boolean;
  beforeSave?: (frm: FormController) => void;
  afterSave?: (frm: FormController) => void;
  /** after the record is deleted, while frm.doc still holds what it was */
  afterDelete?: (frm: FormController) => void;
  /** keyed by fieldname; for a Table, cdt/cdn/row name the child row that changed and changed its fields */
  onChange?: Record<string, (frm: FormController, cdt?: string, cdn?: string, row?: any, changed?: string[]) => void>;
  /**
   * per Table field, keyed by the child fieldname: onCellClick for a click on a
   * read-only cell, onChange for a change of that field in a row. onRowClick
   * runs for a click anywhere else on a row. A Report field takes onCellClick
   * (keyed by the report's column) and onRowClick too
   */
  grids?: Record<string, {
    onCellClick?: Record<string, (frm: FormController, row: any) => void | Promise<void>>;
    onRowClick?: (frm: FormController, row: any) => void | Promise<void>;
    onChange?: Record<string, (frm: FormController, row: any) => void>;
  }>;
}

const registry = new Map<string, FormHandlers[]>();
export function registerForm(doctype: string, h: FormHandlers) {
  const list = registry.get(doctype) || [];
  list.push(h);
  registry.set(doctype, list);
}
export function formHandlers(doctype: string): FormHandlers[] { return registry.get(doctype) || []; }

const loadedScripts = new Set<string>();
/**
 * Loads /assets/apps/<app>/forms/<snake>.js once per app that ships one: the
 * DocType's own, then each app extending it. Their handlers accumulate — a
 * second script adds behaviour, it does not replace the first.
 */
export async function loadFormScript(meta: Meta) {
  const d = meta.doctype;
  for (const app of d.formApps || []) {
    const url = `/assets/apps/${app}/forms/${snake(d.name)}.js`;
    if (loadedScripts.has(url)) continue;
    loadedScripts.add(url);
    try {
      await import(/* @vite-ignore */ url + "?v=" + (window as any).__ddcoreLoaded);
    } catch (e) {
      console.error("form script", url, e);
      toast(__("Could not load the form script: {0}", [String(e)]), { indicator: "red" });
    }
  }
}

export const snake = (s: string) =>
  s.replace(/([a-z0-9])([A-Z])/g, "$1_$2").toLowerCase().replace(/[^a-z0-9]+/g, "_").replace(/^_+|_+$/g, "");

export interface Button { label: string; group?: string; action: () => any; primary?: boolean }

export type { FieldButton, GridAction };

/** A notice at the top of a form (frm.setBanner): text, a colour and the actions it offers. */
export interface FormBanner {
  message: string;
  color?: string;
  actions?: { label: string; onClick: () => any; primary?: boolean }[];
}

/** What a grid on screen lends the form: its selected rows and a way to clear them. */
export interface GridSelection {
  rows: () => any[];
  clear: () => void;
}

export class FormController {
  doc = $state<any>({});
  /** The document as last loaded or marked clean, as JSON: what isDirty compares with. */
  original = $state("");
  /** The document as last loaded from the server: what a setOnlyOnce field is held to. */
  saved = $state.raw<any>({});
  /** What the user may do to this document, as the server last answered; null when it did not say. */
  private docPerm = $state.raw<Record<string, boolean> | null>(null);
  meta: Meta;
  doctype: string;
  /**
   * Where this doctype's list lives and its records under it. A page with its
   * own routes (the To-Do page: /app/todo) sets it; otherwise the workspace's.
   */
  basePath = "";
  buttons = $state<Button[]>([]);
  fieldButtons = $state<Record<string, FieldButton[]>>({});
  gridActions = $state<Record<string, GridAction[]>>({});
  /** the selection of each Table or Report field's grid on screen, registered by the grid */
  private gridSelections = new Map<string, GridSelection>();
  primaryAction = $state<{ label: string; action: () => any } | null>(null);
  indicators = $state<{ label: string; color: string }[]>([]);
  /**
   * Where the header's back button goes, set by a script with `setBackRoute`:
   * a path, or null to hide the button; undefined keeps the desk's default.
   */
  backRoute = $state<{ path: string | null; label?: string } | undefined>(undefined);
  dfProps = $state<Record<string, Partial<Field>>>({});
  /** what a script overrode on the child fields of a Table, by table and child fieldname (setGridDfProperty) */
  gridDfProps = $state<Record<string, Record<string, Partial<Field>>>>({});
  /** the notice a script put at the top of the form (setBanner) */
  banner = $state<FormBanner | null>(null);
  queries = new Map<string, () => LinkQuery>();
  saving = $state(false);
  loading = $state(true);
  fieldErrors = $state<Record<string, string>>({});
  /** Bumped by refreshField; a Report field re-runs its report when its counter moves. */
  fieldRefresh = $state<Record<string, number>>({});
  handlers: FormHandlers[];
  private setupDone = false;
  /** how many runRefresh are under way: a call that reloads runs one inside another */
  private refreshing = 0;
  /** the methods already reported by warnCallInRefresh */
  private warnedCalls = new Set<string>();
  /** whether a tool Single's script said what its clean content is (markClean) */
  private tracked = $state(false);
  /** the key a tool Single's draft is kept under; null keeps none */
  draftId = $state<string | null>(null);
  /** the view's: told of each markClean, with the draft key that was in effect before it */
  onMarkClean: ((previous: string | null) => void) | null = null;
  /** what onRealtime subscribed, dropped by dispose when the form closes */
  private realtimeOffs: (() => void)[] = [];
  /** per Table, the working copy of a row its open row dialog edits (#162) */
  private rowDrafts = new Map<string, any>();
  /** what became of a closed dialog's copy: the row Apply wrote it to, or null after Cancel */
  private closedDrafts = new WeakMap<object, any>();

  constructor(meta: Meta, doc: any) {
    this.meta = meta;
    this.doctype = meta.doctype.name;
    if (doc?._linkTitles) registerTitles(doc._linkTitles);
    doc = this.takePerm(doc);
    this.doc = doc;
    this.original = JSON.stringify(doc);
    this.saved = doc ? JSON.parse(this.original) : {};
    this.handlers = formHandlers(this.doctype);
    this.loading = false;
  }

  /** Runs handler on each `event` sent with ddcore.publish, for as long as this form is open. */
  onRealtime(event: string, handler: (payload: any) => void) {
    this.realtimeOffs.push(subscribe(event, handler));
    return this;
  }

  /** The form is closing: drop what it subscribed to. */
  dispose() {
    for (const off of this.realtimeOffs.splice(0)) off();
  }

  // ------------------------------------------------------------- doc state
  get isSingle() { return !!this.meta.doctype.isSingle; }
  /**
   * A Single is never new: before its first save the server already answers with
   * the declared defaults, which are the settings in effect (`__islocal` only says
   * no row was written yet). Treating it as new labelled it "New" and hid its menu
   * and sidebar.
   */
  get isNew() { return !this.isSingle && (!!this.doc.__islocal || !this.doc.id); }
  isNewDoc() { return this.isNew; }
  /**
   * A tool Single (#114) is a form filled on screen and handed to a service:
   * its readers edit it and nothing of it is saved. It is never dirty — no
   * "Not saved", no draft and no prompt on leaving — until its script calls
   * markClean (#194).
   */
  get isTool() { return this.isSingle && !!this.meta.doctype.tool; }
  get isDirty() { return (!this.isTool || this.tracked) && JSON.stringify(this.doc) !== this.original; }
  /** What a draft is made over: if it differs on coming back, the record changed underneath the draft. */
  get draftBase(): string | null { return this.isTool ? this.original : this.doc.modified ?? null; }
  get docstatus(): number { return Number(this.doc.docstatus || 0); }
  get isSubmittable() { return !!this.meta.doctype.submittable; }
  get workflow() { return this.doc?._workflow; }
  get readOnly() {
    if (this.isTool) return false;
    if (this.workflow && (this.workflow.allowEdit === false || !this.perm?.write)) {
      return true;
    }
    // a saved document (a Single is always saved) without write permission
    return (!this.isNew && !this.perm?.write) || this.docstatus === 2 || (this.docstatus === 1 && !this.meta.doctype.fields.some((f) => f.allowOnSubmit));
  }
  /** The DocType's permissions, with those on this very document over them once it is saved (#211). */
  get perm(): Record<string, boolean> {
    return this.isNew || !this.docPerm ? this.meta.permissions : { ...this.meta.permissions, ...this.docPerm };
  }
  /**
   * Keeps the permissions the server answered with a document (`_perm`) and
   * returns it without them: they are not content, to be saved, drafted or
   * compared. The same document without them (a discard) keeps the ones it had.
   */
  private takePerm(doc: any): any {
    if (!doc?._perm) {
      if (doc?.id !== this.doc?.id) this.docPerm = null;
      return doc;
    }
    const { _perm, ...rest } = doc;
    this.docPerm = _perm;
    return rest;
  }

  field(fieldname: string): Field | undefined {
    const f = this.meta.doctype.fields.find((x) => x.fieldname === fieldname);
    if (!f) return undefined;
    const props = { ...(this.dfProps[fieldname] || {}) };
    if (fieldname === "id" && !this.isNew && !props.description && this.meta.doctype.idGeneration?.prompt) {
      props.description = __("To change it, click the title above or Rename in the menu.");
    }
    return { ...f, ...props };
  }

  /**
   * Whether a setOnlyOnce field already holds a saved value, which the server
   * refuses to change. Given a row of the table `table`, the row's own saved
   * value; a row not saved yet takes any value.
   */
  isSetOnce(f: Field, row?: any, table?: string): boolean {
    if (!f.setOnlyOnce) return false;
    const saved = row
      ? (this.isNew ? [] : this.saved?.[table!] || []).find((r: any) => r.id && r.id === row.id)
      : this.isNew ? undefined : this.saved;
    const v = saved?.[f.fieldname!];
    return v != null && v !== "";
  }

  /** Whether a field can be edited right now (docstatus, readOnly, allowOnSubmit, setOnlyOnce, readOnlyDependsOn). */
  isFieldEditable(f: Field): boolean {
    if (!this.isTool) {
      if (this.workflow && (this.workflow.allowEdit === false || !this.perm?.write)) return false;
      if (!this.isNew && !this.perm?.write) return false;
    }
    if (this.isSingle && f.fieldname === "id") return false;
    if (f.fieldname === "id" && !this.isNew) return false;
    if (f.readOnly) return false;
    if (this.isSetOnce(f)) return false;
    if (this.docstatus === 2) return false;
    if (this.docstatus === 1 && !f.allowOnSubmit) return false;
    if (f.readOnlyDependsOn && evalExpr(f.readOnlyDependsOn, this.doc)) return false;
    return true;
  }
  /**
   * Whether the form header may offer editing the titleField of a saved draft:
   * only when the field itself could be edited now, so a readOnly or a
   * setOnlyOnce title already set is not offered for a save the server refuses (#161).
   */
  get canEditTitleField(): boolean {
    const tf = this.meta.doctype.titleField;
    if (this.isNew || !tf || !this.perm?.write || this.docstatus !== 0) return false;
    const f = this.field(tf);
    // a link's value is an id, picked in its own control and never typed
    return !!f && f.fieldtype !== "Link" && f.fieldtype !== "Dynamic Link" && this.isFieldEditable(f);
  }
  isFieldVisible(f: Field): boolean {
    if (f.hidden) return false;
    if (f.dependsOn && !evalExpr(f.dependsOn, this.doc)) return false;
    return true;
  }
  isFieldMandatory(f: Field): boolean {
    return !!f.reqd || (!!f.mandatoryDependsOn && evalExpr(f.mandatoryDependsOn, this.doc));
  }

  getValue(f: string) { return this.doc[f]; }
  setValue(f: string | Record<string, any>, v?: any) {
    const values = typeof f === "string" ? { [f]: v } : f;
    for (const [k, val] of Object.entries(values)) {
      if (this.doc[k] === val) continue;
      this.doc[k] = val;
      if (this.fieldErrors[k]) delete this.fieldErrors[k];
      this.trigger(k);
      // a document of the old DocType means nothing under the new one
      for (const link of dynamicLinksOf(this.meta.doctype, k)) {
        if (!(link in values) && this.doc[link]) this.setValue(link, null);
      }
    }
    return this;
  }
  set(f: string, v: any) { return this.setValue(f, v); }

  /**
   * Fires the onChange handler for a field (and fetchFrom updates). For a
   * Table, cdt is the child DocType, cdn the row's id (none before its first
   * save), row the row itself and changed the child fields that changed: each
   * one's grids.<table>.onChange handler runs first, then the table's onChange.
   */
  trigger(fieldname: string, cdt?: string, cdn?: string, row?: any, changed?: string[]) {
    return this.fire(fieldname, cdt, cdn, row, changed, true, true);
  }

  /** trigger's body: `rowHandlers` runs the child fields' handlers, `tableHandlers` the field's own onChange. */
  private async fire(fieldname: string, cdt: string | undefined, cdn: string | undefined, row: any, changed: string[] | undefined, rowHandlers: boolean, tableHandlers: boolean) {
    const f = this.field(fieldname);
    if (f && (f.fieldtype === "Link" || f.fieldtype === "Dynamic Link")) await this.applyFetchFrom(fieldname);
    // awaits only an asynchronous handler, so synchronous ones still run within setRowValue
    for (const k of row && rowHandlers ? changed ?? [] : []) {
      for (const h of this.handlers) {
        const fn = h.grids?.[fieldname]?.onChange?.[k];
        if (!fn) continue;
        try {
          const r: any = fn(this, row);
          if (r instanceof Promise) await r;
        } catch (e) { showError(e); }
      }
    }
    if (!tableHandlers) return;
    for (const h of this.handlers) {
      try { await h.onChange?.[fieldname]?.(this, cdt, cdn, row, changed); } catch (e) { showError(e); }
    }
  }

  /**
   * The reader changed fields of a row in its row dialog: `draft` is the
   * dialog's working copy of the row (#162). The child fields' handlers run on
   * it now, as in an inline grid, and until the dialog closes a setRowValue
   * given the copy (or its row's id) changes the copy, which the dialog shows.
   * The table's onChange waits for Apply (applyRowDraft).
   */
  editRowDraft(table: string, draft: any, changed: string[]) {
    this.rowDrafts.set(table, draft);
    return this.fire(table, this.field(table)?.options, draft.id, draft, changed, true, false);
  }

  /**
   * Closes a row dialog's working copy. Apply passes the row it wrote the
   * copy to and the fields that changed, and the table's onChange fires —
   * the child fields' handlers already ran while the reader typed. Cancel
   * passes no row. A late setRowValue on the copy (an asynchronous handler
   * finishing after the dialog closed) goes to that row, or nowhere.
   */
  closeRowDraft(table: string, target?: any, changed: string[] = []) {
    const draft = this.rowDrafts.get(table);
    this.rowDrafts.delete(table);
    if (draft && typeof draft === "object") this.closedDrafts.set(draft, target ?? null);
    if (target) return this.fire(table, this.field(table)?.options, target.id, target, changed, false, true);
  }

  private async applyFetchFrom(linkField: string) {
    const targets = this.meta.doctype.fields.filter((x) => x.fetchFrom && x.fetchFrom.split(".")[0] === linkField);
    if (!targets.length) return;
    const lf = this.field(linkField)!;
    const link = this.doc[linkField];
    const target = lf.fieldtype === "Dynamic Link" ? this.doc[lf.options] : lf.options;
    if (!link || !target) { for (const t of targets) if (t.readOnly) this.doc[t.fieldname!] = null; return; }
    const fields = targets.map((t) => t.fetchFrom!.split(".")[1]);
    try {
      const rows = await api.list(target, { filters: { id: link }, fields, limit: 1 });
      const row = rows[0] || {};
      for (const t of targets) {
        const src = t.fetchFrom!.split(".")[1];
        if (t.readOnly || !this.doc[t.fieldname!]) this.doc[t.fieldname!] = row[src] ?? null;
      }
    } catch (e) { showError(e); }
  }

  // ------------------------------------------------------------- children
  addChild(fieldname: string, values: any = {}) {
    const f = this.field(fieldname);
    const rows = (this.doc[fieldname] ||= []);
    const row = { doctype: f?.options, parentfield: fieldname, parenttype: this.doctype, idx: rows.length + 1, __islocal: true, ...values };
    rows.push(row);
    // the reactive copy: a change made through it reaches the grid
    return rows[rows.length - 1];
  }
  removeChild(fieldname: string, idx: number) {
    const rows = this.doc[fieldname] || [];
    rows.splice(idx, 1);
    rows.forEach((r: any, i: number) => (r.idx = i + 1));
  }
  /**
   * Sets fields of one row of a Table, found by the row object or its id, and
   * fires the table's onChange once with the fields that changed, as an edit
   * in the grid does. While the row's dialog is open it changes the dialog's
   * copy instead, and the table's onChange waits for Apply (editRowDraft).
   */
  setRowValue(fieldname: string, row: any, f: string | Record<string, any>, v?: any) {
    if (row && typeof row === "object" && this.closedDrafts.has(row)) {
      row = this.closedDrafts.get(row);
      if (!row) return this; // the dialog was cancelled: its copy is gone
    }
    const rows: any[] = this.doc[fieldname] || [];
    const id = typeof row === "object" && row ? row.id : row;
    const draft = this.rowDrafts.get(fieldname);
    const inDialog = !!draft && (row === draft || (!!id && draft.id === id));
    const target = inDialog ? draft : rows.find((r) => r === row) ?? (id ? rows.find((r) => r.id === id) : undefined);
    if (!target) throw new Error(`setRowValue: no row ${JSON.stringify(id ?? null)} in ${fieldname}`);
    const values = typeof f === "string" ? { [f]: v } : f;
    const changed: string[] = [];
    for (const [k, val] of Object.entries(values)) {
      if (target[k] === val) continue;
      target[k] = val;
      changed.push(k);
    }
    // in an open row dialog, the table's onChange waits for Apply
    if (changed.length) this.fire(fieldname, this.field(fieldname)?.options, target.id, target, changed, true, !inDialog);
    return this;
  }

  // ------------------------------------------------------------- grid cells
  /** Every script's handler for a click on a cell of `fieldname`'s grid. */
  cellClickHandlers(fieldname: string, column: string) {
    return this.handlers.flatMap((h) => h.grids?.[fieldname]?.onCellClick?.[column] ?? []);
  }
  clickCell(fieldname: string, column: string, row: any) { this.runClickHandlers(this.cellClickHandlers(fieldname, column), row); }
  /** Every script's handler for a click on a row of `fieldname`'s grid. */
  rowClickHandlers(fieldname: string) {
    return this.handlers.flatMap((h) => h.grids?.[fieldname]?.onRowClick ?? []);
  }
  clickRow(fieldname: string, row: any) { this.runClickHandlers(this.rowClickHandlers(fieldname), row); }
  private runClickHandlers(fns: ((frm: FormController, row: any) => void | Promise<void>)[], row: any) {
    for (const fn of fns) {
      try {
        const r: any = fn(this, row);
        if (r && typeof r.then === "function") r.then(undefined, showError);
      } catch (e) { showError(e); }
    }
  }

  // ------------------------------------------------------------- ui api
  addButton(label: string, action: () => any, opts?: string | { group?: string; primary?: boolean }) {
    const { group, primary } = typeof opts === "string" ? { group: opts, primary: undefined } : opts ?? {};
    if (!this.buttons.find((b) => b.label === label && b.group === group)) this.buttons.push({ label, action, group, ...(primary ? { primary } : {}) });
    return this;
  }
  removeButton(label: string) { this.buttons = this.buttons.filter((b) => b.label !== label); }
  /**
   * Points the header's back button at `path`, `label` its tooltip; null hides
   * the button. It is not reset on refresh: set once, it stays until set again.
   */
  setBackRoute(path: string | null, label?: string) { this.backRoute = { path, label }; return this; }
  clearButtons() { this.buttons = []; this.indicators = []; this.banner = null; this.clearFieldButtons(); this.gridActions = {}; }

  /**
   * Attaches a button to a field's control. Adding twice for the same field and
   * `key` replaces the button, so a label carrying a count can be refreshed.
   */
  addFieldButton(fieldname: string, button: FieldButton) {
    const key = button.key || "";
    const list = [...(this.fieldButtons[fieldname] || [])];
    const i = list.findIndex((b) => (b.key || "") === key);
    if (i >= 0) list[i] = { ...button };
    else list.push({ ...button });
    this.fieldButtons[fieldname] = list;
    return this;
  }
  /** Removes one button by `key`, or every button on the field when no key is given. */
  removeFieldButton(fieldname: string, key?: string) {
    if (key === undefined) { delete this.fieldButtons[fieldname]; return; }
    const list = (this.fieldButtons[fieldname] || []).filter((b) => (b.key || "") !== key);
    if (list.length) this.fieldButtons[fieldname] = list;
    else delete this.fieldButtons[fieldname];
  }
  clearFieldButtons() { this.fieldButtons = {}; }

  /**
   * Adds an action on the rows ticked in a gridSelect grid. Adding twice for the
   * same field and `key` (the label when there is none) replaces the action.
   */
  addGridAction(fieldname: string, action: GridAction) {
    const key = action.key ?? action.label;
    const list = [...(this.gridActions[fieldname] || [])];
    const i = list.findIndex((a) => (a.key ?? a.label) === key);
    if (i >= 0) list[i] = { ...action };
    else list.push({ ...action });
    this.gridActions[fieldname] = list;
    return this;
  }
  /** Removes one action by `key` (or label), or every action on the field when none is given. */
  removeGridAction(fieldname: string, key?: string) {
    if (key === undefined) { delete this.gridActions[fieldname]; return; }
    const list = (this.gridActions[fieldname] || []).filter((a) => (a.key ?? a.label) !== key);
    if (list.length) this.gridActions[fieldname] = list;
    else delete this.gridActions[fieldname];
  }
  /** A grid lends its selection while it is on screen; the function returned takes it back. */
  registerGridSelection(fieldname: string, selection: GridSelection) {
    this.gridSelections.set(fieldname, selection);
    return () => { if (this.gridSelections.get(fieldname) === selection) this.gridSelections.delete(fieldname); };
  }
  /** The rows ticked in a field's grid that are still on screen, in screen order; none when the grid is not shown. */
  getSelectedRows(fieldname: string): any[] {
    return [...(this.gridSelections.get(fieldname)?.rows() ?? [])];
  }
  clearSelection(fieldname: string) { this.gridSelections.get(fieldname)?.clear(); }
  setPrimaryAction(label: string, action: () => any) { this.primaryAction = { label, action }; }
  setInnerGroupAsPrimary(group: string) { this.buttons = this.buttons.map((b) => (b.group === group ? { ...b, primary: true } : b)); }
  addIndicator(label: string, color = "blue") { this.indicators.push({ label, color }); }
  setDfProperty(fieldname: string, prop: string, value: any) { this.dfProps[fieldname] = { ...(this.dfProps[fieldname] || {}), [prop]: value }; }
  /** Overrides a property of one child field of a Table, for its grid, its row dialog and its export. */
  setGridDfProperty(table: string, fieldname: string, prop: string, value: any) {
    const of = this.gridDfProps[table] || {};
    this.gridDfProps[table] = { ...of, [fieldname]: { ...(of[fieldname] || {}), [prop]: value } };
  }
  /** Puts a notice at the top of the form, with the actions it offers; null takes it away. A refresh clears it. */
  setBanner(message: string | null, opts: Omit<FormBanner, "message"> = {}) {
    this.banner = message ? { ...opts, message } : null;
  }
  setQuery(fieldname: string, fn: () => LinkQuery) { this.queries.set(fieldname, fn); }
  /** Re-runs a Report field's report (it also re-runs by itself after a save or a reload). */
  refreshField(fieldname: string) { this.fieldRefresh[fieldname] = (this.fieldRefresh[fieldname] || 0) + 1; }
  toggleDisplay(fieldname: string, show: boolean) { this.setDfProperty(fieldname, "hidden", !show); }
  toggleReqd(fieldname: string, reqd: boolean) { this.setDfProperty(fieldname, "reqd", reqd); }
  toggleEnable(fieldname: string, enable: boolean) { this.setDfProperty(fieldname, "readOnly", !enable); }

  // ------------------------------------------------------------- lifecycle
  async runSetup() {
    if (this.setupDone) return;
    this.setupDone = true;
    for (const h of this.handlers) { try { await h.setup?.(this); } catch (e) { showError(e); } }
    for (const h of this.handlers) { try { await h.onload?.(this); } catch (e) { showError(e); } }
  }
  async runRefresh() {
    this.clearButtons();
    this.primaryAction = null;
    this.refreshing++;
    try {
      for (const h of this.handlers) { try { await h.refresh?.(this); } catch (e) { showError(e); } }
    } finally { this.refreshing--; }
  }
  /** A call that reloads runs refresh again, so one made by refresh may never end (#192). */
  private warnCallInRefresh(method: string) {
    if (!this.refreshing || this.warnedCalls.has(method)) return;
    this.warnedCalls.add(method);
    console.warn(`ddcore: frm.call("${method}") on ${this.doctype} was made during refresh and reloads the form, which runs refresh again: this can loop forever. Pass { reload: false } as the third argument.`);
  }

  /** refresh runs again on a restored draft, which a markClean made there would take for saved (#194). */
  private warnMarkCleanInRefresh() {
    if (this.warnedCalls.has("markClean")) return;
    this.warnedCalls.add("markClean");
    console.warn(`ddcore: frm.markClean({ draftKey }) on ${this.doctype} was called during refresh, which runs again after a draft is restored: the draft would count as saved and be dropped. Call it from onload and after saving.`);
  }

  /** Client-side mandatory check before hitting the server. */
  validateMandatory(): boolean {
    this.fieldErrors = {};
    const missing: string[] = [];
    for (const f of this.meta.doctype.fields) {
      if (!f.fieldname || isLayout(f) || !this.isFieldVisible(f)) continue;
      const fx = this.field(f.fieldname)!;
      if (this.isFieldMandatory(fx)) {
        const v = this.doc[f.fieldname];
        if (v === null || v === undefined || v === "" || (Array.isArray(v) && !v.length)) {
          missing.push(fx.label || f.fieldname);
          this.fieldErrors[f.fieldname] = __("Required");
        }
      }
    }
    const emailErrors = validateEmailFields(this.meta.doctype.fields, this.doc, this.doctype);
    Object.assign(this.fieldErrors, emailErrors);
    if (missing.length) {
      toast(__("Fill in the required fields: {0}", [missing.join(", ")]), { title: __("Required fields"), indicator: "red" });
      return false;
    }
    if (Object.keys(emailErrors).length) {
      toast(__("Fix the invalid email fields."), { title: __("Invalid email"), indicator: "red" });
      return false;
    }
    return true;
  }

  async save(action: "save" | "submit" | "cancel" = "save"): Promise<boolean> {
    if (this.isTool) return false;
    if (this.saving || (this.isSingle && (this.readOnly || action !== "save"))) return false;
    if (this.workflow && (action === "submit" || action === "cancel")) return false;
    if (this.readOnly && action === "save") return false;
    if (action !== "cancel" && !this.validateMandatory()) return false;
    for (const h of this.handlers) {
      try { if ((await h.validate?.(this)) === false) return false; await h.beforeSave?.(this); } catch (e) { showError(e); return false; }
    }
    this.saving = true;
    ui.busy++;
    try {
      let saved: any;
      const dt = this.doctype;
      if (this.isSingle) {
        saved = await api.update(dt, "singleton", this.doc);
      } else if (this.isNew) {
        if (action === "submit") this.doc.docstatus = 1;
        saved = await api.insert(dt, this.doc);
      } else if (action === "save") {
        saved = await api.update(dt, this.doc.id, this.doc);
      } else {
        saved = await api.docMethod(dt, this.doc.id, action, { doc: this.doc });
      }
      const wasNew = this.isNew;
      this.load(saved);
      for (const h of this.handlers) { try { await h.afterSave?.(this); } catch (e) { showError(e); } }
      toast(action === "submit" ? __("Submitted") : action === "cancel" ? __("Cancelled") : __("Saved"), { indicator: "green", timeout: 2000 });
      if (wasNew && !this.isSingle) goto(`${recordBase(this)}/${encodeURIComponent(saved.id)}`, { replaceState: true });
      else await this.runRefresh();
      return true;
    } catch (e: any) {
      showError(e);
      if (action === "submit" && this.isNew) this.doc.docstatus = 0;
      return false;
    } finally {
      this.saving = false;
      ui.busy--;
    }
  }
  submit() {
    if (this.workflow) return Promise.resolve(false);
    return this.save("submit");
  }
  cancel() {
    if (this.workflow) return Promise.resolve(false);
    return this.save("cancel");
  }

  /** whether the action's transition asks for a comment, which the action button then prompts for (#151) */
  workflowActionNeedsComment(action: string): boolean {
    return !!this.workflow?.actions?.find((a: any) => a.action === action)?.requireComment;
  }

  async applyWorkflowAction(action: string, comment?: string): Promise<boolean> {
    // applying reloads the document: unsaved edits would be dropped silently
    if (this.saving || this.isDirty) return false;
    this.saving = true;
    ui.busy++;
    try {
      const body: Record<string, string> = { doctype: this.doctype, id: this.doc.id, action };
      if (comment !== undefined) body.comment = comment;
      const res = await api.post("/api/workflow/apply", body);
      this.load(res);
      for (const h of this.handlers) {
        try { await h.afterSave?.(this); } catch (e) { showError(e); }
      }
      toast(__("Action '{0}' applied", [__(action)]), { indicator: "green", timeout: 2000 });
      await this.runRefresh();
      return true;
    } catch (e: any) {
      showError(e);
      return false;
    } finally {
      this.saving = false;
      ui.busy--;
    }
  }

  loadedAt = 0;
  load(doc: any) {
    if (doc?._linkTitles) registerTitles(doc._linkTitles);
    doc = this.takePerm(doc);
    this.doc = doc;
    this.original = JSON.stringify(doc);
    this.saved = doc ? JSON.parse(this.original) : {};
    this.fieldErrors = {};
    this.loadedAt = Date.now();
  }

  /**
   * Puts a recovered draft in place. The opposite of `load`: `original` is left
   * as it was, so the form stays dirty and the user still has to save.
   */
  applyDraft(doc: any) {
    if (doc?._linkTitles) registerTitles(doc._linkTitles);
    this.doc = doc;
    this.fieldErrors = {};
  }

  /**
   * A tool Single's script says that what is on screen is what the server has
   * (#194), after loading and after saving. From then on the form is dirty when
   * its doc differs. With `draftKey`, what the reader types is also kept as a
   * draft under that key; it stays until another is given, and null drops it.
   */
  markClean(opts: { draftKey?: string | null } = {}) {
    if (!this.isTool) throw new Error(`markClean: ${this.doctype} is not a tool Single`);
    if (opts.draftKey && this.refreshing) this.warnMarkCleanInRefresh();
    const previous = this.draftId;
    if (opts.draftKey !== undefined) this.draftId = opts.draftKey ? String(opts.draftKey) : null;
    this.original = JSON.stringify(this.doc);
    this.saved = JSON.parse(this.original);
    this.tracked = true;
    this.onMarkClean?.(previous);
    return this;
  }

  /** Throws the local edits away and goes back to the document as it was loaded. */
  async discardChanges() {
    this.load(JSON.parse(this.original));
    await this.runRefresh();
  }

  async reload() {
    if (this.isNew && !this.isSingle) return;
    // the server holds only a tool's defaults: its content is what the script marked clean
    if (this.tracked) return this.discardChanges();
    try {
      this.load(await api.getDoc(this.doctype, this.doc.id));
      await this.runRefresh();
    } catch (e) { showError(e); }
  }

  async delete() {
    await api.remove(this.doctype, this.doc.id);
    toast(__("Deleted"), { indicator: "green", timeout: 2000 });
    for (const h of this.handlers) { try { await h.afterDelete?.(this); } catch (e) { showError(e); } }
    goto(recordBase(this));
  }

  async amend() {
    const doc = await api.docMethod(this.doctype, this.doc.id, "amend");
    this.load(doc);
    goto(`${recordBase(this)}/new`, { state: { doc } });
  }

  /** Calls a controller method on this document; returns its result and, unless `reload` is false, reloads the doc. */
  async call(method: string, args: Record<string, any> = {}, opts: { freeze?: boolean; reload?: boolean } = {}): Promise<any> {
    if (this.isNew) { toast(__("Save the document first"), { indicator: "orange" }); return; }
    if (opts.reload !== false) this.warnCallInRefresh(method);
    ui.busy++;
    try {
      const res = await api.docMethod(this.doctype, this.doc.id, method, args);
      if (opts.reload !== false && res?.doc) { this.load(res.doc); await this.runRefresh(); }
      return res?.result;
    } catch (e) { showError(e); throw e; } finally { ui.busy--; }
  }
}

export async function createForm(doctype: string, id?: string, initial?: any, basePath = ""): Promise<FormController> {
  const meta = await getMeta(doctype);
  await loadFormScript(meta);
  let doc: any;
  if (meta.doctype.isSingle) {
    if (id === "new") await goto(`${currentWsPrefix()}/${seg(doctype)}`, { replaceState: true });
    doc = await api.getSingle(doctype);
  }
  else if (id && id !== "new") doc = await api.getDoc(doctype, id);
  else doc = { ...newDoc(meta), ...(initial || {}) };
  const frm = new FormController(meta, doc);
  frm.basePath = basePath;
  await frm.runSetup();
  await frm.runRefresh();
  return frm;
}
