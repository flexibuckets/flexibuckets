# FlexiBuckets web

React SPA served by the Go server from `server/web/ui/dist`.

- `bun run dev` serves on Vite and proxies `/api` to `http://localhost:3000`.
- `bun run build` type-checks and writes the bundle to `../server/web/ui/dist`.
- `bun run test` runs the unit tests (vitest).
- `bun run e2e` runs Playwright against a running binary at `http://localhost:58080`
  with a fresh, empty database (the setup test needs a new instance). Start it by hand;
  there is no `webServer` in the config. First time: `bunx playwright install chromium`.

  The suite needs an empty database and its tests run in order, so reset the database between runs.
  Build the UI and start the binary from the repo root (bash):

  ```sh
  (cd web && bun run build)
  cd server
  DATABASE_URL=postgres://user:pass@localhost:5432/flexibuckets_e2e \
  ENCRYPTION_KEY=$(openssl rand -hex 32) PORT=58080 PUBLIC_URL=http://localhost:58080 \
  go run ./cmd/flexibuckets
  ```
