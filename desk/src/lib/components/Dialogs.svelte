<script lang="ts">
  import { focusTrap } from "$lib/focus-trap";
  import { ui, type DialogAction, type DialogHandle } from "$lib/ui.svelte";
  import Control from "$lib/controls/Control.svelte";
  import Icon from "./Icon.svelte";
  import { __ } from "$lib/boot.svelte";
  import { showError } from "$lib/ui.svelte";
  import { cellWidthClass, LINE_SLOTS, packLines } from "./form-layout";
  import { dialogKeyAction, runDialogAction } from "./dialog-actions";
  import { isMac } from "$lib/shortcuts";

  const deleteKey = isMac() ? "⌫" : "Del";

  function cancel(d: DialogHandle) { (d as any).onCancel?.(); d.hide(); }
  async function primary(d: DialogHandle) {
    if (!d.spec.primaryAction) return d.hide();
    // client-side reqd check
    for (const f of d.spec.fields || []) {
      if (!f.reqd || !f.fieldname) continue;
      const v = d.values[f.fieldname];
      // a Table MultiSelect emptied of its values is an empty list
      if (v === null || v === undefined || v === "" || (Array.isArray(v) && !v.length)) {
        showError({ title: __("Required fields"), message: __("Fill in {0}", [f.label || f.fieldname]) });
        return;
      }
    }
    try { await runDialogAction(d.spec.primaryAction, d.values, d); } catch (e) { showError(e); }
  }
  async function danger(d: DialogHandle) {
    if (!d.spec.dangerAction) return;
    try { await runDialogAction(d.spec.dangerAction, d.values, d); } catch (e) { showError(e); }
  }
  // an extra action checks no required field: it may not need them (a send, a copy)
  async function extra(d: DialogHandle, a: DialogAction) {
    try { await runDialogAction(a.action, d.values, d); } catch (e) { showError(e); }
  }
  // Keys go to the dialog on top only: Escape cancels it, Enter runs its primary action.
  function onWindowKeydown(e: KeyboardEvent) {
    const d = ui.dialogs[ui.dialogs.length - 1];
    if (!d) return;
    const t = e.target as HTMLElement | null;
    const action = dialogKeyAction({
      key: e.key, ctrlKey: e.ctrlKey, metaKey: e.metaKey, shiftKey: e.shiftKey, altKey: e.altKey,
      repeat: e.repeat, isComposing: e.isComposing, defaultPrevented: e.defaultPrevented,
      targetTag: t?.tagName, targetEditable: !!t?.isContentEditable,
    });
    if (!action || (action === "danger" && !d.spec.dangerShortcut)) return;
    e.preventDefault();
    e.stopPropagation();
    if (action === "cancel") return cancel(d);
    if (action === "danger") return d.busy ? undefined : danger(d);
    if (d.busy || !(d.spec.primaryAction || d.spec.primaryLabel)) return;
    // text controls commit on change, which fires on blur
    const active = document.activeElement as HTMLElement | null;
    if (active && active !== document.body) active.blur();
    primary(d);
  }

  // sections inside dialogs: split the fields on Section Break
  function layout(fields: any[]) {
    const sections: any[][] = [[]];
    for (const f of fields) {
      if (f.fieldtype === "Section Break") sections.push([]);
      else sections[sections.length - 1].push(f);
    }
    return sections;
  }

  /** A modal is too narrow for quarter-line cells, so its lines are half as wide. */
  const DIALOG_SLOTS = LINE_SLOTS / 2;
</script>

<svelte:window onkeydown={onWindowKeydown} />

{#each ui.dialogs as d (d.id)}
  <div class="modal-bg" role="dialog" aria-modal="true" tabindex="-1" use:focusTrap>
    <div class="modal {d.spec.size || 'md'}">
      <div class="head"><h3>{d.spec.title}</h3><button class="btn icon" onclick={() => cancel(d)} aria-label={__("Close")}><Icon name="x" /></button></div>
      <div class="body">
        {#if d.spec.message}<p class="message">{#if d.spec.html}{@html d.spec.message}{:else}{d.spec.message}{/if}</p>{/if}
        {#each layout(d.spec.fields || []) as fields}
          {#each packLines(fields, undefined, DIALOG_SLOTS) as line}
            <div class="form-row">
              {#each line as cell, i (cell.field?.fieldname ?? i)}
                {@const f = cell.field}
                <div class="form-cell {cellWidthClass(cell.slots, DIALOG_SLOTS)}" class:form-spacer={!cell.field}>
                  {#if !f}
                    <!-- alignment spacer -->
                  {:else if f.fieldtype === "HTML"}
                    <div class="field">{@html (f.fieldname ? d.html[f.fieldname] : "") || f.options || ""}</div>
                  {:else if f.fieldname}
                    <Control field={f} value={d.values[f.fieldname]} onchange={(v) => d.setValue(f.fieldname!, v)} onbusychange={(busy) => (d.busy = busy)} doc={d.values}
                      query={() => d.queries.get(f.fieldname!)?.(d.values) ?? {}} />
                  {/if}
                </div>
              {/each}
            </div>
          {/each}
        {/each}
      </div>
      <div class="foot">
        {#if d.spec.dangerAction}<button class="btn danger" disabled={d.busy} onclick={() => danger(d)}>{d.spec.dangerLabel || __("Delete")}{#if d.spec.dangerShortcut}<kbd class="btn-kbd">{deleteKey}</kbd>{/if}</button><span class="spacer"></span>{/if}
        {#if !d.spec.hideSecondary}<button class="btn" onclick={() => cancel(d)}>{d.spec.secondaryLabel || __("Cancel")}</button>{/if}
        {#each d.spec.actions || [] as a}
          <button class="btn" disabled={d.busy} onclick={() => extra(d, a)}>{#if a.icon}<Icon name={a.icon} size={14} />{/if}{a.label}</button>
        {/each}
        {#if d.spec.primaryAction || d.spec.primaryLabel}
          <button class="btn primary" disabled={d.busy} onclick={() => primary(d)}>{d.spec.primaryLabel || "OK"}</button>
        {/if}
      </div>
    </div>
  </div>
{/each}
