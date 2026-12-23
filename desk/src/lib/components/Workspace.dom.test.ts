import { flushSync, mount, unmount } from "svelte";
import { describe, expect, it, vi } from "vitest";

const values: Record<string, any> = {
  short: { value: 481506.93, formatted: "R$ 481.506,93" },
  long: { value: 226, formatted: "226 granted · 885 denied · 3170 pending" },
};

vi.mock("$lib/boot.svelte", () => ({
  boot: { data: { workspaces: [{ name: "Portal", numberCards: [{ name: "short", label: "Short" }, { name: "long", label: "Long" }] }, {
    name: "Links",
    shortcuts: [{ label: "Manual", route: "/docs/", newTab: true }, { label: "Tasks", doctype: "Task" }],
    links: [{ label: "Planning", items: [{ label: "Projects", doctype: "Project", newTab: true }, { label: "Notes", doctype: "Note" }] }],
  }] } },
  __: (s: string, args: any[] = []) => s.replace(/\{(\d+)\}/g, (_, i) => args[i]),
}));
vi.mock("$lib/api", () => ({
  api: { numberCard: vi.fn(async (_ws: string, card: string) => values[card]), chart: vi.fn() },
}));
vi.mock("$lib/routes", () => ({ seg: (s: string) => s, resolveWorkspace: (s: string) => s }));
vi.mock("./Chart.svelte", () => ({ default: () => {} }));
vi.mock("./Icon.svelte", () => ({
  default: (anchor: any, props: any) => {
    const i = document.createElement("i");
    i.dataset.icon = props.name;
    anchor.before(i);
  },
}));

import Workspace from "./Workspace.svelte";

describe("Workspace number cards", () => {
  it("shrinks a value that reads as a sentence, and only that one", async () => {
    const target = document.createElement("div");
    const view = mount(Workspace, { target, props: { name: "Portal" } });
    await vi.waitFor(() => {
      flushSync();
      expect(target.textContent).toContain("3170 pending");
    });
    const [short, long] = [...target.querySelectorAll(".ncard .v")];
    expect(short.classList.contains("long")).toBe(false);
    expect(long.classList.contains("long")).toBe(true);
    unmount(view);
  });
});

describe("Workspace links", () => {
  const render = () => {
    const target = document.createElement("div");
    const view = mount(Workspace, { target, props: { name: "Links" } });
    flushSync();
    return { target, done: () => unmount(view) };
  };
  const attrs = (a: Element) => ["href", "target", "rel", "aria-label"].map((k) => a.getAttribute(k));
  const icons = (a: Element) => [...a.querySelectorAll<HTMLElement>("[data-icon]")].map((i) => i.dataset.icon);

  it("opens a newTab shortcut in a new tab, with external-link in place of the chevron", () => {
    const { target, done } = render();
    const [manual, tasks] = [...target.querySelectorAll("a.sc")];
    expect(attrs(manual)).toEqual(["/docs/", "_blank", "noopener", "Manual (opens in a new tab)"]);
    expect(icons(manual)).toEqual(["circle", "external-link"]);
    expect(attrs(tasks)).toEqual(["/app/Links/Task", null, null, null]);
    expect(icons(tasks)).toEqual(["circle", "chevron-right"]);
    done();
  });

  it("opens a newTab item of a links group in a new tab, and only that one", () => {
    const { target, done } = render();
    const [projects, notes] = [...target.querySelectorAll(".links a")];
    expect(attrs(projects)).toEqual(["/app/Links/Project", "_blank", "noopener", "Projects (opens in a new tab)"]);
    expect(attrs(notes)).toEqual(["/app/Links/Note", null, null, null]);
    done();
  });
});
