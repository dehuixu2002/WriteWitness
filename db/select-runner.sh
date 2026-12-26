#!/bin/sh
# stdout is reserved for the Make target. Never retry a failed test in another runner.
set -eu
guest() {
  echo "db-check: $1. Running the isolated PostgreSQL guest." >&2
  echo db-isolated
  exit 0
}
command -v docker >/dev/null 2>&1 || guest "Docker CLI unavailable"
endpoint=${DOCKER_HOST:-}
if [ -z "$endpoint" ] || [ -n "${DOCKER_CONTEXT:-}" ]; then
  endpoint=$(docker context inspect --format '{{.Endpoints.docker.Host}}') || guest "Cannot inspect Docker context"
fi
case "$endpoint" in
  unix:///*) ;;
  *) guest "Docker endpoint is not a local Unix socket" ;;
esac
docker compose version >/dev/null || guest "Compose unavailable"
docker info --format '{{.ServerVersion}}' >/dev/null || guest "Local Docker engine unreachable"
echo "db-check: running a fresh Docker Compose volume." >&2
echo db-smoke
