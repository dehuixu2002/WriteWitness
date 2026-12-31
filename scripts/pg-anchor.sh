#!/bin/sh
# Disposable single-client PostgreSQL anchor. No network or host directory.
set -eu
cid=$(docker run --network none -d --rm -e POSTGRES_PASSWORD="$(openssl rand -hex 24)" postgres:17)
trap 'docker stop "$cid" >/dev/null' EXIT
for i in $(seq 1 60); do
  docker exec "$cid" pg_isready -h 127.0.0.1 -U postgres >/dev/null && break
  sleep 1
done
docker exec -i -u postgres "$cid" sh -eu <<'RUN'
psql -X -v ON_ERROR_STOP=1 -c 'SHOW fsync' -c 'SHOW synchronous_commit' -c 'CREATE TABLE anchor(note text)'
echo "INSERT INTO anchor VALUES(repeat('a',256));" >/tmp/anchor.sql
pgbench -n -c 1 -t 100 -f /tmp/anchor.sql postgres
test "$(psql -XAtc 'SELECT count(*) FROM anchor WHERE length(note)=256')" = 100
echo 'verified rows=100'
RUN
