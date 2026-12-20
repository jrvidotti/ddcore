import type { FieldDef, FieldWidth, GridFilter } from "@ddcore/sdk";
import { __, boot } from "./boot.svelte";
import { monthStart, today } from "./datetime";
import { applyDocTypeSelectors } from "./doctype-selector";
// DocType meta as served by /api/meta, cached per session (invalidated on reload events).
import { api } from "./api";

export type { FieldWidth, GridFilter };

export interface Field {
  fieldname?: string; fieldtype: string; label?: string; options?: any; reqd?: boolean; unique?: boolean; default?: any;
  readOnly?: boolean; hidden?: boolean; fetchFrom?: string;
  /** A Link: the field of its target shown as the title, in place of the target's titleField. */
  linkTitleField?: string;
  /** A Link, set by a script: `false` leaves out the "+" that creates the target, where the app has its own way to. */
  quickCreate?: boolean; dependsOn?: string; readOnlyDependsOn?: string; mandatoryDependsOn?: string;
  allowOnSubmit?: boolean; setOnlyOnce?: boolean;
  /** Duplicate leaves the value behind (as it does a unique field and a readOnly one without fetchFrom). */
  noCopy?: boolean;
  inListView?: boolean; inStandardFilter?: boolean; length?: number; precision?: number; description?: string;
  /** Where the description is drawn: under the input (default) or behind an info icon after the label (#176). */
  descriptionPlacement?: "below" | "tooltip";
  /** A dialog's File field only: the size cap, in bytes. */
  maxBytes?: number;
  columns?: number; width?: FieldWidth; gridEditMode?: "inline" | "dialog"; collapsible?: boolean; bold?: boolean;
  showFileName?: boolean;
  /** Date: the field of the same document whose value is the earliest day this one takes (desk only). */
  minDateField?: string;
  /** Small Text, Text, Markdown Editor, Code: text area height outside a grid. */
  rows?: number;
  /** Label off the form (kept for screen readers, exports, dialogs, errors). */
  hideLabel?: boolean;
  /** Table or Report grid: default display order, header sorting, CSV/XLSX export, row checkboxes. */
  gridSort?: GridSort; gridSortable?: boolean; gridExport?: boolean; gridSelect?: boolean; gridFilters?: GridFilter[];
  /** Table or Report grid: the columns its search box looks in (hidden ones included). */
  gridSearch?: string[];
  /** Table grid: `false` hides the `#` (idx) column. */
  gridIndex?: boolean;
  /** Table grid: `"fit"` sizes the columns to their values instead of by `columns`. */
  gridLayout?: "fit";
  /** A child field's column in a "fit" grid: its maximum width, in px. */
  gridMaxWidth?: number;
  /** A child field: another field of the child whose value the grid draws under this one's, smaller and muted. */
  gridSubField?: string;
  /** Report field: report filter -> parent fieldname (or `id`). */
  reportFilters?: Record<string, string>;
  /** No column; set by the controller's onLoad, always read-only. */
  computed?: boolean;
  /** Field permission level; see `applyFieldLevels`. */
  permlevel?: number;
  /** Display text for a Select, aligned with `options`; filled by the server. */
  optionLabels?: string[];
  /** A Select's (or DocType picker's) empty choice, already translated; blank by default. */
  emptyLabel?: string;
  /** Indicator colour per canonical (English) Select value. */
  optionColors?: Record<string, string>;
  /** Icon per canonical Select value, drawn in its indicator. */
  optionIcons?: Record<string, string>;
  /** A table cell draws the indicator as its icon alone, the label as tooltip. */
  optionIconOnly?: boolean;
}

export type GridSort = NonNullable<FieldDef["gridSort"]>;

