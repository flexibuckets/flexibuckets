# FlexiBuckets v2: Go server, Astro UI, sync clients

## Context

**Product goal:** a self-hosted replacement for Google Drive, OneDrive and Nextcloud that keeps files in your own S3-compatible buckets, because S3 storage costs far less than cloud-drive plans or your own disks. Features are measured against those products. Cost stays low by sending bytes straight between clients and S3 (presigned URLs), never through the server.

FlexiBuckets today is one Next.js 16 app (~34k lines of TS, 65 API routes, Prisma/Postgres, Auth.js v5 beta with a credentials provider, fumadocs). It is a control plane over the user's own S3 buckets. It stores metadata and encrypted credentials, never the files.

The goal is to add **mobile and desktop apps that back up chosen folders to your buckets**. Next.js is a poor host for that. Those clients need a stable, versioned API, long-lived device tokens, and resumable large uploads. The current upload path also streams bytes through Node with `formidable` (`src/app/api/upload-file/route.ts`). Self-hosters also pay for Next: a Node runtime, a Prisma client and a heavy build, when one binary would do.

Decisions made: **Go** backend, **Astro** web UI, **one-way backup** sync in v1, and **in-place upgrade** for existing installs (same DB, same `ENCRYPTION_KEY`, old share links keep working).

## Verdict: is this foolish?

No. But it pays off only if the apps ship.
- **Sync apps:** this is the real product leap, and the only item that fully justifies a rewrite.
- **Go server:** justified by the apps: one binary, a real API and presigned multipart uploads. It is **not** justified by speed. S3 network I/O is the bottleneck, not Node.
- **Dropping Auth.js:** yes. Only the credentials provider is used. The JWT/cookie setup has `secure: false` hard-coded, and native clients need device tokens anyway. Replace it with server-side sessions plus device tokens, about 300 lines of Go.
- **Astro:** take care here. Astro is great for the landing page and docs (Starlight replaces fumadocs). The logged-in dashboard is a pure client app, so in Astro it will be one big `client:only` React island, which is a SPA in practice. That is fine and lets you **reuse the existing React/shadcn components**. Don't rewrite the UI in a new component framework.
- **Main risk:** a big-bang rewrite of server, web, desktop and mobile at once by a tiny team. The fix is to ship in phases. Each phase must be releasable, and v1 (Next) gets only security fixes while the Go server reaches parity.

## Target architecture

```
flexibuckets (single Go binary, Docker image)
├── /api/v2/*        REST JSON, OpenAPI spec is source of truth
├── /s/*, /u/*       share and public-upload pages (old URLs kept)
├── /app/*           Astro static build, embedded via go:embed
└── /, /docs         Astro + Starlight static pages
Postgres (existing schema, then evolved with goose migrations)
Clients: web (Astro + React island) · desktop (Wails, Go) · mobile (Expo / React Native)
Bytes: clients ⇄ S3 directly via presigned (multipart) URLs; server only signs and records metadata
```

### Repo layout (monorepo)
- `server/`: Go. `cmd/flexibuckets`, `internal/{auth,buckets,files,shares,teams,audit,webhooks,email,crypto,s3x,sync}`. Use chi or the stdlib mux, pgx plus sqlc (typed queries against the existing tables), goose for migrations and minio-go for S3.
- `web/`: Astro. `src/pages` for marketing and docs (Starlight). `src/app` holds the React SPA island, with components moved over from `src/components/**`. Use TanStack Query with an API client generated from OpenAPI.
- `desktop/`: Wails tray app. It imports `server/internal/sync`'s client engine (shared Go code).
- `mobile/`: Expo/React Native app with native transfer and media modules. See the [mobile app plan](mobile-app-plan.md) for the platform comparison and feasibility gates.
- `api/openapi.yaml`: seeded from the existing `next.openapi.json`.

