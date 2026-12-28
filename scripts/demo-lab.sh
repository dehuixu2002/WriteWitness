#!/bin/sh
# WW-18 six-minute reproducible demo launcher.
# Manages ONLY its own labeled Compose project (default: ww-demo-lab).
# Never modifies compose.yaml, never publishes port 5432, never runs global prune.
set -eu

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

ACTION="${1:-up}"
PROJECT="${WW_DEMO_PROJECT:-ww-demo-lab}"
PORT="${WW_DEMO_PORT:-18080}"

case "$PROJECT" in
  ''|*[!a-z0-9_-]*|-*|_* )
    echo "ERROR: WW_DEMO_PROJECT must match ^[a-z0-9][a-z0-9_-]*$" >&2
    exit 2
    ;;
esac
if [ "${#PROJECT}" -gt 40 ]; then
  echo "ERROR: WW_DEMO_PROJECT must be at most 40 characters" >&2
  exit 2
fi
case "$PORT" in
  ''|*[!0-9]*)
    echo "ERROR: WW_DEMO_PORT must be an integer between 1024 and 65535" >&2
    exit 2
    ;;
esac
if [ "$PORT" -lt 1024 ] || [ "$PORT" -gt 65535 ]; then
  echo "ERROR: WW_DEMO_PORT must be between 1024 and 65535" >&2
  exit 2
fi

LOCAL="$ROOT/.local"
if [ -x "$LOCAL/toolchain/go/bin/go" ]; then
  GO="$LOCAL/toolchain/go/bin/go"
  PATH="$LOCAL/toolchain/go/bin:$PATH"
  export PATH
  export GOPATH="$LOCAL/gopath"
  export GOCACHE="$LOCAL/go-build"
  export GOTOOLCHAIN=local
  export GOENV=off
else
  GO=go
fi

DEMO_ROOT="$LOCAL/demo-lab/$PROJECT"
SECRETS_FILE="$DEMO_ROOT/secrets.env"
DEMO_ENV_FILE="$DEMO_ROOT/demo.env"
STATE_DIR="$DEMO_ROOT/state"
BIN_FILE="$DEMO_ROOT/bin/ww"
COMPOSE_FILE="$ROOT/compose.demo.yaml"

export WW_DEMO_PROJECT="$PROJECT"
export WW_DEMO_PORT="$PORT"
export WW_DEMO_UID="$(id -u)"
export WW_DEMO_GID="$(id -g)"
export WW_DEMO_ENV_FILE="$DEMO_ENV_FILE"
export WW_DEMO_BIN="$BIN_FILE"
export WW_DEMO_STATE_DIR_HOST="$STATE_DIR"

compose() {
  WW_DB_PASSWORD="${WW_DB_PASSWORD:-placeholder-for-stop}" \
    docker compose --project-name "$PROJECT" --env-file /dev/null -f "$COMPOSE_FILE" "$@"
}

print_offline_fallback() {
  cat >&2 <<'EOF'

Offline replay fallback (NOT a live approval session):
  make web-build
  bin/ww check < bench/visibility/inputs/input-04.json
  bin/ww mutate
  Open web/dist-timeline/timeline.html in a browser to inspect embedded exports.
EOF
}

preflight() {
  missing=""
  for tool in docker go node npm openssl; do
    if ! command -v "$tool" >/dev/null 2>&1; then
      missing="$missing $tool"
    fi
  done
  if [ -n "$missing" ]; then
    echo "ERROR: Missing required tool(s):$missing" >&2
    print_offline_fallback
    exit 1
  fi
  if ! docker compose version >/dev/null 2>&1; then
    echo "ERROR: Docker Compose v2 is required ('docker compose version' failed)." >&2
    print_offline_fallback
    exit 1
  fi
  if ! docker info >/dev/null 2>&1; then
    echo "ERROR: Docker daemon is not reachable. Start Docker Desktop / dockerd and retry." >&2
    print_offline_fallback
    exit 1
  fi
}

