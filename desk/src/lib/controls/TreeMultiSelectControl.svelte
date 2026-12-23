<script lang="ts">
  // Tree MultiSelect, a dialog field (#198): the nodes of a tree DocType with a checkbox each. The value is
  // the list of ticked ids. setQuery's `filters` choose the nodes shown (with the ancestors leading to
  // them) and `selectable` which of those take a tick; it re-runs as the dialog's other values change.
  import { untrack } from "svelte";
  import type { LinkQuery } from "@ddcore/desk-sdk";
  import { api } from "$lib/api";
  import { __ } from "$lib/boot.svelte";
  import { coalesce } from "$lib/coalesce";
  import type { Field } from "$lib/meta";
  import { getMeta } from "$lib/meta";
  import { showError } from "$lib/ui.svelte";
  import Icon from "$lib/components/Icon.svelte";
  import {
    asIds, buildTree, checkStates, hasFilters, initialExpanded, orderValue, pruneValue, searchTree, toggleBranch, visibleLines,
    type CheckState, type TreeModel, type TreeRow,
  } from "./tree-multiselect-state";

  let { field, value, onchange, doc = {}, readOnly = false, query = undefined, error = "", id = "" }: {
    field: Field; value: any; onchange: (v: any) => void; doc?: any; readOnly?: boolean;
    query?: () => LinkQuery | Promise<LinkQuery>; error?: string; id?: string;
  } = $props();

  /** The most nodes read: a picker over hundreds to a few thousand, not a whole ledger. */
  const MAX_NODES = 5000;

  let model = $state<TreeModel | null>(null);
  let loading = $state(true);
  let capped = $state(false);
  let text = $state("");
  let expanded = $state(new Set<string>());
  // a search opens its own branches; the ones opened before it are back once it is cleared
  let searchOpen = $state(new Set<string>());

  const ticked = $derived(asIds(value));
  const search = $derived(model ? searchTree(model, text) : null);
  const open = $derived(search ? searchOpen : expanded);
  const lines = $derived(model ? visibleLines(model, open, search?.visible ?? null) : []);
  const states = $derived(model ? checkStates(model, ticked, search?.visible ?? null) : new Map<string, CheckState>());

  // every node the reader may read, per DocType: a change of the query only reads ids again
  let rows: TreeRow[] = [];
  let rowsOf = "";
  let queryKey: string | null = null;

  async function ids(target: string, filters: unknown): Promise<Set<string> | null> {
    if (!hasFilters(filters)) return null;
    const found: any[] = await api.list(target, { filters, fields: ["id"], limit: MAX_NODES });
    return new Set(found.map((r) => String(r.id)));
  }

  async function load() {
    const target = field.options;
    if (!target) return;
    try {
      if (rowsOf !== target) {
        const meta = (await getMeta(target)).doctype;
        const parent = meta.parentField || "";
        const title = meta.titleField || "";
        const fields = [...new Set(["id", parent, title, meta.isTree ? "is_group" : ""].filter(Boolean))];
        const found: any[] = await api.list(target, { fields, limit: MAX_NODES + 1 });
        capped = found.length > MAX_NODES;
        rows = found.slice(0, MAX_NODES).map((r) => ({
          id: String(r.id), title: String((title && r[title]) || r.id), parent: parent && r[parent] ? String(r[parent]) : "", isGroup: !!r.is_group,
        }));
        rowsOf = target;
        queryKey = null;
      }
      const q = (await query?.()) ?? {};
      const key = JSON.stringify([q.filters ?? null, q.selectable ?? null]);
      if (key === queryKey) return;
      const [matched, selectable] = await Promise.all([ids(target, q.filters), ids(target, q.selectable)]);
      const first = !model;
      const next = buildTree(rows, matched, selectable);
      model = next;
      queryKey = key;
      const current = asIds(untrack(() => value));
      if (first) expanded = initialExpanded(next, current);
      // the value holds only what the field offers: a query that changed takes back what it no longer offers
      const kept = pruneValue(next, current);
      if (kept.join("\u0000") !== current.join("\u0000")) onchange(kept);
    } catch (e) {
      showError(e);
    } finally {
      loading = false;
    }
  }

  const requestLoad = coalesce(load);
  let timer: ReturnType<typeof setTimeout> | undefined;

  // the other values of the dialog: the query may read any of them
  const othersKey = $derived(JSON.stringify(Object.entries(doc ?? {}).filter(([k]) => k !== field.fieldname)));
  let started = false;
  $effect(() => {
    othersKey;
    field.options;
    untrack(() => {
      // the first load at once; a change of another field once its typing settles
      clearTimeout(timer);
      if (!started) {
        started = true;
        requestLoad();
      } else timer = setTimeout(requestLoad, 250);
    });
    return () => clearTimeout(timer);
  });

  function onSearch(e: Event) {
    text = (e.target as HTMLInputElement).value;
    searchOpen = new Set(model ? searchTree(model, text)?.expanded ?? [] : []);
  }

  function toggleOpen(nodeId: string) {
    const next = new Set(open);
    if (next.has(nodeId)) next.delete(nodeId);
    else next.add(nodeId);
    if (search) searchOpen = next;
    else expanded = next;
  }

  function tick(nodeId: string) {
    if (readOnly || !model) return;
    onchange(toggleBranch(model, nodeId, orderValue(model, ticked), search?.visible ?? null));
  }

  /** `indeterminate` is a property, not an attribute. */
  function mixed(el: HTMLInputElement, on: boolean) {
    el.indeterminate = on;
    return { update(v: boolean) { el.indeterminate = v; } };
  }
