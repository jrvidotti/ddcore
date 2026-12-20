import { flushSync, mount, unmount } from "svelte";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// A tool Single used as an editor (#194): the prompt on leaving and the draft
// its script opts into with frm.markClean.
const h = vi.hoisted(() => ({
  guard: null as null | ((nav: any) => void),
  goto: vi.fn(async (..._: any[]) => {}),
  dialog: vi.fn((..._: any[]) => ({ show: vi.fn(), hide: vi.fn() })),
  confirm: vi.fn(async (..._: any[]) => true),
  toast: vi.fn(),
  onload: (_frm: any): any => {},
}));
vi.mock("$app/state", () => ({ page: { params: {}, url: new URL("http://x/app/item-editor"), state: {} } }));
vi.mock("$app/navigation", () => ({ goto: h.goto, beforeNavigate: (fn: any) => { h.guard = fn; } }));
vi.mock("$lib/events", () => ({ subscribe: () => () => {} }));
vi.mock("$lib/boot.svelte", () => ({ __: (s: string) => s, boot: { data: { user: "ann", doctypes: {}, workspaces: [] } }, currentWsPrefix: () => "/app" }));
vi.mock("$lib/ui.svelte", async (orig) => ({ ...(await orig<any>()), dialog: h.dialog, confirm: h.confirm, toast: h.toast }));
vi.mock("$lib/api", () => ({ api: { getSingle: async () => ({ doctype: "Item Editor", id: "singleton", __islocal: true }) } }));
vi.mock("$lib/meta", async (orig) => ({
  ...(await orig<any>()),
  getMeta: async () => ({
    doctype: { name: "Item Editor", label: "Item Editor", isSingle: true, tool: true, formApps: [], fields: [{ fieldname: "title", fieldtype: "Data", label: "Title" }] },
    children: {}, permissions: { read: true },
  }),
}));

import FormView from "./FormView.svelte";
import { registerForm } from "$lib/form.svelte";
import { draftKey, readDraft } from "$lib/drafts";

registerForm("Item Editor", { onload: (f: any) => { frm = f; return h.onload(f); } });

const settle = async () => { for (let i = 0; i < 20; i++) await Promise.resolve(); await new Promise((r) => setTimeout(r)); flushSync(); };
const stored = (key: string) => readDraft(localStorage, draftKey("ann", "Item Editor", key))?.doc.title;

let frm: any;
let close: () => void = () => {};
async function open(onload: (frm: any) => any) {
  h.onload = onload;
  const target = document.createElement("div");
  document.body.append(target);
  const view = mount(FormView, { target, props: { doctype: "Item Editor", id: "singleton" } });
  close = () => { unmount(view); target.remove(); close = () => {}; };
  await settle();
  return target;
}
const load = (title: string, draftKey?: string) => (f: any) => { f.setValue("title", title); f.markClean({ draftKey }); };
/** types a title and leaves with the draft written, as a tab the phone dropped would */
async function typeAndDrop(title: string) { frm.setValue("title", title); flushSync(); close(); await settle(); }
const leave = (to = "/app/other") => { const nav = { type: "link", from: { url: new URL("http://x/app/item-editor") }, to: { url: new URL(to, "http://x") }, cancel: vi.fn() }; h.guard!(nav); return nav; };

beforeEach(() => {
  localStorage.clear();
});
afterEach(() => { close(); vi.clearAllMocks(); });

describe("a tool Single on leaving", () => {
  it("asks nothing and keeps nothing without markClean", async () => {
    await open((f) => f.setValue("title", "loaded"));
    frm.setValue("title", "typed");
    expect(leave().cancel).not.toHaveBeenCalled();
    close();
    expect(localStorage.length).toBe(0);
  });

  it("warns that the changes will be lost when there is no draft key", async () => {
    const target = await open(load("loaded"));
    expect(leave().cancel).not.toHaveBeenCalled();
    expect(target.textContent).not.toContain("Not saved");

    frm.setValue("title", "typed");
    flushSync();
    expect(target.textContent).toContain("Not saved");
    expect(leave().cancel).toHaveBeenCalledOnce();
    expect(h.dialog.mock.calls[0][0].message).toBe("Leave without saving? Your changes will be lost.");
    expect(h.dialog.mock.calls[0][0].dangerLabel).toBeUndefined();
    expect(localStorage.length).toBe(0);

    frm.markClean(); // the doc did not change, yet the form has to show it is clean
    flushSync();
    expect(target.textContent).not.toContain("Not saved");
    expect(leave().cancel).not.toHaveBeenCalled();
  });

  it("does not ask when only the tab of the form changes", async () => {
    await open(load("loaded"));
    frm.setValue("title", "typed");
    expect(leave("/app/item-editor?tab=More").cancel).not.toHaveBeenCalled();
  });

  it("keeps the draft under its key and offers to discard it", async () => {
    await open(load("loaded", "ITEM-1"));
    frm.setValue("title", "typed");
    expect(leave().cancel).toHaveBeenCalledOnce();
    expect(h.dialog.mock.calls[0][0].message).toBe("Leave without saving? Your changes are kept as a draft.");
    expect(stored("ITEM-1")).toBe("typed");
    await h.dialog.mock.calls[0][0].dangerAction();
    expect(frm.doc.title).toBe("loaded");
    expect(stored("ITEM-1")).toBeUndefined();
  });
});

describe("a tool Single's draft", () => {
  it("comes back for the same key and not for another", async () => {
    await open(load("loaded", "ITEM-1"));
    await typeAndDrop("typed");

    await open(load("second", "ITEM-2"));
    expect(frm.doc.title).toBe("second");
    close();

    await open(load("loaded", "ITEM-1"));
    expect(frm.doc.title).toBe("typed");
    expect(frm.isDirty).toBe(true);
    expect(h.confirm).not.toHaveBeenCalled();
  });

  it("asks when the content it was made over has changed", async () => {
    await open(load("loaded", "ITEM-1"));
    await typeAndDrop("typed");

    h.confirm.mockResolvedValueOnce(false);
    await open(load("newer", "ITEM-1"));
    expect(h.confirm).toHaveBeenCalledOnce();
    expect(frm.doc.title).toBe("newer");
    expect(stored("ITEM-1")).toBeUndefined();
  });

  it("comes back when the script loads after the form is on screen", async () => {
    await open(load("loaded", "ITEM-1"));
    await typeAndDrop("typed");

    await open(() => {});
    load("loaded", "ITEM-1")(frm);
    await settle();
    expect(frm.doc.title).toBe("typed");
  });

  it("is dropped by the save, also when the record got its id from it", async () => {
    await open(load("", "new"));
    frm.setValue("title", "typed");
    leave();
    expect(stored("new")).toBe("typed");
    frm.markClean({ draftKey: "ITEM-9" });
    expect(stored("new")).toBeUndefined();
    await settle();
    expect(frm.doc.title).toBe("typed");
    expect(frm.isDirty).toBe(false);
    expect(localStorage.length).toBe(0);
  });

  it("is dropped by a save that answers after the reader left", async () => {
    await open(load("loaded", "ITEM-1"));
    const f = frm;
    await typeAndDrop("typed");
    expect(stored("ITEM-1")).toBe("typed");
    f.markClean();
    expect(stored("ITEM-1")).toBeUndefined();
  });
});
