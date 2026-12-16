# Web UI slice 1: Foundation. Implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** In a browser, a fresh FlexiBuckets v2 instance can be set up, signed into, signed out of and have its password reset. The pages are served by the Go binary in the Paper/Studio design.

**Architecture:**
- A Vite + React 19 SPA lives in `web/`. `bun run build` writes it into `server/web/ui/dist`, and the `server/web` package embeds `ui/` with `go:embed`.
- The Go root handler serves `/api/…` as today. Every other GET goes to the SPA handler, which:
  - serves files from `dist`
  - redirects v1 paths
  - returns `index.html` for unknown paths
  - adds a CSP header
- The SPA talks only to `/api/v2/*`, using a small typed `fetch` client. TanStack Router handles routes and TanStack Query caches server data.

**Tech stack:** React 19, TypeScript, Vite, Tailwind CSS v4, Radix primitives (shadcn style), lucide-react, sonner, TanStack Router (code-based routes), TanStack Query, Vitest + Testing Library, Bun, Go 1.26 stdlib `embed`/`net/http`.

**Spec:** `docs/superpowers/specs/2026-12-16-web-ui-design.md` (design mockup: `docs/superpowers/specs/design-final.html`)

## Global constraints

- No Node at runtime. The UI is static files embedded in the Go binary.
- `server/web/ui/dist` is build output and is ignored by git. `server/web/ui/.keep` is committed so `go:embed all:ui` always matches. Without a build, the handler serves a built-in "UI not built" page, so `go build` works on a clean clone and a UI build never dirties git.
- Fonts are bundled (`@fontsource-variable/fraunces`, `@fontsource-variable/nunito-sans`, `@fontsource-variable/jetbrains-mono`). Nothing is loaded from Google or any CDN at runtime.
- Themes are `paper` (light) and `studio` (dark). They are set as `data-theme` on `<html>`. The default follows `prefers-color-scheme`; once the user picks one, it is stored in `localStorage["fb-theme"]` and kept.
- Exact theme colours:
  - Paper: page `#fbf8f3`, sidebar `#f3ede3`, card `#fff`, line `#efe7da`, text `#2b2622`, text2 `#5c534b`, muted `#8a7f74`, accent `#c8553d`, on-accent `#fff`.
  - Studio: page `#0b0b0c`, sidebar `#0f0f11`, card `#141416`, line `#232327`, text `#ededed`, text2 `#a1a1a6`, muted `#7c7c82`, accent `#a3e635`, on-accent `#0b0b0c`.
- Tints (Paper / Studio): t1 `#fde7df/#b4432c` / `#2a1a14/#f0a58f`, t2 `#e3eedf/#3f6b33` / `#1a2e05/#a3e635`, t3 `#e2e8f5/#3a5590` / `#16202e/#8fb3f0`, t4 `#fbf0d2/#8a6410` / `#2b2410/#e9c46a`.
- Radii: 10px for controls, 12px for inputs and buttons, 16px for cards. Shadows appear only in Paper.
- Fraunces is used for page titles, section headings and the wordmark. Nunito Sans is used for everything else. JetBrains Mono is used for aligned numbers.
- Copy is in sentence case. Errors come from the server's `{"error": msg}`, shown as returned.
- URLs: `/setup`, `/signin`, `/register`, `/forgot-password`, `/reset-password#token=…`, `/` (app home).
- v1 redirects, all 301:
  - `/shared/{t}` → `/s/{t}`
  - `/shared/folder/{t}` → `/s/{t}`
  - `/upload/{t}` → `/u/{t}`
  - `/dashboard` and `/dashboard/…` → `/`
  - `/auth/signin` → `/signin`
- CSP for UI responses: `default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https: http:; media-src 'self' blob: https: http:; connect-src 'self' https: http:; font-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'`. Also `Referrer-Policy: same-origin`. API responses keep their current headers.
- Unsafe API calls send `Content-Type: application/json` (otherwise 415) and `credentials: "same-origin"`. The browser sets `Origin` on its own.
- A 401 from any call except `GET /auth/me` and `POST /auth/login` clears the query cache and goes to `/signin?next=<current path>`.
- Package manager: Bun (`bun install`, `bun run …`). Commit `web/bun.lock`.

