#!/usr/bin/env bash
# dbtun-collector for PostgreSQL. STRICTLY READ-ONLY: every check is one SELECT inside BEGIN TRANSACTION READ ONLY,
# output — JSON Lines and manifest.json. Spec: docs/spec/check-pack-format.md (section 5.9).
# Needs bash 3.0+, POSIX awk/sed/grep and psql (any version that connects to the server). No python/jq/perl.
# Checks of scope database run in every database of the cluster that accepts connections (one psql per check and base).
# OS checks (pack os, Linux): only on the database server itself, read-only shell fragments (lib/os_run.sh).
# Not set -e on purpose: one failing check must not stop the run.

HERE=$(cd "$(dirname "$0")" && pwd)
. "$HERE/lib/common.sh"
. "$HERE/lib/container.sh"

VERSION=$(cat "$HERE/VERSION" 2>/dev/null || echo unknown)
TAB=$(printf '\t')
US=$(printf '\037')

CONNECT=''
DATABASES=''
PACKS=''
CHECKS=''
EXCLUDE=''
OUT_DIR=.
LIST=0
OS_ANSWER=auto
CLOUD_ANSWER=auto
SAMPLE_ANSWER=auto
SAMPLE_INTERVAL=${DBTUN_ASH_INTERVAL:-10}   # seconds between pg_stat_activity samples (as ASH)
PSQL=${PSQL:-psql}
JOB_FILE=''
JOB_ID=''
JOB_SNAPSHOT=''
JOB_BASELINE=''
JOB_PARAMS=''
JOB_DBID=''
JOB_CONTAINER=''

usage() {
    cat <<'EOF'
Usage: ./collect.sh [options]
  --connect STR        libpq connection string key=value, e.g. 'host=db01 port=5432 user=dbtun dbname=postgres';
                       a bare word is a database name. Default — psql defaults: local socket and the OS user (run as
                       postgres), PGHOST/PGPORT/PGUSER/PGDATABASE. Password — only ~/.pgpass or PGPASSWORD
  --databases LIST     checks of each database (tables, indexes, keys, extensions) only in these databases, comma
                       separated (default: every database that accepts connections, except templates)
  --packs LIST         packs to run, comma separated (default: all), e.g. perf,inv
  --checks LIST        run only these check ids, comma separated
  --exclude LIST       check ids to skip, comma separated
  --out DIR            where to create the run directory (default: .)
  --os auto|yes|no     OS checks (pack os, Linux): auto (default) — only when the server is this machine (socket,
                       localhost or this host name in --connect / PGHOST); yes — always; no — never
  --cloud auto|no|NAME managed service of a cloud provider (no server files, no OS, settings in the provider console):
                       auto (default) — by the provider roles and functions (rds, aurora, cloudsql, azure, yandex);
                       NAME — rds, aurora, yandex, cloudsql, azure or managed (another provider); no — not a cloud
  --sample auto|N|Ns   sample before the checks: pg_stat_statements, pg_stat_database, pg_stat_user_tables at the start
                       and at the end, pg_stat_activity every 10 s — for N minutes (Ns — seconds); auto — 10 minutes,
                       0 — no sample (only counters accumulated since the last reset)
  --job FILE           targeted run by a job of the service (dbtun-job/1): only the checks of the job with its
                       parameters (queryid lists, schema.table.column names revealed on this server — a job file from
                       the web: dbtun-prep job FILE first); every value is checked against the pattern of the parameter
  --jobs DIR           run every job file in DIR (dbtun-prep pull writes them to ~/dbtun/jobs), each as --job; with
                       --send it first takes the jobs issued for this server's databases (dbtun-prep pull --jobs-only)
  --list               show which checks would run and why others are skipped; run nothing
  --docker NAME        the database runs in Docker container NAME: run this on the host — the collector is copied
                       into the container, runs there as postgres, the run directory comes back to --out on this host;
                       nothing stays in the container (the key and dbtun-prep stay on the host)
  --podman NAME        the same with Podman (DBTUN_DOCKER — another command, e.g. "sudo docker")
  --exec-user USER     the OS user in the container for --docker and --podman (default postgres)
  --send               after the run: pack it with dbtun-prep (pseudonyms, encryption) and send it to the service with
                       the upload key (~/.dbtun/upload.token) — one command for cron; the raw run directory with real
                       names is deleted (--keep-raw — keep it); exit 3 — the service is unreachable, the archive stays
  --keep-raw           with --send: keep the raw run directory
  --allow-http         with --send: the service is on plain http (development stand only)
Connect to the database where pg_stat_statements is created (usually postgres): its view shows the whole cluster.
Environment: PGPASSWORD, PGPASSFILE, PGCONNECT_TIMEOUT (default 10), DBTUN_TIMEOUT_CAP (upper limit for every check
             timeout, seconds), PSQL (path to psql)
Exit: 0 — done; 1 — some checks failed; 2 — refused (options, connection, job); 3 — not sent (the archive stays);
      4 — the job is for another cluster (its db block names another system identifier), nothing collected
EOF
}

need_val() { [ "$2" -ge 2 ] || fatal "option $1 needs a value"; }

# задания из каталога (lib/common.sh: jobs_main) — каждое этим же collect.sh с --job
if jobs_wanted "$@"; then
    jobs_main "$HERE/collect.sh" "$@"
    exit $?
fi

# база в контейнере: этот запуск — на хосте, сам сбор — внутри контейнера (lib/container.sh)
if container_wanted "$@"; then
    container_mode postgres "$@"
    exit $?
fi
RUNTIME=$(detect_runtime)

