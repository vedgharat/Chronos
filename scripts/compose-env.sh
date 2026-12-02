#!/bin/sh
set -eu
umask 077
if test ! -e .env; then
    secret="$(openssl rand -hex 32)"
    admin_secret="$(openssl rand -hex 32)"
    (set -C; printf 'CHRONOS_POSTGRES_PASSWORD=%s\nCHRONOS_POSTGRES_ADMIN_PASSWORD=%s\n' "$secret" "$admin_secret" > .env)
fi
