<!-- What a typeahead shows in place of its options when the search got no answer. It is no option:
     nothing to highlight or pick, and a click leaves the focus in the input, where typing retries. -->
<script lang="ts">
  import { __ } from "$lib/boot.svelte";
  import { anchored } from "./floating";

  let { anchor }: { anchor: HTMLElement | null } = $props();
</script>

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<div class="search-failed" role="alert" use:anchored={{ anchor, matchWidth: true, gap: 2 }} onmousedown={(e) => e.preventDefault()}>{__("The search failed. Type again to retry.")}</div>

<style>
  .search-failed { position: fixed; z-index: 80; max-width: min(420px, calc(100vw - 16px)); padding: 6px 10px; overflow: auto; background: var(--surface); border: 1px solid var(--border); border-radius: 6px; box-shadow: var(--shadow-pop); color: var(--red); font-size: calc(var(--font-size) - 1px); line-height: 1.25; cursor: default; }
</style>
