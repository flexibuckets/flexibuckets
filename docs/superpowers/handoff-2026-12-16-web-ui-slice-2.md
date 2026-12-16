# Handoff: FlexiBuckets v2

Branch: `v2/rewrite`. Updated 2026-12-16 after Phase 4.

## Where things stand

FlexiBuckets v2 has a Go server in `server/`, a React SPA in `web/`, a public Astro site in `site/` and a Wails desktop backup app in `desktop/`. The server embeds the SPA from `server/web/ui/dist`. The roadmap is in `docs/v2-plan.md`.

- **Phase 1, Go server at parity:** done.
- **Phase 2, web UI:**
  - **Slice 1, foundation:** done. It covers auth screens, the app shell, the Paper and Studio themes, and a Playwright end-to-end test.
  - **Slice 2, buckets and files:** done.
    - Plan: `docs/superpowers/plans/2026-12-16-web-ui-slice-2-buckets-files.md`.
    - Spec: `docs/superpowers/specs/2026-12-16-web-ui-design.md`.
    - API reference: `docs/superpowers/specs/2026-12-16-web-ui-slice-2-api.md`.
    - Visual target: `docs/superpowers/specs/design-final.html`.
  - **Remaining web screens and public site:** done. Sharing, teams, settings, activity and storage are in the SPA, and Starlight builds the public docs.
- **Phase 3, cutover:** done in `e4a0dc9`. The Go binary and Docker image replace the Next.js app. See `docs/upgrade-v2.md` for the upgrade and rollback procedure.
- **Phase 4, desktop backup:** implemented in `e20a352`, `d94fc98` and `5cd2df6`. See the verification and release checks below.
- **Phase 5, mobile backup:** next. The Expo app remains to be built.

Every task ran the same loop: implement with TDD, review against spec and quality, fix the review findings, then a scoped re-review of the fixes.

| Task | Status | Commits |
|---|---|---|
| 1 Server: CORS result on connect, CSP frame-src | done, reviewed | `3f6efb3`, `fef16e4` |
| 2 API modules, query keys, formatting | done, reviewed | `0cc4b44` |
| 3 Buckets: connect/edit/remove, sidebar, storage bar | done, reviewed | `a1321f8` |
| 4 File browser | done, reviewed | `7e3293b` |
| 5 Upload engine (no UI) | done, reviewed, review fixes re-reviewed | `1c00759`, `af82e81` |
| 6 Upload UI | done, reviewed, review fixes re-reviewed | `cb03dd0`, `5fba674` |
| 7 File actions | done, reviewed | `af48c42` |
| 8 Trash | done | `1fc9e13` |
| 9 Search and preview | done | `4925ea0` |
| 10 End-to-end and visual check | done | `88e57e9` |

The branch review follow-up is `086dc20`. It addresses API encoding, CORS error handling, upload and UI findings. The historical findings below remain useful when checking future changes.

## Phase 4 handoff

| Slice | Commit | Location |
|---|---|---|
| Resumable one-way engine | `e20a352` | `server/internal/sync/client/` |
| Device pairing, scopes and web settings | `d94fc98` | `server/internal/devices/`, `web/src/features/manage/devices.tsx` |
| Wails tray app, builds and guide | `5cd2df6` | `desktop/`, `.github/workflows/desktop.yml` |

Pairing uses one-time codes and scoped device tokens. The app stores tokens in the system keychain and checkpoints in SQLite. Bucket policies and per-device scopes are checked on the server. The engine watches folders, rescans periodically and resumes multipart uploads. Local deletes never propagate, and renames leave the old remote copy in place.

The Go PostgreSQL/S3 integration suite, desktop Go tests and Windows AMD64 production build passed. The Windows ARM64 cross-build passed, and the Windows pairing screen was smoke-tested. The web build, 196 unit tests, four Playwright tests, public site build and scripted v1 upgrade passed. The large-file test simulates more than 5 GiB. Native macOS execution and extended soak tests remain before tagging. The desktop workflow is configured to build Windows, macOS and Linux artifacts in CI. macOS bundles are unsigned and unnotarized.

## Next work

1. Run native Windows and macOS soak tests before tagging. Verify keychain access, tray controls, start on login, interruption and resume. The roadmap also calls for Android and iOS soak tests once Phase 5 is ready.
   Share the [macOS test guide](../../desktop/TESTING_MACOS.md) with the Mac tester and record the results here when available.
