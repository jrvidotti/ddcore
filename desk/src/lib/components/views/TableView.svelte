<script lang="ts">
  import ImageCell from "$lib/components/ImageCell.svelte";
  import { seg } from "$lib/routes";
  import { goto } from "$app/navigation";
  import { __ } from "$lib/boot.svelte";
  import type { ListViewOptions } from "$lib/desk-sdk";
  import type { Field, Meta } from "$lib/meta";
  import { isNumericFieldtype } from "$lib/meta";
  import { docStatus, isIndicatorSelect, statusColor, timeAgo } from "$lib/format";
  import Icon from "../Icon.svelte";
  import SelectIndicator from "../SelectIndicator.svelte";
  import { getLinkTitle } from "$lib/titles.svelte";

  let {
    rows, meta, doctype, wsPrefix, columns, showID, showModified, selected, orderBy, loading = false,
    settings = {}, onSort, onToggle, onSelectAll, cellText,
  }: {
    rows: any[]; meta: Meta; doctype: string; wsPrefix: string; columns: Field[];
    /** The leading id column and the trailing Modified one, as the app and the user's Columns choice resolve them. */
    showID: boolean; showModified: boolean;
    selected: Set<string>; orderBy: string; loading?: boolean; settings?: ListViewOptions;
    onSort: (field: Field) => void; onToggle: (id: string) => void;
    onSelectAll: (checked: boolean) => void; cellText: (row: any, field: Field) => string;
  } = $props();

  const statusField = $derived(meta.doctype.fields.find((f) => f.fieldname === "status"));
  const status = (row: any) => docStatus(row, statusField, !!meta.doctype.submittable);
  const showIndicatorColumn = $derived(!!settings.indicator ||
    (!columns.some((c) => c.fieldname === statusField?.fieldname) && (!!statusField || !!meta.doctype.submittable)));
  const num = (f: Field) => isNumericFieldtype(f.fieldtype);
  const documentUrl = (id: string) => `${wsPrefix}/${seg(doctype)}/${encodeURIComponent(id)}`;
  /** The URL `cellLinks` gives this cell, or "" for a plain cell; a function that throws gives no link. */
  const cellLink = (row: any, field: Field): string => {
    const fn = settings.cellLinks?.[field.fieldname!];
    if (!fn) return "";
    try { return fn(row[field.fieldname!], row) || ""; } catch { return ""; }
  };

  /** The types cut with an ellipsis: a date, a number or an indicator is short and must be read whole. */
  const CLIPPED = new Set(["Data", "Email", "Phone", "Small Text", "Text", "Text Editor", "Markdown Editor", "Code", "Select", "Autocomplete", "Barcode", "Link", "Dynamic Link"]);
  const clippable = (c: Field) => CLIPPED.has(c.fieldtype) && c.fieldname !== statusField?.fieldname;
  /** Up to this many characters a text is never cut, nor its column made narrower than them. */
  const CLIP_MIN = 12;
  /** The whole text of a cell that may be cut, for its hover; "" for a cell that never is. */
  const clipText = (r: any, c: Field): string => {
    const value = r[c.fieldname!];
    if (!clippable(c)) return "";
    if (isIndicatorSelect(c) && value && !settings.formatters?.[c.fieldname!]) return "";
    if ((c.fieldtype === "Link" || c.fieldtype === "Dynamic Link") && value && !cellLink(r, c)) {
      const title = getLinkTitle(c.fieldtype === "Dynamic Link" ? r[c.options] : c.options, value, c.fieldtype === "Link" ? c.linkTitleField : undefined);
      // the text decides whether the cell is cut; its id is told after it
      return title && title !== value ? (title.length > CLIP_MIN ? `${title} (${value})` : "") : String(value);
    }
    return String(cellText(r, c) ?? "");
  };
</script>

