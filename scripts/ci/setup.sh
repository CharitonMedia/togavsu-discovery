#!/usr/bin/env bash
# Turns on prepared transactions in the test Postgres before go test. The core commits
# a module install with two-phase commit, so max_prepared_transactions must be above 0.
# PostgreSQL reads that setting only when it starts, and a CI service container takes no
# command line, so a server still at 0 gets the setting written and its container
# restarted once. Both settings are written so they stay paired, as in the core's
# compose.yaml.
set -euo pipefail
url=${TOGAVSU_TEST_DATABASE_URL:?TOGAVSU_TEST_DATABASE_URL is not set}
show() { psql "$url" -Atc "SHOW max_prepared_transactions"; }
until pg_isready -d "$url" >/dev/null 2>&1; do sleep 1; done
if [ "$(show)" != "0" ]; then
  echo "prepared transactions already on ($(show))"
  exit 0
fi
psql "$url" -v ON_ERROR_STOP=1 -c "ALTER SYSTEM SET max_connections = 100" -c "ALTER SYSTEM SET max_prepared_transactions = 100"
command -v docker >/dev/null 2>&1 || { echo "max_prepared_transactions is 0 and this runner has no docker to restart Postgres" >&2; exit 1; }
id=$(docker ps -q --filter publish=5432)
[ -n "$id" ] && [ "$(wc -l <<<"$id")" -eq 1 ] || { echo "can't find the one Postgres service container on port 5432" >&2; exit 1; }
docker restart "$id" >/dev/null
until pg_isready -d "$url" >/dev/null 2>&1; do sleep 1; done
[ "$(show)" = "100" ] || { echo "max_prepared_transactions is $(show)" >&2; exit 1; }
echo "prepared transactions on"
