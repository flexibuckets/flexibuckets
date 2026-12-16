#!/bin/bash
# Install a new server-mode instance with Traefik and PostgreSQL.
set -euo pipefail

INSTALL_DIR=/opt/flexibuckets
REPO_URL=https://github.com/flexibuckets/flexibuckets.git

if [ "$EUID" -ne 0 ]; then
    echo "Run this installer as root." >&2
    exit 1
fi
if [ -e "$INSTALL_DIR/.env" ] || [ -e "$INSTALL_DIR/encryption_key.txt" ]; then
    echo "An installation already exists at $INSTALL_DIR. Follow the upgrade guide to preserve its database and encryption key." >&2
    exit 1
fi

if ! command -v docker >/dev/null || ! docker compose version >/dev/null 2>&1; then
    . /etc/os-release
    case "${ID:-}" in ubuntu|debian) ;; *) echo "Install Docker Engine and Compose v2 first." >&2; exit 1 ;; esac
    apt-get update
    apt-get install -y ca-certificates curl gnupg
    install -m 0755 -d /etc/apt/keyrings
    curl -fsSL "https://download.docker.com/linux/$ID/gpg" -o /etc/apt/keyrings/docker.asc
    chmod a+r /etc/apt/keyrings/docker.asc
    echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/$ID $VERSION_CODENAME stable" > /etc/apt/sources.list.d/docker.list
    apt-get update
    apt-get install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
fi
if ! command -v git >/dev/null || ! command -v openssl >/dev/null; then
    apt-get update
    apt-get install -y git openssl
fi
docker info >/dev/null

if [ ! -d "$INSTALL_DIR/.git" ]; then
    git clone "$REPO_URL" "$INSTALL_DIR"
fi
cd "$INSTALL_DIR"
if [ ! -f docker-compose.yml ]; then echo "Compose file missing in $INSTALL_DIR" >&2; exit 1; fi

printf 'Public domain (DNS must point to this server): ' >/dev/tty
read -r domain </dev/tty
printf 'Email for TLS certificates: ' >/dev/tty
read -r email </dev/tty
if [[ ! "$domain" =~ ^[A-Za-z0-9][A-Za-z0-9.-]*[A-Za-z0-9]$ || "$domain" != *.* || ! "$email" =~ ^[^[:space:]@]+@[^[:space:]@]+$ ]]; then
    echo "Enter a domain and an email address." >&2
    exit 1
fi

umask 077
db_password=$(openssl rand -hex 24)
encryption_key=$(openssl rand -base64 32)
version=$(tr -d '[:space:]' < version.txt)
if [[ ! "$version" =~ ^2\.[0-9]+\.[0-9]+([.-][a-zA-Z0-9.-]+)?$ ]]; then
    echo "Expected a v2 image version in version.txt." >&2
    exit 1
fi
cat > .env <<EOF
POSTGRES_USER=postgres
POSTGRES_PASSWORD=$db_password
POSTGRES_DB=flexibuckets
DATABASE_URL=postgresql://postgres:$db_password@db:5432/flexibuckets
ENCRYPTION_KEY=$encryption_key
DEPLOYMENT_MODE=server
DOMAIN=$domain
PUBLIC_URL=https://$domain
ACME_EMAIL=$email
APP_UID=65532
DOCKER_GID=65532
APP_VERSION=$version
EOF
printf '%s\n' "$encryption_key" > encryption_key.txt
install -d -m 0755 /etc/traefik
install -d -m 0770 -o 65532 -g 65532 /etc/traefik/dynamic
install -d -m 0750 /etc/traefik/acme
touch /etc/traefik/acme/acme.json
chmod 600 /etc/traefik/acme/acme.json

docker compose pull
docker compose up -d --wait --wait-timeout 120
echo "FlexiBuckets is ready at https://$domain"
echo "Back up $INSTALL_DIR/.env and encryption_key.txt securely."
