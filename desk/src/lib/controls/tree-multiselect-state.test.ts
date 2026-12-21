import { describe, expect, it } from "vitest";
import {
  asIds, buildTree, checkStates, hasFilters, initialExpanded, orderValue, pruneValue, searchTree, selectableUnder,
  toggleBranch, visibleLines, type TreeRow,
} from "./tree-multiselect-state";

// Department › Section › Group, with a Group name repeated across branches
const rows: TreeRow[] = [
  { id: "G-JEANS-M", title: "Jeans", parent: "S-MEN", isGroup: false },
  { id: "D-FASHION", title: "Fashion", parent: "", isGroup: true },
  { id: "S-MEN", title: "Men", parent: "D-FASHION", isGroup: true },
  { id: "G-SHIRTS-M", title: "Shirts", parent: "S-MEN", isGroup: false },
  { id: "S-WOMEN", title: "Women", parent: "D-FASHION", isGroup: true },
  { id: "G-JEANS-W", title: "Jeans", parent: "S-WOMEN", isGroup: false },
  { id: "G-DRESSES", title: "Dresses", parent: "S-WOMEN", isGroup: false },
  { id: "D-HOME", title: "Home", parent: "", isGroup: true },
  { id: "G-BEDDING", title: "Bedding", parent: "D-HOME", isGroup: false },
];
const groups = new Set(rows.filter((r) => r.id.startsWith("G-")).map((r) => r.id));
const lines = (m: ReturnType<typeof buildTree>, open: string[], visible: Set<string> | null = null) =>
  visibleLines(m, new Set(open), visible).map((l) => `${"  ".repeat(l.depth)}${l.id}${l.expandable ? (l.expanded ? " -" : " +") : ""}`);

describe("buildTree", () => {
  it("nests the flat rows by parent, groups first and then by title", () => {
    const m = buildTree(rows);
    expect(m.children.get("")).toEqual(["D-FASHION", "D-HOME"]);
    expect(m.children.get("S-WOMEN")).toEqual(["G-DRESSES", "G-JEANS-W"]);
    expect(m.order).toEqual(["D-FASHION", "S-MEN", "G-JEANS-M", "G-SHIRTS-M", "S-WOMEN", "G-DRESSES", "G-JEANS-W", "D-HOME", "G-BEDDING"]);
    // without `selectable`, every node takes a tick
    expect(m.selectable.size).toBe(rows.length);
  });

  it("shows what the filters matched with the ancestors leading to it, and nothing else", () => {
    const m = buildTree(rows, new Set(["G-JEANS-W", "G-BEDDING"]));
    expect(m.order).toEqual(["D-FASHION", "S-WOMEN", "G-JEANS-W", "D-HOME", "G-BEDDING"]);
    // an ancestor shown only to keep the hierarchy is not ticked, even with no `selectable`
    expect([...m.selectable]).toEqual(["G-JEANS-W", "G-BEDDING"]);
  });

  it("ticks only what both the filters and `selectable` matched", () => {
    const m = buildTree(rows, new Set(["S-MEN", "G-JEANS-M", "G-SHIRTS-M", "D-FASHION"]), groups);
    expect([...m.selectable]).toEqual(["G-JEANS-M", "G-SHIRTS-M"]);
  });

  it("makes a node whose parent the reader cannot read a root, and survives a cycle", () => {
    const m = buildTree([
      { id: "A", title: "A", parent: "HIDDEN", isGroup: true },
      { id: "B", title: "B", parent: "A", isGroup: false },
      { id: "X", title: "X", parent: "Y", isGroup: true },
      { id: "Y", title: "Y", parent: "X", isGroup: true },
    ]);
    expect(m.children.get("")).toEqual(["A"]);
    expect(m.order).toEqual(["A", "B"]);
  });
});

describe("visibleLines", () => {
  it("lists the open branches only, with their depth", () => {
    const m = buildTree(rows);
    expect(lines(m, [])).toEqual(["D-FASHION +", "D-HOME +"]);
    expect(lines(m, ["D-FASHION", "S-WOMEN"])).toEqual([
      "D-FASHION -", "  S-MEN +", "  S-WOMEN -", "    G-DRESSES", "    G-JEANS-W", "D-HOME +",
    ]);
  });
});

