# Web UI Slice 2: Buckets and Files Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** From the browser, a user can connect, edit and remove buckets, then browse, upload (with resume), download, rename, move, delete, restore, search and preview their files.

**Architecture:** Screens in `web/src/features/{buckets,files,uploads,trash}` call typed API modules in `web/src/api/`. File bytes never pass through the Go server: uploads are XHR PUTs to presigned S3 URLs, run by a plain TypeScript upload engine (no React inside it) that React reads through `useSyncExternalStore`. Two small server changes: the bucket-create response reports the CORS result, and the UI CSP allows framing presigned URLs (for PDF preview).

**Tech Stack:** As slice 1: React 19, TypeScript 7, Vite 8, Tailwind v4, Radix primitives, TanStack Router + Query, lucide-react, sonner, Vitest + Testing Library, Playwright. Go 1.26 for Task 1.

**Spec:** `docs/superpowers/specs/2026-12-16-web-ui-design.md` (slice 2 in "Screens, by slice"). **API reference (exact JSON, codes, permissions):** `docs/superpowers/specs/2026-12-16-web-ui-slice-2-api.md`. Every type in this plan comes from that file; when they disagree, the API reference (and the Go code it cites) wins.

## Global Constraints

- File bytes never go through the Go server. Uploads: browser → presigned PUT. Downloads and previews: `/api/v2/files/{id}/download?redirect=1` (302 to S3). Only folder zip streams through the server (`/api/v2/folders/{id}/zip`), opened by plain navigation, never `fetch().blob()`.
- No new runtime dependencies beyond Radix primitives (`@radix-ui/react-*`). No upload library (no Uppy), no state library.
- Same design language as slice 1 (`docs/superpowers/specs/design-final.html`): Paper/Studio tokens only (no raw colours), Fraunces page titles and section headings, Nunito Sans text, JetBrains Mono for sizes and speeds, radii 10px controls / 12px inputs / 16px cards. Folder cards use tints `t1`–`t4` in rotation.
- Sizes: `formatBytes` always shows one decimal above bytes: `38.2 GB`, `4.0 MB`, `812.0 MB`, `512 B` (user decision 2026-12-16).
- Storage bar (sidebar bottom): `"<total> · <files> files"` then `"in <bucket name>"`; fill = that bucket's bytes ÷ total bytes; "that bucket" is the bucket in the current route, else the first bucket (user decision 2026-12-16).
- Folder cards show `"<n> item"` / `"<n> items"` (the API counts direct files + subfolders; there is no files-only count).
- Every unsafe API call goes through `api()` (JSON content type, same-origin cookie). Presigned S3 requests go through `putWithProgress` (Task 5) and never send cookies.
- Permissions follow the API reference's matrix (`access.permission`, `uploadedById`). Actions the user can't do are hidden, not shown disabled-with-error.
- Copy is plain and specific. Fixed strings: CORS failure `"This bucket doesn't allow uploads from this address."` with button `"Allow uploads"`; remove-bucket confirmation `"Files stay in your bucket. FlexiBuckets only forgets this connection."`; empty folder `"This folder is empty"` / `"Drop files here or use Upload."`; empty trash `"Trash is empty"`.
- Providers without a CORS API: `BACKBLAZE`, `IDRIVE`, `STORJ` (hard-coded; the server has no endpoint listing them).
- Tests: `bunx vitest run` all green and `bun run build` clean after every task. Go: `go test ./internal/buckets/ ./web/` with no database.
- Commits end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Never commit `public/fumadocs-ui.css`. Never push.

## Review Focus

1. **A browser reload mid-upload.** The user expects the upload to show as paused and resume when they pick the same file again, not start over or vanish. Test in Task 5: a persisted session plus a re-added file with the same name, size and lastModified resumes through `GET /uploads/{id}` and only PUTs the missing parts.
2. **A folder with more than one page of files (over 2000).** The user expects to see all files and sort across all of them. Test in Task 4: a three-page listing is fetched fully and sorted by size across pages.
3. **An upload blocked by bucket CORS.** The user expects the CORS message and an owner-only "Allow uploads" button, not a generic "Network error". Test in Task 6: an XHR network error (status 0) on PUT maps to `code: "cors"`, and the card shows the fixed copy and button for owners only.
4. **A partial delete failure (HTTP 207).** The user expects to hear that most items were deleted and which ones weren't, not a failure toast or silence. Test in Task 7: a 207 body with one `failed` entry produces a warning toast naming the path.
5. **Dropping a folder tree.** The user expects the same folder structure in the bucket. Test in Task 6: dropped entries `a/b/c.txt` and `a/d.txt` create folder path `a/b` once (`POST /folders {path}`) and upload into the right folder ids.

