<script lang="ts">
  // Shown on every desk page while the last hot reload of `ddcore dev` stands
  // refused: it stays until a reload succeeds, since the apps on screen are old.
  import { __ } from "$lib/boot.svelte";
  import { reloadError } from "$lib/reload-error.svelte";
  import Icon from "./Icon.svelte";
</script>

{#if reloadError.current}
  <div class="reload-error-banner" role="alert">
    <Icon name="alert-triangle" size={14} />
    <div>
      <strong>{__("The apps were not reloaded")}</strong> — {__("the site goes on with the last version that loaded.")}
      {#if reloadError.current.version}{__("Install the ddcore version it requires and restart `ddcore dev`.")}{/if}
      <pre>{reloadError.current.error}</pre>
    </div>
  </div>
{/if}

<style>
  .reload-error-banner {
    display: flex; align-items: flex-start; gap: 8px; padding: 8px 16px;
    background: var(--red-soft); color: var(--red-ink); border-bottom: 1px solid color-mix(in srgb, var(--red-ink) 25%, var(--surface)); font-size: calc(var(--font-size) - 1px);
  }
  .reload-error-banner > div { flex: 1; min-width: 0; }
  .reload-error-banner > :global(svg) { flex: 0 0 auto; margin-top: 3px; }
  pre { margin: 4px 0 0; max-height: 30vh; overflow: auto; white-space: pre-wrap; overflow-wrap: anywhere; font-size: calc(var(--font-size) - 2px); }
</style>