## Review focus

1. **Deep link on first load or refresh** (for example `/b/x?folder=y` or `/reset-password#token=…`) must return `index.html` with status 200, not a 404. The hash token must survive. *Test: Task 1, `TestSPAFallback`.*
2. **API paths that don't exist** (`/api/v2/nope`, `/api/whatever`) must still return a JSON 404 and never `index.html`. A broken client would otherwise parse HTML as JSON. *Test: Task 1, `TestAPINotSwallowed`.*
3. **A signed-in user opening `/signin` or `/setup`**, and a signed-out user opening `/`, must be redirected (to `/`, and to `/signin?next=/` respectively). Once setup is done, `/setup` must go to `/signin`. Without this, people land on dead screens. *Test: Task 4, `guards.test.tsx`.*
4. **The `next` parameter after sign-in** must be followed only when it is a same-site path starting with a single `/`, and never `//evil.com` or `https://…`. An open redirect on the sign-in page is a phishing aid. *Test: Task 4, `safeNext` cases.*
5. **Missing or empty reset token**: `/reset-password` with no `#token=` must show "This reset link is incomplete" and a link to `/forgot-password`, without calling the API. The server's `invalid_token` code must show its message plus the same link. *Test: Task 5, `reset.test.tsx`.*

---

## File structure

```
.gitignore                         + web/node_modules, server/web/ui/dist/
server/web/embed.go                package web: //go:embed all:ui; Handler() http.Handler
server/web/embed_test.go
server/web/ui/.keep                committed so the embed pattern always matches
server/internal/server/server.go   route non-/api GETs to the UI handler
server/internal/server/ui_test.go
server/cmd/flexibuckets/main.go    pass web.Handler into Deps
web/package.json, bun.lock, tsconfig.json, vite.config.ts, index.html
web/src/main.tsx                   mounts QueryClientProvider + RouterProvider + Toaster
web/src/styles.css                 tailwind import, fonts, theme variables, @theme mapping
web/src/lib/theme.ts               theme read/apply/toggle
web/src/lib/format.ts              formatBytes (used by the storage bar)
web/src/api/client.ts              api<T>(), ApiError
web/src/api/auth.ts                auth endpoints + types
web/src/api/buckets.ts             listBuckets + type (sidebar only)
web/src/api/stats.ts               getStats + type (storage bar)
web/src/components/ui/*.tsx        button, input, label, field, card, dropdown-menu, avatar, separator, logo
web/src/components/auth-layout.tsx centred card layout for auth screens
web/src/features/shell/*.tsx       app-shell, sidebar, topbar, storage-bar, theme-toggle, user-menu
web/src/features/auth/*.tsx        setup, signin, register, forgot, reset screens
web/src/features/home/home.tsx     placeholder home ("Connect your first bucket" until slice 2)
web/src/routes.tsx                 route tree, guards, safeNext
web/src/test/setup.ts              Testing Library + fetch mock helpers
web/e2e/foundation.spec.ts         Playwright against the real binary
```

---

### Task 1: Go serves the embedded UI, fallback, redirects, CSP

**Files:**
- Create: `server/web/embed.go`, `server/web/embed_test.go`, `server/web/ui/.keep`
- Modify: `server/internal/server/server.go` (Deps gets `UI http.Handler`; replace nothing in the API section)
- Create: `server/internal/server/ui_test.go`
- Modify: `server/cmd/flexibuckets/main.go` (pass `UI: web.Handler()`)
- Modify: `.gitignore`

**Interfaces:**
- Produces:
  - `web.Handler() http.Handler` serves the embedded `ui/dist`, or the "UI not built" page when it has no `index.html`.
  - `web.HandlerFS(fsys fs.FS) http.Handler` is the same handler over any FS (used by tests).
  - `server.Deps.UI http.Handler`.

