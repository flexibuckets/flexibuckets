# FlexiBuckets

FlexiBuckets is a self-hosted workspace for browsing, organizing and sharing files in S3-compatible buckets. File transfers go directly between clients and S3 through presigned URLs. PostgreSQL stores metadata and encrypted connection credentials.

## Install

For a fresh local installation with Docker Desktop or Docker Engine, clone the repository and run `bash self-host-install.sh` on Linux or macOS, or `powershell -ExecutionPolicy Bypass -File self-host-install.ps1` on Windows.

For a fresh Linux server with a public domain and TLS, run `install.sh` as root. The installer configures Docker Compose, PostgreSQL and Traefik. Back up the generated encryption key and environment file securely.

**Already running v1?** Follow the [v2 upgrade guide](docs/upgrade-v2.md). Keep the existing database and encryption key.

## Run with Compose

Copy `.env.local.example` to `.env` and set a strong database password and a base64-encoded 32-byte `ENCRYPTION_KEY`. Use `docker compose -f docker-compose.local.yml --profile fullstack up -d --wait` for the bundled database. For an external PostgreSQL instance, set `DATABASE_URL` and omit the profile. Open the configured local URL and create the first admin account.

## Build from source

The instance uses Go, React and Vite. The independent public website uses Astro and Starlight.

```bash
cd web
bun install --frozen-lockfile
bun run build
cd ../server
go test ./...
go build -o flexibuckets ./cmd/flexibuckets
```

Run the binary with `DATABASE_URL`, `ENCRYPTION_KEY` and `PUBLIC_URL` set. Migrations run on startup. For the public site, run `bun install --frozen-lockfile` and `bun run build` in `site/`. The docs site (Astro Starlight, content in `content/docs/`) deploys to Vercel: create a Vercel project from this repository, set its **Root Directory** to `site`, and leave “Include files outside the root directory” on, since the pages are read from `content/docs/`. Build settings come from `site/vercel.json`.

## More information

- [Installation and configuration](content/docs/getting-started/quick-start.mdx)
- [Coolify](content/docs/installation/coolify.mdx) and [Dokploy](content/docs/installation/dokploy.mdx) deployment guides
- [Upgrade from v1](docs/upgrade-v2.md)
- [Roadmap](docs/v2-plan.md)
- [Desktop backup build and usage](desktop/README.md)
- [License](LICENSE)

