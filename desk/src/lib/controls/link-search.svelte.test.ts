import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { LinkSearch } from "./link-search.svelte";

vi.mock("$lib/boot.svelte", () => ({ boot: { data: { doctypes: { Pessoa: { titleField: "nome" } } } } }));
vi.mock("$lib/titles.svelte", () => ({ setLinkTitle: vi.fn() }));

const key = (k: string) => ({ key: k, preventDefault: vi.fn() }) as unknown as KeyboardEvent;

describe("LinkSearch", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it("titles an option by its translated id, its title field, or its id", () => {
    const ls = new LinkSearch({ target: () => "Pessoa", fetch: async () => [] });
    expect(ls.title({ id: "P1", _title: "Ana" })).toBe("Ana");
    expect(ls.title({ id: "P1", nome: "Bia" })).toBe("Bia");
    expect(ls.title({ id: "P1" })).toBe("P1");
  });

  it("titles an option by the Link's linkTitleField first", () => {
    const ls = new LinkSearch({ target: () => "Pessoa", fetch: async () => [], titleField: () => "apelido" });
    expect(ls.title({ id: "P1", nome: "Bia", apelido: "Bibi" })).toBe("Bibi");
    // empty, it falls back to the id, as getLinkTitle and the server do
    expect(ls.title({ id: "P1", nome: "Bia" })).toBe("P1");
  });

  it("searches after a pause and drops the answer of a superseded search", async () => {
    const fetch = vi.fn(async (t: string) => [{ id: t }]);
    const ls = new LinkSearch({ target: () => "Pessoa", fetch });
    ls.typed("a");
    ls.typed("ab");
    await vi.advanceTimersByTimeAsync(150);
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(ls.options).toEqual([{ id: "ab" }]);
    expect(ls.open).toBe(true);
    const slow = ls.search("x");
    ls.cancel();
    await slow;
    expect(ls.options).toEqual([{ id: "ab" }]);
  });

  it("says that the latest search failed, with nothing to pick, until the next keystroke", async () => {
    let online = false;
    const fetch = vi.fn(async (t: string) => { if (!online) throw new Error("offline"); return [{ id: t }]; });
    const ls = new LinkSearch({ target: () => "Pessoa", fetch });
    ls.options = [{ id: "old" }];
    ls.typed("a");
    await vi.advanceTimersByTimeAsync(150);
    expect(ls.failed).toBe(true);
    expect(ls.open).toBe(true);
    expect(ls.options).toEqual([]);
    const pick = vi.fn();
    ls.keydown(key("ArrowDown"), ls.options, pick);
    ls.keydown(key("Enter"), ls.options, pick);
    expect(pick).not.toHaveBeenCalled();
    online = true;
    ls.typed("ab");
    expect(ls.failed).toBe(false);
    await vi.advanceTimersByTimeAsync(150);
    expect(fetch).toHaveBeenLastCalledWith("ab");
    expect(ls.failed).toBe(false);
    expect(ls.options).toEqual([{ id: "ab" }]);
    expect(ls.active).toBe(0);
  });

  it("finding nothing is not a failure", async () => {
    const ls = new LinkSearch({ target: () => "Pessoa", fetch: async () => [] });
    await ls.search("zzz");
    expect(ls.failed).toBe(false);
    expect(ls.options).toEqual([]);
  });

  it("ignores the failure of a superseded or cancelled search", async () => {
    let fail: (e: Error) => void = () => {};
    const fetch = vi.fn((t: string) => (t === "slow" ? new Promise<any[]>((_, no) => (fail = no)) : Promise.resolve([{ id: t }])));
    const ls = new LinkSearch({ target: () => "Pessoa", fetch });
    const slow = ls.search("slow");
    await ls.search("ab");
    fail(new Error("late"));
    await slow;
    expect(ls.failed).toBe(false);
    expect(ls.options).toEqual([{ id: "ab" }]);
    ls.open = false;
    const left = ls.search("slow");
    ls.cancel();
    fail(new Error("late"));
    await left;
    expect(ls.failed).toBe(false);
    expect(ls.open).toBe(false);
    // it fails during the pause after a keystroke, before the next search starts
    const overtaken = ls.search("slow");
    ls.typed("abc");
    fail(new Error("late"));
    await overtaken;
    expect(ls.failed).toBe(false);
    expect(ls.options).toEqual([{ id: "ab" }]);
    await vi.advanceTimersByTimeAsync(150);
    expect(ls.options).toEqual([{ id: "abc" }]);
  });

  it("moves the highlight within the list, picks on Enter and closes on Escape", () => {
    const ls = new LinkSearch({ target: () => "Pessoa", fetch: async () => [] });
    const pick = vi.fn();
    const items = [{ id: "a" }, { id: "b" }];
    ls.keydown(key("ArrowDown"), items, pick);
    expect(ls.active).toBe(0);
    ls.open = true;
    ls.keydown(key("ArrowDown"), items, pick);
    ls.keydown(key("ArrowDown"), items, pick);
    expect(ls.active).toBe(1);
    ls.keydown(key("Enter"), items, pick);
    expect(pick).toHaveBeenCalledWith({ id: "b" });
    ls.keydown(key("Escape"), items, pick);
    expect(ls.open).toBe(false);
  });

  it("closes on blur after a moment and runs the callback", () => {
    const ls = new LinkSearch({ target: () => "Pessoa", fetch: async () => [] });
    const after = vi.fn();
    ls.open = true;
    ls.blur(after);
    expect(ls.open).toBe(true);
    vi.advanceTimersByTime(150);
    expect(ls.open).toBe(false);
    expect(after).toHaveBeenCalled();
  });
});
