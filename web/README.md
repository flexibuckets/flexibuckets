# FlexiBuckets web

React SPA served by the Go server from `server/web/ui/dist`.

- `bun run dev` serves on Vite and proxies `/api` to `http://localhost:3000`.
- `bun run build` type-checks and writes the bundle to `../server/web/ui/dist`.
- `bun run test` runs the unit tests (vitest).
- `bun run e2e` runs Playwright against a running binary at `http://localhost:58080`
  with a fresh, empty database (the setup test needs a new instance). Start it by hand;
  there is no `webServer` in the config. First time: `bunx playwright install chromium`.
