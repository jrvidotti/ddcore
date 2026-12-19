<script lang="ts">
  import { seg, appPrefix } from "$lib/routes";
  // List view generated from meta: standard filters, search, sort, paging, bulk delete.
  import { api } from "$lib/api";
  import { getMeta, type Meta, type Field, isLayout, isTableType } from "$lib/meta";
  import { formatSummary, formatValue } from "$lib/format";
  import { __, boot, doctypeLabel } from "$lib/boot.svelte";
  import { showError, toast, confirm, dialog } from "$lib/ui.svelte";
  import { getLinkTitle, registerTitles } from "$lib/titles.svelte";
  import Control from "$lib/controls/Control.svelte";
  import Icon from "./Icon.svelte";
  import { page } from "$app/state";
  import { goto } from "$app/navigation";
  import { onMount, untrack } from "svelte";
  import { subscribe } from "$lib/events";
  import { coalesce } from "$lib/coalesce";
  import { deskSDK, type DeskViewMode, type ListAction, type ListToolbarAction, type ListViewOptions } from "$lib/desk-sdk";
  import { visibleActions, visibleToolbarActions } from "./list-actions";
  import { fromDatetimeLocal, today } from "$lib/datetime";
  import { getCalendarDays } from "$lib/controls/date-format";
  import { buildListFilters, formatRange, parseRange, rangeFilters, tableFilterLink, tableFilters } from "./list-filters";
  import { combineSummary, summaryDatatype, summaryExpression, summaryFilters } from "./list-summary";
  import { rememberListHref } from "$lib/list-memory";
  import { clearListFilters, countListFilters, filtersOpen, listStateFromSearchParams, rememberFiltersOpen, listStateToSearchParams, resolveAllowedViews, resolveActiveView, type ListUrlState } from "./list-state";
  import { exportChoice, exportChoices, exportUrl, pageTable } from "./export-options";
  import { downloadTable, exportBaseName } from "$lib/grid-rows";
  import DataImportModal from "./DataImportModal.svelte";
  import { canImport } from "./data-import";
  import SharedNotice from "./SharedNotice.svelte";
  import TableView from "./views/TableView.svelte";
  import CardView from "./views/CardView.svelte";
  import CalendarView from "./views/CalendarView.svelte";
  import KanbanView from "./views/KanbanView.svelte";
  import GanttView from "./views/GanttView.svelte";
  import TreeView from "./views/TreeView.svelte";
  import { moveKanbanRow, kanbanValue } from "./views/kanban-state";
  import { ganttRangeFilters, ganttWindow, type GanttScale } from "./views/gantt-state";
  import { calendarDayFilters, calendarRangeFilters, calendarSpanFilters } from "./views/calendar-state";
  import { resolveCardFields } from "./views/card-fields";
  import ColumnMenu from "./views/ColumnMenu.svelte";
  import { columnCandidates, columnsKey, defaultListColumns, exportFields, loadColumnChoice, resolveColumns, saveColumnChoice, searchFields, type ColumnChoice } from "./list-columns";
  import { docTypeChoices } from "$lib/doctype-selector";

  let { doctype }: { doctype: string } = $props();
  let meta = $state<Meta | null>(null);
  let rows = $state<any[]>([]);
  let total = $state(0);
  let loading = $state(true);
  // a refused list is a state of the page, not a toast that fades: without
  // this the table below simply reads "No records", which is a different
  // thing from "you may not see these"
  let error = $state("");
  let filters = $state<Record<string, any>>({});
  let search = $state("");
  let orderBy = $state("");
  let pageSize = $state(20);
  let start = $state(0);
  let selected = $state<Set<string>>(new Set());
  let docstatusFilter = $state("");
  /** A day picked on the calendar: the list shows what the grid draws on it. */
  let calendarDay = $state("");
  let timer: any;
  let ready = false;
  let lastUrlSearch = "";
  /** keeps the list's URL so a form's back button returns to it as it is now */
  const rememberList = () => {
    // a navigation away (to a record) also changes the URL: that one is not the list's
    const path = `${wsPrefix}/${seg(doctype)}`;
    if (page.url.pathname === path) rememberListHref(doctype, `${path}${lastUrlSearch}`);
  };
  let isMobile = $state(false);
  let currentView = $state("list");
  let importOpen = $state(false);
  /** The filter card, hidden behind the Filters button unless the user or `filtersCollapsed: false` opened it. */
  let showFilters = $state(false);
  let loadVersion = 0;
  let loadedQueryKey = "";
  /** The `summary` cards' values, computed by the server over every row the filters match. */
  let summary = $state<{ label: string; value: any; datatype?: string; indicator?: string }[]>([]);

  const initialDate = today();
  let calendarYear = $state(Number(initialDate.slice(0, 4)));
  let calendarMonth = $state(Number(initialDate.slice(5, 7)));
  const initialDays = getCalendarDays(Number(initialDate.slice(0, 4)), Number(initialDate.slice(5, 7)));
  let gridStartIso = $state(initialDays[0].iso);
  let gridEndIso = $state(initialDays[initialDays.length - 1].iso);

  let ganttScale = $state<GanttScale>("week");
  let ganttAnchor = $state(initialDate);
  /** Kanban and Gantt load one unpaginated window of rows, capped like the calendar. */
  const VIEW_LIMIT = 500;

  const wsPrefix = $derived(appPrefix(page.params.workspace));

  // options registered by the app via defineListView(doctype, {...})
  const settings = $derived<ListViewOptions>(deskSDK.listSettings(doctype) || {});
  const allowedViews = $derived(resolveAllowedViews(settings, meta?.doctype.isTree));
  const isTreeView = $derived(currentView === "tree" && !!meta?.doctype.isTree);
  /** The app's `actions` some selected row applies to; only List and Cards select rows. */
  const actionButtons = $derived(currentView === "list" || currentView === "cards" ? visibleActions(settings.actions || [], rows, selected) : []);
  /** The app's `toolbarActions` whose condition holds; they need no selection and show in every view. */
  const toolbarButtons = $derived(visibleToolbarActions(settings.toolbarActions || []));
  /** The action whose onClick is running: every action button waits for it. */
  let runningAction = $state<ListAction | ListToolbarAction | null>(null);
  /** Bumped on a list_update so the tree reloads the branches it has open. */
  let treeReload = $state(0);

  function resolveView(urlView?: string | null) {
    let storedView: string | null = null;
    try { if (typeof window !== "undefined") storedView = window.localStorage.getItem(`ddcore_view_${doctype}`); } catch { /* Storage can be disabled by the browser. */ }
    return resolveActiveView(allowedViews, urlView, storedView, isMobile);
  }

  /** What this user changed with the Columns menu, kept per user, tenant and DocType; null is the app's default. */
  let columnChoice = $state<ColumnChoice | null>(null);
  const columnKey = $derived(columnsKey(boot.data?.user, boot.data?.site?.tenant?.id, doctype));
  const resolvedColumns = $derived(meta ? resolveColumns(meta.doctype, settings, columnChoice) : null);
  const columns = $derived(resolvedColumns?.columns || ([] as Field[]));
  const columnChoices = $derived(meta ? columnCandidates(meta.doctype, defaultListColumns(meta.doctype, settings)) : []);
  /** `defineListView({ docstatusFilter: false })` drops it where a `status` field already tells drafts apart. */
  const showDocstatusFilter = $derived(!!meta?.doctype.submittable && settings.docstatusFilter !== false);
  /** `defineListView({ rangeFilters })`: the Date and Datetime fields filtered by a from and a to day. */
  const rangeFields = $derived(new Set((meta?.doctype.fields || [])
    .filter((f) => !!f.fieldname && (f.fieldtype === "Date" || f.fieldtype === "Datetime") && (settings.rangeFilters || []).includes(f.fieldname))
    .map((f) => f.fieldname!)));
  // a field filtered from elsewhere (a day picked on the calendar, a link) shows too, so it can be seen and cleared
  // a table only when its rows link to one thing, which is what the filter picks
  const stdFilters = $derived(meta ? meta.doctype.fields.filter((f) => !isLayout(f) && (!isTableType(f.fieldtype) || !!tableFilterLink(f, meta!.children))
    && (f.inStandardFilter || (!!f.fieldname && (rangeFields.has(f.fieldname) || hasValue(filters[f.fieldname]))))) : []);
  const hasValue = (v: any) => v !== null && v !== undefined && v !== "";
  const ISO_DAY = /^\d{4}-\d{2}-\d{2}$/;
  /** A Datetime filter holding a bare day (picked on the calendar) stands for that whole day. */
  const isDayFilter = (f: Field | undefined, v: any) => f?.fieldtype === "Datetime" && typeof v === "string" && ISO_DAY.test(v);
  /** The calendar's field when it is one of the doctype's, so a picked day can filter on it. */
  const isDateField = (f: Field, name?: string) => !!name && f.fieldname === name && (f.fieldtype === "Date" || f.fieldtype === "Datetime");
  const calendarDayField = $derived(meta?.doctype.fields.find((f) => isDateField(f, settings.calendar?.field)));
  /** The calendar's end field, when it is one: a picked day then lists the spans that cover it. */
  const calendarEndField = $derived(meta?.doctype.fields.find((f) => isDateField(f, settings.calendar?.endField)));
  const isDocTypeRef = (f: Field) =>
    f.fieldname === "ref_doctype" || f.fieldname === "reference_doctype" || (!!f.fieldname && f.fieldname.endsWith("_doctype"));

  const doctypeChoices = $derived(docTypeChoices(boot.data?.doctypes));

  function filterField(f: Field): Field {
    if (isDocTypeRef(f) && f.fieldtype === "Data") {
      return {
        ...f,
        fieldtype: "Select",
        options: doctypeChoices.options,
        optionLabels: doctypeChoices.optionLabels,
        reqd: false,
        readOnly: false,
        default: undefined,
      };
    }
    // a table is picked by the value its rows link to
    const table = tableFilterLink(f, meta?.children);
    if (table) return { ...table.link, fieldname: f.fieldname, label: f.label, reqd: false, readOnly: false, hidden: false, default: undefined };
    if (isDayFilter(f, filters[f.fieldname!])) return { ...f, fieldtype: "Date", reqd: false, readOnly: false, default: undefined };
    // an empty filter is no filter, whatever an empty value means in a document
    return { ...f, reqd: false, readOnly: false, default: undefined, emptyLabel: undefined };
  }
  const statusField = $derived(meta?.doctype.fields.find((f) => f.fieldname === "status"));
  const urlFields = $derived(meta?.doctype.fields.filter((f) => f.fieldname && !isLayout(f)) || []);
  const activeFilters = $derived(countListFilters({ filters, search, docstatusFilter, calendarDay }, showDocstatusFilter));
  const hasActiveFilters = $derived(activeFilters > 0);
  function changeColumns(choice: ColumnChoice | null) {
    const before = new Set(columns.map((c) => c.fieldname));
    columnChoice = choice;
    saveColumnChoice(columnKey, choice);
    // a column just added has no value in the rows on screen yet
    if (columns.some((c) => !before.has(c.fieldname))) load();
  }
  function toggleFilters() {
    showFilters = !showFilters;
    rememberFiltersOpen(doctype, showFilters);
  }

  function defaultListState(): ListUrlState {
    return {
      filters: { ...(settings.filters || {}) }, search: "", docstatusFilter: "", orderBy: settings.orderBy || "", page: 1, pageSize: settings.pageSize || 20,
    };
  }
  function currentListState(): ListUrlState {
    return { filters: { ...filters }, search, docstatusFilter, orderBy, page: Math.floor(start / pageSize) + 1, pageSize, view: currentView,
      month: currentView === "calendar" ? `${calendarYear}-${String(calendarMonth).padStart(2, "0")}` : undefined, calendarDay: calendarDay || undefined };
  }
  function applyListState(state: ListUrlState) {
    filters = state.filters;
    search = state.search;
    docstatusFilter = state.docstatusFilter;
    // a day only means something on a DocType whose calendar can filter by it
    calendarDay = calendarDayField ? state.calendarDay || "" : "";
    orderBy = state.orderBy;
    pageSize = state.pageSize;
    start = (state.page - 1) * state.pageSize;
    currentView = resolveView(state.view);
    const month = state.month || today().slice(0, 7);
    calendarYear = Number(month.slice(0, 4));
    calendarMonth = Number(month.slice(5, 7));
    // the grid follows at once, so the calendar's month notice finds nothing changed
    const days = getCalendarDays(calendarYear, calendarMonth);
    gridStartIso = days[0].iso;
    gridEndIso = days[days.length - 1].iso;
  }
  function updateListState(state: ListUrlState) {
    applyListState(state);
    const params = listStateToSearchParams(state, urlFields);
    // An explicit List choice must also survive another browser's preference.
    if (state.view) params.set("view", state.view);
    lastUrlSearch = params.size ? `?${params}` : "";
    rememberList();
    goto(`${wsPrefix}/${seg(doctype)}${lastUrlSearch}`, { noScroll: true, keepFocus: true });
    load();
  }
  function setView(mode: DeskViewMode) {
    if (!allowedViews.includes(mode)) return;
    try { if (typeof window !== "undefined") window.localStorage.setItem(`ddcore_view_${doctype}`, mode); } catch { /* URL state still works without storage. */ }
    updateListState({ ...currentListState(), view: mode });
  }
  function changeMonth(year: number, month: number, startIso: string, endIso: string) {
    const changed = gridStartIso !== startIso || gridEndIso !== endIso;
    calendarYear = year;
    calendarMonth = month;
    gridStartIso = startIso;
    gridEndIso = endIso;
    if (changed && ready && currentView === "calendar") updateListState(currentListState());
  }
  function changeGantt(scale: GanttScale, anchor: string) {
    const changed = scale !== ganttScale || anchor !== ganttAnchor;
    ganttScale = scale;
    ganttAnchor = anchor;
    if (changed && ready && currentView === "gantt") load();
  }
  /**
   * Moves a Kanban card at once and saves the new column; a refusal (write
   * permission, a workflow, validation) puts the card back where it was.
   */
  async function moveCard(id: string, value: string) {
    const field = settings.kanban?.field;
    if (!field) return;
    const row = rows.find((r) => r.id === id);
    if (!row) return;
    const previous = kanbanValue(row, field);
    rows = moveKanbanRow(rows, id, field, value);
    try {
      await api.update(doctype, id, { [field]: value === "" ? null : value, modified: row.modified });
    } catch (e) {
      rows = moveKanbanRow(rows, id, field, previous);
      showError(e);
    }
  }
  let filterTimer: any;
  function updateFilter(name: string, value: any, debounce = false) {
    const next = { ...filters };
    if (value === null || value === undefined || value === "") delete next[name];
    else next[name] = value;
    if (debounce) {
      applyListState({ ...currentListState(), filters: next, page: 1 });
      clearTimeout(filterTimer);
      filterTimer = setTimeout(() => {
        updateListState({ ...currentListState(), filters: next, page: 1 });
      }, 250);
    } else {
      updateListState({ ...currentListState(), filters: next, page: 1 });
    }
  }
  function clearFilter(name: string) { updateFilter(name, null); }
  /** A day picked on the calendar: the list of the records the grid draws on it. */
  function showDay(iso: string) {
    if (!calendarDayField) return;
    updateListState({ ...currentListState(), calendarDay: iso, page: 1, view: "list" });
  }

  function buildFilters() {
    const out: any[] = [];
    const plain = { ...filters };
    for (const f of meta?.doctype.fields || []) {
      if (!f.fieldname || !rangeFields.has(f.fieldname) || !hasValue(plain[f.fieldname])) continue;
      out.push(...rangeFilters(f.fieldname, meta!.doctype.fields, plain[f.fieldname]));
      delete plain[f.fieldname];
    }
    for (const f of meta?.doctype.fields || []) {
      if (!f.fieldname || !isDayFilter(f, plain[f.fieldname])) continue;
      out.push(...calendarRangeFilters(f.fieldname, meta!.doctype.fields, plain[f.fieldname], plain[f.fieldname]));
      delete plain[f.fieldname];
    }
    for (const f of meta?.doctype.fields || []) {
      if (!f.fieldname || !isTableType(f.fieldtype) || !hasValue(plain[f.fieldname])) continue;
      out.push(...tableFilters(f, meta!.children, plain[f.fieldname]));
      delete plain[f.fieldname];
    }
    out.push(...buildListFilters(plain, settings.filterOptions));
    if (calendarDay && calendarDayField) {
      out.push(...calendarDayFilters(calendarDayField.fieldname!, calendarEndField?.fieldname, meta!.doctype.fields, calendarDay));
    }
    if (showDocstatusFilter && docstatusFilter !== "") out.push(["docstatus", "=", Number(docstatusFilter)]);
    // a calendar with an end field loads through calendarQueries instead
    if (currentView === "calendar" && settings.calendar?.field && !settings.calendar.endField && meta?.doctype?.fields) {
      out.push(...calendarRangeFilters(settings.calendar.field, meta.doctype.fields, gridStartIso, gridEndIso));
    }
    if (currentView === "gantt" && settings.gantt?.startField && settings.gantt.endField && meta?.doctype?.fields) {
      out.push(...ganttRangeFilters(settings.gantt.startField, settings.gantt.endField, meta.doctype.fields, ganttWindow(ganttAnchor, ganttScale)));
    }
    return out;
  }
  /** The filter sets whose rows fill a spanning calendar, fetched apart and joined; [filters] otherwise. */
  function calendarQueries(filters: any[]): any[][] {
    const calendar = settings.calendar;
    if (currentView !== "calendar" || !calendar?.field || !calendar.endField || !meta?.doctype?.fields) return [filters];
    return calendarSpanFilters(calendar.field, calendar.endField, meta.doctype.fields, gridStartIso, gridEndIso).map((span) => [...filters, ...span]);
  }
  function buildOr() {
    if (!search || !meta || !meta.doctype) return undefined;
    return searchFields(meta.doctype, columns).map((f) => [f, "like", `%${search}%`]);
  }
  async function load() {
    if (!meta) return;
    if (isTreeView) {
      // the tree loads its own levels through /api/tree
      treeReload++;
      loading = false;
      return;
    }
    const version = ++loadVersion;
    loading = true;
    try {
      const cardInfo = resolveCardFields(meta.doctype, settings.card);
      const calendar = settings.calendar;
      const { kanban, gantt } = settings;
      const fields = ["id", "modified", "docstatus", "owner", ...columns.map((c) => c.fieldname!), ...(settings.fields || []),
        ...cardInfo.fetchFields,
        calendar?.field, calendar?.endField, calendar?.titleField || meta.doctype.titleField, calendar?.colorField,
        kanban?.field, kanban?.titleField, kanban?.subtitleField, kanban?.colorField,
        gantt?.startField, gantt?.endField, gantt?.titleField, gantt?.colorField, gantt?.progressField,
      ].filter((field): field is string => !!field);
      // Every requested Dynamic Link needs its sibling type field for both
      // the rendered link and the API's title resolution.
      for (const field of meta.doctype.fields) {
        if (field.fieldname && fields.includes(field.fieldname) && field.fieldtype === "Dynamic Link" && typeof field.options === "string") fields.push(field.options);
      }
      if (statusField && !fields.includes(statusField.fieldname!)) fields.push(statusField.fieldname!);
      const unpaged = (currentView === "calendar" && !!calendar?.field) || (currentView === "kanban" && !!kanban?.field)
        || (currentView === "gantt" && !!gantt?.startField && !!gantt?.endField);
      const order = currentView === "gantt" && gantt?.startField && !orderBy ? `${gantt.startField} asc` : orderBy || undefined;
      const query = { filters: buildFilters(), or_filters: buildOr(), fields: [...new Set(fields)], order_by: order, limit: unpaged ? VIEW_LIMIT : pageSize, start: unpaged ? 0 : start, with_count: true };
      // List and Cards share a query and selection. Normalize unordered query
      // parts so restoring the same filters from the URL also keeps selection.
      const filterSets = calendarQueries(query.filters);
      const queryKey = JSON.stringify({ ...query, doctype,
        filters: filterSets.map((filters) => filters.map((filter) => JSON.stringify(filter)).sort()),
        or_filters: query.or_filters?.map((filter) => JSON.stringify(filter)).sort(),
        fields: [...query.fields].sort(),
      });
      const preserveSelection = queryKey === loadedQueryKey;
      if (!preserveSelection) selected = new Set();
      loadSummary(version, filterSets, query.or_filters);
      const parts = await Promise.all(filterSets.map((filters) => api.list(doctype, { ...query, filters })));
      if (version !== loadVersion) return;
      rows = parts.flatMap((res) => res.rows);
      total = parts.reduce((sum, res) => sum + res.count, 0);
      for (const res of parts) if (res.titles) registerTitles(res.titles);
      selected = preserveSelection ? new Set(rows.filter((row) => selected.has(row.id)).map((row) => row.id)) : new Set();
      loadedQueryKey = queryKey;
      error = "";
    } catch (e: any) { if (version === loadVersion) { error = e.message; showError(e); } } finally { if (version === loadVersion) loading = false; }
  }
  /**
   * One aggregate query per card, over the same filters (and search) as the rows. A card that
   * fails — an aggregate the list does not know, a field the reader may not see — shows a dash
   * and leaves the list and the other cards alone.
   */
  async function loadSummary(version: number, filterSets: any[][], orFilters: any) {
    const cards = settings.summary || [];
    if (!cards.length) { summary = []; return; }
    const values = await Promise.all(cards.map(async (card) => {
      const expression = summaryExpression(card.aggregate);
      const base = { label: card.label, datatype: summaryDatatype(card, meta?.doctype.fields || []), indicator: card.indicator };
      if (!expression) { console.error(`list summary "${card.label}": unknown aggregate ${card.aggregate}`); return { ...base, value: "—", datatype: undefined }; }
      try {
        const parts = await Promise.all(filterSets.map((filters) =>
          api.list(doctype, { filters: summaryFilters(filters, card), or_filters: orFilters, fields: [expression], limit: 1 })));
        return { ...base, value: combineSummary(parts as any[][]) };
      } catch (e) {
        console.error(`list summary "${card.label}"`, e);
        return { ...base, value: "—", datatype: undefined };
      }
    }));
    if (version === loadVersion) summary = values;
  }
  $effect(() => {
    const search = page.url.search;
    if (!meta) return;
    untrack(() => {
      if (!ready || search === lastUrlSearch) return;
      lastUrlSearch = search;
      rememberList();
      applyListState(listStateFromSearchParams(page.url.searchParams, urlFields, defaultListState()));
      load();
    });
  });
  // The cleanup must be registered synchronously: onMount ignores whatever an
  // async callback resolves to, so the subscription would outlive the view.
  onMount(() => {
    let alive = true;
    isMobile = window.innerWidth < 768;
    const onResize = () => {
      isMobile = window.innerWidth < 768;
      const next = resolveView(page.url.searchParams.get("view"));
      if (ready && next !== currentView) { currentView = next; load(); }
    };
    window.addEventListener("resize", onResize);
    // coalesced: a Data Import publishes one list_update per row
    const refresh = coalesce(load);
    const off = subscribe("list_update", (p: any) => { if (alive && p.doctype === doctype) refresh(); });
    (async () => {
      try {
        const m = await getMeta(doctype);
        if (!alive) return; // navigated away while the meta was loading
        meta = m;
        showFilters = filtersOpen(doctype, settings.filtersCollapsed);
        columnChoice = settings.columnChooser === false ? null : loadColumnChoice(columnKey);
        applyListState(listStateFromSearchParams(page.url.searchParams, urlFields, defaultListState()));
        lastUrlSearch = page.url.search;
        rememberList();
        ready = true;
        await load();
      } catch (e: any) { if (alive) { error = e.message; loading = false; showError(e); } }
    })();
    return () => { alive = false; loadVersion++; off(); window.removeEventListener("resize", onResize); clearTimeout(timer); clearTimeout(filterTimer); };
  });
  function onSearch() { clearTimeout(timer); timer = setTimeout(() => updateListState({ ...currentListState(), search, page: 1 }), 250); }
  function sort(f: Field) {
    const cur = orderBy.split(" ");
    updateListState({ ...currentListState(), orderBy: cur[0] === f.fieldname && cur[1] === "asc" ? `${f.fieldname} desc` : `${f.fieldname} asc` });
  }
  function toggle(id: string) { const s = new Set(selected); s.has(id) ? s.delete(id) : s.add(id); selected = s; }
  async function deleteSelected() {
    if (!(await confirm(__("Delete {0} record(s)?", [selected.size]), undefined, { destructive: true }))) return;
    let ok = 0;
    for (const n of selected) { try { await api.remove(doctype, n); ok++; } catch (e) { showError(e); } }
    toast(__("{0} deleted", [ok]), { indicator: "green" });
    load();
  }
  async function runAction(action: ListAction, actionRows: any[]) {
    runningAction = action;
    try {
      await action.onClick(actionRows.map((r) => r.id), { doctype, rows: actionRows, refresh: load });
    } catch (e) {
      showError(e);
    } finally {
      runningAction = null;
      selected = new Set();
      load();
    }
  }
  async function runToolbarAction(action: ListToolbarAction) {
    runningAction = action;
    try {
      await action.onClick({ doctype, filters: buildFilters(), refresh: load });
    } catch (e) {
      showError(e);
    } finally {
      runningAction = null;
      load();
    }
  }
  /**
   * Asks what to export before exporting it. The page on screen is built here
   * (it already has the Link titles resolved); everything the filters match is
   * streamed by the server, which is the only way it can include rows this
   * page never loaded.
   */
  function openExport() {
    const all = total > rows.length;
    dialog({
      title: __("Export"),
      size: "sm",
      fields: [
        {
          // Scope and format are one field, not two. A dialog has no
          // conditional fields, and the pairs are not free: the page on
          // screen is a table of the columns already loaded, so it can be a
          // CSV or a workbook but not NDJSON, and only NDJSON can nest the
          // child tables. Listing the combinations that exist is what stops
          // the dialog from taking a format it would then have to ignore.
          fieldname: "what", fieldtype: "Select", label: __("Export"),
          options: exportChoices,
          optionLabels: [
            __("The page on screen ({0}) as CSV", [rows.length]),
            __("The page on screen ({0}) as XLSX", [rows.length]),
            __("All rows matching the filters ({0}) as CSV", [total]),
            __("All rows matching the filters ({0}) as XLSX", [total]),
            __("All rows matching the filters ({0}) as NDJSON", [total]),
            __("All rows matching the filters ({0}) as NDJSON with the child tables", [total]),
          ],
          default: all ? "all-csv" : "page-csv",
        },
      ],
      primaryLabel: __("Export"),
      primaryAction(v, d) {
        d.hide();
        const choice = exportChoice(String(v.what));
        if (choice.scope === "page") { exportLoadedPage(choice.format === "xlsx" ? "xlsx" : "csv"); return; }
        window.location.href = exportUrl({
          doctype,
          format: choice.format,
          children: choice.children,
          filters: buildFilters(),
          orFilters: buildOr(),
          // a CSV or a workbook is a table: the id and the columns on screen; NDJSON is a whole copy of each row, for an import
          fields: choice.format !== "ndjson" && resolvedColumns ? exportFields(resolvedColumns) : undefined,
        });
      },
    }).show();
  }

  /** Exports the *loaded page* (not the whole result set): the id, always, then the columns on screen, in their order. */
  function exportLoadedPage(format: "csv" | "xlsx") {
    const { header, cells } = pageTable(rows, columns, {
      idLabel: meta!.doctype.idLabel || __("ID"),
      modifiedLabel: resolvedColumns?.showModified ? __("Modified") : undefined,
      format,
      titleOf: getLinkTitle,
    });
    downloadTable(format, exportBaseName(doctype), header, cells, doctypeLabel(doctype));
    if (total > rows.length) toast(__("Exported {0} of {1} rows (the current page)", [rows.length, total]), { indicator: "blue" });
  }
  function cellText(r: any, c: Field) {
    const fx = settings.formatters?.[c.fieldname!];
    if (fx) return fx(r[c.fieldname!], r);
    if (isDocTypeRef(c) && r[c.fieldname!]) return doctypeLabel(r[c.fieldname!]);
    return formatValue(r[c.fieldname!], c);
  }
