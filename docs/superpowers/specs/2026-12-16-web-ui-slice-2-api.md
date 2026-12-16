# Web UI slice 2: buckets, files, trash API reference (v2)

Source of truth: Go code under `server/internal/`. Paths below are relative to `server/internal/`; `file:line` cites are handler/func locations at time of writing.

## 0. Conventions

- Base `/api/v2`. All endpoints here use `require` = `auth.RequireUser` (`auth/http.go:343`): 401 `{"error":"Sign in required"}` without a valid session cookie (or API key).
- CSRF (`auth/http.go:293-420`): cookie-authenticated non-GET requests need `Origin` (or `Referer`) whose host equals the request `Host` or the configured PUBLIC_URL, else 403 `{"error":"Cross-site request refused"}`. Same-origin browser UI satisfies this automatically.
- Request bodies: `Content-Type: application/json` required (else 415 `{"error":"Content-Type must be application/json"}`); unknown fields rejected (400 `{"error":"Invalid JSON body"}`); max 16 KiB (`buckets/http.go:115`, `files/http.go:67`), 64 KiB for upload sign. Helper `httpx/httpx.go:30`. Note these httpx errors have no `code`.
- Responses: `application/json; charset=utf-8`, `Cache-Control: no-store` (`httpx/httpx.go:11`).
- Error body (`httpx/httpx.go:19-26`):

```ts
type ApiError = { error: string; code?: string };          // code absent on some errors (see tables)
type NameTakenError = ApiError & { code: "name_taken"; existingId: string };
type UploadIncompleteError = ApiError & { code: "upload_incomplete"; missingParts: number[] | null }; // null for a single PUT
```
- Times: Go `time.Time` -> RFC 3339 string with fractional seconds. Nullable times are `string | null`.
- Sizes: every `int64` (`size`, `bytes`, `objects`, counts, `partSize`) is a **JSON number**, never a string. Max object 5 TiB < 2^53, safe in JS.
- IDs: opaque strings.

```ts
type Permission = "READ_ONLY" | "READ_WRITE" | "FULL_ACCESS";      // buckets/store.go:304
type Access = { role: "owner" | "team"; permission: Permission };  // owner always FULL_ACCESS
type Crumb = { id: string; name: string };
type Person = { id: string; name: string };
type Share = { token: string; expiresAt: string | null };
type S3Provider = "CLOUDFLARE"|"MINIO"|"FLYTIGRIS"|"WASABI"|"TEBI"|"IDRIVE"|"BACKBLAZE"|"STORJ"|"HETZNER"|"VULTR"; // buckets/store.go:316; generic = absent/""
```

### Permission matrix

Checked via `buckets.Service.Conn(need)` (`buckets/service.go:216`). Bucket not reachable by user -> 404 `not_found`; reachable but permission too low -> 403 `forbidden`.

| Action | READ_ONLY | READ_WRITE | FULL_ACCESS |
|---|---|---|---|
| list, search, get file/folder, download, zip, usage | yes | yes | yes |
| list trash | only items it trashed itself | same | all items |
| create folder; upload start/sign/status/complete/abort | no | yes | yes |
| rename/move file or folder | no | yes (any member, not only uploader) | yes |
| trash/delete a file | no | only files it uploaded (`uploadedById == me`) | yes |
| trash/delete a folder | no | no | yes |
| restore / purge a trashed file | no | only files it uploaded | yes |
| restore / purge a trashed folder | no | no | yes |
| empty trash | no | no | yes |
| upload with `onConflict:"replace"` over existing file | no | only if it uploaded that file | yes |
| bucket PATCH / DELETE / cors | owner only; team members of any permission get 403 | | |
| bucket verify / create | any signed-in user (no bucket involved) | | |

Rule source: `files/service.go:597` `canDelete`, `files/trash.go:76` `mayDelete`. `remove()` first requires READ_WRITE (`trash.go:102`).

---

## 1. Buckets (`buckets/http.go`, `buckets/service.go`)

