// Session-wide state: who is logged in, what DocTypes/workspaces exist,
// translations. Loaded once from /api/boot.
import { tenantLabel, withSpace, type TenantBoot } from "./tenant";
import { api, setRequestLang } from "./api";
import { resetLocale } from "./locale";
import type { DeskLink } from "./components/sidebar-workspace";

const LANG_KEY = "ddcore_lang";

function rememberedLang(): string {
  try { return localStorage.getItem(LANG_KEY) || ""; } catch { return ""; }
}

function rememberLang(l: string) {
  try { localStorage.setItem(LANG_KEY, l); } catch { /* private mode */ }
}

export interface Boot {
  user: string;
  roles: string[];
  userDoc: { id: string; full_name: string; language?: string } | null;
  /** The administrator whose session is working as `user`, when one is impersonating them. */
  impersonatedBy?: { id: string; full_name: string };
  lang: string;
  /** The languages the site serves, each labelled with its own autonym. */
  langs: { code: string; label: string }[];
  apps: { name: string; title: string; desk: { include?: string[]; home?: string; logo?: string | { image: string; favicon?: string }; theme?: unknown } | null; hasDeskInclude: boolean }[];
  /** apps that ship client code to the portal (`portal.include`), in load order */
  portalIncludes?: string[];
  workspaces: any[];
  /** The apps' `desk.links` (#204), those this reader may open: the sidebar's footer, in every workspace. */
  deskLinks?: DeskLink[];
  doctypes: Record<string, { label: string; app: string; icon: string; module: string; titleField?: string; translateId?: boolean; linkSubtitle?: string[] }>;
  /** Every virtual DocType (DAT-07) and its source DocTypes, whether or not the user reads it. */
  virtuals?: Record<string, string[]>;
  reports: Record<string, { label: string; refDoctype?: string; app: string }>;
  site: {
    name: string; currency: string; timezone: string; dev: boolean; scheduler: boolean; version: string;
    /**
     * The workspace /app opens on and the mark beside the name: the `desk.home`
     * and `desk.logo` of the app that names the site, chosen by the server.
     */
    home?: string; logo?: string;
    /** The site's look (#128), from the `desk.theme` and `desk.logo` the server picked. */
    brand?: Brand;
    // resolved by the server, not derived again here: two independent
    // derivations that "should" agree is the bug nobody finds until a JPY
    // invoice is off by a yen
    currencyPrecision?: number; rounding?: "commercial" | "bankers";
    /** What the sign-in screen offers a visitor; each field only when configured. */
    login?: {
      notice?: string; demoUser?: string; demoPassword?: string;
      /** false when the site signs people in through single sign-on only */
      password?: boolean;
      providers?: { id: string; label: string }[];
      /** sign-in through an app: username and password of its own system, in a tenant (#115) */
      credentials?: { id: string; label: string }[];
      /** with credentials: the site has tenants, so the organization is asked for first (#117) */
      tenancy?: boolean;
      /** sign-in with a one-time code sent by e-mail (#180) */
      emailCode?: { ttlMinutes: number; length: number };
    };
    /** Present only while the site is paused (PRD-02). */
    maintenance?: { enabled: boolean; reason?: string } | null;
    /**
     * Where a Geolocation's map draws its tiles from (DDCORE_MAP_TILE_URL):
     * a Leaflet URL template, and the provider's credit — markup the
     * operator wrote, sanitized before it is shown.
     */
    map?: { tileUrl: string; attribution: string };
    /** Present only on a site with tenancy: the space this session works in. */
    tenant?: TenantBoot;
    /** The user menu offers Feedback to the site's developers; absent is off. */
    feedback?: boolean;
    /** The Feedback dialog offers "Fill in with AI": the site's AI is on. */
    feedbackAssist?: boolean;
  };
  loaded: number;
  /** The portals the user reaches (OPS-10). */
  portals?: PortalSummary[];
  /** A Website User: the portals are all they see. */
  website?: boolean;
}

/**
 * What the shell already carries, resolved by the server from the app that
 * names the site (#128): the CSS that redefines the palette and the fonts, the
 * fonts' stylesheet, the browser's theme colour, and the URLs of the logo
 * image and the favicon. Each field only when there is one.
 */
export interface Brand {
  css?: string;
  stylesheet?: string;
  themeColor?: string;
  favicon?: string;
  logoImage?: string;
}

export interface PortalSummary {
  name: string;
  /** The portal's URL segment. */
  slug: string;
  title: string;
  pages: { name: string; label: string; description?: string; kind: "list" | "record"; create?: boolean }[];
}

export const boot = $state<{ data: Boot | null; translations: Record<string, string>; ready: boolean }>({ data: null, translations: {}, ready: false });

