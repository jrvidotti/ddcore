import { flushSync, mount, unmount } from "svelte";
import { describe, expect, it, vi } from "vitest";
import TreeMultiSelectControl from "./TreeMultiSelectControl.svelte";

const nodes = [
  { id: "D-FASHION", title: "Fashion", parent_category: null, is_group: 1 },
  { id: "S-MEN", title: "Men", parent_category: "D-FASHION", is_group: 1 },
  { id: "G-JEANS-M", title: "Jeans", parent_category: "S-MEN", is_group: 0 },
  { id: "G-SHIRTS-M", title: "Shirts", parent_category: "S-MEN", is_group: 0 },
  { id: "S-WOMEN", title: "Women", parent_category: "D-FASHION", is_group: 1 },
  { id: "G-JEANS-W", title: "Jeans", parent_category: "S-WOMEN", is_group: 0 },
];
// what each set of filters matches, by its JSON
const matches: Record<string, string[]> = {
  '[["is_group","=",0]]': ["G-JEANS-M", "G-SHIRTS-M", "G-JEANS-W"],
  '{"title":"Jeans"}': ["G-JEANS-M", "G-JEANS-W"],
  '{"parent_category":"S-MEN"}': ["G-JEANS-M", "G-SHIRTS-M"],
};
const list = vi.fn(async (_doctype: string, params: any) => {
  if (!params.filters) return nodes;
  return (matches[JSON.stringify(params.filters)] ?? []).map((id) => ({ id }));
});
vi.mock("$lib/api", () => ({ api: { list: (...a: any[]) => (list as any)(...a) } }));
vi.mock("$lib/meta", () => ({
  getMeta: async () => ({ doctype: { name: "Category", isTree: true, parentField: "parent_category", titleField: "title" } }),
}));
vi.mock("$lib/boot.svelte", () => ({
  __: (s: string, args?: any[]) => (args || []).reduce((out: string, a: any, i: number) => out.replace(`{${i}}`, a), s),
}));
vi.mock("$lib/ui.svelte", () => ({ showError: vi.fn() }));

function setup(initial: any, query?: (v: any) => any, readOnly = false) {
  const doc = $state<Record<string, any>>({ brand: "ACME", groups: initial });
  const props = $state({
    field: { fieldname: "groups", fieldtype: "Tree MultiSelect", options: "Category", label: "Groups" } as any,
    value: initial, doc, readOnly, query: query && (() => query(doc)),
    onchange: (v: any) => { props.value = v; doc.groups = v; },
  });
  const target = document.createElement("div");
  document.body.append(target);
  const view = mount(TreeMultiSelectControl, { target, props });
  flushSync();
  const lines = () => [...target.querySelectorAll("li")].map((li) => {
    const box = li.querySelector<HTMLInputElement>("input[type=checkbox]");
    const mark = !box ? " " : box.indeterminate ? "-" : box.checked ? "x" : "o";
    return `${mark} ${li.textContent!.trim()}`;
  });
  const click = (title: string, selector: string) => {
    const li = [...target.querySelectorAll("li")].find((l) => l.textContent!.trim() === title)!;
    (li.querySelector(selector) as HTMLElement).click();
    flushSync();
  };
  return { props, doc, target, lines, click, done: () => { unmount(view); target.remove(); } };
}

