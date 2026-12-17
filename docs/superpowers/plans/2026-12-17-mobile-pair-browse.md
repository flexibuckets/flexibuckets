# Mobile pairing and browsing Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An Android phone pairs with a FlexiBuckets server (QR or typed code), then browses and downloads the files its owner allowed it to read.

**Architecture:**
- **Go server:** adds a per-device read grant (off by default), `me` endpoints, and three read-only browse endpoints behind the existing device token. These reuse `files.Service.List` and `files.Service.DownloadURL`.
- **Web app:** gets a switch for the grant and a QR code for pairing.
- **Mobile:** a new Expo app in `mobile/`, with a typed API client, secure token storage, and screens for Connect, Buckets, Folder and Settings.

**Tech Stack:** Go 1.26 stdlib mux + pgx; React 19 + TanStack Query + Vitest (web); Expo SDK 58 (`expo@58`), Expo Router, TypeScript, `expo-secure-store`, `expo-camera`, `expo-file-system`, `expo-sharing`, `expo-device`, TanStack Query, Jest via `jest-expo` (mobile).

**Spec:** `docs/superpowers/specs/2026-12-17-mobile-pair-browse-design.md`

## Global Constraints

- **Read grant:** reading is off by default for every device, including existing ones. Only the device's owner can change it.
- **Read access rule:** "Can read" means bucket permission READ_ONLY or higher, as `buckets.List` and `buckets.Conn` resolve it, checked on every request. The device write scope (`fb_devices.scope`, bucket policies) does not limit reads.
- **Error copy, exact strings:**
  - read off → 403 `Reading is turned off for this device`
  - bad or revoked token → 401 `Device token is invalid or revoked` (this string already exists)
  - can't reach storage → mobile shows `Can't reach this bucket's storage from this phone`
  - after a revoke → mobile shows `This device was disconnected`
- **Audit actions:** `DEVICE_READ_GRANT`, `DEVICE_READ_REVOKE`, existing `DEVICE_REVOKED`, existing `FILE_DOWNLOAD`. The device actor's UserAgent is `FlexiBuckets {platform} device {id}`.
- **QR link format:** `flexibuckets://pair?server=<origin>&code=<code>`, URL-encoded. `<origin>` is the page origin of the web app.
- **Server address rule (mobile):** must be `https://`. `http://` is allowed only for private hosts (`localhost`, `127.x`, `10.x`, `172.16–31.x`, `192.168.x`, `*.local`), and the app shows a warning. Signed S3 URLs are used exactly as the server returns them.
- **Token handling:** the token is stored only in `expo-secure-store`. Tokens, signed URLs and file bytes are never logged.
- **When to drop the token:** only a 401 whose `error` is exactly `Device token is invalid or revoked` clears it.
- **Downloads:** files go to `Paths.cache/downloads/`. Older downloads are deleted when a new download starts and when the app starts.
- **Out of scope:** uploads from the phone, background work, iOS builds, and any change to files from the phone.
- **Integration tests:** never point tests at the database in `.env`. They run only through `bash scripts/test/integration.sh`, or with `FB_TEST_DATABASE_URL` set explicitly to `localhost:55432`.
- **Commits:** every commit message ends with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

1. **A desktop device paired before this change** (its `can_read` defaults to false) calls a browse endpoint. It must get 403, never a listing. The Task 2 test `old device without grant` covers this.
2. **A file ID or folder ID from another bucket, or another user**, passed with a bucket the device may read. It must get 404, with no signed URL. The Task 2 tests `cross bucket folder` and `other user's file` cover this.
3. **The owner loses access to a team bucket after the device was granted reading.** The next listing must get 404 or 403. The Task 2 test `lost team access` covers this.
4. **A server address with a trailing slash, a path, or uppercase**, for example `HTTPS://Files.Example.com/`. It must normalise to the bare origin `https://files.example.com`. The Task 4 test `normalises origin` covers this.
5. **A 401 from a reverse proxy, with a different message**, must not wipe the pairing. The Task 4 test `other 401 keeps token` covers this.

---

### Task 1: Read grant, device `me` endpoints and actor label (server)

**Files:**
- Create: `server/internal/db/migrations/0014_device_read.sql`
- Modify: `server/internal/devices/http.go` (Device struct, `list`, `device` middleware, `deviceActor`, routes)
- Create: `server/internal/devices/read_live_test.go`

