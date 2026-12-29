import { flushSync, mount, unmount } from "svelte";
import { describe, expect, it, vi } from "vitest";

vi.mock("$lib/api", () => ({ api: {} }));
vi.mock("$lib/boot.svelte", () => ({
  __: (s: string) => s,
  boot: { data: { lang: "en", doctypes: {}, site: { currency: "USD", timezone: "UTC" } } },
}));
vi.mock("$lib/titles.svelte", () => ({ getLinkTitle: () => "", setLinkTitle: vi.fn() }));
vi.mock("$lib/ui.svelte", () => ({ showError: vi.fn(), confirm: vi.fn(), dialog: vi.fn() }));

import Control from "./Control.svelte";

const field = { fieldname: "status", fieldtype: "Select", label: "Status", options: ["Draft", "Done"], optionLabels: ["Rascunho", "Feito"] };
const extraOptions = [{ value: "open", label: "Em aberto" }];

function shown(value: string) {
  const target = document.createElement("div");
  const view = mount(Control, { target, props: { field, value, extraOptions, onchange: () => {} } });
  flushSync();
  const select = target.querySelector("select")!;
  const out = { title: select.title, label: select.selectedOptions[0]?.textContent, times: [...select.options].filter((o) => o.value === value).length };
  unmount(view);
  return out;
}

describe("a Select's extra options", () => {
  it("shows the label of an extra option the list opens with, not its value", () => {
    expect(shown("open")).toEqual({ title: "Em aberto", label: "Em aberto", times: 1 });
  });
  it("tells the label of one of the field's options on hover", () => {
    expect(shown("Done")).toEqual({ title: "Feito", label: "Feito", times: 1 });
  });
  it("still shows a value that is in neither list", () => {
    expect(shown("retired")).toEqual({ title: "retired", label: "retired", times: 1 });
  });
});
