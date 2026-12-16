#!/usr/bin/env bash
# Exercise an actual v1 image and its Prisma migrations in an isolated project.
set -euo pipefail
cd "$(dirname "$0")/../.."
project="fb-upgrade-$(date +%s)-$$"
compose() { docker compose -p "$project" -f scripts/test/upgrade.compose.yml "$@"; }
cleanup() { compose down --volumes --remove-orphans >/dev/null 2>&1 || true; }
trap cleanup EXIT

export FB_TEST_IMAGE="${FB_V1_IMAGE:-flexibuckets/flexibuckets:1.1.7}"
compose up -d --wait --wait-timeout 90 db
compose run --rm --no-deps --entrypoint /usr/local/bin/bun app /app/node_modules/prisma/build/index.js migrate deploy
compose exec -T db psql -v ON_ERROR_STOP=1 -U postgres -d flexibuckets < scripts/test/upgrade-v1.sql
compose up -d --no-deps app
address=$(compose port app 3000)
for attempt in {1..90}; do
  if curl -fsS "http://$address/" >/dev/null; then break; fi
  if [ "$attempt" -eq 90 ]; then compose logs app; exit 1; fi
  sleep 2
done
compose stop app

export FB_TEST_IMAGE="${FB_V2_IMAGE:-flexibuckets-v2:phase3-test}"
compose up -d --no-deps --force-recreate --wait --wait-timeout 120 app
address=$(compose port app 3000)
base="http://$address"
tmp=$(mktemp -d ./.upgrade-test.XXXXXX)
trap 'rm -f "$tmp/cookies" "$tmp/headers" "$tmp/body"; rmdir "$tmp"; cleanup' EXIT
echo "Checking health and existing login"
curl -fsS "$base/api/v2/health" | grep '"status":"ok"' >/dev/null
curl -fsS -c "$tmp/cookies" -H "Origin: $base" -H 'Content-Type: application/json' \
  -d '{"email":"upgrade@example.test","password":"password123"}' "$base/api/v2/auth/login" | grep 'upgrade-user' >/dev/null
echo "Checking existing buckets and API key"
curl -fsS -b "$tmp/cookies" "$base/api/v2/buckets" | grep 'upgrade-bucket' >/dev/null
echo "Checking v1 API key"
curl -fsS -H 'X-API-Key: flex_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa' "$base/api/v1/buckets" | grep 'upgrade-bucket' >/dev/null
echo "Checking existing shares and public pages"
curl -fsS "$base/api/v2/public/shares/old123" | grep 'old.txt' >/dev/null
curl -fsS -o "$tmp/body" -D "$tmp/headers" "$base/api/download/old123"
grep -qi '^location: http://s3.example.test:9000/' "$tmp/headers"
curl -fsS -o "$tmp/body" -D "$tmp/headers" "$base/shared/old123"
grep -qi '^location: /s/old123' "$tmp/headers"
curl -fsS "$base/" | grep 'FlexiBuckets' >/dev/null
curl -fsS "$base/s/old123" | grep 'FlexiBuckets' >/dev/null
echo "v1 database upgraded successfully"
