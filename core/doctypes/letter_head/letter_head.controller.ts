import { defineController, _ } from "@ddcore/sdk";

/** WCAG relative luminance of a `#rrggbb` colour, the shape a Color field stores. */
function luminance(hex: string): number {
  const ch = (i: number) => {
    const s = parseInt(hex.slice(i, i + 2), 16) / 255;
    return s <= 0.03928 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4);
  };
  return 0.2126 * ch(1) + 0.7152 * ch(3) + 0.0722 * ch(5);
}

/** Contrast of a colour against the white a message is read on, 1 to 21. */
const contrastOnWhite = (hex: string) => 1.05 / (luminance(hex) + 0.05);

export default defineController("Letter Head", {
  // A heading is read on white: below 3:1 (WCAG's floor for large text) a
  // brand colour makes it unreadable. The accent needs no such rule, because
  // the renderer picks the button's text colour to suit it.
  validate(doc) {
    const heading = String(doc.mail_heading_color ?? "");
    if (/^#[0-9a-f]{6}$/i.test(heading)) {
      const ratio = contrastOnWhite(heading.toLowerCase());
      if (ratio < 3) {
        ddcore.throw(_("Mail Heading Color {0} is too light to read on white: its contrast is {1}:1, and a heading needs at least 3:1",
          [heading, ratio.toFixed(2)]), { title: _("Unreadable colour") });
      }
    }
  },

  // One default: saving this one as the default clears the flag on the others.
  // A disabled Letter Head never becomes the effective default (see print.ts),
  // so saving it as default must not clear a working one either, or a print
  // would silently lose its letterhead. setValue runs no hooks, so this does
  // not recurse.
  onUpdate(doc) {
    if (!doc.is_default || doc.disabled) return;
    const others = ddcore.db.getAll("Letter Head", {
      fields: ["id"],
      filters: { is_default: true, id: ["!=", doc.id] },
    });
    for (const other of others) {
      ddcore.db.setValue("Letter Head", other.id, "is_default", false);
    }
  },
});
