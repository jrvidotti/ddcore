# File storage

Uploaded files — `Attach` field values, attachments on a document, mail
attachments — are `File` documents. The row holds the metadata; the bytes live
in a **store**, chosen per deployment:

| Backend | Where the bytes are | Download |
| --- | --- | --- |
| `local` (default) | `<dataDir>/files/public` and `<dataDir>/files/private` | streamed by the server |
| `s3` | an S3-compatible bucket: AWS S3, Cloudflare R2, MinIO, Backblaze B2 | a public file is streamed by the server; for a private one the server checks permission, then redirects to a short-lived presigned URL |

App code never touches the store directly: files enter through `POST /api/upload`
or `ddcore.files.save`, and leave through `/files/…`, `/private/files/…`,
`ddcore.files.read`/`sha256` or `ddcore.files.presign`. A file's `file_url` (`/files/<name>` or
`/private/files/<name>`) is its only name, on both backends, so moving a site
between them does not change a row.

## Configuration

Storage is a deployment decision and its credentials are secrets, so it is read
from the environment (`.env` or the real environment), never from `ddcore.json`:

```sh
DDCORE_STORAGE=s3                     # default local; the name is case-insensitive
DDCORE_S3_ENDPOINT=s3.amazonaws.com   # host[:port], no scheme; this is also the default
DDCORE_S3_REGION=us-east-1            # default empty
DDCORE_S3_BUCKET=my-site-files        # required, no default
DDCORE_S3_ACCESS_KEY=...              # required, no default
DDCORE_S3_SECRET_KEY=...              # required, no default
DDCORE_S3_PREFIX=                     # default empty: several sites in one bucket. Surrounding slashes are trimmed
DDCORE_S3_USE_SSL=true                # default
DDCORE_S3_PATH_STYLE=false            # default: the client auto-detects addressing. true forces endpoint/bucket, which MinIO and most self-hosted servers need
DDCORE_S3_PRESIGN_TTL=5m              # default 5m, 1s..168h
DDCORE_S3_FALLBACK_PREFIX=            # default unset: another site's prefix that reads fall back to; "/" is the bucket root. See below
```

An unset bucket or credential, an endpoint with a scheme, a `DDCORE_S3_PRESIGN_TTL`
that is not a duration in range, a `DDCORE_S3_FALLBACK_PREFIX` without
`DDCORE_STORAGE=s3` or equal to `DDCORE_S3_PREFIX`, or an unknown backend stops the
process at boot.
Nothing else is checked there: no connection is opened until the first request,
so a bucket that does not exist, a wrong key or an unreachable endpoint surfaces
only on the first upload or download. `ddcore doctor` does not probe the bucket
either; it prints `storage: s3 <endpoint>/<bucket>/<prefix> (presigned links
valid <ttl>)`, without the `/<prefix>` when there is none — with a fallback,
`(read-only fallback <endpoint>/<bucket>/<fallback>; presigned links valid <ttl>)` — or
`storage: local <dataDir>/files` — never the keys. The same string is
the `storage` field of `doctor --json`.

Object keys are `<prefix>/public/<name>` and `<prefix>/private/<name>`: the
same layout as the local `files/` directory.

**Tests never use the configured storage.** `ddcore test` and the MCP `run_tests` keep the
tests' files on the local disk, in a temporary directory removed at the end, whatever
`DDCORE_STORAGE` (and `DDCORE_S3_FALLBACK_PREFIX`) say. A rolled-back transaction cannot take
an object back out of a bucket, and each file would cost a round trip. `ddcore test
--site-storage` opts into the site's storage, for a test that is about the bucket itself.

## Access

- **Keep the bucket private.** Public files are not served from a public bucket
  URL; they go through `/files/…`, which is the server reading the store for
  anyone who asks, Guest included. Nothing there is permission-checked; only the
  file's random name keeps it obscure.
