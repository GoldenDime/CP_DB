#!/bin/sh
set -eu
# MinIO может перезапуститься между созданием бакета и выдачей прав.
# Повторяем только незавершённый шаг и ограничиваем время ожидания.
retry() {
    attempts=0
    until "$@"; do
        attempts=$((attempts + 1))
        if [ "$attempts" -ge 30 ]; then
            echo "MinIO setup failed after $attempts attempts" >&2
            return 1
        fi
        sleep 2
    done
}

retry mc alias set local http://minio:9000 local-root "$(cat /credentials/root)" >/dev/null
retry mc mb --ignore-existing local/products
retry mc admin user add local product-api "$(cat /credentials/app)" >/dev/null
retry mc admin policy create local product-photos /ops/photo-policy.json
retry mc admin policy attach local product-photos --user product-api
