<script lang="ts">
  import type { FormController } from "$lib/form.svelte";
  import { __ } from "$lib/boot.svelte";
  import Icon from "./Icon.svelte";
  import { avatarInitial } from "./views/card-avatar";
  import { matchesHistory, parseVersion, type ParsedVersion, type TableRowSummary } from "./history";

  let {
    frm,
    versions = [],
    mode = "compact",
    onExpand,
  }: {
    frm: FormController;
    versions: any[];
    mode?: "compact" | "full";
    onExpand?: () => void;
  } = $props();

  let search = $state("");

  const parsedList = $derived.by((): ParsedVersion[] => {
    return (versions || []).map((v) => parseVersion(v, frm));
  });

  const filtered = $derived.by((): ParsedVersion[] => {
    const q = search.trim().toLowerCase();
    if (!q) return parsedList;
    return parsedList.filter((v) => matchesHistory(v, q));
  });
</script>

{#snippet diffValue(kind: "old" | "new", text: string, url?: string, attach?: boolean)}
  {#if attach && url}
    <span class="val val-{kind}">
      <Icon name="paperclip" size={11} />
      <a href={url} target="_blank" rel="noopener">{text}</a>
    </span>
  {:else}
    <span class="val val-{kind}" class:is-empty={text === "—"}>{text}</span>
  {/if}
{/snippet}

{#snippet rowCard(row: TableRowSummary, kind: "added" | "removed")}
  <div class="table-row-card {kind}">
    <div class="card-status-bar">
      {#if kind === "added"}
        <span class="badge green">+{__("Row added")}</span>
      {:else}
        <span class="badge red">-{__("Row removed")}</span>
      {/if}
    </div>
    <div class="card-fields">
      {#each Object.values(row.fields) as fdata}
        <div class="card-field-item">
          <span class="cf-label">{fdata.label}:</span>
          {#if fdata.isAttach && fdata.url}
            <a href={fdata.url} target="_blank" rel="noopener" class="cf-attach">
              <Icon name="paperclip" size={11} />
              <span>{fdata.formatted}</span>
            </a>
          {:else}
            <span class="cf-val">{fdata.formatted}</span>
          {/if}
        </div>
      {/each}
    </div>
  </div>
{/snippet}

<div class="doc-history" class:full={mode === "full"}>
  {#if mode === "full"}
    <div class="history-toolbar">
      <div class="search-wrap">
        <Icon name="search" size={14} />
        <input
          class="input sm"
          type="search"
          placeholder={__("Filter by field, value or user…")}
          bind:value={search}
        />
        {#if search}
          <button class="btn icon sm clear-btn" onclick={() => (search = "")} aria-label={__("Clear")}>
            <Icon name="x" size={12} />
          </button>
        {/if}
      </div>
      <div class="history-count muted small">
        {parsedList.length === 1 ? __("1 version") : __("{0} versions", [parsedList.length])}
      </div>
    </div>
  {/if}

  {#if filtered.length === 0}
    <div class="empty-state">
      <Icon name="history" size={20} />
      <span>{search ? __("No change matches the filter") : __("No history recorded")}</span>
    </div>
  {:else}
    <div class="timeline">
      {#each filtered as v (v.id)}
        <div class="timeline-item">
          <div class="timeline-spine">
            <div class="timeline-avatar" title={v.owner}>
              {avatarInitial(v.owner)}
            </div>
            <div class="timeline-line"></div>
          </div>

          <div class="timeline-content">
            <div class="timeline-header">
              <span class="user-name">{v.owner}</span>
              <span class="dot">·</span>
              <span class="time" title={v.fullTime}>{v.relativeTime}</span>
            </div>

            {#if v.deleted}
              <div class="change-row deleted-row">
                <Icon name="trash" size={12} />
                <span>{__("Deleted this document")}</span>
              </div>
            {/if}
            <div class="changes-list">
              {#each v.changes as c}
                {#if !c.isTable}
                  <!-- Standard Field Change -->
                  <div class="change-row">
                    <span class="field-label">{c.label}</span>
                    <div class="diff-values">
                      {@render diffValue("old", c.formattedOld, c.oldUrl, c.isAttach)}
                      <span class="arrow">→</span>
                      {@render diffValue("new", c.formattedNew, c.newUrl, c.isAttach)}
                    </div>
                  </div>
                {:else if c.tableDiff}
                  <!-- Child Table Diff (ex: Anexos) -->
                  <div class="table-change-block">
                    <div class="table-header">
                      <span class="field-label bold">{c.label}</span>
                    </div>

                    <!-- Added Rows -->
                    {#each c.tableDiff.added as row}
                      {@render rowCard(row, "added")}
                    {/each}

                    <!-- Modified Rows -->
                    {#each c.tableDiff.modified as mod}
                      <div class="table-row-card modified">
                        <div class="card-status-bar">
                          <span class="badge blue">{__("Row #{0} changed", [mod.rowIdx])}</span>
                        </div>
                        <div class="card-fields">
                          {#each mod.changes as ch}
                            <div class="card-field-diff">
                              <span class="cf-label">{ch.label}:</span>
                              <div class="diff-values">
                                {@render diffValue("old", ch.formattedFrom, ch.fromUrl, ch.isAttach)}
                                <span class="arrow">→</span>
                                {@render diffValue("new", ch.formattedTo, ch.toUrl, ch.isAttach)}
                              </div>
                            </div>
                          {/each}
                        </div>
                      </div>
                    {/each}

                    <!-- Removed Rows -->
                    {#each c.tableDiff.removed as row}
                      {@render rowCard(row, "removed")}
                    {/each}
                  </div>
                {/if}
              {/each}
            </div>
          </div>
        </div>
      {/each}
    </div>
  {/if}

  {#if mode === "compact" && onExpand && parsedList.length > 0}
    <div class="compact-footer">
      <button class="btn sm expand-btn" onclick={onExpand}>
        <Icon name="maximize-2" size={12} />
        <span>{__("See the full history")}</span>
      </button>
    </div>
  {/if}
</div>

<style>
  .doc-history {
    display: flex;
    flex-direction: column;
    font-size: calc(var(--font-size) - 1px);
  }

  /* Toolbar (Full Mode) */
  .history-toolbar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    margin-bottom: 16px;
    padding-bottom: 12px;
    border-bottom: 1px solid var(--border);
  }
  .search-wrap {
    position: relative;
    display: flex;
    align-items: center;
    flex: 1;
    max-width: 360px;
  }
  .search-wrap :global(svg) {
    position: absolute;
    left: 8px;
    color: var(--muted);
    pointer-events: none;
  }
  .search-wrap input {
    padding-left: 28px;
    padding-right: 26px;
    width: 100%;
  }
  .clear-btn {
    position: absolute;
    right: 4px;
    background: none;
    border: none;
    padding: 4px;
    cursor: pointer;
    color: var(--muted);
  }

  /* Empty State */
  .empty-state {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 8px;
    padding: 24px 12px;
    color: var(--muted);
    font-size: calc(var(--font-size) - 1px);
    text-align: center;
  }

  /* Timeline */
  .timeline {
    display: flex;
    flex-direction: column;
    position: relative;
  }
  .timeline-item {
    display: flex;
    gap: 10px;
    position: relative;
  }
  .timeline-item:not(:last-child) {
    padding-bottom: 18px;
  }
  .timeline-spine {
    display: flex;
    flex-direction: column;
    align-items: center;
    width: 24px;
    flex-shrink: 0;
  }
  .timeline-avatar {
    width: 22px;
    height: 22px;
    border-radius: 50%;
    background: var(--accent-soft);
    color: var(--link);
    font-size: calc(var(--font-size) - 3px);
    font-weight: 700;
    display: flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
    box-shadow: 0 0 0 2px var(--surface);
  }
  .timeline-line {
    flex: 1;
    width: 2px;
    background: var(--border);
    margin-top: 4px;
    margin-bottom: -4px;
  }
  .timeline-item:last-child .timeline-line {
    display: none;
  }

  /* Content */
  .timeline-content {
    flex: 1;
    min-width: 0;
  }
  .timeline-header {
    display: flex;
    align-items: center;
    gap: 4px;
    font-size: calc(var(--font-size) - 2px);
    margin-bottom: 6px;
  }
  .user-name {
    font-weight: 600;
    color: var(--text);
  }
  .dot {
    color: var(--muted);
  }
  .time {
    color: var(--muted);
    cursor: default;
  }

  /* Changes List */
  .changes-list {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .change-row {
    display: flex;
    flex-direction: column;
    gap: 2px;
    background: var(--surface-alt);
    border: 1px solid var(--border);
    border-radius: 6px;
    padding: 6px 8px;
  }

  .change-row.deleted-row {
    flex-direction: row;
    align-items: center;
    gap: 6px;
    margin-bottom: 6px;
    color: var(--red);
  }
  .field-label {
    font-size: calc(var(--font-size) - 3px);
    font-weight: 600;
    color: var(--muted);

    letter-spacing: 0.03em;
  }
  .field-label.bold {
    font-weight: 700;
  }

  /* Diff values */
  .diff-values {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 4px;
    font-size: calc(var(--font-size) - 2px);
    line-height: 1.4;
  }
  .val {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 1px 6px;
    border-radius: 4px;
    word-break: break-word;
    max-width: 100%;
  }
  .val a {
    color: inherit;
    text-decoration: underline;
    text-underline-offset: 2px;
  }
  .val-old {
    background: var(--red-soft);
    color: var(--red-ink);
    text-decoration: line-through;
  }
  .val-old.is-empty {
    text-decoration: none;
    background: var(--hover);
    color: var(--muted);
  }
  .val-new {
    background: var(--green-soft);
    color: var(--green-ink);
    font-weight: 500;
  }
  .val-new.is-empty {
    background: var(--hover);
    color: var(--muted);
    font-weight: normal;
  }
  .arrow {
    color: var(--muted);
    font-size: calc(var(--font-size) - 3px);
  }

  /* Child Table Diff Card */
  .table-change-block {
    margin-top: 4px;
  }
  .table-header {
    margin-bottom: 4px;
  }
  .table-row-card {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: 6px;
    padding: 7px 9px;
    margin-bottom: 6px;
    display: flex;
    flex-direction: column;
    gap: 5px;
  }
  .table-row-card.added {
    border-left: 3px solid var(--green);
    background: color-mix(in srgb, var(--green) 3%, transparent);
  }
  .table-row-card.modified {
    border-left: 3px solid var(--blue);
    background: color-mix(in srgb, var(--blue) 3%, transparent);
  }
  .table-row-card.removed {
    border-left: 3px solid var(--red);
    background: color-mix(in srgb, var(--red) 3%, transparent);
  }

  .card-status-bar {
    display: flex;
    align-items: center;
  }
  .badge {
    display: inline-flex;
    align-items: center;
    font-size: calc(var(--font-size) - 3px);
    font-weight: 600;
    padding: 1px 6px;
    border-radius: 4px;
  }
  .badge.green {
    background: var(--green-soft);
    color: var(--green-ink);
  }
  .badge.blue {
    background: var(--blue-soft);
    color: var(--blue-ink);
  }
  .badge.red {
    background: var(--red-soft);
    color: var(--red-ink);
  }

  .card-fields {
    display: flex;
    flex-direction: column;
    gap: 3px;
    font-size: calc(var(--font-size) - 2px);
  }
  .card-field-item,
  .card-field-diff {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px;
  }
  .cf-label {
    font-size: calc(var(--font-size) - 3px);
    color: var(--muted);
    font-weight: 500;
  }
  .cf-val {
    font-weight: 500;
  }
  .cf-attach {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    color: var(--link);
    text-decoration: underline;
    text-underline-offset: 2px;
    word-break: break-all;
  }

  /* Compact Mode specifics */
  .compact-footer {
    margin-top: 10px;
    padding-top: 8px;
    border-top: 1px dashed var(--border);
  }
  .expand-btn {
    width: 100%;
    justify-content: center;
    font-size: calc(var(--font-size) - 2px);
  }

  /* Full Mode adjustments */
  .full .change-row {
    flex-direction: row;
    align-items: center;
    justify-content: space-between;
    padding: 8px 12px;
  }
  .full .field-label {
    min-width: 140px;
  }
  .full .diff-values {
    flex: 1;
    justify-content: flex-end;
  }
  .full .table-row-card {
    padding: 10px 14px;
  }
  .full .card-fields {
    gap: 6px;
  }
</style>
