<script lang="ts">
  import { seg } from "$lib/routes";
  // The table of a report's result: Link and status cells, a totals footer (the report's own
  // `totals` row, or a sum),
  // and optional sorting, row selection and CSV/XLSX export. Used by the
  // report page and by a form's Report field.
  import { __ } from "$lib/boot.svelte";
  import { formatValue, isIndicatorSelect } from "$lib/format";
  import SelectIndicator from "$lib/components/SelectIndicator.svelte";
  import ImageCell from "$lib/components/ImageCell.svelte";
  import { getLinkTitle } from "$lib/titles.svelte";
  import { isNumericFieldtype, type GridFilter } from "$lib/meta";
  import { downloadTable, exportCell, exportTable, type GridSortState } from "$lib/grid-rows";
  import { GridRowsState } from "$lib/grid-rows-state.svelte";
  import type { FieldButton, GridAction } from "$lib/form.svelte";
  import FieldButtons from "$lib/controls/FieldButtons.svelte";
  import GridActions from "$lib/controls/GridActions.svelte";
  import GridExport from "$lib/controls/GridExport.svelte";
  import GridFilters from "$lib/controls/GridFilters.svelte";
  import GridSearch from "$lib/controls/GridSearch.svelte";
  import { forwardCellClick, isRowClick } from "$lib/grid-click";
  import type { Snippet } from "svelte";

  let {
    columns, rows, wsPrefix, filename, sheetName,
    baseSort = null, sortable = false, selectable = false, exportable = false, filters = [], search = [], buttons = [], actions = [],
    clickable = new Set(), oncellclick, onrowclick, rowclickable, reportTotals = null, controls, minHeight = 0,
  }: {
    columns: any[]; rows: any[]; wsPrefix: string; filename: string; sheetName?: string;
    baseSort?: GridSortState | null; sortable?: boolean; selectable?: boolean; exportable?: boolean;
    filters?: GridFilter[];
    /** the columns the search box looks in; none, no box */
    search?: string[];
    /** a Report field's own actions (see frm.addFieldButton), shown in the toolbar */
    buttons?: FieldButton[];
    /** a Report field's actions on the selected rows (see frm.addGridAction) */
    actions?: GridAction[];
    /** the columns whose non-empty cells are buttons calling oncellclick (a Report field's grids.<field>.onCellClick) */
    clickable?: Set<string>;
    oncellclick?: (column: string, row: any) => void;
    /** a click on a row outside its links and cell buttons (a Report field's grids.<field>.onRowClick) */
    onrowclick?: (row: any) => void;
    /** which rows onrowclick takes (all of them when absent); the others neither look nor act clickable */
    rowclickable?: (row: any) => boolean;
    /** the report's own totals row (ReportResult.totals): the footer, in place of a sum of every numeric column */
    reportTotals?: Record<string, any> | null;
    /** controls drawn first in the toolbar (the report page's `placement: "table"` filters) */
    controls?: Snippet;
    /** the least height of the table's box, in pixels: the report page holds it while only the table's own filters change */
    minHeight?: number;
  } = $props();

  const num = (c: any) => isNumericFieldtype(c.fieldtype);
  // a column's `width` is its least one, and the table shares out the room left over. Without one
  // a number is as wide as its content; text keeps a floor, or a full table would stack its words.
  const minWidth = (c: any) => (c.width ? `${c.width}px` : num(c) ? undefined : "100px");
  // a row with `subtotal: true` closes the group of records before it: drawn like the footer,
  // its cells as plain text, kept after its group by a sort, and left out of the footer's sum
  const isSubtotal = (r: any) => r?.subtotal === true;
  const grid = new GridRowsState({ rows: () => rows, columns: () => columns, presets: () => filters, search: () => search, baseSort: () => baseSort, subtotal: isSubtotal });

  // the footer: the report's own totals row when it sends one, else the sum of every numeric
  // column (Percent is an average, not a sum). The report's row adds up all of its rows, so it
  // is left out while a grid filter or the search hides some of them.
  const totals = $derived.by((): Record<string, any> | null => {
    if (!grid.visibleRecords.length) return null;
    if (reportTotals && typeof reportTotals === "object") {
      if (grid.visibleRecords.length !== grid.records.length) return null;
      const out: Record<string, any> = {};
      for (const c of columns) if (reportTotals[c.fieldname] != null && reportTotals[c.fieldname] !== "") out[c.fieldname] = reportTotals[c.fieldname];
      // `totals: {}` is a report saying it has no totals row
      return Object.keys(out).length ? out : null;
    }
    const cols = columns.filter((c: any) => num(c) && c.fieldtype !== "Percent");
    if (!cols.length) return null;
    const out: Record<string, any> = {};
    for (const c of cols) out[c.fieldname] = grid.visibleRecords.reduce((a: number, r: any) => a + (Number(r[c.fieldname]) || 0), 0);
    return out;
  });

  /** The selected rows on screen, in screen order (a Report field's frm.getSelectedRows). */
  export function selectedRows() { return grid.chosenOnScreen; }
  export function clearSelection() { grid.clearSelection(); }
  function exportRows(format: "csv" | "xlsx") {
    const { header } = exportTable([], columns);
    // a subtotal's Link cell holds its label, not a document
    const cells = grid.forExport.map((r: any) => columns.map((c: any) => exportCell(r, c, isSubtotal(r) ? undefined : getLinkTitle)));
    // the totals are of every row on screen, so they only go along with all of them
    if (totals && !grid.chosen.length) cells.push(columns.map((c: any, i: number) => (totals[c.fieldname] !== undefined ? totals[c.fieldname] : i === 0 ? __("Total") : "")));
    downloadTable(format, filename, header, cells, sheetName);
  }
</script>