while [ $# -gt 0 ]; do
    case "$1" in
        --connect)   need_val "$1" $#; CONNECT=$2; shift 2 ;;
        --databases) need_val "$1" $#; DATABASES=$2; shift 2 ;;
        --packs)     need_val "$1" $#; PACKS=$2; shift 2 ;;
        --checks)    need_val "$1" $#; CHECKS=$2; shift 2 ;;
        --exclude)   need_val "$1" $#; EXCLUDE=$2; shift 2 ;;
        --out)       need_val "$1" $#; OUT_DIR=$2; shift 2 ;;
        --os)        need_val "$1" $#; OS_ANSWER=$2; shift 2 ;;
        --sample)    need_val "$1" $#; SAMPLE_ANSWER=$2; shift 2 ;;
        --cloud)     need_val "$1" $#; CLOUD_ANSWER=$2; shift 2 ;;
        --job)       need_val "$1" $#; JOB_FILE=$2; shift 2 ;;
        --list)      LIST=1; shift ;;
        --send)      SEND=1; shift ;;
        --keep-raw)  KEEP_RAW=1; shift ;;
        --allow-http) ALLOW_HTTP=1; shift ;;
        -h|--help)   usage; exit 0 ;;
        *)           usage >&2; fatal "unknown option: $1" ;;
    esac
done

[ -f "$HERE/index.tsv" ] || fatal "index.tsv not found: run collect.sh from a built release (collector/build/build.py)"
if [ -n "$JOB_FILE" ]; then
    [ -z "$PACKS$CHECKS$EXCLUDE" ] || fatal "--job runs the checks of the job: do not combine it with --packs, --checks, --exclude"
    [ -f "$JOB_FILE" ] || fatal "job file not found: $JOB_FILE"
    [ -f "$HERE/params.tsv" ] || fatal "params.tsv not found: this release does not run jobs"
fi
case "$OS_ANSWER" in auto|yes|no) ;; *) fatal "--os must be auto, yes or no" ;; esac
case "$CLOUD_ANSWER" in auto|no|rds|aurora|yandex|cloudsql|azure|managed) ;;
    *) fatal "--cloud must be auto, no, rds, aurora, yandex, cloudsql, azure or managed" ;; esac
case "${SAMPLE_ANSWER%s}" in auto) ;; ''|*[!0-9]*) fatal "--sample must be auto, minutes (10) or seconds (30s)" ;; esac
case "$SAMPLE_ANSWER" in
    auto) SAMPLE_S=600 ;;
    *s)   SAMPLE_S=${SAMPLE_ANSWER%s} ;;
    *)    SAMPLE_S=$((SAMPLE_ANSWER * 60)) ;;
esac

# conn_q VALUE -> value quoted for a libpq connection string: \ -> \\, ' -> \'
conn_q() { printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e "s/'/\\\\'/g"; }

case "$CONNECT" in
    *://*) fatal "use key=value in --connect (host=... dbname=...), not a URI" ;;
    *=*)   ;;
    '')    ;;
    *)     CONNECT="dbname='$(conn_q "$CONNECT")'" ;;
esac
if printf '%s' "$CONNECT" | tr 'A-Z' 'a-z' | grep -q 'password[[:space:]]*='; then
    fatal "password in --connect is not allowed: use ~/.pgpass or PGPASSWORD"
fi

export LC_ALL=C
export PGCLIENTENCODING=UTF8
export PGAPPNAME=dbtun-collector
export PGCONNECT_TIMEOUT=${PGCONNECT_TIMEOUT:-10}
umask 077

command -v "$PSQL" >/dev/null 2>&1 || fatal "psql not found: add the PostgreSQL bin directory to PATH (or PSQL=...)"

RUN_ID="$(date -u +%Y%m%dT%H%M%SZ)-$(printf '%04x' $RANDOM)"
if [ "$LIST" = 1 ]; then
    RUN_DIR="$OUT_DIR/.dbtun-list-$$"
else
    RUN_DIR="$OUT_DIR/dbtun-run-$RUN_ID"
fi
mkdir -p "$RUN_DIR/data" "$RUN_DIR/log" || fatal "cannot create $RUN_DIR"
RUN_DIR=$(cd "$RUN_DIR" && pwd)
if [ "$LIST" = 1 ]; then
    trap 'rm -rf "$RUN_DIR"' EXIT
    trap 'exit 141' PIPE HUP INT TERM
fi
LOG_FILE="$RUN_DIR/log/collector.log"
: > "$LOG_FILE"
CHECKS_PART="$RUN_DIR/log/checks.part"
: > "$CHECKS_PART"
DB_LIST="$RUN_DIR/log/databases.txt"
: > "$DB_LIST"
STARTED=$(date -u +%Y-%m-%dT%H:%M:%SZ)
FAILED=0
N_OK=0
N_SKIP=0
VNUM=0
PGSS_SCHEMA=''
PGSS_QUIET=0

# conn_for DB -> connection string for database DB ('' — as given); a later dbname= overrides an earlier one
conn_for() {
    if [ -z "$1" ]; then
        printf '%s' "$CONNECT"
    else
        printf "%s dbname='%s'" "$CONNECT" "$(conn_q "$1")"
    fi
}

# psql_script FILE TIMEOUT -> session settings, read-only transaction, the file (psql reads it from stdin)
psql_script() {
    printf '%s\n' "SET statement_timeout = '${2}s';" "SET TimeZone = 'UTC';" 'SET standard_conforming_strings = on;' \
        "SET search_path = pg_catalog${PGSS_SCHEMA:+, $PGSS_SCHEMA};"
    [ "$VNUM" -ge 903 ] && printf '%s\n' "SET lock_timeout = '5s';"
    # запросы самого коллектора — не в pg_stat_statements (параметр меняет только суперпользователь)
    [ "$PGSS_QUIET" = 1 ] && printf '%s\n' "SET pg_stat_statements.track = 'none';"
    printf '%s\n' 'BEGIN TRANSACTION READ ONLY;'
    cat "$1"
    printf '%s\n' 'COMMIT;'
}

