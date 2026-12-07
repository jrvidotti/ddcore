# Sending mail

One call queues one message from a declared template, records what became of
it, and hands it to a worker. There is no outbox to poll and no send function to
call: the framework's own recovery and invitation messages travel this same
road, which is what keeps it honest.

## A template

A message lives in `mail/<name>.mail.ts`, next to `doctypes/` and `services/`.
Nothing registers it — the file is enough.

```ts
import { defineMailTemplate, _ } from "@ddcore/sdk";

export default defineMailTemplate<{ order: string; customer: string; url: string }>({
  name: "shop.order_confirmed",
  subject: (d) => _("Your order {0} is confirmed", [d.order]),
  body: (d, b) => [
    b.p(_("Hi {0},", [d.customer])),
    b.p(_("We received your order.")),
    b.table([_("Item"), _("Qty")], d.lines.map((l) => [l.item, l.qty])),
    b.button(_("View order"), d.url),
  ],
});
```

`name` is unique across every installed app, like a DocType name, so prefix it
with the app's own. Declaring the same name twice is a load error naming both
files.

**Both functions run at delivery, in the reader's language**, so every string in
them has to be a literal `_("…")` call. The extractor collects `_(…)` by syntax:
a subject assembled through a helper is reported as `dynamic`, `make check` sees
nothing missing, and the message goes out in English on a translated site. This
is the same trap a Select's values have, for the same reason — see
[i18n](i18n.md).

## Blocks

An app never writes HTML. `body` returns blocks, and the core renders both the
plain-text and the HTML part from the same list, escaping as it goes:

| Block | Text part | HTML part |
| --- | --- | --- |
| `b.p(text)` | a paragraph | `<p>` |
| `b.h(text)` | underlined with `=` | `<h2>` |
| `b.button(text, url)` | `text: url` | a styled link |
| `b.table(head, rows)` | columns aligned by rune | `<table>` |
| `b.rule()` | a line of dashes | `<hr>` |

The plain-text part always spells a button's address out, which is also what
lets `ddcore user invite` work with no transport configured.

A `button` whose URL carries a scheme other than `http`, `https` or `mailto`
renders as text rather than a link. A block type the core does not know renders
as nothing — a newer app against an older core loses that block instead of
leaking a struct into somebody's inbox.

## Branding

