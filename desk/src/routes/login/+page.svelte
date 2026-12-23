<script lang="ts">
  import SiteMark from "$lib/components/SiteMark.svelte";
  import { api } from "$lib/api";
  import { __, boot, siteName } from "$lib/boot.svelte";
  import { page } from "$app/state";
  import { landing } from "$lib/portal";
  import { credentialPath, loginMethods, normalizeTenant, pickMethod, remember, METHOD_KEY, tenantKey } from "$lib/login-methods";
  let usr = $state(""), pwd = $state(""), error = $state(""), busy = $state(false);
  let usrInput: HTMLInputElement | undefined = $state();
  let submit: HTMLButtonElement | undefined = $state();
  // the deployment's notice and demo account, if it declares them
  const offer = $derived(boot.data?.site?.login);
  function useDemo() {
    usr = offer?.demoUser || "";
    pwd = offer?.demoPassword || "";
    submit?.focus();
  }
  const providers = $derived(offer?.providers ?? []);
  // with password sign-in off the form stays reachable for Admin,
  // who keeps a password for the day the identity provider is down
  let showPassword = $state(false);
  // the e-mail form and each app's credential provider are tabs (#115)
  const methods = $derived(loginMethods(offer, __("E-mail"), __("Code by e-mail")));
  let chosen = $state(remember(METHOD_KEY));
  const active = $derived(showPassword ? "password" : pickMethod(methods, chosen));
  const credential = $derived(methods.find((m) => m.key === active && m.kind === "credential"));
  const passwordForm = $derived(active === "password" && (offer?.password !== false || showPassword));
  // sign-in with a code by e-mail (#180): the address, then the code it got
  const codeForm = $derived(active === "emailCode" && !!offer?.emailCode);
  let code = $state(""), codeSentTo = $state("");
  function choose(key: string) {
    chosen = key; error = ""; pwd = ""; code = ""; codeSentTo = "";
    remember(METHOD_KEY, key);
  }
  async function sendCode() {
    if (!usr.trim()) return;
    busy = true; error = "";
    try {
      await api.emailCodeRequest(usr.trim(), asked);
      codeSentTo = usr.trim(); code = "";
    } catch (err: any) { error = err.message; } finally { busy = false; }
  }
  function otherEmail() {
    codeSentTo = ""; code = ""; error = "";
  }
  // with tenants, a credential provider asks for the organization and signs in on
  // its own page; nothing lists the organizations (#117)
  const askTenant = $derived(!!credential && offer?.tenancy !== false);
  let org = $state("");
  $effect(() => { if (credential?.id) org = remember(tenantKey(credential.id)); });
  const asked = $derived(page.url.searchParams.get("redirect"));
  const redirect = $derived(asked || "/app");
  function ssoHref(id: string) {
    return `/api/auth/oidc/${encodeURIComponent(id)}/start?redirect=${encodeURIComponent(redirect)}`;
  }
  // literal keys, one per reason, so the catalogue extractor finds them all
  function ssoMessage(code: string | null): string {
    switch (code) {
      case null: return "";
      case "no_account": return __("There is no account for this e-mail address. Ask an admin to invite you.");
      case "unverified_email": return __("The provider did not confirm this e-mail address.");
      case "disabled": return __("User is disabled");
      case "domain": return __("This e-mail domain is not allowed to sign in here.");
      case "throttled": return __("Too many attempts. Try again later.");
      case "state": return __("The sign-in expired or was started in another browser. Try again.");
      default: return __("Single sign-on failed. Try again.");
    }
  }
  const ssoError = ssoMessage(page.url.searchParams.get("sso_error"));
  // `autofocus` fails Svelte's a11y check; focus the first field from the effect instead.
  $effect(() => { void active; void codeSentTo; usrInput?.focus(); });
  async function login(e: Event) {
    e.preventDefault();
    if (codeForm) {
      if (!codeSentTo) return sendCode();
      busy = true; error = "";
      try {
        const r = await api.emailCodeLogin(codeSentTo, code.trim());
        location.href = landing(r?.home, asked);
      } catch (err: any) { error = err.message; } finally { busy = false; }
      return;
    }
    if (askTenant && credential?.id) {
      if (!normalizeTenant(org)) return;
      const q = asked ? "?redirect=" + encodeURIComponent(asked) : "";
      // a new page, not a route change: the server gives it the organization's look
      location.href = credentialPath(credential.id, org) + q;
      return;
    }
    busy = true; error = "";
    try {
      let r;
      if (credential?.id) {
        r = await api.credentialLogin(credential.id, "", usr, pwd);
      } else {
        r = await api.login(usr, pwd);
      }
      location.href = landing(r?.home, asked);
    } catch (err: any) { error = err.message; } finally { busy = false; }
  }
</script>

