#!/bin/sh
# Exercise routing without reaching any real Docker context.
set -eu
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
unset DOCKER_HOST DOCKER_CONTEXT
export PATH="$tmp:$PATH"
cat > "$tmp/docker" <<'STUB'
#!/bin/sh
echo "$1" >> "$TRACE"
case "$1" in
  context) [ "$MODE" != bad-context ] && echo "${ENDPOINT:-unix:///test.sock}" ;;
  compose) [ "$MODE" != no-compose ] ;;
  info) [ "$MODE" != denied ] ;;
  *) exit 1 ;;
esac
STUB
chmod +x "$tmp/docker"
export TRACE="$tmp/trace"
check() {
  : > "$TRACE"
  chosen=$(MODE="$1" sh db/select-runner.sh 2>"$tmp/reason")
  if [ "$chosen" != "$2" ] || [ "$(paste -sd, "$TRACE")" != "$3" ]; then
    cat "$tmp/reason" "$TRACE" >&2
    echo "Unexpected database runner for $1: $chosen" >&2
    exit 1
  fi
}
check local db-smoke context,compose,info
check bad-context db-isolated context
check denied db-isolated context,compose,info
check no-compose db-isolated context,compose
ENDPOINT=ssh://remote check remote-context db-isolated context
DOCKER_HOST=tcp://remote check remote-host db-isolated ""
DOCKER_HOST=unix:///test.sock DOCKER_CONTEXT=remote ENDPOINT=ssh://remote check override db-isolated context
echo "PASS: database runner selection"
