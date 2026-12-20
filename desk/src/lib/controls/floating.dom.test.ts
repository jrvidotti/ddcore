import { afterEach, describe, expect, it, vi } from "vitest";
import { anchored, dismiss } from "./floating";

const cleanups: (() => void)[] = [];
afterEach(() => cleanups.splice(0).forEach((fn) => fn()));

function setup(onclose: ((e: Event) => void) | null) {
  const node = document.createElement("div");
  const inside = document.createElement("button");
  const outside = document.createElement("button");
  node.append(inside);
  document.body.append(node, outside);
  const action = dismiss(node, onclose);
  cleanups.push(() => { action.destroy(); node.remove(); outside.remove(); });
  return { node, inside, outside, action };
}

const press = (el: Element) => el.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true }));
const escape = (el: Element) => el.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));

describe("dismiss", () => {
  it("closes on a pointer press outside the node, not on one inside it", () => {
    const onclose = vi.fn();
    const t = setup(onclose);
    press(t.inside);
    press(t.node);
    expect(onclose).not.toHaveBeenCalled();
    press(t.outside);
    expect(onclose).toHaveBeenCalledTimes(1);
  });

  it("closes on Escape and swallows it when it comes from inside the node", () => {
    const onclose = vi.fn();
    const t = setup(onclose);
    const seen = vi.fn();
    window.addEventListener("keydown", seen);
    cleanups.push(() => window.removeEventListener("keydown", seen));
    escape(t.inside);
    expect(onclose).toHaveBeenCalledTimes(1);
    expect(seen).not.toHaveBeenCalled();
    escape(t.outside);
    expect(onclose).toHaveBeenCalledTimes(2);
    expect(seen).toHaveBeenCalledTimes(1);
  });

  it("ignores other keys", () => {
    const onclose = vi.fn();
    const t = setup(onclose);
    t.inside.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
    expect(onclose).not.toHaveBeenCalled();
  });

  it("does nothing, and lets Escape through, while the handler is null", () => {
    const t = setup(null);
    const seen = vi.fn();
    window.addEventListener("keydown", seen);
    cleanups.push(() => window.removeEventListener("keydown", seen));
    press(t.outside);
    escape(t.inside);
    expect(seen).toHaveBeenCalledTimes(1);
  });

  it("listens only while there is a handler", () => {
    const add = vi.spyOn(window, "addEventListener");
    const remove = vi.spyOn(window, "removeEventListener");
    const t = setup(null);
    expect(add).not.toHaveBeenCalled();
    t.action.update(vi.fn());
    expect(add).toHaveBeenCalledTimes(2);
    t.action.update(null);
    expect(remove).toHaveBeenCalledTimes(2);
    add.mockRestore();
    remove.mockRestore();
  });

  it("follows a new handler, and stops listening once destroyed", () => {
    const first = vi.fn();
    const second = vi.fn();
    const t = setup(first);
    t.action.update(second);
    press(t.outside);
    expect(first).not.toHaveBeenCalled();
    expect(second).toHaveBeenCalledTimes(1);
    t.action.destroy();
    press(t.outside);
    escape(t.inside);
    expect(second).toHaveBeenCalledTimes(1);
  });
});

// Safari on iOS pans the page when its keyboard opens: rects are then measured from what is visible, while
// `position:fixed` still counts from the layout viewport, `offsetTop` above it. Elsewhere the two agree.
describe("anchored", () => {
  function phone(opts: { rectsFromVisible: boolean }) {
    const vv = Object.assign(new EventTarget(), { offsetTop: 0, height: 714 });
    vi.stubGlobal("visualViewport", vv);
    vi.stubGlobal("innerHeight", 714);
    vi.stubGlobal("ResizeObserver", class { observe() {} disconnect() {} });
    cleanups.push(() => vi.unstubAllGlobals());
    const page = { anchorTop: 612 }; // from the layout viewport's top
    const origin = () => (opts.rectsFromVisible ? -vv.offsetTop : 0);
    const rect = (top: number, height: number) => ({ left: 16, top, width: 368, height, bottom: top + height, right: 384 }) as DOMRect;
    const anchor = document.createElement("div"), node = document.createElement("div");
    document.body.append(anchor, node);
    cleanups.push(() => { anchor.remove(); node.remove(); });
    anchor.getBoundingClientRect = () => rect(origin() + page.anchorTop, 32);
    node.getBoundingClientRect = () => ({ ...rect(origin() + (parseFloat(node.style.top) || 0), 30), left: parseFloat(node.style.left) || 0 });
    Object.defineProperty(node, "scrollHeight", { value: 30 });
    const action = anchored(node, { anchor, matchWidth: true, gap: 2 });
    cleanups.push(() => action.destroy());
    const keyboard = () => { page.anchorTop = 506; vv.offsetTop = 330; vv.height = 384; };
    /** From the bottom of the field to the top of the list, as the reader sees them. */
    const distance = () => node.getBoundingClientRect().top - anchor.getBoundingClientRect().bottom;
    return { vv, node, action, anchor, keyboard, distance };
  }

  it.each([true, false])("stays with its field once the keyboard pans the page (rects from the visible part: %s)", (rectsFromVisible) => {
    const t = phone({ rectsFromVisible });
    t.keyboard();
    t.action.update({ anchor: t.anchor, matchWidth: true, gap: 2, content: 1 });
    expect(t.node.dataset.placement).toBe("below");
    expect(t.distance()).toBe(2);
  });

  it.each(["scroll", "resize"])("follows a %s of the visible part, which the window does not announce", (type) => {
    const t = phone({ rectsFromVisible: true });
    t.keyboard();
    t.vv.dispatchEvent(new Event(type));
    expect(t.distance()).toBe(2);
    t.action.destroy();
    const top = t.node.style.top;
    t.vv.offsetTop = 100;
    t.vv.dispatchEvent(new Event(type));
    expect(t.node.style.top).toBe(top);
  });
});