<!-- link: whether an image opens itself (not inside a cell's button) -->
{#snippet cell(c: any, r: any, link = true)}
  {#if c.fieldtype === "Attach Image" && !isSubtotal(r)}<ImageCell value={r[c.fieldname]} {link} />
  {:else if c.fieldtype === "Link" && isSubtotal(r)}{r[c.fieldname] ?? ""}
  {:else if c.fieldtype === "Link" && r[c.fieldname]}{getLinkTitle(c.options, r[c.fieldname], c.linkTitleField) || r[c.fieldname]}
  {:else if (c.fieldname === "status" || isIndicatorSelect(c)) && r[c.fieldname]}<SelectIndicator value={r[c.fieldname]} field={c} iconOnly={c.optionIconOnly} />
  {:else}<span style:color={c.fieldtype === "Currency" && r[c.fieldname] < 0 ? "var(--red)" : undefined}>{formatValue(r[c.fieldname], c)}</span>{/if}
{/snippet}

<div class="card" style="overflow:auto" style:min-height={minHeight > 0 ? `${minHeight}px` : undefined}>
  {#if controls || exportable || filters.length || search.length || buttons.length || (selectable && grid.chosen.length)}
    <div class="grid-toolbar">
      {@render controls?.()}
      {#if search.length}<GridSearch bind:value={grid.query} />{/if}
      {#if filters.length}<GridFilters {filters} active={grid.active} ontoggle={(i) => grid.toggleFilter(i)} />{/if}
      {#if selectable && grid.chosen.length}
        <span class="muted">{__("{0} selected", [grid.chosen.length])}</span>
        <GridActions {actions} rows={grid.chosenOnScreen} ondone={clearSelection} />
        <button class="btn sm" onclick={() => grid.toggleAll(false)}>{__("Clear selection")}</button>
      {/if}
      <span class="spacer"></span>
      <FieldButtons {buttons} small />
      {#if exportable}<GridExport onexport={exportRows} />{/if}
    </div>
  {/if}
  <table class="grid">
    <thead>
      <tr>
        {#if selectable}<th style="width:28px"><input type="checkbox" aria-label={__("Select all")} checked={grid.allSelected} onchange={(e) => grid.toggleAll(e.currentTarget.checked)} /></th>{/if}
        {#each columns as c}
          {@const sorted = grid.sort?.field === c.fieldname ? grid.sort!.order : null}
          <th class:num={num(c)} style:min-width={minWidth(c)} aria-sort={sorted === "asc" ? "ascending" : sorted === "desc" ? "descending" : sortable ? "none" : undefined}>
            {#if sortable}<button class="grid-sort" title={__("Sort by {0}", [c.label])} onclick={() => grid.toggleSort(c.fieldname)}>{c.label}{#if sorted} {sorted === "asc" ? "↑" : "↓"}{/if}</button>{:else}{c.label}{/if}
          </th>
        {/each}
      </tr>
    </thead>
    <tbody>
      {#each grid.viewRows as r, i}
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
        {@const rowClick = onrowclick && (!rowclickable || rowclickable(r)) ? onrowclick : undefined}
        {@const sub = isSubtotal(r)}
        <tr class="row" class:subtotal={sub} class:row-click={!!rowClick} onclick={rowClick ? (e) => { if (isRowClick(e)) rowClick(r); } : undefined}>
          {#if selectable && sub}<td></td>{:else if selectable}<td><input type="checkbox" aria-label={__("Select row {0}", [i + 1])} checked={grid.selected.has(r)} onchange={() => grid.toggle(r)} /></td>{/if}
          {#each columns as c}
            <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
            <td class:num={num(c)} onclick={forwardCellClick}>
              {#if sub}{@render cell(c, r)}
              {:else if clickable.has(c.fieldname) && r[c.fieldname] != null && r[c.fieldname] !== ""}
                <button type="button" class="cell-click" onclick={() => oncellclick?.(c.fieldname, r)}>{@render cell(c, r, false)}</button>
              {:else if c.fieldtype === "Link" && r[c.fieldname]}
                <a href={`${wsPrefix}/${seg(c.options)}/${encodeURIComponent(r[c.fieldname])}`} title={r[c.fieldname]}>{@render cell(c, r)}</a>
              {:else}{@render cell(c, r)}{/if}
            </td>
          {/each}
        </tr>
      {/each}
      {#if !grid.viewRows.length}<tr><td colspan={columns.length + (selectable ? 1 : 0) || 1} class="empty">{rows.length ? __("No rows match the filters") : __("No records")}</td></tr>{/if}
    </tbody>
    {#if totals}
      <tfoot>
        <tr class="totals">
          {#if selectable}<td></td>{/if}
          {#each columns as c, i}
            <td class:num={num(c)}>{#if totals[c.fieldname] !== undefined}{formatValue(totals[c.fieldname], c)}{:else if i === 0}{__("Total")}{/if}</td>
          {/each}
        </tr>
      </tfoot>
    {/if}
  </table>
</div>

<style>
  /* a label wraps when its column is short of room, and a number never does
     (table.grid: as specific as app.css's own rule, which keeps a label on one line) */
  table.grid th { white-space: normal; vertical-align: bottom; }
  table.grid td.num { white-space: nowrap; }
  .cell-click { all: unset; box-sizing: border-box; max-width: 100%; cursor: pointer; }
  .cell-click:hover { text-decoration: underline; }
  .cell-click:focus-visible { outline: 2px solid var(--primary); outline-offset: 2px; border-radius: 2px; }
  /* the click reaches the cell's button from anywhere in the cell (forwardCellClick) */
  td:has(> .cell-click) { cursor: pointer; }
  .totals td, .subtotal td { font-weight: 600; border-top: 2px solid var(--border); }
</style>
