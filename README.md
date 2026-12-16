# FlexiBuckets

FlexiBuckets is a self-hosted workspace for browsing, organizing and sharing files in S3-compatible buckets. File transfers go directly between clients and S3 through presigned URLs. PostgreSQL stores metadata and encrypted connection credentials.

## Hosting

Every option runs two things: the FlexiBuckets container (a single Go binary that serves the web app on port 3000) and PostgreSQL. Your files stay in your own S3-compatible buckets.

**You need:**
- a server with Docker. 1 vCPU and 1 GB of RAM is plenty: the app idles at about 20 MB.
- a domain pointing at the server, with ports 80 and 443 open (for a public instance).
- two secrets, generated once:

  ```bash
  openssl rand -hex 32     # POSTGRES_PASSWORD
  openssl rand -base64 32  # ENCRYPTION_KEY
  ```

**Back up `ENCRYPTION_KEY` together with your database.** Without it, the stored bucket credentials can't be read.

After any install, open your URL, create the first account (it becomes the admin), and connect a bucket. If uploads fail, the bucket's CORS settings must allow your `PUBLIC_URL`. FlexiBuckets sets them automatically where the provider allows it.

### Coolify

1. **New → Git source**: pick this repository and branch.
2. Set the build strategy to **Compose**, **Base Directory** to `/`, and **Docker Compose Location** to `/docker-compose.platform.yml`.
3. Under **Environment Variables**, set `POSTGRES_PASSWORD`, `ENCRYPTION_KEY`, `PUBLIC_URL` (for example `https://files.example.com`) and `APP_VERSION` (for example `2.0.01`).
4. Under **Domains**, give the `app` service `https://files.example.com:3000`. The `:3000` tells Coolify which container port to use; visitors still use 443.
5. Click **Deploy**.

The full guide is in [content/docs/installation/coolify.mdx](content/docs/installation/coolify.mdx).

### Dokploy

1. Create a project, then add a **Compose** service of type **Docker Compose**.
2. Choose this repository and branch, and set **Compose Path** to `./docker-compose.platform.yml`.
3. Under **Environment**, set the same four variables as for Coolify: `POSTGRES_PASSWORD`, `ENCRYPTION_KEY`, `PUBLIC_URL` and `APP_VERSION`.
4. Under **Domains**, add your domain for the `app` service, with path `/`, container port `3000`, HTTPS on, and the Let's Encrypt certificate.
5. Deploy. If you change the domain later, redeploy.

The full guide is in [content/docs/installation/dokploy.mdx](content/docs/installation/dokploy.mdx).

### Any Linux server (Docker, with automatic HTTPS)

On a fresh Debian or Ubuntu server, run the installer as root:

```bash
curl -fsSL https://raw.githubusercontent.com/flexibuckets/flexibuckets/main/install.sh -o install.sh
sudo bash install.sh
```

The installer:
1. asks for your domain and an email address for Let's Encrypt;
2. installs Docker if it's missing;
3. clones FlexiBuckets into `/opt/flexibuckets`;
4. writes `.env` there with generated secrets;
5. starts PostgreSQL, FlexiBuckets and Traefik (which handles HTTPS) using `docker-compose.yml`.

Copy `/opt/flexibuckets/.env` somewhere safe.

To do the same by hand:
1. Create `.env` with `DOMAIN`, `ACME_EMAIL`, `POSTGRES_PASSWORD`, `ENCRYPTION_KEY` and `DATABASE_URL=postgresql://postgres:<password>@db:5432/flexibuckets`.
2. Run `docker compose up -d`.

### Any server behind your own reverse proxy

If the server already runs nginx, Caddy or Traefik, use `docker-compose.platform.yml`. It starts only PostgreSQL and the app, and exposes port 3000 to the Compose network.

1. Set `POSTGRES_PASSWORD`, `ENCRYPTION_KEY` and `PUBLIC_URL` in `.env`.
2. Publish port 3000 to localhost: add `ports: ["127.0.0.1:3000:3000"]` to the `app` service.
3. Run `docker compose -f docker-compose.platform.yml up -d`.
4. Point your proxy at `127.0.0.1:3000`. For example, with Caddy:

   ```
   files.example.com {
       reverse_proxy 127.0.0.1:3000
   }
   ```

Your proxy must keep the `Host` header and send `X-Forwarded-Proto`. The platform file already sets `TRUST_PROXY=true`, so the app reads those headers.

### Without Docker

[Build from source](#build-from-source). Then run the binary with these variables set:
- `DATABASE_URL`, pointing at PostgreSQL 16 or newer;
- `ENCRYPTION_KEY`;
- `PUBLIC_URL`;
- `PORT`, which defaults to 3000.

Put it under systemd or a similar service manager, behind a TLS proxy. Migrations run on startup.

### On your own computer

To try it locally, install Docker Desktop or Docker Engine and run one of these:
- Linux or macOS: `bash self-host-install.sh`
- Windows: `powershell -ExecutionPolicy Bypass -File self-host-install.ps1`

To set it up by hand instead:
1. Copy `.env.local.example` to `.env` and set the secrets.
2. Run `docker compose -f docker-compose.local.yml --profile fullstack up -d --wait`.

**Already running v1?** Follow the [v2 upgrade guide](docs/upgrade-v2.md). Keep your existing database and encryption key.

### Updating

1. Back up the database and keep your `ENCRYPTION_KEY`.
2. Set `APP_VERSION=2.0.01` in `.env` or your deployment settings. Keep the leading zero in the patch number.
3. Run `docker compose pull app && docker compose up -d --wait app` in the installation directory, or redeploy on Coolify or Dokploy. Migrations run automatically when the app starts.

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
- [Releases and deployment workflows](docs/releases.md)
- [Roadmap](docs/v2-plan.md)
- [Desktop backup build and usage](desktop/README.md)
- [License](LICENSE)