check_port_available() {
  # If this project's demo container is already running and owns PORT, allow idempotent up.
  running_id=$(compose ps -q demo 2>/dev/null || true)
  if [ -n "$running_id" ]; then
    mapped=$(docker port "$running_id" 18080/tcp 2>/dev/null | head -n 1 || true)
    case "$mapped" in
      "127.0.0.1:$PORT") return 0 ;;
    esac
  fi
  if ! node -e '
    const net = require("net");
    const port = Number(process.argv[1]);
    const srv = net.createServer();
    srv.once("error", (err) => {
      if (err && err.code === "EADDRINUSE") process.exit(10);
      process.exit(11);
    });
    srv.listen(port, "127.0.0.1", () => srv.close(() => process.exit(0)));
  ' "$PORT"; then
    echo "ERROR: Loopback port 127.0.0.1:$PORT is already in use. Retry with WW_DEMO_PORT=<free-port> make demo-lab" >&2
    exit 1
  fi
}

ensure_secrets() {
  mkdir -p "$DEMO_ROOT/bin" "$STATE_DIR/exports"
  chmod 700 "$DEMO_ROOT" "$STATE_DIR"
  if [ ! -f "$SECRETS_FILE" ]; then
    umask 077
    cat > "$SECRETS_FILE" <<EOF
WW_DB_PASSWORD=$(openssl rand -hex 24)
WW_DEMO_GW_PASS=$(openssl rand -hex 24)
WW_DEMO_FX_PASS=$(openssl rand -hex 24)
WW_DEMO_OB_PASS=$(openssl rand -hex 24)
WW_DEMO_GR_PASS=$(openssl rand -hex 24)
WW_DEMO_CTRL_PASS=$(openssl rand -hex 24)
WW_DEMO_BG_PASS=$(openssl rand -hex 24)
WW_DEMO_REV_A_PASS=$(openssl rand -hex 24)
WW_DEMO_REV_B_PASS=$(openssl rand -hex 24)
EOF
    chmod 600 "$SECRETS_FILE"
  fi
  # shellcheck source=/dev/null
  . "$SECRETS_FILE"
  export WW_DB_PASSWORD
  umask 077
  cat > "$DEMO_ENV_FILE" <<EOF
WW_DEMO_GW_PASS=$WW_DEMO_GW_PASS
WW_DEMO_FX_PASS=$WW_DEMO_FX_PASS
WW_DEMO_OB_PASS=$WW_DEMO_OB_PASS
WW_DEMO_GR_PASS=$WW_DEMO_GR_PASS
WW_DEMO_CTRL_PASS=$WW_DEMO_CTRL_PASS
WW_DEMO_REV_A_PASS=$WW_DEMO_REV_A_PASS
WW_DEMO_REV_B_PASS=$WW_DEMO_REV_B_PASS
EOF
  chmod 600 "$DEMO_ENV_FILE"
}

init_db_roles() {
  compose exec -T \
    -e WW_OWNER_PW="$WW_DB_PASSWORD" \
    -e GW_PW="$WW_DEMO_GW_PASS" \
    -e FX_PW="$WW_DEMO_FX_PASS" \
    -e OB_PW="$WW_DEMO_OB_PASS" \
    -e GR_PW="$WW_DEMO_GR_PASS" \
    -e CTRL_PW="$WW_DEMO_CTRL_PASS" \
    -e BG_PW="$WW_DEMO_BG_PASS" \
    -e REV_A_PW="$WW_DEMO_REV_A_PASS" \
    -e REV_B_PW="$WW_DEMO_REV_B_PASS" \
    postgres sh -eu <<'SH'
PGPASSWORD="$WW_OWNER_PW" psql -XAtqw -v ON_ERROR_STOP=1 -h 127.0.0.1 -U ww_owner -d ww_journal <<'SQL'
DO $$
BEGIN
  IF (SELECT epoch FROM journal.policy_head WHERE singleton) IS DISTINCT FROM 7 THEN
    RAISE EXCEPTION 'unexpected policy_head epoch';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM journal.write_profiles WHERE verifier = 'verifier.v1') THEN
    RAISE EXCEPTION 'missing verifier.v1 write profile';
  END IF;
  IF to_regprocedure('journal.review_stream_head(text,text)') IS NULL THEN
    RAISE EXCEPTION 'missing journal.review_stream_head';
  END IF;
END $$;
SQL

