import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { FormController } from "./form.svelte";
import type { Meta } from "./meta";

const docMethod = vi.fn();
vi.mock("./events", () => ({ subscribe: vi.fn() }));
vi.mock("./api", () => ({ api: { docMethod: (...a: any[]) => docMethod(...a) } }));
vi.mock("./ui.svelte", () => ({ toast: vi.fn(), showError: vi.fn(), ui: { busy: 0 } }));
vi.mock("./boot.svelte", () => ({ __: (s: string) => s }));
vi.mock("$app/navigation", () => ({ goto: vi.fn() }));

const meta = {
  doctype: { name: "Plan", label: "Plan", formApps: [], fields: [] },
  permissions: { read: true, write: true },
} as unknown as Meta;

function form(refresh: (frm: FormController) => any) {
  const f = new FormController(meta, { doctype: "Plan", id: "P-1" });
  f.handlers = [{ refresh }];
  return f;
}

describe("frm.call during refresh (#192)", () => {
  let warn: ReturnType<typeof vi.spyOn>;
  beforeEach(() => {
    docMethod.mockReset().mockResolvedValue({ result: 1, doc: { doctype: "Plan", id: "P-1" } });
    warn = vi.spyOn(console, "warn").mockImplementation(() => {});
  });
  afterEach(() => warn.mockRestore());

  it("warns once per method when the call reloads", async () => {
    let left = 3; // stands in for the endless loop
    const f = form(async (frm) => { if (left-- > 0) await frm.call("summary"); });
    await f.runRefresh();
    expect(docMethod).toHaveBeenCalledTimes(3);
    expect(warn).toHaveBeenCalledTimes(1);
    expect(warn.mock.calls[0][0]).toContain('frm.call("summary")');
    expect(warn.mock.calls[0][0]).toContain("{ reload: false }");
  });

  it("warns when the refresh handler does not await the call", async () => {
    let first = true;
    const f = form((frm) => { if (first) { first = false; void frm.call("summary"); } });
    await f.runRefresh();
    expect(warn).toHaveBeenCalledTimes(1);
  });

  it("is quiet with { reload: false }", async () => {
    const f = form((frm) => frm.call("summary", {}, { reload: false }));
    await f.runRefresh();
    expect(docMethod).toHaveBeenCalledTimes(1);
    expect(warn).not.toHaveBeenCalled();
  });

  it("is quiet for a call made after refresh, as from a button", async () => {
    const f = form(() => {});
    await f.runRefresh();
    await f.call("summary");
    expect(warn).not.toHaveBeenCalled();
  });
});