</script>

{#if error}
  <div class="page">
    <div class="page-head"><h1>{meta?.doctype.label || doctypeLabel(doctype)}</h1></div>
    <div class="card empty">{error}</div>
  </div>
{:else}
<div class="page">
  <div class="page-head">
    <div class="page-title">
      <h1>{meta?.doctype.label || doctypeLabel(doctype)}</h1>
      {#if meta?.doctype.description}<p class="subtitle muted">{meta.doctype.description}</p>{/if}
    </div>
    {#if allowedViews.length > 1}
      <div class="view-switcher">
        {#if allowedViews.includes("tree")}<button class="btn icon" class:active={currentView === "tree"} aria-pressed={currentView === "tree"} onclick={() => setView("tree")} title={__("Tree")} aria-label={__("Tree")}><Icon name="list-tree" size={14} /></button>{/if}
        {#if allowedViews.includes("list")}<button class="btn icon" class:active={currentView === "list"} aria-pressed={currentView === "list"} onclick={() => setView("list")} title={__("List")} aria-label={__("List")}><Icon name="list" size={14} /></button>{/if}
        {#if allowedViews.includes("calendar")}<button class="btn icon" class:active={currentView === "calendar"} aria-pressed={currentView === "calendar"} onclick={() => setView("calendar")} title={__("Calendar")} aria-label={__("Calendar")}><Icon name="calendar" size={14} /></button>{/if}
        {#if allowedViews.includes("kanban")}<button class="btn icon" class:active={currentView === "kanban"} aria-pressed={currentView === "kanban"} onclick={() => setView("kanban")} title={__("Kanban")} aria-label={__("Kanban")}><Icon name="square-kanban" size={14} /></button>{/if}
        {#if allowedViews.includes("gantt")}<button class="btn icon" class:active={currentView === "gantt"} aria-pressed={currentView === "gantt"} onclick={() => setView("gantt")} title={__("Gantt")} aria-label={__("Gantt")}><Icon name="chart-gantt" size={14} /></button>{/if}
        {#if allowedViews.includes("cards")}<button class="btn icon" class:active={currentView === "cards"} aria-pressed={currentView === "cards"} onclick={() => setView("cards")} title={__("Cards")} aria-label={__("Cards")}><Icon name="layout-grid" size={14} /></button>{/if}
      </div>
    {/if}
    {#each actionButtons as { action, rows: actionRows } (action)}
      <button class="btn" class:primary={action.primary} disabled={!!runningAction} onclick={() => runAction(action, actionRows)}>{action.label} ({actionRows.length})</button>
    {/each}
    {#each toolbarButtons as action (action)}
      <button class="btn" class:primary={action.primary} disabled={!!runningAction} onclick={() => runToolbarAction(action)}>{action.label}</button>
    {/each}
    {#if selected.size && meta?.permissions.delete}<button class="btn danger" onclick={deleteSelected}><Icon name="trash" size={14} />{__("Delete")} ({selected.size})</button>{/if}
    {#if !isTreeView}
      <button class="btn" class:active={showFilters} aria-expanded={showFilters} aria-controls="list-filters" onclick={toggleFilters}>
        <Icon name="filter" size={14} />{__("Filters")}{#if activeFilters}<span class="filter-count">{activeFilters}</span>{/if}
      </button>
    {/if}
    {#if currentView === "list" && !isTreeView && resolvedColumns && settings.columnChooser !== false}
      <ColumnMenu resolved={resolvedColumns} candidates={columnChoices} idLabel={meta?.doctype.idLabel || __("ID")} onchange={changeColumns} />
    {/if}
    <button class="btn" onclick={load} title={__("Update")}><Icon name="refresh-cw" size={14} /></button>
    {#if canImport(meta?.permissions)}<button class="btn" onclick={() => (importOpen = true)} title={__("Import")} aria-label={__("Import")}><Icon name="upload" size={14} /></button>{/if}
    {#if meta?.permissions.export}<button class="btn" onclick={openExport} title={__("Export")}><Icon name="download" size={14} /></button>{/if}
    {#if meta?.permissions.create}<a class="btn primary" href={`${wsPrefix}/${seg(doctype)}/new`}><Icon name="plus" size={14} />{__("New")}</a>{/if}
  </div>

  <SharedNotice shared={meta?.doctype.shared} />

  {#if isTreeView}
    <p class="muted small view-notice">{__("Filters apply to the list view")}</p>
  {:else if showFilters}
  <div class="card list-filters" id="list-filters">
    <div class="filter-search">
      <label for="list-search">{__("Search")}</label>
      <input id="list-search" class="input" placeholder={__("Search…")} bind:value={search} oninput={onSearch} />
    </div>
    {#if showDocstatusFilter}
      <div class="select-filter">
        <label for="docstatus-filter">{__("Document status")}</label>
        <select id="docstatus-filter" class="input" bind:value={docstatusFilter} onchange={() => updateListState({ ...currentListState(), docstatusFilter, page: 1 })}>
          <option value="">{__("All")}</option><option value="0">{__("Draft")}</option><option value="1">{__("Submitted")}</option><option value="2">{__("Cancelled")}</option>
        </select>
        {#if docstatusFilter !== ""}<button class="btn icon filter-clear" onclick={() => updateListState({ ...currentListState(), docstatusFilter: "", page: 1 })} title={__("Remove the status filter")} aria-label={__("Remove the status filter")}><Icon name="x" size={14} /></button>{/if}
      </div>
    {/if}
    {#if calendarDay}
      <div class="select-filter labelled">
        <Control field={{ fieldname: "calendar_day", fieldtype: "Date", label: __("Day") }} value={calendarDay} compact
          onchange={(v) => updateListState({ ...currentListState(), calendarDay: v || undefined, page: 1 })} />
        <button class="btn icon filter-clear" onclick={() => updateListState({ ...currentListState(), calendarDay: undefined, page: 1 })}
          title={__("Remove the {0} filter", [__("Day")])} aria-label={__("Remove the {0} filter", [__("Day")])}><Icon name="x" size={14} /></button>
      </div>
    {/if}
    {#each stdFilters as f (f.fieldname)}
      {@const ff = filterField(f)}
      {#if rangeFields.has(f.fieldname!)}
      {@const range = parseRange(filters[f.fieldname!])}
      <div class="select-filter labelled">
        <Control field={{ fieldname: `${f.fieldname}_from`, fieldtype: "Date", label: __("{0} from", [ff.label]) }} value={range.from} compact
          onchange={(v) => updateFilter(f.fieldname!, formatRange(v, range.to))} />
      </div>
      <div class="select-filter labelled">
        <!-- the "to" day takes no day before the "from" one -->
        <Control field={{ fieldname: `${f.fieldname}_to`, fieldtype: "Date", label: __("{0} to", [ff.label]), minDateField: "from" }} value={range.to} compact
          doc={{ from: range.from }}
          onchange={(v) => updateFilter(f.fieldname!, formatRange(range.from, v))} />
        {#if hasValue(filters[f.fieldname!])}
          <button class="btn icon filter-clear" onclick={() => clearFilter(f.fieldname!)} title={__("Remove the {0} filter", [ff.label])} aria-label={__("Remove the {0} filter", [ff.label])}><Icon name="x" size={14} /></button>
        {/if}
      </div>
      {:else}
      <div class="select-filter" class:labelled={!!ff.label}>
        {#if ff.fieldtype === "Check"}<span class="label-spacer" aria-hidden="true">&nbsp;</span>{/if}
        <Control field={ff} value={filters[f.fieldname!]} onchange={(v) => updateFilter(f.fieldname!, v, ff.fieldtype === "Data" || ff.fieldtype === "Autocomplete")} compact extraOptions={settings.filterOptions?.[f.fieldname!] || []} />
        {#if (ff.fieldtype === "Select" || ff.fieldtype === "Data" || ff.fieldtype === "Autocomplete" || ff.fieldtype === "Barcode") && filters[f.fieldname!] !== null && filters[f.fieldname!] !== undefined && filters[f.fieldname!] !== ""}
          <button class="btn icon filter-clear" onclick={() => clearFilter(f.fieldname!)} title={__("Remove the {0} filter", [ff.label])} aria-label={__("Remove the {0} filter", [ff.label])}><Icon name="x" size={14} /></button>
        {/if}
      </div>
      {/if}
    {/each}
    <div class="filter-actions">
      <span class="label-spacer" aria-hidden="true">&nbsp;</span>
      <button class="btn" disabled={!hasActiveFilters} onclick={() => updateListState(clearListFilters(currentListState()))}><Icon name="x" size={14} />{__("Clear filters")}</button>
    </div>
  </div>
  {/if}

  {#if meta && !isTreeView && summary.length}
    <div class="summary">{#each summary as s}<div class="item {s.indicator || ''}"><div class="l">{s.label}</div><div class="v">{formatSummary(s)}</div></div>{/each}</div>
  {/if}

  {#if meta}
    {#if isTreeView}
      <TreeView {meta} {doctype} {wsPrefix} reloadKey={treeReload} settings={settings.tree} bind:search onsearch={onSearch} />
    {:else if currentView === "calendar" && settings.calendar}
      <CalendarView {rows} {meta} {doctype} {wsPrefix} calendar={settings.calendar} viewYear={calendarYear} viewMonth={calendarMonth} onMonthChange={changeMonth}
        onDayClick={calendarDayField ? showDay : undefined} />
    {:else if currentView === "kanban" && settings.kanban}
      {#if total > rows.length}<div class="view-notice muted small">{__("Showing the first {0} of {1} records; narrow the filters to see the rest", [rows.length, total])}</div>{/if}
      <KanbanView {rows} {meta} {doctype} {wsPrefix} {loading} kanban={settings.kanban} onMove={moveCard} />
    {:else if currentView === "gantt" && settings.gantt}
      {#if total > rows.length}<div class="view-notice muted small">{__("Showing the first {0} of {1} records; narrow the filters to see the rest", [rows.length, total])}</div>{/if}
      <GanttView {rows} {meta} {doctype} {wsPrefix} gantt={settings.gantt} scale={ganttScale} anchor={ganttAnchor} onChange={changeGantt} />
    {:else}
      <div class:card={currentView !== "cards"} class="list-results">
        {#if currentView === "cards"}
          <CardView {rows} {meta} {doctype} {wsPrefix} {selected} {settings} {cellText} {loading} onToggle={toggle} />
        {:else}
          <TableView {rows} {meta} {doctype} {wsPrefix} {columns} showID={!!resolvedColumns?.showID} showModified={!!resolvedColumns?.showModified} {selected} {orderBy} {loading} {settings} {cellText} onSort={sort} onToggle={toggle} onSelectAll={(checked) => selected = checked ? new Set(rows.map((r) => r.id)) : new Set()} />
        {/if}
        <div class="pagination" class:card={currentView === "cards"}>
          <span class="muted small">{total} {__("records")}</span>
          <span class="spacer"></span>
          <select class="input" style="width:auto" bind:value={pageSize} onchange={() => updateListState({ ...currentListState(), pageSize: Number(pageSize), page: 1 })}>{#each [20, 50, 100, 500] as n}<option value={n}>{n}</option>{/each}</select>
          <button class="btn sm" disabled={start === 0} onclick={() => updateListState({ ...currentListState(), page: Math.max(1, Math.floor(start / pageSize)) })}><Icon name="chevron-left" size={14} /></button>
          <span class="small muted">{Math.floor(start / pageSize) + 1} / {Math.max(1, Math.ceil(total / pageSize))}</span>
          <button class="btn sm" disabled={start + pageSize >= total} onclick={() => updateListState({ ...currentListState(), page: Math.floor(start / pageSize) + 2 })}><Icon name="chevron-right" size={14} /></button>
        </div>
      </div>
    {/if}
  {/if}
</div>
{/if}

<DataImportModal open={importOpen} {doctype} label={meta?.doctype.label || doctypeLabel(doctype)} permissions={meta?.permissions}
  onclose={() => (importOpen = false)} onimported={load} />

<style>
  .view-switcher { display: flex; }
  .view-switcher .btn { border-radius: 0; }
  .view-switcher .btn:first-child { border-radius: var(--radius) 0 0 var(--radius); }
  .view-switcher .btn:last-child { border-radius: 0 var(--radius) var(--radius) 0; }
  .view-switcher .btn + .btn { margin-left: -1px; }
  .view-switcher .active { color: var(--primary); background: var(--bg); position: relative; border-color: var(--primary); }
  .page-title { flex: 1; min-width: 200px; }
  .subtitle { margin: 2px 0 0; font-size: 13px; }
  .page-head > .btn.active { color: var(--primary); border-color: var(--primary); }
  .filter-count { margin-left: 2px; min-width: 18px; padding: 0 5px; border-radius: 999px; background: var(--primary); color: var(--on-primary); font-size: 11px; line-height: 18px; text-align: center; }
  .list-results { overflow: auto; }
  .view-notice { margin: 0 0 8px; }
  .pagination { display: flex; align-items: center; gap: 8px; padding: 10px 14px; border-top: 1px solid var(--border); }
  .pagination.card { margin-top: 12px; }
  .list-filters { padding: 12px 14px; margin-bottom: 12px; display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 12px 10px; align-items: start; }
  .filter-search { grid-column: span 2; min-width: 0; }
  .filter-search label, .select-filter > label, .label-spacer { display: block; font-size: 12px; color: var(--muted); margin-bottom: 4px; }
  /* Controls with no label above them (Check, the clear button) get a blank spacer the height of a label, so they line up with the inputs. */
  .label-spacer { width: 100%; }
  .select-filter { display: flex; flex-wrap: wrap; column-gap: 4px; row-gap: 0; align-items: flex-start; min-width: 0; }
  .select-filter > label { width: 100%; }
  .select-filter > .input { flex: 1; width: auto; }
  .select-filter :global(.field) { flex: 1; }
  .filter-clear { flex: 0 0 auto; }
  .select-filter.labelled .filter-clear { margin-top: 20px; }
  .filter-actions { align-self: start; }
  @media (max-width: 800px) {
    .list-filters { grid-template-columns: 1fr; }
    .filter-search { grid-column: auto; }
  }
</style>
