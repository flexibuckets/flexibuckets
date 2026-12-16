# FlexiBuckets v2 web UI (Phase 2): design

Status: proposed, 2026-12-16. Replaces the "Phase 2: Astro web UI" section of `docs/v2-plan.md` once approved.

## Intent

FlexiBuckets is a self-hosted Google Drive / OneDrive / Nextcloud replacement on the user's own cheap S3 buckets. The Go server (Phase 1) is done and covers every v1 feature. Phase 2 gives it a web UI so v2 can replace v1 (Phase 3 cutover). The UI should feel like a file manager people already know from Drive: browse, upload, share, find, and recover files. It should not feel like an S3 admin console.

## Goals

- A web app served by the Go binary (embedded, no Node at runtime) covering everything v1's UI did, on the v2 API.
- The file browser is the centre: fast folder navigation, drag-and-drop uploads with progress and resume, previews where cheap, rename/move/delete/trash, search, share.
- Public pages for share links (`/s/{token}`) and upload links (`/u/{token}`), plus redirects from v1's paths so old links keep working.
- A separate public website (landing + docs) built with Astro + Starlight, deployed on its own. It is not part of the instance.

## Non-goals

- No marketing or docs pages inside the instance. `/` is the user's files (or sign-in).
- No server-side rendering. The Go server serves static files and the API.
- No new backend features in this phase, except what serving the UI needs (static files, fallback, redirects, security headers). Missing API pieces found while building are listed and added as small, separate changes.
- No mobile app or desktop sync (Phases 4–5). The web app must still work well on a phone browser.

## Anti-goals (would make this a failure even if it works)

- File bytes going through the Go server. Uploads and downloads stay browser ↔ S3 through presigned URLs, which is the reason the product is cheap.
- A UI that needs Node, a second process, or a CDN at runtime for self-hosters.
- A UI that looks like an S3 admin console or a generic SaaS dashboard. It should feel like a personal or family space for your files.

## Constraints

- Same-origin cookie sessions. Unsafe requests must send `Origin` (browsers do) and `Content-Type: application/json`.
- API errors are `{"error": "...", "code": "..."}`, with 401 meaning signed out and 403 `session_required` / `read_only_key` / `admin_required`.
- The first registered user is the admin. Sign-ups are closed afterwards unless an admin opens them (`GET /api/v2/auth/setup` says which).
- Buckets need CORS allowing the instance origin. The server now sets it automatically (new buckets, domain changes), but the UI must explain a CORS failure when an upload hits one.
- Providers without a CORS API (B2, IDrive e2, Storj): the UI shows the manual steps.
- Bun is installed and the repo already uses it, so Bun is the package manager. The output must also build with npm (CI and Docker images can use either).

## Approaches considered

1. **Astro shell with one React app inside** (the original plan). Works, but once the landing page and docs leave the instance, Astro renders a single empty page and adds a build layer that does no work.
2. **Vite + React single-page app for the instance; Astro + Starlight for the public site.** Chosen. The app is a standard React SPA; Astro does what it is good at (content pages, docs). Same React code as option 1, simpler build, smaller output.
3. **Astro pages with a React island per screen.** Rejected: moving between folders would reload the page and lose upload progress and app state.

Choice: option 2. The user chose to keep the landing and docs as a separate public site, and handed the framework choice over ("if any other framework will do the job and be faster, we can use that").

## Design

### Repo layout

```
web/                 the instance app (Vite + React + TypeScript)
  src/
    api/             typed client, one file per area (auth, buckets, files, shares…)
    components/ui/   shadcn primitives copied from v1 src/components/ui
    features/        screens grouped by area (files, buckets, shares, teams, settings…)
    routes/          TanStack Router route tree
  index.html
site/                public website (Astro + Starlight): landing + docs (later slice)
server/web/          go:embed package; Vite builds into server/web/ui/dist
```

`server/web/ui/dist` is build output and stays out of git. A committed `server/web/ui/.keep` keeps the embed pattern valid, and without a build the server shows a built-in "UI not built" page, so `go build` works on a clean clone.

### Stack

- React 19, TypeScript, Vite.
- Tailwind CSS v4, with the two themes below as CSS variables.
- shadcn/ui primitives (Radix underneath, the same packages v1 uses), restyled to the design language below. v1's `src/components/ui` is the starting point; its rose theme is not carried over. lucide-react for icons, sonner for toasts.
- TanStack Router (typed routes, search params for folder/sort state) and TanStack Query (caching, refetch, optimistic updates).
- A hand-written typed API client (`fetch` wrapper), since v2 has no OpenAPI spec yet. One small module per API area, with TypeScript types matching the Go JSON. An OpenAPI spec and generated client can replace it later without touching screens.
- Uploads: a small in-house queue on the v2 upload API (`POST /buckets/{id}/uploads` → presigned single PUT or multipart parts → `POST /uploads/{id}/complete`). Parts upload in parallel (4 at a time), with progress per file, pause/cancel, and resume after a reload for multipart (`GET /uploads/{id}` lists parts already uploaded). No Uppy: it is heavy, and the protocol is ours.

### Design language (chosen by the user, 2026-12-16)

Mockups: `docs/superpowers/specs/design-final.html` (chosen) and `design-options.html` (the four directions shown).