**Interfaces:**
- Produces:
  - `Device.CanRead bool` (`json:"canRead"`) in all device JSON.
  - Route `PATCH /api/v2/devices/{id}/read` (session) with body `{"canRead": bool}`. Responses:
    - 204 on success;
    - 404 `Device not found` for a revoked device, or one the caller doesn't own (admins included);
    - 400 when `canRead` is missing.
  - Route `GET /api/v2/device/me` returns 200 `{"id","name","platform","canRead","userEmail"}`.
  - Route `DELETE /api/v2/device/me` returns 204. It sets `revoked_at=now()`, deletes the device's progress entry and audits `DEVICE_REVOKED`.
  - Helper `liveEnv(t) (ts *httptest.Server, owner liveUser, request func(...))` in `read_live_test.go`, reused by Task 2. It is modelled on the setup in `live_test.go:47-140`: reset the schema, migrate, a MinIO bucket, one registered owner with a session, servers wired as there.

- [ ] **Step 1: Migration.** Write `0014_device_read.sql`:
  ```sql
  ALTER TABLE fb_devices ADD COLUMN IF NOT EXISTS can_read boolean NOT NULL DEFAULT false;
  ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'DEVICE_READ_GRANT';
  ALTER TYPE "AuditAction" ADD VALUE IF NOT EXISTS 'DEVICE_READ_REVOKE';
  ```
- [ ] **Step 2: Failing live test `TestDeviceReadGrantLive`.** It skips without `FB_TEST_DATABASE_URL` and `FB_TEST_S3_ENDPOINT`. It asserts:
  - after pairing, `GET /api/v2/device/me` returns `canRead:false`, the device name and `userEmail:"owner@example.test"`;
  - `GET /api/v2/devices` (session) lists the device with `canRead:false`;
  - `PATCH /devices/{id}/read {"canRead":true}` by the owner returns 204, then `me` returns `canRead:true`;
  - the same PATCH from a second registered user returns 404;
  - an `AuditLog` row with action `DEVICE_READ_GRANT` exists for the device id;
  - `DELETE /api/v2/device/me` returns 204, then `GET /api/v2/device/me` returns 401 with `{"error":"Device token is invalid or revoked"}`.
- [ ] **Step 3: Run it and see it fail.** Run `bash scripts/test/integration.sh` (or, with the test compose stack up, `FB_TEST_DATABASE_URL=postgres://postgres:test@localhost:55432/postgres?sslmode=disable FB_TEST_S3_ENDPOINT=http://localhost:58333 go -C server test -p 1 -count=1 -run TestDeviceReadGrantLive ./internal/devices/`). Expected: FAIL, 404 on `/api/v2/device/me`.
- [ ] **Step 4: Implement.**
  - Add `can_read` to the `list` SELECT and to the middleware's `RETURNING` and `Scan`.
  - Add handlers `setRead`, `me` and `forget`, wired in `Routes`. `setRead` updates `WHERE id=$1 AND user_id=$2 AND revoked_at IS NULL` and gives 404 when no row changes. It audits `DEVICE_READ_GRANT` or `DEVICE_READ_REVOKE`.
  - In `deviceActor`, set `UserAgent: "FlexiBuckets " + d.Platform + " device " + d.ID`.
- [ ] **Step 5: Run it and see it pass.** Run the same command. Expected: PASS. `go -C server test ./internal/devices/` (unit tests only) also passes.
- [ ] **Step 6: Commit.** `feat(devices): per-device read grant and device me endpoints`

### Task 2: Device browse endpoints (server)

**Files:**
- Create: `server/internal/devices/browse.go`
- Modify: `server/internal/devices/http.go` (routes only)
- Modify: `server/internal/devices/read_live_test.go`

**Interfaces:**
- Consumes:
  - `Device.CanRead` and the `liveEnv` helper (Task 1);
  - `files.Service.List(ctx, userID, bucketID string, folderID *string, cursor string, limit int) (files.Listing, error)`;
  - `files.Service.DownloadURL(ctx, act files.Actor, id string, inline bool) (files.Download, error)`;
  - `buckets.Service.List(ctx, userID) ([]buckets.View, error)`.
