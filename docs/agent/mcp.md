# The users' MCP (`/api/mcp`)

A site serves its own users an MCP server at `/api/mcp`. A person connects an MCP client
(Claude, Claude Code, any client that speaks streamable HTTP) and reads and changes the
site's documents **as themselves**. There are two MCP servers, and they are not the same thing:

| | The users' MCP (`/api/mcp`) | The operator's MCP (`ddcore mcp`, `/mcp` in dev) |
| --- | --- | --- |
| Who | any of the site's desk users | the developer or operator |
| Runs as | the signed-in user, under their permissions | `Admin` |
| Tools | documents, methods, reports | also SQL, `eval`, `migrate`, jobs, maintenance, vault, scaffolding, translations |
| Served | by `ddcore serve` and `ddcore dev` alike | stdio, or `/mcp` under `ddcore dev` only |

The rest of this page is about the users' MCP.

## The REST contract, under another name

Each tool calls the same function as the REST endpoint it names. Everything that decides an
answer over REST decides it here too:
- role permissions (`read`, `write`, `create`, `delete`, `submit`, `cancel`, `report`, `ifOwner`);
- field levels: fields above the user's `permlevel` are left out, and a filter on one is refused
  (see `field-permissions`);
- User Permission scopes (`scopes`), shares (`sharing`) and a controller's `permissionQuery`;
- `allowCreate: false`, child tables, virtual DocTypes and `tool` Singles;
- `whitelisted()` and its `roles`.

Audit and Version record the user, as for any write. The application's validation and hooks run.
Messages and labels come back in the user's language (`User.language`, or the site's).

| Tool | Same as |
| --- | --- |
| `whoami` | the user, how they signed in, and on a site with tenancy `site.tenant` of `GET /api/boot`: the space and the tenants they may name |
| `list_doctypes` | the DocTypes in `GET /api/boot`: the ones the user may read |
| `get_doctype` | `GET /api/meta/<doctype>` |
| `list_docs` | `GET /api/resource/<doctype>` (`filters`, `or_filters`, `fields`, `order_by`, `group_by`, `limit`, `start`, `with_count`) |
| `get_doc` | `GET /api/resource/<doctype>/<id>` |
| `insert_doc` | `POST /api/resource/<doctype>` |
| `update_doc` | `PUT /api/resource/<doctype>/<id>` |
| `delete_doc` | `DELETE /api/resource/<doctype>/<id>` |
| `submit_doc`, `cancel_doc` | `POST /api/resource/<doctype>/<id>/submit` and `…/cancel` |
| `call_method` | with `doctype` and `id`: `POST /api/resource/<doctype>/<id>/<method>`; without them: `POST /api/method/<path>` |
| `list_reports` | the reports in `GET /api/boot` |
| `run_report` | `GET /api/report/<name>` (`meta_only` is `?meta=1`) |

`limit` defaults to 20, and `0` is every row, as over REST.

`filters` and `or_filters` take the list form `[[field, op, value], ...]` or the object form
`{field: value}`, as described in `controller-api`. `{"any": [...]}` groups are accepted too. A
`run_report`'s `filters` is an object, `{fieldname: value}`, and `meta_only` lists its filters.
The input schema publishes these types. Some clients send a structured argument as JSON text,
so both tools read that as well, as REST reads `?filters=`. Anything else is refused with a
`ValidationError`. That includes a list given to `run_report`, which would otherwise run the
report unfiltered.

A whitelisted function reached through `call_method` is called as a `POST`:
- one whose `methods` leaves `POST` out is refused, as REST refuses that `POST`;
- `ddcore.session.request` has no `rawBody` or `headers`, which belong to an HTTP call. A
  function that needs them, such as an inbound webhook, is not meant for the MCP.

## Signing in

A request carries one of two credentials. A session cookie is never accepted on `/api/mcp`, so
a page open in the person's browser cannot reach it through their desk session.

- **The user's API key**, as for REST: `Authorization: token <key>:<secret>`. The key works in
  the space of its own row.
