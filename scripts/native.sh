#!/bin/sh
set -eu
umask 077
repo="$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd -P)"
action="${1:-}"
mode="${2:-}"
case "$mode" in
    demo|local) ;;
    *) printf '%s\n' 'Choose demo or local.' >&2; exit 2 ;;
esac
run_dir="$repo/.local/native/$mode"
pgdata="$run_dir/db"
socket_dir="$run_dir/socket"
port="${CHRONOS_PORT:-8080}"
pg_port="${CHRONOS_PG_PORT:-55432}"
pgbin="${CHRONOS_PG_BIN:-}"
if test -z "$pgbin" && test -x "$repo/.tools/pg18/bin/pg_ctl"; then
    pgbin="$repo/.tools/pg18/bin"
fi
if test -z "$pgbin" && command -v pg_config >/dev/null 2>&1; then
    pgbin="$(pg_config --bindir)"
fi
server="$repo/bin/server"
cli="$repo/bin/chronos"
if test -L "$run_dir" || test -L "$repo/.local" || test -L "$repo/.local/native"; then
    printf '%s\n' 'The native service directory must not be a symlink.' >&2
    exit 1
fi

running() {
    test -f "$run_dir/server.pid" || return 1
    IFS= read -r pid < "$run_dir/server.pid" || return 1
    case "$pid" in ''|*[!0-9]*) return 1 ;; esac
    command_line="$(ps -p "$pid" -o command= 2>/dev/null)" || return 1
    test "$command_line" = "$server $run_dir"
}

stop_native() {
    if running; then
        kill -TERM "$pid"
        attempts=0
        while running; do
            attempts=$((attempts + 1))
            if test "$attempts" -gt 20; then
                printf '%s\n' 'The native server did not stop.' >&2
                return 1
            fi
            sleep 1
        done
    fi
    if test -f "$run_dir/chronos-native" && test -f "$pgdata/PG_VERSION"; then
        if test -z "$pgbin" || test ! -x "$pgbin/pg_ctl"; then
            printf '%s\n' 'Set CHRONOS_PG_BIN to stop the private PostgreSQL instance.' >&2
            return 1
        fi
        if "$pgbin/pg_ctl" -D "$pgdata" status >/dev/null 2>&1; then
            "$pgbin/pg_ctl" -D "$pgdata" -w -t 30 stop -m fast
        fi
    fi
}

case "$action" in
    stop) stop_native; exit ;;
    reset)
        if test "$mode" = demo && test -f "$run_dir/chronos-native"; then
            stop_native
            archive="$(mktemp -d "$repo/.local/native/demo-archive.XXXXXX")"
            mv "$run_dir" "$archive/data"
            printf 'Archived the disposable demonstration in %s\n' "$archive"
            exit
        fi
        printf '%s\n' 'No Chronos-managed demo is available to reset.' >&2; exit 1 ;;
    start) ;;
    *) printf '%s\n' 'Choose start, stop, or reset.' >&2; exit 2 ;;
esac

if test -z "$pgbin" || test ! -x "$pgbin/pg_ctl" ||
   ! "$pgbin/postgres" --version | awk '$3 ~ /^18[.]/ {ok=1} END {exit !ok}'; then
    printf '%s\n' 'Set CHRONOS_PG_BIN to a PostgreSQL 18 bin directory with btree_gist available.' >&2
    exit 1
fi
mkdir -p "$run_dir" "$socket_dir"
if test -d "$pgdata" && test ! -f "$run_dir/chronos-native"; then
    printf '%s\n' 'The existing database directory is outside the managed Chronos instance.' >&2
    exit 1
fi
[ -f "$run_dir/chronos-native" ] || printf '%s\n' "$mode" > "$run_dir/chronos-native"
db_user="$(id -un)"
if test ! -f "$pgdata/PG_VERSION"; then
    "$pgbin/initdb" -D "$pgdata" -U "$db_user" --auth-local=peer --auth-host=scram-sha-256 --no-locale --encoding=UTF8
fi
if ! "$pgbin/pg_ctl" -D "$pgdata" status >/dev/null 2>&1; then
    "$pgbin/pg_ctl" -D "$pgdata" -l "$run_dir/postgres.log" -w -t 30 start \
        -o "-c listen_addresses='' -c unix_socket_directories='$socket_dir' -c unix_socket_permissions=0700 -p $pg_port"
fi
if test "$("$pgbin/psql" -X -h "$socket_dir" -p "$pg_port" -d postgres -Atc "SELECT 1 FROM pg_database WHERE datname='chronos'")" != 1; then
    "$pgbin/createdb" -h "$socket_dir" -p "$pg_port" chronos
fi
origin="http://127.0.0.1:$port"
if ! running; then
    if curl -fsS --max-time 1 "$origin/healthz" >/dev/null 2>&1; then
        printf 'Another application is listening at %s. Set CHRONOS_PORT.\n' "$origin" >&2
        exit 1
    fi
    export CHRONOS_DATABASE_URL="host='$socket_dir' port=$pg_port dbname=chronos sslmode=disable"
    export CHRONOS_ADDR="127.0.0.1:$port" CHRONOS_ORIGIN="$origin"
    export CHRONOS_WEB="$repo/web/dist" CHRONOS_DATA="$run_dir/data"
    export CHRONOS_DEMO=0
    if test "$mode" = demo; then CHRONOS_DEMO=1; fi
    nohup "$server" "$run_dir" > "$run_dir/server.log" 2>&1 < /dev/null &
    printf '%s\n' "$!" > "$run_dir/server.pid"
fi
attempt=0
until curl -fsS --max-time 2 "$origin/readyz" >/dev/null 2>&1; do
    attempt=$((attempt + 1))
    if test "$attempt" -gt 40 || ! running; then
        printf 'Chronos startup failed. See %s/server.log.\n' "$run_dir" >&2
        exit 1
    fi
    sleep 1
done
if test "$mode" = demo; then
    "$cli" --api "$origin" --session-file "$run_dir/session" demo seed > "$run_dir/imports.json"
    printf 'Chronos synthetic workbench is ready at %s\n' "$origin"
else
    printf 'Chronos workbench is ready at %s\n' "$origin"
    if test -f "$run_dir/data/enrollment.token"; then
        printf 'Initial enrollment token file %s/data/enrollment.token\n' "$run_dir"
    fi
fi
