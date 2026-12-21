// The ?w= thumbnail of a public image (#154). The widths are the server's
// storage.ThumbWidths (internal/storage/storage.go); internal/js/prelude.js
// has the same function for server code.
export const THUMB_WIDTHS = [64, 128, 256, 512] as const;

/**
 * The URL of the smallest thumbnail at least `width` pixels wide (at most the
 * largest), for a public image; any other URL unchanged.
 */
export function thumbUrl(fileUrl: string | null | undefined, width: number): string {
  const n = Number(width);
  if (!(n > 0)) throw new Error("files.thumbUrl: width must be a positive number of pixels");
  const url = String(fileUrl ?? "");
  if (!/^\/files\/[^/?#]+\.(png|jpe?g|gif|webp)$/i.test(url)) return url;
  const w = THUMB_WIDTHS.find((t) => t >= n) ?? THUMB_WIDTHS[THUMB_WIDTHS.length - 1];
  return `${url}?w=${w}`;
}

/** What a grid cell of an Attach Image column draws: the image's link and its thumbnail. */
export type CellImage = { href: string; src: string };

/**
 * The image a grid cell (a report's, a child table's) draws for `value`, its
 * thumbnail sized for `size` CSS pixels on a high-density screen; null for an
 * empty value, and for one that is no path or web address (it is not a link the
 * desk opens), which the cell shows as text.
 */
export function cellImage(value: unknown, size: number): CellImage | null {
  const href = value == null ? "" : String(value).trim();
  if (!href || !/^(\/(?![/\\])|https?:\/\/)/i.test(href)) return null;
  return { href, src: thumbUrl(href, size * 2) };
}