- **Layout: "Paper".** Left sidebar (Files, Shared, Upload links, Teams, Trash; a Buckets section; Settings), a top bar with a large search field, New folder, Upload, theme toggle and avatar. The page title is the folder name, large, with breadcrumbs under it. Folders show as roomy cards with a coloured folder icon and a count ("124 photos"); files in a rounded card holding a table, each with a tinted type icon. Uploads show as a card with progress, speed and time left.
- **Storage bar** sits at the very bottom of the sidebar, plain: monospace "38.2 GB · 12,408 files" with a thin bar, separated by a hairline (Studio's placement and style, as asked).
- **Type:** Fraunces (serif) for page titles, section headings and the wordmark; Nunito Sans for everything else; JetBrains Mono for numbers that line up (sizes in the storage bar, upload speed). Fonts are bundled with the app, not loaded from Google, so instances work offline and don't leak visits.
- **Shape:** rounded (10px controls, 12px inputs and buttons, 16px cards), hairline borders, very light shadows only in the Paper theme.
- **Two themes, same layout,** switchable from the top bar and following the system light/dark setting by default (remembered per browser):
  - **Paper** (light): cream page `#fbf8f3`, sidebar `#f3ede3`, white cards, warm text `#2b2622`, terracotta accent `#c8553d`; type tints terracotta, green, blue, amber.
  - **Studio** (dark): near-black `#0b0b0c`, cards `#141416`, text `#ededed`, lime accent `#a3e635` with dark text on it; muted tints of the same four hues.
- Public pages (`/s/`, `/u/`) and auth screens use the same language and theme.

### URLs (all served by the SPA)

| Path | Screen |
|---|---|
| `/` | Files home: the first bucket, or "connect your first bucket" |
| `/setup`, `/signin`, `/register`, `/forgot-password`, `/reset-password#token=…` | auth (the reset link format is already fixed by the server) |
| `/b/{bucketId}?folder={folderId}` | file browser |
| `/b/{bucketId}/trash` | trash |
| `/shared` | links you shared |
| `/upload-links` | your upload links |
| `/teams`, `/teams/{id}`, `/join/{code}` | teams and invites |
| `/settings/…` | profile and password, API keys, webhooks; admin: instance (sign-ups, domain, email, backup, updates, health) |
| `/activity` | audit log; `/stats` storage overview |
| `/s/{token}` | public share page (file or folder) |
| `/u/{token}` | public upload page |

The Go server redirects v1 paths with 301: `/shared/{t}` and `/shared/folder/{t}` → `/s/{t}`, `/upload/{t}` → `/u/{t}`, `/dashboard…` → `/`, `/auth/signin` → `/signin`.

### Go server changes (small, in this phase)

- `server/web` package embedding `ui/dist`; handler serves files with long cache headers for hashed assets and `no-cache` for `index.html`.
- SPA fallback: any GET that isn't `/api/…` and isn't a file returns `index.html`. API 404s stay JSON.
- The v1 redirects above.
- Security headers on the UI: CSP allowing `connect-src 'self'` plus the bucket endpoints (presigned uploads go to S3 hosts, so `connect-src` must allow `https:` and `http:`, or the UI and S3 would be blocked), `frame-ancestors 'none'`, `X-Content-Type-Options`, `Referrer-Policy: same-origin`.

### Screens, by slice (each slice is a commit)

1. **Foundation:** scaffold, theme, UI kit, API client, router, app shell (sidebar: buckets, shared, upload links, teams, trash; top bar: search, user menu), auth screens (setup / sign in / register / forgot / reset), Go embedding + fallback + redirects. Done when a fresh instance can be set up and signed into from the browser.
2. **Buckets and files:** connect / edit / remove a bucket (with verify and the CORS result), file browser (list and grid, breadcrumbs, sort, folders, multi-select), upload queue (drag and drop, folders, resume), download (single, folder as zip), rename, move (folder picker), delete to trash, trash view with restore and empty, bucket search, image/video/PDF/text preview in a side panel through presigned URLs.
3. **Sharing:** share dialog (expiry, copy link, stop sharing), "Shared" list, public `/s/{token}` page (file download, folder browse and zip), upload links (create, limits, list) and the public `/u/{token}` page.
4. **Teams:** teams list, team page (members, roles, invite code, join requests, shared buckets), join by code.
5. **Settings and admin:** profile, password, API keys (show once, read-only, expiry), webhooks (events, deliveries, redeliver, test, rotate secret), instance settings (sign-ups, domain with Check and CORS results, email with test, backup export/import), updates, health, activity log, storage stats.
6. **Public site:** `site/` with Astro + Starlight; v1's `content/docs` moved over and updated for v2; a landing page.

### Error and empty states (decided)

- 401 anywhere: clear the query cache and go to `/signin?next=…`.
- A presigned upload that fails with a CORS/network error: show "This bucket doesn't allow uploads from this address" with a button that runs `POST /buckets/{id}/cors`.
- Every list has an empty state that says what to do next (connect a bucket, upload, share).

## Testing

- Unit tests (Vitest) for the API client and upload queue (part splitting, resume, retry).
- End to end with Playwright against the real Go binary, Postgres and SeaweedFS (the same throwaway containers as Phase 1): set up admin → connect bucket → upload (small and multipart) → browse → rename/move → trash/restore → share → open the share signed out → upload through an upload link.
- Each slice is checked in the built-in browser before its commit.

## Left to the builder

- Component structure inside `features/`, styling details within the design language above, and which v1 components are worth porting rather than rewriting.
- Exact part size and concurrency for multipart (the server decides part size; the client follows it).
- Whether previews use a side panel or a dialog on small screens.

## Calls made without asking (check these)

- Vite + React for the app, Astro + Starlight only for the public site.
- Fonts bundled with the app (no Google Fonts at runtime).
- Theme follows the system setting until the user picks one.
- Hand-written API client now, OpenAPI later.
- Bun as package manager.
- URL scheme above (`/b/{id}` for buckets, `/s/` and `/u/` for public pages).
- Six slices, one commit each, foundation first; the public site last.
