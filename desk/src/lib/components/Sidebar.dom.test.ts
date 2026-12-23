import { flushSync, mount, unmount } from "svelte";
import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("$app/state", () => ({ page: { url: new URL("http://localhost/app/Sales") } }));
vi.mock("$app/navigation", () => ({ goto: vi.fn() }));
vi.mock("$lib/api", () => ({ api: {} }));

import { boot } from "$lib/boot.svelte";
import { panels } from "$lib/panels.svelte";
import Sidebar from "./Sidebar.svelte";

function render() {
  boot.data = {
    user: "ana@x.com",
    roles: [],
    doctypes: {},
    workspaces: [{
      name: "Sales",
      label: "Sales",
      sidebar: [
        { label: "Manual", route: "/docs/", icon: "book", newTab: true },
        { label: "Contracts", doctype: "Contract", icon: "file" },
      ],
    }],
  } as any;
  const target = document.createElement("div");
  document.body.appendChild(target);
  const view = mount(Sidebar, { target });
  flushSync();
  const link = (href: string) => target.querySelector(`nav a[href="${href}"]`)!;
  return { link, done: () => { unmount(view); target.remove(); } };
}

afterEach(() => { panels.sidebarCollapsed = false; });

describe("Sidebar items", () => {
  it("opens a newTab item in a new tab and says so", () => {
    const { link, done } = render();
    const a = link("/docs/");
    expect(a.getAttribute("target")).toBe("_blank");
    expect(a.getAttribute("rel")).toBe("noopener");
    expect(a.getAttribute("aria-label")).toBe("Manual (opens in a new tab)");
    expect(a.querySelector(".new-tab svg")).not.toBeNull();
    done();
  });

  it("leaves an item without newTab as it was", () => {
    const { link, done } = render();
    const a = link("/app/Sales/Contract");
    for (const k of ["target", "rel", "aria-label"]) expect(a.hasAttribute(k)).toBe(false);
    expect(a.querySelector(".new-tab")).toBeNull();
    done();
  });

  it("keeps the name and the tooltip in the collapsed rail", () => {
    panels.sidebarCollapsed = true;
    const { link, done } = render();
    expect(link("/docs/").getAttribute("title")).toBe("Manual");
    expect(link("/docs/").getAttribute("aria-label")).toBe("Manual (opens in a new tab)");
    done();
  });
});
