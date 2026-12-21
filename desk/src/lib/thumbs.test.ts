import { describe, expect, it } from "vitest";
import { cellImage, thumbUrl } from "./thumbs";

describe("thumbUrl", () => {
  it("rounds up to the sizes the server makes", () => {
    expect(thumbUrl("/files/a.png", 40)).toBe("/files/a.png?w=64");
    expect(thumbUrl("/files/a.JPG", 128)).toBe("/files/a.JPG?w=128");
    expect(thumbUrl("/files/a.webp", 129)).toBe("/files/a.webp?w=256");
    expect(thumbUrl("/files/a.gif", 4000)).toBe("/files/a.gif?w=512");
  });
  it("leaves anything but a public image alone", () => {
    expect(thumbUrl("/private/files/a.png", 64)).toBe("/private/files/a.png");
    expect(thumbUrl("/files/a.pdf", 64)).toBe("/files/a.pdf");
    expect(thumbUrl("https://x.com/a.png", 64)).toBe("https://x.com/a.png");
    expect(thumbUrl("/files/a.png?w=64", 128)).toBe("/files/a.png?w=64");
    expect(thumbUrl(null, 64)).toBe("");
  });
  it("refuses a width that is no size", () => {
    expect(() => thumbUrl("/files/a.png", 0)).toThrow();
  });
});

describe("cellImage", () => {
  it("links the image and draws its thumbnail at twice the cell's size", () => {
    expect(cellImage("/files/a.jpg", 32)).toEqual({ href: "/files/a.jpg", src: "/files/a.jpg?w=64" });
    expect(cellImage("/files/a.png", 64)).toEqual({ href: "/files/a.png", src: "/files/a.png?w=128" });
  });
  it("loads a private file, or an image elsewhere, at its own URL", () => {
    expect(cellImage("/private/files/a.png", 32)).toEqual({ href: "/private/files/a.png", src: "/private/files/a.png" });
    expect(cellImage("https://x.com/a.png", 32)).toEqual({ href: "https://x.com/a.png", src: "https://x.com/a.png" });
  });
  it("draws nothing for an empty value, nor a link for one that is no path or web address", () => {
    for (const v of [null, undefined, "", "  "]) expect(cellImage(v, 32)).toBeNull();
    for (const v of ["javascript:alert(1)", "//evil.com/a.png", "/\\evil.com/a.png", "a.png", "data:image/png;base64,AA"]) expect(cellImage(v, 32)).toBeNull();
  });
});
