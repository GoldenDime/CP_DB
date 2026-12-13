#!/bin/sh
set -eu
export PGPASSWORD="$(cat /db-secrets/root)"
export APP_PASS="$(cat /api-secrets/password)"
export MIGRATOR_PASS="$(cat /db-secrets/migrator)"
export OPERATOR_PASS="$(cat /db-secrets/operator)"
export REPORT_PASS="$(cat /db-secrets/report)"
exec psql -X -h db -U postgres -f /sql/cluster.sql
