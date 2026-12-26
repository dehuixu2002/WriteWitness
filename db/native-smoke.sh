#!/bin/sh
# Start an isolated PostgreSQL cluster and discard only its temporary directory.
set -eu
umask 077
cd "$(dirname "$0")"
if [ -x ../.local/toolchain/pgsql/bin/pg_ctl ]; then
  PATH="$PWD/../.local/toolchain/pgsql/bin:$PATH"
fi
export PATH LC_ALL=C
for tool in initdb postgres pg_ctl psql; do
  if ! "$tool" --version 2>/dev/null | grep -q 'PostgreSQL) 17\.'; then
    echo "PostgreSQL 17 is required. See db/README.md." >&2
    exit 1
  fi
done

# A short path keeps the socket name below the macOS Unix socket limit.
scratch=$(mktemp -d /tmp/ww-pg.XXXXXXXX)
data="$scratch/cluster"
finish() {
  if [ -e "$data/postmaster.pid" ]; then
    if ! pg_ctl -D "$data" -w -m fast stop >/dev/null; then
      echo "PostgreSQL stop failed. Preserved $scratch for inspection." >&2
      exit 1
    fi
  fi
  rm -rf "$scratch"
}
trap finish EXIT
trap 'exit 1' HUP INT TERM
openssl rand -hex 24 > "$scratch/bootstrap"
initdb --no-instructions -U ww_owner -D "$data" --encoding=UTF8 --locale=C \
  --auth-local=scram-sha-256 --auth-host=reject --pwfile="$scratch/bootstrap" >/dev/null
cat >> "$data/postgresql.conf" <<EOF
listen_addresses = ''
unix_socket_directories = '$scratch'
unix_socket_permissions = 0700
port = 5432
log_min_error_statement = panic
EOF
if ! pg_ctl -w -D "$data" -l "$scratch/server.log" start >/dev/null; then
  tail -n 8 "$scratch/server.log" >&2
  exit 1
fi
owner_password=$(cat "$scratch/bootstrap")
rm "$scratch/bootstrap"
env -i PATH="$PATH" LC_ALL=C PGHOST="$scratch" PGPORT=5432 PGPASSWORD="$owner_password" \
  psql -Xq -w -v ON_ERROR_STOP=1 -U ww_owner -d postgres -f init.sql
env -i PATH="$PATH" LC_ALL=C PGHOST="$scratch" PGPORT=5432 POSTGRES_PASSWORD="$owner_password" sh checks.sh
