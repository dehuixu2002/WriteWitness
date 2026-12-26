#!/bin/sh
# Only manage this run's own ephemeral Compose project, never the developer's volume.
set -eu
cd "$(dirname "$0")/.."
project="ww-smoke-$(openssl rand -hex 10)"
export WW_DB_PASSWORD="$(openssl rand -hex 24)"
compose() { docker compose --project-name "$project" --env-file /dev/null -f compose.yaml "$@"; }
cleanup() { compose down -v; }
trap cleanup EXIT
compose up -d --wait --wait-timeout 100
compose exec -T postgres sh -ec 'cd /ww && PGHOST=127.0.0.1 PGPORT=5432 sh checks.sh'
