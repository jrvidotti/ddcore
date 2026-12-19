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

const select = { fieldname: "applicable_for", fieldtype: "Select", label: "Applicable For", options: ["Task"], optionLabels: ["Assignment"] };

function emptyOption(field: any) {
  const target = document.createElement("div");
  const view = mount(Control, { target, props: { field, value: null, onchange: () => {} } });
  flushSync();
  const out = target.querySelector<HTMLOptionElement>('option[value=""]')?.textContent;
  unmount(view);
  return out;
}

describe("emptyLabel (#191)", () => {
  it("names the empty choice", () => {
    expect(emptyOption({ ...select, emptyLabel: "All DocTypes" })).toBe("All DocTypes");
  });
  it("leaves it blank by default", () => {
    expect(emptyOption(select)).toBe("");
  });
});
