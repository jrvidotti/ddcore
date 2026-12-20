import { flushSync, mount, unmount } from "svelte";
import { describe, expect, it, vi } from "vitest";

const reply = vi.hoisted(() => ({ meta: {} as any, result: { columns: [], rows: [] } as any }));

vi.mock("$lib/boot.svelte", () => ({
  boot: { data: { reports: {} } },
  __: (s: string) => s,
}));
vi.mock("$lib/api", () => ({
  api: {
    report: vi.fn(async () => ({ meta: reply.meta, result: reply.result })),
    reportMeta: vi.fn(async () => ({ meta: reply.meta, result: null })),
  },
}));
vi.mock("$lib/routes", () => ({ seg: (s: string) => s, appPrefix: () => "/app" }));
vi.mock("$lib/ui.svelte", () => ({ showError: vi.fn() }));
const page = vi.hoisted(() => ({ url: new URL("http://localhost/app/report/Balances"), state: {}, params: {} as Record<string, string> }));
vi.mock("$app/state", () => ({ page }));
vi.mock("$app/navigation", () => ({ goto: vi.fn() }));
vi.mock("$lib/desk-sdk", () => ({ deskSDK: { ddcore: { datetime: {} } } }));
vi.mock("./sidebar-workspace", () => ({ getRememberedWorkspace: () => "" }));
const handed = vi.hoisted(() => ({ grid: null as any, charts: [] as any[], controls: {} as Record<string, any>, height: 0 }));
// the grid draws a box whose height the test sets (jsdom lays nothing out)
vi.mock("./ReportGrid.svelte", () => ({
  default: (anchor: any, props: any) => {
    handed.grid = props;
    const box = document.createElement("div");
    Object.defineProperty(box, "offsetHeight", { get: () => handed.height });
    anchor.before(box);
  },
}));
vi.mock("./Chart.svelte", () => ({ default: (_: any, props: any) => { handed.charts.push(props); } }));
vi.mock("$lib/controls/Control.svelte", () => ({ default: (_: any, props: any) => { handed.controls[props.field.fieldname] = props; } }));

import { api } from "$lib/api";
import { goto } from "$app/navigation";
import { showError } from "$lib/ui.svelte";
import ReportView from "./ReportView.svelte";

async function render(meta: any, result: any = { columns: [], rows: [] }) {
  reply.meta = meta;
  reply.result = result;
  const target = document.createElement("div");
  const view = mount(ReportView, { target, props: { name: "Balances" } });
  await vi.waitFor(() => expect(api.report).toHaveBeenCalled());
  await new Promise((r) => setTimeout(r, 0)); // let the reply land in the component
  flushSync();
  return { target, view };
}