- **A public file is cached for good.** Its name is random and the bytes under
  it never change, so `/files/…` is answered `200` by the server itself, on both
  backends, with `Cache-Control: public, max-age=31536000, immutable`,
  `Last-Modified` and (on `s3`) the bucket's `ETag`; a conditional request gets
  `304` and a `Range` request `206`. A browser does not ask again, and a CDN in
  front of the site keeps the file at its edge. Two consequences: with `s3` the
  server carries the bytes of public files (put a CDN in front for heavy use),
  and a deleted public file can outlive its deletion in those caches. A
  `404` carries no such header.
- `/private/files/…` answers only a signed-in user who may read the File (the
  document it is attached to, and the field if it is restricted — see
  `field-permissions` and `sharing`). With `s3`, only then does the server
  issue a presigned URL.
- A presigned URL works for anyone holding it until it expires. Keep
  `DDCORE_S3_PRESIGN_TTL` short; the redirect is sent with `Cache-Control: no-store`, and
  a new URL is signed on every request, so a private file is never cached.
- Only `.png`, `.jpg`, `.jpeg`, `.gif`, `.webp` and `.pdf` are served inline —
  another image type such as `.bmp` or `.avif` downloads. Everything else is a
  download with `application/octet-stream`, whatever content type the uploader
  claimed. With `s3` a private file gets this through the presigned URL's
  response overrides; `X-Content-Type-Options: nosniff` and the CSP sandbox are
  on its redirect only, so the bucket's own response carries neither. A public
  file, streamed by the server, carries both.
- A bare `/files/` lists nothing.

### Uploading onto a document

`POST /api/upload` with `doctype` and `doc_id` hangs the file on that document, which lets
everyone who reads the document read the file. So it needs **write** on the document. With
`doctype` and no `doc_id`, or with an id that does not exist yet (a document being created),
it needs `create` or `write` on the DocType, and the file is stored detached. When the
document is saved, each `Attach`/`Attach Image` value, child rows included, that names a
detached file **the saving user uploaded** attaches it to the document, under the field, or
the Table field for a row. From then on the file follows the document. Before this, a file
picked on a new form stayed readable only by its uploader and System Manager. A Website User
uploads only into an editable attachment field of a portal page, and always privately
(see `portal`).

### From server code

`ddcore.files.save` stores bytes a controller or a job holds — text, base64, or a
download — as a `File`:

```ts
// a job copying media a third party serves for a few minutes, behind a token
const f = ddcore.files.save({
  doctype: "WhatsApp Message", id, fieldname: "media",
  fromUrl: url, headers: { Authorization: `Bearer ${token}` },
  filename: "voice.ogg", maxBytes: 16 << 20, timeout: 20,
});
// or from bytes already in hand
ddcore.files.save({ filename: "a.png", contentBase64: ddcore.http.get(u, { responseType: "base64" }).body });
// download as base64 and send on as multipart (a transcription API)
const audio = ddcore.http.get(url, { responseType: "base64" }).body;
ddcore.http.post("https://api.openai.com/v1/audio/transcriptions", [
  { name: "model", value: "gpt-4o-mini-transcribe" },
  { name: "file", filename: "audio.ogg", contentType: "audio/ogg", base64: audio },
], { bodyEncoding: "multipart", headers: { Authorization: "Bearer " + key } });
```

- Exactly one of `content` (text, stored as UTF-8), `contentBase64` and `fromUrl`.
  `fromUrl` is a GET with `headers` and `timeout` (seconds, default 15); a status
  outside 2xx throws. `maxBytes` defaults to 50 MiB, and a larger file throws.
  Redirects are followed as `ddcore.http` follows them: a hop to another host drops
  `headers`, so a signed object-storage URL behind the redirect gets no token.
- The rules are an upload's: attaching to `doctype`/`id` needs **write** on it (or on
  the DocType, for an id not saved yet), a restricted field forces the file private,
  an `Attach Image` field takes only an image, and the stored name is random with a
  safe extension. `ignorePermissions: true` skips the write check, for server code
  that attaches on the system's behalf (a webhook, a job).
- A file is private unless `isPrivate: false`. `filename` defaults to the last
  segment of `fromUrl`, `contentType` to the download's, then to the extension's.
- The row is written on the current transaction. The bytes cannot be, so a
  rollback — of the request, or of the savepoint the call ran in — deletes them.

