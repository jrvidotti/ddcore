import { flushSync, mount, unmount } from "svelte";
import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("$app/state", () => ({ page: { url: new URL("http://localhost/app/Sales") } }));
vi.mock("$app/navigation", () => ({ goto: vi.fn() }));
vi.mock("$lib/api", () => ({ api: {} }));

import { boot } from "$lib/boot.svelte";
import { panels } from "$lib/panels.svelte";
import Sidebar from "./Sidebar.svelte";
import { deskLinkHref } from "./sidebar-workspace";

function render(deskLinks?: unknown[]) {
  boot.data = {
    deskLinks,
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
  const foot = () => [...target.querySelectorAll<HTMLAnchorElement>(".personal a")];
  return { link, foot, done: () => { unmount(view); target.remove(); } };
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

describe("The apps' links in the footer (desk.links)", () => {
  const support = { label: "Support", route: "/support", icon: "smartphone", newTab: true };

  it("come after Notifications and To-Do, in a new tab when they say so", () => {
    const { foot, done } = render([support, { label: "Contracts", doctype: "Contract" }]);
    expect(foot().map((a) => a.getAttribute("href"))).toEqual(["/app/notifications", "/app/todo", "/support", "/app/Sales/Contract"]);
    const [, , a, plain] = foot();
    expect(a.textContent!.trim()).toBe("Support");
    expect(a.getAttribute("target")).toBe("_blank");
    expect(a.getAttribute("rel")).toBe("noopener");
    expect(a.getAttribute("aria-label")).toBe("Support (opens in a new tab)");
    expect(a.querySelector(".new-tab svg")).not.toBeNull();
    expect(plain.hasAttribute("target")).toBe(false);
    done();
  });

  it("carry their name as a tooltip in the collapsed rail", () => {
    panels.sidebarCollapsed = true;
    const { foot, done } = render([support]);
    expect(foot()[2].getAttribute("title")).toBe("Support");
    done();
  });

  it("add nothing when no app declares one", () => {
    const { foot, done } = render();
    expect(foot()).toHaveLength(2);
    done();
  });
});

describe("deskLinkHref", () => {
  const workspaces = [{ name: "Sales", label: "Sales" }, { name: "Stock", label: "Stock", sidebar: [{ label: "Items", doctype: "Item" }, { label: "Balance", report: "Balance" }] }];

  it("opens a DocType or a report in the workspace that lists it, else in the open one", () => {
    expect(deskLinkHref({ label: "Items", doctype: "Item" }, workspaces, {}, "Sales")).toBe("/app/Stock/Item");
    expect(deskLinkHref({ label: "Balance", report: "Balance" }, workspaces, {}, "Sales")).toBe("/app/Stock/report/Balance");
    expect(deskLinkHref({ label: "Other", report: "Other" }, workspaces, {}, "Sales")).toBe("/app/Sales/report/Other");
    expect(deskLinkHref({ label: "Docs", route: "/docs/" }, [], {})).toBe("/docs/");
  });
});