PGPASSWORD="$WW_OWNER_PW" psql -XAtqw -v ON_ERROR_STOP=1 -h 127.0.0.1 -U ww_owner -d ww_ticket <<'SQL'
DO $$
BEGIN
  IF to_regclass('target.active_scope') IS NULL THEN
    RAISE EXCEPTION 'missing target.active_scope';
  END IF;
END $$;
SQL

PGPASSWORD="$WW_OWNER_PW" psql -XAtqw -v ON_ERROR_STOP=1 -h 127.0.0.1 -U ww_owner -d postgres <<'SQL'
\getenv gw GW_PW
\getenv fx FX_PW
\getenv ob OB_PW
\getenv gr GR_PW
\getenv ctrl CTRL_PW
\getenv bg BG_PW
\getenv reva REV_A_PW
\getenv revb REV_B_PW

SELECT format('CREATE ROLE %I LOGIN PASSWORD %L IN ROLE %I', u.name, u.pw, u.grp)
FROM (VALUES
  ('service_gateway',    :'gw',   'ww_gateway'),
  ('service_fixture',    :'fx',   'ww_fixture'),
  ('service_observer',   :'ob',   'ww_observer'),
  ('service_grader',     :'gr',   'ww_grader'),
  ('service_controller', :'ctrl', 'ww_controller'),
  ('service_background', :'bg',   'ww_background'),
  ('review_a',           :'reva', 'ww_reviewer'),
  ('review_b',           :'revb', 'ww_reviewer')
) AS u(name, pw, grp)
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = u.name) \gexec

SELECT format('ALTER ROLE %I PASSWORD %L', u.name, u.pw)
FROM (VALUES
  ('service_gateway',    :'gw'),
  ('service_fixture',    :'fx'),
  ('service_observer',   :'ob'),
  ('service_grader',     :'gr'),
  ('service_controller', :'ctrl'),
  ('service_background', :'bg'),
  ('review_a',           :'reva'),
  ('review_b',           :'revb')
) AS u(name, pw) \gexec
SQL

PGPASSWORD="$WW_OWNER_PW" psql -XAtqw -v ON_ERROR_STOP=1 -h 127.0.0.1 -U ww_owner -d ww_journal <<'SQL'
INSERT INTO journal.reviewers(login, workspace, expires_at)
VALUES
  ('review_a', 'demo', clock_timestamp() + interval '24 hours'),
  ('review_b', 'demo', clock_timestamp() + interval '24 hours')
ON CONFLICT (login, workspace) DO UPDATE
SET expires_at = CASE
  WHEN journal.reviewers.expires_at <= clock_timestamp() + interval '1 hour'
    THEN clock_timestamp() + interval '24 hours'
  ELSE journal.reviewers.expires_at
END;
SQL
SH
}