<table class="grid">
  <thead>
    <tr>
      <th style="width:28px"><input type="checkbox" aria-label={__("Select all")} checked={rows.length > 0 && rows.every((r) => selected.has(r.id))} onchange={(e) => onSelectAll(e.currentTarget.checked)} /></th>
      {#if showID}
        <th aria-sort={orderBy.startsWith("id ") ? (orderBy.endsWith("asc") ? "ascending" : "descending") : "none"}>
          <button class="sort" onclick={() => onSort({ fieldname: "id", fieldtype: "Data" })}>{meta.doctype.idLabel || __("ID")} {#if orderBy.startsWith("id ")}{orderBy.endsWith("asc") ? "↑" : "↓"}{/if}</button>
        </th>
      {/if}
      {#each columns as c}
        <th class:num={num(c)} aria-sort={orderBy.startsWith(c.fieldname + " ") ? (orderBy.endsWith("asc") ? "ascending" : "descending") : "none"}>
          <button class="sort" onclick={() => onSort(c)}>{c.label} {#if orderBy.startsWith(c.fieldname + " ")}{orderBy.endsWith("asc") ? "↑" : "↓"}{/if}</button>
        </th>
      {/each}
      {#if showIndicatorColumn}<th>{__("Status")}</th>{/if}
      {#if showModified}<th class="num">{__("Modified")}</th>{/if}
    </tr>
  </thead>
  <tbody>
    {#each rows as r (r.id)}
      <tr class="row" class:selected={selected.has(r.id)} style="cursor:pointer" tabindex="0" onclick={() => goto(documentUrl(r.id))} onkeydown={(e) => { if (e.target === e.currentTarget && (e.key === "Enter" || e.key === " ")) { e.preventDefault(); goto(documentUrl(r.id)); } }}>
        <td onclick={(e) => { e.stopPropagation(); onToggle(r.id); }}><input type="checkbox" aria-label={__("Select {0}", [r.id])} checked={selected.has(r.id)} onclick={(e) => e.stopPropagation()} onchange={() => onToggle(r.id)} /></td>
        {#if showID}<td><a class="doc-link" href={documentUrl(r.id)} onclick={(e) => e.stopPropagation()}>{meta.doctype.translateId ? __(r.id) : r.id}</a></td>{/if}
        {#each columns as c}
          {@const whole = clipText(r, c)}
          <td class:num={num(c)} class:bold={c.bold} class:one-line={clippable(c)} style:font-weight={c.bold ? 600 : undefined}>
            {#if whole.length > CLIP_MIN}<span class="clip" title={whole} style:--clip-min="{CLIP_MIN}ch"><span>{@render content(r, c, whole)}</span></span>
            {:else}{@render content(r, c, "")}{/if}
          </td>
        {/each}
        {#if showIndicatorColumn}
          <td><span class="badges">
            {#if settings.indicator}
              {@const ind = settings.indicator(r)}
              {#if ind}<span class="indicator {ind.color}">{ind.label}</span>{/if}
            {:else if status(r).value}
              {@const st = status(r)}
              {@const icon = statusField?.optionIcons?.[st.value]}
              <span class="indicator {statusColor(st.value, statusField)}" class:has-icon={!!icon}>{#if icon}<Icon name={icon} size={12} />{/if}{st.label}</span>
            {/if}
            {@render badges(r)}
          </span></td>
        {/if}
        {#if showModified}<td class="num muted small">{timeAgo(r.modified)}</td>{/if}
      </tr>
    {/each}
    {#if !loading && !rows.length}<tr><td colspan="20" class="empty">{__("No records")}</td></tr>{/if}
  </tbody>
</table>

<!-- a cell's value; `whole` is its hover text when the cell is cut -->
{#snippet content(r: any, c: Field, whole: string)}
  {@const href = cellLink(r, c)}
  {#if href}
    <a {href} onclick={(e) => e.stopPropagation()}>{cellText(r, c)}</a>
  {:else if (c.fieldtype === "Link" || c.fieldtype === "Dynamic Link") && r[c.fieldname!]}
    {@const linkTarget = c.fieldtype === "Dynamic Link" ? r[c.options] : c.options}
    {@const linkVal = r[c.fieldname!]}
    {@const linkTitleField = c.fieldtype === "Link" ? c.linkTitleField : undefined}
    {#if settings.plainLinks?.includes(c.fieldname!)}
      <span title={whole || linkVal}>{getLinkTitle(linkTarget, linkVal, linkTitleField) || linkVal}</span>
    {:else}
    <a href={`${wsPrefix}/${seg(linkTarget)}/${encodeURIComponent(linkVal)}`} title={whole || linkVal} onclick={(e) => e.stopPropagation()}>{getLinkTitle(linkTarget, linkVal, linkTitleField) || linkVal}</a>
    {/if}
  {:else if !showID && c.fieldname === meta.doctype.titleField}
    <a class="doc-link" href={documentUrl(r.id)} onclick={(e) => e.stopPropagation()}>{cellText(r, c) || r.id}</a>
  {:else if c.fieldtype === "Color" && r[c.fieldname!]}
    <span class="swatch" style:background={r[c.fieldname!]}></span>{cellText(r, c)}
  {:else if c.fieldtype === "Attach Image" && r[c.fieldname!]}
    <ImageCell value={r[c.fieldname!]} size={28} link={false} />
  {:else if c.fieldname === statusField?.fieldname}
    <span class="badges"><SelectIndicator value={r[c.fieldname!]} field={c} iconOnly={c.optionIconOnly} />{#if !showIndicatorColumn}{@render badges(r)}{/if}</span>
  {:else if isIndicatorSelect(c) && r[c.fieldname!] && !settings.formatters?.[c.fieldname!]}<SelectIndicator value={r[c.fieldname!]} field={c} iconOnly={c.optionIconOnly} />
  {:else}{cellText(r, c)}{/if}
{/snippet}

{#snippet badges(row: any)}
  {#each settings.badges?.(row) || [] as badge (badge.label)}<span class="indicator {badge.color}">{badge.label}</span>{/each}
{/snippet}

<style>
  .row.selected td { background: var(--active); }
  .swatch {
    display: inline-block;
    width: 10px;
    height: 10px;
    margin-right: 6px;
    border: 1px solid var(--border);
    border-radius: 2px;
    vertical-align: -1px;
  }
  /* One line, cut with an ellipsis. The grid track lets the column shrink to --clip-min while the
     table is short of room, and take the whole text, up to 40ch, when there is some. */
  .clip { display: grid; grid-template-columns: minmax(var(--clip-min), auto); max-width: 40ch; }
  .one-line { white-space: nowrap; }
  .clip > span { min-width: 0; overflow: hidden; text-overflow: ellipsis; }
  .badges { display: inline-flex; flex-wrap: wrap; gap: 4px; }
  .sort { border: 0; padding: 0; background: none; color: inherit; font: inherit; cursor: pointer; }
  .sort:focus-visible { outline: 2px solid var(--primary); outline-offset: 3px; }
  .row:focus-visible { outline: 2px solid var(--primary); outline-offset: -2px; }
</style>