An app does not style its messages; the site does, once, for every message it
sends — the framework's own recovery and invitation mail included. The look is
read off the **default Letter Head** (the one print uses, see
[print](print.md#letter-head)), from its "Mail" section:

| Field | What it does |
| --- | --- |
| `mail_logo` | puts the Letter Head's `image` at the top of the message, aligned by its `align` |
| `mail_accent_color` | the button's background |
| `mail_heading_color` | headings, and the rule under a table's header |
| `mail_footer` | plain text under the message, after a rule |

Empty fields keep the core's own look, and with no default Letter Head — or one
with nothing in its "Mail" section — a message is exactly what it always was.
Branding is the HTML part's business: the plain-text part is the same either
way.

- **The logo travels inside the message**, as an inline part of the HTML
  (`multipart/related`, referenced by `cid:`), so it shows where a client blocks
  remote images and a private File works as well as a public one. It must be a
  PNG, JPEG or GIF of at most 256 KiB, because every message carries it, and it
  must be **uploaded through that Letter Head's `image` field**: the bytes are
  read only for a `File` of the same tenant attached to that Letter Head, never
  for a URL typed in, which could otherwise name another tenant's private file. Its alt
  text is the site's name (`title` in `ddcore.json`), or else the Letter Head's.
  A logo that is missing, too large, another kind of image or not that Letter
  Head's own upload is left out with a warning in the log; the message still
  goes.
- **The button stays readable.** Its text is white or dark, whichever contrasts
  better with the accent, so a light brand colour cannot make it disappear.
- **A heading colour must read on white**: saving one whose contrast is below
  3:1 is a `ValidationError`.
- **The footer is data, not markup.** It is escaped, keeps its line breaks, and
  is not translated: one text for every reader.
- **Per tenant.** Letter Head belongs to the tenant, so a tenant's own default
  Letter Head brands its messages, and a tenant without one sends the core's
  look rather than the platform's.

## Sending

```ts
const { delivery } = ddcore.sendMail({
  template: "shop.order_confirmed",
  to: customer.email,
  args: { order: doc.id, customer: doc.customer_name, url: link, lines },
  attach: [doc.invoice],                          // File ids, or a file_url
  reference: { doctype: "Sales Order", id: doc.id },
  key: `order-confirmed:${doc.id}`,               // optional
});
```

Synchronous, like everything else on the server, but delivery is not. The record
and the job are both written on **your** transaction:

- A request that rolls back has sent nothing and left nothing behind.
- A template nobody declared, an address that is not an address, and an
  attachment you may not read all fail **here**, in your own transaction, rather
  than alone in a worker half an hour later.
- A recipient under the reserved `.invalid` domain — the placeholder address of a
  User with no mailbox (see "Sign-in through an app" in `auth`) — is dropped. When
  nobody else is left, nothing is queued and the answer is
  `{ delivery: "", skipped: true }` rather than an error.

`lang` overrides the language; by default it is the recipient's, if they are a
user of this site, and the site's otherwise. The language of whoever pressed the
button never decides what a reader receives.

`key` makes a send idempotent: the column is unique, so a second call with the
same key is refused by the database rather than delivered twice. Without a key,
two identical messages are two messages — resending an invitation is a thing
people do on purpose.

## Attachments

`attach` takes `File` document ids, or the `file_url` an `Attach` field
stores. Permission is decided once, when the message is queued, in your context:
read permission on the document a file hangs from is read permission on the
file, and a detached file belongs to its owner. It is the same rule
`/private/files` applies, because it is the same function.

`DDCORE_MAIL_MAX_ATTACHMENT` caps the total bytes on one message (10 MiB by
default), summed from `File.file_size` before anything is queued.

## The record

Every message becomes an `Email Delivery`, at `/app/EmailDelivery` for a System
Manager. It holds the recipient, the subject, the template and its arguments,
the language, the attachments, the reference, and the outcome:

| Status | Meaning |
| --- | --- |
| `Queued` | written, not yet attempted |
| `Sent` | the transport accepted it |
| `Failed` | it did not go; the job retries up to three times |
| `Uncertain` | the connection failed *after* the message was handed over |

`Uncertain` is not retried. The relay may already have it, and trying again is
precisely how the same message arrives twice. SMTP does not promise
exactly-once delivery, and this is the framework declining to pretend otherwise.

**The rendered body is never stored.** A message is re-rendered from its
template and arguments whenever it is needed, which keeps the table small and
keeps the body's contents out of a table admins can read.

Deleting the document a message refers to does **not** delete the record: an
order can be deleted, an invoice that already reached a customer cannot be
un-sent. Renaming the document does follow.

## Linking to a document

A message is read outside the desk, so a link in it has to be absolute.
`ddcore.docUrl(doctype, id)` returns the desk address of a document and
`ddcore.siteUrl()` the site's public address (`DDCORE_URL`, without a trailing slash):

```ts
body: (d, b) => [b.p(d.message), b.button(_("Open document"), ddcore.docUrl("Sales Order", d.id))],
```

The DocType goes into the address without its spaces — `https://erp.example.com/app/SalesOrder/SO-1`
— which is how the Desk writes every path (see "Navigation" in `form-api`).

Without `DDCORE_URL` both point at `http://localhost:<port>`, which is why startup warns
when it is unset. The core's own `core.notification` template
(`core/mail/notification.mail.ts`) is built this way.

## Messages that carry a credential

A template whose arguments are a secret — a recovery link, a one-time token —
must say so:

```ts
export default defineMailTemplate<{ link: string }>({
  name: "core.reset",
  sensitive: true,
  subject: () => _("Reset your password on {0}", [site()]),
  body: (d, b) => [b.button(_("Choose a new password"), d.link)],
});
```

A sensitive message keeps only its metadata: who it went to, its subject,
whether it arrived. Its arguments travel in the job payload and nowhere else,
and it cannot be re-rendered after the fact.

**Leaving `sensitive` off a template that mails a credential writes that
credential into `tab_email_delivery`, where every System Manager can read it.**
Nothing detects this for you. The framework's own messages that carry a
credential — `core/mail/invite.mail.ts`, `core/mail/reset.mail.ts` and the
sign-in code, `core/mail/login_code.mail.ts` — are declared this way, and are
the example to copy. Keep the credential out of the subject too: a sensitive
message's subject is still stored.

Note what this does *not* fix: the job payload is a column too. A live token
sits in `ddcore_job` until the retention sweep removes the finished row — seven
days by default, thirty if the send failed (`jobRetentionDays` and
`jobRetentionFailedDays` in `ops`; see [operations](ops.md)). A recovery link
expires long before that, so the window is bounded by the token's own lifetime
rather than by the sweep. It is much less exposure than storing the body, and it
is not zero.

## Where a message goes

Transport is deployment, not site configuration, so all of it is environment —
see [authentication](auth.md) and `.env.example`:

- `log` (the default) writes the message, link and all, to the log, and hands
  the link back to whoever asked. This is what makes development and
  `ddcore user invite` work with nothing configured.
- `smtp` talks to a relay. It refuses to send credentials in the clear to
  anything but loopback. In development mode, `DDCORE_MAIL_DEBUG=admin@email.com`
  redirects all outgoing messages to that address using plus-tag subaddressing
  (`admin+recipient_domain_com@email.com`) and adds an `X-Original-To` header,
  preventing accidental delivery to real recipients.
- `method` hands the composed message to an app function named by
  `DDCORE_MAIL_METHOD` — an HTTP mail API, usually. It receives
  `{ to, subject, text, html, attachments, inline }`, with each file's bytes
  base64-encoded, and is expected to throw if it could not send. `inline` holds
  the branding's logo, `{ filename, contentType, contentId, content }`, which
  `html` refers to as `cid:<contentId>`; hand it to the API as an inline
  attachment with that content id. It is empty when there is no logo.

`ddcore doctor` reports which transport is live.

## Seeing mail in development

Three ways, each for its own question:

- **`log`** (the default) needs nothing, and `ddcore user invite` prints the
  link. You read the message as raw text in the log.
- **Mailpit** shows the message as a mail client would: the rendered HTML, the
  plain-text part, attachments and headers, with every recipient as the app
  addressed it. The message goes through the whole SMTP path — the queue, the
  worker, MIME assembly, `tab_email_delivery` — and reaches no one.
  `docker-compose.yml` has one, opt-in:

  ```sh
  docker compose --profile mail up -d
  # UI: http://localhost:8055
  ```

  ```sh
  DDCORE_MAIL_TRANSPORT=smtp
  DDCORE_MAIL_FROM=ddcore <no-reply@localhost>
  DDCORE_SMTP_HOST=localhost
  DDCORE_SMTP_PORT=1055
  DDCORE_SMTP_TLS=none
  ```

  No username, so nothing is sent in the clear. With `smtp`, the link of an
  invitation or a recovery is no longer handed back to the caller: open it from
  the message in Mailpit.
- **`DDCORE_MAIL_DEBUG`** with a real relay, for what only real delivery tells
  you: SPF and DKIM, and how Gmail or Outlook display the message. Every
  recipient is rewritten into your own inbox, so no customer gets it.

## What this is not

There is no inbound mail, no IMAP, no bounce handling, no CC or BCC, no
Reply-To, no per-message From, and no resend button. An app that generates a PDF
or a spreadsheet writes a `File` first and attaches it by id: `ddcore.print.pdf`
turns a print template into one (see [print](print.md#from-server-code)), and
`ddcore.spreadsheet.file` columns and rows into an XLSX or a CSV (see
[export](export.md#from-server-code-ddcorespreadsheetfile)). There is no way to
attach raw bytes, because bytes with no owner have no retention policy and no
permission.
