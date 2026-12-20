import { flushSync, mount, unmount } from "svelte";
import { describe, expect, it, vi } from "vitest";
import LinkControl from "./LinkControl.svelte";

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

function setup(search?: (txt: string) => Promise<any[]>) {
  const onchange = vi.fn();
  const target = document.createElement("div");
  document.body.append(target);
  const view = mount(LinkControl, { target, props: { field: { fieldname: "tag", fieldtype: "Link", options: "Tag" } as any, value: null, onchange, search } });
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
});
