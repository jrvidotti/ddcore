<script lang="ts">
  // An Attach Image value in a grid cell (a report's, a child table's, a list's): its
  // thumbnail, loaded when it scrolls into view, which opens the image in a new tab.
  // A private file's URL is fetched with the session, so the File's own read access
  // applies; one the user cannot read, or that is no image, draws an icon in its place.
  import { __ } from "$lib/boot.svelte";
  import Icon from "./Icon.svelte";
  import { cellImage } from "$lib/thumbs";

  let { value, size = 32, link = true }: {
    value: unknown;
    /** the thumbnail's side, in CSS pixels */
    size?: number;
    /** whether it opens the image: not inside a cell that takes the click itself (a button, a row's link) */
    link?: boolean;
  } = $props();
  const img = $derived(cellImage(value, size));
  // the thumbnail that failed to load; another value is tried again
  let failed = $state("");
</script>

{#snippet thumb(src: string)}
  {#if failed === src}<span class="fallback"><Icon name="image" size={Math.round(size / 2)} /></span>
  {:else}<img {src} alt="" width={size} height={size} loading="lazy" decoding="async" onerror={() => (failed = src)} />{/if}
{/snippet}

{#if img}
  {#if link}
    <a class="image-cell" href={img.href} target="_blank" rel="noopener" title={__("Open image")} aria-label={__("Open image")} style:--image-cell-size="{size}px">{@render thumb(img.src)}</a>
  {:else}
    <span class="image-cell" style:--image-cell-size="{size}px">{@render thumb(img.src)}</span>
  {/if}
{:else if value != null && value !== ""}{String(value)}{/if}

<style>
  .image-cell { display: block; width: var(--image-cell-size); height: var(--image-cell-size); }
  .image-cell img, .fallback {
    width: 100%;
    height: 100%;
    box-sizing: border-box;
    object-fit: cover;
    border: 1px solid var(--border);
    border-radius: 4px;
    display: block;
  }
  .fallback { display: flex; align-items: center; justify-content: center; color: var(--muted); }
  a.image-cell:focus-visible { outline: 2px solid var(--primary); outline-offset: 2px; border-radius: 4px; }
</style>