- [ ] **Step 1: Write failing tests in `server/web/embed_test.go`**

Use an `fstest.MapFS` holding `index.html` ("<html>app</html>"), `assets/app-abc123.js` and `favicon.svg`. Cases:

```go
// TestSPAFallback
get("/")                      -> 200, body "<html>app</html>", Cache-Control "no-cache", CSP header == cspValue
get("/b/x?folder=y")          -> 200, body "<html>app</html>"
get("/reset-password")        -> 200, index
get("/assets/app-abc123.js")  -> 200, Cache-Control "public, max-age=31536000, immutable", Content-Type starts "text/javascript"
get("/favicon.svg")           -> 200, Cache-Control "no-cache"
get("/assets/missing.js")     -> 404 (missing asset files are not answered with index.html)
head("/")                     -> 200
post("/")                     -> 405
// TestNotBuilt: HandlerFS(fstest.MapFS{}) -> GET "/" 200, body contains "UI not built"; GET "/assets/x.js" -> 404
// TestRedirects (status 301, Location):
"/shared/abc" -> "/s/abc"; "/shared/folder/abc" -> "/s/abc"; "/upload/abc" -> "/u/abc"
"/dashboard" -> "/"; "/dashboard/buckets/1" -> "/"; "/auth/signin" -> "/signin"
"/shared/abc?x=1" -> "/s/abc"  (query dropped)
```

- [ ] **Step 2: Run them to make sure they fail**

Run: `cd server && go test ./web/`
Expected: FAIL. `HandlerFS` is undefined.

- [ ] **Step 3: Implement `server/web/embed.go`**

- Embed with `//go:embed all:ui`, then `fs.Sub(ui, "ui/dist")`. If there is no `index.html`, serve the inline placeholder ("UI not built. Run `bun run build` in web/.") in its place.
- `HandlerFS` handles only GET and HEAD; any other method gets 405.
- Redirects are checked first.
- Paths under `/assets/` are served from the FS or answered with 404.
- Any other path is served if it exists as a file. Otherwise `index.html` is served.
- `index.html` and non-hashed files get `Cache-Control: no-cache`.
- The CSP (exact value from Global Constraints) and `Referrer-Policy: same-origin` are set on every response.
- Use `http.ServeFileFS`.

`.gitignore` additions:

```
web/node_modules/
server/web/ui/dist/
```

- [ ] **Step 4: Write a failing test in `server/internal/server/ui_test.go`**

`TestAPINotSwallowed`: build `server.New(Deps{Auth: …, UI: stubUI})`, reusing the test helper the package already uses to build an auth handler. `stubUI` writes "UI". Assert:
- `GET /api/v2/nope` → 404, JSON `{"error":"Not found"}`
- `GET /api/whatever` → 404 JSON
- `GET /b/x` → body "UI"
- `GET /` → body "UI"

- [ ] **Step 5: Wire up `server.go`**

- Add the field `UI http.Handler` to `Deps`.
- After the `/api/` catch-all, add `if d.UI != nil { mux.Handle("/", d.UI) }`.
- The existing `securityHeaders` stays. `X-Frame-Options` and the UI's CSP do not conflict.
- In `main.go`, pass `UI: web.Handler()`.

- [ ] **Step 6: Run the Go tests**

Run: `cd server && go vet ./... && go test ./web/ ./internal/server/ -run 'SPA|Redirect|APINot' -v`
Expected: PASS. Also run the full suite against the test Postgres. Set `FB_TEST_DATABASE_URL` and `DATABASE_URL` explicitly to `localhost:55432`; never use `.env`.

- [ ] **Step 7: Commit**: `feat(v2): serve the embedded web UI with SPA fallback, v1 redirects and CSP`

---

### Task 2: Scaffold, themes, fonts, UI kit

**Files:** `web/package.json`, `web/tsconfig.json`, `web/vite.config.ts`, `web/index.html`, `web/src/main.tsx`, `web/src/styles.css`, `web/src/lib/theme.ts`, `web/src/lib/theme.test.ts`, `web/src/components/ui/{button,input,label,field,card,dropdown-menu,avatar,separator,logo}.tsx`, `web/src/test/setup.ts`

