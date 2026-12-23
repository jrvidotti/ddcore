import { defineDoctype } from "@ddcore/sdk";

// A customer organisation on a site with `tenancy` on. The documents are the
// site's own, not any tenant's: only the platform space reaches them.
export default defineDoctype({
  name: "Site Tenant",
  module: "Core",
  label: "Tenant",
  icon: "building-2",
  shared: true,
  idGeneration: { field: "slug" },
  titleField: "title",
  globalSearch: false,
  searchFields: ["slug", "title"],
  trackChanges: true,
  fields: [
    { fieldname: "slug", fieldtype: "Data", label: "Slug", reqd: true, unique: true, setOnlyOnce: true, inListView: true,
      description: "Lowercase letters, digits, hyphens and underscores. It cannot change." },
    { fieldname: "title", fieldtype: "Data", label: "Title", reqd: true, inListView: true },
    { fieldname: "enabled", fieldtype: "Check", label: "Enabled", default: true, inListView: true,
      description: "A disabled tenant refuses sign-ins, requests and background jobs." },

    // The desk's look inside this tenant, over the site's own desk.theme and
    // key by key (see docs/agent/tenancy.md, "A tenant's look"). What is
    // empty keeps the site's.
    { fieldtype: "Section Break", label: "Appearance", description: "The desk's colours, logo and fonts inside this tenant. Empty fields keep the site's own." },
    { fieldname: "brand_sign_in", fieldtype: "Check", label: "Use on the Sign-in Page",
      description: "Anyone who opens the sign-in page with this tenant's slug sees its logo and colors, and so learns that it exists" },
    { fieldname: "brand_primary", fieldtype: "Color", label: "Primary Color", description: "Main buttons, the open menu item and counters" },
    { fieldname: "brand_link", fieldtype: "Color", label: "Link Color" },
    { fieldname: "brand_title", fieldtype: "Color", label: "Title Color" },
    { fieldname: "brand_text", fieldtype: "Color", label: "Text Color" },
    { fieldname: "brand_muted", fieldtype: "Color", label: "Secondary Text Color" },
    { fieldname: "brand_selected", fieldtype: "Color", label: "Selection Color", description: "A pressed filter, view or option" },
    { fieldname: "brand_on_selected", fieldtype: "Color", label: "Text on Selection" },
    { fieldname: "brand_bg", fieldtype: "Color", label: "Page Background" },
    { fieldname: "brand_border", fieldtype: "Color", label: "Border Color" },
    { fieldname: "brand_control", fieldtype: "Color", label: "Control Border Color", description: "The border of buttons and inputs" },
    { fieldtype: "Section Break", label: "Sidebar" },
    { fieldname: "brand_sidebar_bg", fieldtype: "Color", label: "Sidebar Background" },
    { fieldname: "brand_sidebar_text", fieldtype: "Color", label: "Sidebar Text" },
    { fieldname: "brand_sidebar_active", fieldtype: "Color", label: "Open Item Background" },
    { fieldname: "brand_sidebar_on_active", fieldtype: "Color", label: "Open Item Text" },
    { fieldtype: "Section Break", label: "Logo and Fonts" },
    { fieldname: "brand_logo", fieldtype: "Attach", label: "Logo", description: "SVG, PNG, WebP, JPEG or GIF, cropped to the drawing" },
    { fieldname: "brand_favicon", fieldtype: "Attach", label: "Browser Icon", description: "The logo when empty" },
    { fieldname: "brand_heading_regular", fieldtype: "Attach", label: "Title Font", description: "WOFF2, WOFF or TTF" },
    { fieldname: "brand_heading_bold", fieldtype: "Attach", label: "Title Font, Bold" },
    { fieldname: "brand_body_regular", fieldtype: "Attach", label: "Text Font", description: "WOFF2, WOFF or TTF" },
    { fieldname: "brand_body_semibold", fieldtype: "Attach", label: "Text Font, Semibold" },
    { fieldname: "brand_body_bold", fieldtype: "Attach", label: "Text Font, Bold" },
    { fieldname: "brand_font_size", fieldtype: "Select", label: "Text Size", options: ["14px", "15px"], description: "15px suits a font with small letters" },
  ],
  permissions: [
    { role: "System Manager", read: true, write: true, create: true, delete: true, report: true, export: true },
  ],
});
