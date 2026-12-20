// Panels that hang off a control (the Link typeahead, the date and month
// pickers) used to be `position:absolute` inside the control. Any scrolling
// ancestor — a grid's card, a dialog's body — clipped them. They are now
// placed against the viewport, which nothing clips.

export interface AnchorRect {
  left: number;
  top: number;
  width: number;
  height: number;
}

export interface AnchoredOptions {
  anchor: AnchorRect;
  panel: { width: number; height: number };
  /** The part of the viewport the reader sees; `top` is where it starts, when an on-screen keyboard panned the page. */
  viewport: { width: number; height: number; top?: number };
  /** Which edge of the panel lines up with the anchor's. Default "start". */
  align?: "start" | "end";
  /** Never narrower than the anchor; wider when the content asks for it (the Link typeahead does). */
  matchWidth?: boolean;
  /** Space between anchor and panel. */
  gap?: number;
  /** Space kept between the panel and the edges of the viewport. */
  margin?: number;
}

export interface AnchoredPosition {
  left: number;
  top: number;
  width: number;
  maxHeight: number;
  placement: "below" | "above";
}

export function computeAnchoredPosition(opts: AnchoredOptions): AnchoredPosition {
  const { anchor, panel, viewport } = opts;
  const gap = opts.gap ?? 4;
  const margin = opts.margin ?? 8;
  const visibleTop = viewport.top ?? 0;

  const roomBelow = visibleTop + viewport.height - (anchor.top + anchor.height) - gap - margin;
  const roomAbove = anchor.top - visibleTop - gap - margin;
  const placement = panel.height <= roomBelow || roomBelow >= roomAbove ? "below" : "above";

  const width = opts.matchWidth
    ? Math.min(Math.max(anchor.width, panel.width), viewport.width - 2 * margin)
    : panel.width;
  const wanted = opts.align === "end" ? anchor.left + anchor.width - width : anchor.left;
  const left = Math.max(margin, Math.min(wanted, viewport.width - width - margin));

  const maxHeight = Math.max(0, placement === "below" ? roomBelow : roomAbove);
  const height = Math.min(panel.height, maxHeight);
  const top = placement === "below"
    ? anchor.top + anchor.height + gap
    : Math.max(visibleTop + margin, anchor.top - gap - height);

  return { left, top, width, maxHeight, placement };
}

export interface AnchoredParams {
  anchor: HTMLElement | null | undefined;
  align?: "start" | "end";
  matchWidth?: boolean;
  gap?: number;
  /** Changes when the panel's contents change, so its height is remeasured. */
  content?: unknown;
}

/**
 * Svelte action: pins `node` to `params.anchor` in viewport coordinates and
 * keeps it there while anything scrolls, the window resizes or an on-screen
 * keyboard opens. The node stays
 * where Svelte put it in the DOM — only its layout leaves the flow — so
 * mousedown handlers and block teardown behave as before.
 */
export function anchored(node: HTMLElement, params: AnchoredParams) {
  let current = params;
  const visual = window.visualViewport;

  function place() {
    const anchor = current.anchor;
    if (!anchor?.isConnected) return;
    const rect = anchor.getBoundingClientRect();

    // Where `position:fixed` counts from, in the coordinates rects come in. Safari on iOS pans the page when its
    // keyboard opens, and then measures rects from the visible part while fixed still counts from the layout
    // viewport: placed at its anchor's rect, the panel would land that much above it, out of sight.
    node.style.position = "fixed";
    node.style.left = node.style.top = "0px";
    const origin = node.getBoundingClientRect();

    // Let content changes grow the panel before measuring it. A previous
    // placement may have capped max-height, which keeps ResizeObserver from
    // noticing that scrollHeight increased. The panel's own CSS max-height
    // still caps it, and its scroll position survives the remeasure.
    const scrollTop = node.scrollTop;
    node.style.maxHeight = "";
    const cssMax = parseFloat(getComputedStyle(node).maxHeight); // NaN for "none"
    node.style.maxHeight = "none";
    // Same for the width: measure the content's own width, floored at the
    // anchor's, instead of the width a previous placement fixed.
    if (current.matchWidth) {
      node.style.width = "";
      node.style.minWidth = `${rect.width}px`;
    }
    const natural = node.scrollHeight + (node.offsetHeight - node.clientHeight);
    const wanted = Number.isFinite(cssMax) ? Math.min(natural, cssMax) : natural;
    const pos = computeAnchoredPosition({
      anchor: { left: rect.left - origin.left, top: rect.top - origin.top, width: rect.width, height: rect.height },
      panel: { width: node.offsetWidth, height: wanted },
      viewport: { width: document.documentElement.clientWidth, height: visual?.height ?? window.innerHeight, top: visual?.offsetTop },
      align: current.align,
      matchWidth: current.matchWidth,
      gap: current.gap,
    });

    node.style.left = `${pos.left}px`;
    node.style.top = `${pos.top}px`;
    node.style.maxHeight = `${Math.min(wanted, pos.maxHeight)}px`;
    if (current.matchWidth) node.style.width = `${pos.width}px`;
    node.dataset.placement = pos.placement;
    node.scrollTop = scrollTop;
  }

  // The panel scrolling itself is not a reason to move it — and placing it
  // then would throw away the scroll the user just made.
  function onScroll(e: Event) {
    if (e.target instanceof Node && node.contains(e.target)) return;
    place();
  }

  place();
  // `capture` so a scroll in any ancestor — the grid card, a dialog — is seen.
  window.addEventListener("scroll", onScroll, true);
  window.addEventListener("resize", place);
  // the keyboard opening, and the pan that comes with it, are announced here alone
  visual?.addEventListener("scroll", place);
  visual?.addEventListener("resize", place);
  const observer = new ResizeObserver(place);
  observer.observe(node);

  return {
    update(next: AnchoredParams) {
      current = next;
      place();
    },
    destroy() {
      window.removeEventListener("scroll", onScroll, true);
      window.removeEventListener("resize", place);
      visual?.removeEventListener("scroll", place);
      visual?.removeEventListener("resize", place);
      observer.disconnect();
    },
  };
}

/**
 * Svelte action: runs `onclose` when a pointer goes down outside `node`, and on
 * Escape. Pass null while closed. An Escape from inside `node` goes no further,
 * so a dialog around the control stays open.
 */
export function dismiss(node: HTMLElement, onclose: ((e: Event) => void) | null | undefined) {
  let current = onclose;
  let attached = false;

  function onPress(e: PointerEvent) {
    if (current && !node.contains(e.target as Node)) current(e);
  }
  // `capture`, so the stop beats a dialog's own Escape handler.
  function onKey(e: KeyboardEvent) {
    if (e.key !== "Escape" || !current) return;
    if (node.contains(e.target as Node)) e.stopPropagation();
    current(e);
  }
  function sync() {
    if (!!current === attached) return;
    attached = !!current;
    const listen = attached ? window.addEventListener : window.removeEventListener;
    listen.call(window, "pointerdown", onPress as EventListener);
    listen.call(window, "keydown", onKey as EventListener, true);
  }

  sync();
  return {
    update(next: ((e: Event) => void) | null | undefined) {
      current = next;
      sync();
    },
    destroy() {
      current = null;
      sync();
    },
  };
}
