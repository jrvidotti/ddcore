<script lang="ts">
  import { seg, resolveWorkspace } from "$lib/routes";
  import { boot, __ } from "$lib/boot.svelte";
  import { api } from "$lib/api";
  import { formatCurrency, formatNumber } from "$lib/format";
  import Chart from "./Chart.svelte";
  import Icon from "./Icon.svelte";
  import { newTabAttrs } from "./sidebar-workspace";
  import { onMount } from "svelte";

  let { name }: { name: string } = $props();
  const ws = $derived(boot.data?.workspaces.find((w: any) => w.name === name));
  let cards = $state<Record<string, any>>({});
  let charts = $state<Record<string, any>>({});

  onMount(async () => {
    if (!ws) return;
    for (const c of ws.numberCards || []) api.numberCard(ws.name, c.name).then((v) => (cards[c.name] = v)).catch((e) => (cards[c.name] = { error: e.message }));
    for (const c of ws.charts || []) api.chart(ws.name, c.name).then((v) => (charts[c.name] = v)).catch((e) => (charts[c.name] = { error: e.message }));
  });
  const fmt = (card: any, v: any) => {
    if (!v) return "…";
    if (v.error) return "!";
    if (v.formatted) return v.formatted;
    if (String(card.aggregate || "").startsWith("sum:")) return formatCurrency(v.value);
    return formatNumber(v.value);
  };
  const href = (s: any) => s.route || (s.doctype ? `/app/${seg(ws?.name || "")}/${seg(s.doctype)}` : s.report ? `/app/${seg(ws?.name || "")}/report/${seg(s.report)}` : "#");
  const cardHref = (c: any) => {
    if (c.route) {
      const first = c.route.match(/^\/app\/([^/?#]+)/)?.[1] ?? "";
      let decoded = first;
      try { decoded = decodeURIComponent(first); } catch { /* keep the raw segment */ }
      if (first && ws?.name && resolveWorkspace(decoded, boot.data) !== ws.name) {
        return c.route.replace(/^\/app\//, `/app/${seg(ws.name)}/`);
      }
      return c.route;
    }
    return c.doctype ? `/app/${seg(ws?.name || "")}/${seg(c.doctype)}` : "#";
  };
</script>

{#if ws}
  <div class="page">
    <div class="page-head"><h1>{ws.label || ws.name}</h1></div>
    {#if ws.numberCards?.length}
      <div class="figures card">
        {#each ws.numberCards as c}
          <a class="ncard" href={cardHref(c)}>
            <div class="l">{#if c.color}<span class="dot" style="background: var(--{c.color})"></span>{/if}{c.label}</div>
            <div class="v" class:long={fmt(c, cards[c.name]).length > 16}>{fmt(c, cards[c.name])}</div>
          </a>
        {/each}
      </div>
    {/if}
    <div class="body" class:split={!!ws.charts?.length && !!ws.shortcuts?.length}>
      {#if ws.charts?.length}
        <div class="charts">
          {#each ws.charts as c}
            <section class="card chart">
              <h2>{c.label}</h2>
              {#if charts[c.name]?.labels}<Chart data={{ type: c.type, ...charts[c.name] }} />{:else if charts[c.name]?.error}<div class="muted">{charts[c.name].error}</div>{:else}<div class="muted">…</div>{/if}
            </section>
          {/each}
        </div>
      {/if}
      {#if ws.shortcuts?.length}
        <section class="card shortcuts">
          <h2>{__("Go to")}</h2>
          <div class="sc-list">
            {#each ws.shortcuts as s}<a class="sc" href={href(s)} {...newTabAttrs(s)}><Icon name={s.icon || "circle"} /><span>{s.label}</span><Icon name={s.newTab ? "external-link" : "chevron-right"} size={14} /></a>{/each}
          </div>
        </section>
      {/if}
    </div>
    {#if ws.links?.length}
      <div class="links">
        {#each ws.links as g}
          <section class="card">
            <h2>{g.label}</h2>
            {#each g.items as it}<div><a href={href(it)} {...newTabAttrs(it)}>{it.label}</a></div>{/each}
          </section>
        {/each}
      </div>
    {/if}
  </div>
{:else}
  <div class="page muted">{__("Workspace not found")}</div>
{/if}

<style>
  h2 { font-size: calc(var(--font-size) + 2px); }
  /* one strip: each figure rings itself, so a line that is not full leaves no hole in the border colour */
  .figures { display: grid; grid-template-columns: repeat(auto-fit, minmax(190px, 1fr)); gap: 1px; margin-bottom: 20px; overflow: hidden; }
  .ncard { padding: 18px 20px; box-shadow: 0 0 0 1px var(--border); color: inherit; text-decoration: none; min-width: 0; }
  .ncard:hover { background: var(--hover); }
  .ncard:focus-visible { outline: 2px solid var(--primary); outline-offset: -2px; }
  .ncard .l { display: flex; align-items: center; gap: 8px; }
  .dot { flex: none; width: 8px; height: 8px; border-radius: 50%; }
  .ncard .v { margin-top: 2px; font-size: 28px; line-height: 1.2; font-weight: 600; color: var(--title); font-variant-numeric: tabular-nums; }
  /* a sentence (a `formatted` such as "226 granted · 885 denied") would wrap into a tall card at 28px */
  .ncard .v.long { font-size: 17px; line-height: 1.4; }
  .body, .charts { display: grid; grid-template-columns: minmax(0, 1fr); gap: 20px; align-items: start; }
  .body { margin-bottom: 20px; }
  .chart { padding: 16px 20px; }
  .chart h2 { margin-bottom: 10px; }
  .shortcuts { padding: 16px 0 8px; }
  .shortcuts h2 { padding: 0 20px 6px; }
  .sc-list { display: grid; grid-template-columns: repeat(auto-fill, minmax(260px, 1fr)); }
  .split .sc-list { grid-template-columns: minmax(0, 1fr); }
  .sc { display: flex; align-items: center; gap: 12px; min-height: 44px; padding: 8px 20px; color: var(--title); font-weight: 500; text-decoration: none; }
  .sc span { flex: 1; min-width: 0; }
  .sc:hover { background: var(--hover); text-decoration: none; }
  .links { display: grid; grid-template-columns: repeat(auto-fill, minmax(240px, 1fr)); gap: 20px; }
  .links section { padding: 16px 20px; }
  .links h2 { margin-bottom: 8px; }
  .links a { display: inline-block; padding: 4px 0; color: var(--text); }
  @media (min-width: 1100px) { .split { grid-template-columns: minmax(0, 1.9fr) minmax(280px, 1fr); } }
  @media (max-width: 800px) {
    .figures { grid-template-columns: 1fr 1fr; }
    .ncard { padding: 14px 16px; }
    .ncard .v { font-size: 22px; }
  }
</style>
