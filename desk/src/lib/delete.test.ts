import { beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({ docMethod: vi.fn(), confirm: vi.fn(async () => true), show: vi.fn(), dialog: vi.fn() }));
vi.mock("./boot.svelte", () => ({ __: (s: string) => s, boot: {} }));
vi.mock("./api", () => ({ api: { docMethod: mocks.docMethod } }));
vi.mock("./ui.svelte", () => ({
  confirm: mocks.confirm,
  dialog: mocks.dialog,
  escapeHtml: (s: unknown) => String(s).replace(/</g, "&lt;").replace(/>/g, "&gt;"),
}));

import { confirmDelete, deletePreviewHtml, sumPreviews, type DeletePreview } from "./delete";

const preview = (p: Partial<DeletePreview> = {}): DeletePreview => ({ id: "T1", deletes: [], clears: [], blockers: [], refusals: [], onTrash: false, ...p });
const __ = (s: string) => s;
const order = (count: number, ids: string[]) => ({ doctype: "Order", label: "Order", fieldname: "ticket", fieldLabel: "Ticket", count, ids });

beforeEach(() => {
  vi.clearAllMocks();
  mocks.dialog.mockReturnValue({ show: mocks.show, hide: vi.fn() });
});

describe("deletePreviewHtml", () => {
  it("is empty when nothing else is touched", () => {
    expect(deletePreviewHtml(preview(), true, __)).toBe("");
  });
  it("says what goes, what is emptied and what refuses, with ids escaped", () => {
    const html = deletePreviewHtml(preview({
      deletes: [{ doctype: "Message", label: "Message", count: 12 }],
      clears: [{ doctype: "Log", label: "Log", fieldname: "ref", fieldLabel: "Reference", count: 340 }],
      blockers: [order(7, ["<O1>", "O2"])],
      refusals: ["Cancel Invoice I1 before deleting"],
    }), true, __);
    for (const s of ["Message", "12", "Reference", "340", "&lt;O1&gt;, O2, …", "Cancel Invoice I1", "which refuses the delete"]) expect(html).toContain(s);
    expect(html).not.toContain("<O1>");
  });
});

describe("sumPreviews", () => {
  it("adds up the same field and keeps the sources as they were", () => {
    const a = preview({ blockers: [order(1, ["O1"])], refusals: ["x"] });
    const sum = sumPreviews([a, preview({ blockers: [order(2, ["O1", "O2"])], refusals: ["x"], onTrash: true })]);
    expect(sum.blockers).toEqual([order(3, ["O1", "O2"])]);
    expect(sum.refusals).toEqual(["x"]);
    expect(sum.onTrash).toBe(true);
    expect(a.blockers[0].count).toBe(1);
  });
});

describe("confirmDelete", () => {
  it("asks the plain question when nothing is touched, or the preview fails", async () => {
    mocks.docMethod.mockResolvedValueOnce(preview());
    expect(await confirmDelete("Ticket", ["T1"], "Delete T1?")).toBe(true);
    mocks.docMethod.mockRejectedValueOnce(new Error("offline"));
    await confirmDelete("Ticket", ["T1"], "Delete T1?");
    expect(mocks.confirm.mock.calls).toEqual([["Delete T1?", undefined, { destructive: true }], ["Delete T1?", undefined, { destructive: true }]]);
  });
  it("does not offer a delete that is certain to be refused", async () => {
    mocks.docMethod.mockResolvedValue(preview({ blockers: [order(1, ["O1"])] }));
    expect(await confirmDelete("Ticket", ["T1"], "Delete T1?")).toBe(false);
    expect(mocks.show).toHaveBeenCalled();
    expect(mocks.confirm).not.toHaveBeenCalled();
  });
  it("still offers it when an onTrash may lift the blocker, or others are selected", async () => {
    mocks.docMethod.mockResolvedValue(preview({ blockers: [order(1, ["O1"])], onTrash: true }));
    expect(await confirmDelete("Ticket", ["T1"], "Delete T1?")).toBe(true);
    mocks.docMethod.mockResolvedValue(preview({ blockers: [order(1, ["O1"])] }));
    expect(await confirmDelete("Ticket", ["T1", "T2"], "Delete 2?")).toBe(true);
    const [message, , opts] = mocks.confirm.mock.calls[1] as any[];
    expect(message).toContain("may refuse the delete");
    expect(opts).toEqual({ destructive: true, html: true });
  });
});