```ts
type Bucket = {                        // buckets/service.go:121 View
  id: string;
  name: string;                        // display name: team displayName for non-owners, else = bucket
  bucket: string;                      // real S3 bucket name
  endpoint: string;                    // normalised: "host[:port]" (HTTPS) or "http://host[:port]"
  region: string;                      // "auto" if blank at creation
  provider?: S3Provider;               // OMITTED when generic (omitempty), never null
  accessKeyHint: string;               // owner only: first4 + "…" + last4, or "••••"; "" for team members
  access: Access;
  team: { id: string; name: string } | null;   // set if shared with a team (also visible to owner)
  createdAt: string; updatedAt: string;
};
type BucketDetail = Bucket & { counts: { files: number; folders: number } };  // service.go:197; non-trashed only
```
Keys are never returned.

### Error mapping (`buckets/http.go:222` `fail`)

| Status | Body | Meaning |
|---|---|---|
| 400 | `{error}` (NO code) | ValidationError: bad bucket name / endpoint / region / provider / keys / cors origins |
| 422 | `{error, code}` code in `bad_endpoint, bad_access_key, bad_secret_key, no_such_bucket, access_denied, wrong_region, not_supported, timeout, unreachable, provider_error` (`s3x/s3x.go:120-158`) | Provider rejected or could not be reached. `wrong_region` message suggests the right region |
| 404 | `{error:"Bucket not found"}` (NO code) | unknown id / not reachable |
| 403 | `{error:"Only the bucket owner can do that"}` (NO code) | non-owner PATCH/DELETE/cors |
| 403 | `{error, code:"bucket_limit"}` | owner already at max buckets (default 20) |
| 409 | `{error, code:"duplicate"}` | same bucket + keys already connected |
| 500 | `{error:"Something went wrong"}` | |

### GET /api/v2/buckets  (`http.go:64`, `service.go:169`)
- No query/body. 200 `{ buckets: Bucket[] }` (owned + team-shared, ordered createdAt,id; empty array not null). No counts/usage included.

### POST /api/v2/buckets  (`http.go:75`, `service.go:296`)
```ts
type BucketInput = {                   // service.go:246
  bucket: string;                      // required; ^[A-Za-z0-9][A-Za-z0-9._-]{1,254}$
  endpoint: string;                    // required; "host[:port]" or http(s)://host[:port]; other schemes rejected
  region?: string;                     // lower-cased; ""->"auto"; ^[a-z0-9-]{1,64}$
  provider?: S3Provider | "";          // upper-cased server-side; ""/absent = generic; unknown -> 400
  accessKey: string; secretKey: string;// required, trimmed, <=1024, no whitespace
};
```
- 201 `{ bucket: Bucket }`. Errors 400, 422 (verification failed, nothing saved), 403 `bucket_limit`, 409 `duplicate`.
- Server verifies first (list 1 object, 20 s). Afterwards, best effort, it merges the web UI origin(s) into the bucket CORS rule (`service.go:320`); failure is only logged and the response is still 201, so the UI cannot tell whether CORS was applied.

### POST /api/v2/buckets/verify  (`http.go:88`, `service.go:287`)
- Body `BucketInput`. Saves nothing; does not check limit or duplicates. 200 `{ ok: true }`. Errors 400, 422.
- Verify = `ListObjects(maxKeys=1)` on the bucket, 20 s timeout, no retries (`s3x/s3x.go:477`). Proves endpoint, region, bucket name, keys and list permission. Does NOT prove write permission or CORS.

### GET /api/v2/buckets/{id}  (`http.go:100`, `service.go:202`)
- 200 `{ bucket: BucketDetail }`. 404.

### PATCH /api/v2/buckets/{id}  (`http.go:109`, `service.go:355`)
- Owner only. All fields optional; absent or `null` = keep. Bucket name cannot change.
```ts
type BucketPatch = { endpoint?: string|null; region?: string|null; provider?: S3Provider|""|null; accessKey?: string|null; secretKey?: string|null };
```
- `""` for provider resets to generic. Merged result is validated and re-verified against S3 (422 on failure, nothing saved); `{}` is accepted and just re-verifies.
- 200 `{ bucket: Bucket }`. Errors 400, 403, 404, 422.

### DELETE /api/v2/buckets/{id}  (`http.go:122`, `service.go:408`)
- Owner only. 204. Removes FlexiBuckets' records (files, folders, shares, team share, upload links, trash records). **Objects in S3 are left untouched.** Errors 403, 404.

