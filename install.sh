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

ipv4_re='^((25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])\.){3}(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])$'
# The public IPv4 address, for the free domains and the app's DNS check.
server_ip=
for url in https://checkip.amazonaws.com https://api.ipify.org https://ifconfig.me/ip; do
    ip=$(curl -fsS --max-time 5 "$url" 2>/dev/null | tr -d '[:space:]') || continue
    if [[ "$ip" =~ $ipv4_re ]]; then server_ip=$ip; break; fi
done
if [ -z "$server_ip" ]; then
    printf "Couldn't detect this server's public IPv4 address. Enter it, or leave empty to use your own domain: " >/dev/tty
    read -r server_ip </dev/tty
    if [ -n "$server_ip" ] && [[ ! "$server_ip" =~ $ipv4_re ]]; then
        echo "That isn't an IPv4 address." >&2
        exit 1
    fi
fi

# Free wildcard DNS: 3-81-68-127.sslip.io resolves to 3.81.68.127, so no
# domain or DNS setup is needed. You can switch to your own domain later in
# Settings > Instance.
dashed=${server_ip//./-}
echo "Choose the address for FlexiBuckets:" >/dev/tty
echo "  1) My own domain (its DNS A record must point to ${server_ip:-this server})" >/dev/tty
if [ -n "$server_ip" ]; then
    echo "  2) $dashed.sslip.io  (free, no DNS setup)" >/dev/tty
    echo "  3) $dashed.nip.io    (free, no DNS setup)" >/dev/tty
    echo "  4) $dashed.traefik.me (free, no DNS setup)" >/dev/tty
fi
printf 'Choice [%s]: ' "$([ -n "$server_ip" ] && echo 2 || echo 1)" >/dev/tty
read -r choice </dev/tty
[ -n "$choice" ] || choice=$([ -n "$server_ip" ] && echo 2 || echo 1)
case "$choice" in
    1)
        printf 'Your domain, such as files.example.com: ' >/dev/tty
        read -r domain </dev/tty
        ;;
    2|3|4)
        if [ -z "$server_ip" ]; then echo "A free domain needs the server's public IP address." >&2; exit 1; fi
        case "$choice" in 2) domain=$dashed.sslip.io ;; 3) domain=$dashed.nip.io ;; 4) domain=$dashed.traefik.me ;; esac
        ;;
    *) echo "Choose 1, 2, 3 or 4." >&2; exit 1 ;;
esac
printf 'Email for TLS certificates: ' >/dev/tty
read -r email </dev/tty
domain=$(printf '%s' "$domain" | tr '[:upper:]' '[:lower:]')
if [[ ! "$domain" =~ ^[a-z0-9][a-z0-9.-]*[a-z0-9]$ || "$domain" != *.* || ! "$email" =~ ^[^[:space:]@]+@[^[:space:]@]+$ ]]; then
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
SERVER_IP=$server_ip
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
echo "The first visit can take a minute while Traefik gets the HTTPS certificate."
echo "Back up $INSTALL_DIR/.env and encryption_key.txt securely."
