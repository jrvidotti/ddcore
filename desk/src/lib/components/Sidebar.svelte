<script lang="ts">
  import SiteMark from "$lib/components/SiteMark.svelte";
  import { seg } from "$lib/routes";
  import { dismiss } from "$lib/controls/floating";
  import { boot, __, isLoggedIn, siteLogoImage, siteName, spaceLabel } from "$lib/boot.svelte";
  import { openSearch } from "$lib/shortcuts.svelte";
  import { getModifierKey } from "$lib/shortcuts";
  import Icon from "./Icon.svelte";
  import UserMenuItems from "./UserMenuItems.svelte";
  import { avatarInitial } from "./views/card-avatar";
  import SpaceBadge from "./SpaceBadge.svelte";
  import { spaceKind, withSpace } from "$lib/tenant";
  import { page } from "$app/state";
  import { goto } from "$app/navigation";
  import { notifications } from "$lib/notifications.svelte";
  import { pendingTasks } from "$lib/assignments.svelte";
  import { panels, setSidebarCollapsed } from "$lib/panels.svelte";
  import { activeLinks, hasDashboard, linkPath, systemDoctypes } from "./sidebar";
  import {
    resolveActiveWorkspace,
    rememberWorkspace,
    getRememberedWorkspace,
    workspaceItemHref,
    newTabAttrs,
    deskLinkHref,
    type WorkspaceItem,
  } from "./sidebar-workspace";

  let { open = $bindable(true) }: { open?: boolean } = $props();
  const workspaces = $derived((boot.data?.workspaces || []) as WorkspaceItem[]);
  const current = $derived(page.url.pathname);

  let remembered = $state(getRememberedWorkspace());
  const activeWorkspace = $derived(resolveActiveWorkspace({
    currentPath: current,
    workspaces,
    doctypes: boot.data?.doctypes,
    remembered,
    home: boot.data?.site?.home,
  }));

  $effect(() => {
    if (activeWorkspace?.name && activeWorkspace.name !== remembered) {
      remembered = activeWorkspace.name;
      rememberWorkspace(activeWorkspace.name);
    }
  });

  let wsMenuOpen = $state(false);

  // Collapsed, the sidebar is a rail of icons: a link's label becomes its tooltip.
  const collapsed = $derived(panels.sidebarCollapsed);
  const tip = (label: string) => (collapsed ? label : undefined);

  function selectWorkspace(name: string) {
    wsMenuOpen = false;
    rememberWorkspace(name);
    remembered = name;
    if (typeof window !== "undefined" && window.innerWidth <= 800) {
      open = false;
    }
    goto(`/app/${seg(name)}`);
  }

  function onWindowClick(e: MouseEvent) {
    if (!open || typeof window === "undefined" || window.innerWidth > 800) return;
    const target = e.target as HTMLElement | null;
    if (target?.closest("aside.sidebar a")) {
      open = false;
    }
  }

  const itemHref = (it: any) => workspaceItemHref(activeWorkspace?.name || "", it);
  // the apps' own links, in the footer whatever workspace is open
  const deskLinks = $derived((boot.data?.deskLinks || []).map((l) => ({ ...l, href: deskLinkHref(l, workspaces, boot.data?.doctypes, activeWorkspace?.name) })));
  const otherDoctypes = $derived(systemDoctypes(boot.data));
  let showCore = $state(false);

  let menuOpen = $state(false);
  const displayName = $derived(boot.data?.userDoc?.full_name || boot.data?.user || "");
  // on a site with tenancy: the tenant the person works in
  const space = $derived(spaceLabel());
  // a tenant's own logo (its Site Tenant record), as opposed to the site's
  const tenantLogo = $derived(siteLogoImage().startsWith("/assets/tenant/"));
  // the workspace's own page, unless the app lists it, or it has nothing to show
  const home = $derived(activeWorkspace ? `/app/${seg(activeWorkspace.name)}` : "");
  const showHome = $derived(!!activeWorkspace && hasDashboard(activeWorkspace)
    && !(activeWorkspace.sidebar || []).some((it) => !itemHref(it).includes("?") && linkPath(itemHref(it), boot.data) === linkPath(home, boot.data)));
  const coreHref = (name: string) => `/app/${seg(activeWorkspace?.name || "core")}/${seg(name)}`;
  // the menu's links compete for the page; the footer's are lit on their own
  const lit = $derived(activeLinks(page.url, [
    ...(showHome ? [home] : []),
    ...(activeWorkspace?.sidebar || []).map(itemHref),
    ...(showCore ? otherDoctypes.map(([name]) => coreHref(name)) : []),
  ], boot.data));
  const footLit = $derived(activeLinks(page.url, ["/app/notifications", "/app/todo", ...deskLinks.map((l) => l.href)], boot.data));
  const kind = $derived(spaceKind(boot.data?.site?.tenant));
