#!/bin/sh
set -eu
umask 077
secret() {
    if [ ! -s "$1" ]; then
        head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n' > "$1.tmp"
        mv "$1.tmp" "$1"
    fi
}
for key in db/root db/migrator db/operator db/report db/demo-password api/password api/otp api/log_key objects/root objects/app; do
    secret "/secrets/$key"
done
# Only the bucket initializer receives the root credential.
cp /secrets/objects/app /secrets/api/s3
chmod 0640 /secrets/objects/root /secrets/objects/app
