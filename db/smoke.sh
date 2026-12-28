#!/bin/sh
# Only manage this run's own ephemeral Compose project, never the developer's volume.
set -eu
cd "$(dirname "$0")/.."
project="ww-smoke-$(openssl rand -hex 10)"
export WW_DB_PASSWORD="$(openssl rand -hex 24)"
compose() { docker compose --project-name "$project" --env-file /dev/null -f compose.yaml "$@"; }
cleanup() { rm -f ".local/$project.test" ".local/$project.operator.test" ".local/$project.cli"; compose down -v; }
trap cleanup EXIT
compose up -d --wait --wait-timeout 100
arch=$(compose exec -T postgres uname -m)
case "$arch" in
  x86_64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo "Unsupported PostgreSQL container architecture" >&2; exit 1 ;;
esac
mkdir -p .local
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go test -c -tags dbintegration -o ".local/$project.test" ./internal/proposal
compose cp ".local/$project.test" postgres:/tmp/ww-dispatch.test
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go test -c -tags dbintegration -o ".local/$project.operator.test" ./internal/operatorapi
compose cp ".local/$project.operator.test" postgres:/tmp/ww-operator.test
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -o ".local/$project.cli" ./cmd/ww
compose cp ".local/$project.cli" postgres:/tmp/ww
compose exec -T -e WW_CLI=/tmp/ww -e WW_DISPATCH_TEST=/tmp/ww-dispatch.test -e WW_OPERATOR_TEST=/tmp/ww-operator.test postgres sh -ec 'cd /ww && PGHOST=127.0.0.1 PGPORT=5432 sh checks.sh'