- Produces:
  - Route `GET /api/v2/device/browse/buckets` returns `{"buckets":[{"id","name","permission"}]}`: every bucket from `buckets.List`.
  - Route `GET /api/v2/device/browse/buckets/{id}?folder=&cursor=&limit=` returns `files.Listing` JSON unchanged. `folder` is empty or absent for the root. `limit` is parsed as on the web route.
  - Route `POST /api/v2/device/browse/files/{id}/download` returns `files.Download` JSON (`url`, `expiresAt`, `name`), with `inline=false`.
  - A wrapper `h.reader(next)` built on `h.device`. It returns 403 `Reading is turned off for this device` when `!d.CanRead`. Errors map through the existing `h.fileError`.

- [ ] **Step 1: Failing live test `TestDeviceBrowseLive`.** Seed:
  - folder `docs` with `a.txt` ("hello"), created through the session web API;
  - a second user with their own bucket and file;
  - a team bucket shared to the owner READ_ONLY, set up the same way the `server/internal/teams` live tests do.

  Subtests:
  - `old device without grant`: every browse route returns 403 with the exact copy.
  - `lists readable buckets`: after the grant, the list includes the owner's bucket and the READ_ONLY team bucket. Permissions are reported as given.
  - `root and folder listing`: the root listing has folder `docs`. Listing `?folder=<docsId>` has file `a.txt` and a `path` crumb for `docs`.
  - `paging`: create 3 files, list with `limit=2`. `next` is non-empty, and the second page returns the rest.
  - `download`: POST download for `a.txt` returns a URL. A plain GET of that URL returns `hello`.
  - `cross bucket folder`: `?folder=<docsId>` on the team bucket returns 404.
  - `other user's file`: download of the second user's file id returns 404.
  - `lost team access`: remove the owner from the team, then listing the team bucket returns 404 or 403.
  - `revoked`: after `DELETE /device/me`, browse returns 401.
- [ ] **Step 2: Run it and see it fail.** Run the integration command from Task 1 with `-run TestDeviceBrowseLive`. Expected: FAIL, 404 on the routes.
- [ ] **Step 3: Implement `browse.go`.** Add `reader`, `browseBuckets`, `browseList` and `browseDownload`, and register the three routes.
- [ ] **Step 4: Run it and see it pass.** Run `bash scripts/test/integration.sh` for the whole suite. Expected: all packages PASS.
- [ ] **Step 5: Commit.** `feat(devices): read-only browse and download for devices with a read grant`

### Task 3: Web read switch and pairing QR code

**Files:**
- Modify: `web/package.json` (add `qrcode.react`)
- Modify: `web/src/features/devices/backup-progress.tsx` (`Device.canRead: boolean`)
- Modify: `web/src/features/manage/devices.tsx`
- Create: `web/src/features/manage/pair-link.ts`
- Create: `web/src/features/manage/devices.test.tsx`

**Interfaces:**
- Consumes: `PATCH /api/v2/devices/{id}/read` and `canRead` in `GET /api/v2/devices` (Task 1).
- Produces: `pairLink(origin: string, code: string): string`, which returns `flexibuckets://pair?server=${encodeURIComponent(origin)}&code=${encodeURIComponent(code)}`.

- [ ] **Step 1: Failing tests.**
  - `pairLink("https://files.example.com", "ab-c_d")` returns `"flexibuckets://pair?server=https%3A%2F%2Ffiles.example.com&code=ab-c_d"`.
  - Render `DevicesPage` with `/devices` mocked as one device owned by the current user (`canRead:false`). The checkbox labelled `Allow browsing from this device` is unchecked. Clicking it sends `PATCH /devices/{id}/read` with `{"canRead":true}`.
  - After `Generate pairing code` resolves `{code:"abc"}`, an element with role `img` and name `Pairing QR code` is present, and the text `window.location.origin` is shown.
  - The panel title reads `Pair a device` and mentions the phone app.
  - Follow the mocking style of `web/src/features/devices/backup-progress.test.tsx`.