</script>

<svelte:window onclick={onWindowClick} />

<aside class="sidebar" class:open class:collapsed>
  <div class="brand">
    <div class="brand-name" class:own-logo={tenantLogo}>
      <a href="/app" title={tip(withSpace(siteName(), space))} style="display:flex;align-items:center;gap:8px;color:inherit;text-decoration:none"><SiteMark class={tenantLogo ? "tenant-logo" : kind} alt={tenantLogo ? siteName() : ""} />{#if !tenantLogo}<strong class="site-name">{siteName()}</strong>{/if}</a>
      <SpaceBadge />
    </div>
    <button class="sidebar-collapse-btn" onclick={() => setSidebarCollapsed(!collapsed)} aria-label={collapsed ? __("Expand sidebar") : __("Collapse sidebar")} title={collapsed ? __("Expand sidebar") : __("Collapse sidebar")} aria-expanded={!collapsed} type="button">
      <Icon name="panel-left" size={16} />
    </button>
    <button class="btn icon sidebar-close-btn" onclick={() => (open = false)} aria-label={__("Close menu")} type="button">
      <Icon name="x" size={16} />
    </button>
  </div>
  {#if workspaces.length > 1}
    <div class="workspace-switcher dropdown" use:dismiss={wsMenuOpen ? () => (wsMenuOpen = false) : null}>
      <button class="workspace-btn" onclick={() => (wsMenuOpen = !wsMenuOpen)} aria-haspopup="menu" aria-expanded={wsMenuOpen} title={tip(activeWorkspace?.label || activeWorkspace?.name || "")}>
        <span class="ws-icon"><Icon name={activeWorkspace?.icon || "layout-dashboard"} size={16} /></span>
        <span class="ws-label">{activeWorkspace?.label || activeWorkspace?.name}</span>
        <Icon name={wsMenuOpen ? "chevron-up" : "chevron-down"} size={13} />
      </button>
      {#if wsMenuOpen}
        <div class="menu" role="menu">
          {#each workspaces as ws}
            <button
              role="menuitem"
              class:selected={ws.name === activeWorkspace?.name}
              onclick={() => selectWorkspace(ws.name)}
            >
              <Icon name={ws.icon || "layout-dashboard"} size={14} />
              <span class="ws-option-label">{ws.label || ws.name}</span>
              {#if ws.name === activeWorkspace?.name}
                <Icon name="check" size={14} />
              {/if}
            </button>
          {/each}
        </div>
      {/if}
    </div>
  {:else if workspaces.length === 1}
    <div class="workspace-static-header" title={tip(workspaces[0].label || workspaces[0].name)}>
      <Icon name={workspaces[0].icon || "layout-dashboard"} size={16} />
      <span>{workspaces[0].label || workspaces[0].name}</span>
    </div>
  {/if}
  <nav>
    <button class="search-btn" type="button" title={tip(__("Search"))} onclick={() => { if (typeof window !== "undefined" && window.innerWidth <= 800) open = false; openSearch(); }}>
      <Icon name="search" /><span>{__("Search")}</span><kbd class="kbd">{getModifierKey()} K</kbd>
    </button>
    {#if showHome}
      <a href={home} class:active={lit.has(home)} title={tip(__("Dashboard"))}><Icon name="layout-dashboard" /><span>{__("Dashboard")}</span></a>
    {/if}
    {#if activeWorkspace}
      {#each activeWorkspace.sidebar || [] as it}
        {#if itemHref(it)}
          <a href={itemHref(it)} class:active={lit.has(itemHref(it))} class:child={!it.icon} title={tip(it.label)} {...newTabAttrs(it)}><Icon name={it.icon || "circle"} size={it.icon ? 16 : 6} /><span>{it.label}</span>{#if it.newTab}<span class="new-tab"><Icon name="external-link" size={12} /></span>{/if}</a>
        {:else}
          <div class="group">{it.label}</div>
        {/if}
      {/each}
    {/if}
    {#if otherDoctypes.length}
      <div class="group" style="cursor:pointer" onclick={() => (showCore = !showCore)} role="button" tabindex="0" onkeydown={(e) => e.key === "Enter" && (showCore = !showCore)}>
        {__("System")} <Icon name={showCore ? "chevron-down" : "chevron-right"} size={12} />
      </div>
      {#if showCore}
        {#each otherDoctypes as [name, d]}
          <a href={coreHref(name)} class:active={lit.has(coreHref(name))} title={tip(d.label)}><Icon name={d.icon || "circle"} size={d.icon ? 16 : 6} /><span>{d.label}</span></a>
        {/each}
      {/if}
    {/if}
  </nav>
  <div class="foot">
    <!-- the person's own inbox, next to their avatar, apart from the workspace's modules -->
    <div class="personal">
      <a href="/app/notifications" class:active={footLit.has("/app/notifications")} title={tip(__("Notifications"))}>
        <Icon name="bell" /><span>{__("Notifications")}</span>
        {#if notifications.count > 0}<span class="notification-count" aria-label={__("{0} unread notifications", [notifications.count])}>{notifications.count}</span>{/if}
      </a>
      <a href="/app/todo" class:active={footLit.has("/app/todo")} title={tip(__("To-Do"))}>
        <Icon name="check-square" /><span>{__("To-Do")}</span>
        {#if pendingTasks.count > 0}<span class="notification-count" aria-label={__("{0} pending tasks", [pendingTasks.count])}>{pendingTasks.count}</span>{/if}
      </a>
      {#each deskLinks as l}
        <a href={l.href} class:active={footLit.has(l.href)} title={tip(l.label)} {...newTabAttrs(l)}><Icon name={l.icon || "link"} /><span>{l.label}</span>{#if l.newTab}<span class="new-tab"><Icon name="external-link" size={12} /></span>{/if}</a>
      {/each}
    </div>
    <div class="dropdown" style="width:100%" use:dismiss={menuOpen ? () => (menuOpen = false) : null}>
      <button class="user-btn" onclick={() => (menuOpen = !menuOpen)} aria-haspopup="menu" aria-expanded={menuOpen} title={tip(displayName)}>
        <span class="avatar">{avatarInitial(displayName)}</span>
        <span class="name small">{displayName}{#if space}<span class="space">{space}</span>{/if}</span>
        <Icon name={menuOpen ? "chevron-down" : "chevron-right"} size={14} />
      </button>
      {#if menuOpen}
        <div class="menu up" role="menu">
          <UserMenuItems onpick={() => { menuOpen = false; if (typeof window !== "undefined" && window.innerWidth <= 800) open = false; }} />
        </div>
      {/if}
    </div>
  </div>
</aside>

<style>
  .sidebar { width: var(--sidebar-w); background: var(--sidebar-bg); color: var(--sidebar-text); border-right: 1px solid var(--sidebar-line); display: flex; flex-direction: column; height: 100vh; position: sticky; top: 0; flex-shrink: 0; }
  .brand { display: flex; align-items: center; justify-content: space-between; gap: 8px; min-height: 68px; padding: 12px 12px 12px 18px; font-size: calc(var(--font-size) + 1px); }
  .sidebar-collapse-btn { display: inline-flex; width: 28px; height: 28px; padding: 0; flex-shrink: 0; align-items: center; justify-content: center; border: 0; background: none; color: var(--sidebar-muted); cursor: pointer; border-radius: 4px; }
  .sidebar-collapse-btn:hover { background: var(--sidebar-hover); color: var(--sidebar-text); }
  .sidebar-close-btn { display: none; }
  .brand-name { display: flex; flex-direction: column; gap: 4px; min-width: 0; }
  .brand-name strong { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .brand-name > :global(.space-badge) { margin-left: 34px; }
  .brand-name.own-logo > :global(.space-badge) { margin-left: 0; }
  .workspace-switcher { padding: 0 12px 10px; }
  .workspace-btn { display: flex; align-items: center; gap: 10px; width: 100%; min-height: 40px; padding: 0 10px; border: 1px solid var(--sidebar-line); background: none; border-radius: var(--radius); cursor: pointer; text-align: left; font-size: var(--font-size); font-weight: 600; color: inherit; }
  .workspace-btn:hover { background: var(--sidebar-hover); }
  .workspace-btn .ws-icon { display: flex; align-items: center; }
  .workspace-btn .ws-label { flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .workspace-switcher .menu { width: calc(100% - 24px); left: 12px; right: 12px; margin-top: -6px; color: var(--text); }
  .workspace-switcher .menu button { display: flex; align-items: center; gap: 8px; }
  .workspace-switcher .menu button.selected { background: var(--active); color: var(--title); font-weight: 600; }
  .workspace-switcher .menu .ws-option-label { flex: 1; text-align: left; }
  .workspace-static-header { display: flex; align-items: center; gap: 8px; padding: 6px 22px 10px; font-size: var(--font-size); font-weight: 600; color: var(--sidebar-text); }
  nav { flex: 1; overflow: auto; padding: 0 12px 12px; }
  nav a, .personal a { display: flex; align-items: center; gap: 11px; min-height: 30px; padding: 3px 10px; border-radius: var(--radius); color: inherit; font-size: var(--font-size); }
  .search-btn { display: flex; align-items: center; gap: 11px; width: 100%; min-height: 30px; padding: 0 10px; border: 0; border-radius: var(--radius); background: none; color: var(--sidebar-muted); font-size: calc(var(--font-size) - 1px); cursor: pointer; text-align: left; }
  .search-btn span { flex: 1; }
  .search-btn:hover { background: var(--sidebar-hover); }
  .search-btn .kbd { font-size: calc(var(--font-size) - 3px); background: none; border-color: var(--sidebar-line); }
  nav a:hover, .personal a:hover { background: var(--sidebar-hover); text-decoration: none; }
  nav a.active, .personal a.active { background: var(--sidebar-active); color: var(--sidebar-on-active); font-weight: 600; }
  .notification-count { margin-left: auto; border-radius: 12px; padding: 1px 7px; background: var(--primary); color: var(--on-primary); font-size: calc(var(--font-size) - 3px); }
  nav a.child { padding-left: 16px; }
  /* hidden in the rail, like every span of a link */
  .new-tab { display: flex; margin-left: auto; opacity: .6; }
  .group { font-size: calc(var(--font-size) - 1px); font-weight: 600; color: var(--sidebar-muted); padding: 12px 10px 2px; display: flex; align-items: center; gap: 4px; }
  .foot { padding: 8px 12px; border-top: 1px solid var(--sidebar-line); }
  .personal { display: flex; flex-direction: column; padding-bottom: 6px; margin-bottom: 6px; border-bottom: 1px solid var(--sidebar-line); }
  .user-btn { display: flex; align-items: center; gap: 10px; width: 100%; padding: 6px 7px; border: 0; background: none; border-radius: var(--radius); cursor: pointer; text-align: left; color: inherit; font: inherit; }
  .user-btn:hover { background: var(--sidebar-hover); }
  .user-btn .name { flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .user-btn .space { display: block; font-size: calc(var(--font-size) - 3px); color: var(--sidebar-muted); overflow: hidden; text-overflow: ellipsis; }
  .avatar { display: inline-flex; width: 24px; height: 24px; flex-shrink: 0; border-radius: 50%; background: color-mix(in srgb, var(--sidebar-text) 14%, var(--sidebar-bg)); color: inherit; align-items: center; justify-content: center; font-size: calc(var(--font-size) - 3px); font-weight: 600; }
  /* a tenant's logo says the name, so it stands alone and larger */
  .brand :global(.site-mark.image.tenant-logo) { height: 44px !important; max-width: 180px !important; object-position: left center; }
  /* The footer sits at the bottom of the viewport, so the menu opens upward. */
  :global(.dropdown .menu.up) { top: auto; bottom: 100%; margin: 0 0 4px; left: 0; right: 0; }
  :global(.dropdown .menu.up button) { display: flex; align-items: center; gap: 8px; }
  /* Collapsed: a rail of icons. Desktop only; below 800px the sidebar is a drawer. */
  @media (min-width: 801px) {
    .sidebar.collapsed { width: 56px; }
    .sidebar.collapsed .brand :global(.site-mark.image.tenant-logo) { height: auto !important; max-width: 44px !important; }
    .sidebar.collapsed .brand { flex-direction: column; padding: 14px 0 8px; }
    .sidebar.collapsed .brand-name > :global(.space-badge) { display: none; }
    /* the badge is hidden in the rail, so the logo carries the space's color */
    .sidebar.collapsed :global(.site-mark.platform) { box-shadow: 0 0 0 2px var(--surface), 0 0 0 4px var(--space-platform); }
    .sidebar.collapsed :global(.site-mark.tenant) { box-shadow: 0 0 0 2px var(--surface), 0 0 0 4px var(--space-tenant); }
    .sidebar.collapsed .brand strong,
    .sidebar.collapsed .ws-label,
    .sidebar.collapsed .workspace-btn > :global(svg),
    .sidebar.collapsed .workspace-static-header span,
    .sidebar.collapsed .search-btn span,
    .sidebar.collapsed .search-btn .kbd,
    .sidebar.collapsed nav a > span:not(.notification-count),
    .sidebar.collapsed .personal a > span:not(.notification-count),
    .sidebar.collapsed nav a.child,
    .sidebar.collapsed .group,
    .sidebar.collapsed .user-btn .name,
    .sidebar.collapsed .user-btn > :global(svg) { display: none; }
    .sidebar.collapsed .workspace-btn,
    .sidebar.collapsed .workspace-static-header,
    .sidebar.collapsed .search-btn,
    .sidebar.collapsed nav a,
    .sidebar.collapsed .personal a,
    .sidebar.collapsed .user-btn { justify-content: center; padding-left: 0; padding-right: 0; }
    .sidebar.collapsed nav a, .sidebar.collapsed .personal a { position: relative; }
    /* the pill becomes a badge on the icon's corner */
    .sidebar.collapsed .notification-count { position: absolute; top: 1px; right: 3px; margin: 0; border-radius: 10px; padding: 0 4px; font-size: 10px; font-weight: 600; line-height: 14px; }
    /* the menus are wider than the rail, so they open to its right */
    .sidebar.collapsed .workspace-switcher .menu,
    .sidebar.collapsed .foot :global(.menu.up) { right: auto; width: 200px; }
  }
  @media (max-width: 800px) {
    /* the drawer is touched: its rows stay taller than the mouse needs */
    nav a, .personal a { min-height: 36px; padding-top: 6px; padding-bottom: 6px; }
    .search-btn { min-height: 36px; }
    .sidebar-collapse-btn { display: none; }
    .sidebar-close-btn { display: inline-flex; width: 28px; height: 28px; padding: 0; align-items: center; justify-content: center; border: 0; background: none; color: var(--sidebar-muted); cursor: pointer; border-radius: 4px; }
    .sidebar-close-btn:hover { background: var(--sidebar-hover); color: var(--sidebar-text); }
    .sidebar { position: fixed; z-index: 50; transform: translateX(-100%); transition: transform .2s ease; box-shadow: none; }
    .sidebar.open { transform: none; box-shadow: 4px 0 24px rgba(0, 0, 0, 0.15); }
  }
</style>
