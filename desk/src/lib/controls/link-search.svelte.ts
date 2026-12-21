// The typeahead of the Link and Table MultiSelect controls: a debounced search that drops stale answers, the open list and its highlight.
import type { LinkQuery } from "@ddcore/desk-sdk";
import { api } from "$lib/api";
import { __, boot } from "$lib/boot.svelte";
import { setLinkTitle } from "$lib/titles.svelte";

export interface LinkOptions { rows: any[]; first: string[]; firstLabel?: string }

/**
 * Searches a target as the field's query asks. The ones to put first are searched by their ids, next to the ordinary
 * search: its page may not reach them. The filters and the typed text hold for both, and so do the reader's permissions.
 */
export async function queryOptions(target: string, text: string, asked: LinkQuery | Promise<LinkQuery> | undefined, limit: number, titleField?: string): Promise<LinkOptions> {
  // a dialog's setQuery may answer with a promise, after a call to the server; an answer at hand searches at once
  const query = typeof (asked as any)?.then === "function" ? await asked : (asked as LinkQuery | undefined);
  const filters = query?.filters;
  const wanted = [...new Set((query?.first ?? []).filter(Boolean))];
  const titled: [string?] = titleField ? [titleField] : [];
  const rest = api.linkSearch(target, text, filters, limit, ...titled);
  if (!wanted.length) return { rows: await rest, first: [] };
  const given = filters && Object.keys(filters).length ? [{ any: [filters] }] : [];
  const [all, found] = await Promise.all([rest, api.linkSearch(target, text, [...given, ["id", "in", wanted]], wanted.length, ...titled)]);
  const first = wanted.filter((id) => found.some((o) => o.id === id));
  return {
    rows: [...first.map((id) => found.find((o) => o.id === id)), ...all.filter((o) => !first.includes(o.id))],
    first, firstLabel: query?.firstLabel,
  };
}

interface Source {
  target: () => string | undefined;
  fetch: (text: string) => Promise<any[] | LinkOptions>;
  /** An option's own title (a portal search's rows); undefined falls back to the default. */
  ownTitle?: (o: any) => string | undefined;
  /** The Link's linkTitleField: the field of the option shown as its title, in place of the target's titleField. */
  titleField?: () => string | undefined;
}

export class LinkSearch {
  text = $state("");
  open = $state(false);
  options = $state<any[]>([]);
  active = $state(0);
  /** The latest search got no answer, which is not finding nothing: the list says so (LinkSearchFailed). */
  failed = $state(false);
  #first = $state<string[]>([]);
  #firstLabel = $state<string | undefined>(undefined);
  #timer: ReturnType<typeof setTimeout> | undefined;
  #version = 0;
  #src!: Source;

  constructor(src: Source) { this.#src = src; }

  /** The translated id the server sends, else the Link's or the target's title field, else the id. */
  title(o: any): string {
    const own = this.#src.ownTitle?.(o);
    const target = this.#src.target();
    const titleField = this.#src.titleField?.() || (target ? boot.data?.doctypes[target]?.titleField : undefined);
    return own ?? String(o._title || (titleField && o[titleField]) || o.id);
  }

  /** The heading over the option at `i` of the `items` shown: where the ones put first start, and where they end. */
  heading(items: any[], i: number): string {
    if (!this.#firstLabel) return "";
    const isFirst = this.#first.includes(items[i].id);
    if (i === 0) return isFirst ? this.#firstLabel : "";
    return !isFirst && this.#first.includes(items[i - 1].id) ? __("Others") : "";
  }

  async search(text: string) {
    const target = this.#src.target();
    const version = ++this.#version;
    this.failed = false;
    if (!target) { this.options = []; return; }
    try {
      const answer = await this.#src.fetch(text);
      if (version !== this.#version) return;
      const { rows: results, first, firstLabel } = Array.isArray(answer) ? { rows: answer, first: [], firstLabel: undefined } : answer;
      this.#first = first;
      this.#firstLabel = firstLabel;
      this.options = results;
      for (const o of results) setLinkTitle(target, o.id, this.title(o), this.#src.titleField?.());
      this.active = 0;
      this.open = true;
    } catch {
      // superseded, or about to be by what was typed meanwhile: the next answer is the one that counts
      if (version !== this.#version || this.#timer) return;
      this.options = [];
      this.active = 0;
      this.failed = true;
      this.open = true;
    }
  }

  /** The user typed: search after a pause, or at once. */
  typed(text: string, now = false) {
    this.text = text;
    this.failed = false;
    this.#stopTimer();
    if (now) void this.search(text);
    else this.#timer = setTimeout(() => { this.#timer = undefined; void this.search(this.text); }, 150);
  }

  /** Drops the pending search and the answer of the one in flight. */
  cancel() { this.#stopTimer(); this.#version++; }

  #stopTimer() { clearTimeout(this.#timer); this.#timer = undefined; }

  /** Closes the list a moment later, so a click on an option still lands, then runs `after`. */
  blur(after: () => void) {
    this.cancel();
    setTimeout(() => { this.open = false; after(); }, 150);
  }

  keydown(e: KeyboardEvent, items: any[], pick: (o: any) => void) {
    if (!this.open) return;
    if (e.key === "ArrowDown") { this.active = Math.min(this.active + 1, items.length - 1); e.preventDefault(); }
    else if (e.key === "ArrowUp") { this.active = Math.max(this.active - 1, 0); e.preventDefault(); }
    else if (e.key === "Enter") { if (items[this.active]) pick(items[this.active]); e.preventDefault(); }
    else if (e.key === "Escape") { this.open = false; e.preventDefault(); }
  }
}
