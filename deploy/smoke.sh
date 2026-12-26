#!/bin/sh
# Starts a team server image with nothing set and checks that it answers.
#   sh deploy/smoke.sh IMAGE
set -eu
id=$(docker run -d -p 127.0.0.1::4747 -e CTX_SERVER_DATA=/data/team "$1")
trap 'docker rm -f "$id" >/dev/null' EXIT
at=$(docker port "$id" 4747/tcp | head -1)
i=0
until curl -fsS -o /dev/null "http://$at/readyz" 2>/dev/null; do
  i=$((i + 1))
  [ "$i" -lt 60 ] || { docker logs "$id"; echo "it did not start"; exit 1; }
  sleep 0.5
done
token=$(docker exec "$id" sed -n 's/^read: //p' /data/team/server.token)
[ "$(curl -s -o /dev/null -w '%{http_code}' "http://$at/v1/repos")" = 401 ] || { echo "it answers without a token"; exit 1; }
printf 'header = "Authorization: Bearer %s"' "$token" | curl -fsS -K - "http://$at/v1/repos" | grep -q '"repos":\[\]'
docker exec "$id" git --version
docker exec "$id" ssh -V
echo "ok: $1"
