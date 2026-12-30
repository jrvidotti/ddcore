import { describe, expect, it, vi } from "vitest";
import { FormController } from "./form.svelte";
import type { Meta } from "./meta";

vi.mock("./api", () => ({ api: {} }));
vi.mock("./ui.svelte", () => ({ toast: vi.fn(), showError: vi.fn(), ui: { busy: 0 } }));
vi.mock("./boot.svelte", () => ({ __: (s: string) => s }));
vi.mock("$app/navigation", () => ({ goto: vi.fn() }));

const meta = (permissions: Record<string, boolean>) =>
  ({ doctype: { name: "Bank", label: "Bank", fields: [{ fieldname: "code", fieldtype: "Data" }], formApps: [] }, permissions }) as unknown as Meta;

describe("a form without write permission", () => {
  it("keeps a saved document read-only", () => {
    const frm = new FormController(meta({ read: true, write: false, create: false }), { doctype: "Bank", id: "B-1", code: "001" });
    expect(frm.readOnly).toBe(true);
    expect(frm.isFieldEditable(frm.meta.doctype.fields[0])).toBe(false);
  });
  it("still fills a new document the user may create", () => {
    const frm = new FormController(meta({ read: true, write: false, create: true }), { doctype: "Bank", __islocal: true });
    expect(frm.readOnly).toBe(false);
    expect(frm.isFieldEditable(frm.meta.doctype.fields[0])).toBe(true);
  });
  it("edits a saved document with write", () => {
    const frm = new FormController(meta({ read: true, write: true }), { doctype: "Bank", id: "B-1" });
    expect(frm.readOnly).toBe(false);
    expect(frm.isFieldEditable(frm.meta.doctype.fields[0])).toBe(true);
  });
});

// The server answers a document with the permissions on it (`_perm`), which a controller's
// hasPermission or a share may make other than the DocType's (#211).
describe("a document with permissions of its own", () => {
  const all = { read: true, write: true, create: true, delete: true, export: true };
  const code = (frm: FormController) => frm.isFieldEditable(frm.meta.doctype.fields[0]);

  it("is read-only when write is denied on it", async () => {
    const frm = new FormController(meta(all), { doctype: "Bank", id: "B-1", _perm: { write: false, delete: false } });
    expect(frm.readOnly).toBe(true);
    expect(code(frm)).toBe(false);
    expect(frm.perm).toEqual({ ...all, write: false, delete: false });
    expect(await frm.save()).toBe(false);
  });
  it("is editable when a share grants what the role does not", () => {
    const frm = new FormController(meta({ read: true, write: false }), { doctype: "Bank", id: "B-1", _perm: { write: true } });
    expect(frm.readOnly).toBe(false);
    expect(code(frm)).toBe(true);
  });
  it("leaves a new document with the DocType's", () => {
    const frm = new FormController(meta(all), { doctype: "Bank", id: "B-1-1", __islocal: true, _perm: { write: false, create: false } });
    expect(frm.perm).toEqual(all);
    expect(frm.readOnly).toBe(false);
  });
  it("follows each document loaded", () => {
    const frm = new FormController(meta(all), { doctype: "Bank", id: "B-1", _perm: { write: true } });
    frm.load({ doctype: "Bank", id: "B-1", _perm: { write: false } });
    expect(frm.readOnly).toBe(true);
    frm.load({ doctype: "Bank", id: "B-2" });
    expect(frm.readOnly).toBe(false);
  });
  it("keeps them out of the document, and through a discard", async () => {
    const frm = new FormController(meta(all), { doctype: "Bank", id: "B-1", code: "001", _perm: { write: true, delete: false } });
    expect(frm.isDirty).toBe(false);
    expect(frm.doc).toEqual({ doctype: "Bank", id: "B-1", code: "001" });
    expect(frm.saved).toEqual({ doctype: "Bank", id: "B-1", code: "001" });
    frm.setValue("code", "002");
    await frm.discardChanges();
    expect(frm.doc.code).toBe("001");
    expect(frm.perm.delete).toBe(false);
  });
});
