<script lang="ts">
  import { currencyBefore, currencySymbol } from "$lib/locale";
  // One control per fieldtype. `value`/`onchange` make it usable in forms,
  // dialogs, grids and filters alike.
  import type { Field } from "$lib/meta";
  import { selectLabels, selectOptions } from "$lib/meta";
  import { displayScale, fieldCurrencyPrecision, formatNumber, isIndicatorSelect, parseNumber, roundCurrency, unscale } from "$lib/format";
  import SelectIndicator from "$lib/components/SelectIndicator.svelte";
  import type { LinkQuery } from "@ddcore/desk-sdk";
  import LinkControl from "./LinkControl.svelte";
  import AutocompleteControl from "./AutocompleteControl.svelte";
  import BarcodeControl from "./BarcodeControl.svelte";
  import SignatureControl from "./SignatureControl.svelte";
  import GeolocationControl from "./GeolocationControl.svelte";
  import TableMultiSelectControl from "./TableMultiSelectControl.svelte";
  import TreeMultiSelectControl from "./TreeMultiSelectControl.svelte";
  import AttachControl from "./AttachControl.svelte";
  import FileControl from "./FileControl.svelte";
  import RichTextControl from "./RichTextControl.svelte";
  import MarkdownControl from "./MarkdownControl.svelte";
  import CodeControl from "./CodeControl.svelte";
  import DurationControl from "./DurationControl.svelte";
  import RatingControl from "./RatingControl.svelte";
  import ColorControl from "./ColorControl.svelte";
  import MonthControl from "./MonthControl.svelte";
  import TimeControl from "./TimeControl.svelte";
  import DateControl from "./DateControl.svelte";
  import { formatDateLocal } from "./date-format.ts";
  import { __ } from "$lib/boot.svelte";
  import { isSystemUserEmail, normalizeEmail, validEmail } from "$lib/email";
  import { toDatetimeLocal, fromDatetimeLocal } from "$lib/datetime";
  import type { FieldButton } from "$lib/form.svelte";
  import FieldButtons from "./FieldButtons.svelte";
  import InfoTip from "./InfoTip.svelte";
  import { resolveVaultState } from "./vault-state";

  let {
    field, value, onchange, onbusychange = undefined, doc = {}, readOnly = false, mandatory = false, error = "", compact = false, query = undefined, inGrid = false,
    buttons = [], extraOptions = [], linkSearch = undefined, triState = false,
  }: {
    field: Field; value: any; onchange: (v: any) => void; doc?: any; readOnly?: boolean; mandatory?: boolean; error?: string; compact?: boolean;
    query?: () => LinkQuery | Promise<LinkQuery>; inGrid?: boolean; onbusychange?: (busy: boolean) => void;
    /** actions attached to this field, rendered beside the input (see frm.addFieldButton) */
    buttons?: FieldButton[];
    /** Select only: choices appended after a divider, beyond the field's options (list filters). */
    extraOptions?: { value: string; label: string }[];
    /** Link only: a search of the caller's own, instead of /api/search/link (portals). */
    linkSearch?: (txt: string) => Promise<{ id: string; title?: string }[]>;
    /** Check only: a click goes from empty (null) to yes, to no, and back to empty (list filters). */
    triState?: boolean;
  } = $props();

  const id = `f-${Math.random().toString(36).slice(2, 8)}`;
  const ft = $derived(field.fieldtype);
  /** What a Select shows, told whole on hover: a narrow one cuts it. */
  const selectedLabel = $derived.by(() => {
    if (ft !== "Select" || !value) return undefined;
    const i = selectOptions(field).indexOf(String(value));
    return i >= 0 ? selectLabels(field)[i] ?? String(value) : extraOptions.find((o) => o.value === value)?.label ?? String(value);
  });
  const ro = $derived(readOnly || !!field.readOnly);
  const req = $derived(mandatory || !!field.reqd);
  let emailError = $state("");
  let fileError = $state("");
  // minDateField: the earliest day this Date takes is another field's value in the same document
  const minDate = $derived(ft === "Date" && field.minDateField && doc?.[field.minDateField] ? String(doc[field.minDateField]).slice(0, 10) : null);
  let dateRefused = $state(false);
  const minDateError = $derived(
    minDate && (dateRefused || (value && String(value).slice(0, 10) < minDate)) ? __("Must be on or after {0}", [formatDateLocal(minDate)]) : "",
  );
  const shownError = $derived(error || emailError || fileError || minDateError);
  // descriptionPlacement "tooltip": the description behind an info icon after the label (#176).
  // It needs a label to sit beside, so a field whose label is hidden keeps it below.
  const descTip = $derived(!!field.description && field.descriptionPlacement === "tooltip" && !inGrid && !!field.label && !field.hideLabel);
  const descBelow = $derived(!!field.description && !inGrid && !descTip);

  // a Check's third state: null is "not chosen", which a plain checkbox shows as it shows false
  const checkEmpty = $derived(value === null || value === undefined || value === "");
  function commitCheck(box: HTMLInputElement) {
    if (!triState) return onchange(box.checked);
    const next = checkEmpty ? true : value ? false : null;
    // no and empty are both unchecked, so Svelte has nothing to update: undo the browser's own toggle
    box.checked = next === true;
    onchange(next);
  }

  let isEditingVault = $state(false);
  let wasConfigured = $state(false);
  $effect(() => {
    if (value && typeof value === "object" && value.configured === true) {
      wasConfigured = true;
    }
  });
  const vaultState = $derived(resolveVaultState(value, isEditingVault, wasConfigured));

  // number inputs keep a local text buffer so "1.234,5" can be typed freely
  let text = $state("");
  let focused = $state(false);
  // whether the reader typed in the field since it took the focus: a field only passed through (Tab) commits
  // nothing, and keeps showing its value as a script changes it
  let edited = $state(false);
  // a Currency shows, and commits, the number of places the site actually
  // stores — not a hardcoded 2, which was right about USD by accident and
  // wrong about JPY
  const moneyPrecision = $derived(ft === "Currency" ? fieldCurrencyPrecision(field) : undefined);
  const scale = $derived(ft === "Currency" || ft === "Float" || ft === "Int" ? displayScale(field) : null);
  $effect(() => {
    if (focused && edited) return;
    if (value === null || value === undefined) text = "";
    // a script's display scale (thousands): the field shows value ÷ scale, to the scale's own places
    else if (scale) text = formatNumber(Number(value) / scale.scale, scale.precision);
    else text = ft === "Int" ? String(Math.round(Number(value))) : formatNumber(value, moneyPrecision ?? field.precision);
  });
  function commitNumber() {
    focused = false;
    // nothing was typed: the text is the value as shown (rounded, or in a display scale), and committing it would
    // change a value the reader only passed by, or put back one a script has changed meanwhile
    if (!edited) return;
    edited = false;
    const typed = parseNumber(text);
    if (typed === null) return onchange(null);
    // what was typed is in the scale shown; what is stored is not
    const n = scale ? unscale(typed, field) : typed;
    if (ft === "Int") return onchange(Math.round(n));
    // the field showed a rounded number; committing the unrounded one is what
    // made the form and the database hold different values
    onchange(moneyPrecision === undefined ? n : roundCurrency(n, moneyPrecision));
  }
  function commitEmail(rawValue: string) {
    const normalized = normalizeEmail(rawValue);
    onchange(normalized || null);
    emailError = normalized && !validEmail(normalized) && !isSystemUserEmail(doc?.doctype, field.fieldname || "", normalized) ? __("Invalid email") : "";
  }