## Compatibility contract (must hold for in-place upgrade)
- **Credential encryption** (`src/lib/encryption.ts`): format `enc:<iv b64>:<tag b64>:<ct b64>`, AES-256-GCM with a **16-byte IV**. In Go use `cipher.NewGCMWithNonceSize(block, 16)`, not the default 12. The key is base64 `ENCRYPTION_KEY`, 32 bytes.
- **Passwords:** bcryptjs hashes verify with `golang.org/x/crypto/bcrypt` ($2a/$2b).
- **API keys** (`src/lib/api/hash.ts`): sha256 hex of the key and the `ApiKey.hashedKey` lookup. Existing keys keep working.
- `computeCredentialHash` = sha256(`bucket:accessKey:secretKey`).
- **Share URLs:** `/shared/[shorturl]`, `/shared/folder/[shorturl]` and `/api/download/[shortUrl]` keep resolving. Add redirects from the old paths.
- **DB:** the first goose migration is a *baseline* of the current Prisma schema (no-op on existing DBs). Prisma's quoted PascalCase table names stay as they are. Auth.js tables (`Account`, `Session`, `VerificationToken`, `Authenticator`) are dropped in a later migration.
- Existing `/api/v1/*` (API-key routes) is re-implemented in Go, and its paths are kept until v3.

## Phases

**Phase 0: Prep (≈1 week)**
- Finish or shelve the in-flight `upgrade/nextjs-16` branch so v1 is in a releasable state.
- Freeze v1 features. Write `api/openapi.yaml` covering every current route (the route list is under `src/app/api/**/route.ts`).
- Write golden compat fixtures: encrypted strings, bcrypt hashes and API keys made by the current Node code.

**Phase 1: Go server at parity (largest phase)**
- Auth: email/password login, server-side `sessions` table (opaque token cookie with `Secure` derived from the request/`DEPLOYMENT_MODE`), first-run admin setup, `Settings.allowSignups`, password reset email.
- Buckets/S3 credentials, CORS setup (port `src/lib/s3cors.ts`), browse/list, folders, rename/move/delete.
- Uploads: **presigned multipart** for every client. Remove the server-proxied path. The public-upload route (`src/app/api/public-upload/submit/[token]/route.ts`) also moves to presigned uploads, with limits checked at sign time.
- Shares, folder zip download (streamed with `archive/zip`), public upload links, teams/roles/invites, audit log (port `src/lib/audit.ts` action set), webhooks (standardwebhooks signing, port `src/lib/webhook.ts`), API keys, stats, email (SMTP + Resend), version checker.
- Port business rules from `src/lib/dboperations.ts`, `src/lib/s3.ts` and `src/config/limits.ts`. Move size counters stored as strings to `bigint` in a later migration.

**Phase 2: Astro web UI**
- Starlight for docs (move `content/docs/*.mdx`) plus a landing page.
- `/app` React island. Move components over and swap Next-only APIs (`next/link`, `next/navigation`, `next/image`, server actions in `src/app/actions/*`) for a router (TanStack Router) and API calls.
- Build into `server/web/dist` and embed it.

**Phase 3: Cutover release (v2.0)**
- Docker image = Go binary only. Update `docker-compose*.yml`, `install.sh` and `self-host-install.*`. Write an upgrade guide (back up DB → swap image → migrations run on start).
- Delete Next, Prisma and Auth.js.

**Phase 4: Desktop backup (Wails)**
- Device pairing: the web UI shows a QR code or one-time code, which the device exchanges for a scoped **device token** (new `Device` table: name, platform, lastSeen, revocable, audit-logged).
- The user picks local folders and maps each to bucket + prefix. An admin or team can restrict which buckets/prefixes a device may write to (the "approved folders" policy is stored server-side).
- Engine (`server/internal/sync/client`): fs watcher with periodic rescan, local SQLite state (path, size, mtime, sha256, uploaded etag), chunked resumable multipart and a bandwidth limit. One-way only: deletes are never propagated in v1.
- Tray UI: status, pause, last errors. Auto-start.