- **An access token from the site's single sign-on provider**: `Authorization: Bearer <token>`.
  This needs `DDCORE_MCP_OIDC_PROVIDER` (see below). ddcore is the *resource server* in the
  [MCP authorization spec](https://modelcontextprotocol.io/specification/2025-06-18/basic/authorization).
  The provider signs the person in and issues the token; ddcore never issues one.

The token is checked against the provider's published keys:
- its signature, its `iss` (the provider's issuer) and its expiry;
- its `aud`, which must contain the MCP's audience;
- that it is an access token: a Keycloak ID token (`typ: "ID"`) is refused.

Its `sub` finds the person exactly as a desk sign-in through that provider does (see `auth`, single
sign-on):
- the identity a sign-in or an administrator linked;
- otherwise the verified address (`email_verified`), which is linked on first use and audited
  as `account.identity_link` with `"via": "mcp"`.

The provider's `ALLOWED_DOMAINS` hold. A token never creates an account, and never maps groups
to roles: that happens when the person signs in to the desk. Anything else is a `401`.

A request without an accepted credential gets `401` with a `WWW-Authenticate` header. With a
provider configured, it is `Bearer resource_metadata="<url>/.well-known/oauth-protected-resource/api/mcp"`.
That protected-resource document (RFC 9728) names the provider as the authorization server, and is
how a client finds where to sign the person in:

```json
{ "resource": "https://gestao.example.com/api/mcp",
  "authorization_servers": ["https://sso.example.com/realms/acme"],
  "bearer_methods_supported": ["header"], "scopes_supported": ["openid", "email"] }
```

### Configuration

Whether the MCP is on is the site's decision, in `ddcore.json`. It is on by default, following
REST:

```jsonc
{ "mcp": { "users": false } }   // /api/mcp and its protected-resource document answer 404
```

The provider comes from the environment, like the providers themselves:

```bash
DDCORE_URL=https://gestao.example.com
DDCORE_OIDC_PROVIDERS=keycloak                 # the provider the desk already signs in through
DDCORE_OIDC_KEYCLOAK_ISSUER=https://sso.example.com/realms/acme
DDCORE_OIDC_KEYCLOAK_CLIENT_ID=ddcore
DDCORE_OIDC_KEYCLOAK_CLIENT_SECRET=…
DDCORE_MCP_OIDC_PROVIDER=keycloak              # accept its access tokens on /api/mcp
DDCORE_MCP_AUDIENCE=                           # default: <DDCORE_URL>/api/mcp
DDCORE_MCP_SCOPES=                             # default: openid email
```

`DDCORE_MCP_OIDC_PROVIDER` must name one of `DDCORE_OIDC_PROVIDERS` and needs `DDCORE_URL`. A
site with `"mcp": {"users": false}` refuses it.

`DDCORE_MCP_SCOPES` is what a client is told to ask the provider for. It is published as the
protected-resource document's `scopes_supported` and as `scope` in the `401`'s
`WWW-Authenticate`. Left empty, it is `openid email`: what the MCP needs from a token is the
address that finds the person, and the audience comes from a default client scope (below). Every
scope listed must be one the MCP client's client may request. Keycloak refuses an authorization
request that asks for any other with `invalid_request` "Invalid scopes", before the sign-in page.
A client that is told no scopes at all asks for every scope the provider lists, and fails the
same way.

### Keycloak

The realm the desk signs in through already holds the people. Three things are added there:

1. **A client for the MCP client**, e.g. `claude-mcp`: OpenID Connect, standard flow (authorization
   code) with PKCE `S256`. Its redirect URIs are the MCP client's: `https://claude.ai/api/mcp/auth_callback`
   for Claude, plus `http://localhost:*` callbacks for Claude Code. Make it confidential and give
   its id and secret to the client (claude.ai: the connector's *Advanced settings*). Alternatively,
   enable Keycloak's anonymous dynamic client registration with a *Trusted Hosts* policy.
2. **An audience for ddcore.** Keycloak does not put the requested `resource` into `aud`. Add a
   client scope, e.g. `ddcore-mcp`, with an *Audience* mapper whose *Included Custom Audience*
   is `https://gestao.example.com/api/mcp` (or `DDCORE_MCP_AUDIENCE`), and add it to `claude-mcp`
   as a default scope.
3. **The address in the token.** Keep the `email` scope on `claude-mcp` (a default scope), so
   the token carries `email` and `email_verified` for a person who has never signed in to the
   desk through Keycloak. `openid` and `email` are what ddcore tells the client to ask for; if
   `DDCORE_MCP_SCOPES` lists others, give `claude-mcp` those too, or Keycloak answers
   "Invalid scopes". A Keycloak subject is the same user across a realm's clients, so the
   identity a desk sign-in linked already finds them.

Then add the connector in the client with the URL alone: `https://gestao.example.com/api/mcp`.
It finds Keycloak through the `401` and the protected-resource document, and opens Keycloak's
sign-in page. The realm's single sign-on, MFA and federated providers apply there.

Claude Code with an API key instead:

```bash
claude mcp add --transport http gestao https://gestao.example.com/api/mcp \
  --header "Authorization: token <key>:<secret>"
```

### Tenancy

On a site with tenancy the calls work in one of the person's own spaces, as REST does:
- an API key works in the space of its row;
- a provider's token lands where the desk lands the person — for an operator too, which is the
  tenant they last worked in on the desk, or the platform space;
- `X-Tenant: <slug>` picks another space they work in, and a tenant they do not work in is refused;
- `?tenant=<slug>` on the address does the same for a client that cannot send a header, and pins
  a connector to one space: `https://gestao.example.com/api/mcp?tenant=modaverao`. An empty value
  names the platform space. Sending it with an `X-Tenant` that names another space is refused.

Pin a connector when the space matters. Where the desk lands a person moves whenever they switch
tenant on the desk, and a connector that only lands follows it.

With `?tenant=` the protected-resource document and the `401` name that address as the resource,
as RFC 9728 asks. A provider that turns the requested `resource` into the token's audience
(RFC 8707) puts the address with `?tenant=` there, and ddcore accepts it when
`DDCORE_MCP_AUDIENCE` is not set. Keycloak's audience comes from its mapper and does not change.

The `whoami` tool says who the connection is signed in as, the space its calls work in
(`tenant.id`, `""` for the platform space) and the tenants the person may name. The server's
instructions also say it. A call that needs a tenant and ran in the platform space is refused
with a note that names `X-Tenant` and `?tenant=`.

A tenant's System Manager may use the users' MCP. The operator's `/mcp` stays refused to them
(see `tenancy`).

### The connector's name

The users' MCP calls itself by the site's title: `title` in `ddcore.json`, otherwise the site's app
title (the name the desk's heading shows), translated into the reader's language. It gives that
name in every place a client may read one:

| Where | Field | Read |
| --- | --- | --- |
| `/.well-known/oauth-protected-resource/api/mcp` | `resource_name` | before sign-in, with OAuth |
| `/api/mcp/server-card` ([SEP-2127](https://modelcontextprotocol.io/seps/2127-mcp-server-cards)) | `title`, `description`, `websiteUrl` | before connecting, without a credential |
| `initialize` | `serverInfo.title`, `serverInfo.description`, `serverInfo.websiteUrl` | once connected |

`serverInfo.name` stays `ddcore`. The server card's `name` is the site's host in reverse DNS
(`com.example.gestao/mcp`).

Which field a client uses to suggest a connector's name is the client's choice. claude.ai's
**Add custom connector** may suggest a name of its own from the URL. The user can rename the
connector there before saving it.

## Keeping a DocType out

`mcp: false` keeps a DocType out of the users' MCP. It is absent from `list_doctypes`, every tool
that names it is refused with a `PermissionError`, and so is a report whose `refDoctype` it is.
REST and the desk serve it as before. Another app sets it under `doctype`:

```ts
// apps/portal/extensions/web_chat_session.extend.ts
export default extendDoctype("Web Chat Session", { doctype: { mcp: false } });
```

Check the effect with `list_doctypes` through `/api/mcp`: the DocType must be gone from it.

Its child tables are out with it, so their rows cannot be listed by the child's own name. It
closes the tools that name the DocType, not the data. A whitelisted function, a report without a
`refDoctype` or a Link's title may still show its rows, as they do over REST.

```ts
export default defineDoctype({ name: "Payroll Entry", mcp: false, /* … */ });
```

Left out, the MCP follows REST: what a user may do there, they may do here.

## What server code sees

`ddcore.session.signInMethod` is `"mcp:api_key"` for a call made with an API key, and
`"mcp:sso:<provider>"` for one made with a provider's token. `signInMethod.startsWith("mcp:")`
tells a controller or a whitelisted function that the call came through the MCP. `signedInAt`
is `null`: neither credential is a sign-in to a session, so a check for a recent sign-in refuses
both (see `auth`).

## Maintenance

While the site is in maintenance mode:
- reads go on, as REST's `GET`s do;
- document writes are refused by the engine's guard;
- `call_method` on a whitelisted function is refused, as `POST /api/method` is.

## Limits

- ddcore is never the authorization server. Signing in with OAuth needs a provider that issues
  JWT access tokens with an audience (Keycloak; most OpenID Connect providers). Opaque tokens
  and token introspection are not supported.
- There is no rate limit beyond REST's, which has none for signed-in calls. A key's failures
  are braked as over REST; a refused access token is not.
- A provider that does not mark its tokens' `typ` (Keycloak does) cannot have an ID token told
  apart from an access token. With such a provider, keep `DDCORE_MCP_AUDIENCE` different from the
  desk client's id, so that no ID token carries the MCP's audience.
- A whitelisted function cannot opt out of the MCP alone. Use `roles`, or check `signInMethod`.
- The transport is stateless: no server-to-client requests, no resumable streams.
