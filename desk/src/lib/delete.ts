// Deleting a document that others point at (#213): what the dialog says will
// go with it, lose its link or refuse the delete, before anything happens.
import { api } from "./api";
import { __ } from "./boot.svelte";
import type { MergeCount } from "./merge";
import { confirm, dialog, escapeHtml } from "./ui.svelte";

export interface DeleteBlocker extends MergeCount { ids: string[] }
export interface DeletePreview {
  id: string;
  deletes: MergeCount[];
  clears: MergeCount[];
  blockers: DeleteBlocker[];
  refusals: string[];
  /** An onTrash runs before the links are checked, and may still lift a blocker. */
  onTrash: boolean;
}

/** How many blocking documents are named per field; the server sends as many. */
const NAMED = 5;

/** The previews of several documents as one: same DocType and field, one line. */
export function sumPreviews(previews: DeletePreview[]): DeletePreview {
  const add = <T extends MergeCount>(lists: T[][], join: (into: T, from: T) => void): T[] => {
    const out = new Map<string, T>();
    for (const item of lists.flat()) {
      const key = `${item.doctype}\0${item.fieldname || ""}`;
      const into = out.get(key);
      if (into) { into.count += item.count; join(into, item); } else out.set(key, { ...item });
    }
    return [...out.values()];
  };
  return {
    id: previews.map((p) => p.id).join(", "),
    deletes: add(previews.map((p) => p.deletes), () => {}),
    clears: add(previews.map((p) => p.clears), () => {}),
    blockers: add(previews.map((p) => p.blockers), (into, from) => { into.ids = [...new Set([...into.ids, ...from.ids])].slice(0, NAMED); }),
    refusals: [...new Set(previews.flatMap((p) => p.refusals))],
    onTrash: previews.some((p) => p.onTrash),
  };
}

/** Whether the server will refuse, as far as the preview can tell. */
export const isRefused = (p: DeletePreview) => p.blockers.length > 0 || p.refusals.length > 0;

/** The preview as dialog HTML; empty when nothing else is touched. */
export function deletePreviewHtml(p: DeletePreview, certain: boolean, __: (s: string, a?: any[]) => string): string {
  const name = (c: MergeCount) =>
    `${escapeHtml(c.label)}${c.fieldLabel ? ` <span class="muted">· ${escapeHtml(c.fieldLabel)}</span>` : ""}`;
  const row = (left: string, count: number) => `<tr><td>${left}</td><td style="text-align:right;vertical-align:top">${count}</td></tr>`;
  const part = (title: string, rows: string) => `<p style="margin:12px 0 4px">${title}</p><table style="width:100%">${rows}</table>`;
  let html = "";
  if (p.refusals.length) {
    html += `<p style="color:var(--red);margin:12px 0 0">${p.refusals.map(escapeHtml).join("<br>")}</p>`;
  }
  if (p.blockers.length) {
    html += part(
      `<span style="color:var(--red)">${certain ? __("Linked from these, which refuses the delete:") : __("Linked from these, which may refuse the delete:")}</span>`,
      p.blockers.map((b) => {
        const ids = b.ids.length ? `<br><span class="muted">${b.ids.map(escapeHtml).join(", ")}${b.count > b.ids.length ? ", …" : ""}</span>` : "";
        return row(name(b) + ids, b.count);
      }).join(""),
    );
  }
  if (p.deletes.length) html += part(__("Deleted along with it:"), p.deletes.map((c) => row(name(c), c.count)).join(""));
  if (p.clears.length) html += part(__("Kept, with the link emptied:"), p.clears.map((c) => row(name(c), c.count)).join(""));
  return html;
}

/**
 * Asks before deleting, saying what the delete does to other documents. A
 * single document that is certain to be refused is not offered at all. When
 * the preview cannot be had, the plain question is asked: the delete itself
 * checks everything again.
 */
export async function confirmDelete(doctype: string, ids: string[], question: string, title?: string): Promise<boolean> {
  let p: DeletePreview | null = null;
  try {
    p = sumPreviews(await Promise.all(ids.map((id) => api.docMethod(doctype, id, "delete_preview"))));
  } catch { /* asked without it */ }
  // one of several may still be deleted when another is refused
  const certain = ids.length === 1 && !p?.onTrash;
  const details = p ? deletePreviewHtml(p, certain, __) : "";
  if (!p || !details) return confirm(question, title, { destructive: true });
  if (certain && isRefused(p)) {
    const d = dialog({ title: __("Cannot delete"), message: details, html: true, size: "sm", primaryLabel: __("Close"), primaryAction: () => d.hide(), hideSecondary: true });
    d.show();
    return false;
  }
  return confirm(`<p style="margin:0">${escapeHtml(question)}</p>${details}`, title, { destructive: true, html: true });
}