Implementation is in `desktop/`, `server/internal/sync/client/` and `server/internal/devices/`. The [desktop guide](../desktop/README.md) covers pairing, policies, builds and the native soak checks required before tagging.

**Phase 5: Mobile backup (Expo)**
- Pairing via QR code, camera-roll and folder backup, Wi-Fi/charging-only toggles, a basic browse/download view.
- Accept OS limits: iOS background time is opportunistic, so be honest about it in the UI.
- Follow the [mobile app plan](mobile-app-plan.md) for native transfer modules, scoped read access and physical-device verification.

## Drive/OneDrive/Nextcloud parity: gaps to schedule

Measured against the product goal, these are expected by people leaving those services. Proposals, not decisions, except where marked done:
- **Trash with restore**: done in the Go server (Dec 2026). Deletes go to a per-bucket trash; items are purged after `TRASH_RETENTION` (30 days by default) or by hand. Trashed bytes still count toward storage, since they are still in the bucket. Going back to v1 after using it would show trashed items again.
- **Webhooks**: done in the Go server (Dec 2026). Queued with retries and a delivery log; v1 receivers keep working (same headers and signature). Upgrade note: v1 webhooks pointing at localhost or a LAN address stop delivering until `WEBHOOK_ALLOW_PRIVATE=true` is set; failed attempts show the reason in the delivery log.
- **Domain setting**: kept from v1 (Dec 2026). Setting a domain in the app overrides `PUBLIC_URL` at once (links, reset emails, CORS default) and, with the install script's Traefik (`TRAEFIK_DYNAMIC_DIR`, server mode), writes its route; Coolify, Dokploy and your own proxy route the domain themselves. Every bucket's CORS rule gets the new origin automatically (old origins kept, rules not written by FlexiBuckets left alone; failures retried at start), and new buckets get the current origin when connected. Guide: `content/docs/configuration/custom-domain.mdx`. Upgrade note: on start, v2 rewrites v1's `config.yml` route to point at `TRAEFIK_SERVICE_URL` (default `http://app:<PORT>`).
- **Backups**: v1's encrypted format, both ways; v2 adds file, folder and share records. In-app "update now" moved to a separate updater container that holds the Docker socket, so the app never does; admins can also turn on automatic upgrades.
- **Password-protected links** and per-link download toggle (Nextcloud has both).
- **Sharing with specific people** in the instance, not only teams and public links.
- **Previews and thumbnails** for images, PDFs and video, generated without pulling every file through the server.
- **Recent, starred, and storage overview** views. The numbers behind a storage overview are done: `GET /api/v2/stats` (per user and per bucket, with trash) and `GET /api/v2/admin/stats`.
- **File versions**, using S3 bucket versioning where the provider supports it.

## Explicitly out of scope for v2
Two-way sync, conflict resolution, file versioning UI, end-to-end encryption, multi-tenant SaaS, billing.

## Verification
- **Compat:** Go unit tests decrypt Node-made fixtures and verify bcrypt and API-key hashes. Integration test: restore a copy of a real v1 database, start the Go server, log in as an existing user, list buckets, open an old share link, and call `/api/v1` with an old API key.
- **API contract:** test the OpenAPI spec against the running server (e.g. schemathesis) in CI.
- **S3:** run integration tests against MinIO in docker-compose (multipart upload, presign, CORS, zip download, public upload limits).
- **Web:** Playwright smoke tests for login → add bucket → upload → share → download as a guest.
- **Sync:** engine tests on a temp dir plus MinIO, covering kill mid-upload → resume, rename, and a file with 0 bytes or >5 GB. Run a manual soak on Windows, macOS, Android and iOS before tagging.
- **Upgrade:** a scripted v1→v2 Docker upgrade in CI using `docker-compose.yml`.