**Interfaces:**
- Produces:
  - `type Theme = "paper" | "studio"`
  - `getTheme(): Theme`, which reads `localStorage["fb-theme"]` and otherwise falls back to `matchMedia("(prefers-color-scheme: dark)")` (true → studio)
  - `applyTheme(t: Theme): void`, which sets `document.documentElement.dataset.theme`
  - `setTheme(t: Theme): void`, which stores the choice and applies it
  - `useTheme(): [Theme, (t: Theme) => void]`
  - UI kit:
    - `Button` with variants `primary | secondary | ghost | danger` and sizes `md | sm | icon`
    - `Input`, `Label`
    - `Field({label, error, children})`, which renders the error in `text-danger` with `role="alert"`
    - `Card`
    - `DropdownMenu*` (Radix)
    - `Avatar({name})`, which shows initials
    - `Separator`
    - `Logo`, the bucket mark plus the "FlexiBuckets" wordmark in Fraunces

Scripts in `package.json`: `dev` (vite), `build` (`tsc -b && vite build`), `test` (vitest run), `e2e` (playwright test).

Vite config:
- `build.outDir: "../server/web/ui/dist"`, `emptyOutDir: true`
- `server.proxy: { "/api": "http://localhost:8080" }`. The proxy must set the `Origin` header to the target, or the server's Origin check rejects cookie POSTs in dev. Use `changeOrigin: true` and rewrite `origin` in `configure`.
- Vitest: `environment: "jsdom"`, `setupFiles: "src/test/setup.ts"`

- [ ] **Step 1: Scaffold and install**

```bash
cd web && bun add react react-dom @tanstack/react-router @tanstack/react-query @radix-ui/react-dropdown-menu @radix-ui/react-label @radix-ui/react-slot @radix-ui/react-avatar @radix-ui/react-separator class-variance-authority clsx tailwind-merge lucide-react sonner @fontsource-variable/fraunces @fontsource-variable/nunito-sans @fontsource-variable/jetbrains-mono
bun add -d typescript vite @vitejs/plugin-react tailwindcss @tailwindcss/vite @types/react @types/react-dom vitest jsdom @testing-library/react @testing-library/user-event @testing-library/jest-dom @playwright/test
```

Before writing config, check the current Tailwind v4 Vite plugin and TanStack Router code-based-route APIs in Context7.

- [ ] **Step 2: Write a failing test `web/src/lib/theme.test.ts`**

```ts
it("follows the system when nothing is stored", () => { mockMatchMedia(true); expect(getTheme()).toBe("studio"); mockMatchMedia(false); expect(getTheme()).toBe("paper"); });
it("a stored choice wins", () => { mockMatchMedia(true); localStorage.setItem("fb-theme", "paper"); expect(getTheme()).toBe("paper"); });
it("ignores junk in storage", () => { localStorage.setItem("fb-theme", "neon"); mockMatchMedia(false); expect(getTheme()).toBe("paper"); });
it("setTheme stores and applies", () => { setTheme("studio"); expect(localStorage.getItem("fb-theme")).toBe("studio"); expect(document.documentElement.dataset.theme).toBe("studio"); });
```

Run: `bun run test`. Expected: FAIL (module missing).

- [ ] **Step 3: Implement `theme.ts`, `styles.css` and the UI kit**

`styles.css`:
- `@import "tailwindcss";` and the three fontsource imports.
- `:root, [data-theme=paper] { --bg … }` and `[data-theme=studio] { … }`, with the exact colours from Global Constraints. Variable names: `--bg --side --card --line --line2 --text --text2 --muted --accent --on-accent --track --t1b --t1 … --t4 --danger`. Use danger `#b42318` in Paper and `#f97066` in Studio.
- `@theme inline` maps each variable to a Tailwind colour (`bg`, `side`, `card`, `line`, `fg`, `fg2`, `muted`, `accent`, `on-accent`, `danger`). It also sets the fonts `--font-serif: "Fraunces Variable"`, `--font-sans: "Nunito Sans Variable"` and `--font-mono: "JetBrains Mono Variable"`, and the radii `--radius-ctl: 10px`, `--radius-field: 12px` and `--radius-card: 16px`.