# run_psql FILE DB TIMEOUT OUT ERR [PSQL_ARGS...] -> exit code of psql, 124 on timeout; PSQL_ARGS — параметры задания
# (-v dbtun_<имя>=<значения через запятую>: в варианте — :'dbtun_<имя>', psql сам экранирует литерал)
run_psql() {
    _f=$1; _db=$2; _t=$3; _o=$4; _e=$5
    shift 5
    _pa=("$@")
    _conn=$(conn_for "$_db")
    if [ -n "$_conn" ]; then set -- -d "$_conn" "${_pa[@]}"; else set -- "${_pa[@]}"; fi
    rm -f "$_o.timeout"
    if command -v timeout >/dev/null 2>&1; then
        psql_script "$_f" "$_t" | timeout $((_t + 15)) "$PSQL" -X -q -A -t -w -v ON_ERROR_STOP=1 -v VERBOSITY=verbose \
            "$@" > "$_o" 2> "$_e"
        return $?
    fi
    psql_script "$_f" "$_t" | "$PSQL" -X -q -A -t -w -v ON_ERROR_STOP=1 -v VERBOSITY=verbose "$@" > "$_o" 2> "$_e" &
    _pid=$!
    ( _n=0
      while [ $_n -lt $((_t + 15)) ]; do
          sleep 1
          kill -0 $_pid 2>/dev/null || exit 0
          _n=$((_n + 1))
      done
      : > "$_o.timeout"
      kill -9 $_pid 2>/dev/null ) &
    _wd=$!
    wait $_pid
    _rc=$?
    kill $_wd 2>/dev/null
    wait $_wd 2>/dev/null
    if [ -f "$_o.timeout" ]; then
        rm -f "$_o.timeout"
        return 124
    fi
    return $_rc
}

# run_os FILE TIMEOUT OUT ERR -> exit code of the OS check variant, 124 on timeout
run_os() {
    rm -f "$3.timeout"
    if command -v timeout >/dev/null 2>&1; then
        timeout "$2" "${BASH:-bash}" "$HERE/lib/os_run.sh" "$1" > "$3" 2> "$4" < /dev/null
        return $?
    fi
    "${BASH:-bash}" "$HERE/lib/os_run.sh" "$1" > "$3" 2> "$4" < /dev/null &
    _pid=$!
    ( _n=0
      while [ $_n -lt "$2" ]; do
          sleep 1
          kill -0 $_pid 2>/dev/null || exit 0
          _n=$((_n + 1))
      done
      : > "$3.timeout"
      kill -9 $_pid 2>/dev/null ) &
    _wd=$!
    wait $_pid
    _rc=$?
    kill $_wd 2>/dev/null
    wait $_wd 2>/dev/null
    if [ -f "$3.timeout" ]; then
        rm -f "$3.timeout"
        return 124
    fi
    return $_rc
}

# pg_error FILE... -> first error line of psql / the server
pg_error() {
    cat "$@" 2>/dev/null | grep -E '(ERROR|FATAL|PANIC):|psql: |could not connect|connection to server' | head -n 1 | cut -c 1-300
}
# pg_code MESSAGE -> SQLSTATE (with VERBOSITY verbose: "ERROR:  42P01: ...")
pg_code() { printf '%s' "$1" | grep -oE '(ERROR|FATAL|PANIC): +[0-9A-Z]{5}:' | head -n 1 | sed 's/.* \([0-9A-Z]*\):$/\1/'; }

# ctx_run FILE -> loads CTX_* variables from "R<US>key<US>value" lines; D lines (databases) go to $DB_LIST
ctx_run() {
    _out="$RUN_DIR/log/ctx_$1.out"
    _err="$RUN_DIR/log/ctx_$1.err"
    run_psql "$HERE/context/$1" '' 120 "$_out" "$_err"
    _rc=$?
    if [ $_rc -ne 0 ] || ! grep -q '^#dbtun-end' "$_out"; then
        CTX_ERROR="$(pg_error "$_out" "$_err")"
        [ -n "$CTX_ERROR" ] || CTX_ERROR="exit code $_rc"
        log "context $1 failed: $CTX_ERROR"
        return 1
    fi
    awk -F"$US" -v q="'" '$1 == "R" && $2 ~ /^[a-z_]+$/ { v = $3; gsub(q, "", v); print "CTX_" $2 "=" q v q }' \
        "$_out" > "$RUN_DIR/log/ctx_$1.sh"
    . "$RUN_DIR/log/ctx_$1.sh"
    awk -F"$US" '$1 == "D" && NF == 2 { print $2 }' "$_out" >> "$DB_LIST"
    rm -f "$_out" "$_err" "$RUN_DIR/log/ctx_$1.sh"
    return 0
}

in_list() { [ -n "$2" ] || return 1; case ",$2," in *",$1,"*) return 0 ;; esac; return 1; }

# --- Job of the service (dbtun-job/1, spec §6): lib/common.sh — job_load; names of the job are revealed here by dbtun-prep
if [ -n "$JOB_FILE" ]; then
    job_load "$JOB_FILE"
    log "job $JOB_ID: checks $CHECKS (snapshot $JOB_SNAPSHOT)"
fi

# 1.10 -> 110, 1.4 -> 104
ext_num() { printf '%s\n' "$1" | awk -F. '{ printf "%d\n", $1 * 100 + $2 }'; }

# --- Stage 0: context -----------------------------------------------------------------------------------
log "dbtun-collector (postgres) $VERSION, run $RUN_ID"
if ! ctx_run ctx_version.sql; then
    printf 'dbtun-collector: cannot connect or read the server version: %s\n' "$CTX_ERROR" >&2
    rm -rf "$RUN_DIR"
    exit 2
fi
case "$CTX_version_num" in ''|*[!0-9]*) rm -rf "$RUN_DIR"; fatal "bad server_version_num: '$CTX_version_num'" ;; esac
# 90624 -> 906, 100005 -> 1000, 160004 -> 1600 (from 10 the second number is the minor release)
if [ "$CTX_version_num" -ge 100000 ]; then
    VNUM=$((CTX_version_num / 10000 * 100))
else
    VNUM=$((CTX_version_num / 10000 * 100 + CTX_version_num / 100 % 100))
