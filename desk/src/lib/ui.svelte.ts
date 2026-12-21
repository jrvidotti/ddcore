// Global UI state: toasts and modal dialogs, driven from anywhere (controls,
// form scripts, API errors).
import type { DialogAction, DialogHandle as PublicDialogHandle, DialogSpec as PublicDialogSpec } from "@ddcore/desk-sdk";
import type { Field } from "./meta";
import { __ } from "./boot.svelte";

/** A toast's message is text; `html: true` renders it as markup (#170). */
export interface Toast { id: number; message: string; title?: string; indicator?: string; timeout?: number; html?: boolean }
export type { DialogAction };
/** The desk's dialogs also take the DocType's own (looser) fields. */
export type DialogSpec = Omit<PublicDialogSpec, "fields"> & { fields?: Field[] };
export interface DialogHandle extends PublicDialogHandle {
  id: number;
  spec: DialogSpec;
  html: Record<string, string>;
  /** set by setQuery; a Map stays out of the deep-reactive state, so it outlives a hide and show */
  queries: Map<string, (values: Record<string, any>) => import("@ddcore/desk-sdk").LinkQuery | Promise<import("@ddcore/desk-sdk").LinkQuery>>;
}

export const ui = $state<{ toasts: Toast[]; dialogs: DialogHandle[]; busy: number }>({ toasts: [], dialogs: [], busy: 0 });

let seq = 0;

export function toast(message: string, opts: { title?: string; indicator?: string; timeout?: number; html?: boolean } = {}) {
  const t: Toast = { id: ++seq, message, ...opts };
  ui.toasts.push(t);
  setTimeout(() => { const i = ui.toasts.findIndex((x) => x.id === t.id); if (i >= 0) ui.toasts.splice(i, 1); }, opts.timeout ?? 5000);
}

/** A readable heading per error type, so a toast never shows "PermissionError". */
const ERROR_TITLES: Record<string, string> = {
  ValidationError: "Please check the form",
  MandatoryError: "Required fields",
  PermissionError: "Not allowed",
  DoesNotExistError: "Not found",
  LinkExistsError: "Still in use",
  TimestampMismatchError: "Changed by someone else",
  DuplicateEntryError: "Already exists",
  AuthenticationError: "Sign in to continue",
  InternalError: "Something went wrong",
};

export function showError(e: any) {
  const title = e?.title || __(ERROR_TITLES[e?.type] || "Error");
  let body = String(e?.message || e);
  // Only for the errors the reader cannot act on. A validation message is
  // about what they typed; a 500 is about us, and the id is the one thing
  // they can carry into a support ticket that finds the server-side row.
  if (e?.requestId && e?.status >= 500) body += ` [${e.requestId}]`;
  toast(body, { title, indicator: "red", timeout: 9000 });
}

export function dialog(spec: DialogSpec): DialogHandle {
  // ui.dialogs is deep-reactive state, so values/html become reactive once pushed;
  // build the handle as a plain object and read it back from the proxy.
  const id = ++seq;
  const values: Record<string, any> = { ...(spec.values || {}) };
  for (const f of spec.fields || []) if (f.fieldname && values[f.fieldname] === undefined && f.default !== undefined) values[f.fieldname] = f.default;
  const h: DialogHandle = {
    id, spec, values, html: {}, queries: new Map(), busy: false,
    setValue(f, v) { const me = live(); me.values[f] = v; spec.onChange?.(f, me.values, me); },
    getValue(f) { return live().values[f]; },
    setHtml(f, html) { live().html[f] = html; },
    setDfProperty(fieldname, prop, value) {
      const field = live().spec.fields?.find((f) => f.fieldname === fieldname);
      if (field) (field as any)[prop] = value;
    },
    setQuery(fieldname, fn) { h.queries.set(fieldname, fn); },
    hide() { const i = ui.dialogs.findIndex((d) => d.id === id); if (i >= 0) ui.dialogs.splice(i, 1); },
    show() { if (!ui.dialogs.find((d) => d.id === id)) ui.dialogs.push(h); },
  };
  const live = () => ui.dialogs.find((d) => d.id === id) || h;
  return h;
}

export interface ConfirmOptions {
  /**
   * The answer loses something (deletes, discards, revokes). "Yes" turns into
   * a danger button and "No" becomes the primary one, so Enter keeps the data.
   */
  destructive?: boolean;
  /** The message is markup, not text. Escape every value in it with escapeHtml. */
  html?: boolean;
}

/**
 * Escapes text for markup: a message passed with `html: true`, or a dialog's
 * HTML field. A document's title or id is data someone typed, and must not
 * become markup. A message without `html: true` is text and needs none (#170).
 */
export function escapeHtml(s: unknown): string {
  return String(s ?? "").replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;").replace(/'/g, "&#39;");
}

export function confirm(message: string, title?: string, opts: ConfirmOptions = {}): Promise<boolean> {
  return new Promise((resolve) => {
    const base = { title: title ?? __("Confirm"), message, html: opts.html, size: "sm" as const };
    const h = opts.destructive
      ? dialog({
        ...base, hideSecondary: true,
        primaryLabel: __("No"), primaryAction: () => { resolve(false); h.hide(); },
        dangerLabel: __("Yes"), dangerShortcut: true, dangerAction: () => { resolve(true); h.hide(); },
      })
      : dialog({
        ...base, primaryLabel: __("Yes"), secondaryLabel: __("No"),
        primaryAction: () => { resolve(true); h.hide(); },
      });
    (h as any).onCancel = () => resolve(false);
    h.show();
  });
}

export function prompt(title: string, fields: Field[], primaryLabel = __("OK")): Promise<Record<string, any> | null> {
  return new Promise((resolve) => {
    const h = dialog({ title, fields, primaryLabel, primaryAction: (v) => { resolve(v); h.hide(); } });
    (h as any).onCancel = () => resolve(null);
    h.show();
  });
}
