import { seg, appPrefix, resolveWorkspace, resolveReport, resolveDoctype, routeName } from "../routes";
import { boot, __ } from "$lib/boot.svelte";
import { defaultStore } from "../storage";
export interface WorkspaceItem {
  name: string;
  label: string;
  icon?: string;
  app?: string;
  roles?: string[];
  sidebar?: Array<{
    label: string;
    doctype?: string;
    report?: string;
    route?: string;
    icon?: string;
    space?: "platform" | "tenant";
    newTab?: boolean;
  }>;
  /** On a site with tenancy, the space it shows in; boot already left out the other space's. */
  space?: "platform" | "tenant";
}

const WORKSPACE_KEY = "ddcore_workspace";

type Store = { getItem(k: string): string | null; setItem(k: string, v: string): void };

export function rememberWorkspace(name: string, store: Store | null = defaultStore()): void {
  try {
    if (store && name) {
      store.setItem(WORKSPACE_KEY, name);
    }
  } catch {
    /* private mode / SSR */
  }
}

export function getRememberedWorkspace(store: Store | null = defaultStore()): string {
  try {
    if (store) {
      return store.getItem(WORKSPACE_KEY) || "";
    }
  } catch {
    /* private mode / SSR */
  }
  return "";
}

/**
 * The workspace `/app` opens: the one remembered, else the site's home, else
 * the first — each only if boot brought it, since a workspace of the other
 * space (or one the user lost) is not there to open.
 */
export function landingWorkspace(workspaces: { name: string }[], remembered: string, home?: string): string {
  const find = (name?: string) => (name ? workspaces.find((w) => w.name.toLowerCase() === name.toLowerCase())?.name : undefined);
  return find(remembered) || find(home) || workspaces[0]?.name || "";
}

/**
 * Resolves which workspace owns a given DocType:
 * 1. Workspace that explicitly declares `doctype` in its sidebar.
 * 2. Workspace that belongs to the same app as the DocType.
 */
export function resolveWorkspaceForDoctype(
  doctype: string,
  workspaces: WorkspaceItem[],
  doctypesMeta?: Record<string, { app?: string }>,
): string | null {
  if (!doctype || !workspaces.length) return null;

  // 1. Direct match in workspace sidebar
  for (const ws of workspaces) {
    if (ws.sidebar?.some((item) => item.doctype === doctype)) {
      return ws.name;
    }
  }

  // 2. App-level match
  const dtApp = doctypesMeta?.[doctype]?.app;
  if (dtApp) {
    const ws = workspaces.find((w) => w.app === dtApp);
    if (ws) return ws.name;
  }

  return null;
}

/** The workspace a result opens in: the one owning the DocType, else the remembered one, else "core". */
export function workspaceFor(
  doctype: string,
  workspaces: WorkspaceItem[],
  doctypes: Record<string, { app?: string }> | undefined,
  remembered: string,
): string {
  return resolveWorkspaceForDoctype(doctype, workspaces, doctypes) || remembered || workspaces[0]?.name || "core";
}

/** `/app/<workspace>` for a DocType of the running desk: the workspace given, else the one `workspaceFor` picks. */
export function doctypeWsPrefix(doctype: string, workspace = ""): string {
  return appPrefix(workspace || workspaceFor(doctype, (boot.data?.workspaces || []) as WorkspaceItem[], boot.data?.doctypes, getRememberedWorkspace()));
}

/**
 * The workspace route a short `/app/<DocType>[/<id>]` URL redirects to; `rest`
 * is what follows the DocType (a record id, `new`). The query string and the
 * hash travel with it: a new form is prefilled from the query and a list reads
 * its filters from it.
 */
export function workspaceRedirect(workspace: string | null, doctype: string, rest: string[], url: { search: string; hash: string }): string {
  // a DocType no workspace owns stays on the short route, under its route name
  const names = workspace ? [seg(workspace), seg(doctype)] : [seg(doctype)];
  return `/app/${[...names, ...rest.map(encodeURIComponent)].join("/")}${url.search}${url.hash}`;
}

/**
 * Where a short route `/app/<DocType>[/<rest>]` is about to be redirected, or
 * null when `param` is a workspace, not a DocType, or already the final route.
 * A page decides this before it mounts a form or a list, so a form's hooks run
 * only on the one that stays on screen.
 */
export function shortRouteRedirect(
  param: string,
  rest: string[],
  data: { workspaces?: WorkspaceItem[]; doctypes?: Record<string, { app?: string }> } | null | undefined,
  url: { search: string; hash: string },
): string | null {
  if (!data?.doctypes || resolveWorkspace(param, data) !== null) return null;
  const doctype = resolveDoctype(param, data);
  if (!(doctype in data.doctypes)) return null;
  const workspace = resolveWorkspaceForDoctype(doctype, data.workspaces || [], data.doctypes);
  if (!workspace && param === routeName(doctype)) return null;
  return workspaceRedirect(workspace, doctype, rest, url);
}