fi
if [ "$VNUM" -lt 906 ]; then
    rm -rf "$RUN_DIR"
    fatal "PostgreSQL with server_version_num $CTX_version_num is not supported: 9.6 or newer is needed"
fi
if ! ctx_run ctx_base.sql; then
    printf 'dbtun-collector: cannot read base context: %s\n' "$CTX_ERROR" >&2
    rm -rf "$RUN_DIR"
    exit 2
fi
# Postgres Pro: edition (enterprise — 64-bit transaction ids); managed cloud service — by roles or --cloud
CTX_pgpro_edition=''
if [ "${CTX_pgpro:-false}" = true ]; then
    ctx_run ctx_pgpro.sql || log "WARN: pgpro_edition() is not available"
fi
CTX_pgpro_edition=$(printf '%s' "$CTX_pgpro_edition" | tr 'A-Z' 'a-z')
case "$CTX_pgpro_edition" in *[!a-z0-9_-]*) CTX_pgpro_edition='' ;; esac
case "$CLOUD_ANSWER" in
    auto) CLOUD=${CTX_cloud:-} ;;
    no)   CLOUD='' ;;
    *)    CLOUD=$CLOUD_ANSWER ;;
esac
case "$CLOUD" in ''|rds|aurora|yandex|cloudsql|azure|managed) ;; *) CLOUD='' ;; esac
CTX_dbid=''
ctx_run ctx_ident.sql || log "WARN: pg_control_system() is not available; the cluster identifier is unknown"
case "$CTX_dbid" in ''|*[!0-9-]*) CTX_dbid='' ;; esac
# задание с базой (dbtun-prep pull): другой кластер этого сервера — не собирать, код 4 (--jobs оставит файл ему)
if [ -n "$JOB_DBID" ] && { [ "$JOB_DBID" != "$CTX_dbid" ] || [ -n "$JOB_CONTAINER" ]; }; then
    log "job $JOB_ID is for the cluster with system identifier $JOB_DBID; this connection is ${CTX_dbid:-unknown} — skipped"
    rm -rf "$RUN_DIR"
    exit 4
fi
CTX_db_total=''
ctx_run ctx_dbs.sql || log "WARN: the list of databases is not available; checks of each database use only $CTX_db_name"
[ -s "$DB_LIST" ] || printf '%s\n' "$CTX_db_name" > "$DB_LIST"

# pg_stat_statements: created in this database and its library loaded; the view columns follow the extension version
PGSS_OK=0
PGSS_NUM=0
CTX_pgss_version=${CTX_pgss_version:-}
CTX_pgss_reset=''
if [ -n "$CTX_pgss_version" ]; then
    PGSS_SCHEMA=${CTX_pgss_schema:-}
    PGSS_NUM=$(ext_num "$CTX_pgss_version")
    if ctx_run ctx_pgss.sql; then
        PGSS_OK=1
        [ "$CTX_superuser" = true ] && PGSS_QUIET=1
        [ "$PGSS_NUM" -ge 109 ] && { ctx_run ctx_pgss_info.sql || log "WARN: pg_stat_statements_info is not available"; }
    else
        log "WARN: pg_stat_statements $CTX_pgss_version is created, but the view does not work (shared_preload_libraries?)"
    fi
fi

# databases for checks of scope database: --databases filters the list of the context
if [ -n "$DATABASES" ]; then
    _all="$RUN_DIR/log/databases.all"
    mv "$DB_LIST" "$_all"
    : > "$DB_LIST"
    _oifs=$IFS
    IFS=,
    for _d in $DATABASES; do
        if grep -qxF -- "$_d" "$_all"; then printf '%s\n' "$_d" >> "$DB_LIST"; else log "WARN: database $_d is not available for checks"; fi
    done
    IFS=$_oifs
    rm -f "$_all"
fi
N_DBS=$(grep -c '' "$DB_LIST")

UB=$(printf '%s' "$CTX_banner" | tr 'a-z' 'A-Z')
case "$UB" in
    *TANTOR*)   EDITION=TANTOR ;;
    *PANGOLIN*) EDITION=PANGOLIN ;;
    *)          if [ "${CTX_pgpro:-false}" = true ]; then EDITION=PGPRO; else EDITION=COMMUNITY; fi ;;
esac
[ "$CTX_in_recovery" = true ] && ROLE=STANDBY || ROLE=PRIMARY