- [ ] **Step 2: Run them and see them fail.** Run `bunx vitest run src/features/manage` from `web/`. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - Install with `bun add qrcode.react`.
  - Rename the panel to `Pair a device`, with the copy: `Generate a one-time code. Scan the QR code with the FlexiBuckets phone app, or enter the code in the desktop app. Codes expire after 10 minutes.`
  - Render `<QRCodeSVG value={pairLink(location.origin, code)} role="img" aria-label="Pairing QR code" />`, with the origin printed under it.
  - Each non-revoked device owned by the current user (`d.userId`, or `userEmail` equal to `me.email` if `userId` isn't in the type; add `userId` to the type, since the server already sends it) gets the checkbox `Allow browsing from this device`. It calls `change("/devices/{id}/read","PATCH",{canRead})`.
- [ ] **Step 4: Run and verify.** Run `bunx vitest run` and `bun run build` from `web/`. Expected: all pass, build clean.
- [ ] **Step 5: Commit.** `feat(web): QR pairing and per-device browsing switch`

### Task 4: Expo app scaffold, API client and domain rules

**Files:**
- Create: `mobile/` via `bunx create-expo-app@latest mobile --template blank-typescript@sdk-58 --no-install`, then `bun install`.
- Add with `bunx expo install`: `expo-router expo-secure-store expo-camera expo-file-system expo-sharing expo-device expo-linking expo-constants react-native-safe-area-context react-native-screens @tanstack/react-query`. Dev dependencies: `jest jest-expo @types/jest`.
- Modify: `mobile/app.json` (see Step 1).
- Create:
  - `mobile/src/domain/address.ts`
  - `mobile/src/domain/pair-link.ts`
  - `mobile/src/api/client.ts`
  - `mobile/src/api/types.ts`
  - `mobile/src/session.ts`
  - `mobile/src/theme.ts`
  - `mobile/tests/address.test.ts`
  - `mobile/tests/pair-link.test.ts`
  - `mobile/tests/client.test.ts`
- Modify: `.github/workflows/pr-build-check.yml` (new step `Test the mobile app`: `cd mobile && bun install --frozen-lockfile && bunx tsc --noEmit && bunx jest --ci`)
- Modify: `.gitignore` (`mobile/android/`, `mobile/ios/`, `mobile/.expo/`)

**Interfaces:**
- Produces:
  - `type ServerCheck = { ok: true; origin: string; insecure: boolean } | { ok: false; error: string }`
  - `checkServerAddress(input: string): ServerCheck`
  - `parsePairLink(url: string): { server: string; code: string } | null`
  - `class ApiError extends Error { status: number }`
  - `const REVOKED = "Device token is invalid or revoked"`
  - `isRevoked(e: unknown): boolean`
  - `createClient(origin: string, token?: string, fetchImpl = fetch)`, which returns:
    - `health(): Promise<{status:string; version:string}>`
    - `pair(code, name): Promise<{id:string; token:string}>`
    - `me(): Promise<DeviceInfo>`
    - `forget(): Promise<void>`
    - `buckets(): Promise<BrowseBucket[]>`
    - `list(bucketId, folderId?: string, cursor?: string): Promise<Listing>`
    - `download(fileId): Promise<{url:string; expiresAt:string; name:string}>`
  - `types.ts` mirrors the Go JSON: `DeviceInfo`, `BrowseBucket`, and `Listing`, `File`, `Folder`, `Crumb` (fields from `server/internal/files/service.go`, the `Listing` struct and what it embeds).
  - `session.ts`:
    - `loadSession(): Promise<{origin:string; token:string} | null>`
    - `saveSession(s): Promise<void>`
    - `clearSession(): Promise<void>`

    These use SecureStore keys `fb.origin` and `fb.token`.
  - `theme.ts` exports `paper` and `studio` colour objects. Copy the values from the web theme tokens in `web/src/index.css` (or wherever the Paper and Studio CSS variables live).

- [ ] **Step 1: Scaffold.** Run the create and install commands. Set in `app.json`:
  - `name: "FlexiBuckets"`, `slug: "flexibuckets"`, `scheme: "flexibuckets"`
  - `android.package: "com.flexibuckets.app"`
  - `android.usesCleartextTraffic: true`, or the equivalent `expo-build-properties` setting if SDK 58 requires it
  - `plugins: ["expo-router", ["expo-camera", {"cameraPermission": "FlexiBuckets uses the camera to scan the pairing QR code."}], "expo-secure-store"]`
  - `main: "expo-router/entry"` in `package.json`

  Add the Jest config `{"preset": "jest-expo"}` and the script `"test": "jest"`.
- [ ] **Step 2: Failing tests.**
  - `address.test.ts`:
    - `normalises origin`: `"HTTPS://Files.Example.com/"` → `{ok:true, origin:"https://files.example.com", insecure:false}`
    - `"files.example.com"` (no scheme) is treated as `https://` → `ok:true`
    - `"http://192.168.1.20:3000"` → `{ok:true, insecure:true}`
    - `"http://nas.local"` → ok and insecure
    - `"http://example.com"` → `ok:false`, error `Use https:// for servers outside your home network`
    - `"https://files.example.com/app?x=1"` → origin `https://files.example.com`
    - `"ftp://x"` and `""` → `ok:false`
  - `pair-link.test.ts`:
    - the Task 3 example link round-trips to `{server:"https://files.example.com", code:"ab-c_d"}`
    - a link with another scheme, a missing `code` or a missing `server` → `null`
  - `client.test.ts`, with a fake `fetchImpl`:
    - it sends `Authorization: Bearer <token>`
    - `list("b1","f1","c")` requests `/api/v2/device/browse/buckets/b1?folder=f1&cursor=c`
    - a non-2xx response throws `ApiError` with `status` and the server's `error` message
    - `isRevoked` is true only for status 401 with the exact `REVOKED` message
    - `other 401 keeps token`: a 401 with message `Unauthorized` → `isRevoked` false
- [ ] **Step 3: Run them and see them fail.** Run `bunx jest` from `mobile/`. Expected: FAIL, modules missing.
- [ ] **Step 4: Implement** the files listed in Interfaces. A placeholder `app/index.tsx` that renders `FlexiBuckets` keeps the router valid.
- [ ] **Step 5: Run and verify.** Run `bunx tsc --noEmit && bunx jest` from `mobile/`. Expected: PASS.
- [ ] **Step 6: Commit.** `feat(mobile): Expo app scaffold with API client and address rules`

### Task 5: Connect and pairing flow

**Files:**
- Create:
  - `mobile/app/_layout.tsx` (QueryClientProvider, theme from `useColorScheme`, session gate)
  - `mobile/app/connect.tsx`
  - `mobile/app/scan.tsx`
  - `mobile/app/pair.tsx` (deep-link target `flexibuckets://pair`)
  - `mobile/src/features/session-context.tsx`
  - `mobile/tests/session-context.test.tsx`

**Interfaces:**
- Consumes: everything Task 4 produces.
- Produces:
  - `SessionProvider` and `useSession()`, which return `{ session: {origin, token} | null; client: ReturnType<typeof createClient> | null; signIn(origin, token): Promise<void>; signOut(message?: string): Promise<void>; notice: string | null }`.
  - `useSession().guard(e: unknown)`: if `isRevoked(e)`, it calls `signOut("This device was disconnected")` and returns true.

- [ ] **Step 1: Failing test, `session-context.test.tsx`.** Use `@testing-library/react-native`, and mock `expo-secure-store` with an in-memory map.
  - `signIn` saves both keys.
  - `guard(new ApiError(401, REVOKED))` clears the keys and sets `notice` to `This device was disconnected`.
  - `guard(new ApiError(401, "Unauthorized"))` returns false and keeps the keys.
- [ ] **Step 2: Run it and see it fail.** Run `bunx jest tests/session-context.test.tsx`. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - `_layout.tsx` redirects to `/connect` without a session and to `/buckets` with one. On start it calls `client.me()` and runs `guard` on failure.
  - `connect.tsx` has these fields:
    - **Server address**, checked with `checkServerAddress`. An insecure address shows `This connection isn't encrypted. Use it only on your home network.`
    - **Pairing code**.
    - **Device name**, defaulting to `Device.modelName ?? "Android phone"`.

    It also has a `Scan QR code` button. On continue it calls `health()`, shows `FlexiBuckets {version} at {host}` and a `Pair` button. `Pair` calls `pair(code, name)` with platform `android`, then `signIn`. Show the server's error text on failure.
  - `scan.tsx` uses `CameraView` with `barcodeScannerSettings={{barcodeTypes:["qr"]}}`. Its first successful `parsePairLink` result fills `connect` (router params).
  - `pair.tsx` handles the deep link the same way.
  - `notice` shows as a banner on `connect`.
- [ ] **Step 4: Run and verify.** Run `bunx tsc --noEmit && bunx jest` from `mobile/`. Expected: PASS.
- [ ] **Step 5: Commit.** `feat(mobile): pair by QR code or typed code`

### Task 6: Browse, download, settings, and docs

**Files:**
- Create:
  - `mobile/app/buckets.tsx`
  - `mobile/app/bucket/[id].tsx` (query `folder`)
  - `mobile/app/settings.tsx`
  - `mobile/src/features/download.ts`
  - `mobile/src/domain/format.ts`
  - `mobile/tests/format.test.ts`
  - `mobile/tests/download.test.ts`
  - `content/docs/guides/mobile-app.mdx`
- Modify: `content/docs/guides/meta.json` (append `mobile-app`)

**Interfaces:**
- Consumes: `useSession` (Task 5), `createClient` (Task 4).
- Produces:
  - `formatSize(bytes: number): string`, matching the web rule: one decimal above bytes, e.g. `38.2 GB`, `512 B`, `1.0 KB`.
  - `downloadFile(url: string, name: string, onProgress: (done: number, total: number) => void): Promise<{ uri: string }>`
  - `cleanDownloads(): void`
  - `class StorageUnreachable extends Error`

- [ ] **Step 1: Failing tests.**
  - `formatSize`: `0 → "0 B"`, `512 → "512 B"`, `1024 → "1.0 KB"`, `41016937267 → "38.2 GB"`.
  - `download.test.ts`, with `expo-file-system` mocked:
    - `cleanDownloads` deletes the `downloads` directory's existing files;
    - `downloadFile` calls `cleanDownloads` first, then writes into `Paths.cache/downloads/<name>`;
    - a network failure (the mocked task rejects with a connection error) becomes `StorageUnreachable`.
- [ ] **Step 2: Run them and see them fail.** Run `bunx jest`. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - **`buckets.tsx`:**
    - It uses TanStack Query `["buckets"]`.
    - On a 403 whose message is the exact read-off copy, it shows `Browsing is off for this device. Turn on "Allow browsing from this device" in Settings → Devices on the web.` with a Retry button.
    - An empty list shows `No buckets yet`.
    - It has a header link to Settings.
  - **`bucket/[id].tsx`:**
    - It uses `useInfiniteQuery` on `list`, getting the next page from `next`.
    - It shows the folders first, then files with name, size and date. A crumb bar comes from `path`.
    - Pull to refresh.
    - Tapping a file calls `download`, then `downloadFile`, with a progress bar, then shows `Open` (`Sharing.shareAsync(uri)` with the file's MIME type) and `Share`. Use `expo-intent-launcher` for Open only if `shareAsync` can't open; otherwise one `Open or share` action is acceptable.
    - `StorageUnreachable` shows the exact copy plus the URL's host.
  - **Every query** runs `guard` on error.
  - **`settings.tsx`** shows server, device name and account email from `me()`. `Disconnect` asks for confirmation, then calls `forget()` and `signOut()`.
  - **The app's root** calls `cleanDownloads()` on start.
  - **The docs page `mobile-app.mdx`** (Android preview) covers: install from a build, pairing with QR or code, turning on browsing, the HTTP rule, that S3 must be reachable from the phone, and that backup from the phone is not in this version yet.
- [ ] **Step 4: Run and verify.** Run `bunx tsc --noEmit && bunx jest` from `mobile/` and `bun run build` from `site/`. Expected: PASS, and the site builds with the new page in the sidebar.
- [ ] **Step 5: Commit.** `feat(mobile): browse buckets and folders, download and share files`

### Task 7: Android build and phone test (with the user)

**Files:**
- Create: `mobile/TESTING_ANDROID.md`, a numbered checklist in the format of `desktop/TESTING_MACOS.md`.

- [ ] **Step 1: Android SDK.**
  - Install the Android SDK command-line tools to `%LOCALAPPDATA%\Android\Sdk`, matching the existing `ANDROID_HOME`.
  - Install `platform-tools`, the `platforms;android-<n>` and `build-tools` versions SDK 58 needs (from the generated `android/build.gradle`), and accept the licenses.
  - Ask the user before the download (several GB).
- [ ] **Step 2: Build.** Run `bunx expo prebuild -p android && bunx expo run:android --variant debug` from `mobile/`, with the user's phone connected over USB and USB debugging on. Expected: the app installs and opens.
- [ ] **Step 3: Phone test with the user.** Run a local server (Postgres on 55432 and the binary) reachable from the phone on the LAN, at `http://<pc-lan-ip>:<port>`. Go through `TESTING_ANDROID.md`:
  1. scan the QR code and pair;
  2. kill and reopen the app;
  3. browse with reading off, then on;
  4. open `docs/` and page through more than 500 files, or use a small `limit`;
  5. download and share a file;
  6. turn on airplane mode during a download;
  7. revoke on the web and see `This device was disconnected`;
  8. Disconnect from Settings.
- [ ] **Step 4: Commit.** `docs(mobile): Android test checklist`
