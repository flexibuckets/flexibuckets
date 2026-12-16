#!/usr/bin/env bash
# Run destructive integration tests only against a new, isolated test database.
set -euo pipefail
cd "$(dirname "$0")/../.."
project="fb-integration-$(date +%s)-$$"
compose() { docker compose -p "$project" -f scripts/test/e2e.compose.yml "$@"; }
cleanup() { compose down --volumes --remove-orphans >/dev/null 2>&1 || true; }
trap cleanup EXIT
compose up -d --wait --wait-timeout 90
export FB_TEST_DATABASE_URL='postgres://postgres:test@localhost:55432/postgres?sslmode=disable'
export FB_TEST_S3_ENDPOINT='http://localhost:58333'
# Packages reset the public schema, so they must run sequentially.
go -C server test -p 1 -count=1 ./...
