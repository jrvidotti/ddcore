import { flushSync, mount, unmount } from "svelte";
import { describe, expect, it, vi } from "vitest";
import { setReloadError } from "$lib/reload-error.svelte";
import ReloadErrorBanner from "./ReloadErrorBanner.svelte";

vi.mock("$lib/boot.svelte", () => ({ __: (s: string) => s }));

describe("ReloadErrorBanner (#209)", () => {
  it("shows the refusal until a reload succeeds, and what to do about a version", () => {
    const target = document.createElement("div");
    const view = mount(ReloadErrorBanner, { target });
    const text = () => { flushSync(); return target.textContent || ""; };
    expect(text().trim()).toBe("");

    setReloadError({ error: "site requires ddcore >=0.35.7", version: true });
    expect(text()).toContain("site requires ddcore >=0.35.7");
    expect(text()).toContain("restart `ddcore dev`");

    setReloadError({ error: "Unexpected token" });
    expect(text()).toContain("Unexpected token");
    expect(text()).not.toContain("restart `ddcore dev`");

    setReloadError(undefined); // the hello of a server with nothing refused
    expect(text().trim()).toBe("");
    unmount(view);
  });
});