export interface DocTypeMeta {
  name: string; app: string; label: string; idLabel?: string; module?: string; idGeneration: any; submittable?: boolean; isChild?: boolean; isSingle?: boolean; trackChanges?: boolean;
  /** Hierarchical DocType (DAT-07); `parentField` holds the parent Link's fieldname. */
  isTree?: boolean; parentField?: string;
  /** Virtual DocType (DAT-07): no table, rows are its sources' documents, ids are "<Source>:<id>". */
  virtual?: { sources: { doctype: string; fields: Record<string, string> }[] };
  allowRename?: boolean; titleField?: string; translateId?: boolean; imageField?: string; sortField?: string; sortOrder?: string; searchFields?: string[]; linkSubtitle?: string[]; linkOrderBy?: string; fields: Field[];
  permissions?: any[]; icon?: string; methods?: string[];
  /** Shown under the list's title; translated by the server. */
  description?: string;
  /** false: only server code creates it, and `permissions.create` is false for everyone. */
  allowCreate?: boolean;
  /** A Single used as a tool form: editable by its readers, never saved (see FormController.isTool). */
  tool?: boolean;
  /** Compound business keys; enforced on the server, shown here only for reference. */
  uniqueKeys?: { name: string; fields: string[] }[];
  /** On a site with tenancy: one set of rows for every tenant, written only from the platform space. */
  shared?: boolean;
  /** On a site with tenancy: each tenant has its own rows. */
  tenantOwned?: boolean;
  /** As declared: "tenant" keeps it out of the platform space, "any" overrides the app's default. */
  space?: "tenant" | "any";
  /** On a site with tenancy: the platform space neither reads nor writes it. */
  tenantOnly?: boolean;
  /** On a shared DocType, "server": inside a tenant only server code reaches it. */
  tenantAccess?: "server";
  /** apps shipping a form script for this DocType: the owner, then each extension */
  formApps?: string[];
}

export interface Meta {
  doctype: DocTypeMeta;
  children: Record<string, DocTypeMeta>;
  permissions: Record<string, boolean>;
  /** Field permission levels this user reads and writes, for the DocType and its children. */
  fieldLevels?: FieldLevels;
  series: string[] | null;
  linkTitles: Record<string, string>;
}

export interface FieldLevels { read: number[]; write: number[] }

/**
 * Shapes the meta to the user's field permission levels (SEC-02): a field they
 * cannot read is removed — the server never sends its value, and a form, grid,
 * list column or filter built on it would only show a blank or earn a 403 —
 * and a field they cannot write is read-only. The server enforces both; this
 * only keeps the screen honest. Child tables follow the parent's levels.
 */
export function applyFieldLevels(m: Meta): Meta {
  const levels = m.fieldLevels;
  if (!levels) return m;
  const read = new Set(levels.read), write = new Set(levels.write);
  const shape = (d: DocTypeMeta): DocTypeMeta => ({
    ...d,
    fields: d.fields
      .filter((f) => read.has(f.permlevel || 0))
      .map((f) => (write.has(f.permlevel || 0) ? f : { ...f, readOnly: true })),
  });
  const children: Record<string, DocTypeMeta> = {};
  for (const [name, child] of Object.entries(m.children || {})) children[name] = shape(child);
  return { ...m, doctype: shape(m.doctype), children };
}

/** A computed field has no column, so nothing typed into it would be saved: it is read-only everywhere. */
export function readOnlyComputed(m: Meta): Meta {
  const shape = (d: DocTypeMeta): DocTypeMeta =>
    d.fields.some((f) => f.computed) ? { ...d, fields: d.fields.map((f) => (f.computed ? { ...f, readOnly: true } : f)) } : d;
  const children: Record<string, DocTypeMeta> = {};
  for (const [name, child] of Object.entries(m.children || {})) children[name] = shape(child);
  return { ...m, doctype: shape(m.doctype), children };
}

const cache = new Map<string, Promise<Meta>>();

export function getMeta(doctype: string): Promise<Meta> {
  let p = cache.get(doctype);
  if (!p) {
    p = api
      .meta(doctype)
      .then((raw) => {
        const m = applyDocTypeSelectors(readOnlyComputed(applyFieldLevels(raw)), boot.data?.doctypes);
        if (m.doctype.idGeneration?.prompt && !m.doctype.fields.some((f: Field) => f.fieldname === "id")) {
          const idField: Field = {
            fieldname: "id",
            fieldtype: "Data",
            label: m.doctype.idLabel || m.doctype.label || __("ID"),
            reqd: true,
          };
          m.doctype.fields = [idField, ...m.doctype.fields];
        }
        return m;
      })
      .catch((e) => {
        cache.delete(doctype);
        throw e;
      });
    cache.set(doctype, p);
  }
  return p;
}