`index.html` has no inline script, because the CSP forbids one. `main.tsx` calls `applyTheme(getTheme())` before rendering. To avoid a white flash before that runs, `styles.css` sets the Studio colours inside `@media (prefers-color-scheme: dark) { :root:not([data-theme]) { … } }` and sets `color-scheme` per theme.

Copy the button, dropdown and avatar structure from v1 `src/components/ui`, restyled with the classes above. Do not copy v1's colours.

- [ ] **Step 4: Run tests and build**

Run: `bun run test && bun run build`
Expected: tests PASS, `server/web/ui/dist/index.html` plus `assets/*` exist, and `git status` shows nothing under `server/web/`.

- [ ] **Step 5: Commit**: `feat(web): scaffold the v2 web app with Paper and Studio themes`

---

### Task 3: API client and auth, buckets and stats modules

**Files:** `web/src/api/client.ts`, `web/src/api/client.test.ts`, `web/src/api/auth.ts`, `web/src/api/buckets.ts`, `web/src/api/stats.ts`

**Interfaces:**
- Produces:
  - Client:
    - `class ApiError extends Error { status: number; code?: string }`
    - `api<T>(path: string, init?: { method?: string; body?: unknown; signal?: AbortSignal }): Promise<T>`. `path` is relative to `/api/v2`. A 204 resolves `undefined`.
    - `setUnauthorizedHandler(fn: () => void): void`
  - `auth.ts`:
    - `type User = { id: string; email: string; name?: string; image?: string; isAdmin: boolean }`
    - `type SetupState = { needsSetup: boolean; signupsAllowed: boolean; passwordReset: boolean }`
    - Functions:
      - `getSetup(): Promise<SetupState>` (GET `/auth/setup`)
      - `me(): Promise<User | null>` (GET `/auth/me`; 401 → `null`, without calling the unauthorized handler)
      - `login(email, password): Promise<User>` (POST `/auth/login` → `.user`)
      - `register(email, password, name): Promise<User>` (POST `/auth/register` → `.user`; the first user becomes admin, which is how setup works)
      - `logout(): Promise<void>` (POST `/auth/logout`)
      - `forgotPassword(email): Promise<void>` (POST `/auth/password/forgot`, 202)
      - `resetPassword(token, password): Promise<void>` (POST `/auth/password/reset`, 204)
  - `buckets.ts`:
    - `type Bucket = { id: string; name: string; bucket: string; endpoint: string; region: string; provider?: string; access: { role: "owner" | "team"; permission: string }; team: { id: string; name: string } | null }`
    - `listBuckets(): Promise<Bucket[]>` (GET `/buckets` → `.buckets`)
  - `stats.ts`: `getStats()` (GET `/stats`). Read the response type from `server/internal/stats/stats.go` and mirror the JSON field names exactly.
  - `queryKeys = { me: ["me"], setup: ["setup"], buckets: ["buckets"], stats: ["stats"] } as const`, in `client.ts`.

- [ ] **Step 1: Write failing tests `client.test.ts`** (mock `fetch`)

```ts
it("sends JSON with same-origin credentials", …)   // method POST, headers["Content-Type"]=="application/json", credentials "same-origin", body JSON.stringify(input)
it("GET sends no body and no content-type", …)
it("throws ApiError with server message and code", …) // 400 {"error":"bad","code":"invalid_token"} -> ApiError{status:400,message:"bad",code:"invalid_token"}
it("falls back to a generic message for non-JSON errors", …) // 502 text/html -> message "Something went wrong (502)"
it("204 resolves undefined", …)
it("401 calls the unauthorized handler once and rejects", …)
it("me() returns null on 401 without calling the handler", …)
it("login() 401 does not call the handler", …) // wrong password must not bounce the sign-in page
```

