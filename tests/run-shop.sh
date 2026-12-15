#!/bin/sh
# A private ephemeral PostgreSQL instance; never connects to the demo database.
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root"
container=$(docker run --rm -d -e POSTGRES_HOST_AUTH_METHOD=trust -p 127.0.0.1::5432 postgres:16-alpine)
trap 'docker stop "$container" >/dev/null' EXIT
until docker exec "$container" pg_isready -h 127.0.0.1 -U postgres >/dev/null; do sleep 0.3; done
docker exec -i "$container" psql -X -v ON_ERROR_STOP=1 -U postgres < db/cluster.sql >/dev/null
for file in db/migrations/*.sql db/seed/reference.sql; do
    docker exec -i -e PGOPTIONS='-c role=mai_owner' "$container" psql -X -v ON_ERROR_STOP=1 -U mai_migrator -d mai_points < "$file" >/dev/null
done
docker cp db/seed "$container:/tmp/seed"
docker exec -w /tmp/seed -e PGOPTIONS='-c role=mai_owner' "$container" psql -X -v ON_ERROR_STOP=1 -U mai_migrator -d mai_points -f demo.sql >/dev/null
port=$(docker port "$container" 5432 | head -1 | cut -d: -f2)
cd backend
export BS_TEST_DSN="postgres://mai_app@127.0.0.1:$port/mai_points?sslmode=disable"
go test -count=1 -race -coverpkg=./internal/shop/service ./internal/shop/...
go test -count=1 -race -coverpkg=./internal/users/service ./internal/users/...
go test -count=1 -race -coverpkg=./internal/admin/service ./internal/admin/...