### POST /api/v2/buckets/{id}/cors  (`http.go:130`, `service.go:433`)
- Owner only. Body optional (empty body ok): `{ origins?: string[] }`. If empty/omitted the server uses PUBLIC_URL, else the request `Origin` header, else 400 `{error:"Give the origins to allow, or set PUBLIC_URL"}`.
- Origins: 1..10, each `http(s)://host[:port]` without path/query (trailing `/` trimmed, host lower-cased, de-duplicated), else 400.
```ts
type CORSResult = { applied: boolean; origins?: string[]; reason?: string };  // service.go:426
```
- STORJ, IDRIVE, BACKBLAZE have no CORS API (`noCORSProviders`, `service.go:424`): HTTP **200** `{applied:false, reason:"This provider does not support setting CORS through the S3 API. Set it in the provider's console."}`.
- Others: PutBucketCors REPLACES the rule with exactly the given origins; 200 `{applied:true, origins:[...cleaned]}`. Provider failure -> 422 with s3x code.
- Errors 400, 403, 404, 422.

### GET /api/v2/buckets/{id}/usage  (`http.go:159`, `service.go:543`)
- READ_ONLY+. 200 (NOT wrapped):
```ts
type BucketUsage = { objects: number; bytes: number; truncated: boolean };  // s3x/s3x.go:494
```
- Live S3 listing, not the DB: up to 100,000 objects or 20 s; `truncated:true` = lower bound. Counts all objects in the bucket including ones FlexiBuckets does not know and trashed items. Can take up to 20 s. Errors 404, 422 (s3x codes, not 502).

---

## 2. Files and folders: shared types (`files/store.go`)

```ts
type FileItem = {                       // store.go:447
  id: string; bucketId: string;
  folderId: string | null;              // null = bucket root
  name: string;
  type: string;                         // MIME type
  size: number;
  key: string;                          // S3 object key; fixed at upload, rename/move never changes it
  uploadedById: string;
  uploadedBy: string;                   // display name or email, "" if unknown
  share: Share | null;
  createdAt: string; updatedAt: string;
};
type FolderItem = {                     // store.go:462
  id: string; bucketId: string;
  parentId: string | null;              // null = root
  name: string;
  size: number;                         // bytes in this folder and everything below (non-trashed)
  items: number;                        // DIRECT children, files + subfolders combined (non-trashed)
  createdById: string;
  share: Share | null;
  createdAt: string; updatedAt: string;
};
type BucketRef = { id: string; name: string; access: Access };   // service.go:306
```

Names (`CleanName`, `service.go:183`): trimmed, non-empty, <=255 bytes, valid UTF-8, not `.`/`..`, no `/`, no control characters. Unique per parent (exact match) for files and for folders separately.

### Error mapping (`files/http.go:304` `fail`)

| Status | code | Extras | Meaning |
|---|---|---|---|
| 400 | `invalid` | | Validation: bad name/cursor/size/type/part range, "Nothing to change.", folder moved into itself/descendant, name+path misuse, empty search q, size > 5 TiB, >5 GiB single |
| 404 | `not_found` | error "Not found" | Unknown id, wrong bucket, trashed item, expired/foreign upload session, or no access to the bucket (existence not confirmed) |
| 403 | `forbidden` | | Reachable but permission too low |
| 409 | `name_taken` | `existingId` | Name collision (create/rename/move folder; rename/move file; upload with onConflict "fail") |
| 409 | `busy` | | Another upload to the same path is in progress / key collision retries exhausted |
| 409 | `upload_incomplete` | `missingParts` | complete before all bytes reached S3 |
| 502 | s3x code (`unreachable, access_denied, no_such_upload, timeout, provider_error, bad_endpoint, ...`) | | Provider failed |
| 500 | none | `{error:"Something went wrong"}` | |
| 413 `too_large`, 410 `expired`, 403 `limit_reached` | | | Upload-link only; not reachable on these endpoints |

---

## 3. Listing, search, folders

### GET /api/v2/buckets/{id}/items  (`files/http.go:81`, `service.go:321`)
- READ_ONLY+. Query:
  - `folderId`: optional; empty/absent = bucket root. (Named `folderId`, NOT `folder`.) Unknown / other-bucket / trashed folder -> 404.
  - `cursor`: optional opaque string from previous `next`; invalid -> 400 `invalid`.
  - `limit`: int, default 500, max 2000; non-numeric or <=0 -> default.
  - No `sort`, `order`, `type` or `q` parameters exist. Order is fixed: name ascending, then id (Postgres `ORDER BY name, id`, so DB collation, not natural sort).
