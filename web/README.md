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
  ENCRYPTION_KEY=$(openssl rand -base64 32) PORT=58080 PUBLIC_URL=http://localhost:58080 \
  go run ./cmd/flexibuckets
  ```

For the files suite, use disposable Postgres and SeaweedFS instances. The suite
runs the foundation project first and signs in with its test admin account.
The following commands use Bash and Docker.

```sh
docker run --rm -d --name fb-v2-test-pg -p 127.0.0.1:55432:5432 -e POSTGRES_PASSWORD=test postgres:16-alpine
cat > /tmp/fb-s3.json <<'EOF'
{"identities":[{"name":"testadmin","credentials":[{"accessKey":"testadmin","secretKey":"testsecret"}],"actions":["Admin","Read","Write","List","Tagging"]}]}
EOF
docker run --rm -d --name fb-v2-test-s3 -p 127.0.0.1:58333:8333 \
  -v /tmp/fb-s3.json:/etc/s3.json:ro chrislusf/seaweedfs server -s3 -s3.config=/etc/s3.json
AWS_ACCESS_KEY_ID=testadmin AWS_SECRET_ACCESS_KEY=testsecret AWS_DEFAULT_REGION=us-east-1 \
  aws --endpoint-url http://localhost:58333 s3api create-bucket --bucket e2e
```

Build the UI, then start the server with `DATABASE_URL` set to
`postgres://postgres:test@localhost:55432/postgres?sslmode=disable`, a base64-encoded
32-byte `ENCRYPTION_KEY`, `PORT=58080`, and `PUBLIC_URL=http://localhost:58080`.
Run `bunx playwright test` from `web/`. If uploads report a CORS error, use
**Allow uploads** in the UI. Stop the test containers after the run with
`docker stop fb-v2-test-pg fb-v2-test-s3` and start fresh ones before rerunning.
