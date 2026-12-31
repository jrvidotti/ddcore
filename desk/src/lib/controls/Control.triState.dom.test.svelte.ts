import { flushSync, mount, unmount } from "svelte";
import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("$lib/api", () => ({ api: {} }));
vi.mock("$lib/boot.svelte", () => ({
  __: (s: string) => s,
  boot: { data: { lang: "en", doctypes: {}, site: { currency: "USD", timezone: "UTC" } } },
}));
vi.mock("$lib/titles.svelte", () => ({ getLinkTitle: () => "", setLinkTitle: vi.fn() }));
vi.mock("$lib/ui.svelte", () => ({ showError: vi.fn(), confirm: vi.fn(), dialog: vi.fn() }));

import Control from "./Control.svelte";

const field = { fieldname: "is_supplier", fieldtype: "Check", label: "Is supplier" };
let view: any;
afterEach(() => { if (view) unmount(view); view = undefined; });

function render(value: any, triState: boolean) {
  const target = document.createElement("div");
  document.body.append(target);
  const props = $state({ field, value, triState, onchange: (v: any) => { props.value = v; } });
  view = mount(Control, { target, props });
  flushSync();
  const box = target.querySelector<HTMLInputElement>('input[type="checkbox"]')!;
  return {
    props, box,
    click: () => { box.click(); flushSync(); },
    label: () => target.querySelector("label")!.textContent!.replace(/\s+/g, " ").trim(),
  };
}

describe("a Check used as a filter", () => {
  it("goes from no filter to yes, to no, and back to no filter", () => {
    const c = render(undefined, true);
    const seen = [];
    for (let i = 0; i < 4; i++) { c.click(); seen.push([c.props.value, c.box.checked]); }
    expect(seen).toEqual([[true, true], [false, false], [null, false], [true, true]]);
  });

  it("tells no filter and no apart", () => {
    const c = render(undefined, true);
    expect([c.label(), c.box.classList.contains("no")]).toEqual(["Is supplier", false]);
    c.click();
    expect([c.label(), c.box.classList.contains("no")]).toEqual(["Is supplier: Yes", false]);
    c.click();
    expect([c.label(), c.box.classList.contains("no")]).toEqual(["Is supplier: No", true]);
  });

  it("reads a 0 or 1 default as no or yes", () => {
    expect(render(0, true).label()).toBe("Is supplier: No");
    unmount(view);
    expect(render(1, true).label()).toBe("Is supplier: Yes");
  });

  it("keeps two states anywhere else", () => {
    const c = render(undefined, false);
    c.click(); c.click();
    expect(c.props.value).toBe(false);
    expect([c.label(), c.box.classList.contains("no")]).toEqual(["Is supplier", false]);
    c.click();
    expect(c.props.value).toBe(true);
  });
});