describe("ReportView", () => {
  it("draws the report's description under its title", async () => {
    const { target, view } = await render({ label: "Balances", description: "What each account holds today", filters: [] });
    const title = target.querySelector(".page-head .page-title");
    expect(title?.querySelector("h1")?.textContent).toBe("Balances");
    expect(title?.querySelector("p.subtitle")?.textContent).toBe("What each account holds today");
    unmount(view);
  });
  it("marks its page, which takes the window's whole width", async () => {
    const { target, view } = await render({});
    expect(target.querySelector(".page")?.classList.contains("report-page")).toBe(true);
    unmount(view);
  });
  it("draws no subtitle when the report has no description", async () => {
    const { target, view } = await render({ label: "Balances", filters: [] });
    expect(target.querySelector("p.subtitle")).toBeNull();
    unmount(view);
  });
  it("draws `chart` and every one of `charts`, side by side", async () => {
    const bar = { type: "bar", labels: ["a"], datasets: [{ name: "A", values: [1] }] };
    const { target, view } = await render({ label: "Balances", filters: [] }, { columns: [], rows: [], chart: bar, charts: [{ ...bar, type: "line" }] });
    expect(target.querySelectorAll(".chart-card")).toHaveLength(2);
    expect(target.querySelector(".charts")?.classList.contains("pair")).toBe(true);
    unmount(view);
  });
  it("gives a label's height to a filter with no label above its input, so the row's inputs share a line", async () => {
    const { target, view } = await render({
      label: "Balances",
      filters: [
        { fieldname: "kind", fieldtype: "Select", label: "Kind", options: "A\nB" },
        { fieldname: "minimum", fieldtype: "Currency", label: "Minimum", description: "Empty: the default" },
        { fieldname: "active", fieldtype: "Check", label: "Active" },
        { fieldname: "store", fieldtype: "Data", label: "Store", hideLabel: true },
        { fieldname: "code", fieldtype: "Data" },
      ],
    });
    const cells = [...target.querySelectorAll(".filters > .filter")];
    expect(cells.map((c) => c.classList.contains("unlabelled"))).toEqual([false, false, true, true, true]);
    expect(cells.map((c) => c.classList.contains("check"))).toEqual([false, false, true, false, false]);
    unmount(view);
  });
  it("draws a `placement: \"table\"` filter in the table's toolbar, not in the filter card", async () => {
    const { target, view } = await render({
      label: "Balances",
      filters: [
        { fieldname: "year", fieldtype: "Int", label: "Year" },
        { fieldname: "group_by", fieldtype: "Select", label: "Group By", options: "Store\nBrand", placement: "table" },
      ],
    });
    expect(target.querySelectorAll(".filters > .filter")).toHaveLength(1);
    expect(typeof handed.grid.controls).toBe("function");
    unmount(view);
  });
  it("hands the table no controls when every filter is in the card", async () => {
    const { view } = await render({ label: "Balances", filters: [{ fieldname: "year", fieldtype: "Int", label: "Year" }] });
    expect(handed.grid.controls).toBeUndefined();
    unmount(view);
  });
  it("keeps a table filter in the card while there is no table to hold it", async () => {
    const { target, view } = await render({ label: "Balances", filters: [{ fieldname: "top", fieldtype: "Int", label: "Rows", placement: "table" }] }, null);
    expect(target.querySelectorAll(".filters > .filter")).toHaveLength(1);
    unmount(view);
  });
  it("draws no chart when the report has none", async () => {
    const { target, view } = await render({ label: "Balances", filters: [] });
    expect(target.querySelector(".charts")).toBeNull();
    unmount(view);
  });
});

describe("ReportView table height", () => {
  const filters = [
    { fieldname: "year", fieldtype: "Int", label: "Year" },
    { fieldname: "group_by", fieldtype: "Select", label: "Group By", options: "Store\nGender", default: "Store", placement: "table" },
  ];
  it("keeps the table's tallest height while only a table filter changes, and lets it go with the cut", async () => {
    const { view } = await render({ label: "Sales", filters }, { columns: [], rows: [] });
    expect(handed.grid.minHeight).toBe(0);
    handed.height = 480;
    handed.controls.group_by.onchange("Gender");
    flushSync();
    expect(handed.grid.minHeight).toBe(480);
    handed.height = 120; // the shorter grouping drawn: the hold stays at the tallest
    handed.controls.group_by.onchange("Store");
    flushSync();
    expect(handed.grid.minHeight).toBe(480);
    handed.controls.year.onchange(2025);
    flushSync();
    expect(handed.grid.minHeight).toBe(0);
    unmount(view);
    handed.height = 0;
  });
});

describe("ReportView first run (#173)", () => {
  const meta = { label: "Traffic", filters: [{ fieldname: "from_date", fieldtype: "Date", label: "From", default: "2026-11-01", reqd: true }] };

  it("reads the meta without running the report, then runs it with the filters' defaults", async () => {
    vi.mocked(api.report).mockClear();
    const { view } = await render(meta);
    expect(api.reportMeta).toHaveBeenCalledWith("Balances");
    expect(vi.mocked(api.report).mock.calls).toEqual([["Balances", { from_date: "2026-11-01" }]]);
    unmount(view);
  });

  it("keeps the filter card when the run fails", async () => {
    vi.mocked(api.report).mockClear();
    vi.mocked(api.report).mockRejectedValueOnce(new Error("Set the period"));
    handed.controls = {};
    const { target, view } = await render(meta);
    expect(showError).toHaveBeenCalled();
    expect(target.querySelector(".card.filters")).not.toBeNull();
    expect(handed.controls.from_date.value).toBe("2026-11-01");
    unmount(view);
  });
});