Run: `bun run test`. Expected: FAIL.

- [ ] **Step 2: Implement the client and the modules**

`login` and `me` pass a private `{ skipUnauthorized: true }` option.

- [ ] **Step 3: Run the tests**: `bun run test`. Expected: PASS.

- [ ] **Step 4: Commit**: `feat(web): typed API client with auth, bucket and stats calls`

---

### Task 4: Router, guards and app shell

**Files:** `web/src/routes.tsx`, `web/src/routes.test.tsx` (guards), `web/src/main.tsx`, `web/src/features/shell/{app-shell,sidebar,topbar,storage-bar,theme-toggle,user-menu}.tsx`, `web/src/features/home/home.tsx`, `web/src/lib/format.ts`, `web/src/lib/format.test.ts`

**Interfaces:**
- Consumes: Task 2 (UI kit, theme) and Task 3 (`me`, `getSetup`, `listBuckets`, `getStats`, `logout`, `queryKeys`, `setUnauthorizedHandler`).
- Produces:
  - `safeNext(raw: unknown): string`
  - `formatBytes(n: number): string`
  - Router context: `{ queryClient: QueryClient }`
  - Two layout routes:
    - `publicLayout` holds the auth screens. Its `beforeLoad` redirects a signed-in user to `/`.
    - `appLayout` holds the app shell. Its `beforeLoad` redirects to `/setup` if `needsSetup`, otherwise to `/signin?next=` when there is no user.
  - Both layouts load `me` and `setup` with `queryClient.ensureQueryData`.
  - Route ids/paths: `/`, `/setup`, `/signin` (search `{ next?: string }`), `/register`, `/forgot-password`, `/reset-password`.

