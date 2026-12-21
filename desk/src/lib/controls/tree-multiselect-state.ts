// The Tree MultiSelect dialog field (#198): the nodes of a tree DocType with a checkbox each, built
// from flat rows. Pure functions, so the control only fetches and draws.

/** One document of the tree, as the list returns it. */
export interface TreeRow { id: string; title: string; parent: string; isGroup: boolean }

export interface TreeModel {
  /** The nodes shown: those the filters matched, and the ancestors that lead to them. */
  nodes: Map<string, TreeRow>;
  /** Each node's shown children, in order; "" holds the roots. */
  children: Map<string, string[]>;
  /** The node above each shown node, "" for a root. */
  parentOf: Map<string, string>;
  /** The shown nodes that take a tick: matched by the filters and by `selectable`. */
  selectable: Set<string>;
  /** Every shown node, parents before their children, in display order. */
  order: string[];
  /** A node's position in `order`, which is the order of the value. */
  rank: Map<string, number>;
}

export type CheckState = "checked" | "unchecked" | "indeterminate";

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: "base" });

/**
 * Builds the tree from every node the reader may read (`rows`). `matched` are the ids the query's filters
 * matched, null for all of them; `selectable` the ids its `selectable` filters matched, null for all. A node
 * shows when it matched or leads to one that did, and takes a tick only when it matched both. A node whose
 * parent is not among the rows (one the reader may not read) is a root, as in the tree view.
 */
export function buildTree(rows: TreeRow[], matched: Set<string> | null = null, selectable: Set<string> | null = null): TreeModel {
  const all = new Map(rows.map((r) => [r.id, r]));
  const shown = new Set<string>();
  for (const r of rows) {
    if (matched && !matched.has(r.id)) continue;
    // up to the first node already shown; a cycle written outside the engine ends the walk
    for (let id: string | undefined = r.id; id && all.has(id) && !shown.has(id); id = all.get(id)!.parent) shown.add(id);
  }
  const nodes = new Map<string, TreeRow>();
  const parentOf = new Map<string, string>();
  const children = new Map<string, string[]>([["", []]]);
  for (const r of rows) {
    if (!shown.has(r.id)) continue;
    nodes.set(r.id, r);
    const parent = r.parent && shown.has(r.parent) && r.parent !== r.id ? r.parent : "";
    parentOf.set(r.id, parent);
    if (!children.has(parent)) children.set(parent, []);
    children.get(parent)!.push(r.id);
  }
  // groups first, then by title, as a level of the tree view lists them
  for (const ids of children.values()) {
    ids.sort((a, b) => {
      const x = nodes.get(a)!, y = nodes.get(b)!;
      return Number(y.isGroup) - Number(x.isGroup) || collator.compare(x.title, y.title) || (a < b ? -1 : a > b ? 1 : 0);
    });
  }
  const order: string[] = [];
  const seen = new Set<string>();
  const walk = (parent: string) => {
    for (const id of children.get(parent) || []) {
      if (seen.has(id)) continue;
      seen.add(id);
      order.push(id);
      walk(id);
    }
  };
  walk("");
  const rank = new Map(order.map((id, i) => [id, i]));
  const ticks = new Set<string>();
  for (const id of order) if ((!matched || matched.has(id)) && (!selectable || selectable.has(id))) ticks.add(id);
  return { nodes, children, parentOf, selectable: ticks, order, rank };
}

/** The ancestors of a node, nearest first. */
export function ancestors(model: TreeModel, id: string): string[] {
  const out: string[] = [];
  const seen = new Set([id]);
  for (let p = model.parentOf.get(id); p && !seen.has(p); p = model.parentOf.get(p)) {
    seen.add(p);
    out.push(p);
  }
  return out;
}

/** Case- and accent-insensitive, as the tree view's search. */
export function fold(s: string): string {
  return s.normalize("NFD").replace(/[\u0300-\u036f]/g, "").toLowerCase();
}

export interface TreeSearch {
  /** The nodes the text matched. */
  matches: Set<string>;
  /** What the search leaves on screen: the matches, the ancestors leading to them and everything below them. */
  visible: Set<string>;
  /** The branches the search opens: the ancestors of the matches. */
  expanded: Set<string>;
}

/** The nodes whose title or id holds `text`; null with no text, which shows the whole tree. */
export function searchTree(model: TreeModel, text: string): TreeSearch | null {
  const want = fold(text.trim());
  if (!want) return null;
  const matches = new Set<string>();
  for (const id of model.order) {
    const n = model.nodes.get(id)!;
    if (fold(n.title).includes(want) || fold(id).includes(want)) matches.add(id);
  }
  const visible = new Set<string>();
  const expanded = new Set<string>();
  for (const id of matches) {
    for (const a of ancestors(model, id)) {
      visible.add(a);
      expanded.add(a);
    }
  }
  // below a match: a matched branch offers what it holds
  const walked = new Set<string>();
  const below = (id: string) => {
    if (walked.has(id)) return;
    walked.add(id);
    visible.add(id);
    for (const c of model.children.get(id) || []) below(c);
  };
  for (const id of matches) below(id);
  return { matches, visible, expanded };
}