`ddcore.files.presign(fileUrl, { ttl })` returns a URL that serves the file to
anyone holding it for `ttl` seconds (default `DDCORE_S3_PRESIGN_TTL`, at most 7
days): how a file reaches a third party with no session, such as a messaging API
that fetches media by link. It needs read on the File (the rule of
`/private/files`; `ignorePermissions: true` skips it) and the **s3** backend: the
URL is the bucket's own presigned GET. The local backend has no signing key every
process shares, so it throws there.

`ddcore.files.read(file, { maxBytes, ignorePermissions })` reads a File's bytes
back, on either backend: `{ base64, contentType, size, fileName }`. `file` is
the File's id or its `file_url` — an `Attach` value as it is. `sha256(file, {
output, ignorePermissions })` hashes the bytes as they are stored, which is what
`sha256sum` prints for the file, in hex unless `output` is `"base64"` or
`"base64url"`:

```ts
// a contract that commits to the photo the customer took while signing
const photoHash = ddcore.files.sha256(doc.agreement_photo);
const { base64, contentType } = ddcore.files.read(doc.agreement_photo, { maxBytes: 5 << 20 });
```

- Both need read on the File, as a download does: a private file follows
  `/private/files` (the document it is attached to, and its field), a public one
  is anyone's. `ignorePermissions: true` skips the check.
- `read` throws above `maxBytes` (default 50 MiB), since the bytes land in a
  string in memory; `sha256` streams them and has no limit.
- A File with no row is `NotFoundError`, and so is a row whose bytes are not in
  the store. `contentType` is the one the File recorded, else the extension's.
- To show a private image in a print, use `b.image` (see `print`): the server
  inlines it itself.

## Thumbnails

Lists and cards draw a photo in a few dozen pixels. A **public image**
(`.png`, `.jpg`, `.jpeg`, `.gif`, `.webp` under `/files/…`) has small variants
at `/files/<name>?w=<n>`, `n` one of **64, 128, 256, 512**:

```html
<img src="/files/a1b2c3.png?w=128">
```

- The variant fits inside `n`×`n`, keeps the aspect ratio and is **never
  enlarged** (a smaller image is re-encoded at its own size). A JPEG's EXIF
  orientation is applied, the way the browser shows the original. A GIF gives
  its first frame.
- It is a JPEG, or a PNG when the image has transparency (there is no WebP
  output). It is served like the public file: inline, `nosniff`, the CSP
  sandbox, and the same immutable `Cache-Control`.
- Any other `w` answers `400`. On a file that is not a public image — a PDF, a
  `/private/files/…` URL — `w` is ignored and the original is served; private
  thumbnails are not offered.
- It is made on the **first request** and stored under
  `thumbs/<name>/<n>.jpg|.png`, beside `public/` and `private/` (with `s3`, under
  the same prefix). Later requests read it back. Concurrent first requests
  share one decode, and at most two decodes run at a time. An original over
  50 MiB or 40 megapixels, or one that does not decode, is served as is.
- Thumbnails are a cache: a backup leaves them out, and they are made again
  after a restore. Deleting the `File` deletes them.

Build the URL with `ddcore.files.thumbUrl(fileUrl, width)` — on the server
(`controller-api`) and in the desk or portal (`form-api`). It rounds `width` up
to the next size (past 512 it is 512) and returns any other URL unchanged, so
an `Attach` value of any kind can be passed; ask for twice the CSS size so a
retina screen gets a sharp picture. The desk's list column of an
`Attach Image`, the card image and the `Attach` field's preview use it.

## Deletion

Deleting a `File` deletes its bytes, and deleting a document deletes the rows and
bytes of the files naming it in `attached_to_doctype`/`attached_to_id`. The
bytes are removed **after the transaction commits**, so a rolled-back delete
keeps them. Removal is best effort: if the store refuses, the delete still
succeeds and the server logs `file bytes left behind after delete` with the
`file_url`. A public image's thumbnails go with it (`thumbnails left behind
after delete` when they cannot).

An upload whose `File` row cannot be inserted removes the bytes it just wrote.

Deleting the row is the only thing that removes bytes. These do not:

- replacing or clearing an `Attach` value — the old `File` row and its bytes stay;
- editing a `File`'s `is_private` — nothing moves in the store. Its `file_url`
  cannot be edited at all: it is `setOnlyOnce`, on every write path, because a
  re-pointed row would hand its owner somebody else's file;
- deleting a document an attachment reaches only through an `Attach` value: an
  upload that carried no `doctype`/`doc_id` has no `attached_to_*` to cascade from.

Role `All` holds `create` and `delete` on `File` with `ifOwner`, so any user can
remove orphaned bytes by inserting a row with that `file_url` and deleting it
again — never bytes a `File` row still names, because `file_url` is `unique`.
Storage keys carry no tenant, so on a site with tenancy that holds across spaces
too: inserting a `File` whose `file_url` another tenant's (or the platform's)
`File` already names is refused, which keeps one tenant from reading another's
private file through `/private/files`, or deleting it.

Not covered: bytes already orphaned, with no row left to delete — including files
orphaned by direct SQL on `tab_file` — quotas, and retention windows (PRD-05,
deferred).

## A development site on a copy of production

A development site restored from production's database names production's
files, but looks them up under its own prefix, where they are not. Pointing it
at production's prefix would let it write and delete production's objects (an
R2 token cannot be limited to a prefix), and copying them duplicates the
storage. Instead, keep the site on its own prefix and **read through to
production's**:

```sh
# the development site's .env, on production's bucket
DDCORE_STORAGE=s3
DDCORE_S3_BUCKET=ddcore
DDCORE_S3_PREFIX=gestao-dev
DDCORE_S3_FALLBACK_PREFIX=gestao      # production's DDCORE_S3_PREFIX; "/" when it has none
```

- **Reads fall back.** A key the site's own prefix does not hold is read under
  the fallback one: `/files/…` (and the source of a `?w=` thumbnail),
  `/private/files/…` (presigned on the fallback object, after the site's own
  permission check), `ddcore.files.read`, `ddcore.files.sha256`, `ddcore.files.presign`
  and an export's attachments. An object under the site's own prefix wins.
- **Nothing else does.** Uploads, `ddcore.files.save`, generated thumbnails and
  backups are written under the site's own prefix; deleting a `File` deletes only
  the site's own object (production's stays, so `/files/…` keeps answering from
  it), and a backup lists only the site's own objects. A thumbnail production has
  already made is read from its prefix too.
- The backup bucket (`DDCORE_BACKUP_S3_*`) never inherits the fallback.

## Moving an existing site to S3

Copy the directory, then switch the variable:

```sh
mc mirror data/files myremote/my-site-files/<prefix>
```

Then set `DDCORE_STORAGE=s3` and restart. A backup round trip does the same work:
`ddcore restore` writes every `files/*` entry of the archive into whatever store
is configured, so an archive taken on `local` and restored with `DDCORE_STORAGE=s3`
moves the site's bytes into the bucket. A backup collects the files through the
store's own listing, and `ddcore backup --to s3` falls back to these `DDCORE_S3_*`
settings for any `DDCORE_BACKUP_S3_*` left unset — see [backup.md](backup.md).

`ddcore export --attachments` reports any File whose bytes the new store cannot
find as `missing`.

## Local S3 for development

`docker-compose.yml` has an opt-in MinIO with a `ddcore` bucket:

```sh
docker compose --profile s3 up -d
# console: http://localhost:9001  (ddcore / ddcore-secret)
```

```sh
DDCORE_STORAGE=s3
DDCORE_S3_ENDPOINT=localhost:9000
DDCORE_S3_BUCKET=ddcore
DDCORE_S3_ACCESS_KEY=ddcore
DDCORE_S3_SECRET_KEY=ddcore-secret
DDCORE_S3_USE_SSL=false
DDCORE_S3_PATH_STYLE=true
```

The storage and API tests run against it when `DDCORE_TEST_S3_ENDPOINT=localhost:9000`
is set; without it the S3 test is skipped and the API tests use the local store.
