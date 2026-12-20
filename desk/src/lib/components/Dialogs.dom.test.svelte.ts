import { flushSync, mount, tick, unmount } from "svelte";
import { afterEach, describe, expect, it, vi } from "vitest";

const linkSearch = vi.fn(async (..._: any[]) => [{ id: "red" }, { id: "blue" }]);
const meta = vi.fn(async (name: string) => ({
  doctype: { name, fields: name === "Note Tag" ? [{ fieldname: "tag", fieldtype: "Link", options: "Tag" }] : [] }, children: {}, permissions: {},
}));
vi.mock("$lib/api", () => ({ api: { linkSearch: (...a: any[]) => linkSearch(...a), meta: (n: string) => meta(n) } }));
vi.mock("$app/state", () => ({ page: { params: {} } }));
vi.mock("$lib/boot.svelte", () => ({ __: (s: string) => s, boot: { data: { doctypes: {} } } }));
vi.mock("$lib/titles.svelte", () => ({ getLinkTitle: () => "", setLinkTitle: vi.fn() }));
const shown: any[] = [];
vi.mock("$lib/ui.svelte", async (orig) => ({ ...(await orig<any>()), showError: (e: any) => shown.push(e) }));

import Dialogs from "./Dialogs.svelte";
import { dialog, ui } from "$lib/ui.svelte";

// jsdom has no ResizeObserver, which the dropdown's positioning watches
globalThis.ResizeObserver ||= class { observe() {} unobserve() {} disconnect() {} } as any;

function setup(spec: any) {
  const target = document.createElement("div");
  document.body.append(target);
  const view = mount(Dialogs, { target });
  const d = dialog(spec);
  d.show();
  flushSync();
  const buttons = () => [...target.querySelectorAll<HTMLButtonElement>(".foot button")];
  const labels = () => buttons().map((b) => b.textContent?.trim());
  const button = (label: string) => buttons().find((b) => b.textContent?.trim() === label)!;
  return { target, d, buttons, labels, button, done: () => { unmount(view); target.remove(); } };
}

afterEach(() => { ui.dialogs.splice(0); shown.length = 0; linkSearch.mockClear(); });

describe("dialog actions", () => {
  const fields = [{ fieldname: "link", fieldtype: "Data", label: "Payment Link", reqd: true }];

  it("renders the actions in order, between Cancel and the primary button, with their icons", () => {
    const t = setup({
      title: "Payment Link", fields, primaryLabel: "Copy Link", primaryAction: vi.fn(),
      actions: [{ label: "Send by WhatsApp", icon: "message-circle", action: vi.fn() }, { label: "Send by Email", action: vi.fn() }],
    });
    expect(t.labels()).toEqual(["Cancel", "Send by WhatsApp", "Send by Email", "Copy Link"]);
    expect(t.button("Send by WhatsApp").querySelector("svg")).not.toBeNull();
    expect(t.button("Send by Email").querySelector("svg")).toBeNull();
    expect(t.button("Send by WhatsApp").classList.contains("primary")).toBe(false);
    expect(t.button("Send by WhatsApp").classList.contains("danger")).toBe(false);
    t.done();
  });

  it("runs an action with the values and the dialog, leaves it open, and skips the reqd check", async () => {
    const action = vi.fn();
    const t = setup({ title: "Payment Link", fields, values: { link: "" }, actions: [{ label: "Send", action }] });
    t.d.setValue("link", "");
    t.button("Send").click();
    await tick();
    expect(action).toHaveBeenCalledOnce();
    expect(action.mock.calls[0][0]).toEqual({ link: "" });
    expect(action.mock.calls[0][1].id).toBe(t.d.id);
    expect(ui.dialogs).toHaveLength(1);
    expect(shown).toEqual([]);
    t.done();
  });

  it("disables every action button while an async action runs, and shows its error", async () => {
    let fail!: (e: Error) => void;
    const t = setup({
      title: "Payment Link", fields, primaryLabel: "Copy Link", primaryAction: vi.fn(), dangerLabel: "Revoke", dangerAction: vi.fn(),
      actions: [{ label: "Send", action: () => new Promise((_, reject) => (fail = reject)) }],
    });
    t.button("Send").click();
    flushSync();
    expect(["Send", "Copy Link", "Revoke"].map((l) => t.button(l).disabled)).toEqual([true, true, true]);
    fail(new Error("no phone"));
    await new Promise((r) => setTimeout(r));
    flushSync();
    expect(shown).toEqual([expect.objectContaining({ message: "no phone" })]);
    expect(["Send", "Copy Link", "Revoke"].map((l) => t.button(l).disabled)).toEqual([false, false, false]);
    t.done();
  });

  it("has no extra buttons without actions", () => {
    const t = setup({ title: "Payment Link", fields, primaryLabel: "Copy Link" });
    expect(t.labels()).toEqual(["Cancel", "Copy Link"]);
    t.done();
  });
});