`safeNext` returns `raw` only when it is a string that starts with `/`, does not start with `//` or `/\`, and contains no `:` before its first `/`. Otherwise it returns `"/"`.

`formatBytes` uses 1024 steps with labels `B KB MB GB TB`, one decimal place under 10 and none at or above 10:

```ts
formatBytes(0) === "0 B"; formatBytes(1536) === "1.5 KB"; formatBytes(38.2 * 1024 ** 3) === "38 GB"; formatBytes(4.2 * 1024 ** 2) === "4.2 MB"
```

Shell layout, matching `design-final.html`:
- **Sidebar** (240px, `bg-side`):
  - `Logo`
  - nav: Files `/`, Shared, Upload links, Teams, Trash. The last four link to routes that come in later slices; render them as links to `/shared`, `/upload-links`, `/teams` and `/` for now, with `aria-disabled` and a "Coming soon" title, so the layout is final.
  - a "Buckets" section listing `listBuckets()` names (empty: a muted "No buckets yet")
  - Settings
  - **StorageBar** pinned to the bottom (`mt-auto`, top hairline), in mono: "{formatBytes(total)} · {files} files" with a 4px bar. With no limit known, the bar shows the share of the largest bucket. If `getStats` fails, the bar is hidden without an error toast.
- **Topbar**: a search input (placeholder "Find a file, folder or person", not wired up until slice 2), the New folder and Upload buttons (shown but inert, with title "Connect a bucket first" when there are no buckets), ThemeToggle (moon in Paper, sun in Studio, with `aria-label` "Switch to dark theme" or "Switch to light theme"), and UserMenu (Avatar, then name, email and "Sign out").
  - Sign out calls `logout()`, clears the query cache and navigates to `/signin`.
- **Home**: a Fraunces title "Your files" and an empty state card reading "Connect your first bucket" with the line "Add an S3-compatible bucket (R2, B2, MinIO, AWS…) and your files show up here." There is no button yet; slice 2 adds it.
- At narrow widths (<860px) the sidebar is hidden and a menu button in the topbar opens it as an overlay panel.

- [ ] **Step 1: Write failing tests**

`format.test.ts` covers the cases above. `routes.test.tsx` renders the router with a memory history and a mocked `fetch`:

```ts
it("signed-out user on / goes to /signin?next=%2F")
it("needsSetup sends / and /signin to /setup")
it("setup done: /setup goes to /signin")
it("signed-in user on /signin goes to /")
it("signed-in user on / sees the shell with bucket names and the storage text")  // "photos-r2", /38 GB · 12,408 files/
it("safeNext", () => { expect(safeNext("/b/1?folder=2")).toBe("/b/1?folder=2"); for (const bad of ["//evil.com","/\\evil.com","https://evil.com","javascript:alert(1)","", 5, undefined]) expect(safeNext(bad)).toBe("/"); })
it("theme toggle flips data-theme and its label")
```

Run: `bun run test`. Expected: FAIL.

- [ ] **Step 2: Implement the routes, shell and home**

In `main.tsx`:
- Create the `QueryClient` with `retry: (n, e) => !(e instanceof ApiError && e.status < 500) && n < 2`.
- Register `setUnauthorizedHandler(() => { qc.clear(); router.navigate({ to: "/signin", search: { next: location.pathname + location.search } }) })`.
- Render `<Toaster />` from sonner, themed to match the current theme.

- [ ] **Step 3: Run the tests**: `bun run test`. Expected: PASS.

- [ ] **Step 4: Commit**: `feat(web): router with auth guards and the Paper layout app shell`

---

### Task 5: Auth screens

**Files:** `web/src/components/auth-layout.tsx`, `web/src/features/auth/{setup,signin,register,forgot,reset}.tsx`, `web/src/features/auth/auth.test.tsx`, `web/src/routes.tsx` (attach components)

**Interfaces:**
- Consumes: Task 3 (`register`, `login`, `forgotPassword`, `resetPassword`, `getSetup`, `ApiError`, `queryKeys`), Task 4 (`safeNext`, routes), Task 2 (`Field`, `Input`, `Button`, `Card`, `Logo`).

`AuthLayout({title, subtitle, children, footer})`: `Logo` at the top, a centred 400px `Card`, the title in Fraunces at 28px, and a small `ThemeToggle` in the corner.

| Screen | Fields | On submit | Copy |
|---|---|---|---|
| Setup `/setup` | name, email, password | `register(...)`, then set query `me`, invalidate `setup`, go to `/` | Title "Set up FlexiBuckets"; subtitle "Create the admin account for this server."; button "Create admin account" |
| Sign in `/signin` | email, password | `login`, then set `me` and navigate to `safeNext(search.next)` | Title "Welcome back"; button "Sign in"; links "Forgot password?" (only if `setup.passwordReset`) and "Create an account" (only if `setup.signupsAllowed`) |
| Register `/register` | name, email, password | `register`, then go to `/`. If `!signupsAllowed`, show "Sign-ups are turned off on this server. Ask the admin for an account." with no form | Title "Create your account" |
| Forgot `/forgot-password` | email | `forgotPassword`; always show "If an account exists for that email, a reset link is on its way." | Title "Reset your password" |
| Reset `/reset-password` | new password, confirm | token from `location.hash` (`#token=`); `resetPassword`, then toast "Password changed. Sign in with your new password." and go to `/signin` | Title "Choose a new password" |

Rules:
- Client-side checks run only for an empty email or password, a password under 8 characters ("Use at least 8 characters"), and confirm ≠ password ("Passwords don't match"). Everything else comes from the server message.
- A field error appears under its field. A server error appears above the button with `role="alert"`.
- The submit button shows a spinner and stays enabled. A second submit while one is pending is ignored.
- The password inputs use `autocomplete="new-password"` on setup, register and reset, and `current-password` on sign-in.
- After the reset token is read, the hash is removed from the URL with `history.replaceState` so the token does not stay in history.

- [ ] **Step 1: Write failing tests `auth.test.tsx`**

```ts
it("setup creates the admin and lands on /")
it("sign in shows the server's 'Invalid email or password' and stays")
it("sign in follows a safe next and ignores //evil.com")
it("register shows the sign-ups-off message when signupsAllowed is false")
it("forgot shows the same confirmation for any email")
it("reset without token shows 'This reset link is incomplete' and never calls the API")
it("reset with invalid_token shows the server message and a link to /forgot-password")
it("reset success toasts and goes to /signin, and the hash is cleared")
it("password under 8 characters is caught before calling the API")
```