<div class="wrap">
  <form class="card box" onsubmit={login}>
    <div class="logo"><SiteMark size={40} alt={siteName()} /></div>
    <h1>{__("Sign in")}</h1>
    {#if offer?.notice || offer?.demoUser}
      <div class="notice">
        {#if offer.notice}<p>{offer.notice}</p>{/if}
        {#if offer.demoUser}
          <dl>
            <dt>{__("Username")}</dt><dd><code>{offer.demoUser}</code></dd>
            <dt>{__("Password")}</dt><dd><code>{offer.demoPassword}</code></dd>
          </dl>
          <button type="button" class="btn" onclick={useDemo}>{__("Use demo account")}</button>
        {/if}
      </div>
    {/if}
    {#if ssoError}<div class="err">{ssoError}</div>{/if}
    {#each providers as p (p.id)}
      <a class="btn" href={ssoHref(p.id)} style="width:100%;justify-content:center">{__("Continue with {0}", [p.label])}</a>
    {/each}
    {#if providers.length && (passwordForm || credential || codeForm)}<div class="sep small">{__("or")}</div>{/if}
    {#if methods.length > 1 && !showPassword}
      <div class="tabs" role="tablist">
        {#each methods as m (m.key)}
          <button type="button" role="tab" aria-selected={active === m.key} class:on={active === m.key} onclick={() => choose(m.key)}>{m.label}</button>
        {/each}
      </div>
    {/if}
    {#if askTenant}
      <label>{__("Your organization")}
        <input class="input" bind:this={usrInput} bind:value={org} autocomplete="organization" autocapitalize="none" spellcheck="false" />
      </label>
      <button class="btn primary" bind:this={submit} disabled={!normalizeTenant(org)} style="width:100%;justify-content:center">{__("Continue")}</button>
    {:else if credential}
      <label>{__("Username")}<input class="input" bind:this={usrInput} bind:value={usr} autocomplete="username" autocapitalize="none" /></label>
      <label>{__("Password")}<input class="input" type="password" bind:value={pwd} autocomplete="current-password" /></label>
      {#if error}<div class="err">{error}</div>{/if}
      <button class="btn primary" bind:this={submit} disabled={busy} style="width:100%;justify-content:center">{__("Sign in")}</button>
    {:else if codeForm && !codeSentTo}
      <label>{__("E-mail")}<input class="input" type="email" bind:this={usrInput} bind:value={usr} autocomplete="email" autocapitalize="none" spellcheck="false" /></label>
      {#if error}<div class="err">{error}</div>{/if}
      <button class="btn primary" bind:this={submit} disabled={busy || !usr.trim()} style="width:100%;justify-content:center">{__("Send code")}</button>
    {:else if codeForm}
      <p class="small sent">{__("If {0} can sign in here, a code is on its way. It expires in {1} minutes.", [codeSentTo, String(offer?.emailCode?.ttlMinutes ?? "")])}</p>
      <label>{__("Code")}
        <input class="input code" bind:this={usrInput} bind:value={code} inputmode="numeric" autocomplete="one-time-code"
          maxlength={offer?.emailCode?.length} pattern="[0-9]*" spellcheck="false" />
      </label>
      {#if error}<div class="err">{error}</div>{/if}
      <button class="btn primary" bind:this={submit} disabled={busy || !code.trim()} style="width:100%;justify-content:center">{__("Sign in")}</button>
      <div class="row small">
        <button type="button" class="link" disabled={busy} onclick={() => { usr = codeSentTo; sendCode(); }}>{__("Send a new code")}</button>
        <button type="button" class="link" onclick={otherEmail}>{__("Use another e-mail")}</button>
      </div>
    {:else if passwordForm}
      <label>{__("Username")}<input class="input" bind:this={usrInput} bind:value={usr} autocomplete="username" /></label>
      <label>{__("Password")}<input class="input" type="password" bind:value={pwd} autocomplete="current-password" /></label>
      {#if error}<div class="err">{error}</div>{/if}
      <button class="btn primary" bind:this={submit} disabled={busy} style="width:100%;justify-content:center">{__("Sign in")}</button>
      {#if offer?.password !== false}
        <a class="small" href="/login/forgot" style="text-align:center">{__("I forgot my password")}</a>
      {/if}
    {/if}
    {#if offer?.password === false}
      {#if showPassword}
        {#if methods.length}<button type="button" class="small link" onclick={() => (showPassword = false)}>{__("Back")}</button>{/if}
      {:else}
        <button type="button" class="small link" onclick={() => (showPassword = true)}>{__("Admin sign-in")}</button>
      {/if}
    {/if}
  </form>
</div>

<style>
  .wrap { min-height: 100vh; display: flex; align-items: center; justify-content: center; padding: 16px; }
  .box { width: 100%; max-width: 360px; padding: 28px; display: flex; flex-direction: column; gap: 12px; }
  .logo { display: flex; }
  h1 { font-size: 18px; }
  label { display: flex; flex-direction: column; gap: 4px; font-size: calc(var(--font-size) - 2px); color: var(--muted); }
  .err { color: var(--red); font-size: calc(var(--font-size) - 1px); }
  .notice { background: var(--bg); border: 1px solid var(--border); border-radius: var(--radius); padding: 10px 12px; font-size: calc(var(--font-size) - 1px); display: flex; flex-direction: column; gap: 8px; }
  .notice p { margin: 0; white-space: pre-line; }
  .notice dl { margin: 0; display: grid; grid-template-columns: auto 1fr; gap: 2px 10px; align-items: baseline; }
  .notice dt { font-size: calc(var(--font-size) - 2px); color: var(--muted); }
  .notice dd { margin: 0; overflow-wrap: anywhere; }
  .notice .btn { align-self: flex-start; }
  .sep { text-align: center; color: var(--muted); }
  .link { background: none; border: 0; color: var(--muted); cursor: pointer; text-align: center; }
  .row { display: flex; justify-content: space-between; gap: 8px; }
  .sent { margin: 0; color: var(--muted); overflow-wrap: anywhere; }
  /* !important: above the 16px app.css gives every control on touch devices */
  .code { font-size: 18px !important; letter-spacing: 0.2em; text-align: center; font-variant-numeric: tabular-nums; }
  .tabs { display: flex; gap: 2px; padding: 2px; background: var(--bg); border: 1px solid var(--border); border-radius: var(--radius); }
  .tabs button { flex: 1; padding: 6px 8px; border: 0; border-radius: calc(var(--radius) - 2px); background: none; color: var(--muted); cursor: pointer; font-size: calc(var(--font-size) - 1px); }
  .tabs button.on { background: var(--surface); color: var(--text); box-shadow: var(--shadow); }
</style>