</script>

{#if ft === "Check"}
  <div class="field check" class:compact class:bold={field.bold}>
    <div class="check-control">
      <input {id} type="checkbox" class:no={triState && !checkEmpty && !value} checked={!!value} disabled={ro} onchange={(e) => commitCheck(e.currentTarget)} />
      {#if !inGrid}<label for={id} class:sr-only={field.hideLabel}>{field.label}{#if triState && !checkEmpty}: <strong>{value ? __("Yes") : __("No")}</strong>{/if}{#if req && !ro}<span class="req">*</span>{/if}</label>{/if}
      {#if descTip}<InfoTip text={field.description || ""} id="{id}-desc" label={field.label} />{/if}
      <FieldButtons {buttons} />
    </div>
    {#if shownError}<div class="err">{shownError}</div>{:else if descBelow}<div class="desc">{field.description}</div>{/if}
  </div>
{:else}
  <div class="field" class:compact class:bold={field.bold}>
    {#if descTip}
      <!-- the icon beside the label, not inside it: inside, it would join the input's accessible name -->
      <div class="label-row">
        <label for={id}>{field.label}{#if req && !ro}<span class="req">*</span>{/if}</label>
        <InfoTip text={field.description || ""} id="{id}-desc" label={field.label} />
      </div>
    {:else if !inGrid && field.label}
      <label for={id} class:sr-only={field.hideLabel}>{field.label}{#if req && !ro}<span class="req">*</span>{/if}</label>
    {/if}
    <div class="control" class:with-buttons={buttons.length}>
      <!-- the cell already carries the width (see form-layout.ts); this only bounds the input -->
      <div class="control-wrap">
        {#if ft === "Select" && ro && value && isIndicatorSelect(field)}
          <div {id} class="select-indicator-ro"><SelectIndicator {value} {field} /></div>
        {:else if ft === "Select"}
          <select {id} class="input" class:error={!!shownError} disabled={ro} title={selectedLabel} value={value ?? ""} onchange={(e) => onchange((e.target as HTMLSelectElement).value || null)}>
            {#if !selectOptions(field).includes("")}<option value="">{field.emptyLabel ?? ""}</option>{/if}
            <!-- a stored value outside the options and the extra ones (a DocType the user cannot see, a retired choice) still shows -->
            {#if value && !selectOptions(field).includes(String(value)) && !extraOptions.some((o) => o.value === value)}<option value={value}>{value}</option>{/if}
            {#each selectOptions(field) as o, i}<option value={o}>{selectLabels(field)[i] ?? o}</option>{/each}
            {#if extraOptions.length}
              <hr />
              {#each extraOptions as o (o.value)}<option value={o.value}>{o.label}</option>{/each}
            {/if}
          </select>
        {:else if ft === "Autocomplete"}
          <AutocompleteControl {field} {value} {onchange} readOnly={ro} error={shownError} {id} />
        {:else if ft === "Barcode"}
          <BarcodeControl {field} {value} {onchange} readOnly={ro} error={shownError} {id} preview={!compact && !inGrid} />
        {:else if ft === "Signature"}
          <SignatureControl {field} {value} {onchange} readOnly={ro} error={shownError} {id} />
        {:else if ft === "Geolocation"}
          <GeolocationControl {field} {value} {onchange} readOnly={ro} error={shownError} {id} />
        {:else if ft === "Link" || ft === "Dynamic Link"}
          <LinkControl {field} {value} {onchange} {doc} readOnly={ro} {query} {error} {id} search={linkSearch} />
        {:else if ft === "Table MultiSelect"}
          <TableMultiSelectControl {field} {value} {onchange} {doc} readOnly={ro} {query} {error} {id} />
        {:else if ft === "Tree MultiSelect"}
          <!-- dialog-only: no DocType stores it, the script receives the ticked ids -->
          <TreeMultiSelectControl {field} {value} {onchange} {doc} readOnly={ro} {query} {error} {id} />
        {:else if ft === "Month" || (ft === "Date" && (field.options === "month" || (field as any).format === "mm/yyyy"))}
          <MonthControl {field} {value} {onchange} {id} readOnly={ro} error={shownError} />
        {:else if ft === "Date"}
          <DateControl {field} {value} {onchange} {id} readOnly={ro} error={shownError} min={minDate} onrefused={(r) => (dateRefused = r)} />
        {:else if ft === "Datetime"}
          <!-- no showPicker on click: the popup takes the keyboard, and the segments could not be typed into (#138) -->
          <input {id} type="datetime-local" class="input" class:error={!!shownError} readonly={ro} value={toDatetimeLocal(value)}
            onchange={(e) => onchange(fromDatetimeLocal((e.target as HTMLInputElement).value))} />
        {:else if ft === "Time"}
          <TimeControl {field} {value} {onchange} {id} readOnly={ro} error={shownError} />
        {:else if ft === "Int" || ft === "Float" || ft === "Currency" || ft === "Percent"}
          <div style="position:relative">
            {#if ft === "Currency" && !inGrid && currencyBefore()}<span class="muted" style="position:absolute;left:8px;top:50%;transform:translateY(-50%);font-size:12px">{currencySymbol()}</span>{/if}
            {#if ft === "Currency" && !inGrid && !currencyBefore()}<span class="muted" style="position:absolute;right:8px;top:50%;transform:translateY(-50%);font-size:12px">{currencySymbol()}</span>{/if}
            <input {id} class="input num" class:error={!!shownError} style:padding-left={ft === "Currency" && !inGrid && currencyBefore() ? "30px" : undefined} style:padding-right={ft === "Percent" ? "24px" : ft === "Currency" && !inGrid && !currencyBefore() ? "30px" : undefined} style="text-align:right" readonly={ro}
              value={text} onfocus={() => { focused = true; edited = false; }} oninput={(e) => { edited = true; text = (e.target as HTMLInputElement).value; }} onblur={commitNumber}
              onkeydown={(e) => e.key === "Enter" && commitNumber()} inputmode="decimal" />
            {#if ft === "Percent"}<span class="muted" style="position:absolute;right:8px;top:50%;transform:translateY(-50%);font-size:12px">%</span>{/if}
          </div>
        {:else if ft === "Small Text" || ft === "Text"}
          <textarea {id} class="input" class:error={!!shownError} readonly={ro} rows={(!inGrid && field.rows) || (ft === "Small Text" ? 2 : 5)} value={value ?? ""} onchange={(e) => onchange((e.target as HTMLTextAreaElement).value || null)}></textarea>
        {:else if ft === "Text Editor"}
          <RichTextControl {value} {onchange} readOnly={ro} error={shownError} {id} {doc} fieldname={field.fieldname || ""} />
        {:else if ft === "Markdown Editor"}
          <MarkdownControl {value} {onchange} readOnly={ro} error={shownError} {id} rows={inGrid ? 4 : field.rows || 8} />
        {:else if ft === "Code"}
          <CodeControl {value} {onchange} readOnly={ro} error={shownError} {id} language={typeof field.options === "string" ? field.options : ""} rows={inGrid ? 4 : field.rows || 8} />
        {:else if ft === "Duration"}
          <DurationControl {field} {value} {onchange} readOnly={ro} error={shownError} {id} {inGrid} />
        {:else if ft === "Rating"}
          <RatingControl {field} {value} {onchange} readOnly={ro} {id} />
        {:else if ft === "Color"}
          <ColorControl {value} {onchange} readOnly={ro} error={shownError} {id} />
        {:else if ft === "Attach" || ft === "Attach Image"}
          <AttachControl {value} {onchange} {onbusychange} readOnly={ro} mandatory={req} {doc} fieldname={field.fieldname || ""} image={ft === "Attach Image"} showFileName={!!field.showFileName} />
        {:else if ft === "File"}
          <!-- dialog-only: no DocType stores it, the script receives the file itself -->
          <FileControl {value} {onchange} {onbusychange} onerror={(m) => (fileError = m)} readOnly={ro} accept={typeof field.options === "string" ? field.options : undefined} maxBytes={field.maxBytes} />
        {:else if ft === "JSON"}
          <textarea {id} class="input" readonly={ro} rows={4} value={typeof value === "string" ? value : JSON.stringify(value ?? null, null, 2)} onchange={(e) => { try { onchange(JSON.parse((e.target as HTMLTextAreaElement).value)); } catch { onchange((e.target as HTMLTextAreaElement).value); } }}></textarea>
        {:else if ft === "Password"}
          <input {id} type="password" class="input" readonly={ro} value={value ?? ""} onchange={(e) => onchange((e.target as HTMLInputElement).value || null)} autocomplete="new-password" />
        {:else if ft === "Vault"}
          <div class="vault-box">
            {#if vaultState.mode === "cleared"}
              <div class="vault-row">
                <span class="muted" style="font-size: 13px;">{__("Will be cleared on save")}</span>
                {#if !ro}
                  <button type="button" class="btn btn-sm" onclick={() => onchange(wasConfigured ? { configured: true } : null)}>
                    {__("Undo")}
                  </button>
                {/if}
              </div>
            {:else if vaultState.mode === "configured"}
              <div class="vault-row">
                <span class="vault-badge">
                  <span class="vault-dot"></span>
                  {__("Configured")}
                </span>
                {#if !ro}
                  <div class="vault-actions">
                    <button type="button" class="btn btn-sm" onclick={() => { isEditingVault = true; onchange(null); }}>
                      {__("Change")}
                    </button>
                    <button type="button" class="btn btn-sm danger" onclick={() => onchange({ clear: true })}>
                      {__("Clear")}
                    </button>
                  </div>
                {/if}
              </div>
            {:else}
              <div class="vault-input-wrap">
                <input
                  {id}
                  type="password"
                  class="input"
                  class:error={!!shownError}
                  readonly={ro}
                  placeholder={!vaultState.isNew ? __("Enter new secret") : __("Enter secret")}
                  value={typeof value === "string" ? value : ""}
                  oninput={(e) => onchange((e.target as HTMLInputElement).value || null)}
                  autocomplete="new-password"
                />
                {#if isEditingVault}
                  <button type="button" class="btn btn-sm" onclick={() => { isEditingVault = false; onchange({ configured: true }); }}>
                    {__("Cancel")}
                  </button>
                {/if}
              </div>
            {/if}
          </div>
        {:else if ft === "Email"}
          <input {id} type="email" class="input" class:error={!!shownError} readonly={ro} maxlength={Math.min(field.length || 254, 254)} value={value ?? ""} data-fieldname={field.fieldname} data-fieldtype={ft}
            oninput={(e) => { emailError = ""; onchange((e.target as HTMLInputElement).value || null); }} onblur={(e) => commitEmail((e.target as HTMLInputElement).value)} autocomplete="email" />
        {:else}
          <input {id} type="text" class="input" class:error={!!shownError} readonly={ro} maxlength={field.length || undefined} value={value ?? ""} data-fieldname={field.fieldname} data-fieldtype={ft}
            oninput={(e) => onchange((e.target as HTMLInputElement).value || null)} />
        {/if}
      </div>
      <FieldButtons {buttons} />
    </div>
    {#if shownError}<div class="err">{shownError}</div>{:else if descBelow}<div class="desc">{field.description}</div>{/if}
  </div>
{/if}

<style>
  .compact { margin-bottom: 0; }
  /* a filter's "no": filled like a checked box, with an x where the check goes */
  .check-control input.no { appearance: none; display: inline-grid; place-content: center; width: 13px; height: 13px; border-radius: 2.5px; background: var(--primary); }
  .check-control input.no::before { content: ""; width: 9px; height: 9px; background: var(--on-primary); clip-path: polygon(14% 0, 50% 36%, 86% 0, 100% 14%, 64% 50%, 100% 86%, 86% 100%, 50% 64%, 14% 100%, 0 86%, 36% 50%, 0 14%); }
  /* a read-only Select with optionColors/optionIcons: its indicator, at an input's height */
  .select-indicator-ro { display: flex; align-items: center; min-height: 32px; min-width: 0; }
  /* no buttons: the control must lay out exactly as it did before */
  .control { display: contents; }
  .control.with-buttons { display: flex; align-items: flex-start; gap: 6px; }
  .control.with-buttons > :first-child { flex: 1 1 auto; min-width: 0; }
  .field.check :global(.field-btns) { margin-left: 4px; }

  .control-wrap { width: 100%; min-width: 0; }

  .vault-box { width: 100%; min-height: 32px; display: flex; align-items: center; }
  .vault-row { display: flex; align-items: center; justify-content: space-between; width: 100%; gap: 8px; }
  .vault-badge {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 3px 8px;
    border-radius: 4px;
    font-size: calc(var(--font-size) - 2px);
    font-weight: 500;
    background: color-mix(in srgb, var(--green) 6%, var(--surface));
    color: var(--green);
    border: 1px solid color-mix(in srgb, var(--green) 30%, var(--surface));
  }
  .vault-dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background-color: var(--green);
  }
  .vault-actions { display: inline-flex; align-items: center; gap: 6px; }
  .vault-input-wrap { display: flex; align-items: center; gap: 6px; width: 100%; }
  .vault-input-wrap input { flex: 1; }
  .btn-sm { padding: 3px 8px; font-size: calc(var(--font-size) - 2px); min-height: 28px; line-height: 18px; }
</style>