export async function loadBoot(): Promise<Boot> {
  // No X-Lang on this first call: /api/boot is what resolves the language,
  // from User.language for a session and Accept-Language for a visitor. A
  // header here would outrank the user's own setting.
  setRequestLang("");
  const data = await api.boot();
  // Signed in, the server has the last word and we remember what it said;
  // signed out, the login screen shows the language of the last session.
  const lang = data.user === "Guest" ? rememberedLang() || data.lang : data.lang;
  if (data.user !== "Guest") rememberLang(lang);
  data.lang = lang;
  boot.data = data;
  applyBrand(data.site?.brand);
  // the shell ships the server's best guess; the browser's translate offer follows this attribute
  document.documentElement.lang = lang;
  setRequestLang(lang);
  // the memoised Intl formatters belong to the old language
  resetLocale();
  try { boot.translations = (await api.translations(lang)) || {}; } catch { boot.translations = {}; }
  boot.ready = true;
  return data;
}

/** Translate a string; {0} placeholders are filled from args. */
export function __(s: string, args?: any[]): string {
  let t = boot.translations[s] || s;
  if (args) t = t.replace(/\{(\d+)\}/g, (m, i) => (args[i] === undefined ? m : String(args[i])));
  return t;
}

/**
 * Translates a text of one DocType's field, as the server does for the
 * metadata: the catalogue's row for that field alone
 * ("Ticket.status:Closed"), else the plain key.
 */
export function __in(doctype: string, fieldname: string, s: string): string {
  return boot.translations[`${doctype}.${fieldname}:${s}`] || __(s);
}

export const isLoggedIn = () => !!boot.data && boot.data.user !== "Guest";
export const hasRole = (r: string) => !!boot.data?.roles.includes(r);
export const doctypeLabel = (dt: string) => boot.data?.doctypes[dt]?.label || dt;

/**
 * The name the server stamped into the shell's <title>, read before any
 * component mounts: the root layout's own <title> replaces it at once, and
 * reading it later would give back our own fallback.
 */
const shellName = typeof document === "undefined" ? "" : document.title;

/**
 * What the site is called, for a title or a heading: the title of the app the
 * desk is showing, resolved and translated by the server. Before the boot
 * arrives it is the name the server wrote into the shell, so the tab keeps the
 * site's name while the desk starts instead of flashing "ddcore".
 */
export const siteName = () => boot.data?.site?.name || shellName || "ddcore";
/** On a site with tenancy, what to call the space the person works in; "" otherwise. */
export const spaceLabel = () => tenantLabel(boot.data?.site?.tenant, __("Platform"));
/** A page title: `parts`, then the site's name, then the space it was read in. */
export const pageTitle = (...parts: string[]) => withSpace([...parts, siteName()].join(" · "), spaceLabel());

/**
 * The square mark shown beside the site's name, in the sidebar and on the
 * sign-in screens. An app declares it with `desk.logo`, and the server picks
 * whose stands for the site, the way it picks the name and `desk.home`.
 * Without one the mark is the initial of the name beside it, which is the
 * app's title in the reader's language, so the letter and the word cannot
 * drift apart.
 */
/** The URL of the site's logo image, when its app declares one (#128); "" otherwise. */
export const siteLogoImage = () => boot.data?.site?.brand?.logoImage || "";

/**
 * Brings the page's head in line with the site's brand. The server already
 * wrote it into the shell, so on the first load this changes nothing; it is
 * for a reload under `ddcore dev`, which boots again without a new page, and
 * for an app that changed its theme.
 */
export function applyBrand(brand: Brand | undefined, doc: Document = document) {
  const b = brand || {};
  const head = doc.head;
  const el = <T extends HTMLElement>(sel: string, make: () => T): T => {
    let e = head.querySelector<T>(sel);
    if (!e) { e = make(); head.appendChild(e); }
    return e;
  };
  const drop = (sel: string) => head.querySelector(sel)?.remove();
  // the theme's <style> goes last: it must come after the desk's own stylesheet
  if (b.css) el("style#ddcore-brand", () => Object.assign(doc.createElement("style"), { id: "ddcore-brand" })).textContent = b.css;
  else drop("style#ddcore-brand");
  if (b.stylesheet) el<HTMLLinkElement>("link#ddcore-fonts", () => Object.assign(doc.createElement("link"), { id: "ddcore-fonts", rel: "stylesheet" })).href = b.stylesheet;
  else drop("link#ddcore-fonts");
  if (b.themeColor) el<HTMLMetaElement>('meta[name="theme-color"]', () => Object.assign(doc.createElement("meta"), { name: "theme-color" })).content = b.themeColor;
  else drop('meta[name="theme-color"]');
  if (b.favicon) el<HTMLLinkElement>('link[rel="icon"]', () => Object.assign(doc.createElement("link"), { rel: "icon" })).href = b.favicon;
}

export function siteLogo(): string {
  const declared = boot.data?.site?.logo;
  if (declared) return declared;
  // spread, not charAt: a name starting with an emoji is one grapheme made of
  // two code units, and half a surrogate pair renders as a replacement square
  const [initial] = Array.from((boot.data?.site?.name || "").trim());
  return initial ? initial.toUpperCase() : "d";
}
