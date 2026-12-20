import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";

// #195: iOS zooms the page in on a focused control whose text is under 16px, so app.css ends with
// one rule, on touch devices, that makes every control 16px with `!important`.
//
// jsdom evaluates neither the media query nor the cascade, so no size is measured here. What this
// proves is what the sizes follow from: the rule is there, its selector takes every kind of control,
// and nothing else in the desk sets an important size under it — an important declaration beats
// every normal one, whatever its selector, its component or its place. A new control is covered
// without a line of its own; what would put one under 16px again is what fails below.

const src = join(__dirname, "..");
const css = readFileSync(join(src, "app.css"), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");

/** The body of app.css's `@media (pointer: coarse)` block. */
function touchBlock(): string {
  const at = css.indexOf("@media (pointer: coarse)");
  if (at < 0) return "";
  const open = css.indexOf("{", at);
  for (let i = open, depth = 0; i < css.length; i++) {
    if (css[i] === "{") depth++;
    else if (css[i] === "}" && --depth === 0) return css.slice(open + 1, i);
  }
  return "";
}

const rule = touchBlock().match(/([^{}]+)\{\s*font-size:\s*(\d+)px\s*!important;?\s*\}/);
const covers = (html: string) => {
  const host = document.createElement("div");
  host.innerHTML = html;
  return !!rule && host.firstElementChild!.matches(rule[1].trim());
};

function files(dir: string): string[] {
  return readdirSync(dir).flatMap((f) => {
    const p = join(dir, f);
    return statSync(p).isDirectory() ? files(p) : /\.(svelte|css|html)$/.test(p) ? [p] : [];
  });
}

describe("controls on touch devices", () => {
  it("are 16px or more, over any other rule", () => {
    expect(rule, "app.css: @media (pointer: coarse) { … { font-size: 16px !important } }").toBeTruthy();
    expect(Number(rule![2])).toBeGreaterThanOrEqual(16);
  });

  it.each([
    "<input>", "<select></select>", "<textarea></textarea>",
    ...["text", "search", "email", "url", "tel", "password", "number", "date", "datetime-local", "month", "week", "time"].map((t) => `<input type="${t}">`),
    `<input class="input" readonly>`,
    `<div contenteditable></div>`, `<div contenteditable="true"></div>`, `<div contenteditable="plaintext-only"></div>`,
  ])("the rule takes %s", (html) => expect(covers(html)).toBe(true));

  it.each([
    ...["checkbox", "radio", "range", "color", "file", "button", "submit", "reset", "image", "hidden"].map((t) => `<input type="${t}">`),
    `<div contenteditable="false"></div>`, "<div></div>", "<button></button>",
  ])("the rule leaves %s alone", (html) => expect(covers(html)).toBe(false));

  it("no other important size goes under it", () => {
    const found: string[] = [];
    for (const path of files(src)) {
      const text = readFileSync(path, "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
      for (const [decl, value] of text.matchAll(/\bfont(?:-size)?\s*:([^;{}"]*)!important/g)) {
        const px = value.match(/(\d+(?:\.\d+)?)px/);
        // a size in another unit cannot be read here: write it in px
        if (!px || Number(px[1]) < 16) found.push(`${relative(src, path)}: ${decl}`);
      }
    }
    expect(found).toEqual([]);
  });

  it("the viewport leaves pinch zoom to the reader", () => {
    expect(readFileSync(join(src, "app.html"), "utf8")).not.toMatch(/maximum-scale|user-scalable/);
  });
});
