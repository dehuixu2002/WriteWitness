#!/bin/sh
set -eu
id=$(docker ps -q --filter label=com.writewitness.demo=true --filter label=com.docker.compose.project=ww-host-private --filter label=com.docker.compose.service=demo)
test "${#id}" = 12
exec docker exec -i "$id" /app/ww host-bridge
