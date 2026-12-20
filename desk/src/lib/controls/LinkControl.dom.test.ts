import { flushSync, mount, unmount } from "svelte";
import { describe, expect, it, vi } from "vitest";
import LinkControl from "./LinkControl.svelte";
import { getMeta } from "$lib/meta";

const linkSearch = vi.fn();
vi.mock("$lib/api", () => ({ api: { linkSearch: (...a: any[]) => linkSearch(...a) } }));
vi.mock("$lib/boot.svelte", () => ({
  __: (s: string, args?: any[]) => (args || []).reduce((out: string, a: any, i: number) => out.replace(`{${i}}`, a), s),
  boot: { data: { doctypes: { Tag: { label: "Tag", titleField: "title" } } } },
}));
vi.mock("$lib/titles.svelte", () => ({ getLinkTitle: () => "", setLinkTitle: vi.fn() }));
vi.mock("$lib/meta", () => ({ getMeta: vi.fn(async () => ({ permissions: {} })) }));
vi.mock("$lib/quick-create", () => ({ quickCreate: vi.fn() }));
vi.mock("$app/state", () => ({ page: { params: {} } }));
vi.mock("$lib/components/sidebar-workspace", () => ({ getRememberedWorkspace: () => "" }));

// jsdom has no ResizeObserver, which the dropdown's positioning watches, and no layout to scroll
globalThis.ResizeObserver ||= class { observe() {} unobserve() {} disconnect() {} } as any;
Element.prototype.scrollIntoView ||= () => {};

function setup(search?: (txt: string) => Promise<any[]>, more: Record<string, any> = {}) {
  const onchange = vi.fn();
  const target = document.createElement("div");
  document.body.append(target);
  const view = mount(LinkControl, { target, props: { field: { fieldname: "tag", fieldtype: "Link", options: "Tag" } as any, value: null, onchange, search, ...more } });
  flushSync();
  const input = target.querySelector("input")!;
  return {
    target, input, onchange,
    alert: () => target.querySelector("[role=alert]"),
    options: () => [...target.querySelectorAll("[role=option]")],
    type: (txt: string) => { input.value = txt; input.dispatchEvent(new Event("input", { bubbles: true })); },
    done: () => { unmount(view); target.remove(); },
  };
}

describe("LinkControl", () => {
  // the desk's search, and a portal's, which the form passes in as `search`
  it.each(["desk", "portal"])("says that a %s search failed, with nothing to pick, and searches again (#196)", async (where) => {
    linkSearch.mockReset();
    const t = where === "portal" ? setup((txt) => linkSearch(txt)) : setup();
    linkSearch.mockRejectedValueOnce(new Error("offline"));
    t.type("re");
    await vi.waitFor(() => expect(t.alert()?.textContent).toBe("The search failed. Type again to retry."));
    expect(t.target.querySelector("[role=listbox], [role=option]")).toBeNull();
    const down = new MouseEvent("mousedown", { bubbles: true, cancelable: true });
    t.alert()!.dispatchEvent(down);
    t.input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
    flushSync();
    // the input keeps the focus, so the next keystroke lands
    expect(down.defaultPrevented).toBe(true);
    expect(t.onchange).not.toHaveBeenCalled();
    linkSearch.mockResolvedValueOnce([{ id: "red", title: "Red" }]);
    t.type("red");
    await vi.waitFor(() => expect(t.options().length).toBe(1));
    expect(t.alert()).toBeNull();
    t.done();
  });

  it("shows nothing, as before, when a search finds nothing", async () => {
    linkSearch.mockReset().mockResolvedValue([]);
    const t = setup();
    t.type("zzz");
    await vi.waitFor(() => expect(linkSearch).toHaveBeenCalled());
    await new Promise((r) => setTimeout(r));
    flushSync();
    expect(t.alert()).toBeNull();
    expect(t.options().length).toBe(0);
    expect(t.target.querySelector(".options")).toBeNull();
    t.done();
  });

  describe("with options to put first", () => {
    const rows = [{ id: "blue", title: "Blue" }, { id: "green", title: "Green" }, { id: "red", title: "Red" }, { id: "teal", title: "Teal" }];
    /** Answers as the server does: the filter on the ids, the text, and the options in the order of their title. */
    const server = () => linkSearch.mockReset().mockImplementation(async (_dt: string, txt: string, filters: any) => {
      const only = Array.isArray(filters) ? filters.find((f: any) => f[0] === "id")?.[2] : null;
      return rows.filter((r) => (!only || only.includes(r.id)) && r.title.toLowerCase().includes(txt.toLowerCase()));
    });
    const query = (answer: any) => ({ query: () => answer });
    const list = (t: any) => [...t.target.querySelectorAll(".options > div")].map((d: any) => (d.matches("[role=option]") ? "" : "# ") + (d.querySelector(".ttl") ?? d).textContent);

    it("lists them first, in the order given and under their label, then the rest", async () => {
      server();
      const t = setup(undefined, query({ filters: { active: 1 }, first: ["teal", "green"], firstLabel: "Of this brand" }));
      t.input.dispatchEvent(new FocusEvent("focus"));
      await vi.waitFor(() => expect(list(t)).toEqual(["# Of this brand", "Teal", "Green", "# Others", "Blue", "Red"]));
      // the form's filters still hold for them, and the search is one of the ids, not of the first page
      expect(linkSearch).toHaveBeenCalledWith("Tag", "", [{ any: [{ active: 1 }] }, ["id", "in", ["teal", "green"]]], 2);
      const heading = t.target.querySelector(".options > div")!;
      const down = new MouseEvent("mousedown", { bubbles: true, cancelable: true });
      heading.dispatchEvent(down);
      expect(down.defaultPrevented).toBe(true);
      expect(t.onchange).not.toHaveBeenCalled();
      t.input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
      expect(t.onchange).toHaveBeenCalledWith("teal");
      t.done();
    });

    it("searches them too, and heads nothing when only one side has a match", async () => {
      server();
      const t = setup(undefined, query({ first: ["teal", "green"], firstLabel: "Of this brand" }));
      t.type("gre");
      await vi.waitFor(() => expect(list(t)).toEqual(["# Of this brand", "Green"]));
      t.type("blu");
      await vi.waitFor(() => expect(list(t)).toEqual(["Blue"]));
      t.done();
    });

    it("needs no label, and asks once when there is no one to put first", async () => {
      server();
      const t = setup(undefined, query({ first: ["red"] }));
      t.input.dispatchEvent(new FocusEvent("focus"));
      await vi.waitFor(() => expect(list(t)).toEqual(["Red", "Blue", "Green", "Teal"]));
      t.done();
      server();
      const none = setup(undefined, query({ filters: { active: 1 }, first: [], firstLabel: "Of this brand" }));
      none.input.dispatchEvent(new FocusEvent("focus"));
      await vi.waitFor(() => expect(list(none)).toEqual(["Blue", "Green", "Red", "Teal"]));
      expect(linkSearch).toHaveBeenCalledTimes(1);
      none.done();
    });
  });

  it("offers to create the target, unless the field says the app has its own way", async () => {
    vi.mocked(getMeta).mockResolvedValue({ permissions: { create: true } } as any);
    const t = setup();
    await vi.waitFor(() => expect(t.target.querySelector("button.add")).not.toBeNull());
    t.done();
    const own = setup(undefined, { field: { fieldname: "tag", fieldtype: "Link", options: "Tag", quickCreate: false } });
    await new Promise((r) => setTimeout(r));
    flushSync();
    expect(own.target.querySelector("button.add")).toBeNull();
    own.done();
  });
});
