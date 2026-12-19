# Changelog

Changes that matter to an app built on ddcore, newest first. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/); versions follow the policy in
[`docs/agent/conventions.md`](docs/agent/conventions.md). Anything under **Breaking** carries the
upgrade path, and apps should keep their `ddcore:` range below that release until they have
taken it.

This file holds `Unreleased` and the current minor series. Each older series has its own file
under [`docs/changelog/`](docs/changelog/): [0.32](docs/changelog/0.32.md), [0.31](docs/changelog/0.31.md), [0.30](docs/changelog/0.30.md), [0.29](docs/changelog/0.29.md), [0.28](docs/changelog/0.28.md), [0.27](docs/changelog/0.27.md), [0.26](docs/changelog/0.26.md), [0.25](docs/changelog/0.25.md), [0.24](docs/changelog/0.24.md), [0.23](docs/changelog/0.23.md), [0.22](docs/changelog/0.22.md), [0.21](docs/changelog/0.21.md), [0.20](docs/changelog/0.20.md), [0.19](docs/changelog/0.19.md), [0.18](docs/changelog/0.18.md), [0.17](docs/changelog/0.17.md), [0.16](docs/changelog/0.16.md), [0.15](docs/changelog/0.15.md), [0.14](docs/changelog/0.14.md), [0.13](docs/changelog/0.13.md), [0.12](docs/changelog/0.12.md), [0.11](docs/changelog/0.11.md), [0.10](docs/changelog/0.10.md), [0.9](docs/changelog/0.9.md), [0.8](docs/changelog/0.8.md), [0.7](docs/changelog/0.7.md), [0.6](docs/changelog/0.6.md), [0.5](docs/changelog/0.5.md), [0.4](docs/changelog/0.4.md), [0.3](docs/changelog/0.3.md), [0.2](docs/changelog/0.2.md), [0.1](docs/changelog/0.1.md).
The binary serves them all: `ddcore://changelog` is this file, `ddcore://changelog/<minor>` an
older series, and `whats_new` reads across every one of them.

<!-- #region releases -->
## Unreleased

### Breaking

