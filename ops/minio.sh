#!/bin/sh
set -eu
export MINIO_ROOT_PASSWORD="$(cat /credentials/root)"
exec minio server /bitnami/minio/data