describe("ReportView drill-down", () => {
  const filters = [
    { fieldname: "group_by", fieldtype: "Select", options: "Risk Band\nAge Range", default: "Risk Band" },
    { fieldname: "risk_band", fieldtype: "Select", options: "\n1\n6" },
    { fieldname: "store", fieldtype: "Data" },
  ];
  const columns = [{ fieldname: "group", label: "Group", fieldtype: "Data" }];

  it("reopens the report with a row's drill over the current filters, through the URL", async () => {
    page.url = new URL("http://localhost/app/report/Rates?store=Centro");
    vi.mocked(goto).mockClear();
    const rows = [{ group: "Band 6", drill: { risk_band: "6", group_by: "Age Range" } }, { group: "Other" }];
    const { view } = await render({ label: "Rates", filters }, { columns, rows, totals: { group: "All" } });
    expect(handed.grid.reportTotals).toEqual({ group: "All" });
    expect(handed.grid.rowclickable(rows[0])).toBe(true);
    expect(handed.grid.rowclickable(rows[1])).toBe(false);
    handed.grid.onrowclick(rows[0]);
    expect(goto).toHaveBeenCalledWith("/app/report/Balances?group_by=Age+Range&risk_band=6&store=Centro", { noScroll: true });
    unmount(view);
    page.url = new URL("http://localhost/app/report/Balances");
  });

  it("drills from a chart label, and gives a grid without drills no row click", async () => {
    vi.mocked(goto).mockClear();
    handed.charts = [];
    const chart = { type: "bar", labels: ["Band 1", "Band 6"], datasets: [{ name: "Rate", values: [3, 28] }], drill: [null, { risk_band: "6" }] };
    const { view } = await render({ label: "Rates", filters }, { columns, rows: [{ group: "Band 1" }], chart });
    expect(handed.grid.onrowclick).toBeUndefined();
    const c = handed.charts.at(-1);
    expect([c.pickable(0), c.pickable(1)]).toEqual([false, true]);
    c.onpick(1);
    expect(goto).toHaveBeenCalledWith("/app/report/Balances?group_by=Risk+Band&risk_band=6", { noScroll: true });
    unmount(view);
  });

  it("drills from a heatmap's cell, by row and column", async () => {
    vi.mocked(goto).mockClear();
    handed.charts = [];
    const chart = { type: "heatmap", labels: ["08", "09"], datasets: [{ name: "Sun", values: [1, 2] }, { name: "Mon", values: [3, 4] }],
      drill: [[null, { store: "S9" }], [{ risk_band: "6" }]] };
    const { view } = await render({ label: "Rates", filters }, { columns, rows: [], chart });
    const c = handed.charts.at(-1);
    // cell k is row k / 2, column k % 2; a missing entry takes no click
    expect([0, 1, 2, 3].map(c.pickable)).toEqual([false, true, true, false]);
    c.onpick(2);
    expect(goto).toHaveBeenCalledWith("/app/report/Balances?group_by=Risk+Band&risk_band=6", { noScroll: true });
    unmount(view);
  });

  it("gives a chart without drills no click", async () => {
    handed.charts = [];
    const bar = { type: "bar", labels: ["a"], datasets: [{ name: "A", values: [1] }] };
    const { view } = await render({ label: "Rates", filters }, { columns, rows: [], chart: bar });
    expect(handed.charts.at(-1).onpick).toBeUndefined();
    unmount(view);
  });
});