/**
 * Resolves which workspace owns a given report name.
 */
export function resolveWorkspaceForReport(
  reportName: string,
  workspaces: WorkspaceItem[],
): string | null {
  if (!reportName || !workspaces.length) return null;
  for (const ws of workspaces) {
    if (ws.sidebar?.some((item) => item.report === reportName)) {
      return ws.name;
    }
  }
  return null;
}

/**
 * Generates the prefixed URL for a sidebar item.
 */
export function workspaceItemHref(
  workspaceName: string,
  item: { label?: string; icon?: string; route?: string; doctype?: string; report?: string },
): string {
  if (item.route) return item.route;
  if (item.doctype) {
    return `/app/${seg(workspaceName)}/${seg(item.doctype)}`;
  }
  if (item.report) {
    return `/app/${seg(workspaceName)}/report/${seg(item.report)}`;
  }
  return "";
}

/** A link an app puts in the sidebar's footer (`desk.links`). */
export interface DeskLink {
  label: string;
  route?: string;
  doctype?: string;
  report?: string;
  icon?: string;
  newTab?: boolean;
}

/** Where a `desk.links` entry goes: a DocType or a report in the workspace that lists it, whichever one is open. */
export function deskLinkHref(link: DeskLink, workspaces: WorkspaceItem[], doctypes?: Record<string, { app?: string }>, open = ""): string {
  const owner = link.doctype
    ? workspaceFor(link.doctype, workspaces, doctypes, open)
    : resolveWorkspaceForReport(link.report || "", workspaces) || open || workspaces[0]?.name || "core";
  return workspaceItemHref(owner, link);
}

/** What a link's `newTab` adds to its anchor; nothing without it. */
export function newTabAttrs(item: { label: string; newTab?: boolean }) {
  if (!item.newTab) return {};
  return { target: "_blank", rel: "noopener", "aria-label": __("{0} (opens in a new tab)", [item.label]) };
}

/** The reports the workspaces' sidebars list, keyed by name. */
function reportNames(workspaces: WorkspaceItem[]): Record<string, true> {
  const out: Record<string, true> = {};
  for (const ws of workspaces) for (const item of ws.sidebar || []) if (item.report) out[item.report] = true;
  return out;
}

/**
 * Resolves the active workspace from the current pathname, matching doctypes;
 * a path that names none (bare `/app`, `/app/notifications`) falls back the way
 * `landingWorkspace` does — remembered, else the site's home, else the first —
 * so the sidebar never remembers a workspace `/app` would not open on.
 */
export function resolveActiveWorkspace(params: {
  currentPath: string;
  workspaces: WorkspaceItem[];
  doctypes?: Record<string, { app?: string }>;
  remembered?: string;
  /** The site's `desk.home`. */
  home?: string;
}): WorkspaceItem | null {
  const { currentPath, workspaces, doctypes, remembered, home } = params;
  if (!workspaces || workspaces.length === 0) return null;

  // Normalize path parts: /app/:part1/:part2...
  const segments = currentPath.replace(/^\/+|\/+$/g, "").split("/");
  if (segments[0] === "app" && segments.length >= 2) {
    const part1 = decodeURIComponent(segments[1]);

    // 1. Does part1 match a known workspace name?
    const directName = resolveWorkspace(part1, { workspaces });
    const directWs = directName ? workspaces.find((w) => w.name === directName) : undefined;
    if (directWs) return directWs;

    // 2. Is it /app/workspace/:name (legacy workspace route)?
    if (part1 === "workspace" && segments[2]) {
      const wsName = resolveWorkspace(decodeURIComponent(segments[2]), { workspaces });
      const legacyWs = workspaces.find((w) => w.name === wsName);
      if (legacyWs) return legacyWs;
    }

    // 3. Is it /app/report/:reportName (legacy report route)?
    if (part1 === "report" && segments[2]) {
      const repName = resolveReport(decodeURIComponent(segments[2]), { reports: reportNames(workspaces) });
      const repWs = resolveWorkspaceForReport(repName, workspaces);
      if (repWs) {
        const found = workspaces.find((w) => w.name === repWs);
        if (found) return found;
      }
    }

    // 4. Is part1 a legacy un-prefixed DocType (e.g. /app/Contrato)?
    const dtWsName = resolveWorkspaceForDoctype(resolveDoctype(part1, { doctypes }), workspaces, doctypes);
    if (dtWsName) {
      const found = workspaces.find((w) => w.name === dtWsName);
      if (found) return found;
    }
  }

  // 5. Fall back to the remembered workspace, else the site's home, else the first
  const landing = landingWorkspace(workspaces, remembered || "", home);
  return workspaces.find((w) => w.name === landing) ?? workspaces[0];
}