```ts
type Listing = {                        // service.go:296
  bucket: BucketRef;
  folder: FolderItem | null;            // null at root
  path: Crumb[];                        // root -> this folder, inclusive; [] at root (no root crumb)
  folders: FolderItem[];                // ONLY on the first page (no cursor); [] on later pages. All subfolders, unpaginated
  files: FileItem[];                    // one page
  next: string;                         // "" on last page (empty string, not null)
};
```
- Only files are paged; loop with `cursor=next` until `next === ""`. Trashed items never appear.

### GET /api/v2/buckets/{id}/search  (`files/http.go:92`, `service.go:385`)
- READ_ONLY+. Query `q` required, trimmed, 1..255 chars (else 400 `invalid`). Case-insensitive substring: folder `name`; file `name` OR MIME `type`.
- No cursor/limit/folder-scope params. Whole bucket, max 200 folders + 200 files, each ordered name,id. No truncation flag. Results carry no path (use `GET /files/{id}` for `path`).
- 200 `{ bucket: BucketRef; folders: FolderItem[]; files: FileItem[] }`.

### POST /api/v2/buckets/{id}/folders  (`files/http.go:101`)
- READ_WRITE+. Body: exactly one of `name` / `path` (both or neither -> 400 `invalid`).
```ts
type CreateFolderBody =
  | { name: string; parentId?: string | null }    // one folder
  | { path: string; parentId?: string | null };   // "Photos/2026", find-or-create each segment, 1..64 segments, empty segments skipped
```
- `parentId` absent/null = root; unknown/other-bucket/trashed -> 404.
- `name`: 201 `{ folder: FolderItem }`; exists -> 409 `name_taken` (+existingId).
- `path`: idempotent. 201 `{ folder, created: number }` if >=1 created, **200** same shape with `created: 0` if all existed. `folder` = last segment.

### GET /api/v2/folders/{id}  (`files/http.go:247`, `service.go:427`)
- READ_ONLY+. 200 `{ folder: FolderItem & { path: Crumb[]; bucket: BucketRef } }` (embedded fields are flattened into `folder`; `path` root -> this folder inclusive).

### PATCH /api/v2/folders/{id}  (`files/http.go:256`, `service.go:658`)
- READ_WRITE+.
```ts
type FolderPatch = { name?: string; parentId?: string | null };
```
- `parentId`: absent = keep; explicit `null` = **move to bucket root**; string = move under it (`OptionalID`, `service.go:536`: Set flag distinguishes absent from null). `JSON.stringify` drops `undefined` keys, so omit the key to keep and write `null` to move to root. `name: null` is treated as absent.
- `{}` -> 400 `invalid` "Nothing to change.". Moving into itself/descendant -> 400. Target parent unknown/other bucket -> 404. Collision -> 409 `name_taken`.
- 200 `{ folder: FolderItem }` (sizes of old/new ancestors adjusted).

### DELETE /api/v2/folders/{id}  (`files/http.go:269`) : see section 5.

### GET /api/v2/folders/{id}/zip  (`files/http.go:282`, `service.go:480`)
- READ_ONLY+. Streams `200 application/zip` **through the server** (server reads each object from S3 and writes it out). Headers: `Content-Disposition: attachment; filename=...` (`<folderName>.zip`, RFC 2231 for non-ASCII), `Cache-Control: no-store`, no Content-Length, write deadline disabled.
- Entries stored uncompressed (`zip.Store`) under `<folderName>/<relative path>`; unreadable files are skipped and listed in `<folderName>/ERRORS.txt` inside the zip, status stays 200. Trashed items excluded.
- Errors before streaming starts are normal JSON (404/403/502). After that, a failure just truncates the connection (cannot be reported; only server-logged).
- Use a plain navigation/`<a href>` so the browser streams to disk; `fetch().blob()` would buffer it all in memory.

---

## 4. Files

### GET /api/v2/files/{id}  (`files/http.go:198`, `service.go:407`)
- READ_ONLY+. 200 `{ file: FileItem & { path: Crumb[]; bucket: BucketRef } }` (flattened; `path` = folders above the file, `[]` at root).

### PATCH /api/v2/files/{id}  (`files/http.go:207`, `service.go:568`)
- READ_WRITE+ (any member). Body `{ name?: string; folderId?: string | null }`; `folderId: null` = move to root, absent = keep. `{}` -> 400 "Nothing to change.". DB-only change: S3 key never changes; `type` (MIME) is not recomputed on rename.
- 200 `{ file: FileItem }`. Errors 400, 403, 404 (target folder missing/other bucket), 409 `name_taken` (+existingId) or `busy` (an upload session holds that name).