build_artifacts() {
  if [ ! -f web/node_modules/.installed ]; then
    npm_config_cache="$LOCAL/npm" npm --prefix web ci --ignore-scripts --no-audit --no-fund
    touch web/node_modules/.installed
  fi
  go_fp_file="$DEMO_ROOT/go.fingerprint"
  web_fp_file="$DEMO_ROOT/web.fingerprint"
  arch=$(docker info --format '{{.Architecture}}' 2>/dev/null || uname -m)
  case "$arch" in
    x86_64|amd64) arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) echo "ERROR: Unsupported Docker host architecture: $arch" >&2; exit 1 ;;
  esac

  go_fp="$(
    {
      echo "arch=$arch"
      echo "go=$("$GO" version 2>/dev/null || true)"
      find go.mod go.sum cmd internal -type f \( -name '*.go' -o -name 'go.mod' -o -name 'go.sum' \) | LC_ALL=C sort | xargs openssl dgst -sha256
    } | openssl dgst -sha256 | awk '{print $NF}'
  )"
  web_fp="$(
    {
      find web/package.json web/package-lock.json web/tsconfig.json web/index.html web/operator.html web/timeline.html web/vite.config.ts web/vite.operator.config.ts web/vite.timeline.config.ts web/src -type f 2>/dev/null | LC_ALL=C sort | xargs openssl dgst -sha256
    } | openssl dgst -sha256 | awk '{print $NF}'
  )"

  need_go=0
  if [ ! -x bin/ww ] || [ ! -x "$BIN_FILE" ] || [ ! -f "$go_fp_file" ] || [ "$(cat "$go_fp_file" 2>/dev/null || true)" != "$go_fp" ]; then
    need_go=1
  fi
  if [ "$need_go" -eq 1 ]; then
    mkdir -p bin
    "$GO" build -trimpath -o bin/ww ./cmd/ww
    CGO_ENABLED=0 GOOS=linux GOARCH="$arch" "$GO" build -trimpath -o "$BIN_FILE" ./cmd/ww
    printf '%s\n' "$go_fp" > "$go_fp_file"
    echo "build: rebuilt Go binaries (fingerprint=${go_fp%"${go_fp#????????????}"})"
  else
    echo "build: Go binaries up to date (fingerprint=${go_fp%"${go_fp#????????????}"})"
  fi

  need_web=0
  if [ ! -f web/dist/index.html ] || [ ! -f web/dist-operator/operator.html ] || [ ! -f web/dist-timeline/timeline.html ] || [ ! -f "$web_fp_file" ] || [ "$(cat "$web_fp_file" 2>/dev/null || true)" != "$web_fp" ]; then
    need_web=1
  fi
  if [ "$need_web" -eq 1 ]; then
    if [ ! -f web/src/report.json ]; then
      tmp=$(mktemp web/src/report.XXXXXX)
      bin/ww demo > "$tmp"
      chmod 644 "$tmp"
      mv "$tmp" web/src/report.json
    fi
    npm_config_cache="$LOCAL/npm" npm --prefix web run build
    npm_config_cache="$LOCAL/npm" npm --prefix web run build:operator
    npm_config_cache="$LOCAL/npm" npm --prefix web run build:timeline
    # Recompute web fingerprint if report.json was generated above so next run hits cache cleanly.
    web_fp="$(
      {
        find web/package.json web/package-lock.json web/tsconfig.json web/index.html web/operator.html web/timeline.html web/vite.config.ts web/vite.operator.config.ts web/vite.timeline.config.ts web/src -type f 2>/dev/null | LC_ALL=C sort | xargs openssl dgst -sha256
      } | openssl dgst -sha256 | awk '{print $NF}'
    )"
    printf '%s\n' "$web_fp" > "$web_fp_file"
    echo "build: rebuilt web bundles (fingerprint=${web_fp%"${web_fp#????????????}"})"
  else
    echo "build: web bundles up to date (fingerprint=${web_fp%"${web_fp#????????????}"})"
  fi
}

verify_owned_resources_before_reset() {
  vols=$(docker volume ls -q --filter "label=com.docker.compose.project=$PROJECT" 2>/dev/null || true)
  for v in $vols; do
    demo_lbl=$(docker volume inspect --format '{{index .Labels "com.writewitness.demo"}}' "$v" 2>/dev/null || true)
    proj_lbl=$(docker volume inspect --format '{{index .Labels "com.writewitness.project"}}' "$v" 2>/dev/null || true)
    if [ "$demo_lbl" != "true" ] || [ "$proj_lbl" != "$PROJECT" ]; then
      echo "REFUSING RESET: Volume '$v' lacks WriteWitness demo ownership labels for project '$PROJECT'." >&2
      exit 1
    fi
  done
  ctrs=$(docker ps -aq --filter "label=com.docker.compose.project=$PROJECT" 2>/dev/null || true)
  for c in $ctrs; do
    demo_lbl=$(docker inspect --format '{{index .Config.Labels "com.writewitness.demo"}}' "$c" 2>/dev/null || true)
    proj_lbl=$(docker inspect --format '{{index .Config.Labels "com.writewitness.project"}}' "$c" 2>/dev/null || true)
    if [ "$demo_lbl" != "true" ] || [ "$proj_lbl" != "$PROJECT" ]; then
      echo "REFUSING RESET: Container '$c' lacks WriteWitness demo ownership labels for project '$PROJECT'." >&2
      exit 1
    fi
  done
}

case "$ACTION" in
  up)
    trap 'echo "Interrupted during demo launch. Volume preserved. Use make demo-lab-stop or make demo-lab-reset." >&2; exit 130' INT TERM
    preflight
    check_port_available
    ensure_secrets
    t_start=$(date +%s)
    build_artifacts
    compose up -d --wait --wait-timeout 100 postgres
    init_db_roles
    compose up -d --force-recreate --wait --wait-timeout 100 demo
    # Verify host loopback port-forward is live before returning (prevents immediate ECONNRESET on restart).
    node -e '
      const http = require("http");
      const port = Number(process.argv[1]);
      const deadline = Date.now() + 10000;
      const attempt = () => {
        const req = http.request({ host: "127.0.0.1", port, path: "/healthz", method: "GET", headers: { Host: "127.0.0.1:" + port, Connection: "close" }, timeout: 1500 }, (res) => {
          res.resume();
          if (res.statusCode === 200) process.exit(0);
          retry();
        });
        req.on("error", retry);
        req.on("timeout", () => { req.destroy(); retry(); });
        req.end();
      };
      const retry = () => {
        if (Date.now() >= deadline) process.exit(1);
        setTimeout(attempt, 150);
      };
      attempt();
    ' "$PORT"
    t_end=$(date +%s)
    elapsed=$((t_end - t_start))
    echo ""
    echo "WriteWitness WW-18 demo ready (${elapsed}s setup, project=$PROJECT)"
    echo "  Overview:  http://127.0.0.1:$PORT/"
    echo "  Operator:  http://127.0.0.1:$PORT/operator.html#run=ww18-live-approval"
    echo "  Timeline:  http://127.0.0.1:$PORT/timeline.html  (offline bundle)"
    echo "  Report:    http://127.0.0.1:$PORT/report.html    (offline 9-case bundle)"
    echo "  Tokens:    $STATE_DIR/enroll-a.token  (review_a, mode 0600, never logged or in URLs)"
    echo "             $STATE_DIR/enroll-b.token  (review_b, mode 0600, distinct ww_reviewer login)"
    echo "  Stop:      WW_DEMO_PROJECT=$PROJECT make demo-lab-stop   (preserves volume)"
    echo "  Reset:     WW_DEMO_PROJECT=$PROJECT make demo-lab-reset  (deletes only this project)"
    ;;
  stop)
    if [ -f "$SECRETS_FILE" ]; then
      # shellcheck source=/dev/null
      . "$SECRETS_FILE"
      export WW_DB_PASSWORD
    else
      touch "$DEMO_ROOT/empty.env" 2>/dev/null || true
      mkdir -p "$DEMO_ROOT" "$STATE_DIR"
      : > "$DEMO_ENV_FILE"
    fi
    compose stop
    echo "Stopped demo project '$PROJECT' (volume preserved)."
    ;;
  reset)
    verify_owned_resources_before_reset
    mkdir -p "$DEMO_ROOT" "$STATE_DIR"
    if [ ! -f "$DEMO_ENV_FILE" ]; then
      : > "$DEMO_ENV_FILE"
    fi
    if [ -f "$SECRETS_FILE" ]; then
      # shellcheck source=/dev/null
      . "$SECRETS_FILE"
      export WW_DB_PASSWORD
    fi
    compose down -v --remove-orphans
    rm -rf "$DEMO_ROOT"
    echo "Reset demo project '$PROJECT' and removed its local state only."
    ;;
  status)
    compose ps
    ;;
  inspect-ports)
    # Read-only port-binding inspection using the exact project context (never prints secrets).
    mkdir -p "$DEMO_ROOT" "$STATE_DIR"
    if [ ! -f "$DEMO_ENV_FILE" ]; then
      : > "$DEMO_ENV_FILE"
    fi
    for svc in postgres demo; do
      cid=$(compose ps -q "$svc" 2>/dev/null || true)
      if [ -n "$cid" ]; then
        ports=$(docker inspect --format '{{json .NetworkSettings.Ports}}' "$cid")
        echo "$svc: $ports"
      else
        echo "$svc: not_running"
      fi
    done
    ;;
  *)
    echo "Usage: sh scripts/demo-lab.sh [up|stop|reset|status|inspect-ports]" >&2
    exit 2
    ;;
esac