---

## File structure

```
server/internal/buckets/{service.go,http.go,http_test.go}   Task 1: create returns cors result
server/web/{embed.go,embed_test.go}                          Task 1: CSP frame-src
web/src/lib/format.ts                                        Task 2: one-decimal sizes, relative dates
web/src/api/{buckets,files,uploads,trash}.ts                 Task 2: typed calls
web/src/api/client.ts                                        Task 2: query keys, ApiError extras
web/src/components/ui/{dialog,select,checkbox,tooltip}.tsx   Task 3: kit additions
web/src/features/buckets/*                                   Task 3: connect/edit/remove, providers
web/src/features/shell/{sidebar,storage-bar,topbar}.tsx      Task 3/4/6/9 edits
web/src/features/files/*                                     Task 4, 7, 9: browser, actions, search, preview
web/src/features/uploads/{engine,xhr,persist,store}.ts       Task 5: upload engine
web/src/features/uploads/{upload-card,drop-zone,pickers}.tsx Task 6: upload UI
web/src/features/trash/*                                     Task 8
web/src/routes.tsx                                           routes added per task
web/e2e/files.spec.ts                                        Task 10
```

---

### Task 1: Server: report the CORS result on connect, and allow framing previews

**Files:**
- Modify: `server/internal/buckets/service.go` (`Create`, around `:296-330`), `server/internal/buckets/http.go:75-86`
- Modify: `server/web/embed.go:18-20` (`cspValue`)
- Test: `server/internal/buckets/http_test.go` (or the package's existing handler test file), `server/web/embed_test.go`

**Interfaces:**
- Produces: `POST /api/v2/buckets` → 201 `{ bucket: Bucket, cors: CORSResult }` where `CORSResult = { applied: boolean; origins?: string[]; reason?: string }`. Rules: provider in `noCORSProviders` → `{applied:false, reason:<existing no-CORS message>}` (no S3 call); no origins configured → `{applied:false, reason:"No address to allow yet. Set the instance domain or PUBLIC_URL."}`; merge failed → `{applied:false, reason:<s3x error message>}`; success → `{applied:true, origins}`. The bucket is created in every case (no behaviour change besides the response).
- Produces: UI CSP gains `frame-src 'self' https: http:` (everything else unchanged).

- [ ] **Step 1: Failing tests.** `TestCreateReportsCORS` with the package's fake S3: (a) generic provider, merge succeeds → `cors.applied == true`, `cors.origins == ["https://files.example.com"]`; (b) provider `BACKBLAZE` → `applied == false`, reason equals the no-CORS message, and no CORS call was made on the fake; (c) fake merge returns an error → status still 201, `applied == false`, non-empty reason. In `embed_test.go`, extend the CSP test: header contains `frame-src 'self' https: http:` and still contains `frame-ancestors 'none'`.
- [ ] **Step 2:** Run `cd server && go test ./internal/buckets/ ./web/` → FAIL.
- [ ] **Step 3:** `Create` returns `(View, CORSResult, error)`; reuse `mergeCORS` and `noCORSProviders`; keep the existing warning log on failure. Handler writes both keys. Update `cspValue`.
- [ ] **Step 4:** Run the same command → PASS; also `go vet ./...`.
- [ ] **Step 5:** Commit `feat(server): report the CORS result when a bucket is connected; allow framing previews`.

---

### Task 2: API modules, query keys and formatting

**Files:**
- Modify: `web/src/lib/format.ts`, `web/src/lib/format.test.ts`, `web/src/api/client.ts`, `web/src/api/buckets.ts`
- Create: `web/src/api/files.ts`, `web/src/api/uploads.ts`, `web/src/api/trash.ts`, `web/src/api/files.test.ts`

**Interfaces:**
- Produces in `format.ts`: `formatBytes(n: number): string` (one decimal above bytes); `formatRelative(iso: string, now?: Date): string` → `"just now"` (<1 min), `"5 min ago"`, `"3 h ago"`, `"2 days ago"` (<7 days), else `"Mar 4"` (same year) / `"Mar 4, 2025"`; `formatDuration(seconds: number): string` → `"0:41"`, `"12:05"`, `"1:02:03"`.
- Produces in `client.ts`: `ApiError` gains `extra: Record<string, unknown>` (the whole parsed error body, e.g. `existingId`, `missingParts`). `queryKeys` adds `bucket(id)`, `items(bucketId, folderId|null)`, `search(bucketId, q)`, `trash(bucketId)`. Also `apiStatus<T>(path, init): Promise<{status: number; data: T}>` for endpoints where 207 matters.
- Produces in `buckets.ts`: types `Permission`, `S3Provider`, `Bucket` (per API ref §1), `BucketDetail`, `BucketInput`, `BucketPatch`, `CORSResult`; `NO_CORS_PROVIDERS: readonly S3Provider[]`; functions `listBuckets()`, `getBucket(id)`, `verifyBucket(input)`, `createBucket(input): Promise<{bucket: Bucket; cors: CORSResult}>`, `updateBucket(id, patch)`, `deleteBucket(id)`, `applyCors(id): Promise<CORSResult>` (POST with no body), `canWrite(p: Permission)`, `canDeleteFile(access, file, meId)`, `canDeleteFolder(access)` implementing the API reference's permission matrix.
- Produces in `files.ts`: types `FileItem`, `FolderItem`, `Crumb`, `BucketRef`, `Listing`, `DeleteResult`, `FailedFile`; `listItems(bucketId, {folderId, cursor, limit})`, `listAllItems(bucketId, folderId, signal?)` (loops `next` until `""`, `limit=2000`, merges `files`, keeps first page's `folders`/`path`/`folder`/`bucket`), `searchBucket(bucketId, q)`, `createFolder(bucketId, {name, parentId})`, `createFolderPath(bucketId, path, parentId): Promise<FolderItem>`, `getFile(id)`, `renameFile(id, name)`, `moveFile(id, folderId|null)`, `renameFolder(id, name)`, `moveFolder(id, parentId|null)`, `deleteFile(id, {permanent?})`, `deleteFolder(id, {permanent?})` (both resolve `{status, result: DeleteResult}`), `downloadUrl(fileId, {inline?: boolean})` → `/api/v2/files/{id}/download?redirect=1[&inline=1]`, `zipUrl(folderId)`.
- Produces in `uploads.ts`: type `Upload` (API ref §4.1); `startUpload(bucketId, {name, size, type, folderId, onConflict})`, `signParts(uploadId, parts?: number[])`, `getUpload(uploadId)`, `completeUpload(uploadId): Promise<FileItem>`, `abortUpload(uploadId)`.
- Produces in `trash.ts`: `TrashItem`, `TrashListing`, `EmptyResult`; `listAllTrash(bucketId)`, `restoreItem(kind, id)`, `purgeItem(kind, id)`, `emptyTrash(bucketId)`.

- [ ] **Step 1: Failing tests.** `format.test.ts`: `formatBytes(38.2*1024**3) === "38.2 GB"`, `formatBytes(4*1024**2) === "4.0 MB"`, `formatBytes(512) === "512 B"`, `formatBytes(1023.96*1024) === "1.0 MB"`; `formatRelative` for each bucket above with a fixed `now`; `formatDuration(41) === "0:41"`, `formatDuration(3723) === "1:02:03"`. `files.test.ts` (fetch mocked as slice 1's tests do): `listAllItems` follows `next` across 3 pages and returns 3 pages of files with page-1 folders; `moveFile(id, null)` sends body exactly `{"folderId":null}`; `renameFile(id,"a")` sends `{"name":"a"}` with no `folderId` key; `deleteFolder` on a 207 resolves `{status: 207, result}` instead of throwing; a 409 `name_taken` rejects with `ApiError` whose `extra.existingId` is set; `canDeleteFile` follows the matrix (READ_ONLY false; READ_WRITE only own; FULL_ACCESS any).
- [ ] **Step 2:** `bunx vitest run src/lib src/api` → FAIL.
- [ ] **Step 3:** Implement. Update the existing slice-1 tests that asserted the old size format (`"38 GB"` → `"38.0 GB"` etc.).
- [ ] **Step 4:** `bunx vitest run` → all PASS; `bun run build` clean.
- [ ] **Step 5:** Commit `feat(web): API modules for buckets, files, uploads and trash; one-decimal sizes`.

---

### Task 3: Buckets: connect, edit, remove; sidebar and storage bar

**Files:**
- Create: `web/src/components/ui/{dialog,select,checkbox,tooltip}.tsx` (Radix: add `@radix-ui/react-select`, `@radix-ui/react-checkbox`, `@radix-ui/react-tooltip`; Dialog package is already installed), `web/src/features/buckets/{providers.ts,bucket-form.tsx,connect-dialog.tsx,edit-dialog.tsx,remove-dialog.tsx,cors-help.tsx,buckets.test.tsx}`
- Modify: `web/src/features/shell/sidebar.tsx`, `web/src/features/shell/storage-bar.tsx`, `web/src/features/home/home.tsx`, `web/src/routes.tsx`

**Interfaces:**
- Consumes: Task 2 bucket functions and types.
- Produces: `PROVIDERS: {value: S3Provider | ""; label: string; endpointHint: string; regionHint: string}[]` (generic first, labelled "Other S3-compatible"); `<ConnectBucketDialog open onOpenChange />`; `<EditBucketDialog bucket open onOpenChange />`; `<RemoveBucketDialog bucket open onOpenChange />`; `<CorsHelp provider />` (manual steps for no-CORS providers: the instance origin to allow, methods `GET, PUT, HEAD`, header `*`, and a link-free sentence naming where in the provider console); `useCurrentBucketId(): string | undefined` (reads `bucketId` from the matched route). Route `/b/$bucketId` exists from this task, with a placeholder page that Task 4 replaces.
- Behaviour: Connect form fields provider, bucket, endpoint, region (optional), access key, secret key. "Check connection" runs verify and shows ✓ or the API error message (422 messages are user-facing). "Connect" creates; on success toast `"Connected <bucket>"`, invalidate `buckets` and `stats`, then navigate to `/b/{id}`. Then, if `cors.applied` is false, show `<CorsHelp>` (no-CORS providers) or the reason plus an "Allow uploads" button (`applyCors`) in the dialog before closing. Edit (owner only): same form without the bucket name; blank key fields mean keep (send only changed fields). Remove (owner only): fixed confirmation copy, then `deleteBucket`, invalidate, navigate to `/`. Team members see neither Edit nor Remove. Sidebar: each bucket links to `/b/{id}` (active state), has a "⋯" menu (Edit, Remove) for owners, plus a "Connect bucket" item at the end of the section. Home `/`: with buckets, redirect to `/b/{firstId}` in the route loader; without, keep the slice-1 card plus a "Connect a bucket" button that opens the dialog. Storage bar per Global Constraints, hidden when there are no buckets.

- [ ] **Step 1: Failing tests** (`buckets.test.tsx`, router + mocked fetch as in slice 1's `routes.test.tsx`): connect happy path posts the exact `BucketInput` and lands on `/b/b1`; a 422 `{error:"The access key was rejected", code:"bad_access_key"}` shows that message and stays open; create returning `cors:{applied:false, reason}` for provider `BACKBLAZE` shows the manual steps containing the page origin; for a generic provider with `applied:false` it shows the reason and "Allow uploads", which POSTs `/buckets/b1/cors`; Edit with only region changed PATCHes `{"region":"eu-west-1"}`; Remove shows the fixed copy and DELETEs; a team bucket (`access.role:"team"`) has no ⋯ menu; `/` with two buckets lands on `/b/<first>`; storage bar with perBucket `[{id:"b1",bytes:30},{id:"b2",bytes:10}]` on `/b/b2` shows `"in <b2 name>"` and width `25%`.
- [ ] **Step 2:** `bunx vitest run src/features/buckets` → FAIL.
- [ ] **Step 3:** Implement. Dialogs: Radix Dialog styled as a 16px-radius card; on screens under 640px it is a bottom sheet.
- [ ] **Step 4:** `bunx vitest run` → PASS; `bun run build` clean.
- [ ] **Step 5:** Commit `feat(web): connect, edit and remove buckets, with CORS help and a per-bucket storage bar`.

---

### Task 4: File browser

**Files:**
- Create: `web/src/features/files/{browser.tsx,use-listing.ts,sort.ts,sort.test.ts,folder-cards.tsx,file-table.tsx,file-grid.tsx,breadcrumbs.tsx,file-icon.tsx,selection.ts,new-folder-dialog.tsx,browser.test.tsx}`
- Modify: `web/src/routes.tsx` (`/b/$bucketId` with search params), `web/src/features/shell/topbar.tsx` (New folder enabled in a bucket the user can write to)

**Interfaces:**
- Consumes: `listAllItems`, `createFolder`, types, `formatBytes`, `formatRelative`.
- Produces: route search schema `{ folder?: string; sort?: "name" | "size" | "modified"; dir?: "asc" | "desc"; file?: string }` (defaults name/asc; invalid values fall back to defaults). `sortItems<T extends {name; size; updatedAt}>(items: T[], sort, dir): T[]` (name: `localeCompare(…, {numeric: true, sensitivity: "base"})`; ties by name then id; folders and files sorted separately, folders always first). `useListing(bucketId, folderId)` → TanStack Query over `listAllItems` with key `queryKeys.items(bucketId, folderId)`. `useSelection()` → `{selected: Set<string>, toggle(id), range(id, orderedIds), clear(), all(ids)}`, with ids prefixed `f:`/`d:` for file/folder. View mode (`"list" | "grid"`) in `localStorage["fb-view"]`, default list. `fileKind(type, name): "image" | "video" | "audio" | "pdf" | "text" | "archive" | "other"` in `file-icon.tsx` (tint: image t1, pdf/text t2, video/audio t3, archive t4).
- Layout per mockup: title = folder name (bucket name at root) in Fraunces 30px; breadcrumbs `bucket › a › b` (each a link); folder cards grid; "Files" heading with list/grid toggle and a sort menu; list = rounded card with a table (checkbox, icon + name, size, modified, "Shared" pill when `share`); grid = tiles with large type icons (image tiles show `<img loading="lazy" src={downloadUrl(id,{inline:true})}>` only for images under 20 MB). Clicking a folder navigates with `folder`; clicking a file opens the preview (Task 9 wires the panel; until then it sets `file` in the search). Checkbox click toggles; shift-click selects a range. A header checkbox selects all. Empty folder shows the fixed copy. A 404 folder shows "This folder doesn't exist anymore" with a link to the bucket root.

- [ ] **Step 1: Failing tests.** `sort.test.ts`: `"file10"` after `"file2"` by name; size desc across 3 pages' worth of items; equal names fall back to id. `browser.test.tsx`: a 3-page mocked listing renders all files and, with `?sort=size&dir=desc`, the largest is the first row; a folder card shows `"1 item"` / `"124 items"`; breadcrumbs from `path` link to `?folder=<id>`; shift-click selects the range; New folder posts `{name, parentId}` and the new card appears; READ_ONLY hides New folder; an empty folder shows `"This folder is empty"`.
- [ ] **Step 2:** `bunx vitest run src/features/files` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `bunx vitest run` → PASS; `bun run build` clean.
- [ ] **Step 5:** Commit `feat(web): file browser with folders, sorting, list and grid views and selection`.

---

### Task 5: Upload engine (no UI)

**Files:**
- Create: `web/src/features/uploads/{xhr.ts,persist.ts,engine.ts,engine.test.ts,store.ts}`

**Interfaces:**
- Consumes: Task 2 `uploads.ts` functions (injected, so tests pass fakes).
- Produces:
  - `xhr.ts`: `putWithProgress(url: string, body: Blob, opts: {contentType?: string; signal?: AbortSignal; onProgress?: (loaded: number) => void}): Promise<void>`. Rejects with `UploadHttpError {status, code: "cors" | "expired" | "http"}`: status 0 → `"cors"`; 403 with an S3 `AccessDenied`/`Request has expired` body → `"expired"`; others → `"http"`. Never sends credentials.
  - `persist.ts`: `type SavedUpload = {uploadId; bucketId; folderId: string | null; name; size; lastModified; startedAt}`, `saveUpload(s)`, `removeSaved(uploadId)`, `listSaved(): SavedUpload[]`. Key `localStorage["fb-uploads"]`, multipart only, entries older than 7 days are dropped on read.
  - `engine.ts`: `class UploadEngine` with `constructor(deps: {api: UploadApi; put: typeof putWithProgress; now?: () => number; persist?: Persist})`, `add(files: {file: File; bucketId: string; folderId: string | null}[]): string[]` (job ids), `pause(jobId)`, `resume(jobId)`, `cancel(jobId)`, `retry(jobId)`, `reattach(file: File): boolean` (matches a saved upload by name + size + lastModified and resumes it), `subscribe(fn): () => void`, `getSnapshot(): UploadJob[]`. `UploadJob = {id; name; size; bucketId; folderId; status: "queued" | "uploading" | "paused" | "done" | "error" | "waiting-file"; loaded; speed /*bytes/s, 5 s moving window*/; eta /*seconds or null*/; error?: {code: string; message: string}; fileId?: string; uploadId?: string}`.
  - Rules: at most 2 files uploading at once; multipart parts 4 at a time per file, sliced at exactly `upload.partSize`; part URLs fetched in batches of 100 via `signParts` as needed, and re-signed once on `"expired"`; a part that fails with `"http"` retries up to 3 times with 1 s, 2 s, 4 s backoff; `"cors"` stops the job at once with error code `cors`; after all parts, `completeUpload`; a 409 `upload_incomplete` re-uploads `missingParts` once, then errors; pause aborts in-flight PUTs (keeps finished parts), and resume calls `getUpload` and uploads only the missing parts; cancel calls `abortUpload` and removes the persisted entry; on start, saved uploads with no File become jobs with status `"waiting-file"`. Single uploads (≤32 MiB) are one PUT with `Content-Type: upload.type`; resuming one re-signs and PUTs again.
  - `store.ts`: one shared `uploadEngine` instance and `useUploads(): UploadJob[]` (via `useSyncExternalStore`). On `"done"`, invalidate `queryKeys.items(bucketId, folderId)` and `stats`.

- [ ] **Step 1: Failing tests** (`engine.test.ts`, fake api + fake put, deterministic): single upload → `startUpload` with `onConflict: "rename"`, one PUT, `complete`, status `done`; a 100 MiB file with `partSize` 16 MiB → 7 PUTs with sizes 16 MiB×6 + 4 MiB, never more than 4 at once; a third file waits while 2 upload; part 3 fails twice with `"http"`, then passes → done, 3 attempts; a PUT with `"cors"` → status `error`, `error.code === "cors"`, no retries; `"expired"` → one `signParts([n])`, then success; pause during part 4 → status `paused`; resume calls `getUpload`, and with `uploaded` = parts 1–4 only parts 5–7 are PUT; Review Focus 1: a saved upload plus `reattach(file)` with matching name, size and lastModified → `getUpload`, then only missing parts, while a mismatched lastModified returns false; complete returning 409 `upload_incomplete` `missingParts:[2]` re-PUTs part 2 once, then completes; cancel → `abortUpload` and the saved entry is removed; speed and eta are computed from the fake clock.
- [ ] **Step 2:** `bunx vitest run src/features/uploads` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `bunx vitest run` → PASS; `bun run build` clean.
- [ ] **Step 5:** Commit `feat(web): resumable upload engine on presigned multipart URLs`.

---

### Task 6: Upload UI: pickers, drag and drop, folders, progress card

**Files:**
- Create: `web/src/features/uploads/{pickers.tsx,drop-zone.tsx,entries.ts,entries.test.ts,upload-card.tsx,upload-card.test.tsx}`
- Modify: `web/src/features/shell/topbar.tsx` (Upload button opens a menu: "Files" / "Folder"), `web/src/features/shell/app-shell.tsx` (mount the card bottom-right), `web/src/features/files/browser.tsx` (wrap in drop zone)

**Interfaces:**
- Consumes: `uploadEngine`, `useUploads`, `createFolderPath`, `applyCors`, `canWrite`, the current bucket and folder from the route.
- Produces: `collectEntries(items: DataTransferItemList | File[]): Promise<{file: File; relPath: string}[]>` (walks `webkitGetAsEntry` directories, reading every batch of `readEntries`; `relPath` like `"a/b/c.txt"`; a plain file input with `webkitdirectory` gives `webkitRelativePath`). `planFolders(entries): string[]` (unique parent paths, shortest first). `uploadEntries(bucketId, folderId, entries)`: for each unique dir path, one `createFolderPath(bucketId, dir, folderId)`, cached by path; then `uploadEngine.add` with the resolved folder id.
- UI: drop zone over the browser with an accent dashed outline and "Drop to upload to <folder>" while dragging (only when the user can write). The upload card is fixed bottom-right (full width on mobile) with a header `"Uploading 3 files"` / `"Uploads done"`, collapsible. Rows: name, thin bar, `"64% · 18.0 MB/s · 0:41 left"` in mono, and pause/resume/cancel/retry icon buttons. `"waiting-file"` rows say `"Choose this file again to finish uploading"` with a "Choose file" button that calls `reattach`. Error code `cors` → the fixed CORS copy, plus an "Allow uploads" button for bucket owners (`applyCors`, then `retry`); others see `"Ask the bucket owner to allow uploads from this address."`. A clear-finished button. The card disappears when empty.

- [ ] **Step 1: Failing tests.** `entries.test.ts` (fake FileSystemEntry tree), Review Focus 5: `a/b/c.txt` and `a/d.txt` → `planFolders` gives `["a", "a/b"]`, `createFolderPath` is called once per path, and the files go to the right folder ids; a directory needing two `readEntries` batches returns all files. `upload-card.test.tsx` (engine snapshot injected), Review Focus 3: a cors error for an owned bucket shows the fixed copy and "Allow uploads", which POSTs `/buckets/b1/cors` and then retries; for a team bucket it shows the ask-the-owner copy and no button; progress text renders `"64% · 18.0 MB/s · 0:41 left"`; a waiting-file row shows its prompt.
- [ ] **Step 2:** `bunx vitest run src/features/uploads` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `bunx vitest run` → PASS; `bun run build` clean.
- [ ] **Step 5:** Commit `feat(web): drag-and-drop and folder uploads with a progress card and CORS fix`.

---

### Task 7: File actions: download, rename, move, delete

**Files:**
- Create: `web/src/features/files/{actions.tsx,item-menu.tsx,rename-dialog.tsx,move-dialog.tsx,folder-picker.tsx,delete.ts,actions.test.tsx}`
- Modify: `web/src/features/files/{file-table.tsx,file-grid.tsx,folder-cards.tsx,browser.tsx}`

**Interfaces:**
- Consumes: Task 2 file functions, `useSelection`, the permission helpers.
- Produces: `<ItemMenu item />` ("⋯" per row/card, and on right-click): Download (file → `downloadUrl`; folder → "Download as zip" → `zipUrl`, via a temporary `<a download>` click), Rename, Move to…, Move to trash, each shown per permission. A selection bar appears when anything is selected: `"3 selected"`, Move to…, Move to trash, Download (only when exactly one item is selected), Clear. `<FolderPicker bucketId initialFolderId onPick />` browses folders with `listItems` (folders only, lazy), shows breadcrumbs, has "New folder here", and disables the moved folders and their descendants as targets. `trashItems(items): Promise<void>` runs deletes in sequence, then shows one toast `"Moved 3 items to trash"` with an Undo action (restores each via `restoreItem`); for 207 or 502 results it shows a warning toast `"<n> items couldn't be deleted: <path>"` (first path, then `"and <k> more"`). Rename: dialog with the name preselected up to the extension; a 409 `name_taken` shows `"There's already a <file|folder> named <name> here."` inline. Move: on 409 the same message in a toast. After a mutation, invalidate the listings of the source and target folders and `stats`.

- [ ] **Step 1: Failing tests** (`actions.test.tsx`): Rename PATCHes `{name}` and the row updates; a rename 409 shows the inline message; Move to root sends `{"folderId":null}` for files and `{"parentId":null}` for folders; the picker disables the moved folder and its children; trash 2 files → 2 DELETEs, one toast, and Undo calls restore twice; Review Focus 4: a folder delete returning 207 with `failed:[{path:"a/b.jpg"}]` shows the warning toast with `"a/b.jpg"`; READ_WRITE sees "Move to trash" only on its own files and never on folders; Download on a file creates an anchor with `href` `/api/v2/files/f1/download?redirect=1`, and on a folder `/api/v2/folders/d1/zip`.
- [ ] **Step 2:** `bunx vitest run src/features/files` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `bunx vitest run` → PASS; `bun run build` clean.
- [ ] **Step 5:** Commit `feat(web): download, zip, rename, move and delete for files and folders`.

---

### Task 8: Trash

**Files:**
- Create: `web/src/features/trash/{trash-page.tsx,trash.test.tsx}`
- Modify: `web/src/routes.tsx` (`/b/$bucketId/trash`, and `/trash` redirecting to the current or first bucket's trash, or to `/` without buckets), `web/src/features/shell/sidebar.tsx` (Trash link)

**Interfaces:**
- Consumes: `trash.ts`, `restoreItem`, `purgeItem`, `emptyTrash`, `canDeleteFolder`.
- Produces: page title `"Trash"`, subtitle `"<bucket> · items are deleted for good after 30 days"` (the days come from the first item's `purgeAt` − `trashedAt`; with `purgeAt` null the subtitle is just the bucket). Table: icon + name, `"from <restoreTo path or bucket root>"`, size, `"Deleted 2 days ago by Ada"`, and actions Restore / Delete forever (per permission). An "Empty trash" button (FULL_ACCESS only) behind a confirm stating the count and that it can't be undone; it loops while `truncated`. 207 results use Task 7's warning toast. Empty state is the fixed copy.

- [ ] **Step 1: Failing tests:** list renders items with `"from Trips › Goa"` and `"from photos-r2"` for `[]`; Restore POSTs `/trash/files/f1/restore`, then the row disappears and the toast says `"Restored <name>"`; Delete forever confirms, then DELETEs `/trash/folders/d1`; Empty trash calls DELETE twice when the first response has `truncated:true`; READ_ONLY sees no actions; the empty state shows `"Trash is empty"`.
- [ ] **Step 2:** `bunx vitest run src/features/trash` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `bunx vitest run` → PASS; `bun run build` clean.
- [ ] **Step 5:** Commit `feat(web): trash view with restore, delete forever and empty`.

---

### Task 9: Search and preview

**Files:**
- Create: `web/src/features/files/{search-page.tsx,preview-panel.tsx,text-preview.tsx,search.test.tsx,preview.test.tsx}`
- Modify: `web/src/features/shell/topbar.tsx` (search field submits to the current bucket), `web/src/routes.tsx` (`/b/$bucketId/search?q=`), `web/src/features/files/browser.tsx` (preview opens from `?file=`)

**Interfaces:**
- Consumes: `searchBucket`, `getFile`, `downloadUrl`, `fileKind`, Task 7's `ItemMenu`.
- Produces: the top-bar search field is enabled inside a bucket, with the placeholder `"Search <bucket>"` and outside a bucket `"Open a bucket to search"` (disabled); Enter navigates to `/b/{id}/search?q=`. The search page has title `"Results for “<q>”"`, folder cards and a file table (reusing Task 4/7 components); clicking a file navigates to `/b/{id}?folder=<file.folderId ?? "">&file=<id>`; when the API returned exactly 200 files or 200 folders, a note `"Showing the first 200. Try a longer search."`; no results → `"Nothing matches “<q>”"`. Preview panel (right side, 420px; full-screen sheet under 768px), driven by `?file=`: header with name, size, "Download" and close (Esc). Image → `<img src={downloadUrl(id,{inline:true})}>`; video/audio → `<video controls>`/`<audio controls>` with the same src; pdf → `<iframe src>` (the CSP from Task 1 allows it); text (≤1 MiB, by `fileKind`) → `fetch` the JSON `/download?inline=1` URL, then fetch the presigned URL as text into a `<pre>` (a failure shows `"Can't show a preview of this file."` plus Download); other kinds → the big type icon, `"No preview for this file type"` and Download. Arrow keys move to the previous/next file in the current sorted list.

- [ ] **Step 1: Failing tests:** Enter in the search field navigates to `/b/b1/search?q=goa`; results render, and a file click lands on `?folder=d1&file=f1`; 200 files show the note; `?file=f1` for `image/jpeg` renders an `img` whose `src` ends `download?redirect=1&inline=1`; for `application/pdf` an `iframe`; for `text/plain` of 10 bytes the fetched text is shown; for `application/zip` the no-preview message; Esc removes `file` from the URL; ArrowRight opens the next file in sort order.
- [ ] **Step 2:** `bunx vitest run src/features/files` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `bunx vitest run` → PASS; `bun run build` clean.
- [ ] **Step 5:** Commit `feat(web): bucket search and file previews`.

---

### Task 10: End-to-end against the binary, Postgres and SeaweedFS; visual check

**Files:**
- Create: `web/e2e/files.spec.ts`
- Modify: `web/README.md` (how to start SeaweedFS for e2e), `web/e2e/foundation.spec.ts` only if a shared helper is extracted

**Interfaces:**
- Consumes: everything above.
- Environment (controller starts it; the implementer may restart it): Postgres `fb-v2-test-pg` on `localhost:55432` (`docker run --rm -d --name fb-v2-test-pg -p 55432:5432 -e POSTGRES_PASSWORD=test postgres:16-alpine`); SeaweedFS `fb-v2-test-s3` on `localhost:58333` (`MSYS_NO_PATHCONV=1 docker run --rm -d --name fb-v2-test-s3 -p 58333:8333 -v <scratchpad>/seaweed/s3.json:/etc/s3.json chrislusf/seaweedfs server -s3 -s3.config=/etc/s3.json`, keys `testadmin`/`testsecret`), with a bucket `e2e` created through the S3 API before the run; the binary on `:58080` with `PUBLIC_URL=http://localhost:58080`, built after `bun run build`.

- [ ] **Step 1:** Write `files.spec.ts` (runs after foundation.spec, against the same instance; signs in as the admin that spec created): connect bucket (provider "Other S3-compatible", endpoint `http://localhost:58333`, bucket `e2e`, region `us-east-1`, the keys) → lands on `/b/<id>` and the storage bar says `"in e2e"`; New folder `Trips` → open it; upload `hello.txt` (12 bytes) by file input and a 40 MiB generated file (multipart) → both rows appear with sizes `"12 B"` and `"40.0 MB"` (40 × 1024² bytes); reload the page → files still listed; rename `hello.txt` → `hi.txt`; move `hi.txt` to the root; preview `hi.txt` shows its text; move `hi.txt` to trash → Undo → back; trash it again → the trash page lists it → Restore; search `"hi"` finds it; Download link `href` points at `/api/v2/files/…/download?redirect=1`, and a request to it answers 302 to `localhost:58333`; no console errors or CSP violations (same filter as foundation.spec).
- [ ] **Step 2:** Run `bunx playwright test` → PASS (all specs). If SeaweedFS rejects browser PUTs with a CORS error, the test should already show the CORS card; record it as a finding and set the bucket CORS through the UI's "Allow uploads" button, which the test then exercises.
- [ ] **Step 3: Visual check (controller, built-in browser):** Paper and Studio match `design-final.html` for the browser (title, breadcrumbs, folder cards with tints, files table, upload card); grid view; the connect dialog; preview panel; trash; mobile width (sheet dialogs, full-width upload card).
- [ ] **Step 4:** Commit `test(web): end-to-end buckets, uploads, file actions, trash and search against the binary`.