export interface TreeLine { id: string; node: TreeRow; depth: number; expandable: boolean; expanded: boolean }

/** The lines on screen: the open branches of the visible nodes (every node with no search). */
export function visibleLines(model: TreeModel, expanded: Set<string>, visible: Set<string> | null = null): TreeLine[] {
  const out: TreeLine[] = [];
  const seen = new Set<string>();
  const walk = (parent: string, depth: number) => {
    for (const id of model.children.get(parent) || []) {
      if (seen.has(id) || (visible && !visible.has(id))) continue;
      seen.add(id);
      const expandable = (model.children.get(id) || []).some((c) => !visible || visible.has(c));
      const open = expandable && expanded.has(id);
      out.push({ id, node: model.nodes.get(id)!, depth, expandable, expanded: open });
      if (open) walk(id, depth + 1);
    }
  };
  walk("", 0);
  return out;
}

/** The selectable nodes in a branch, the node itself included, among the visible ones, in display order. */
export function selectableUnder(model: TreeModel, id: string, visible: Set<string> | null = null): string[] {
  const out: string[] = [];
  const seen = new Set<string>();
  const walk = (n: string) => {
    if (seen.has(n) || (visible && !visible.has(n))) return;
    seen.add(n);
    if (model.selectable.has(n)) out.push(n);
    for (const c of model.children.get(n) || []) walk(c);
  };
  walk(id);
  return out;
}

/**
 * Each visible node's checkbox: checked when every selectable node in its branch is ticked, unchecked when
 * none is, indeterminate in between. A branch with nothing selectable has no checkbox, so no entry.
 */
export function checkStates(model: TreeModel, ticked: Iterable<string>, visible: Set<string> | null = null): Map<string, CheckState> {
  const on = new Set(ticked);
  const counts = new Map<string, { total: number; on: number }>();
  // children come after their parent in `order`, so walking it backwards sums each branch from below
  for (let i = model.order.length - 1; i >= 0; i--) {
    const id = model.order[i];
    if (visible && !visible.has(id)) continue;
    const c = counts.get(id) || { total: 0, on: 0 };
    if (model.selectable.has(id)) {
      c.total++;
      if (on.has(id)) c.on++;
    }
    counts.set(id, c);
    const p = model.parentOf.get(id);
    if (p) {
      const pc = counts.get(p) || { total: 0, on: 0 };
      pc.total += c.total;
      pc.on += c.on;
      counts.set(p, pc);
    }
  }
  const out = new Map<string, CheckState>();
  for (const [id, c] of counts) {
    if (c.total) out.set(id, c.on === 0 ? "unchecked" : c.on === c.total ? "checked" : "indeterminate");
  }
  return out;
}

/** The value in display order; an id not in the tree keeps its place after the others. */
export function orderValue(model: TreeModel, ids: Iterable<string>): string[] {
  const list = [...new Set(ids)];
  const known = list.filter((id) => model.rank.has(id)).sort((a, b) => model.rank.get(a)! - model.rank.get(b)!);
  return [...known, ...list.filter((id) => !model.rank.has(id))];
}

/**
 * Ticks or unticks a node's branch: every selectable node in it that is visible. A branch fully ticked is
 * unticked; otherwise the rest of it is ticked. Ticked nodes the search hides stay as they are.
 */
export function toggleBranch(model: TreeModel, id: string, value: string[], visible: Set<string> | null = null): string[] {
  const branch = selectableUnder(model, id, visible);
  if (!branch.length) return value;
  const on = new Set(value);
  const all = branch.every((b) => on.has(b));
  for (const b of branch) {
    if (all) on.delete(b);
    else on.add(b);
  }
  return orderValue(model, on);
}

/** The value without what the tree no longer offers (the query changed), in display order. */
export function pruneValue(model: TreeModel, value: string[]): string[] {
  return orderValue(model, value.filter((id) => model.selectable.has(id)));
}

/** The branches to open at first: those leading to a ticked node, and a lone root. */
export function initialExpanded(model: TreeModel, value: string[]): Set<string> {
  const out = new Set<string>();
  for (const id of value) if (model.nodes.has(id)) for (const a of ancestors(model, id)) out.add(a);
  const roots = model.children.get("") || [];
  if (roots.length === 1) out.add(roots[0]);
  return out;
}

/** A dialog's value as a list of ids: a single id or nothing becomes one. */
export function asIds(value: unknown): string[] {
  if (Array.isArray(value)) return value.filter((v) => v !== null && v !== undefined && v !== "").map(String);
  return value === null || value === undefined || value === "" ? [] : [String(value)];
}

/** Whether a query's filters, as a list or an object, narrow anything. */
export function hasFilters(filters: unknown): boolean {
  if (!filters) return false;
  return Array.isArray(filters) ? filters.length > 0 : typeof filters === "object" && Object.keys(filters as object).length > 0;
}
