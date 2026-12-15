#!/bin/sh
# Exercise dependency failures only inside a newly allocated Compose project.
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root"
work=$(mktemp -d)
export COMPOSE_PROJECT_NAME="mai-reliability-$(date +%s)-$$"
export COMPOSE_FILE="$root/compose.yaml:$work/isolation.yaml"
export BS_DATASET=demo
export BS_SITE_ADDRESS=localhost BS_PUBLIC_URL=https://localhost
compose() {
    if command -v docker-compose >/dev/null 2>&1; then docker-compose "$@"; else docker compose "$@"; fi
}
cleanup() {
    compose down -v --remove-orphans >/dev/null
    rm -f "$work/isolation.yaml" "$work/Dockerfile" "$work/bsserver"
    rmdir "$work"
}
trap cleanup EXIT
cat > "$work/isolation.yaml" <<'YAML'
services:
  mailpit:
    ports: !override ["127.0.0.1::8025"]
  proxy:
    image: caddy:2-alpine
    ports: !override ["127.0.0.1::443"]
  api:
    ports: ["127.0.0.1::8080"]
    image: ${BS_RELIABILITY_IMAGE:-mai-reliability-server:local}
  worker:
    image: ${BS_RELIABILITY_IMAGE:-mai-reliability-server:local}
  migrate:
    image: ${BS_RELIABILITY_IMAGE:-mai-reliability-server:local}
    volumes:
      - ./db/migrations:/app/migrations:ro
      - ./db/seed:/app/seed:ro
      - ./db/seed/reference.sql:/app/reference.sql:ro
      - ./ops:/app/ops:ro
YAML
if [ -n "${BS_RELIABILITY_BINARY:-}" ]; then
    # Optional: test a freshly cross-compiled binary with an existing runtime image.
    test -x "$BS_RELIABILITY_BINARY"
    cp "$BS_RELIABILITY_BINARY" "$work/bsserver"
    cat > "$work/Dockerfile" <<'DOCKER'
FROM mai-points-backend:local
COPY bsserver /usr/local/bin/bsserver
DOCKER
    docker build -t mai-reliability-server:local "$work"
else
    compose build api
fi
if ! compose up --no-build -d mailpit worker api proxy; then
    compose logs --tail 15 migrate
    exit 1
fi
python3 tests/reliability.py
sh ops/daily-check.sh