describe("ticking", () => {
  const m = buildTree(rows, null, groups);

  it("gives a branch a checkbox for the selectable nodes in it, tri-state", () => {
    let s = checkStates(m, []);
    expect(s.get("D-FASHION")).toBe("unchecked");
    expect(s.get("G-JEANS-M")).toBe("unchecked");
    s = checkStates(m, ["G-JEANS-M"]);
    expect(s.get("S-MEN")).toBe("indeterminate");
    expect(s.get("D-FASHION")).toBe("indeterminate");
    expect(s.get("D-HOME")).toBe("unchecked");
    s = checkStates(m, ["G-JEANS-M", "G-SHIRTS-M"]);
    expect(s.get("S-MEN")).toBe("checked");
    expect(s.get("D-FASHION")).toBe("indeterminate");
  });

  it("has no checkbox on a branch with nothing selectable", () => {
    const only = buildTree(rows, null, new Set(["G-BEDDING"]));
    const s = checkStates(only, []);
    expect(s.has("D-FASHION")).toBe(false);
    expect(s.has("G-JEANS-M")).toBe(false);
    expect(s.get("D-HOME")).toBe("unchecked");
  });

  it("ticks a whole branch, then unticks it once it is all ticked", () => {
    let v = toggleBranch(m, "S-WOMEN", ["G-BEDDING"]);
    expect(v).toEqual(["G-DRESSES", "G-JEANS-W", "G-BEDDING"]);
    // partly ticked: the rest of it is ticked
    v = toggleBranch(m, "D-FASHION", v);
    expect(v).toEqual(["G-JEANS-M", "G-SHIRTS-M", "G-DRESSES", "G-JEANS-W", "G-BEDDING"]);
    v = toggleBranch(m, "D-FASHION", v);
    expect(v).toEqual(["G-BEDDING"]);
    v = toggleBranch(m, "G-BEDDING", v);
    expect(v).toEqual([]);
  });

  it("ticks a selectable group with its branch", () => {
    const all = buildTree(rows);
    expect(selectableUnder(all, "S-MEN")).toEqual(["S-MEN", "G-JEANS-M", "G-SHIRTS-M"]);
    expect(toggleBranch(all, "S-MEN", [])).toEqual(["S-MEN", "G-JEANS-M", "G-SHIRTS-M"]);
  });

  it("does nothing on a branch with nothing selectable", () => {
    const only = buildTree(rows, null, new Set(["G-BEDDING"]));
    expect(toggleBranch(only, "D-FASHION", ["G-BEDDING"])).toEqual(["G-BEDDING"]);
  });
});

describe("searchTree", () => {
  const m = buildTree(rows, null, groups);

  it("shows the matches with their ancestors, opened, accent- and case-insensitive", () => {
    const s = searchTree(m, "JEÁNS")!;
    expect([...s.matches]).toEqual(["G-JEANS-M", "G-JEANS-W"]);
    expect([...s.expanded].sort()).toEqual(["D-FASHION", "S-MEN", "S-WOMEN"]);
    expect(lines(m, [...s.expanded], s.visible)).toEqual(["D-FASHION -", "  S-MEN -", "    G-JEANS-M", "  S-WOMEN -", "    G-JEANS-W"]);
  });

  it("keeps what lies below a matched branch, closed", () => {
    const s = searchTree(m, "women")!;
    expect(lines(m, [...s.expanded], s.visible)).toEqual(["D-FASHION -", "  S-WOMEN +"]);
    expect(lines(m, [...s.expanded, "S-WOMEN"], s.visible)).toEqual(["D-FASHION -", "  S-WOMEN -", "    G-DRESSES", "    G-JEANS-W"]);
  });

  it("ticks only the visible part of a branch, and leaves hidden ticks alone", () => {
    const s = searchTree(m, "jeans")!;
    const v = toggleBranch(m, "D-FASHION", ["G-DRESSES", "G-BEDDING"], s.visible);
    expect(v).toEqual(["G-JEANS-M", "G-DRESSES", "G-JEANS-W", "G-BEDDING"]);
    expect(checkStates(m, v, s.visible).get("D-FASHION")).toBe("checked");
    expect(toggleBranch(m, "D-FASHION", v, s.visible)).toEqual(["G-DRESSES", "G-BEDDING"]);
  });

  it("matches the id too, and gives null with no text", () => {
    expect([...searchTree(m, "bedd")!.matches]).toEqual(["G-BEDDING"]);
    expect([...searchTree(m, "g-shirts")!.matches]).toEqual(["G-SHIRTS-M"]);
    expect(searchTree(m, "  ")).toBeNull();
  });
});

describe("the value", () => {
  const m = buildTree(rows, null, groups);

  it("follows the tree's order, an unknown id kept at the end", () => {
    expect(orderValue(m, ["G-BEDDING", "NOPE", "G-JEANS-M", "G-BEDDING"])).toEqual(["G-JEANS-M", "G-BEDDING", "NOPE"]);
  });

  it("drops what the tree no longer offers", () => {
    expect(pruneValue(m, ["S-MEN", "G-BEDDING", "NOPE", "G-DRESSES"])).toEqual(["G-DRESSES", "G-BEDDING"]);
  });

  it("opens the branches leading to the ticked nodes, and a lone root", () => {
    expect([...initialExpanded(m, ["G-JEANS-W"])].sort()).toEqual(["D-FASHION", "S-WOMEN"]);
    const one = buildTree(rows.filter((r) => r.id === "D-HOME" || r.id === "G-BEDDING"));
    expect([...initialExpanded(one, [])]).toEqual(["D-HOME"]);
  });

  it("reads a value as a list of ids", () => {
    expect(asIds(["a", "", null, "b"])).toEqual(["a", "b"]);
    expect(asIds("a")).toEqual(["a"]);
    expect(asIds(null)).toEqual([]);
  });

  it("tells filters that narrow from ones that do not", () => {
    expect(hasFilters(undefined)).toBe(false);
    expect(hasFilters([])).toBe(false);
    expect(hasFilters({})).toBe(false);
    expect(hasFilters([["level", "=", "Group"]])).toBe(true);
    expect(hasFilters({ level: "Group" })).toBe(true);
  });
});
