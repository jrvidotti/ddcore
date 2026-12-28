// Prelude: runs once per runtime before any app bundle. Defines the registry
// (`__ddcore`), the `ddcore` bridge API and the Document class. Every call to
// Go goes through __host(op, jsonArgs) -> jsonResult.
(function () {
  "use strict";
  const host = globalThis.__host;

  class DDCoreError extends Error {
    // status, when set, overrides the status the type answers with; the Go
    // side honours it only as an HTTP error status (400-599).
    constructor(type, title, message, extra, status) {
      super(message);
      this.name = type || "DDCoreError";
      this.ddcoreType = type || "ValidationError";
      this.title = title || "";
      this.extra = extra;
      if (status !== undefined) this.status = status;
    }
  }
  globalThis.DDCoreError = DDCoreError;

  function toError(e) {
    if (e instanceof DDCoreError) return e;
    const msg = String((e && e.message) || e);
    const i = msg.indexOf("ddcore:{");
    if (i >= 0) {
      try {
        // "ddcore:" is seven characters. Slicing at six left the colon in
        // front of the JSON, the parse always failed, and every typed error
        // raised in Go reached the border as a 500 ScriptError.
        const o = JSON.parse(msg.slice(i + "ddcore:".length));
        // o.status is the status the Go error answered with, so it answers
        // the same after crossing this runtime.
        const err = new DDCoreError(o.type, o.title, o.message, o.extra, o.status);
        // The English template and its arguments, so the HTTP border can still
        // translate the message into the reader's language.
        if (o.key) { err.key = o.key; err.args = o.args; }
        if (o.titleKey) err.titleKey = o.titleKey;
        return err;
      } catch (_) {}
    }
    return e;
  }

  function call(op, args) {
    let r;
    try {
      r = host(op, JSON.stringify(args === undefined ? {} : args));
    } catch (e) {
      throw toError(e);
    }
    return r === "" || r === undefined ? undefined : JSON.parse(r);
  }

  // ---------------------------------------------------------------- registry
  // the keys an extendDoctype object may carry (ExtensionDef in the SDK)
  const EXTENSION_KEYS = ["fields", "set", "doctype", "permissions", "hasPermission", "permissionQuery"];

  const reg = {
    app: "",
    // translation catalogue per language, mirrored from the host on first use
    __cat: {},
    // the site's currency, precision, rounding rule and timezone, mirrored for
    // the same reason and on the same terms: immutable inside a State
    __site: null,
    current: "",
    doctypes: {},
    controllers: {},
    // one entry per extendDoctype call, in load order; Go merges them into the
    // meta so DDL, typegen, the API and the desk all see one truth
    extensions: [],
    // the app that registered each controller, so a second app's
    // defineController is refused instead of silently replacing it
    controllerApp: {},
    reports: {},
    workspaces: {},
    mailTemplates: {},
    printTemplates: {},
    notifications: Object.create(null),
    workflows: Object.create(null),
    workflowsByDoctype: Object.create(null),
    portals: Object.create(null),
    apps: {},
    modules: {},
    modulesByApp: {},
    tests: [],
    register(kind, value) {
      switch (kind) {
        case "doctype": {
          const prev = reg.doctypes[value.name];
          if (prev) {
            throw new DDCoreError("ValidationError", "", "DocType " + value.name + " is defined twice: " +
              prev.app + " (" + prev.sourceFile + ") and " + reg.app + " (" + reg.current + "). " +
              "To add fields to another app's DocType use extendDoctype.");
          }
          value.app = value.app || reg.app;
          value.sourceFile = reg.current;
          reg.doctypes[value.name] = value;
          break;
        }
        case "controller": {
          const owner = reg.controllerApp[value.doctype];
          if (owner !== undefined) {
            throw new DDCoreError("ValidationError", "", "DocType " + value.doctype + " already has a controller, from " +
              owner + ". Use extendDoctype (permissions) or defineApp.docEvents (hooks) to add behaviour from " + reg.app + ".");
          }
          reg.controllerApp[value.doctype] = reg.app;
          reg.controllers[value.doctype] = value.controller;
          break;
        }
        case "extension": {
          // An unknown key is refused, not dropped: `props: { mcp: false }`
          // for `doctype: { mcp: false }` would otherwise load, change nothing
          // and leave in place what it was meant to take away (#185). The
          // keys inside `set` and `doctype` are checked when Go merges them.
          const where = "extendDoctype(" + JSON.stringify(value.doctype) + ") in " + reg.current + ": ";
          const ext = value.ext;
          if (ext === null || typeof ext !== "object" || Array.isArray(ext)) {
            throw new DDCoreError("ValidationError", "", where + "the extension must be an object");
          }
          for (const k of Object.keys(ext)) {
            if (!EXTENSION_KEYS.includes(k)) {
              throw new DDCoreError("ValidationError", "", where + "unknown key " + k + " (" + EXTENSION_KEYS.join(", ") + ")" +
                (k === "props" ? "; DocType properties go in doctype: { … }" : ""));
            }
          }
          const isObj = (v) => v !== null && typeof v === "object" && !Array.isArray(v);
          for (const [k, ok, what] of [
            ["fields", Array.isArray, "a list"], ["permissions", Array.isArray, "a list"],
            ["set", isObj, "an object"], ["doctype", isObj, "an object"],
            ["hasPermission", (v) => typeof v === "function", "a function"],
            ["permissionQuery", (v) => typeof v === "function", "a function"],
          ]) {
            if (ext[k] !== undefined && !ok(ext[k])) throw new DDCoreError("ValidationError", "", where + k + " must be " + what);
          }
          reg.extensions.push({ doctype: value.doctype, app: reg.app, sourceFile: reg.current, ext });
          break;
        }
        case "mail": {
          const prev = reg.mailTemplates[value.name];
          if (prev) {
            throw new DDCoreError("ValidationError", "", "Mail template " + value.name + " is defined twice: " +
              prev.app + " (" + prev.sourceFile + ") and " + reg.app + " (" + reg.current + "). " +
              "A template name is unique across every installed app, like a DocType name.");
          }
          value.app = reg.app;
          value.sourceFile = reg.current;
          reg.mailTemplates[value.name] = value;
          break;
        }
        case "print": {
          const prev = reg.printTemplates[value.name];
          if (prev) {
            throw new DDCoreError("ValidationError", "", "Print template " + value.name + " is defined twice: " +
              prev.app + " (" + prev.sourceFile + ") and " + reg.app + " (" + reg.current + "). " +
              "A template name is unique across every installed app, like a DocType name.");
          }
          if (!value || typeof value.name !== "string" || !value.name.trim()) throw new DDCoreError("ValidationError", "", "Print template: name is required");
          if (!value.doctype || typeof value.doctype !== "string") throw new DDCoreError("ValidationError", "", "Print template " + value.name + ": doctype is required");
          if (typeof value.body !== "function") throw new DDCoreError("ValidationError", "", "Print template " + value.name + ": body must be a function");
          value.app = reg.app;
          value.sourceFile = reg.current;
          reg.printTemplates[value.name] = value;
          break;
        }
        case "notification": {
          const fail = (message) => { throw new DDCoreError("ValidationError", "", "Notification " + (value?.name || "<unnamed>") + ": " + message); };
          if (!value || typeof value.name !== "string" || !value.name.trim()) fail("name is required");
          if (reg.notifications[value.name]) fail("name is defined twice");
          if (typeof value.doctype !== "string" || !value.doctype.trim()) fail("doctype is required");
          if ((value.event !== undefined) === (value.date !== undefined)) fail("declare exactly one event or date trigger");
          if (value.event !== undefined && !["on_insert", "on_update", "on_submit", "on_cancel"].includes(value.event)) fail("invalid event");
          if (value.date !== undefined && (!value.date || typeof value.date.field !== "string" || !value.date.field || !Number.isSafeInteger(value.date.days))) fail("date requires field and integer days");
          const fn = (v, label) => {
            if (typeof v !== "function" || v.constructor?.name === "AsyncFunction" || v.constructor?.name === "GeneratorFunction") fail(label + " must be a synchronous function");
          };
          if (value.condition !== undefined) fn(value.condition, "condition");
          if (value.resolveWhen !== undefined) fn(value.resolveWhen, "resolveWhen");
          fn(value.recipients, "recipients");
          if (!value.desk && !value.email) fail("declare at least one channel");
          if (value.desk) { fn(value.desk.title, "desk.title"); fn(value.desk.message, "desk.message"); if (value.desk.url !== undefined) fn(value.desk.url, "desk.url"); }
          if (value.email) {
            if (typeof value.email.template !== "string" || !value.email.template.trim()) fail("email.template is required");
            fn(value.email.args, "email.args");
          }
          value.app = reg.app;
          value.sourceFile = reg.current;
          reg.notifications[value.name] = value;
          break;
        }
        case "workflow": {
          const fail = (msg) => { throw new DDCoreError("ValidationError", "", "Workflow " + (value?.name || "<unnamed>") + ": " + msg); };
          if (!value || typeof value.name !== "string" || !value.name.trim()) fail("name is required");
          if (reg.workflows[value.name]) fail("name is defined twice");
          if (typeof value.doctype !== "string" || !value.doctype.trim()) fail("doctype is required");
          if (reg.workflowsByDoctype[value.doctype]) fail("DocType " + value.doctype + " already has a workflow defined");
          if (typeof value.initialState !== "string" || !value.initialState.trim()) fail("initialState is required");
          if (!Array.isArray(value.states) || value.states.length === 0) fail("states array is required");
          if (!Array.isArray(value.transitions) || value.transitions.length === 0) fail("transitions array is required");
          const stateNames = new Set(value.states.map((s) => s.state));
          if (!stateNames.has(value.initialState)) fail("initialState must exist in states");
          value.states.forEach((s) => {
            if (s.docstatus !== undefined && s.docstatus !== 0 && s.docstatus !== 1 && s.docstatus !== 2) fail("state " + s.state + ": docstatus must be 0, 1 or 2");
          });
          value.transitions.forEach((tr, i) => {
            if (!stateNames.has(tr.state)) fail("transition " + i + " state '" + tr.state + "' does not exist in states");
            if (!stateNames.has(tr.nextState)) fail("transition " + i + " nextState '" + tr.nextState + "' does not exist in states");
            if (!tr.action) fail("transition " + i + " action is required");
            if (!tr.allowed) fail("transition " + i + " allowed role is required");
            if (tr.requireComment !== undefined && typeof tr.requireComment !== "boolean") fail("transition " + i + " requireComment must be a boolean");
            if (tr.condition !== undefined) {
              if (typeof tr.condition !== "function" || tr.condition.constructor?.name === "AsyncFunction" || tr.condition.constructor?.name === "GeneratorFunction") {
                fail("transition " + i + " condition must be a function");
              }
            }
          });
          value.app = reg.app;
          value.sourceFile = reg.current;
          value.stateField = value.stateField || "workflow_state";
          reg.workflows[value.name] = value;
          reg.workflowsByDoctype[value.doctype] = value.name;
          break;
        }
        case "portal": {
          // the shape is checked here, the fields against the meta in Go
          // (Portal.ValidateTarget), where every app's DocTypes are known
          const fail = (msg) => { throw new DDCoreError("ValidationError", "", "Portal " + (value?.name || "<unnamed>") + ": " + msg); };
          if (!value || typeof value.name !== "string" || !value.name.trim()) fail("name is required");
          if (reg.portals[value.name]) fail("name is defined twice: " + reg.portals[value.name].app + " (" + reg.portals[value.name].sourceFile + ") and " + reg.app + " (" + reg.current + ")");
          if (!value.identity || typeof value.identity.doctype !== "string" || typeof value.identity.userField !== "string") fail("identity needs doctype and userField");
          if (!Array.isArray(value.pages) || value.pages.length === 0) fail("pages array is required");
          value.app = reg.app;
          value.sourceFile = reg.current;
          reg.portals[value.name] = value;
          break;
        }
        case "report":
          value.app = reg.app;
          reg.reports[value.name] = value;
          break;
        case "workspace":
          value.app = reg.app;
          reg.workspaces[value.name] = value;
          break;
        case "app":
          reg.apps[reg.app] = value;
          break;
        case "module":
          reg.modules[value.path] = value;
          (reg.modulesByApp[reg.app] ||= []).push(value.path);
          break;
      }
    },
  };
  globalThis.__ddcore = reg;

  const stripFns = (o) =>
    JSON.parse(JSON.stringify(o, (k, v) => (typeof v === "function" ? undefined : v)));

  const extensionsOf = (doctype) => reg.extensions.filter((x) => x.doctype === doctype);

  // Go merges the extensions into the meta and hands the result back, so that
  // `ddcore.getMeta()` and the Document internals read the same DocType the
  // database, the API and the desk see — not the one this app happened to
  // declare. Called once per runtime, before it serves anything.
  reg.applyMeta = function (json) {
    const merged = JSON.parse(json);
    for (const n in merged) reg.doctypes[n] = merged[n];
  };

  // Snapshot of everything Go needs to know (no functions).
  reg.meta = function () {
    const whitelisted = [];
    const patches = [];
    for (const path in reg.modules) {
      const m = reg.modules[path];
      const ex = m.exports || {};
      for (const k of Object.keys(ex)) {
        const fn = ex[k];
        if (typeof fn === "function" && fn.__whitelisted) whitelisted.push({ path: path + "." + k, opts: fn.__whitelisted });
      }
      if (/\.patches\.[^.]+$/.test(path)) {
        const def = patchDef(m);
        if (def) {
          patches.push({
            app: path.split(".")[0], name: path.split(".").pop(), path,
            phase: def.phase === "beforeSchema" ? "beforeSchema" : "afterSchema",
            description: def.description || "",
          });
        }
      }
    }
    const reports = {};
    for (const n in reg.reports) reports[n] = stripFns(reg.reports[n]);
    const workspaces = {};
    for (const n in reg.workspaces) workspaces[n] = stripFns(reg.workspaces[n]);
    // stripFns drops `subject` and `body`: Go never renders a template, it only
    // needs to know one exists and whether its arguments may be stored.
    const mailTemplates = {};
    for (const n in reg.mailTemplates) mailTemplates[n] = stripFns(reg.mailTemplates[n]);
    const printTemplates = {};
    for (const n in reg.printTemplates) printTemplates[n] = stripFns(reg.printTemplates[n]);
    const notifications = Object.create(null);
    for (const n in reg.notifications) notifications[n] = { ...stripFns(reg.notifications[n]), desk: !!reg.notifications[n].desk, resolve: !!reg.notifications[n].resolveWhen };
    const workflows = {};
    for (const n in reg.workflows) {
      const wf = reg.workflows[n];
      workflows[n] = {
        name: wf.name,
        doctype: wf.doctype,
        stateField: wf.stateField || "workflow_state",
        initialState: wf.initialState,
        app: wf.app,
        sourceFile: wf.sourceFile,
        states: wf.states.map((s) => ({
          state: s.state,
          docstatus: s.docstatus !== undefined ? s.docstatus : 0,
          allowEdit: s.allowEdit || "",
          updateFields: s.updateFields || null,
        })),
        transitions: wf.transitions.map((t, idx) => ({
          index: idx,
          state: t.state,
          action: t.action,
          nextState: t.nextState,
          allowed: Array.isArray(t.allowed) ? t.allowed : [t.allowed],
          allowSelfApproval: t.allowSelfApproval !== false,
          hasCondition: typeof t.condition === "function",
          requireComment: t.requireComment === true,
        })),
      };
    }
    const portals = {};
    for (const n in reg.portals) {
      const p = stripFns(reg.portals[n]);
      portals[n] = {
        name: p.name, title: p.title || p.name, app: p.app, sourceFile: p.sourceFile,
        roles: Array.isArray(p.roles) ? p.roles : (p.roles ? [p.roles] : []),
        identity: p.identity,
        pages: (p.pages || []).map((pg) => Object.assign({}, pg, { kind: pg.kind || "list" })),
      };
    }
    const apps = {};
    for (const n in reg.apps) {
      const a = stripFns(reg.apps[n]);
      a.hasAfterInstall = typeof reg.apps[n].afterInstall === "function";
      a.hasAfterMigrate = typeof reg.apps[n].afterMigrate === "function";
      a.hasOnTenantCreate = typeof reg.apps[n].onTenantCreate === "function";
      a.hasOnBoot = typeof reg.apps[n].onBoot === "function";
      // credential sign-in providers: Go needs to know which hooks exist
      const prov = (reg.apps[n].auth && reg.apps[n].auth.providers) || {};
      for (const id in prov) {
        const src = prov[id] || {};
        const out = (a.auth && a.auth.providers && a.auth.providers[id]) || {};
        out.hasEnabled = typeof src.enabled === "function";
        out.hasVerify = typeof src.verify === "function";
        out.hasAfterSignIn = typeof src.afterSignIn === "function";
        if (a.auth && a.auth.providers) a.auth.providers[id] = out;
      }
      apps[n] = a;
    }
    const doctypes = {};
    for (const n in reg.doctypes) {
      const d = stripFns(reg.doctypes[n]);
      d.hasController = !!reg.controllers[n];
      const c = reg.controllers[n] || {};
      d.methods = Object.keys(c.methods || {});
      // an extension's permission hooks count too: the flags are what Go uses
      // to decide whether to cross the bridge at all (meta.HasController)
      d.hasPermissionHook = typeof c.hasPermission === "function" || extensionsOf(n).some((x) => typeof x.ext.hasPermission === "function");
      d.hasPermissionQuery = typeof c.permissionQuery === "function" || extensionsOf(n).some((x) => typeof x.ext.permissionQuery === "function");
      doctypes[n] = d;
    }
    // flattened for Go, and `doctype` at this level is the *target* — the
    // DocType-level overrides travel as `props` so the two cannot collide
    const extensions = reg.extensions.map((x) => {
      const ext = stripFns(x.ext);
      return { doctype: x.doctype, app: x.app, sourceFile: x.sourceFile,
        fields: ext.fields, set: ext.set, props: ext.doctype, permissions: ext.permissions };
    });
    return JSON.stringify({ doctypes, reports, workspaces, mailTemplates, printTemplates, notifications, workflows, portals, apps, whitelisted, patches, extensions });
  };

  const notificationCall = (fn, doc, before, context) => {
    const result = fn(doc, before, context);
    if (result && typeof result.then === "function") throw new DDCoreError("ValidationError", "", "Notification functions must be synchronous");
    return result;
  };
  // the context is frozen: every function of the rule sees the same one
  const notificationInput = (name, docJSON, beforeJSON, contextJSON) => {
    const rule = reg.notifications[name];
    if (!rule) throw new DDCoreError("DoesNotExistError", "", "Notification rule does not exist: " + name);
    const context = Object.assign({ workflow: null }, contextJSON ? JSON.parse(contextJSON) : {});
    if (context.workflow) Object.freeze(context.workflow);
    return [rule, JSON.parse(docJSON), beforeJSON ? JSON.parse(beforeJSON) : null, Object.freeze(context)];
  };
  reg.evaluateNotification = function (name, docJSON, beforeJSON, contextJSON) {
    const [rule, doc, before, context] = notificationInput(name, docJSON, beforeJSON, contextJSON);
    if (rule.condition) {
      const matches = notificationCall(rule.condition, doc, before, context);
      if (typeof matches !== "boolean") throw new DDCoreError("ValidationError", "", "Notification condition must return a boolean");
      if (!matches) return JSON.stringify({ matches: false, recipients: [] });
    }
    const recipients = notificationCall(rule.recipients, doc, before, context);
    if (!Array.isArray(recipients) || recipients.some((v) => typeof v !== "string" || !v.trim())) throw new DDCoreError("ValidationError", "", "Notification recipients must return User names");
    return JSON.stringify({ matches: true, recipients: [...new Set(recipients)] });
  };
  // Whether the rule's open occurrences on this document stopped being relevant.
  reg.resolveNotification = function (name, docJSON, beforeJSON, contextJSON) {
    const [rule, doc, before, context] = notificationInput(name, docJSON, beforeJSON, contextJSON);
    if (!rule.resolveWhen) return "false";
    const resolved = notificationCall(rule.resolveWhen, doc, before, context);
    if (typeof resolved !== "boolean") throw new DDCoreError("ValidationError", "", "Notification resolveWhen must return a boolean");
    return String(resolved);
  };
  reg.renderNotification = function (name, docJSON, beforeJSON, contextJSON) {
    const [rule, doc, before, context] = notificationInput(name, docJSON, beforeJSON, contextJSON);
    const result = {};
    if (rule.desk) {
      result.title = notificationCall(rule.desk.title, doc, before, context);
      result.message = notificationCall(rule.desk.message, doc, before, context);
      if (typeof result.title !== "string" || typeof result.message !== "string") throw new DDCoreError("ValidationError", "", "Notification title and message must be plain text strings");
      const url = rule.desk.url ? notificationCall(rule.desk.url, doc, before, context) : "";
      if (url !== null && url !== undefined && typeof url !== "string") throw new DDCoreError("ValidationError", "", "Notification desk.url must return a string or null");
      result.url = url || "";
    }
    if (rule.email) {
      result.emailArgs = notificationCall(rule.email.args, doc, before, context);
      if (!result.emailArgs || typeof result.emailArgs !== "object" || Array.isArray(result.emailArgs)) throw new DDCoreError("ValidationError", "", "Notification email args must be an object");
    }
    return JSON.stringify(result);
  };

  reg.evaluateWorkflowCondition = function (name, transitionIndex, docJSON) {
    const wf = reg.workflows[name];
    if (!wf) throw new DDCoreError("ValidationError", "", "Unknown workflow: " + name);
    const tr = wf.transitions[transitionIndex];
    if (!tr) throw new DDCoreError("ValidationError", "", "Unknown transition index: " + transitionIndex);
    if (!tr.condition) return "true";
    const doc = docJSON ? JSON.parse(docJSON) : {};
    const res = tr.condition(doc);
    if (res && typeof res.then === "function") throw new DDCoreError("ValidationError", "", "Workflow condition must be synchronous");
    return res ? "true" : "false";
  };

  // -------------------------------------------------------------------- mail

  // The only vocabulary an app has for a message body. Everything is coerced to
  // a string here so a template cannot hand the renderer an object and discover
  // "[object Object]" in someone's inbox.
  const mailBlocks = {
    p: (text) => ({ type: "p", text: String(text ?? "") }),
    h: (text) => ({ type: "h", text: String(text ?? "") }),
    button: (text, url) => ({ type: "button", text: String(text ?? ""), url: String(url ?? "") }),
    table: (head, rows) => ({
      type: "table",
      head: (head || []).map((c) => String(c ?? "")),
      rows: (rows || []).map((r) => (r || []).map((c) => String(c ?? ""))),
    }),
    rule: () => ({ type: "rule" }),
  };

  // Renders a template in the reader's language rather than the caller's. The
  // catalogue `_()` reads is chosen by __ddcoreLang, so swapping it around the
  // call is all it takes — and restoring it in a finally is what keeps an
  // exception inside a template from leaving the whole VM speaking Portuguese.
  reg.renderMail = function (name, args, lang) {
    const t = reg.mailTemplates[name];
    if (!t) {
      throw new DDCoreError("DoesNotExistError", "", "Mail template " + String(name) + " does not exist");
    }
    const previous = globalThis.__ddcoreLang;
    if (lang) globalThis.__ddcoreLang = lang;
    try {
      return {
        subject: String(t.subject ? t.subject(args) : ""),
        blocks: (t.body ? t.body(args, mailBlocks) : []) || [],
      };
    } finally {
      globalThis.__ddcoreLang = previous;
    }
  };

  const printBlocks = {
    header: (title, opts = {}) => ({
      type: "header",
      title: String(title ?? ""),
      subtitle: opts && opts.subtitle ? String(opts.subtitle) : undefined,
      badge: opts && opts.badge ? String(opts.badge) : undefined,
      badgeColor: opts && opts.badgeColor ? String(opts.badgeColor) : undefined,
    }),
    keyValues: (pairs, opts = {}) => ({
      type: "keyValues",
      columns: Number(opts && opts.columns) || 2,
      pairs: (pairs || []).map(([k, v]) => [String(k ?? ""), String(v ?? "")]),
    }),
    section: (title, blocks = []) => ({
      type: "section",
      title: title ? String(title) : undefined,
      blocks: Array.isArray(blocks) ? blocks : [],
    }),
    table: (headers, rows, opts = {}) => ({
      type: "table",
      headers: (headers || []).map((h) => String(h ?? "")),
      rows: (rows || []).map((r) => (r || []).map((c) => String(c ?? ""))),
      aligns: (opts && opts.aligns || []).map((a) => String(a)),
    }),
    totals: (rows) => ({
      type: "totals",
      pairs: (rows || []).map(([k, v]) => [String(k ?? ""), String(v ?? "")]),
    }),
    p: (text) => ({ type: "p", text: String(text ?? "") }),
    h: (level, text) => ({ type: "h", level: Number(level) || 2, text: String(text ?? "") }),
    h1: (text) => ({ type: "h", level: 1, text: String(text ?? "") }),
    h2: (text) => ({ type: "h", level: 2, text: String(text ?? "") }),
    h3: (text) => ({ type: "h", level: 3, text: String(text ?? "") }),
    rule: () => ({ type: "rule" }),
    divider: () => ({ type: "rule" }),
    pageBreak: () => ({ type: "pageBreak" }),
    // richText renders a Text Editor value as the markup it is, cleaned by the
    // server's allowlist. `raw`/`html` stay the unchecked escape hatch.
    richText: (html, title) => ({ type: "richText", html: String(html ?? ""), title: String(title ?? "") }),
    markdown: (text, title) => ({ type: "markdown", text: String(text ?? ""), title: String(title ?? "") }),
    pre: (text, title) => ({ type: "pre", text: String(text ?? ""), title: String(title ?? "") }),
    // barcode draws a value as vectors: Code128 (the default), EAN-13 or QR.
    // A value the symbology refuses prints as text.
    barcode: (value, symbology, title) => ({
      type: "barcode", text: String(value ?? ""), symbology: String(symbology ?? ""), title: String(title ?? ""),
    }),
    // signature prints a Signature field's PNG data URL as an image. Anything
    // that is not one prints as nothing.
    signature: (dataUrl, title) => ({ type: "signature", text: String(dataUrl ?? ""), title: String(title ?? "") }),
    // image prints the image a File holds — an Attach Image value, or a File
    // id — inlined by the server as the user printing reads it, so a private
    // file reaches the PDF. Anything else prints as nothing.
    image: (file, opts) => ({
      type: "image", text: String(file ?? ""), title: String(opts?.title ?? ""),
      maxHeight: String(opts?.maxHeight ?? ""), maxWidth: String(opts?.maxWidth ?? ""),
    }),
    raw: (html) => ({ type: "raw", html: String(html ?? "") }),
    html: (html) => ({ type: "raw", html: String(html ?? "") }),
    columns: (cols) => ({
      type: "columns",
      cells: (Array.isArray(cols) ? cols : []).map((cell) => (Array.isArray(cell) ? cell : [])),
    }),
  };

  const formatNumberHelper = (val, decimals, lang) => {
    const n = Number(val) || 0;
    const dec = decimals !== undefined ? decimals : 2;
    const parts = n.toFixed(dec >= 0 ? dec : 2).split(".");
    let intPart = parts[0];
    const fracPart = parts[1];
    const isPT = (lang || "").toLowerCase().startsWith("pt");
    const thousandsSep = isPT ? "." : ",";
    const decimalSep = isPT ? "," : ".";
    const sign = intPart.startsWith("-") ? "-" : "";
    if (sign) intPart = intPart.slice(1);
    const grouped = intPart.replace(/\B(?=(\d{3})+(?!\d))/g, thousandsSep);
    if (dec === 0) return sign + grouped;
    return sign + grouped + decimalSep + (fracPart || "00");
  };

  const makePrintContext = (lang) => {
    const l = lang || globalThis.__ddcoreLang || "en";
    return {
      // the site's places, or the caller's — a field in whole units passes 0
      formatCurrency: (val, decimals) => {
        const p = decimals ?? utils.currencyPrecision();
        return formatNumberHelper(utils.roundTo(Number(val) || 0, p), p, l);
      },
      formatDate: (val) => {
        if (!val) return "";
        const s = String(val).trim();
        const m = s.match(/^(\d{4})-(\d{2})-(\d{2})/);
        if (m) {
          if (l.toLowerCase().startsWith("pt")) return `${m[3]}/${m[2]}/${m[1]}`;
          return `${m[1]}-${m[2]}-${m[3]}`;
        }
        return s;
      },
      formatDateTime: (val) => {
        if (!val) return "";
        return String(val);
      },
      formatNumber: (val, decimals = 2) => formatNumberHelper(val, decimals, l),
    };
  };

  reg.renderPrint = function (name, docJSON, lang) {
    const t = reg.printTemplates[name];
    if (!t) {
      throw new DDCoreError("DoesNotExistError", "", "Print template " + String(name) + " does not exist");
    }
    const previous = globalThis.__ddcoreLang;
    if (lang) globalThis.__ddcoreLang = lang;
    try {
      const ctx = makePrintContext(globalThis.__ddcoreLang);
      const doc = typeof docJSON === "string" ? JSON.parse(docJSON) : docJSON;
      const wrappedDoc = doc instanceof Document ? doc : new Document(doc);
      const blocks = (t.body ? t.body(wrappedDoc, printBlocks, ctx) : []) || [];
      return JSON.stringify({ blocks });
    } finally {
      globalThis.__ddcoreLang = previous;
    }
  };

  // ---------------------------------------------------------------- Document
  const DOC_INTERNAL = new Set(["flags", "__before"]);
  // Copies a document's data, never its per-write state: flags and __before
  // are set by the write, so a "flags" key in a client's body cannot hand the
  // hooks the flags of a server write (#104).
  const assignData = (doc, data) => {
    for (const k of Object.keys(data || {})) if (!DOC_INTERNAL.has(k)) doc[k] = data[k];
  };

  class Document {
    constructor(data) {
      Object.defineProperty(this, "flags", { value: {}, enumerable: false, writable: true });
      Object.defineProperty(this, "__before", { value: undefined, enumerable: false, writable: true });
      assignData(this, data);
      this._wrapChildren();
    }
    _wrapChildren() {
      for (const k of Object.keys(this)) {
        const v = this[k];
        if (Array.isArray(v)) {
          for (const row of v) if (row && typeof row === "object" && !(row instanceof ChildRow)) Object.setPrototypeOf(row, ChildRow.prototype);
        }
      }
    }
    toJSON() {
      const o = {};
      for (const k of Object.keys(this)) if (!DOC_INTERNAL.has(k)) o[k] = this[k];
      return o;
    }
    _apply(data) {
      for (const k of Object.keys(this)) delete this[k];
      assignData(this, data);
      this._wrapChildren();
      return this;
    }
    // A write carries doc.flags to its hooks and brings back what they left.
    // The object is refilled, not replaced: a reference the caller kept stays
    // the document's flags.
    _written(res) {
      for (const k of Object.keys(this.flags)) delete this.flags[k];
      Object.assign(this.flags, res.flags);
      return this._apply(res.doc);
    }
    insert(opts) { return this._written(call("doc.insert", { doc: this, flags: this.flags, opts })); }
    save(opts) { return this._written(call("doc.save", { doc: this, flags: this.flags, opts })); }
    submit() { this.docstatus = 1; return this.save(); }
    cancel() { return this._written(call("doc.cancel", { doc: this, flags: this.flags })); }
    applyWorkflow(action, opts) { return this._apply(call("doc.applyWorkflow", { doctype: this.doctype, id: this.id, action, opts })); }
    delete(opts) { call("doc.delete", { doctype: this.doctype, id: this.id, flags: this.flags, opts }); }
    reload(opts) { return this._apply(call("getDoc", { doctype: this.doctype, id: this.id, opts })); }
    dbSet(field, value) {
      const values = typeof field === "object" ? field : { [field]: value };
      const res = call("doc.dbSet", { doctype: this.doctype, id: this.id, values });
      Object.assign(this, values);
      // the bridge also updated `modified`: without this, the next save()
      // would fail with TimestampMismatch without anyone having edited the document.
      if (res && res.modified) this.modified = res.modified;
      return this;
    }
    append(fieldname, row) {
      const rows = (this[fieldname] ||= []);
      const meta = reg.doctypes[this.doctype];
      const f = meta && meta.fields.find((x) => x.fieldname === fieldname);
      const r = Object.assign(Object.create(ChildRow.prototype), {
        doctype: f ? f.options : undefined,
        parent: this.id, parenttype: this.doctype, parentfield: fieldname,
        idx: rows.length + 1, docstatus: this.docstatus || 0,
      }, row || {});
      rows.push(r);
      return r;
    }
    get(f) { return this[f]; }
    set(f, v) { this[f] = v; return this; }
    getDoc() { return this.toJSON(); }
    isNew() { return !!this.__islocal; }
    getDocBeforeSave() { return this.__before; }
    hasValueChanged(f) {
      const b = this.__before;
      if (!b) return true;
      return JSON.stringify(b[f] === undefined ? null : b[f]) !== JSON.stringify(this[f] === undefined ? null : this[f]);
    }
    runMethod(name, args) { return reg.runMethodOn(this, name, args || {}); }
    getTitle() {
      const meta = reg.doctypes[this.doctype];
      return (meta && meta.titleField && this[meta.titleField]) || this.id;
    }
  }
  class ChildRow {
    toJSON() {
      const o = {};
      for (const k of Object.keys(this)) o[k] = this[k];
      return o;
    }
  }
  globalThis.Document = Document;
  reg.makeDoc = (data) => new Document(data);

  // ---------------------------------------------------------------- ddcore API
  function makeContext() { return call("session"); }

  // ------------------------------------------------- the decimal rounding rule
  //
  // Shared with internal/num (Go) and desk/src/lib/round.ts. All three are
  // asserted against internal/num/testdata/rounding.json: two copies of a table
  // drift, and the day they drift is the day a form and the database disagree
  // about a cent.

  /**
   * The number's shortest decimal representation, as [negative, int, frac].
   *
   * String(n) is that representation already, except that JS switches to
   * exponent notation at 1e21 and below 1e-6 where Go's %f never does. Those
   * magnitudes are past anything a money column holds, so they are expanded
   * rather than handled: the answer has to be the same in both languages.
   */
  function decimalDigits(n) {
    let s = String(n);
    const neg = s[0] === "-";
    if (neg) s = s.slice(1);
    const e = s.indexOf("e");
    if (e >= 0) {
      const exp = Number(s.slice(e + 1));
      let [i, f = ""] = s.slice(0, e).split(".");
      if (exp >= 0) {
        const pad = exp - f.length;
        s = pad >= 0 ? i + f + "0".repeat(pad) : i + f.slice(0, exp) + "." + f.slice(exp);
      } else {
        s = "0." + "0".repeat(-exp - i.length) + i + f;
      }
    }
    const dot = s.indexOf(".");
    return dot < 0 ? [neg, s, ""] : [neg, s.slice(0, dot), s.slice(dot + 1)];
  }

  // Decides on the discarded digits alone: a leading digit above or below 5
  // settles it, and a leading 5 with anything non-zero after it is above half,
  // not at it.
  function roundsUp(kept, rest, mode) {
    if (!rest || rest[0] < "5") return false;
    if (rest[0] > "5" || /[1-9]/.test(rest.slice(1))) return true;
    if (mode === "bankers") return (kept.charCodeAt(kept.length - 1) - 48) % 2 === 1;
    return true;
  }

  function increment(d) {
    const b = d.split("");
    for (let i = b.length - 1; i >= 0; i--) {
      if (b[i] !== "9") { b[i] = String.fromCharCode(b[i].charCodeAt(0) + 1); return b.join(""); }
      b[i] = "0";
    }
    return "1" + b.join("");
  }

  function insertPoint(d, p) {
    if (p === 0) return d;
    while (d.length <= p) d = "0" + d;
    return d.slice(0, d.length - p) + "." + d.slice(d.length - p);
  }

  function site() {
    return reg.__site || (reg.__site = call("site") || { currency: "USD", currencyPrecision: 2, rounding: "commercial", timezone: "UTC" });
  }

  const utils = {
    flt(v, precision) {
      if (v === null || v === undefined || v === "") return 0;
      let n = typeof v === "number" ? v : parseFloat(String(v).replace(/,/g, ""));
      if (isNaN(n)) n = 0;
      if (precision !== undefined) n = utils.roundTo(n, precision);
      return n;
    },
    cint(v) { const n = parseInt(v, 10); return isNaN(n) ? 0 : n; },
    cstr(v) { return v === null || v === undefined ? "" : String(v); },
    /**
     * Rounds n to p decimal places under the site's rule.
     *
     * The rounding is defined over the number's shortest decimal
     * representation — the digits String(n) prints — and not over the binary
     * double, because someone who types 1.005 stores 1.00499999999999989 and
     * expects to get 1.01 back. This is the same algorithm internal/num
     * implements in Go, asserted against the same table of values, which is
     * what lets a total computed here agree with the total the server stores.
     *
     * What was here multiplied by a power of ten and called Math.round. That
     * is asymmetric: it turned 1.005 into 1.01 and -1.005 into -1.00, so a
     * credit and a debit of the same size did not cancel.
     */
    roundTo(n, p = 2, mode) {
      if (typeof n !== "number" || !isFinite(n) || p < 0) return n;
      const digits = decimalDigits(n);
      if (digits === null) return n;
      let [neg, intPart, frac] = digits;
      if (frac.length <= p) return n;
      let kept = intPart + frac.slice(0, p);
      const rest = frac.slice(p);
      if (roundsUp(kept, rest, mode || site().rounding)) kept = increment(kept);
      const out = (neg ? "-" : "") + insertPoint(kept, p);
      const v = Number(out);
      return v === 0 ? 0 : v;
    },
    /** How many decimal places a Currency value has on this site. */
    currencyPrecision() { return site().currencyPrecision; },
    /** Rounds a value the way the server is about to store it. */
    roundCurrency(v) { return utils.roundTo(utils.flt(v), site().currencyPrecision); },
    /**
     * Splits a total into n parts at the site's currency precision whose sum
     * is exactly the total.
     *
     * Rounding each of three thirds of 100.00 gives 33.33 three times, and the
     * invoice is a cent short of itself. The residue is placed on the earliest
     * parts — a decision, not an accident: the instalments a customer pays
     * first absorb it, and the schedule is the same every time it is computed.
     */
    splitAmount(total, n) {
      n = utils.cint(n);
      if (n < 1) throw new Error("splitAmount: n must be at least 1");
      const p = site().currencyPrecision;
      const unit = Math.pow(10, p);
      const cents = Math.round(utils.roundCurrency(total) * unit);
      const base = Math.trunc(cents / n);
      let residue = cents - base * n; // carries the sign of the total
      const step = residue < 0 ? -1 : 1;
      const out = [];
      for (let i = 0; i < n; i++) {
        let c = base;
        if (residue !== 0) { c += step; residue -= step; }
        out.push(utils.roundTo(c / unit, p));
      }
      return out;
    },
    getdate(v) {
      if (v instanceof Date) return new Date(Date.UTC(v.getUTCFullYear(), v.getUTCMonth(), v.getUTCDate()));
      if (!v) return utils.getdate(utils.nowdate());
      const s = String(v).slice(0, 10);
      const parts = s.split("-").map(Number);
      const y = parts[0], m = parts[1] || 1, d = parts[2] !== undefined && !isNaN(parts[2]) ? parts[2] : 1;
      return new Date(Date.UTC(y, m - 1, d));
    },
    formatDate(v, fmt) {
      if (!v) return "";
      const d = utils.getdate(v);
      const y = d.getUTCFullYear(), m = String(d.getUTCMonth() + 1).padStart(2, "0"), dd = String(d.getUTCDate()).padStart(2, "0");
      if (fmt === "dd/mm/yyyy") return `${dd}/${m}/${y}`;
      return `${y}-${m}-${dd}`;
    },
    nowdate() { return call("nowdate"); },
    today() { return call("nowdate"); },
    now() { return call("now"); },
    addDays(d, n) { const x = utils.getdate(d); x.setUTCDate(x.getUTCDate() + n); return utils.formatDate(x); },
    addMonths(d, n) {
      const x = utils.getdate(d);
      const y = x.getUTCFullYear(), m = x.getUTCMonth() + n, day = x.getUTCDate();
      const last = new Date(Date.UTC(y, m + 1, 0)).getUTCDate();
      return utils.formatDate(new Date(Date.UTC(y, m, Math.min(day, last))));
    },
    addYears(d, n) { return utils.addMonths(d, 12 * n); },
    getFirstDay(d) { const x = utils.getdate(d); x.setUTCDate(1); return utils.formatDate(x); },
    getLastDay(d) { const x = utils.getdate(d); const l = new Date(Date.UTC(x.getUTCFullYear(), x.getUTCMonth() + 1, 0)); return utils.formatDate(l); },
    dateDiff(a, b) { return Math.round((utils.getdate(a) - utils.getdate(b)) / 86400000); },
    monthDiff(a, b) { const x = utils.getdate(a), y = utils.getdate(b); return (x.getUTCFullYear() - y.getUTCFullYear()) * 12 + x.getUTCMonth() - y.getUTCMonth(); },
    formatCurrency(v, currency, precision) { return call("formatCurrency", { value: utils.flt(v), currency, precision }); },
    // crypto/rand on the Go side: safe for a token, unlike Math.random. As
    // lenient as it always was: a fraction rounds up, anything not positive
    // is "", and only more than 65536 throws.
    randomString(n = 10) {
      n = Number(n);
      n = n > 0 ? Math.ceil(n) : 0;
      return call("crypto.randomString", { opts: { n } });
    },
  };

  const api = {
    // the running core's version, as `ddcore version` prints it (#147): a
    // getter, because the bridge needs a request context to answer
    get version() { return site().version || ""; },
    utils,
    db: {
      getValue(doctype, id, fields) { return call("db.getValue", { doctype, id, fields }); },
      getList(doctype, args) { return call("db.getList", { doctype, args: args || {} }); },
      getAll(doctype, args) { return call("db.getList", { doctype, args: Object.assign({}, args || {}, { ignorePermissions: true }) }); },
      setValue(doctype, id, field, value) {
        const values = typeof field === "object" ? field : { [field]: value };
        call("db.setValue", { doctype, id, values });
      },
      // Bulk writes: one statement per chunk, no hooks, no reload (#145).
      insertMany(doctype, rows, opts) { return call("db.insertMany", { doctype, rows: rows || [], opts: opts || {} }); },
      updateMany(doctype, changes, opts) { return call("db.updateMany", { doctype, changes: changes || [], opts: opts || {} }); },
      upsertMany(doctype, rows, opts) { return call("db.upsertMany", { doctype, rows: rows || [], opts: opts || {} }); },
      count(doctype, filters, orFilters) { return call("db.count", { doctype, filters, orFilters }); },
      exists(doctype, id) { return call("db.exists", { doctype, id }); },
      sql(query, params) { return call("db.sql", { query, params: params || [] }); },
      lock(key) { call("db.lock", { key: String(key) }); },
      tryLock(key) { return call("db.tryLock", { key: String(key) }) === true; },
      // Rolls back only fn's writes when it throws, and rethrows; the
      // transaction stays usable, so a caught DuplicateEntryError is an
      // ordinary outcome. Go keeps the savepoint stack; this brackets fn.
      savepoint(fn) {
        call("db.savepoint.begin");
        let r;
        try {
          r = fn();
        } catch (e) {
          call("db.savepoint.rollback");
          throw e;
        }
        call("db.savepoint.release");
        return r;
      },
      getSingleValue(doctype, field) { return call("db.getSingleValue", { doctype, field }); },
    },
    get session() { return makeContext(); },
    user() { return call("session").user; },
    getRoles(user) { return call("getRoles", { user }); },
    getDoc(doctype, id, opts) {
      if (typeof doctype === "object") return new Document(doctype);
      return new Document(call("getDoc", { doctype, id, opts }));
    },
    newDoc(doctype, values) {
      return new Document(call("newDoc", { doctype, values: values || {} }));
    },
    deleteDoc(doctype, id, opts) { call("doc.delete", { doctype, id, opts }); },
    getMeta(doctype) { return reg.doctypes[doctype] || call("getMeta", { doctype }); },
    hasPermission(doctype, ptype, doc, user) {
      const byId = typeof doc === "string";
      return call("hasPermission", { doctype, ptype: ptype || "read", doc: byId ? undefined : doc, id: byId ? doc : undefined, user });
    },
    redact(doctype, doc) { return call("redact", { doctype, doc }); },
    throw(message, opts) {
      opts = opts || {};
      let extra = opts.extra;
      // retryAfter is extra.retryAfter, which the HTTP border also turns into
      // the Retry-After header; whole seconds, rounded up.
      const ra = opts.retryAfter;
      if (typeof ra === "number" && isFinite(ra) && ra >= 0) {
        const base = extra && typeof extra === "object" && !Array.isArray(extra) ? extra : {};
        extra = Object.assign({}, base, { retryAfter: Math.ceil(ra) });
      }
      throw new DDCoreError(opts.type || "ValidationError", opts.title, message, extra, opts.status);
    },
    msgprint(message, opts) { call("msgprint", { message, opts: opts || {} }); },
    _(text, args) {
      // The catalogue is immutable inside a State, and a reload builds new
      // VMs, so it can be mirrored here: one round-trip per (VM, language)
      // instead of one per call. `validate` and a report's `execute` call
      // this inside loops, where a marshal each way is the whole cost.
      const lang = globalThis.__ddcoreLang || "";
      const cat = reg.__cat[lang] || (reg.__cat[lang] = call("catalogue", { lang }) || {});
      let s = cat[text] || text;
      if (args) s = s.replace(/\{(\d+)\}/g, (m, i) => (args[i] === undefined ? m : String(args[i])));
      return s;
    },
    // Deprecated: messages are text (#170), so markup would show literally.
    bold(v) { return String(v); },
    cache: {
      get(key) { return call("cache.get", { key }); },
      set(key, value, ttl) { call("cache.set", { key, value, ttl }); },
      del(key) { call("cache.del", { key }); },
    },
    http: {
      get(url, opts) { return wrapHttp(call("http", Object.assign({}, opts || {}, { method: "GET", url }))); },
      post(url, body, opts) { return wrapHttp(call("http", Object.assign({}, opts || {}, { method: "POST", url, body }))); },
      put(url, body, opts) { return wrapHttp(call("http", Object.assign({}, opts || {}, { method: "PUT", url, body }))); },
      patch(url, body, opts) { return wrapHttp(call("http", Object.assign({}, opts || {}, { method: "PATCH", url, body }))); },
      del(url, opts) { return wrapHttp(call("http", Object.assign({}, opts || {}, { method: "DELETE", url }))); },
    },
    files: {
      save(opts) { return call("files.save", opts || {}); },
      presign(fileUrl, opts) { opts = opts || {}; return call("files.presign", { url: fileUrl, ttl: opts.ttl || 0, opts }); },
      read(ref, opts) { return call("files.read", { url: String(ref ?? ""), opts: opts || {} }); },
      sha256(ref, opts) { return call("files.sha256", { url: String(ref ?? ""), opts: opts || {} }); },
      thumbUrl(fileUrl, width) { return thumbUrl(fileUrl, width); },
    },
    print: {
      pdf(opts) { return call("print.pdf", opts || {}); },
    },
    spreadsheet: {
      file(opts) { return call("spreadsheet.file", opts || {}); },
    },
    siteName() { return site().name || ""; },
    siteUrl() { return site().url || ""; },
    // the DocType goes in as its route name, without whitespace: /app/SalesOrder/SO-1
    docUrl(doctype, id) { return (site().url || "") + "/app/" + encodeURIComponent(String(doctype).replace(/\s+/g, "")) + "/" + encodeURIComponent(id); },
    enqueue(method, args, opts) { return call("enqueue", { method, args: args || {}, opts: opts || {} }); },
    job: {
      // the JobInfo of the job this code runs in, or null outside one
      current() { return call("job.current", {}) || null; },
    },
    sendMail(args) {
      args = args || {};
      const template = reg.mailTemplates[args.template];
      if (!template) {
        // Deliberately here and not in the worker: a template nobody declared
        // is a mistake in the caller's own code, and it should fail in the
        // caller's own transaction.
        throw new DDCoreError("DoesNotExistError", "", "Mail template " + String(args.template) + " does not exist");
      }
      const to = Array.isArray(args.to) ? args.to : [args.to];
      const lang = args.lang || call("mail.prepare", { to }).lang;
      const payload = args.args || {};
      const rendered = reg.renderMail(args.template, payload, lang);
      return call("mail.queue", {
        template: args.template,
        to,
        subject: rendered.subject,
        lang,
        // A sensitive template's arguments are a credential: they go to the job
        // and nowhere else, so nothing durable is left holding a live token.
        args: template.sensitive ? null : payload,
        jobArgs: template.sensitive ? payload : null,
        attach: args.attach || [],
        reference: args.reference || null,
        key: args.key || "",
      });
    },
    webhooks: {
      // The receiving half of the scheme webhooks.emit signs with: false, never
      // a throw, when a header is missing or anything does not match.
      verify(secret, headers, rawBody, opts) {
        // a missing secret (ddcore.secret returns null) must not become the key "null"
        if (secret == null || secret === "") return false;
        const h = {};
        for (const k of Object.keys(headers || {})) if (headers[k] != null) h[k] = String(headers[k]);
        const o = opts || {};
        let tol = o.toleranceSeconds == null ? 300 : Number(o.toleranceSeconds);
        // JSON has no Infinity (it would arrive as null, the default): the
        // largest number is as good as no window. NaN keeps the default.
        if (tol === Infinity) tol = Number.MAX_VALUE;
        return call("webhooks.verify", { key: String(secret), headers: h, text: rawBody == null ? "" : String(rawBody),
          opts: { toleranceSeconds: tol } });
      },
      // Written on this transaction, like sendMail: a request that rolls back
      // has told no receiver anything.
      emit(event, data, opts) {
        opts = opts || {};
        return call("webhook.emit", { event: String(event), data: data === undefined ? null : data, key: opts.key || "", reference: opts.reference || null });
      },
      // Queued on this transaction, like emit; the same check as the Replay button
      // unless the caller opts out of permissions.
      replay(delivery, opts) {
        return call("webhook.replay", { delivery: String(delivery), opts: { ignorePermissions: !!(opts && opts.ignorePermissions) } });
      },
    },
    notifications: {
      // Marks a rule's open occurrences on a document read and resolved, for
      // every recipient; the caller must read the document unless it opts out.
      resolve(args, opts) {
        const a = args || {};
        return call("notification.resolve", { rule: String(a.rule || ""), doctype: String(a.doctype || ""), id: String(a.id || ""),
          opts: { ignorePermissions: !!(opts && opts.ignorePermissions) } });
      },
    },
    publish(event, payload, opts) { call("publish", { event, payload, opts: opts || {} }); },
    log: {
      info: (...a) => logLine("info", a),
      warn: (...a) => logLine("warn", a),
      error: (...a) => logLine("error", a),
      debug: (...a) => logLine("debug", a),
    },
    errorLog: {
      // Files an Error Log row on a transaction of its own and returns its id,
      // so the caller can catch a failure, leave it where operators look, and
      // go on: the row stays whether the caller's work commits or not.
      record(error, opts) {
        opts = opts || {};
        const r = errorParts(toError(error));
        r.method = opts.method == null ? "" : String(opts.method);
        if (opts.context !== undefined) r.context = errorContext(opts.context);
        return call("errorLog.record", r) || "";
      },
    },
    isTest() { return !!globalThis.__ddcoreTest; },
    isJob() { return !call("session").request; },
    // runs fn under user's roles and access scopes, on the caller's
    // transaction; the finally restores the caller even when fn throws
    runAs(user, fn) {
      call("runAs.enter", { user });
      try { return fn(); } finally { call("runAs.exit"); }
    },
    form: {},
    callMethod(method, args) { return reg.callModule(method, args || {}); },
    rename(doctype, oldID, newID, opts) { return call("rename", { doctype, oldID, newID, opts: opts || {} }); },
    // An integration credential comes from the environment (.env in
    // development, the platform in production), never from a column: a secret
    // in the database is a secret in every backup, export and Version diff.
    // Returns null when the site was not given it.
    secret(name) { return call("secret", { text: name }); },
    // A deployment setting that is not a credential (DDCORE_APP_<NAME>), so it
    // need not pose as a secret to be read. Returns null when it is not set.
    env(name) { return call("env", { text: name }); },
    crypto: {
      hmacSha256(key, data, opts) { return call("crypto.hmacSha256", { key: String(key), text: String(data), opts: opts || {} }); },
      sha256(data, opts) { return call("crypto.sha256", { text: String(data), opts: opts || {} }); },
      randomToken(bytes = 32) { return call("crypto.randomToken", { opts: { bytes: Number(bytes) } }); },
      randomInt(min, max) { return call("crypto.randomInt", { opts: { min: Number(min), max: Number(max) } }); },
      timingSafeEqual(a, b) { return call("crypto.timingSafeEqual", { key: String(a), text: String(b) }); },
      pfxInfo(pfx, password) { return call("crypto.pfxInfo", { clientCert: { pfx: String(pfx), password: password == null ? "" : String(password) } }); },
      certInfo(pem) { return call("crypto.certInfo", { clientCert: { cert: String(pem) } }); },
    },
    // Web Push with the site's VAPID key: a payload that is not a string goes as JSON.
    push: {
      send(subscription, payload, opts) {
        const body = typeof payload === "string" ? payload : payload == null ? "" : JSON.stringify(payload);
        return call("push.send", { subscription: subscription || {}, payload: body, opts: opts || {} });
      },
      // the host answers nothing when the site has no key: null, as documented
      publicKey() { return call("push.publicKey", {}) ?? null; },
    },
    // The site's language model (ai in ddcore.json, DDCORE_AI_API_KEY). Under
    // ddcore test every call goes to ddcore.test.fakeAi: a test never spends
    // tokens or waits on the network, whatever key the site's .env holds.
    ai: {
      enabled() {
        if (globalThis.__ddcoreTest) return !!(reg.__aiFake && reg.__aiFake.respond);
        return !!call("ai.enabled", {});
      },
      canTranscribe() {
        if (globalThis.__ddcoreTest) return !!(reg.__aiFake && reg.__aiFake.transcribe);
        return !!call("ai.canTranscribe", {});
      },
      respond(req) {
        req = req || {};
        if (globalThis.__ddcoreTest) return aiFakeRespond(req);
        return call("ai.respond", { req });
      },
      transcribe(audioBase64, opts) {
        const req = Object.assign({}, opts || {}, { base64: String(audioBase64 || "") });
        if (globalThis.__ddcoreTest) return aiFakeTranscribe(req);
        return call("ai.transcribe", { req });
      },
      // an input_image content part from a base64 image, for a user message's content
      image(base64, contentType, detail) {
        const part = { type: "input_image", image_url: "data:" + (contentType || "image/png") + ";base64," + base64 };
        if (detail) part.detail = detail;
        return part;
      },
    },
    externalDb(name) {
      const key = String(name);
      return {
        sql(query, params, opts) {
          return call("externalDb.sql", { key, query, params: params || [], timeout: (opts && opts.timeout) || 0 });
        },
      };
    },
    // Tenancy. The code of the platform space enters a tenant to work in it;
    // the host puts the transaction back where it was when fn returns or throws.
    tenant: {
      current() { return call("tenant.current", {}) || ""; },
      list() { return call("tenant.list", {}) || []; },
      run(id, fn) {
        call("tenant.enter", { key: String(id) });
        try { return fn(); } finally { call("tenant.leave", {}); }
      },
      __checkBrand(doc) { return call("tenant.checkBrand", { doc: doc.toJSON ? doc.toJSON() : doc }) || ""; },
      __created(id) { return call("tenant.created", { key: String(id) }); },
    },
    vault: {
      set(name, value, opts) { return call("vault.set", { key: String(name), value: String(value), opts: opts || {} }); },
      get(name, opts) {
        const res = call("vault.get", { key: String(name), opts: opts || {} });
        return res ? res.value : null;
      },
      del(name, opts) { return call("vault.del", { key: String(name), opts: opts || {} }); },
      list(prefix) { return call("vault.list", { prefix: prefix ? String(prefix) : "" }) || []; },
    },
    // Document sharing (SEC-03). Checked against the current user as sharer,
    // like the /api/shares endpoints.
    share: {
      add(doctype, id, user, rights) {
        return call("share.add", { doctype: String(doctype), id: String(id), user: String(user), rights: rights || {} });
      },
      remove(doctype, id, user) {
        call("share.remove", { doctype: String(doctype), id: String(id), user: String(user) });
      },
      list(doctype, id) { return call("share.list", { doctype: String(doctype), id: String(id) }); },
    },
    // Accounts other code hands out: a portal app inviting its own users is
    // the case this exists for. Go decides who may invite whom.
    users: {
      invite(args) {
        args = args || {};
        return call("users.invite", {
          email: String(args.email || ""), fullName: String(args.fullName || ""),
          roles: args.roles || [], userType: String(args.userType || ""),
        });
      },
      resendInvite(user) { return call("users.resendInvite", { user: String(user || "") }); },
      passwordStatus(user) { return call("users.passwordStatus", { user: String(user || "") }); },
      createApiKey(user, opts) {
        opts = opts || {};
        return call("users.createApiKey", {
          user: String(user || ""), label: String(opts.label || ""), days: Number(opts.days) || 0, prefix: String(opts.prefix || ""),
        });
      },
    },
    audit(action, targetDoctype, targetID, detail) {
      return call("audit", {
        action: String(action),
        targetDoctype: String(targetDoctype || ""),
        targetID: String(targetID || ""),
        detail: detail || null,
      });
    },
    auditDenied(action, targetDoctype, targetID, detail) {
      return call("auditDenied", {
        action: String(action),
        targetDoctype: String(targetDoctype || ""),
        targetID: String(targetID || ""),
        detail: detail || null,
      });
    },
    // Self-service auth. These exist because ddcore.db.sql is read-only: no TS
    // can write to ddcore_session or ddcore_auth_token, so every one of these
    // has to cross the bridge. They take the user explicitly, and the services
    // in core/ check it is the session's own before calling.
    __auth: {
      sessions(user) { return call("auth.sessions", { user }); },
      revokeSessions(user, opts) { return call("auth.revokeSessions", { user, id: (opts || {}).id || "", exceptSid: (opts || {}).exceptSid || "" }); },
      currentSid() { return call("auth.currentSid", {}); },
      checkPassword(user, password) { return call("auth.checkPassword", { user, password }); },
      passwordStatus(user) { return call("auth.passwordStatus", { user }); },
      setPassword(user, password, exceptSid) { call("auth.setPassword", { user, password, exceptSid: exceptSid || "" }); },
      startRecovery(user, kind) { return call("auth.startRecovery", { user, kind: kind || "reset" }); },
      throttle(key, limit, minutes) { call("auth.throttle", { key, limit: limit || 0, minutes: minutes || 0 }); },
      clearAttempts(key) { return call("auth.clearAttempts", { key }); },
      clearCredentialAttempts(user) { return call("auth.clearCredentialAttempts", { user }); },
      createAPIKey(user, label, days) { return call("auth.createAPIKey", { user, label: label || "", days: days || 0 }); },
      apiKeys(user) { return call("auth.apiKeys", { user }); },
      revokeAPIKey(user, id) { return call("auth.revokeAPIKey", { user, id }); },
    },
    // The delivery half of the mail service, reached only from
    // core/services/mail.ts as a job target. Not on DDCoreAPI: an app queues a
    // message with ddcore.sendMail and never touches the wire itself.
    __mail: {
      load(delivery) { return call("mail.load", { delivery }); },
      deliver(delivery, subject, blocks) { return call("mail.deliver", { delivery, subject, blocks }); },
      result(delivery, status, error) { call("mail.result", { delivery, status, error: error || "" }); },
    },
    // The delivery half of webhooks, reached only from core/services/webhooks.ts
    // and the Webhook controller. Not on DDCoreAPI.
    __webhooks: {
      validate(doc) { call("webhook.validate", { doc }); },
      deliver(delivery) { call("webhook.deliver", { delivery }); },
      replay(delivery) { return call("webhook.replay", { delivery }); },
      sweep() { return call("webhook.sweep", {}); },
    },
    // Provisioning of the identity provider (PocketID), reached from the
    // User controller and core/services/idp.ts. Not on DDCoreAPI.
    __idp: {
      queueSync(user, before, after) { call("idp.queueSync", { user, before: before || [], roles: after || [] }); },
      sync(user) { call("idp.sync", { user }); },
      setDisabled(user, email, disabled) { return call("idp.setDisabled", { user: user || "", email: email || "", disabled: Boolean(disabled) }); },
      status() { return call("idp.status", {}); },
      link(user, provider, subject) { return call("idp.link", { user: user || "", provider: provider || "", subject: subject || "" }); },
      unlink(user, provider, subject) { return call("idp.unlink", { user: user || "", provider: provider || "", subject: subject || "" }); },
      identities(user) { return call("idp.identities", { user: user || "" }); },
    },
    __authSweep() { return call("authSweep", {}); },
    __jobSweep() { return call("jobSweep", {}); },
    __auditSweep() { return call("auditSweep", {}); },
    // `user` lets the policy refuse a password that is the account name. It
    // throws when the password is below the site's minimum.
    __hashPassword(password, user) { return call("hashPassword", { text: password, user: user || "" }); },
    __dropSessions(user) { call("dropSessions", { user }); },
  };
  // ddcore.test.fakeAi: the request is built and the answer read by the same
  // Go code as a real call, so a test sees the body the provider would get.
  function aiFake(kind) {
    const f = reg.__aiFake;
    if (!f || !f[kind]) {
      throw new DDCoreError("ValidationError", "AI", "ddcore.ai." + kind + " in a test needs ddcore.test.fakeAi({ " + kind + " })");
    }
    return f;
  }
  function aiAnswer(ans) {
    if (ans && typeof ans.status === "number" && typeof ans.body === "string") return ans;
    return { status: 200, body: JSON.stringify(ans == null ? {} : ans) };
  }
  function aiFakeRespond(req) {
    const f = aiFake("respond");
    const p = call("ai.prepare", { req });
    const c = { url: p.url, body: p.body, timeout: p.timeout };
    f.respondCalls.push(c);
    const a = aiAnswer(f.respond(c));
    return call("ai.parse", { httpStatus: a.status, body: a.body, json: !!req.schema });
  }
  function aiFakeTranscribe(req) {
    const f = aiFake("transcribe");
    const p = call("ai.prepareTranscription", { req });
    const c = {
      url: p.url, model: p.model, filename: req.filename, contentType: req.contentType || "",
      base64: req.base64, language: req.language || "", prompt: req.prompt || "", timeout: p.timeout,
    };
    f.transcribeCalls.push(c);
    let ans = f.transcribe(c);
    if (typeof ans === "string") ans = { text: ans };
    const a = aiAnswer(ans);
    return call("ai.parseTranscription", { httpStatus: a.status, body: a.body, model: p.model });
  }
  // thumbUrl is the ?w= thumbnail of a public image (#154): the smallest size
// of storage.ThumbWidths (internal/storage/storage.go) that is at least
// width, at most the largest. Any other url comes back as it is, so an Attach
// value of any kind may be passed. desk/src/lib/thumbs.ts is the desk's copy.
const THUMB_WIDTHS = [64, 128, 256, 512];
function thumbUrl(fileUrl, width) {
  const n = Number(width);
  if (!(n > 0)) throw new Error("files.thumbUrl: width must be a positive number of pixels");
  const url = String(fileUrl ?? "");
  if (!/^\/files\/[^/?#]+\.(png|jpe?g|gif|webp)$/i.test(url)) return url;
  const w = THUMB_WIDTHS.find((t) => t >= n) || THUMB_WIDTHS[THUMB_WIDTHS.length - 1];
  return url + "?w=" + w;
}

function wrapHttp(r) {
    r.json = function () { return JSON.parse(r.body); };
    return r;
  }
  if (globalThis.__ddcoreTest) {
    api.test = {
      // runs fn as user, inside the test's transaction; the host unwinds a
      // switch left open when the test ends, whatever fn did
      asUser(user, fn) {
        call("test.asUser", { user });
        try { return fn(); } finally { call("test.restoreUser"); }
      },
      // runs fn in the platform space, from a test that runs inside the
      // scratch tenant (#107); the host returns to the tenant afterwards
      inPlatform(fn) {
        call("test.inPlatform");
        try { return fn(); } finally { call("tenant.leave", {}); }
      },
      // answers ddcore.ai in this test: respond(call) gets {url, body,
      // timeout} and returns the provider's JSON (or {status, body} for a
      // raw HTTP answer); transcribe(call) returns the text. Handlers left
      // out keep the ones of an earlier fakeAi; restore() puts those back.
      // The fake ends with the test.
      fakeAi(handlers) {
        const prev = reg.__aiFake;
        const f = Object.assign({}, prev || {}, handlers || {}, { respondCalls: [], transcribeCalls: [] });
        reg.__aiFake = f;
        return { respondCalls: f.respondCalls, transcribeCalls: f.transcribeCalls, restore() { reg.__aiFake = prev; } };
      },
    };
  }
  globalThis.ddcore = api;

  // Date reads a date-time with a space instead of the "T" (the form Postgres
  // and many APIs write, "2026-10-05 10:00:00-04:00") as V8 does. goja's own
  // parser took the date and the offset and dropped the time between them, or
  // gave NaN. Only that shape is rewritten, to ISO; every other string, and
  // every other way of calling Date, reaches the native constructor untouched.
  const NativeDate = Date;
  const spacedInstant = /^(\d{4}-\d{2}-\d{2})[ tT](\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?)\s*([zZ]|[+-]\d{2}(?::?\d{2})?)?$/;
  function isoInstant(s) {
    const m = typeof s === "string" ? spacedInstant.exec(s.trim()) : null;
    return m ? m[1] + "T" + m[2] + (m[3] ? m[3].toUpperCase() : "") : s;
  }
  function DDCoreDate(...a) {
    if (!new.target) return NativeDate();
    if (a.length === 1) a[0] = isoInstant(a[0]);
    return Reflect.construct(NativeDate, a, new.target);
  }
  Object.defineProperty(DDCoreDate, "length", { value: 7 });
  Object.defineProperty(DDCoreDate, "name", { value: "Date" });
  DDCoreDate.prototype = NativeDate.prototype;
  Object.defineProperty(NativeDate.prototype, "constructor", { value: DDCoreDate, writable: true, configurable: true });
  DDCoreDate.now = NativeDate.now;
  DDCoreDate.UTC = NativeDate.UTC;
  DDCoreDate.parse = function parse(s) { return NativeDate.parse(isoInstant(String(s))); };
  globalThis.Date = DDCoreDate;

  globalThis.console = {
    log: (...a) => logLine("info", a),
    error: (...a) => logLine("error", a),
    warn: (...a) => logLine("warn", a),
    info: (...a) => logLine("info", a),
    debug: (...a) => logLine("debug", a),
  };

  // logLine writes one structured log record. A plain object's keys become
  // fields of the record (ddcore.log.warn("retry", { status, requestId })),
  // and everything else is joined into the message: a string as is, an Error
  // as "Error: message", anything else as JSON. Logging never throws, so a
  // value JSON cannot hold (a cycle, a BigInt) is written with String.
  // errorParts is what errorLog.record files about a caught value: a
  // DDCoreError's type and title, any other Error's name, and the message
  // and stack of both. A value that is not an Error is its message.
  function errorParts(e) {
    const r = { type: "", title: "", message: "", stack: "" };
    if (e instanceof DDCoreError) {
      r.type = e.ddcoreType || "";
      r.title = e.title ? String(e.title) : "";
    } else if (e instanceof Error) {
      r.type = e.name ? String(e.name) : "Error";
    }
    if (e instanceof Error) {
      r.message = e.message == null ? "" : String(e.message);
      r.stack = typeof e.stack === "string" ? e.stack : "";
    } else if (typeof e === "string") {
      r.message = e;
    } else if (e && typeof e === "object" && typeof e.message === "string") {
      r.message = e.message;
    } else {
      r.message = logWord(e);
    }
    return r;
  }
  // errorContext is the context as JSON, made here so a value JSON cannot
  // hold (a cycle, a BigInt) costs the row its context and not the caller a throw.
  function errorContext(v) {
    try {
      const j = JSON.stringify(v);
      return j === undefined ? String(v) : j;
    } catch (_) {
      try { return String(v); } catch (_) { return "[context could not be serialised]"; }
    }
  }
  function logLine(level, args) {
    const words = [];
    const attrs = {};
    for (const v of args) {
      if (isPlainObject(v)) {
        for (const k of Object.keys(v)) attrs[k] = logValue(v[k]);
      } else {
        words.push(logWord(v));
      }
    }
    call("log", { level, msg: words.join(" "), attrs });
  }
  function isPlainObject(v) {
    if (v === null || typeof v !== "object") return false;
    const p = Object.getPrototypeOf(v);
    return p === Object.prototype || p === null;
  }
  function logWord(v) {
    if (typeof v === "string") return v;
    if (v === null || v === undefined || typeof v !== "object" || v instanceof Error) return String(v);
    try {
      const j = JSON.stringify(v);
      return j === undefined ? String(v) : j;
    } catch (e) {
      return String(v);
    }
  }
  function logValue(v) {
    if (v instanceof Error) return String(v);
    if (typeof v === "bigint" || typeof v === "symbol" || typeof v === "function") return String(v);
    try {
      JSON.stringify(v);
      return v;
    } catch (e) {
      return String(v);
    }
  }

  // ------------------------------------------------------------- entry points
  // Go calls these with JSON in and JSON out.

  function hooksFor(doctype, event) {
    const fns = [];
    const c = reg.controllers[doctype];
    if (c && typeof c[event] === "function") fns.push(c[event]);
    for (const appName in reg.apps) {
      const ev = reg.apps[appName].docEvents || {};
      for (const key of [doctype, "*"]) {
        const h = ev[key] && ev[key][event];
        if (typeof h === "function") fns.push(h);
      }
    }
    return fns;
  }

  // Runs one lifecycle event; returns { doc, flags }, both possibly mutated.
  // flagsJSON is the doc.flags of the write this event belongs to: Go hands
  // the same ones to every event of that write.
  reg.runHook = function (doctype, event, docJSON, beforeJSON, flagsJSON) {
    const doc = new Document(JSON.parse(docJSON));
    doc.flags = flagsJSON ? JSON.parse(flagsJSON) : {};
    doc.__before = beforeJSON ? JSON.parse(beforeJSON) : undefined;
    const ctx = makeContext();
    for (const fn of hooksFor(doctype, event)) fn.call(doc, doc, ctx);
    return JSON.stringify({ doc, flags: doc.flags });
  };

  reg.hasHook = function (doctype, event) { return hooksFor(doctype, event).length > 0; };

  reg.runMethodOn = function (doc, name, args) {
    const c = reg.controllers[doc.doctype];
    const fn = c && c.methods && c.methods[name];
    if (typeof fn !== "function") throw new DDCoreError("NotFound", "", "Method " + name + " does not exist on " + doc.doctype);
    return fn.call(doc, doc, args || {}, makeContext());
  };

  // Runs a whitelisted controller method; returns { doc, result }.
  reg.runMethod = function (doctype, name, docJSON, argsJSON) {
    const doc = new Document(JSON.parse(docJSON));
    const result = reg.runMethodOn(doc, name, JSON.parse(argsJSON));
    // returns the persisted version: the method may have saved via dbSet/save and
    // the caller (desk, API) needs the document with the current timestamp.
    if (!doc.__islocal && doc.id) {
      try {
        doc._apply(call("getDoc", { doctype: doc.doctype, id: doc.id }));
      } catch (e) {
        // document deleted by the method itself: retain what is in memory
      }
    }
    return JSON.stringify({ doc, result: result === undefined ? null : result });
  };

  // The host's controller first, then every extension in load order. A denial
  // wins over an allow: an app that extends a DocType can restrict access to
  // it, never widen what the host already refused.
  reg.hasPermission = function (doctype, docJSON, ptype, user) {
    const c = reg.controllers[doctype];
    const fns = [];
    if (c && typeof c.hasPermission === "function") fns.push(c.hasPermission);
    for (const x of extensionsOf(doctype)) if (typeof x.ext.hasPermission === "function") fns.push(x.ext.hasPermission);
    if (fns.length === 0) return "";
    const doc = docJSON ? JSON.parse(docJSON) : null;
    let allowed;
    for (const fn of fns) {
      const r = fn(doc, ptype, user);
      if (r === false) return "false";
      if (r === true) allowed = true;
    }
    return allowed ? "true" : "";
  };

  // Every filter set is AND-ed: each extension narrows the rows the host
  // already allows. Objects are normalised to the [field, op, value] form so
  // two apps filtering the same field intersect instead of overwriting.
  reg.permissionQuery = function (doctype, user) {
    const c = reg.controllers[doctype];
    const fns = [];
    if (c && typeof c.permissionQuery === "function") fns.push(c.permissionQuery);
    for (const x of extensionsOf(doctype)) if (typeof x.ext.permissionQuery === "function") fns.push(x.ext.permissionQuery);
    if (fns.length === 0) return "";
    let out = [];
    for (const fn of fns) {
      const r = fn(user);
      if (r) out = out.concat(asFilterList(r));
    }
    return out.length ? JSON.stringify(out) : "";
  };

  // `{ field: v }` and `{ field: [op, v] }` become [[field, op, v], ...]; a
  // list is already in that form.
  function asFilterList(f) {
    if (Array.isArray(f)) return f;
    const out = [];
    for (const k in f) {
      const v = f[k];
      if (Array.isArray(v) && v.length === 2) out.push([k, v[0], v[1]]);
      else out.push([k, "=", v]);
    }
    return out;
  }

  // Resolves "app.dir.file.fn" into the exported function.
  function resolve(path) {
    const i = path.lastIndexOf(".");
    const m = reg.modules[path.slice(0, i)];
    const fn = m && m.exports && m.exports[path.slice(i + 1)];
    if (typeof fn !== "function") throw new DDCoreError("NotFound", "", "Function " + path + " not found");
    return fn;
  }
  reg.callModule = function (path, args) {
    return resolve(path)(args || {}, makeContext());
  };
  // Whitelisted call from the API: args are passed as a single object.
  reg.callWhitelisted = function (path, argsJSON) {
    const fn = resolve(path);
    if (!fn.__whitelisted) throw new DDCoreError("PermissionError", "", "Function " + path + " is not whitelisted");
    const r = fn(JSON.parse(argsJSON), makeContext());
    return JSON.stringify(r === undefined ? null : r);
  };
  reg.callFunction = function (path, argsJSON) {
    const r = resolve(path)(JSON.parse(argsJSON), makeContext());
    return JSON.stringify(r === undefined ? null : r);
  };
  // A job's onStart/onFailure: the job's args, then the attempt it is about.
  reg.callJobHook = function (path, argsJSON, jobJSON) {
    resolve(path)(JSON.parse(argsJSON), JSON.parse(jobJSON), makeContext());
    return "null";
  };

  reg.runReport = function (name, filtersJSON) {
    const r = reg.reports[name];
    if (!r) throw new DDCoreError("NotFound", "", "Report " + name + " does not exist");
    return JSON.stringify(r.execute(JSON.parse(filtersJSON) || {}, makeContext()));
  };

  reg.numberCard = function (workspace, name) {
    const ws = reg.workspaces[workspace];
    const card = ws && (ws.numberCards || []).find((c) => c.name === name);
    if (!card || typeof card.method !== "function") throw new DDCoreError("NotFound", "", "Card " + name + " has no method");
    return JSON.stringify(card.method());
  };
  reg.chart = function (workspace, name) {
    const ws = reg.workspaces[workspace];
    const ch = ws && (ws.charts || []).find((c) => c.name === name);
    if (!ch) throw new DDCoreError("NotFound", "", "Chart " + name + " does not exist");
    return JSON.stringify(ch.method());
  };

  reg.appHook = function (app, hook) {
    const a = reg.apps[app];
    if (a && typeof a[hook] === "function") a[hook](makeContext());
  };

  // A credential sign-in provider's hook (auth.providers in defineApp):
  // enabled(ctx), verify(args, ctx) or afterSignIn(args, ctx).
  reg.authProvider = function (app, id, hook, argsJSON) {
    const a = reg.apps[app];
    const p = a && a.auth && a.auth.providers && a.auth.providers[id];
    const fn = p && p[hook];
    if (typeof fn !== "function") throw new DDCoreError("NotFound", "", "Sign-in provider " + id + " has no " + hook);
    const r = hook === "enabled" ? fn(makeContext()) : fn(JSON.parse(argsJSON), makeContext());
    if (r && typeof r.then === "function") throw new DDCoreError("ValidationError", "", "Sign-in provider hooks must be synchronous");
    return JSON.stringify(r === undefined ? null : r);
  };

  // A patch is `export default definePatch({...})` or, still supported, a bare
  // `export function execute`. The bare form has no phase and gets the default.
  function patchDef(m) {
    const ex = (m && m.exports) || {};
    if (ex.default && typeof ex.default.execute === "function") return ex.default;
    if (typeof ex.execute === "function") return ex;
    return null;
  }

  reg.runPatch = function (path) {
    const def = patchDef(reg.modules[path]);
    if (!def) throw new DDCoreError("NotFound", "", "Patch " + path + " has no execute()");
    const ctx = makeContext();
    // The only write-SQL there is, and it exists only here: a backfill cannot
    // be a row-by-row walk through the lifecycle, which rewrites `modified` on
    // every row and writes a Version per row — an audit trail a migration has
    // no business forging.
    ctx.sql = function (query, params) { return call("patchSQL", { query: query, params: params || [] }); };
    def.execute(ctx);
  };

  reg.eval = function (code) {
    const r = (0, eval)(code);
    return JSON.stringify(r === undefined ? null : r, (k, v) => (typeof v === "function" ? "[function]" : v));
  };


  // Evaluates a dependsOn-style expression: "eval:doc.x > 1", "doc.x", or a fieldname.
  reg.evalExpr = function (expr, docJSON) {
    const doc = JSON.parse(docJSON);
    let e = String(expr).trim();
    if (e.startsWith("eval:")) e = e.slice(5);
    if (/^[a-z_][a-z0-9_]*$/.test(e)) return doc[e] ? "true" : "false";
    try {
      return new Function("doc", "ddcore", "return (" + e + ")")(doc, api) ? "true" : "false";
    } catch (err) {
      return "false";
    }
  };

  // ------------------------------------------------------------------- tests
  let current = null;
  const root = { name: "", app: "", tests: [], beforeEach: [], afterEach: [], beforeAll: [], children: [] };
  current = root;
  // What a file declares outside any describe belongs to that file: each one
  // gets a nameless suite of its own under the root, so a top-level hook wraps
  // the tests of its file and not those of every file of every app. The file is
  // the entry module being loaded — a test file imported by another registers
  // under its importer.
  const files = {};
  const fileSuite = () => files[reg.current] ||= (() => {
    const s = { name: "", app: reg.app, tests: [], beforeEach: [], afterEach: [], beforeAll: [], children: [], file: reg.current };
    root.children.push(s);
    return s;
  })();
  const scope = () => current === root ? fileSuite() : current;
  globalThis.describe = (name, fn) => {
    const s = { name, app: reg.app, tests: [], beforeEach: [], afterEach: [], beforeAll: [], children: [], file: reg.current };
    scope().children.push(s);
    const prev = current;
    current = s;
    try { fn(); } finally { current = prev; }
  };
  globalThis.it = globalThis.test = (name, fn) => scope().tests.push({ name, fn, file: reg.current, app: reg.app });
  globalThis.beforeEach = (fn) => scope().beforeEach.push({ fn, app: reg.app });
  globalThis.afterEach = (fn) => scope().afterEach.push({ fn, app: reg.app });
  globalThis.beforeAll = (fn) => scope().beforeAll.push({ fn, app: reg.app });

  function deepEqual(a, b) {
    if (a === b) return true;
    if (typeof a !== typeof b || a === null || b === null || typeof a !== "object") return false;
    if (Array.isArray(a) !== Array.isArray(b)) return false;
    const ka = Object.keys(a), kb = Object.keys(b);
    if (ka.length !== kb.length) return false;
    return ka.every((k) => deepEqual(a[k], b[k]));
  }
  const show = (v) => { try { return JSON.stringify(v); } catch (_) { return String(v); } };
  globalThis.expect = (actual) => {
    const make = (neg) => {
      const check = (ok, msg) => {
        if (neg ? ok : !ok) throw new Error((neg ? "not " : "") + msg);
      };
      const e = {
        toBe: (v) => check(Object.is(actual, v), `esperado ${show(v)}, recebido ${show(actual)}`),
        toEqual: (v) => check(deepEqual(actual, v), `esperado ${show(v)}, recebido ${show(actual)}`),
        toBeTruthy: () => check(!!actual, `esperado truthy, recebido ${show(actual)}`),
        toBeFalsy: () => check(!actual, `esperado falsy, recebido ${show(actual)}`),
        toBeNull: () => check(actual === null, `esperado null, recebido ${show(actual)}`),
        toBeUndefined: () => check(actual === undefined, `esperado undefined, recebido ${show(actual)}`),
        toBeDefined: () => check(actual !== undefined, `esperado definido`),
        toContain: (v) => check(typeof actual === "string" ? actual.includes(v) : Array.isArray(actual) && actual.some((x) => deepEqual(x, v)), `esperado que ${show(actual)} contenha ${show(v)}`),
        toBeGreaterThan: (n) => check(actual > n, `esperado ${show(actual)} > ${n}`),
        toBeGreaterThanOrEqual: (n) => check(actual >= n, `esperado ${show(actual)} >= ${n}`),
        toBeLessThan: (n) => check(actual < n, `esperado ${show(actual)} < ${n}`),
        toBeLessThanOrEqual: (n) => check(actual <= n, `esperado ${show(actual)} <= ${n}`),
        toBeCloseTo: (n, digits = 2) => check(Math.abs(actual - n) < Math.pow(10, -digits) / 2, `esperado ${show(actual)} ≈ ${n}`),
        toHaveLength: (n) => check(actual != null && actual.length === n, `esperado length ${n}, recebido ${actual && actual.length}`),
        toMatch: (re) => check(typeof re === "string" ? String(actual).includes(re) : re.test(String(actual)), `esperado ${show(actual)} ~ ${re}`),
        toThrow: (match) => {
          let err = null;
          try { actual(); } catch (x) { err = x; }
          if (neg) { if (err) throw new Error("expected no error, got: " + (err.message || err)); return; }
          if (!err) throw new Error("esperava erro" + (match ? " ~ " + match : ""));
          if (match) {
            const text = (err.title ? err.title + ": " : "") + (err.message || String(err));
            const ok = typeof match === "string" ? text.includes(match) : match.test(text);
            if (!ok) throw new Error(`error ${show(text)} does not match ${match}`);
          }
        },
      };
      return e;
    };
    const pos = make(false);
    pos.not = make(true);
    return pos;
  };

  reg.runTests = function (filter, app) {
    const results = [];
    const re = filter ? new RegExp(filter, "i") : null;
    function walk(suite, path, befores, afters) {
      if (app && suite.app && suite.app !== app) return;
      const selectedHooks = (hooks) => app ? hooks.filter((hook) => hook.app === app) : hooks;
      // a beforeAll runs where its app's tests do: in the scratch tenant or not
      for (const b of selectedHooks(suite.beforeAll)) {
        call("test.enter", { app: b.app });
        try { b.fn(); } finally { call("test.leave"); }
      }
      const be = selectedHooks(befores).concat(selectedHooks(suite.beforeEach));
      const af = selectedHooks(suite.afterEach).concat(selectedHooks(afters));
      for (const t of suite.tests) {
        const full = (path ? path + " > " : "") + t.name;
        if (app && t.app !== app) continue;
        if (re && !re.test(full) && !re.test(t.file || "")) continue;
        const r = { name: full, file: t.file, app: t.app, ok: true };
        const t0 = Date.now();
        call("test.begin", { app: t.app });
        try {
          for (const b of be) b.fn();
          t.fn();
          for (const a of af) a.fn();
        } catch (e) {
          r.ok = false;
          r.error = (e && e.title ? e.title + ": " : "") + (e && e.message ? e.message : String(e));
          if (e && e.stack) r.stack = String(e.stack).split("\n").slice(0, 6).join("\n");
        }
        call("test.rollback");
        reg.__aiFake = null;
        r.ms = Date.now() - t0;
        results.push(r);
      }
      for (const c of suite.children) walk(c, (path ? path + " > " : "") + c.name, be, af);
    }
    walk(root, "", [], []);
    return JSON.stringify(results);
  };
})();