describe("dialog queries (#193)", () => {
  const fields = [
    { fieldname: "level", fieldtype: "Data", label: "Level" },
    { fieldname: "parent", fieldtype: "Link", label: "Classification", options: "Product Category" },
  ];
  const search = (t: ReturnType<typeof setup>, type: string) => {
    const el = t.target.querySelector(`[data-fieldtype="${type}"]`)!;
    const input = el instanceof HTMLInputElement ? el : el.querySelector("input")!;
    input.dispatchEvent(new FocusEvent("focus"));
  };
  const filters = () => linkSearch.mock.lastCall?.[2];

  it("filters a Link, reading the dialog's values again at each search", () => {
    const t = setup({ title: "Register Group", fields, values: { level: "Classification" } });
    t.d.setQuery("parent", (values: any) => ({ filters: { level: values.level, active: 1 } }));
    search(t, "Link");
    expect(linkSearch.mock.lastCall?.[0]).toBe("Product Category");
    expect(filters()).toEqual({ level: "Classification", active: 1 });
    t.d.setValue("level", "Group");
    flushSync();
    search(t, "Link");
    expect(filters()).toEqual({ level: "Group", active: 1 });
    t.done();
  });

  it("takes a query set before the dialog is shown, and keeps it when shown again", () => {
    const t = setup({ title: "Other" });
    const d = dialog({ title: "Register Group", fields: fields as any });
    d.setQuery("parent", () => ({ filters: [["active", "=", 1]] }));
    for (let i = 0; i < 2; i++) {
      linkSearch.mockClear();
      d.show();
      flushSync();
      search(t, "Link");
      expect(filters()).toEqual([["active", "=", 1]]);
      d.hide();
      flushSync();
    }
    t.done();
  });

  it("leaves a Link without a query unfiltered", () => {
    const t = setup({ title: "Register Group", fields });
    search(t, "Link");
    expect(linkSearch).toHaveBeenCalledOnce();
    expect(filters()).toBeUndefined();
    t.done();
  });

  it("filters a Table MultiSelect, whose child the dialog has no parent DocType to read from", async () => {
    const t = setup({ title: "Tags", fields: [{ fieldname: "tags", fieldtype: "Table MultiSelect", label: "Tags", options: "Note Tag" }] });
    t.d.setQuery("tags", () => ({ filters: { active: 1 } }));
    await vi.waitFor(() => {
      search(t, "Table MultiSelect");
      expect(linkSearch).toHaveBeenCalled();
    });
    expect(linkSearch.mock.lastCall?.[0]).toBe("Tag");
    expect(filters()).toEqual({ active: 1 });
    t.done();
  });

  it("refuses an emptied Table MultiSelect that is required", async () => {
    const primaryAction = vi.fn();
    const t = setup({
      title: "Tags", primaryLabel: "Save", primaryAction, values: { tags: [] },
      fields: [{ fieldname: "tags", fieldtype: "Table MultiSelect", label: "Tags", options: "Note Tag", reqd: true }],
    });
    t.button("Save").click();
    await tick();
    expect(primaryAction).not.toHaveBeenCalled();
    expect(shown).toHaveLength(1);
    t.done();
  });
});