### GET /api/v2/files/{id}/download  (`files/http.go:232`, `service.go:447`)
- READ_ONLY+. Query (only the literal `1` counts):
  - `inline=1`: presigned URL has `response-content-disposition: inline; filename=...` (browser displays images/PDF/video). Otherwise `attachment`.
  - `redirect=1`: respond `302 Found` with `Location: <presigned url>` and `Cache-Control: no-store`, so `<img src>`, `<a href>`, `<video src>` work with the session cookie. Otherwise JSON.
```ts
type Download = { url: string; expiresAt: string; name: string };   // service.go:441
```
- `url` is a presigned S3 GET directly on the provider endpoint, valid 1 hour (default `URLExpiry`). Bytes do not pass through the server. `name` = file name.
- Errors 404, 502. Every call is audit-logged as FILE_DOWNLOAD (including preview use).
- No thumbnail endpoint. `fetch()` of the presigned URL (e.g. text preview) needs the bucket CORS rule to allow GET from the page origin; plain `<img>`/`<video>`/`<iframe>` do not.

### DELETE /api/v2/files/{id} : see section 5.

### 4.1 Upload flow (`files/http.go:144-196`, `service.go:738-1032`)

Bytes go **directly from the browser to S3** with presigned PUT URLs (bucket CORS must allow the page origin and PUT). The server reserves name/key, signs URLs, and on complete verifies the object.

```ts
type Upload = {                          // service.go:755
  id: string;                            // session id, used in /uploads/{id}
  fileId: string;                        // id the File will have after complete (existing id when replacing)
  bucketId: string; folderId: string | null;
  name: string;                          // FINAL name (may be "photo (1).jpg" under onConflict rename)
  key: string;                           // final S3 key
  size: number; type: string;            // MIME as stored (guessed from extension when not given)
  replace: boolean;
  mode: "single" | "multipart";
  partSize?: number;                     // multipart only; server-chosen
  partCount?: number;                    // multipart only
  url?: string;                          // single only: presigned PUT URL
  parts?: { number: number; url: string }[];   // multipart only: presigned PUT URLs (1-based)
  uploaded?: { number: number; etag: string; size: number }[]; // GET /uploads/{id} on multipart only (may be [])
  urlExpiresAt: string;                  // when URLs in THIS response expire (now + 1h)
  expiresAt: string;                     // session lifetime: single 24h, multipart 7d from start
};
```
`omitempty` fields are absent (not null/0) when not applicable.

#### POST /api/v2/buckets/{id}/uploads  (`http.go:144`, `service.go:802`)
- READ_WRITE+.
```ts
type StartUpload = {
  name: string;                          // required
  size: number;                          // required, exact byte length, 0..5 TiB
  type?: string;                         // MIME; "" -> guessed from extension; invalid -> 400
  folderId?: string | null;              // absent/null = root; unknown -> 404
  onConflict?: "rename" | "fail" | "replace";   // default "rename"; other -> 400
};
```
- 201 `{ upload: Upload }`.
  - `size <= 32 MiB` (default `MultipartThreshold`): `mode:"single"`, one `url`; `PUT url` with the whole file. Zero-byte files are single.
  - `size > 32 MiB`: `mode:"multipart"`. **Server picks `partSize`** = max(16 MiB, ceil(size/10000) rounded up to whole MiB) (`s3x.PartSize`); client must slice at exactly `partSize` boundaries (last part smaller). `partCount = ceil(size/partSize)`. `parts` holds URLs for parts 1..min(partCount,100); get others via /sign.
- Conflicts: `rename` -> "name (1).ext", "name (2).ext"... (use the returned `name`); `fail` -> 409 `name_taken`; `replace` -> reuses the existing file id/key with `replace:true` (requires delete permission on that file else 403), content is overwritten when the PUT lands.
- Errors 400 `invalid`, 403, 404 (bad folder), 409 `name_taken`/`busy`, 502.
- The reserved name stays held until complete/abort/expiry (other uploads get renamed or `busy`).

