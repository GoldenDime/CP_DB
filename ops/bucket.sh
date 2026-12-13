#!/bin/sh
set -eu
until mc alias set local http://minio:9000 local-root "$(cat /credentials/root)" >/dev/null 2>&1; do sleep 1; done
mc mb --ignore-existing local/products
mc admin user add local product-api "$(cat /credentials/app)" >/dev/null
mc admin policy create local product-photos /ops/photo-policy.json
mc admin policy attach local product-photos --user product-api
