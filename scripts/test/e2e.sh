#!/usr/bin/env bash
# Run Playwright against an isolated database and S3 service.
set -euo pipefail
cd "$(dirname "$0")/../.."
project="fb-e2e-$(date +%s)-$$"
compose() { docker compose -p "$project" -f scripts/test/e2e.compose.yml "$@"; }
tmp=$(mktemp -d ./.e2e-test.XXXXXX)
pid=
cleanup() {
  if [ -n "$pid" ]; then kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; fi
  compose down --volumes --remove-orphans >/dev/null 2>&1 || true
  rm -f "$tmp/flexibuckets.exe" "$tmp/server.log"
  rmdir "$tmp"
}
trap cleanup EXIT
compose up -d --wait --wait-timeout 90
go -C server run ../scripts/test/create-e2e-bucket.go
go -C server build -o "../$tmp/flexibuckets.exe" ./cmd/flexibuckets
export DATABASE_URL='postgres://postgres:test@localhost:55432/postgres?sslmode=disable'
export ENCRYPTION_KEY='a2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2s='
export PORT=58080 PUBLIC_URL=http://localhost:58080 DEPLOYMENT_MODE=local
"$tmp/flexibuckets.exe" >"$tmp/server.log" 2>&1 &
pid=$!
for attempt in {1..60}; do
  if curl -fsS "$PUBLIC_URL/api/v2/health" >/dev/null 2>&1; then break; fi
  if [ "$attempt" -eq 60 ]; then cat "$tmp/server.log"; exit 1; fi
  sleep 1
done
(cd web && bun run e2e)
