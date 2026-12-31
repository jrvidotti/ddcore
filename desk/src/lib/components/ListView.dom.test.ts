import { flushSync, mount, unmount } from "svelte";
import { describe, expect, it, vi } from "vitest";

const lists = vi.hoisted(() => ({ settings: {} as any, meta: {} as any }));

vi.mock("$lib/boot.svelte", () => ({ boot: { data: { user: { can: {} }, doctypes: [] } }, __: (s: string) => s, doctypeLabel: (s: string) => s }));
vi.mock("$lib/api", () => ({ api: { list: vi.fn(async () => ({ data: [], total: 0 })) } }));
vi.mock("$lib/meta", async (original) => ({ ...(await original<any>()), getMeta: vi.fn(async () => lists.meta) }));
vi.mock("$lib/ui.svelte", () => ({ showError: vi.fn(), toast: vi.fn(), confirm: vi.fn(), dialog: vi.fn() }));
vi.mock("$lib/events", () => ({ subscribe: () => () => {} }));
vi.mock("$app/state", () => ({ page: { url: new URL("http://localhost/app/Sales/Invoice"), state: {}, params: {} } }));
vi.mock("$app/navigation", () => ({ goto: vi.fn() }));
vi.mock("$lib/desk-sdk", () => ({ deskSDK: { listSettings: () => lists.settings } }));
vi.mock("./views/TableView.svelte", () => ({ default: () => {} }));
const controls = vi.hoisted(() => ({}) as Record<string, any>);
vi.mock("$lib/controls/Control.svelte", () => ({ default: (_: any, props: any) => { controls[props.field.fieldname] = props; } }));

import { goto } from "$app/navigation";
import ListView from "./ListView.svelte";

describe("ListView", () => {
  it("hands each standard filter the query of filterQueries, and none to the others", async () => {
    const query = () => ({ filters: { is_head_office: 1 } });
    lists.settings = { filtersCollapsed: false, filterQueries: { supplier: query } };
    lists.meta = {
      children: {}, permissions: {}, perm: {},
      doctype: {
        name: "Invoice",
        fields: [
          { fieldname: "supplier", fieldtype: "Link", options: "Company", label: "Supplier", inStandardFilter: true },
          { fieldname: "store", fieldtype: "Link", options: "Store", label: "Store", inStandardFilter: true },
        ],
      },
    };
    const view = mount(ListView, { target: document.createElement("div"), props: { doctype: "Invoice" } });
    await vi.waitFor(() => { flushSync(); expect(controls.store).toBeTruthy(); });
    expect(controls.supplier.query).toBe(query);
    expect(controls.store.query).toBeUndefined();
    unmount(view);
  });

  it("gives a Check filter its third state, no filter", async () => {
    lists.settings = { filtersCollapsed: false };
    lists.meta = {
      children: {}, permissions: {}, perm: {},
      doctype: { name: "Invoice", fields: [{ fieldname: "paid", fieldtype: "Check", label: "Paid", inStandardFilter: true }] },
    };
    const view = mount(ListView, { target: document.createElement("div"), props: { doctype: "Invoice" } });
    await vi.waitFor(() => { flushSync(); expect(controls.paid).toBeTruthy(); });
    expect(controls.paid.triState).toBe(true);
    const search = () => new URL(String(vi.mocked(goto).mock.lastCall![0]), "http://localhost").searchParams;
    controls.paid.onchange(false);
    expect(search().get("paid")).toBe("false");
    controls.paid.onchange(null);
    expect(search().has("paid")).toBe(false);
    unmount(view);
  });
});
