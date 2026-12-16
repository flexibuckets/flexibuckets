# Instance web app

The React and Vite app is embedded in the Go server. Build it before compiling the server.

```bash
bun install --frozen-lockfile
bun run test
bun run build
```

For development, run the Go server on port 3000 and `bun run dev` here. Vite proxies API requests to the server.

## Browser tests

From the repository root, install Go, Bun, Docker Compose and Playwright’s Chromium browser, then run

```bash
cd web && bunx playwright install chromium && cd ..
bash scripts/test/e2e.sh
```

The script starts an isolated PostgreSQL and SeaweedFS instance on ports 55432 and 58333, builds the app, and runs Playwright against port 58080. These ports must be free. It removes only its own containers and volumes afterward.
