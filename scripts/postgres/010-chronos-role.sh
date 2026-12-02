#!/bin/sh
set -eu
psql --username "$POSTGRES_USER" --dbname postgres --no-psqlrc --set ON_ERROR_STOP=1 \
    --set app_password="$CHRONOS_POSTGRES_PASSWORD" <<'SQL'
SELECT format('CREATE ROLE chronos LOGIN PASSWORD %L NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION', :'app_password') \gexec
ALTER DATABASE chronos OWNER TO chronos;
SQL