#### POST /api/v2/uploads/{id}/sign  (`http.go:166`, `service.go:918`)
- Only the starting user (others get 404). Body optional (empty ok): `{ parts?: number[] }`.
  - single: `parts` ignored; returns a fresh `url`.
  - multipart: signs the listed part numbers (each 1..partCount, <=500 per call; else 400 `invalid` "Part N is out of range (1–M)."); no `parts` = first 100.
- 200 `{ upload: Upload }` (with `url` or `parts`, new `urlExpiresAt`). 404 if session unknown/expired/foreign.

#### PUT to presigned URLs (browser -> S3, not our API)
- Single: `PUT url`, body = file. Content-Type is not part of the signature; send `Content-Type: upload.type` so the object gets the right type.
- Multipart: `PUT part.url`, body = slice. The response `ETag` is not needed by our API.

#### GET /api/v2/uploads/{id}  (`http.go:157`, `service.go:931`)  resume
- 200 `{ upload: Upload }` WITHOUT fresh URLs; for multipart includes `uploaded[]` read live from S3 ListParts. Resume = GET, missing = 1..partCount minus `uploaded[].number`, POST /sign for those (chunks <=500), PUT them, then complete. Single uploads have no partial state: re-sign and PUT again.
- 404 if expired, completed, aborted or foreign. 502 `no_such_upload` if the provider dropped the multipart upload (start a new one).
- No "list my uploads" endpoint: the client must persist `upload.id` itself (e.g. localStorage) to resume after reload.

#### POST /api/v2/uploads/{id}/complete  (`http.go:181`, `service.go:949`)
- **No body, no ETags.** Server lists parts at S3, requires every part 1..partCount, calls CompleteMultipart, Stats the object, records the file with the **size S3 reports** (may differ from declared `size`).
- 200 `{ file: FileItem }`.
- 409 `upload_incomplete` + `missingParts` (multipart: list of numbers; single: null, object not in bucket yet). Upload what is missing (re-sign if needed) and retry.
- 404 session gone (a repeated complete after success also 404), 502 (`no_such_upload`, provider errors), 403.

#### DELETE /api/v2/uploads/{id}  (`http.go:190`, `service.go:1021`)
- Cancel: aborts the multipart upload at the provider and drops the session. 204. 404 if unknown. A single PUT that already landed stays as an orphan object in the bucket. Abandoned sessions are swept after `expiresAt`.

---

## 5. Delete and trash

Trash is on by default (30-day retention). If the server is configured with trash off, deletes are immediate (`trashed:false`).

```ts
type FailedFile = { id: string; path: string; error: string };        // trash.go:36
type DeleteResult = {                                                 // trash.go:25
  trashed: boolean;       // true = item sits in the trash (until purgeAt); also true when a purge partly failed and leftovers remain
  purgeAt?: string;       // omitted (not null) when trash is off / nothing remains
  deletedFiles: number;   // objects permanently deleted (0 when only trashed)
  deletedFolders: number;
  failed: FailedFile[];   // always an array
};
```

### DELETE /api/v2/files/{id}[?permanent=1]  (`files/http.go:221`, `trash.go:85`)
- `permanent=1` (literal) deletes objects for good; otherwise moves to trash.
- 200 `DeleteResult`. Trashed: `{trashed:true, purgeAt, deletedFiles:0, deletedFolders:0, failed:[]}`.
- Permanent delete whose S3 removal fails is NOT a 207: single-file failure returns the S3 error as **502** with s3x `code` (`oneFileError`, `trash.go:44`); the file stays in the trash.
- Permission: READ_WRITE for own uploads, FULL_ACCESS for any; else 403. 404 unknown/already trashed.

### DELETE /api/v2/folders/{id}[?permanent=1]  (`files/http.go:269`, `trash.go:91`)
- FULL_ACCESS only (READ_WRITE -> 403). Trashes the folder with everything beneath (one trash entry; descendants are not listed separately).
- **200** `DeleteResult`, or **207 Multi-Status** with the same body when `failed.length > 0` (some objects could not be deleted; they remain in trash and the sweep retries). Treat 207 as partial success, not a network error.

