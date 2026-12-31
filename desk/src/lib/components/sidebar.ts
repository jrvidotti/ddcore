import { canonicalAppPath, routeName } from "../routes";
import { shortRouteRedirect, type WorkspaceItem } from "./sidebar-workspace";
/**
 * What the sidebar decides, as opposed to what it draws — here for the reason
 * `profile.ts` is: a component cannot be unit-tested in this repo, and this is
 * the part worth testing.
 */
import type { Boot } from "$lib/boot.svelte";

/** One entry of the System group: the DocType name and what the boot said about it. */
export type SystemDoctype = [string, { label: string; app: string; icon: string }];

/**
 * The core DocTypes listed under "System".
 *
 * The group is an administration shortcut, not a permission: the boot payload
 * already omits what the user cannot read, but a person without System Manager
 * has no business being pointed at User, Role or Error Log in the first place,
 * so the whole group is theirs only. An empty list hides the heading — a
 * caption over nothing reads as a broken menu.
 */
export function systemDoctypes(data: Boot | null): SystemDoctype[] {
  if (!data || !data.roles?.includes("System Manager")) return [];
  return Object.entries(data.doctypes || {})
    .filter(([, d]) => d.app === "core")
    .sort() as SystemDoctype[];
}

/** What of the boot payload a link's path is resolved with. */
export type LinkNames = { workspaces?: WorkspaceItem[]; doctypes?: Record<string, { app?: string }>; reports?: Record<string, unknown> };

/**
 * The path a desk link ends up on, decoded and without its query: a short
 * `/app/<DocType>` gets the workspace its redirect adds, a name its route name,
 * and `/app/workspace/<ws>` its current spelling.
 */
export function linkPath(href: string, names: LinkNames | null | undefined): string {
  const dec = (s: string) => { try { return decodeURIComponent(s); } catch { return s; } };
  let path = href.replace(/[?#].*$/, "").replace(/(.)\/+$/, "$1").replace(/^\/app\/workspace\//, "/app/");
  const [, app, first, ...rest] = path.split("/");
  if (app === "app" && first) path = shortRouteRedirect(dec(first), rest.map(dec), names, { search: "", hash: "" }) ?? path;
  return dec(canonicalAppPath(path, names) ?? path);
}

/**
 * Which of a menu's links are the page being shown, by href.
 *
 * A link covers what lives under it (`/app/ws/Task` stays lit on a Task form),
 * except a workspace's own dashboard: every page of the workspace lives under it.
 * A link with a query (`…/Task?status=Open`) is lit while the page carries every
 * parameter it names, whatever else the list adds. Of several, the most specific
 * wins: the deepest path, then the most parameters.
 *
 * When none matches in full, a filtered link that is the menu's only way to that
 * path is still lit: a record's form has no query, and a list may have lost it.
 * With several there is no telling which one the page belongs to.
 */
export function activeLinks(current: { pathname: string; search: string }, hrefs: string[], names: LinkNames | null | undefined): Set<string> {
  const page = linkPath(current.pathname, names);
  const query = new URLSearchParams(current.search);
  const dashboards = new Set((names?.workspaces || []).map((w) => `/app/${routeName(w.name)}`));
  const matches = [...new Set(hrefs)].filter(Boolean).map((href) => {
    const params = [...new URLSearchParams(href.replace(/#.*$/, "").split("?")[1] || "")];
    return { href, path: linkPath(href, names), size: params.length, full: params.every(([k, v]) => query.getAll(k).includes(v)) };
  }).filter((l) => page === l.path || (!dashboards.has(l.path) && page.startsWith(l.path + "/")));

  const full = matches.filter((l) => l.full);
  if (!full.length) return new Set(matches.length === 1 ? [matches[0].href] : []);
  const depth = Math.max(...full.map((l) => l.path.length));
  const deepest = full.filter((l) => l.path.length === depth);
  const size = Math.max(...deepest.map((l) => l.size));
  return new Set(deepest.filter((l) => l.size === size).map((l) => l.href));
}

/** Whether a workspace's own page holds anything: one that only lists its sidebar opens empty. */
export function hasDashboard(ws: object): boolean {
  const w = ws as { numberCards?: unknown[]; charts?: unknown[]; shortcuts?: unknown[]; links?: unknown[] };
  return [w.numberCards, w.charts, w.shortcuts, w.links].some((l) => !!l?.length);
}