- **A `User Permission` that would not work is refused, and the document it allows cannot be
  deleted (#191).** Before, a typo in `allow` or `applicable_for` saved a rule that restricted
  nothing, and the user still saw everything. Every write path (form, REST, code, `dbSet`, import)
  now refuses:
  - an `allow` or `applicable_for` that is not a DocType;
  - a `for_value` that does not exist;
  - an `applicable_for` that has no link to `allow`;
  - a second copy of the same rule.

  Deleting a document that a rule allows is refused too: dropping a user's last rule along with it
  would leave them unrestricted. Upgrade path: run `ddcore doctor`, which lists the stored rules
  that do not work, and correct or delete them; stored rules are not changed by the upgrade. Code
  and tests that create a rule before the document it allows should create the document first, or
  pass `ignoreLinks: true`. See `scopes`.

### Added

- **The `User Permission` form has pickers (#191).** The DocType and "Applicable For" are lists, by
  label, and the document is searched by title. The list and the form's header show the document's
  title instead of its id.
- **A DocType picker for any app (#191).** `options: "DocType"` on a `Data` field makes it a list
  of DocTypes, checked on save. `emptyLabel` names the empty choice of one, or of a `Select`
  ("All DocTypes"). See `fieldtypes`.
- **`ddcore doctor` lists the `User Permission`s that do not work (#191)**, in every tenant.

### Fixed

- **Merging a shared document could lift a user's scope in another tenant (#191).** On a site with
  tenancy, a person restricted in two tenants, to each of the two merged documents, lost the rule in
  one of them and saw everything there. Each tenant keeps its own rules now, and a rename or a merge
  drops the cached scopes of every tenant it touches.
- **Renaming a DocType carries the `User Permission`s that name it (#191).** They kept the old
  name, and so restricted nothing.
- **The form's header no longer offers to type over a `titleField` that is a Link**, whose value is
  an id, and shows the linked document's title.

## 0.33.15 — 2026-12-19

### Added

- **The site has a web app manifest (#190).** The server generates it at
  `/assets/site/manifest.webmanifest` from the site's name, favicon and theme colour, and every
  desk, sign-in and portal page links it. See [`conventions`](docs/agent/conventions.md).

### Fixed

- **A desk installed on a home screen opens on the workspace last used (#190).** Without a
  manifest, iOS saved the page the site was installed from, usually `desk.home`, and every launch
  opened it. It now opens `/app`. **Icons already installed keep the old address:** remove the icon
  and add it again.

## 0.33.14 — 2026-12-18

### Fixed

- **MCP: `filters` has a type, and is read from JSON text too (#189).** `list_docs`'s `filters`
  and `or_filters`, and `run_report`'s `filters`, published the schema `true`, which tells a
  client nothing about the value. Both effects were seen with claude.ai on the users' MCP:
  - `list_docs` refused filters a client sent as JSON text, with "filters must be a list or
    object";
  - `run_report` could run unfiltered and answer as if the filters had applied.

  Now:
  - `filters` declares its forms (a list, or an object; an object for a report), with an example;
  - both tools also read JSON text of those forms, as REST reads `?filters=`;
  - a report's filters that are not an object are refused with a `ValidationError`.

  The same change applies to the operator's `ddcore mcp`, and no tool argument of either server
  publishes an untyped schema any more.

## 0.33.13 — 2026-12-18

### Changed

- **The users' MCP is named after the site (#186).** Before, it called itself `ddcore`
  everywhere. It now uses the site's title (`title` in `ddcore.json`, otherwise the app's),
  translated into the reader's language, in these places:
  - `resource_name` in the protected-resource document;
  - `serverInfo.title` in `initialize`, alongside a `description` and `websiteUrl`
    (`DDCORE_URL`);
  - a new server card ([SEP-2127](https://modelcontextprotocol.io/seps/2127-mcp-server-cards)) at
    `/api/mcp/server-card`.

  The operator's MCP gives the same `title`. `serverInfo.name` stays `ddcore`. See
  [`mcp`](docs/agent/mcp.md).

### Fixed

- **Users' MCP: sign-in through Keycloak no longer fails when `DDCORE_MCP_SCOPES` is empty (#187).**
  With the variable empty, the protected-resource document had no `scopes_supported`. A client such
  as claude.ai then asked Keycloak for every scope of the realm, and Keycloak refused the request
  with "Invalid scopes" before anyone could sign in. Now:
  - an empty `DDCORE_MCP_SCOPES` means `openid email`;
  - the scopes are also sent as `scope` in the `401`'s `WWW-Authenticate`, which a client tries
    first;
  - a `/.well-known/` path ddcore does not serve (`oauth-authorization-server`,
    `openid-configuration`) answers 404 instead of the desk's HTML page.

## 0.33.12 — 2026-12-18

### Fixed

- **`extendDoctype` refuses an unknown key at load (#185).** `props: { mcp: false }` (for
  `doctype: { mcp: false }`), or a typo such as `permission`, used to load in silence and change
  nothing, which for an opt-out left the data exposed. The keys are `fields`, `set`, `doctype`,
  `permissions`, `hasPermission` and `permissionQuery`. A key of the wrong shape (`doctype: [...]`)
  is refused too. Keys inside `set` and `doctype` were already checked.
  **Upgrade:** an extension that loaded with such a key now stops `dev` and `migrate`. Move the
  value under the right key, or delete it.

- **`mcp: false` now keeps a DocType's child tables out of the users' MCP too (#184).** Before,
  `list_docs` on the child table's own name still answered its rows as REST does. A child table is
  now out when any DocType that embeds it opted out.

## 0.33.11 — 2026-12-18

### Added

- **An MCP server for a site's users, at `/api/mcp` (#184).** Staff connect Claude, or any MCP
  client, and read and change the site's documents as themselves.
  - **Tools.** `list_doctypes`, `get_doctype`, `list_docs`, `get_doc`, `insert_doc`,
    `update_doc`, `delete_doc`, `submit_doc`, `cancel_doc`, `call_method`, `list_reports` and
    `run_report`.
  - **Same rules as REST.** Each tool calls the function the matching REST endpoint calls, so
    roles, field levels, User Permissions, shares, `permissionQuery`, `allowCreate: false` and
    `whitelisted()` roles decide the same things. Audit and Version record the user, and answers
    come in the user's language.
  - **No operator tools.** The operator's tools (SQL, `eval`, `migrate`, jobs, maintenance) are
    not offered.
  - **Signing in.** A request carries the user's API key (`Authorization: token`) or an access
    token from the site's single sign-on provider (`Authorization: Bearer`, with
    `DDCORE_MCP_OIDC_PROVIDER=<provider>`, e.g. Keycloak). The token's `sub` finds the person as
    a desk sign-in does.
  - **Discovery.** A `401` points the client at `/.well-known/oauth-protected-resource/api/mcp`,
    which names the provider. A session cookie is never accepted there.
  - **Opting out.** `mcp: false` on a DocType (also through `extendDoctype`) keeps it out while
    REST serves it. `"mcp": {"users": false}` in `ddcore.json` turns the whole thing off.
  - **For server code.** `ddcore.session.signInMethod` is `"mcp:api_key"` or
    `"mcp:sso:<provider>"` for these calls.

  See `mcp`, which includes the Keycloak setup.

## 0.33.10 — 2026-12-07

### Added

- **Work in one of your own spaces per request with `X-Tenant` (#181).** A session of someone who
  works in several spaces may name one of them on each request. It can be a tenant where their row
  is enabled, or `""` (the header present and empty) for their platform row. The session does not
  move, so other tabs, and a server in between serving several areas at once, keep working where
  they are. Without the header nothing changes. A space they do not work in is refused as
  `/api/tenant/enter` refuses it ("You do not work in tenant …", 403). API keys, sessions opened by
  a tenant's credential provider, and impersonations still ignore the header. A session that
  reached a tenant this way ends when that tenant disables, deletes or revokes the person. See
  `tenancy`, "HTTP".

### Changed

- **`X-Tenant` from a tenant's user who does not work in the named tenant is refused (#181).**
  Before, the header was ignored for anyone but an operator, and the request quietly worked in
  the session's tenant. Now it gets a 403. A client that sends the header must name a space the
  person works in, or leave the header out.
- **An empty `X-Tenant` from an operator's session names the platform space (#181).** Before, it
  meant the tenant the session had entered. Leave the header out to keep that.

## 0.33.9 — 2026-12-07

### Added

- **When and how the current session signed in, on `ddcore.session` (#183).** Server code reads
  `ddcore.session.signedInAt` (an ISO 8601 UTC time) and `signInMethod` (`"password"`,
  `"sso:<provider>"`, `"email_code"`, `"credentials:<provider>"`) to ask for a recent sign-in
  before a sensitive action. Both come from the server's record of the session, and entering
  another tenant keeps them. `signedInAt` is `null` with no sign-in behind the request: Guest, a
  job, an API key (`signInMethod: "api_key"`), or an administrator impersonating the user
  (`"impersonation"`). A session opened before this release has the time and no method. See
  `auth`, "A recent sign-in before a sensitive action".

## 0.33.8 — 2026-12-07

### Fixed

- **A first single sign-on no longer links through an address a tenant wrote (#182).** On a site
  with tenancy, a first sign-in found the person by the provider's verified address in any row's
  `email`, a tenant's included. A tenant's administrator may edit the e-mail of a person who works
  only there, and the row keeps it when the person comes to work in other tenants. With an account
  at the provider for that address, the administrator could link it and sign in as the person
  everywhere. The address now links only through the person's id or their platform space row's
  e-mail. Someone known by another address only in a tenant row is linked by the operator
  (`ddcore user link`). With provisioning on, such an address is refused with `no_account`, never
  created. Links made before are kept: review them with `ddcore user identities <email>` and
  remove one with `ddcore user unlink`. Sites without tenancy are unchanged.

### Added

- **Single sign-on creates the account on a site with tenancy, in the platform space (#179).**
  `auth.sso.<id>.provision` was refused at load on a site with tenancy. It now takes
  `"space": "platform"`, which such a site must set: a first verified sign-in that finds nobody on
  the site creates the person in the platform space, with the policy's `userType` and `roles`, links
  the identity and opens the session there. Someone with a row in any space is never provisioned,
  and a tenant that later adds the address joins the same person. A `space` other than `"platform"`
  is refused at load. See `auth`, "Creating the account on the first sign-in".
- **Sign-in with a one-time code by e-mail (#180).** `auth.emailCode` (`enabled`, `ttlMinutes`,
  `length`) offers a passwordless sign-in. `POST /api/auth/email-code/request` with
  `{email, redirect}` mails a code to the person's own address (their id, as a recovery link) and
  answers the same for every address. `POST
  /api/auth/email-code/login` with `{email, code}` signs in **as the person**, answered like
  `/api/login`: on a site with tenancy the session lands where the person last worked and can move
  between their own tenants. The framework keeps the code (`ddcore_login_code`: hashed, one per
  address, burnt after five wrong tries, out of tenant code's reach). Signing in with a code uses
  the password throttle under the same keys, so a lockout holds against both and
  `ddcore user unlock` lifts both. Each attempt is audited as `account.login_email_code`. The code
  is mailed with the sensitive `core.login_code`, or with an app's own template named in
  `template`, which must be sensitive. `provision` takes the single sign-on policy, platform space
  included. `passwordLogin: false` does not affect it, and the desk's `/login` gains a *Code by
  e-mail* tab. See `auth`, "Sign-in with a code by e-mail".

## 0.33.7 — 2026-12-03

### Fixed

- **A File row can no longer name another tenant's file.** Storage keys carry no tenant, and a
  File row is what authorizes its bytes: a user of one tenant could insert a File whose `file_url`
  was another tenant's private file and then read it through `/private/files` as its owner, or
  delete its bytes by deleting the row. Inserting a File whose url another space already holds is
  now refused (403), and `file_url` is `setOnlyOnce`, so a row cannot be re-pointed afterwards by
  any write path, `ddcore.db.setValue` included. The same rule closes the forged-row route to the
  mail logo of 0.33.6.

## 0.33.6 — 2026-12-03

### Added

- **Mail branding from the default Letter Head (#178).** A new "Mail" section on Letter Head
  dresses every message the site sends, the core's own recovery and invitation mail included:
  `mail_logo` puts the Letter Head's image at the top, embedded in the message (PNG, JPEG or GIF,
  at most 256 KiB, uploaded through that Letter Head's own `image` field); `mail_accent_color` colours the button, whose text turns white or dark to
  stay readable; `mail_heading_color` colours headings and must read on white (3:1);
  `mail_footer` adds escaped plain text under the body. Apps still write blocks, never HTML; the
  plain-text part is unchanged, and with nothing set the HTML is exactly as before. Per tenant,
  as Letter Head is. The `method` transport's message gains `inline`, the logo with its
  `contentId`. Run `ddcore migrate` for the new columns. See `mail`, "Branding".
- **A Mailpit in `docker-compose.yml` for seeing mail in development.** Opt-in with
  `docker compose --profile mail up -d`: it catches whatever `DDCORE_MAIL_TRANSPORT=smtp` sends
  to `localhost:1055` and shows it rendered at `http://localhost:8055`, attachments and headers
  included, without delivering anything. `log` stays the default and `DDCORE_MAIL_DEBUG` still
  redirects mail through a real relay. See `mail` and `.env.example`.

## 0.33.5 — 2026-11-27

### Added

- **`descriptionPlacement: "tooltip"` on a field or a report filter (#176).** The description
  moves behind an info icon after the label, instead of under the input, where a long one made
  a report's filter card twice as tall as its inputs and pushed a form down. The tip opens on
  hover and on a keyboard focus, stays open on a click or a tap, and closes on Escape or a press
  outside; a screen reader reads it through the icon's `aria-describedby`. `"below"` (the
  default) keeps today's look. A field whose label is hidden keeps it below. Any other value
  fails the load. See `fieldtypes` and `report-api`.

### Fixed

- **In Safari, a Select is as tall as the inputs beside it (#177).** WebKit drew a `<select>`
  in its native look, which ignores padding: in a report's filter card or a form line it came
  out shorter than a Date or a Link, and a Datetime taller. Every single-line control is now
  32px in every engine, and the select draws its own chevron. A read-only (disabled) select
  shows none, which is how it reads as read-only.

## 0.33.4 — 2026-11-27

### Added

- **`ddcore.users.passwordStatus(user)` for app server code (#175).** It answers
  `{ hasPassword, elsewhere }`: whether the person has a password, and whether they also have a
  User row in another space of the site, never which. Since 0.32 neither fact was readable by
  app code.
  - `user` is an id or an e-mail, matched as inserting a User matches it, so an app can ask
    before it inserts. One that creates Users from an external directory checks `elsewhere`
    so it does not join two different people who share an address.
  - Anyone may ask about themself. About another User here, the caller needs read on User.
    About an address with no User here, the caller needs create on User, and `hasPassword` is
    then always `false`.
  - Code that read `password_hash` with `ddcore.db.getValue("User", …)`, which fails since
    0.32 with `Unknown field: password_hash`, reads `hasPassword` instead.
  - The SDK exports `PasswordStatus`. See `controller-api` and `auth`.

## 0.33.3 — 2026-11-27

### Fixed

- **`ddcore test` no longer writes to the site's bucket (#174).** On a site with
  `DDCORE_STORAGE=s3`, every test that saved or deleted a file went to the real bucket. That made
  a large suite about three times slower, and left objects there that the rolled-back
  transaction could not take back out.
  - `ddcore test` and the MCP `run_tests` now keep the tests' files in a temporary local
    directory, removed at the end, whatever `DDCORE_STORAGE` says.
  - `ddcore test` prints the backend it uses on its first line (`storage: …`).
  - A `.env` with `DDCORE_S3_FALLBACK_PREFIX` no longer has to be edited to run the suite locally.
  - `ddcore test --site-storage` uses the site's storage, for a test that needs the bucket.
  - See `storage` and `cli`.

## 0.33.2 — 2026-11-27

### Fixed

- **The report page no longer runs `execute` without the filters' defaults (#173).** It opened by
  calling `execute({})` only to read the report's meta. A report that refused the empty filters
  (`ddcore.throw("Set the period")`) left the page with an error and no filter card to set them.
  - The page now reads the meta from `GET /api/report/<name>?meta=1`, which does not run
    `execute` and checks the same permissions.
  - The first run gets the defaults and the URL's filters. A run that fails keeps the filter card.
  - A report that copied its filters' defaults into `execute` as a workaround can drop the copy.
  - See `report-api`.

## 0.33.1 — 2026-11-27

### Added

- **A report chart can be a heatmap (#172).** `type: "heatmap"` draws a matrix: a column per
  label and a row per dataset, each cell shaded by its value. A weekday × hour traffic report
  reads its peaks at a glance.
  - The scale runs from the lowest to the highest value, or from `min` to `max`. Its hue is
    `color` (`blue` by default), mixed into the theme's surface.
  - `null` is an empty cell. A cell prints its value when it fits, the tooltip names the row
    and the column, and a legend shows the scale.
  - `drill` is one array per row, `drill[row][col]`, so a click on a cell opens that slot.
  - The SDK's `ChartData` and `ChartDef` take the new `type`, plus `color`, `min` and `max`.
  - See `report-api`.

## 0.33.0 — 2026-11-25

### Breaking

- **Messages shown by the desk are text, not markup (#170).** This is a security fix: a message
  built from a document's data (`__("Did the lookup show {0}?", [frm.doc.full_name])`) ran any
  `<img onerror=…>` someone had typed into that field, for whoever clicked the button. The change
  covers `ddcore.ui.toast`, `confirm`, `msgprint`, `alert`, a dialog's `message`, and the server's
  `ddcore.throw` and `ddcore.msgprint`.
  - Line breaks in a message still show.
  - Upgrade path: a message that really carries markup passes `{ html: true }` (on a dialog spec,
    next to `message`) and escapes every value in it with `escapeHtml`, now exported from
    `@ddcore/desk-sdk`. A message that only escaped values to be safe can drop the escaping:
    `&amp;` would now show literally.
  - The server's `ddcore.bold(v)` is deprecated and returns `String(v)`.
  - See `form-api`.

### Changed

- **A failed single sign-on goes back to the page that started it (#171).**
  - A sign-in started under an app's static site (`start?redirect=/atleta/entrar`) fails back to
    that page with `sso_error=<code>` added to its own query, so the site shows the failure
    instead of the desk's `/login`.
  - This covers a missing state cookie too, as from an installed PWA's own cookie jar. The state
    in the query still names its sign-in, and is read without being spent.
  - A desk or portal sign-in still fails to `/login?sso_error=<code>`, which now keeps
    `&redirect=…`, so a retry goes where the first attempt was going.
  - When the start cannot be traced (an expired state), the new `auth.sso.<id>.errorRedirect`
    names the page, default `/login`.
  - The codes are unchanged. See `auth`, "Single sign-on".

<!-- #endregion releases -->