</script>

<div class="input tms" class:error={!!error} class:readonly={readOnly} data-fieldtype="Tree MultiSelect">
  <div class="bar">
    <input {id} type="search" class="search" placeholder={__("Search…")} aria-label={field.label || __("Search…")} value={text} oninput={onSearch} autocomplete="off" />
    {#if ticked.length}
      <span class="muted small count">{__("{0} selected", [ticked.length])}</span>
      {#if !readOnly}<button type="button" class="btn sm" onclick={() => onchange([])}>{__("Clear")}</button>{/if}
    {/if}
  </div>
  {#if loading && !model}
    <p class="muted small empty">{__("Loading…")}</p>
  {:else if lines.length === 0}
    <p class="muted small empty">{search ? __("No results") : __("No records")}</p>
  {:else}
    <ul class="nodes" role="tree" aria-multiselectable="true" aria-label={field.label || field.fieldname}>
      {#each lines as line (line.id)}
        {@const state = states.get(line.id)}
        <li role="treeitem" aria-selected={state === "checked"} aria-expanded={line.expandable ? line.expanded : undefined}
          style={`--depth:${line.depth}`} class="node">
          {#if line.expandable}
            <button type="button" class="toggle" onclick={() => toggleOpen(line.id)} aria-label={line.expanded ? __("Collapse") : __("Expand")}>
              <Icon name={line.expanded ? "chevron-down" : "chevron-right"} size={14} />
            </button>
          {:else}
            <span class="toggle" aria-hidden="true"></span>
          {/if}
          {#if state}
            <label class="pick" class:match={search?.matches.has(line.id)}>
              <input type="checkbox" checked={state === "checked"} use:mixed={state === "indeterminate"} disabled={readOnly}
                onchange={(e) => { tick(line.id); (e.target as HTMLInputElement).checked = states.get(line.id) === "checked"; }} />
              <span>{line.node.title}</span>
            </label>
          {:else}
            <!-- nothing to tick here: a branch only leads to what can be, a leaf is only shown -->
            <span class="box-gap" aria-hidden="true"></span>
            {#if line.expandable}
              <button type="button" class="pick header" class:match={search?.matches.has(line.id)} onclick={() => toggleOpen(line.id)}>{line.node.title}</button>
            {:else}
              <span class="pick header muted" class:match={search?.matches.has(line.id)}>{line.node.title}</span>
            {/if}
          {/if}
        </li>
      {/each}
    </ul>
  {/if}
  {#if capped}<p class="muted small empty">{__("Showing the first {0} nodes only", [MAX_NODES])}</p>{/if}
</div>

<style>
  .tms { display: flex; flex-direction: column; height: auto; padding: 0; }
  .bar { display: flex; align-items: center; gap: 0.4rem; padding: 4px 6px; border-bottom: 1px solid var(--border); }
  .search { flex: 1 1 auto; min-width: 0; border: 0; outline: none; background: transparent; font: inherit; padding: 2px; color: inherit; }
  .count { white-space: nowrap; }
  .nodes { list-style: none; margin: 0; padding: 4px 0; max-height: 320px; overflow-y: auto; }
  .node { display: flex; align-items: center; gap: 0.25rem; padding: 2px 6px; padding-left: calc(6px + var(--depth) * 1.25rem); }
  .node:hover { background: var(--hover); }
  .toggle { display: inline-flex; align-items: center; justify-content: center; width: 1.25rem; height: 1.25rem; flex: none;
    border: 0; background: transparent; padding: 0; color: var(--muted, inherit); cursor: pointer; }
  span.toggle { cursor: default; }
  /* a label inside a .field is styled as the field's own; these are its options */
  .pick { display: inline-flex; align-items: center; gap: 0.4rem; min-width: 0; margin: 0; font-size: calc(var(--font-size) - 1px); color: var(--text); cursor: pointer; }
  .pick input { margin: 0; }
  .pick span, .header { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .box-gap { width: 13px; flex: none; }
  .header { border: 0; background: transparent; padding: 0; font-family: inherit; text-align: left; }
  span.header { cursor: default; }
  .match span, .header.match { background: color-mix(in srgb, var(--yellow) 28%, transparent); border-radius: 3px; padding: 0 0.2rem; }
  .readonly .pick { cursor: default; }
  .empty { padding: 0.5rem 0.75rem; margin: 0; }
</style>