# host of the server: host= of --connect or PGHOST; a socket directory (/...) or nothing — this machine
DB_HOST=$(printf '%s\n' "$CONNECT" | awk '{ for (i = 1; i <= NF; i++) if ($i ~ /^host=/) { v = substr($i, 6); gsub(/\047/, "", v); print v; exit } }')
[ -n "$DB_HOST" ] || DB_HOST=${PGHOST:-}
THIS_HOST=$(hostname 2>/dev/null || uname -n)
short_host() { printf '%s' "$1" | tr 'A-Z' 'a-z' | sed 's/\..*//'; }
case "$DB_HOST" in
    ''|/*|localhost|127.*|::1) DB_LOCAL=1; DB_HOST=$THIS_HOST ;;
    *) if [ "$(short_host "$DB_HOST")" = "$(short_host "$THIS_HOST")" ]; then DB_LOCAL=1; else DB_LOCAL=0; fi ;;
esac

# OS checks: Linux only and, by default, only on the database server itself (socket, localhost or this host name)
OS_NAME=$(uname -s 2>/dev/null | tr 'A-Z' 'a-z')
OS_OK=0
OS_REASON=''
if [ "$OS_ANSWER" = no ]; then
    OS_REASON=os_off
elif [ -n "$CLOUD" ] && [ "$OS_ANSWER" = auto ]; then
    OS_REASON=cloud
elif [ "$OS_NAME" != linux ]; then
    OS_REASON=no_os_access
elif [ "$OS_ANSWER" = auto ] && [ "$DB_LOCAL" != 1 ]; then
    OS_REASON=not_db_host
else
    OS_OK=1
fi
# каталоги кластера для проверок ОС: данные, WAL, табличные пространства, журнал сервера, архив WAL (только каталог
# из archive_command) — файл "роль<TAB>каталог", удаляется в конце запуска
PATHS_FILE="$RUN_DIR/log/paths.tsv"
: > "$PATHS_FILE"
if [ "$OS_OK" = 1 ] && [ "$LIST" = 0 ] && { [ -z "$PACKS" ] || in_list os "$PACKS"; }; then
    _out="$RUN_DIR/log/ctx_paths.out"
    _err="$RUN_DIR/log/ctx_paths.err"
    run_psql "$HERE/context/ctx_paths.sql" '' 60 "$_out" "$_err"
    if [ $? -eq 0 ] && grep -q '^#dbtun-end' "$_out"; then
        awk -F"$US" '$1 == "P" && $3 ~ /^\// { print $2 "\t" $3 }' "$_out" >> "$PATHS_FILE"
    else
        log "WARN: context ctx_paths.sql failed: $(pg_error "$_out" "$_err")"
    fi
    rm -f "$_out" "$_err"
fi
export DBTUN_PATHS="$PATHS_FILE"
export DBTUN_DBMS=postgres

# --- Sample: two snapshots of the cumulative views and sessions every 10 s (sample/*.sql, sample/convert.awk) -----
SAMPLE_OK=0
SAMPLE_REAL=''
SAMPLE_BEGIN=''
SAMPLE_END=''
SAMPLE_DIR="$RUN_DIR/log/sample"
# sample_snap PHASE -> appends the snapshot (pg_stat_statements if it works, pg_stat_database, pg_stat_user_tables
# of every database of the checks) to SAMPLE_DIR/snapPHASE.tsv; 1 if the database snapshot failed
sample_snap() {
    _sf="$SAMPLE_DIR/snap$1.tsv"
    : > "$_sf"
    _ok=0
    if [ "$PGSS_OK" = 1 ]; then
        if [ "$PGSS_NUM" -ge 111 ]; then _pf=pgss-1.11.sql; elif [ "$PGSS_NUM" -ge 109 ]; then _pf=pgss-1.9.sql
        elif [ "$PGSS_NUM" -ge 108 ]; then _pf=pgss-1.8.sql; else _pf=pgss-1.4.sql; fi
        run_psql "$HERE/sample/$_pf" '' 120 "$SAMPLE_DIR/o" "$SAMPLE_DIR/e"
        if [ $? -eq 0 ] && grep -q '^#dbtun-end' "$SAMPLE_DIR/o"; then grep -E '^(T|S)' "$SAMPLE_DIR/o" >> "$_sf"
        else log "WARN: sample: pg_stat_statements snapshot $1 failed: $(pg_error "$SAMPLE_DIR/o" "$SAMPLE_DIR/e")"; fi
    fi
    if [ "$VNUM" -ge 1400 ]; then _df=db-14.sql; else _df=db-9.6.sql; fi
    run_psql "$HERE/sample/$_df" '' 60 "$SAMPLE_DIR/o" "$SAMPLE_DIR/e"
    if [ $? -eq 0 ] && grep -q '^#dbtun-end' "$SAMPLE_DIR/o"; then grep -E '^(T|S)' "$SAMPLE_DIR/o" >> "$_sf"; _ok=1
    else log "WARN: sample: pg_stat_database snapshot $1 failed: $(pg_error "$SAMPLE_DIR/o" "$SAMPLE_DIR/e")"; fi
    while IFS= read -r _sdb; do
        run_psql "$HERE/sample/tables.sql" "$_sdb" 120 "$SAMPLE_DIR/o" "$SAMPLE_DIR/e" < /dev/null
        if [ $? -eq 0 ] && grep -q '^#dbtun-end' "$SAMPLE_DIR/o"; then grep -E '^(T|S)' "$SAMPLE_DIR/o" >> "$_sf"
        else log "WARN: sample: tables of $_sdb, snapshot $1 failed: $(pg_error "$SAMPLE_DIR/o" "$SAMPLE_DIR/e")"; fi
    done < "$DB_LIST"
    rm -f "$SAMPLE_DIR/o" "$SAMPLE_DIR/e"
    [ "$_ok" = 1 ]
}
# run_sample -> 0 and SAMPLE_DIR/<check>.out; 1 when the snapshots failed
run_sample() {
    mkdir -p "$SAMPLE_DIR"
    if [ "$VNUM" -ge 1400 ]; then _af=act-14.sql; elif [ "$VNUM" -ge 1000 ]; then _af=act-10.sql; else _af=act-9.6.sql; fi
    log "sample: ${SAMPLE_S}s — counters at the start and at the end, pg_stat_activity every ${SAMPLE_INTERVAL}s"
    SAMPLE_BEGIN=$(date -u +%Y-%m-%dT%H:%M:%SZ)
    _t0=$(date +%s)
    sample_snap 0 || return 1
    : > "$SAMPLE_DIR/act.tsv"
    _n=0
    while :; do
        _n=$((_n + 1))
        run_psql "$HERE/sample/$_af" '' 30 "$SAMPLE_DIR/o" "$SAMPLE_DIR/e"
        awk -F"$US" -v n="$_n" '$1 == "A" { print n "\037" $0 }' "$SAMPLE_DIR/o" >> "$SAMPLE_DIR/act.tsv"
        _el=$(( $(date +%s) - _t0 ))
        [ "$_el" -ge "$SAMPLE_S" ] && break
        _left=$((SAMPLE_S - _el))
        [ "$_left" -gt "$SAMPLE_INTERVAL" ] && _left=$SAMPLE_INTERVAL
        sleep "$_left"
    done
    rm -f "$SAMPLE_DIR/o" "$SAMPLE_DIR/e"
    sample_snap 1 || return 1
    SAMPLE_END=$(date -u +%Y-%m-%dT%H:%M:%SZ)
    SAMPLE_REAL=$(( $(date +%s) - _t0 ))
    awk -v dir="$SAMPLE_DIR" -f "$HERE/sample/convert.awk" "$SAMPLE_DIR/snap0.tsv" "$SAMPLE_DIR/snap1.tsv" \
        "$SAMPLE_DIR/act.tsv"
    [ "$PGSS_OK" = 1 ] || rm -f "$SAMPLE_DIR/pg.perf.statements_delta.out"    # проверка пропускается: no_extension
    log "sample: $SAMPLE_BEGIN .. $SAMPLE_END (${SAMPLE_REAL}s, $_n session samples)"
    return 0
}
# sample_wanted: a check with a sample variant passes --packs, --checks and --exclude
sample_wanted() {
    while IFS="$TAB" read -r _id _sch _pk _vr _fl _vmin _vmax _rq _rest; do
        [ "$_rq" = sample ] || continue
        if [ -n "$PACKS" ] && ! in_list "$_pk" "$PACKS"; then continue; fi
        if [ -n "$CHECKS" ] && ! in_list "$_id" "$CHECKS"; then continue; fi
        in_list "$_id" "$EXCLUDE" && continue
        return 0
    done < "$HERE/index.tsv"
    return 1
}
if [ "$SAMPLE_S" -gt 0 ] && sample_wanted; then
    if [ "$LIST" = 1 ]; then
        SAMPLE_OK=1
        log "sample: ${SAMPLE_S}s would run before the checks (--sample 0 to skip)"
    elif run_sample; then
        SAMPLE_OK=1
    else
        log "WARN: sample failed — the checks of the sample have no data, counters since the last reset remain"
    fi
fi

log "target: PostgreSQL $CTX_version $EDITION${CTX_pgpro_edition:+ $CTX_pgpro_edition}, $ROLE, database $CTX_db_name, superuser=$CTX_superuser monitor=$CTX_monitor${CLOUD:+, cloud $CLOUD}${RUNTIME:+, in a $RUNTIME container}"
log "pg_stat_statements: ${CTX_pgss_version:-not created} $([ "$PGSS_OK" = 1 ] && echo '(works)')"
log "databases for checks of each database: $N_DBS of ${CTX_db_total:-?}"
log "os checks: $OS_NAME, $([ "$OS_OK" = 1 ] && echo on || echo "off ($OS_REASON)")"

# --- Checks ---------------------------------------------------------------------------------------------

record_skip() {
    N_SKIP=$((N_SKIP + 1))
    if [ "$LIST" = 1 ]; then
        printf 'SKIP  %-34s %s\n' "$1" "$3"
        return
    fi
    printf '{"id": "%s", "schema": %s, "status": "skipped", "reason": "%s"}\n' "$1" "$2" "$3" >> "$CHECKS_PART"
}

match_variant() {
    REASON=''
    if [ "$VNUM" -lt "$vmin" ] || { [ "$vmax" != "-" ] && [ "$VNUM" -ge "$vmax" ]; }; then
        REASON=version; return 1
    fi
    [ "$req" = "-" ] && return 0
    _oifs=$IFS
    IFS=,
    for _r in $req; do
        case "$_r" in
            os:linux)  [ "$OS_OK" = 1 ] || REASON=$OS_REASON ;;
            sample)    [ "$SAMPLE_OK" = 1 ] || REASON=no_sample ;;
            superuser) [ "$CTX_superuser" = true ] || REASON=no_privilege ;;
            monitor)   [ "$CTX_superuser" = true ] || [ "$CTX_monitor" = true ] || REASON=no_privilege ;;
            ext:pg_stat_statements) [ "$PGSS_OK" = 1 ] || REASON=no_extension ;;
            extv:pg_stat_statements:*)
                _rest=${_r#extv:pg_stat_statements:}
                _emin=${_rest%%:*}
                _emax=${_rest#*:}
                if [ "$PGSS_NUM" -lt "$_emin" ] || { [ "$_emax" != "-" ] && [ "$PGSS_NUM" -ge "$_emax" ]; }; then
                    REASON=version
                fi ;;
            ext:*|extv:*) REASON=no_extension ;;
            *)         REASON=unknown_requirement ;;
        esac
        [ -n "$REASON" ] && break
    done
    IFS=$_oifs
    [ -z "$REASON" ]
}

# run_check: one check; scope database — in every database of $DB_LIST, rows of all databases in one file
run_check() {
    _data="$RUN_DIR/data/$id.jsonl"
    : > "$_data"
    _tmo=$tmo
    case "${DBTUN_TIMEOUT_CAP:-}" in
        ''|*[!0-9]*) ;;
        *) [ "$DBTUN_TIMEOUT_CAP" -lt "$_tmo" ] && _tmo=$DBTUN_TIMEOUT_CAP ;;
    esac
    _dbs="$RUN_DIR/log/$id.dbs"
    if [ "$scope" = database ]; then cp "$DB_LIST" "$_dbs"; else printf '\n' > "$_dbs"; fi
    _pv=()
    if [ "$params" != - ]; then
        for _p in $(printf '%s' "$params" | tr ',' ' '); do
            _pv[${#_pv[@]}]=-v
            _pv[${#_pv[@]}]="dbtun_$_p=$(awk -F"$TAB" -v c="$id" -v p="$_p" '$1 == c && $2 == p { printf "%s%s", s, $3; s = "," }' "$JOB_PARAMS")"
        done
    fi
    log "run  $id ($variant, timeout ${_tmo}s$([ "$scope" = database ] && echo ", $N_DBS databases"))"
    _t0=$(date +%s)
    _rows=0; _tr=false; _nok=0; _nfail=0; _status=''; _code=''; _msg=''
    _i=0
    while IFS= read -r _db; do
        _i=$((_i + 1))
        _out="$RUN_DIR/log/$id.$_i.out"
        _err="$RUN_DIR/log/$id.$_i.stderr"
        _st="$RUN_DIR/log/$id.$_i.stat"
        _part="$RUN_DIR/log/$id.$_i.jsonl"
        case "$file" in
            sample) : > "$_err"
                    if [ -f "$SAMPLE_DIR/$id.out" ]; then cp "$SAMPLE_DIR/$id.out" "$_out"
                    else : > "$_out"; echo "ERROR:  sample output for $id is missing" > "$_err"; false; fi ;;
            *.sh) run_os "$HERE/$file" "$_tmo" "$_out" "$_err" ;;
            *)    run_psql "$HERE/$file" "$_db" "$_tmo" "$_out" "$_err" "${_pv[@]}" < /dev/null ;;
        esac
        _rc=$?
        awk -v cols="$cols" -v maxrows="$maxr" -v statf="$_st" -f "$HERE/lib/to_jsonl.awk" "$_out" > "$_part"
        rows=0; truncated=0; endseen=0; bad=0
        [ -f "$_st" ] && . "$_st"
        _s=ok; _c=''; _m=''
        if [ $_rc -eq 124 ]; then
            _s=timeout
        elif [ $_rc -ne 0 ]; then
            _s=error
            _m=$(pg_error "$_out" "$_err")
            [ -n "$_m" ] || _m=$(grep -v '^[[:space:]]*$' "$_err" 2>/dev/null | tail -n 1 | cut -c 1-200)
            _c=$(pg_code "$_m")
            [ "$_c" = 57014 ] && _s=timeout
            [ -n "$_c" ] || _c="exit $_rc"
        elif [ "$endseen" != 1 ]; then
            _s=error; _c=no_end_marker
        elif [ "$bad" -gt 0 ]; then
            _s=error; _c=format; _m="$bad rows do not match the schema"
        fi
        if [ "$_s" = ok ]; then
            cat "$_part" >> "$_data"
            _rows=$((_rows + rows))
            [ "$truncated" = 1 ] && _tr=true
            _nok=$((_nok + 1))
            rm -f "$_out" "$_err"
        else
            _nfail=$((_nfail + 1))
            if [ -z "$_status" ]; then _status=$_s; _code=$_c; _msg=$_m; fi
            { [ "$scope" = database ] && printf '== database %s\n' "$_db"; cat "$_out" "$_err"; } >> "$RUN_DIR/log/$id.err" 2>/dev/null
            rm -f "$_out" "$_err"
        fi
        rm -f "$_st" "$_part"
    done < "$_dbs"
    rm -f "$_dbs"
    _el=$(( $(date +%s) - _t0 ))
    _extra=''
    [ "$scope" = database ] && _extra=", \"databases\": $_i, \"failed_dbs\": $_nfail"
    if [ "$_nok" -eq 0 ]; then
        rm -f "$_data"
        printf '{"id": "%s", "schema": %s, "variant": "%s", "status": "%s", "code": "%s", "message": "%s", "elapsed_s": %s%s}\n' \
            "$id" "$schema" "$variant" "$_status" "$(json_str "$_code")" "$(json_str "$_msg")" "$_el" "$_extra" >> "$CHECKS_PART"
        FAILED=$((FAILED + 1))
        log "     $_status: $_code $_msg (details: log/$id.err)"
        return
    fi
    [ "$_nfail" -gt 0 ] && {
        FAILED=$((FAILED + 1))
        _extra="$_extra, \"code\": \"$(json_str "$_code")\", \"message\": \"$(json_str "$_msg")\""
        log "     $_nfail of $_i databases failed: $_code $_msg (details: log/$id.err)"
    }
    if [ "$_rows" -eq 0 ]; then
        rm -f "$_data"
        printf '{"id": "%s", "schema": %s, "variant": "%s", "status": "empty", "rows": 0, "elapsed_s": %s%s}\n' \
            "$id" "$schema" "$variant" "$_el" "$_extra" >> "$CHECKS_PART"
        log "     empty, ${_el}s"
    else
        printf '{"id": "%s", "schema": %s, "variant": "%s", "status": "ok", "rows": %s, "truncated": %s, "elapsed_s": %s, "file": "data/%s.jsonl", "sha256": "%s"%s}\n' \
            "$id" "$schema" "$variant" "$_rows" "$_tr" "$_el" "$id" "$(sha256_file "$_data")" "$_extra" >> "$CHECKS_PART"
        log "     ok, $_rows rows, ${_el}s"
    fi
    N_OK=$((N_OK + 1))
}

cur_id=''
cur_done=0
cur_reason=''
cur_schema=0
finish_check() {
    [ -n "$cur_id" ] || return 0
    [ "$cur_done" = 1 ] && return 0
    record_skip "$cur_id" "$cur_schema" "${cur_reason:-version}"
}

while IFS="$TAB" read -r id schema pack variant file vmin vmax req ed cdb mok tmo maxr params cols scope; do
    case "$id" in ''|'#'*) continue ;; esac
    if [ "$id" != "$cur_id" ]; then
        finish_check
        cur_id=$id; cur_schema=$schema; cur_done=0; cur_reason=''
        if [ -n "$PACKS" ] && ! in_list "$pack" "$PACKS"; then cur_done=1; continue; fi
        if [ -n "$CHECKS" ] && ! in_list "$id" "$CHECKS"; then cur_done=1; continue; fi
        if in_list "$id" "$EXCLUDE"; then record_skip "$id" "$schema" excluded; cur_done=1; continue; fi
    fi
    [ "$cur_done" = 1 ] && continue
    # проверка с параметром задания — только по заданию (--job): списка значений в обычном запуске нет
    if [ "$params" != - ] && [ -z "$JOB_FILE" ]; then cur_done=1; continue; fi
    if match_variant; then
        cur_done=1
        if [ "$file" = sample ] && [ "$PGSS_OK" != 1 ] && [ "$id" = pg.perf.statements_delta ]; then
            record_skip "$id" "$schema" no_extension
        elif [ "$LIST" = 1 ]; then
            printf 'RUN   %-34s %s%s\n' "$id" "$variant" "$([ "$scope" = database ] && echo " ($N_DBS databases)")"
        else
            run_check
        fi
    elif [ "$REASON" != version ] && [ -z "$cur_reason" ]; then
        cur_reason=$REASON
    fi
done < "$HERE/index.tsv"
finish_check

if [ "$LIST" = 1 ]; then
    rm -rf "$RUN_DIR"
    exit 0
fi

# --- Manifest -------------------------------------------------------------------------------------------
jlist() {
    [ -n "$1" ] || { printf '[]'; return; }
    printf '%s' "$1" | awk -F, '{ printf "["; for (i = 1; i <= NF; i++) printf "%s\"%s\"", (i > 1 ? ", " : ""), $i; printf "]" }'
}
jnum() { case "$1" in ''|*[!0-9]*) printf 'null' ;; *) printf '%s' "$1" ;; esac; }
jstr() { case "$1" in ''|-) printf 'null' ;; *) printf '"%s"' "$(json_str "$1")" ;; esac; }
jbool() { [ "$1" = true ] && printf 'true' || printf 'false'; }

FINISHED=$(date -u +%Y-%m-%dT%H:%M:%SZ)
if [ -n "$CTX_pgss_version" ]; then
    PGSS_JSON=$(printf '{"pg_stat_statements": {"version": %s, "works": %s, "reset": %s}}' "$(jstr "$CTX_pgss_version")" \
        "$( [ "$PGSS_OK" = 1 ] && echo true || echo false)" "$(jstr "$CTX_pgss_reset")")
else
    PGSS_JSON='{}'
fi
{
    printf '{\n'
    printf '  "format": "dbtun-run/1",\n'
    printf '  "run_id": "%s",\n' "$RUN_ID"
    if [ -n "$JOB_FILE" ]; then
        printf '  "kind": "targeted",\n'
        printf '  "baseline_run": %s,\n' "$(jstr "$JOB_BASELINE")"
        printf '  "job": {"id": "%s", "snapshot": "%s"},\n' "$JOB_ID" "$JOB_SNAPSHOT"
    else
        printf '  "kind": "baseline",\n'
        printf '  "baseline_run": null,\n'
    fi
    printf '  "collector": {"dbms": "postgres", "version": "%s"},\n' "$VERSION"
    printf '  "started_at": "%s",\n' "$STARTED"
    printf '  "finished_at": "%s",\n' "$FINISHED"
    printf '  "params": {"packs": %s, "checks": %s, "window_days": null, "since": null, "excluded": %s},\n' \
        "$(jlist "$PACKS")" "$(jlist "$CHECKS")" "$(jlist "$EXCLUDE")"
    printf '  "target": {\n'
    printf '    "dbms": "postgres", "version": %s, "version_num": %s, "edition": "%s", "cdb": false,\n' \
        "$(jstr "$CTX_version")" "$(jnum "$CTX_version_num")" "$EDITION"
    printf '    "role": "%s", "open_mode": null, "platform": %s,\n' "$ROLE" "$(jstr "$CTX_banner")"
    printf '    "dbid": %s, "db_name": %s, "instance": %s, "host": %s, "container": null,\n' \
        "$( [ -n "$CTX_dbid" ] && echo "$CTX_dbid" || echo null)" "$(jstr "$CTX_db_name")" "$(jstr "${CTX_cluster_name:-}")" \
        "$(jstr "$DB_HOST")"
    printf '    "startup_time": %s, "db_tz": "+00:00", "os_tz": "%s", "server_tz": %s,\n' "$(jstr "$CTX_startup_time")" \
        "$(date +%z)" "$(jstr "${CTX_server_tz:-}")"
    printf '    "superuser": %s, "monitor": %s,\n' "$(jbool "$CTX_superuser")" "$(jbool "${CTX_monitor:-false}")"
    printf '    "cloud": %s, "variant": %s, "runtime": %s,\n' "$( [ -n "$CLOUD" ] && jstr "$CLOUD" || echo null)" \
        "$( [ -n "$CTX_pgpro_edition" ] && jstr "$CTX_pgpro_edition" || echo null)" \
        "$( [ -n "$RUNTIME" ] && jstr "$RUNTIME" || echo null)"
    printf '    "extensions": %s,\n' "$PGSS_JSON"
    printf '    "databases": {"total": %s, "checked": %s},\n' "$(jnum "$CTX_db_total")" "$N_DBS"
    printf '    "os": {"name": %s, "checks": %s, "reason": %s},\n' "$(jstr "$OS_NAME")" \
        "$([ "$OS_OK" = 1 ] && echo true || echo false)" "$(jstr "$OS_REASON")"
    if [ "$SAMPLE_OK" = 1 ]; then
        printf '    "window": {"days": %s, "source": "sample", "sample_s": %s, "ash_interval_s": %s, "begin_time": %s, "end_time": %s, "stats_reset": %s}\n' \
            "$(awk -v s="$SAMPLE_REAL" 'BEGIN { printf "%.6f", (s > 0 ? s : 1) / 86400 }')" "$(jnum "$SAMPLE_REAL")" \
            "$SAMPLE_INTERVAL" "$(jstr "$SAMPLE_BEGIN")" "$(jstr "$SAMPLE_END")" "$(jstr "${CTX_stats_reset:-}")"
    else
        printf '    "window": {"days": null, "source": "cumulative", "stats_reset": %s}\n' "$(jstr "${CTX_stats_reset:-}")"
    fi
    printf '  },\n'
    printf '  "checks": [\n'
    sed -e '$!s/$/,/' -e 's/^/    /' "$CHECKS_PART"
    printf '  ]\n'
    printf '}\n'
} > "$RUN_DIR/manifest.json"
rm -f "$CHECKS_PART" "$DB_LIST" "$PATHS_FILE" "$JOB_PARAMS"
rm -rf "$SAMPLE_DIR"

log "done: $N_OK ok/empty, $N_SKIP skipped, $FAILED failed"
log "run directory: $RUN_DIR"
RC=0
[ "$FAILED" -gt 0 ] && RC=1
send_run "$RUN_DIR" $RC
exit $?
