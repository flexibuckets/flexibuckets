#!/usr/bin/env bash
# Run the real updater against published images: refuse bad requests, then
# upgrade FB_FROM to FB_TO with a database backup.
set -euo pipefail
export MSYS_NO_PATHCONV=1 # Git Bash on Windows would rewrite /updater paths
root=$(cd "$(dirname "$0")/../.." && pwd)
from=${FB_FROM:-2.0.01} to=${FB_TO:-2.0.02}
dir=$(mktemp -d "$root/.updater-test.XXXXXX")
project="fb-updater-$(date +%s)-$$"
compose() { (cd "$dir" && docker compose -p "$project" "$@"); }
# The updater runs as root and keeps backups/ private, so remove it as root.
cleanup() {
  compose down --volumes --remove-orphans >/dev/null 2>&1 || true
  docker run --rm -v "$dir:/install" --entrypoint rm docker:28-cli -rf /install/backups >/dev/null 2>&1 || true
  rm -rf "$dir"
}
trap cleanup EXIT

mkdir -p "$dir/scripts/updater"
cp "$root/scripts/updater/updater.sh" "$dir/scripts/updater/"
cp "$root/scripts/test/updater.compose.yml" "$dir/docker-compose.yml"
cat > "$dir/.env" <<ENV
POSTGRES_PASSWORD=postgres
POSTGRES_DB=flexibuckets
DATABASE_URL=postgresql://postgres:postgres@db:5432/flexibuckets
ENCRYPTION_KEY=a2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2s=
APP_VERSION=$from
ENV

compose up -d --wait --wait-timeout 150 db app
compose up -d updater

status() { compose exec -T updater cat /updater/status.json 2>/dev/null || true; }
changed() { status | sed -n 's/.*"changedAt":"\([^"]*\)".*/\1/p'; }
# request VERSION STATE: ask for VERSION, wait for a new final state, check it.
request() {
  before=
  while [ -z "$before" ]; do before=$(changed); done
  sleep 1 # changedAt has one-second resolution
  compose exec -T updater sh -c "printf '%s\n' '$1' > /updater/request"
  for _ in $(seq 1 240); do
    s=$(status)
    now=$(printf '%s' "$s" | sed -n 's/.*"changedAt":"\([^"]*\)".*/\1/p')
    if [ -n "$now" ] && [ "$now" != "$before" ]; then
      case "$s" in *'"state":"done"'*|*'"state":"failed"'*) break ;; esac
    fi
    sleep 1
  done
  echo "  $s"
  case "$s" in *"\"state\":\"$2\""*) ;; *) echo "expected $2"; compose logs updater; exit 1 ;; esac
}

for _ in $(seq 1 30); do case "$(status)" in *heartbeat*) break ;; esac; sleep 1; done
echo "Refusing a request that isn't a version"
request '$(touch /pwned)' failed
compose exec -T updater test ! -e /pwned
echo "Refusing a downgrade"
request 2.0.0 failed
echo "Failing cleanly on a version that doesn't exist"
request 99.0.0 failed
case "$s" in *'Could not download'*) ;; *) echo 'expected a download failure'; exit 1 ;; esac
grep -q "^APP_VERSION=$from$" "$dir/.env"

echo "Upgrading $from to $to"
request "$to" 'done'
grep -q "^APP_VERSION=$to$" "$dir/.env"
image=$(docker inspect -f '{{.Config.Image}}' "$(compose ps -q app)")
[ "$image" = "flexibuckets/flexibuckets:$to" ] || { echo "app runs $image"; exit 1; }
backup=$(compose exec -T updater sh -c "ls backups/pre-$from-*.sql.gz && gzip -dc backups/pre-$from-*.sql.gz | grep -q 'PostgreSQL database dump complete'" | tr -d '\r')
[ -n "$backup" ] || { echo "no complete database backup"; exit 1; }
compose exec -T app /usr/local/bin/flexibuckets healthcheck
echo "Updater upgraded $from to $to with backup $(basename "$backup")"
