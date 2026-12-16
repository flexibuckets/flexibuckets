# Handoff: FlexiBuckets v2, web UI slice 2 (Buckets and files)

Branch: `v2/rewrite`. Written 2026-12-16 so someone else can pick the work up.

## Where things stand

FlexiBuckets v2 has a Go server in `server/` and a React SPA in `web/`. The server embeds the SPA from `server/web/ui/dist`. The overall roadmap is in `docs/v2-plan.md`.

- **Phase 1, Go server at parity:** done.
- **Phase 2, web UI:**
  - **Slice 1, foundation:** done. It covers auth screens, the app shell, the Paper and Studio themes, and a Playwright end-to-end test.
  - **Slice 2, buckets and files:** in progress.
    - Plan: `docs/superpowers/plans/2026-12-16-web-ui-slice-2-buckets-files.md`.
    - Spec: `docs/superpowers/specs/2026-12-16-web-ui-design.md`.
    - API reference: `docs/superpowers/specs/2026-12-16-web-ui-slice-2-api.md`.
    - Visual target: `docs/superpowers/specs/design-final.html`.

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
| **8 Trash** | **to do** | |
| **9 Search and preview** | **to do** | |
| **10 End-to-end and visual check** | **to do** | |

Each remaining task is specified in full in the plan file, with its files, interfaces, test list and commit message. Work through them in order: each one builds on the last. The plan's **Global Constraints** and **Review Focus** sections bind every task.

## Remaining tasks

1. **Task 8: Trash page.** List, restore, purge and empty trash.
   - The empty state reads `"Trash is empty"`.
   - Import `reportDeleteFailures(status, result)` and `DeleteResult` from `web/src/features/files/delete.ts` (Task 7) for the 207/502 warning toast.
2. **Task 9: Search and preview.**
   - Reuse `<ItemMenu item />` from `web/src/features/files/item-menu.tsx` (Task 7) on search results.
   - Search results show a "Showing the first 200…" note.
   - Add a preview panel driven by the `?file=` search param, which Task 4 already sets.
   - PDFs preview in an iframe; the server's CSP already allows it.
3. **Task 10: End-to-end and visual check.** Run Playwright against the real binary, Postgres and SeaweedFS (setup below). Then check the UI visually in both themes and on mobile. Also check these leftovers from Task 3:
   - Focus and clicks still work after a dialog opens from the ⋯ menu.
   - The bottom sheet displays correctly under 640px.
   - Drag and drop of files and folders onto the browser works (Task 6 has no component test for the drop zone or pickers).

After slice 2, run a whole-branch review that triages the deferred minors below, then fix what it flags.

## Rulings made while running the plan

- `reportDeleteFailures(status: number, result: DeleteResult)` lives in `features/files/delete.ts` (Task 7), and Task 8 imports it.
- Grid image thumbnails use `download?redirect=1&inline=1` even though each one is audit-logged as FILE_DOWNLOAD. There is no thumbnail API, and bytes must not pass through the server.
- The upload engine refreshes the item listing and stats when a job is done. This happens in `store.ts` at module level, not inside the `useUploads` hook.
- Upload and New folder show as icon-only buttons under 640px, so phone users can upload and create folders.
- For providers with no CORS API (Backblaze, iDrive e2, Storj), a CORS upload failure shows owners the provider's manual setup steps (`CorsHelp`) instead of an "Allow uploads" button.

## Deferred minor findings

These were left for the final review to triage.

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

Run these from `web/`:

```
bun install
bunx vitest run        # all unit tests
bun run build          # builds into server/web/ui/dist
```

Run this from `server/`. The database integration tests skip unless a test DB is set:

```
go test ./...
```

**Database safety.** The integration tests wipe the `public` schema. Never point them at a real database. Use a throwaway local Postgres:

```
docker run --rm -d --name fb-v2-test-pg -p 55432:5432 -e POSTGRES_PASSWORD=test postgres:16-alpine
export FB_TEST_DATABASE_URL='postgres://postgres:test@localhost:55432/postgres?sslmode=disable'
```

**End-to-end (Task 10).**
- Start SeaweedFS as the S3 stand-in:
  ```
  docker run --rm -d --name fb-v2-test-s3 -p 58333:8333 -v <path>/s3.json:/etc/s3.json chrislusf/seaweedfs server -s3 -s3.config=/etc/s3.json
  ```
  `s3.json` defines an identity with access key `testadmin` and secret `testsecret`.
- Build the binary from `server/` with `go build -o fb ./cmd/flexibuckets`, after running `bun run build`.
- Start it with:
  ```
  DATABASE_URL=<the test DB url above> ENCRYPTION_KEY=a2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2s= PORT=58080 PUBLIC_URL=http://localhost:58080 ./fb
  ```
- Playwright lives in `web/e2e/`.

## Conventions

- Commits end with a `Co-Authored-By:` trailer when AI-assisted.
- Never commit `public/fumadocs-ui.css`.
- Don't patch v1 (the Next.js app under `src/`): v2 replaces it.
- File bytes go straight between the client and S3 through presigned URLs. Folder zip is the only thing that streams through the server.
- Use Paper and Studio theme tokens only, never raw colours. Sizes show one decimal (`38.2 GB`).

## After Phase 2

The phases left in `docs/v2-plan.md`:
- **Phase 3:** cutover release. Docker image, install scripts and upgrade guide; delete Next, Prisma and Auth.js.
- **Phase 4:** Wails desktop backup app with device tokens.
- **Phase 5:** Expo mobile backup app.

An idea raised for later: host the Go server remotely (for example on AWS) and run the web UI locally against it. This fits with the device-token work. A pure browser version would need HTTPS and cross-site cookies.

A load test on a t3.micro (2 vCPU, 908 MB) handled thousands of requests a second on the read endpoints, with the server process using at most 43 MB. Login was about 26/s, limited by bcrypt.
