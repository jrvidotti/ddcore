import { defineDoctype } from "@ddcore/sdk";

export default defineDoctype({
  name: "User Permission",
  module: "Core",
  label: "User Permission",
  icon: "shield",
  idGeneration: { hash: true },
  titleField: "for_value",
  globalSearch: false,
  searchFields: ["user", "allow", "for_value"],
  trackChanges: true,
  fields: [
    { fieldname: "user", fieldtype: "Link", label: "User", options: "User", reqd: true, inListView: true, inStandardFilter: true },
    { fieldname: "allow", fieldtype: "Data", label: "DocType", reqd: true, inListView: true, inStandardFilter: true,
      description: "The DocType that defines the restricted scope, e.g. Company or Branch." },
    { fieldname: "for_value", fieldtype: "Dynamic Link", label: "For Value", options: "allow", reqd: true, inListView: true, searchIndex: true,
      description: "The document the user may see. In a tree, it covers everything below it." },
    { fieldname: "applicable_for", fieldtype: "Data", label: "Applicable For", options: "DocType", emptyLabel: "All DocTypes", inListView: true,
      description: "Optional. Limits this rule to one DocType, which must link to the DocType above." },
    { fieldname: "is_default", fieldtype: "Check", label: "Is Default", default: false, inListView: true },
  ],
  permissions: [
    { role: "System Manager", read: true, write: true, create: true, delete: true, report: true, export: true },
  ],
});
