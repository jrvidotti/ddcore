import { defineDoctype } from "@ddcore/sdk";

export default defineDoctype({
  name: "Letter Head",
  module: "Core",
  label: "Letter Head",
  idGeneration: { field: "letter_head_name" },
  allowRename: true,
  icon: "file-text",
  fields: [
    { fieldname: "letter_head_name", fieldtype: "Data", label: "Letter Head Name", reqd: true, unique: true, inListView: true },
    { fieldname: "is_default", fieldtype: "Check", label: "Is Default", default: false, inListView: true },
    { fieldname: "disabled", fieldtype: "Check", label: "Disabled", default: false, inListView: true },
    { fieldname: "align", fieldtype: "Select", label: "Align", options: ["Left", "Center", "Right"], default: "Left" },
    { fieldname: "image", fieldtype: "Attach", label: "Logo Image" },
    { fieldname: "header_html", fieldtype: "Text", label: "Header HTML" },
    { fieldname: "footer_html", fieldtype: "Text", label: "Footer HTML" },

    // The look of every message this space sends, read off its default Letter
    // Head (see docs/agent/mail.md, "Branding"). Empty fields keep the core's own.
    { fieldtype: "Section Break", label: "Mail" },
    { fieldname: "mail_logo", fieldtype: "Check", label: "Logo in Mail", default: false, description: "Show the logo image at the top of every message: PNG, JPEG or GIF, at most 256 KiB" },
    { fieldname: "mail_accent_color", fieldtype: "Color", label: "Mail Accent Color", description: "The button's background; its text turns white or dark to stay readable" },
    { fieldname: "mail_heading_color", fieldtype: "Color", label: "Mail Heading Color", description: "Headings and the rule under a table's header" },
    { fieldname: "mail_footer", fieldtype: "Small Text", label: "Mail Footer", description: "Plain text under every message, such as who sends it and why the reader gets it" },
  ],
  permissions: [
    { role: "System Manager", read: true, write: true, create: true, delete: true },
    { role: "All", read: true },
  ],
});