2. Start Phase 5 in `docs/v2-plan.md` for Expo pairing, camera-roll and folder backup, network and charging preferences, and basic browse/download. Account for iOS background limits.

The user-owned `public/fumadocs-ui.css` remains untracked. Keep it out of commits and do not push without authorization.

An earlier idea for later was to host the Go server remotely and run the web UI locally against it. A browser implementation would need HTTPS and cross-site cookies.

## Rulings made while running the plan

- `reportDeleteFailures(status: number, result: DeleteResult)` lives in `features/files/delete.ts` (Task 7), and Task 8 imports it.
- Grid image thumbnails use `download?redirect=1&inline=1` even though each one is audit-logged as FILE_DOWNLOAD. There is no thumbnail API, and bytes must not pass through the server.
- The upload engine refreshes the item listing and stats when a job is done. This happens in `store.ts` at module level, not inside the `useUploads` hook.
- Upload and New folder show as icon-only buttons under 640px, so phone users can upload and create folders.
- For providers with no CORS API (Backblaze, iDrive e2, Storj), a CORS upload failure shows owners the provider's manual setup steps (`CorsHelp`) instead of an "Allow uploads" button.

## Historical review findings

These findings came from the slice 2 review. The follow-up in `086dc20` fixed several of them. Check the current code and tests before treating any individual item as open.

- **Task 1:** the CORS failure reason includes raw s3x error text. Confirm it never carries credentials or signed URLs.
- **Task 2:**
  - `queryKeys` lost `as const`.
  - These are untested: `searchBucket`, `signParts`, `createFolderPath`, `listAllTrash`, `emptyTrash` 207 and `createBucket`/`applyCors`.
  - `formatRelative` uses local time, so its test depends on the time zone.
  - Ids are not passed through `encodeURIComponent`.
  - `listAllTrash` takes no AbortSignal.
- **Task 3:**
  - Removing a non-current bucket navigates to `/`.
  - A failing `/buckets` call errors the `/` route.
  - Pressing Escape during connect skips the CORS step.
  - Clearing the region sends `region: ""`.
- **Task 4:**
  - New folder flashes for READ_ONLY users while buckets load.
  - The parent folder card's item count is stale after a create.
  - The sort dropdown's reducers are untested.
- **Task 5:** nine minor findings from review, six still open after the fix round, including network drops reported as `cors` (the brief requires that mapping); also, a synchronous throw from `api.startUpload` would leave a rejected start pinned (the async API cannot trigger it). The review notes lived in a git-ignored workspace, so re-review `web/src/features/uploads/engine.ts` in the final pass.
- **Task 7:**
  - `reportDeleteFailures` ignores its `status` parameter.
  - Right-click opens the ⋯ menu anchored to the button rather than the cursor, and it suppresses the browser's own menu on the whole row.
  - Some test gaps remain.
- **Task 6:**
  - The drop zone and pickers have no component test.
  - "Clear finished" removes done jobs through `engine.cancel`, because the engine has no dedicated clear method. It's harmless, since cancel never aborts a done job.

## Running it

Build the web UI from `web/` before building the server.

```bash
bun install --frozen-lockfile
bunx playwright install chromium
bun run test
bun run build
```

Run these from the repository root. The scripts create disposable PostgreSQL and SeaweedFS environments and clean them up afterward.

```bash
go -C server test ./...
bash scripts/test/integration.sh
bash scripts/test/e2e.sh
docker build -t flexibuckets-v2:phase3-test --build-arg VERSION=2.0.0-test .
bash scripts/test/upgrade.sh
```

**Database safety.** Integration tests wipe the `public` schema. Never point `FB_TEST_DATABASE_URL` at a real database. Use the isolated scripts above. On Windows, run the shell scripts with Git Bash and set `MSYS_NO_PATHCONV=1` if Docker paths are rewritten.

For desktop checks, run `go -C desktop test ./...` with a 64-bit Go toolchain. Windows requires `GOARCH=amd64` or `arm64`. See `desktop/README.md` for native build requirements, pairing and the macOS bundle script. The public site builds with `bun install --frozen-lockfile` and `bun run build` from `site/`.

## Conventions

- Commits end with a `Co-Authored-By:` trailer when AI-assisted.
- Never commit `public/fumadocs-ui.css`.
- Don't patch v1 (the Next.js app under `src/`): v2 replaces it.
- File bytes go straight between the client and S3 through presigned URLs. Folder zip is the only thing that streams through the server.
- Use Paper and Studio theme tokens only, never raw colours. Sizes show one decimal (`38.2 GB`).
