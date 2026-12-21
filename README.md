<a href="https://flexibuckets.com">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="logo.png">
    <img src="web/src/assets/logo.png" alt="FlexiBuckets" width="280">
  </picture>
</a>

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
3. Under **Environment Variables**, set `POSTGRES_PASSWORD`, `ENCRYPTION_KEY`, `PUBLIC_URL` (for example `https://files.example.com`) and `APP_VERSION` (for example `2.0.05`).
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

Before installing on a fresh Debian or Ubuntu server, point your domain's A record at the server's **public IPv4 address**. Check that `dig +short A files.example.com` returns that address, substituting your domain.

For a public EC2 instance, check the attached security group's inbound rules and the server firewall.

| Type | TCP port | Source | Purpose |
| --- | --- | --- | --- |
| HTTP | 80 | `0.0.0.0/0` | Let's Encrypt validation and redirects to HTTPS |
| HTTPS | 443 | `0.0.0.0/0` | Browser and API access |
| SSH (if used) | 22 | Your admin IP or trusted network | Server administration |

Keep port 80 open for renewals. Traefik reaches the app on port 3000 inside Docker. Leave ports 3000 and 5432 (PostgreSQL) closed to the internet.

Download the script in your home directory, then run it with `sudo`. Downloading to `/` as a regular user can cause `curl: (23)` because the directory isn't writable.

```bash
cd ~
curl -fsSL https://raw.githubusercontent.com/flexibuckets/flexibuckets/main/install.sh -o install.sh
sudo bash install.sh
```

No domain? The installer offers a free one made from the server's IP, such as `3-81-68-127.sslip.io` (also nip.io and traefik.me), with no DNS setup. With your own domain, enter the hostname alone (`files.example.com`). Either way, give a valid email for Let's Encrypt. The installer installs Docker if needed, clones FlexiBuckets into `/opt/flexibuckets`, generates secrets and starts PostgreSQL, FlexiBuckets and Traefik. Back up `.env` and `encryption_key.txt` from that directory securely.

Open `https://files.example.com` without `:3000`. The containers can start before the certificate is ready. If you see `NET::ERR_CERT_AUTHORITY_INVALID`, follow the [HTTPS troubleshooting steps](content/docs/configuration/ssl-tls.mdx) before signing in.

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

On the Docker install, admins can upgrade from **Settings › Health**, or turn on automatic upgrades there. A separate updater container backs up the database, installs the release and rolls back if it doesn't start. Installs from before 2.0.03 need a one-time manual step to get the updater; see [Keep Up to Date](content/docs/installation/updates.mdx).

To update by hand, or on Coolify and Dokploy:

1. Back up the database and keep your `ENCRYPTION_KEY`.
2. Set `APP_VERSION=2.0.05` in `.env` or your deployment settings. Keep the leading zero in the patch number.
3. Run `docker compose pull app && docker compose up -d --wait app` in the installation directory, or redeploy on Coolify or Dokploy. Migrations run automatically when the app starts. The Docker installer runs as root, so on that install use `sudo` for editing `.env` and for `docker compose`.

## Android app

Each [release](https://github.com/flexibuckets/flexibuckets/releases) includes a signed Android app, `flexibuckets-android-<version>.apk`. Install it with [Obtainium](https://obtainium.imranr.dev) to get updates automatically: in Obtainium, choose **Add app** and enter `https://github.com/flexibuckets/flexibuckets`. Or download the APK from the latest release and open it on the phone.

Pair the phone from **Settings → Devices** on the web. The app browses, previews, downloads and uploads files, and backs up phone folders. See the [mobile app guide](content/docs/guides/mobile-app.mdx).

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
- [Mobile app guide](content/docs/guides/mobile-app.mdx) and [Android build and phone test](mobile/TESTING_ANDROID.md)
- [License](LICENSE)