export function clearMetaCache() { cache.clear(); }

/** A fieldtype stored as child rows: a Table, or a Table MultiSelect edited as a list of links. */
export const isTableType = (fieldtype: string | undefined) => fieldtype === "Table" || fieldtype === "Table MultiSelect";

export const isLayout = (f: Field) => ["Section Break", "Tab Break", "HTML", "Report"].includes(f.fieldtype);
export const selectOptions = (f: Field): string[] => (Array.isArray(f.options) ? f.options.map(String) : typeof f.options === "string" ? f.options.split("\n") : []);

/**
 * Display text for a Select, positionally aligned with selectOptions.
 *
 * The server fills `optionLabels` when the catalogue had something to say; the
 * fallback is the value itself, which is a key too. The value is never
 * touched: it is canonical English, and it is what the database holds.
 */
export const selectLabels = (f: Field): string[] => {
  const opts = selectOptions(f);
  const labels = f.optionLabels;
  return opts.map((o, i) => labels?.[i] || __(o));
};

/**
 * A field's default, mirroring `defaultValue` in internal/engine/doc.go: Today,
 * today and now are the site's today (the current instant for a Datetime), and
 * __user is the signed-in user. "This Month" is the desk's own; a Month field
 * takes the first of the month for any of them.
 */
function defaultValue(f: Field): any {
  switch (f.default) {
    case "Today":
    case "today":
    case "now":
      if (f.fieldtype === "Datetime") return new Date().toISOString();
      return f.fieldtype === "Month" ? monthStart() : today();
    case "This Month":
      return monthStart();
    case "__user":
      return boot.data?.user ?? null;
    default:
      return f.default;
  }
}

/** Default value for a new doc, mirroring the server. */
export function newDoc(meta: Meta): any {
  const d: any = { doctype: meta.doctype.name, docstatus: 0, __islocal: true };
  for (const f of meta.doctype.fields) {
    if (!f.fieldname || isLayout(f)) continue;
    if (isTableType(f.fieldtype)) d[f.fieldname] = [];
    else if (f.default !== undefined && f.default !== null) d[f.fieldname] = defaultValue(f);
    else if (f.fieldtype === "Check") d[f.fieldname] = false;
    else d[f.fieldname] = null;
  }
  return d;
}

export const DEFAULT_FIELD_WIDTH: Record<string, FieldWidth> = {
  Date: "sm",
  Month: "sm",
  Time: "sm",
  Int: "sm",
  Percent: "sm",
  Datetime: "md",
  Float: "md",
  Currency: "md",
  Rating: "sm",
  Duration: "md",
  Color: "sm",
  // types that only read well across the whole line
  Text: "full",
  "Small Text": "full",
  "Text Editor": "full",
  "Markdown Editor": "full",
  Code: "full",
  JSON: "full",
  Geolocation: "full",
  Table: "full",
  "Table MultiSelect": "lg",
  HTML: "full",
  Report: "full",
};

/**
 * The fieldtypes whose values are numbers, and are therefore read right
 * aligned in a list, a grid and a report. Duration and Rating are stored as
 * integers and belong here too.
 */
const NUMERIC_FIELDTYPES = new Set(["Int", "Float", "Currency", "Percent", "Duration", "Rating"]);

export const isNumericFieldtype = (fieldtype?: string): boolean => NUMERIC_FIELDTYPES.has(fieldtype ?? "");

/** How many quarters of a form line each width takes. See `form-layout.ts`. */
export const FIELD_WIDTH_SLOTS: Record<FieldWidth, number> = { sm: 1, md: 1, lg: 2, full: 4 };

/**
 * Resolves the visual width for a field's control inside a form.
 * Child table grids (`inGrid: true`) always resolve to "full" because `columns`
 * already sizes grid columns.
 */
export function resolveFieldWidth(field?: Field | null, inGrid = false): FieldWidth {
  if (!field || inGrid) return "full";
  if (field.width && (field.width === "sm" || field.width === "md" || field.width === "lg" || field.width === "full")) {
    return field.width;
  }
  return DEFAULT_FIELD_WIDTH[field.fieldtype] || "lg";
}