describe("TreeMultiSelectControl", () => {
  it("shows the tree, opens a lone root and ticks a whole branch", async () => {
    const t = setup(undefined);
    await vi.waitFor(() => expect(t.lines()).toEqual(["o Fashion", "o Men", "o Women"]));
    t.click("Men", ".toggle");
    expect(t.lines()).toEqual(["o Fashion", "o Men", "o Jeans", "o Shirts", "o Women"]);
    t.click("Men", "input");
    expect(t.props.value).toEqual(["S-MEN", "G-JEANS-M", "G-SHIRTS-M"]);
    expect(t.lines()).toEqual(["- Fashion", "x Men", "x Jeans", "x Shirts", "o Women"]);
    t.click("Jeans", "input");
    expect(t.props.value).toEqual(["S-MEN", "G-SHIRTS-M"]);
    expect(t.lines()[1]).toBe("- Men");
    t.done();
  });

  it("offers only the selectable nodes, the others being branches to open", async () => {
    const t = setup(["G-JEANS-W"], () => ({ selectable: [["is_group", "=", 0]] }));
    // the branch leading to the ticked node is open
    await vi.waitFor(() => expect(t.lines()).toEqual(["- Fashion", "o Men", "x Women", "x Jeans"]));
    expect(list).toHaveBeenCalledWith("Category", { filters: [["is_group", "=", 0]], fields: ["id"], limit: 5000 });
    t.click("Fashion", "input");
    expect(t.props.value).toEqual(["G-JEANS-M", "G-SHIRTS-M", "G-JEANS-W"]);
    t.done();
  });

  it("shows what the filters match with its ancestors, and searches with the ticks kept", async () => {
    const t = setup(["G-SHIRTS-M"], () => ({ filters: { title: "Jeans" }, selectable: [["is_group", "=", 0]] }));
    // Shirts is no longer offered, so the value lets it go
    await vi.waitFor(() => expect(t.props.value).toEqual([]));
    t.click("Men", ".toggle");
    t.click("Women", ".toggle");
    expect(t.lines()).toEqual(["o Fashion", "o Men", "o Jeans", "o Women", "o Jeans"]);
    t.click("Women", "input");
    expect(t.props.value).toEqual(["G-JEANS-W"]);
    const search = t.target.querySelector<HTMLInputElement>("input[type=search]")!;
    search.value = "men";
    search.dispatchEvent(new Event("input", { bubbles: true }));
    flushSync();
    // "Men" and "Women" both match; a matched branch keeps what it holds, closed
    expect(t.lines()).toEqual(["- Fashion", "o Men", "x Women"]);
    t.click("Men", "input");
    expect(t.props.value).toEqual(["G-JEANS-M", "G-JEANS-W"]);
    t.done();
  });

  it("runs the query again when another field changes, and drops what it no longer offers", async () => {
    const t = setup(["G-JEANS-W"], (v) => ({ selectable: v.brand === "ACME" ? [["is_group", "=", 0]] : { parent_category: "S-MEN" } }));
    await vi.waitFor(() => expect(t.lines()).toEqual(["- Fashion", "o Men", "x Women", "x Jeans"]));
    t.doc.brand = "OTHER";
    flushSync();
    await vi.waitFor(() => expect(t.props.value).toEqual([]), { timeout: 2000 });
    await vi.waitFor(() => expect(t.lines()).toEqual(["o Fashion", "o Men", "  Women", "  Jeans"]));
    t.done();
  });

  it("takes a query that answers with a promise", async () => {
    const t = setup([], async () => ({ selectable: { parent_category: "S-MEN" } }));
    await vi.waitFor(() => expect(t.lines()).toEqual(["o Fashion", "o Men", "  Women"]));
    t.done();
  });

  it("ticks nothing when read-only", async () => {
    const t = setup(["G-JEANS-M"], undefined, true);
    await vi.waitFor(() => expect(t.lines()[0]).toBe("- Fashion"));
    expect(t.target.querySelector<HTMLInputElement>("li input")!.disabled).toBe(true);
    expect(t.target.querySelector("button.btn")).toBeNull();
    t.done();
  });

  it("clears every tick", async () => {
    const t = setup(["G-JEANS-M", "G-JEANS-W"]);
    await vi.waitFor(() => expect(t.target.querySelector(".count")?.textContent).toBe("2 selected"));
    (t.target.querySelector("button.btn") as HTMLButtonElement).click();
    flushSync();
    expect(t.props.value).toEqual([]);
    t.done();
  });
});
