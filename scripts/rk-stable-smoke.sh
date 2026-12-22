#!/usr/bin/env bash
# Disposable runner-only database; no external credentials or registry writes.
set -euo pipefail
image="${1:?candidate image is required}"
version="${2:?version required}"
commit="${3:?commit required}"
network="rk-stable-$RANDOM-$$"
db="$network-db"
app="$network-app"
cleanup() {
  docker rm -f "$app" "$db" >/dev/null 2>&1 || true
  docker network rm "$network" >/dev/null 2>&1 || true
}
trap cleanup EXIT
trap 'docker ps -a --filter "name=$app"; docker port "$app" || true; docker logs "$app" 2>/dev/null || true' ERR
test "$(docker run --rm --network none "$image" version --no-check)" = "nexorious $version ($commit)"
test "$(docker run --rm --network none --entrypoint id "$image" -u)" = 10001
docker network create "$network"
docker run -d --name "$db" --network "$network" \
  -e POSTGRES_USER=rk -e POSTGRES_DB=rk -e POSTGRES_PASSWORD=rk-test-only \
  postgres:18-alpine
for _ in {1..60}; do
  if docker exec "$db" pg_isready -U rk -d rk >/dev/null 2>&1; then break; fi
  sleep 2
done
docker exec "$db" pg_isready -U rk -d rk
env_args=(-e "DATABASE_URL=postgres://rk:rk-test-only@$db:5432/rk?sslmode=disable"
  -e DB_ENCRYPTION_KEY=rk-ci-only-qualification-key-not-for-production
  -e UPDATE_CHECK_ENABLED=false -e SESSION_COOKIE_SECURE=false)
docker run -d --name "$app" --network "$network" -p 127.0.0.1::8000 "${env_args[@]}" "$image" serve --migrate
wait_health() {
  local port
  for _ in {1..90}; do
    # Docker may allocate another ephemeral host port on restart.
    port=$(docker port "$app" 8000/tcp 2>/dev/null | sed 's/.*://') || continue
    [[ "$port" =~ ^[0-9]+$ ]] || { sleep 2; continue; }
    if curl --silent --fail --max-time 3 "http://127.0.0.1:$port/health" | jq -e '.status == "ok" and .backup_available == true' >/dev/null 2>&1; then
      echo "Health OK on host port $port"
      return 0
    fi
    sleep 2
  done
  return 1
}
wait_health
port=$(docker port "$app" 8000/tcp | sed 's/.*://')
curl --fail --silent --show-error "http://127.0.0.1:$port/setup" >/dev/null
docker exec "$db" psql -U rk -d rk -Atc "SELECT current_setting('server_version_num')::int >= 180000 AND current_setting('server_version_num')::int < 190000" | grep -Fx t
docker restart "$app" >/dev/null
wait_health
echo "PASS Q09: PostgreSQL 18, migrated app health, setup, restart and backup tools"
