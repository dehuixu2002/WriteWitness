#!/bin/sh
# Only manage this run's own ephemeral Compose project, never the developer's volume.
# Port 5432 is never published to the host. An ephemeral loopback port exposes only
# the Go operator HTTP API while the host Node test runs web/src/operator/api.ts.
set -eu
cd "$(dirname "$0")/.."
project="ww-smoke-$(openssl rand -hex 10)"
export WW_DB_PASSWORD="$(openssl rand -hex 24)"
mkdir -p .local
override=$(mktemp ".local/$project.override.XXXXXX")
meta_file=".local/$project.meta.json"
checks_log=".local/$project.checks.log"
cat > "$override" <<'YAML'
services:
  postgres:
    ports:
      - "127.0.0.1::18443"
YAML
if [ "${WW_RECOVERY_STUDY:-0}" = 1 ]; then
  # 64 independent gateway/observer pairs plus the fixture and grader.
  echo '    command: ["postgres", "-c", "max_connections=160"]' >> "$override"
fi
compose() { docker compose --project-name "$project" --env-file /dev/null -f compose.yaml -f "$override" "$@"; }
cleanup() {
  if [ -n "${checks_pid:-}" ]; then
    compose exec -T postgres touch /tmp/ww-live-stop >/dev/null 2>&1 || true
    wait "$checks_pid" >/dev/null 2>&1 || true
  fi
  compose down -v
  rm -f ".local/$project.test" ".local/$project.operator.test" ".local/$project.cli" "$override" "$meta_file" "$checks_log"
}
trap cleanup EXIT
compose up -d --wait --wait-timeout 100
host_port=$(compose port postgres 18443 | sed 's/.*://')
test -n "$host_port"
arch=$(compose exec -T postgres uname -m)
case "$arch" in
  x86_64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo "Unsupported PostgreSQL container architecture" >&2; exit 1 ;;
esac
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go test -c -tags dbintegration -o ".local/$project.test" ./internal/proposal
compose cp ".local/$project.test" postgres:/tmp/ww-dispatch.test
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go test -c -tags dbintegration -o ".local/$project.operator.test" ./internal/operatorapi
compose cp ".local/$project.operator.test" postgres:/tmp/ww-operator.test
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -o ".local/$project.cli" ./cmd/ww
compose cp ".local/$project.cli" postgres:/tmp/ww
compose exec -T -e WW_CLI=/tmp/ww -e WW_DISPATCH_TEST=/tmp/ww-dispatch.test -e WW_OPERATOR_TEST=/tmp/ww-operator.test \
  -e WW_RECOVERY_STUDY="${WW_RECOVERY_STUDY:-0}" -e WW_LIVE_ENABLE=1 -e WW_LIVE_HOST_PORT="$host_port" postgres sh -ec 'cd /ww && PGHOST=127.0.0.1 PGPORT=5432 sh checks.sh' >"$checks_log" 2>&1 &
checks_pid=$!
tries=0
while ! compose exec -T postgres test -s /tmp/ww-live-ready.json >/dev/null 2>&1; do
  if ! kill -0 "$checks_pid" 2>/dev/null; then
    wait "$checks_pid" || rc=$?
    cat "$checks_log"
    exit "${rc:-1}"
  fi
  tries=$((tries+1))
  if [ "$tries" -gt 240 ]; then
    echo "Timed out waiting for live operator API listener" >&2
    cat "$checks_log" >&2
    exit 1
  fi
  sleep 0.25
done
umask 077
compose exec -T postgres cat /tmp/ww-live-ready.json > "$meta_file"
ts_rc=0
WW_LIVE_META_FILE="$meta_file" node --test web/test/operator-live.test.mjs || ts_rc=$?
compose exec -T postgres touch /tmp/ww-live-stop >/dev/null 2>&1 || true
checks_rc=0
wait "$checks_pid" || checks_rc=$?
checks_pid=""
cat "$checks_log"
test "$ts_rc" -eq 0
test "$checks_rc" -eq 0
if [ "${WW_RECOVERY_STUDY:-0}" = 1 ]; then
  grep -q "^--- PASS: TestRecoveryStudy " "$checks_log"
fi
echo "PASS: live TypeScript client against Go HTTP listener and PostgreSQL 17"