Run: `bun run test`. Expected: FAIL.

- [ ] **Step 2: Implement the screens and hook them to the routes**

- [ ] **Step 3: Run the tests**: `bun run test`. Expected: PASS.

- [ ] **Step 4: Commit**: `feat(web): setup, sign-in, register and password reset screens`

---

### Task 6: End to end against the real binary, then check in the browser

**Files:** `web/playwright.config.ts`, `web/e2e/foundation.spec.ts`, `web/README.md` (dev and build commands, a few lines)

The config's `webServer` is not used; the server is started by hand as below. `baseURL` is `http://localhost:58080`.

- [ ] **Step 1: Build and start**

```bash
cd web && bun run build
docker run -d --rm --name fb-v2-test-pg -e POSTGRES_PASSWORD=test -p 55432:5432 postgres:16-alpine
cd ../server && go build -o $SCRATCH/fb.exe ./cmd/flexibuckets
DATABASE_URL='postgres://postgres:test@localhost:55432/postgres?sslmode=disable' ENCRYPTION_KEY=<base64 of 32 'k'> PORT=58080 PUBLIC_URL=http://localhost:58080 $SCRATCH/fb.exe   # background
```

- [ ] **Step 2: Write `foundation.spec.ts`**

```ts
test("fresh instance: setup -> shell -> sign out -> sign in", async ({ page }) => {
  await page.goto("/");                                   // redirected
  await expect(page).toHaveURL(/\/setup$/);
  // fill name/email/password, click "Create admin account"
  await expect(page.getByText("Connect your first bucket")).toBeVisible();
  await page.reload(); await expect(page.getByText("Connect your first bucket")).toBeVisible(); // cookie session survives
  // theme toggle: data-theme flips and survives reload
  // user menu -> Sign out -> /signin
  // wrong password -> "Invalid email or password"
  // right password -> shell
});
test("deep link and v1 redirect", async ({ page, request }) => {
  const r = await request.get("/dashboard/anything", { maxRedirects: 0 }); expect(r.status()).toBe(301); expect(r.headers().location).toBe("/");
  const api = await request.get("/api/v2/nope"); expect(api.status()).toBe(404); expect(await api.json()).toEqual({ error: "Not found" });
  await page.goto("/b/whatever?folder=1"); await expect(page).toHaveURL(/\/signin\?next=/);
});
test("no console errors and no CSP violations on sign-in", …) // collect page.on("console") errors; expect none
```

- [ ] **Step 3: Run it**: `bunx playwright install chromium && bun run e2e`. Expected: 3 passed.

- [ ] **Step 4: Check by eye in the built-in browser** at `http://localhost:58080`:
  - Paper and Studio both look like `design-final.html`.
  - The storage bar sits at the bottom of the sidebar.
  - Fonts load from `/assets` and not from Google (check the network list).
  - At narrow widths the sidebar collapses.

- [ ] **Step 5: Stop only what was started** (`docker stop fb-v2-test-pg` and the server process). Then commit: `test(web): end-to-end check of setup and sign-in against the binary`

---

## Self-review notes

- **Spec coverage for slice 1:**

  | Requirement | Task |
  |---|---|
  | Scaffold | 2 |
  | Theme | 2 |
  | UI kit | 2 |
  | API client | 3 |
  | Router | 4 |
  | App shell (sidebar sections, storage bar, top bar, user menu) | 4 |
  | Auth screens | 5 |
  | Go embedding, fallback, redirects, CSP and headers | 1 |
  | Rule: a 401 goes to sign-in | 3, 4 |
  | "Done when a fresh instance can be set up and signed into" | 6 |

  Search, uploads and the bucket pages are slice 2. The shell shows them, but they are inert.
- **Types:** `queryKeys`, `safeNext`, `ApiError` and `User` are defined once (Tasks 3 and 4) and used with the same names in Tasks 4–6.
