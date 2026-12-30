import { flushSync, mount, unmount } from "svelte";
import { afterEach, describe, expect, it, vi } from "vitest";

// The header's actions: one button highlighted beside Save, and all of them in one block (#208).
const h = vi.hoisted(() => ({ refresh: (_frm: any): any => {}, perm: undefined as Record<string, boolean> | undefined }));
vi.mock("$app/state", () => ({ page: { params: {}, url: new URL("http://x/app/invoice/INV-1"), state: {} } }));
vi.mock("$app/navigation", () => ({ goto: vi.fn(), beforeNavigate: () => {} }));
vi.mock("$lib/events", () => ({ subscribe: () => () => {} }));
vi.mock("$lib/boot.svelte", () => ({ __: (s: string) => s, boot: { data: { user: "ann", doctypes: {}, workspaces: [] } }, currentWsPrefix: () => "/app" }));
vi.mock("$lib/api", () => ({ api: { getSingle: async () => ({ doctype: "Invoice Settings", id: "singleton", ...(h.perm && { _perm: h.perm }) }) } }));
vi.mock("$lib/meta", async (orig) => ({
  ...(await orig<any>()),
  getMeta: async () => ({
    doctype: { name: "Invoice Settings", label: "Invoice Settings", isSingle: true, formApps: [], fields: [{ fieldname: "title", fieldtype: "Data", label: "Title" }] },
    children: {}, permissions: { read: true, write: true },
  }),
}));

import FormView from "./FormView.svelte";
import { registerForm } from "$lib/form.svelte";

registerForm("Invoice Settings", { refresh: (f: any) => h.refresh(f) });

let close: () => void = () => {};
async function open(refresh: (frm: any) => any) {
  h.refresh = refresh;
  const target = document.createElement("div");
  document.body.append(target);
  const view = mount(FormView, { target, props: { doctype: "Invoice Settings", id: "singleton" } });
  close = () => { unmount(view); target.remove(); };
  for (let i = 0; i < 20; i++) await Promise.resolve();
  await new Promise((r) => setTimeout(r));
  flushSync();
  return target.querySelector(".page-head")!;
}
const labelled = (head: Element, text: string) => [...head.querySelectorAll("button")].find((b) => b.textContent!.includes(text))!;
afterEach(() => { close(); h.perm = undefined; });

describe("the header's actions", () => {
  it("highlights a single button beside Save, which stays", async () => {
    const run = vi.fn();
    const head = await open((f) => f.addButton("Confirm", run, { primary: true }).addButton("Link", () => {}, "Order"));
    const confirm = labelled(head, "Confirm");
    expect(confirm.classList.contains("primary")).toBe(true);
    expect(confirm.nextElementSibling).toBe(labelled(head, "Save"));
    confirm.click();
    expect(run).toHaveBeenCalledOnce();
  });

  it("leaves the other buttons as they were", async () => {
    const head = await open((f) => f.addButton("Check", () => {}).addButton("Link", () => {}, "Order").addButton("Open", () => {}, { group: "Files" }));
    for (const s of ["Check", "Order", "Files"]) expect(labelled(head, s).classList.contains("primary")).toBe(false);
  });

  it("highlights the menu of a primary button", async () => {
    const head = await open((f) => f.addButton("Unlink", () => {}, "Order").addButton("Link", () => {}, { group: "Order", primary: true }));
    expect(labelled(head, "Order").classList.contains("primary")).toBe(true);
  });

  it("keeps them in one block, apart from the title", async () => {
    const head = await open((f) => f.addButton("Check", () => {}).addButton("Link", () => {}, "Order"));
    const block = head.querySelector(".page-actions")!;
    for (const s of ["Check", "Order", "Save"]) expect(block.contains(labelled(head, s))).toBe(true);
    expect(block.querySelector("h1")).toBeNull();
  });

  it("has no Save on a document the user may not write (#211)", async () => {
    h.perm = { write: false };
    const head = await open(() => {});
    expect(labelled(head, "Save")).toBeUndefined();
  });
});