### GET /api/v2/buckets/{id}/trash  (`trash_http.go:19`, `trash.go:278`)
- READ_ONLY+. Query `cursor` (opaque; bad -> 400 `invalid` "Bad cursor."), `limit` (default 500, max 2000). Newest trashed first. FULL_ACCESS sees all; others see only what they trashed.
```ts
type TrashItem = {                                    // trash.go:239
  kind: "file" | "folder";
  id: string; name: string;
  size: number;            // bytes (folder: all beneath)
  files: number;           // 1 for a file; file count for a folder
  trashedAt: string;
  trashedBy: Person;       // name falls back to email; "" if user gone
  purgeAt: string | null;  // null if retention is off
  restoreTo: Crumb[];      // folder path it returns to; [] = bucket root (was there, or its folder is gone/trashed)
};
type TrashListing = { bucket: BucketRef; items: TrashItem[]; next: string };  // next "" = last page
```
- Only top-level trashed roots are listed, not children of a trashed folder.

### POST /api/v2/trash/files/{id}/restore, POST /api/v2/trash/folders/{id}/restore  (`trash_http.go:43`, `trash.go:193`)
- No body. Permission: READ_WRITE+ and `mayDelete` (see matrix). Restores to the original folder, or bucket root if that folder is gone/trashed; auto-renames on name collision.
- 200 `{ kind: "file"|"folder"; file?: FileItem; folder?: FolderItem }` (only the matching key present, not wrapped further). 404 if not currently a trashed item of that kind; 403.

### DELETE /api/v2/trash/files/{id}, DELETE /api/v2/trash/folders/{id}  (`trash_http.go:54`, `trash.go:226`)
- Purge one trashed item. Same permission as restore. 200 `DeleteResult` (`trashed:false` on full success); **207** with `DeleteResult` if some files failed; single-file failure -> 502 with s3x code. 404 if not in trash.

### DELETE /api/v2/buckets/{id}/trash  (`trash_http.go:30`, `trash.go:337`)
- Empty trash; FULL_ACCESS only. At most 500 top-level items per call.
- 200, or **207** if any failures:
```ts
type EmptyResult = DeleteResult & { items: number; truncated: boolean };  // flattened; truncated=true -> call again
```
  (`trashed` is false here; `failed` is aggregated across items.)

---

## 6. Surprises, gaps and gotchas

1. `/items` folder param is `folderId` (not `folder`). No `sort`/`order`/filter params and no totals; sort is fixed name,id.
2. `folders` come only on the first page of `/items` and are unpaginated; `next` is `""` not null.
3. Search: no pagination, no folder scope, 200+200 cap, no path in results, no truncated flag.
4. Folder `items` = direct files + subfolders combined. No files-only count, so "124 files" is not available; use "124 items". Folder `size` is recursive. No file thumbnail endpoint (use `/download?inline=1&redirect=1`).
5. Bucket list has no counts/usage; `counts` only on `GET /buckets/{id}`; `/usage` is a slow live S3 listing (<=20 s, capped 100k objects) that includes unknown and trashed objects.
6. `provider` is omitted for generic buckets. No endpoint returns the provider list or which lack CORS (STORJ, IDRIVE, BACKBLAZE); hard-code both in the UI.
7. Bucket errors: 400/403/404 have no `code`; provider failures are 422. Files errors always have `code`; provider failures are 502. Same s3x code vocabulary.
8. `POST /buckets` can succeed while the automatic CORS setup fails silently. Nothing reads the current CORS rule or tests it. `POST /cors` replaces the rule, while the create-time path merges. For no-CORS providers `/cors` returns 200 `applied:false` with `reason`.
9. Complete needs no ETags (so no `ExposeHeaders: ETag` requirement); resume info (`uploaded[].etag`) is only available through `GET /uploads/{id}`.
10. Client must follow server `partSize` exactly; recorded size is what S3 reports, not the declared size. Start response has at most 100 part URLs although `partCount` can reach 10,000.
11. 207 is returned by folder delete, trash purge and empty trash on partial failure; single-file delete/purge failure is a 502. `DELETE /files/{id}` never returns 207.
12. JSON names differ from Go: `uploadedById` (UserID), `createdById`; folders expose creator id only, no name.
13. Trash counts and bucket `counts` exclude trashed items; trashed bytes still occupy the bucket (reflected in `/usage`).
14. No cross-bucket moves (folder from another bucket -> 404). Moving to root requires explicit `null`. Rename/move is allowed for any READ_WRITE member, unlike delete.
15. For team members `name` is the team's display name; use `bucket` for the real S3 name. `accessKeyHint` is "" for non-owners.
16. Upload sessions can only be resumed by the same user; no list endpoint for pending uploads.
