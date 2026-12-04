#!/usr/bin/env bash
# dbtun-collector for Oracle. STRICTLY READ-ONLY: runs SELECT checks, writes JSON Lines and manifest.json.
# Spec: docs/spec/check-pack-format.md. Needs bash 3.0+, POSIX awk/sed/grep, sqlplus. No python/jq/perl.
# OS checks (pack os, Linux): only on the database server itself, read-only shell fragments (lib/os_run.sh).
# Not set -e on purpose: one failing check must not stop the run.

HERE=$(cd "$(dirname "$0")" && pwd)
. "$HERE/lib/common.sh"
. "$HERE/lib/container.sh"

VERSION=$(cat "$HERE/VERSION" 2>/dev/null || echo unknown)
TAB=$(printf '\t')
US=$(printf '\037')

CONNECT='/ as sysdba'
PACKS=''
CHECKS=''
EXCLUDE=''
DIAG_ANSWER=no
TUNING_ANSWER=no
WINDOW_DAYS=7
OS_ANSWER=auto
SAMPLE_ANSWER=auto
SAMPLE_INTERVAL=${DBTUN_ASH_INTERVAL:-10}   # seconds between v$session samples: as 1 of 10 ASH samples kept in AWR
OUT_DIR=.
LIST=0
JOB_FILE=''
JOB_ID=''
JOB_SNAPSHOT=''
JOB_BASELINE=''
JOB_PARAMS=''
JOB_DBID=''
JOB_CONTAINER=''
JOB_DEF=''
SQLPLUS=${SQLPLUS:-sqlplus}

usage() {
    cat <<'EOF'
Usage: ./collect.sh [options]
  --connect STR        '/ as sysdba' (default), '/@alias' (wallet) or user@alias (password in DBTUN_PASSWORD)
  --packs LIST         packs to run, comma separated (default: all), e.g. perf,inv
  --checks LIST        run only these check ids, comma separated (e.g. a re-run of a few checks)
  --exclude LIST       check ids to skip, comma separated
  --diag-pack yes|no   Diagnostics Pack is licensed (default: no -> no AWR/ASH)
  --tuning-pack yes|no Tuning Pack is licensed (default: no)
  --window-days N      AWR / history window in days (default: 7)
  --sample auto|N|Ns   without AWR and Statspack: sample v$ counters and sessions for N minutes (Ns — seconds) and
                       give the AWR checks these deltas; auto (default) — 10 minutes when there is no AWR and no
                       Statspack window, 0 — no sampling; N also replaces Statspack
  --os auto|yes|no     OS checks (pack os, Linux): auto (default) — only when this host is the database host
                       (hostname = v$instance.host_name), yes — run them anyway, no — skip
  --out DIR            where to create the run directory (default: .)
  --job FILE           targeted run by a job of the service (dbtun-job/1, downloaded in the web): only the checks
                       of the job with its parameters (sql_id lists); every value is checked against the pattern of
                       the parameter in this release, a bad job is refused as a whole
  --jobs DIR           run every job file in DIR (dbtun-prep pull writes them to ~/dbtun/jobs), each as --job; with
                       --send it first takes the jobs issued for this server's databases (dbtun-prep pull --jobs-only)
                       — one line for cron; a collected job goes to DIR/done/; a job of another database stays
  --list               show which checks would run and why others are skipped; run nothing
  --docker NAME        the database runs in Docker container NAME: run this on the host — the collector is copied
                       into the container, runs there as oracle, the run directory comes back to --out on this host;
                       nothing stays in the container (the key and dbtun-prep stay on the host)
  --podman NAME        the same with Podman (DBTUN_DOCKER — another command, e.g. "sudo docker")
  --exec-user USER     the OS user in the container for --docker and --podman (default oracle)
  --send               after the run: pack it with dbtun-prep (pseudonyms, encryption) and send it to the service with
                       the upload key (~/.dbtun/upload.token) — one command for cron; the raw run directory with real
                       names is deleted (--keep-raw — keep it); exit 3 — the service is unreachable, the archive stays
  --keep-raw           with --send: keep the raw run directory
  --allow-http         with --send: the service is on plain http (development stand only)
Environment: DBTUN_PASSWORD (for user@alias), DBTUN_TIMEOUT_CAP (upper limit for every check timeout, seconds),
             SQLPLUS (path to sqlplus)
Exit: 0 — done; 1 — some checks failed; 2 — refused (options, connection, job); 3 — not sent (the archive stays);
      4 — the job is for another database (its db block names another DBID or PDB), nothing collected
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
    container_mode oracle "$@"
    exit $?
fi
RUNTIME=$(detect_runtime)

while [ $# -gt 0 ]; do
    case "$1" in
        --connect)     need_val "$1" $#; CONNECT=$2; shift 2 ;;
        --packs)       need_val "$1" $#; PACKS=$2; shift 2 ;;
        --checks)      need_val "$1" $#; CHECKS=$2; shift 2 ;;
        --exclude)     need_val "$1" $#; EXCLUDE=$2; shift 2 ;;
        --diag-pack)   need_val "$1" $#; DIAG_ANSWER=$2; shift 2 ;;
        --tuning-pack) need_val "$1" $#; TUNING_ANSWER=$2; shift 2 ;;
        --window-days) need_val "$1" $#; WINDOW_DAYS=$2; shift 2 ;;
        --os)          need_val "$1" $#; OS_ANSWER=$2; shift 2 ;;
        --sample)      need_val "$1" $#; SAMPLE_ANSWER=$2; shift 2 ;;
        --out)         need_val "$1" $#; OUT_DIR=$2; shift 2 ;;
        --job)         need_val "$1" $#; JOB_FILE=$2; shift 2 ;;
        --list)        LIST=1; shift ;;
        --send)        SEND=1; shift ;;
        --keep-raw)    KEEP_RAW=1; shift ;;
        --allow-http)  ALLOW_HTTP=1; shift ;;
        -h|--help)     usage; exit 0 ;;
        *)             usage >&2; fatal "unknown option: $1" ;;
    esac
done

case "$DIAG_ANSWER" in yes|no) ;; *) fatal "--diag-pack must be yes or no" ;; esac
case "$TUNING_ANSWER" in yes|no) ;; *) fatal "--tuning-pack must be yes or no" ;; esac
case "$WINDOW_DAYS" in ''|*[!0-9]*) fatal "--window-days must be a number" ;; esac
case "$OS_ANSWER" in auto|yes|no) ;; *) fatal "--os must be auto, yes or no" ;; esac
case "${SAMPLE_ANSWER%s}" in auto) ;; ''|*[!0-9]*) fatal "--sample must be auto, minutes (10) or seconds (30s)" ;; esac
case "$SAMPLE_INTERVAL" in ''|*[!0-9]*|0) fatal "DBTUN_ASH_INTERVAL must be a positive number of seconds" ;; esac
[ -f "$HERE/index.tsv" ] || fatal "index.tsv not found: run collect.sh from a built release (collector/build/build.py)"
if [ -n "$JOB_FILE" ]; then
    [ -z "$PACKS$CHECKS$EXCLUDE" ] || fatal "--job runs the checks of the job: do not combine it with --packs, --checks, --exclude"
    [ -f "$JOB_FILE" ] || fatal "job file not found: $JOB_FILE"
    [ -f "$HERE/params.tsv" ] || fatal "params.tsv not found: this release does not run jobs"
fi

export LC_ALL=C
export NLS_LANG=AMERICAN_AMERICA.AL32UTF8
umask 077

command -v "$SQLPLUS" >/dev/null 2>&1 || fatal "sqlplus not found: set ORACLE_HOME and PATH (or SQLPLUS=...)"

# пароль — только в части до @ (user/pass@…); после @ — алиас или EZConnect //host:port/service, там / законна
case "$CONNECT" in
    /*)  CONN_LINE="connect $CONNECT" ;;
    *@*) case "${CONNECT%%@*}" in
             */*) fatal "password in --connect is not allowed: use a wallet (/@alias) or DBTUN_PASSWORD" ;;
         esac
         [ -n "${DBTUN_PASSWORD:-}" ] || fatal "DBTUN_PASSWORD is not set for $CONNECT"
         CONN_LINE="connect ${CONNECT%%@*}/\"$DBTUN_PASSWORD\"@${CONNECT#*@}" ;;
    */*) fatal "password in --connect is not allowed: use a wallet (/@alias) or DBTUN_PASSWORD" ;;
    *)   fatal "bad --connect: use '/ as sysdba', '/@alias', user@alias or user@//host:port/service" ;;
esac

RUN_ID="$(date -u +%Y%m%dT%H%M%SZ)-$(printf '%04x' $RANDOM)"
if [ "$LIST" = 1 ]; then
    RUN_DIR="$OUT_DIR/.dbtun-list-$$"
else
    RUN_DIR="$OUT_DIR/dbtun-run-$RUN_ID"
fi
mkdir -p "$RUN_DIR/data" "$RUN_DIR/log" || fatal "cannot create $RUN_DIR"
RUN_DIR=$(cd "$RUN_DIR" && pwd)
if [ "$LIST" = 1 ]; then
    # the plan may be cut short (./collect.sh --list | head): remove the temporary directory on any exit
    trap 'rm -rf "$RUN_DIR"' EXIT
    trap 'exit 141' PIPE HUP INT TERM
fi
LOG_FILE="$RUN_DIR/log/collector.log"
: > "$LOG_FILE"
CHECKS_PART="$RUN_DIR/log/checks.part"
: > "$CHECKS_PART"
STARTED=$(date -u +%Y-%m-%dT%H:%M:%SZ)
FAILED=0
N_OK=0
N_SKIP=0

# Built-in parameters for &&dbtun_* substitution
P_dbid=''
P_begin_snap=''
P_end_snap=''
P_window_days=$WINDOW_DAYS
P_sample_begin=''
SAMPLE_DIR=""

# SQL*Plus script for one file: prologue, defines, @file. Goes to sqlplus via stdin (printf is a builtin:
# the password never appears in argv). When stdin ends, any substitution prompt gets EOF instead of hanging.
sql_script() {
    printf '%s\n' 'whenever sqlerror exit 3' 'whenever oserror exit 4' "$CONN_LINE" \
        'set echo off feedback off heading off pagesize 0 linesize 32767 trimout on trimspool on tab off verify off' \
        'set sqlblanklines on arraysize 500 flush off define on escape off timing off serveroutput off' \
        "alter session set nls_numeric_characters = '.,';"
    [ "$2" = 1 ] && printf '%s\n' 'set transaction read only;'
    [ -n "$P_dbid" ] && printf "define dbtun_dbid = '%s'\n" "$P_dbid"
    [ -n "$P_begin_snap" ] && printf "define dbtun_begin_snap = '%s'\n" "$P_begin_snap"
    [ -n "$P_end_snap" ] && printf "define dbtun_end_snap = '%s'\n" "$P_end_snap"
    printf "define dbtun_window_days = '%s'\n" "$P_window_days"
    [ -n "$P_sample_begin" ] && printf "define dbtun_sample_begin = '%s'\n" "$P_sample_begin"
    [ -n "$JOB_DEF" ] && printf '%s\n' "$JOB_DEF"
    printf '%s\n' "@$1" 'exit'
}

# Sample without AWR and Statspack: one read-only sqlplus session — cumulative v$ counters at T0 (snapshot 1), active
# sessions from v$session every SAMPLE_INTERVAL seconds, counters at T1 (snapshot 2), cursor attributes from v$sql.
# Statements are fed while the session runs (sleep between them); sample/convert.awk turns the output into rows of
# the ora.perf.awr_* checks. Only SELECT from v$ views (no Diagnostics Pack objects).
sample_script() {
    printf '%s\n' 'whenever sqlerror exit 3' 'whenever oserror exit 4' "$CONN_LINE" \
        'set echo off feedback off heading off pagesize 0 linesize 32767 trimout on trimspool on tab off verify off' \
        'set sqlblanklines on arraysize 500 flush off define on escape off timing off serveroutput off' \
        "alter session set nls_numeric_characters = '.,';" 'set transaction read only;'
    printf "define dbtun_snap = '1'\n@%s\n" "$HERE/sample/$1"
    _si=1
    while [ $_si -le "$2" ]; do
        sleep "$SAMPLE_INTERVAL"
        [ "$VNUM" -ge 1101 ] && printf "define dbtun_sample_id = '%s'\n@%s\n" "$_si" "$HERE/sample/ash.sql"
        _si=$((_si + 1))
    done
    printf "define dbtun_snap = '2'\n@%s\n" "$HERE/sample/$1"
    printf "define dbtun_sample_secs = '%s'\n@%s\nexit\n" "$((SAMPLE_S + 120))" "$HERE/sample/attr.sql"
}

# run_sample -> 0 and SAMPLE_DIR/<check>.out, SAMPLE_BEGIN, SAMPLE_END, SAMPLE_REAL (seconds); 1 on failure
run_sample() {
    SAMPLE_DIR="$RUN_DIR/log/sample"
    mkdir -p "$SAMPLE_DIR"
    _snapf=snap.sql
    [ "$VNUM" -lt 1101 ] && _snapf=snap10.sql
    _n=$((SAMPLE_S / SAMPLE_INTERVAL))
    [ "$_n" -ge 1 ] || _n=1
    _out="$SAMPLE_DIR/session.out"
    _err="$SAMPLE_DIR/session.err"
    _tmo=$((SAMPLE_S + 600))
    log "sample: ${SAMPLE_S}s — v\$ counters at the start and at the end, v\$session every ${SAMPLE_INTERVAL}s"
    if command -v timeout >/dev/null 2>&1; then
        sample_script "$_snapf" "$_n" | timeout "$_tmo" "$SQLPLUS" -s -L /nolog > "$_out" 2> "$_err"
        _rc=$?
    else
        sample_script "$_snapf" "$_n" | "$SQLPLUS" -s -L /nolog > "$_out" 2> "$_err"
        _rc=$?
    fi
    if [ $_rc -ne 0 ] || ! grep -q '^#dbtun-sample-end' "$_out"; then
        log "WARN: sample failed (exit $_rc): $(first_error "$_out" "$_err") — AWR checks have no data"
        return 1
    fi
    awk -v dir="$SAMPLE_DIR" -f "$HERE/sample/convert.awk" "$_out"
    SAMPLE_BEGIN=$(awk -F"$US" '$1 == "T" && $2 == "1" { print $3 }' "$_out")
    SAMPLE_END=$(awk -F"$US" '$1 == "T" && $2 == "2" { print $3 }' "$_out")
    SAMPLE_REAL=$(awk -F"$US" '$1 == "T" { e[$2] = $9 } END { printf "%d", e[2] - e[1] }' "$_out")
    rm -f "$_out" "$_err"
    log "sample: $SAMPLE_BEGIN .. $SAMPLE_END (${SAMPLE_REAL}s)"
    return 0
}

# run_sql FILE TXN TIMEOUT OUT ERR -> exit code of sqlplus, 124 on timeout
run_sql() {
    rm -f "$4.timeout"
    if command -v timeout >/dev/null 2>&1; then
        sql_script "$1" "$2" | timeout "$3" "$SQLPLUS" -s -L /nolog > "$4" 2> "$5"
        return $?
    fi
    sql_script "$1" "$2" | "$SQLPLUS" -s -L /nolog > "$4" 2> "$5" &
    _pid=$!
    ( _n=0
      while [ $_n -lt "$3" ]; do
          sleep 1
          kill -0 $_pid 2>/dev/null || exit 0
          _n=$((_n + 1))
      done
      : > "$4.timeout"
      kill -9 $_pid 2>/dev/null ) &
    _wd=$!
    wait $_pid
    _rc=$?
    kill $_wd 2>/dev/null
    wait $_wd 2>/dev/null
    if [ -f "$4.timeout" ]; then
        rm -f "$4.timeout"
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

# paths_run FILE -> appends "role<TAB>dir" lines from "P<US>role<US>value" output to $PATHS_FILE
# (archive: LOCATION= of log_archive_dest_n; '?' -> $ORACLE_HOME; only absolute paths, no ASM)
paths_run() {
    _out="$RUN_DIR/log/ctx_$1.out"
    _err="$RUN_DIR/log/ctx_$1.err"
    run_sql "$HERE/context/$1" 0 300 "$_out" "$_err"
    _rc=$?
    if [ $_rc -ne 0 ] || ! grep -q '^#dbtun-end' "$_out"; then
        log "WARN: context $1 failed: $(first_error "$_out" "$_err")"
        return 1
    fi
    awk -F"$US" -v oh="${ORACLE_HOME:-}" '$1 == "P" && $3 != "" {
        role = $2; v = $3
        if (role == "archive") {
            if (toupper(v) ~ /^ *LOCATION *=/) sub(/^ *[A-Za-z]+ *= */, "", v)
            gsub(/"/, "", v)
            sub(/[ \t].*/, "", v)
            if (toupper(v) == "USE_DB_RECOVERY_FILE_DEST") next
        }
        if (substr(v, 1, 1) == "?" && oh != "") v = oh substr(v, 2)
        if (v ~ /^\//) print role "\t" v
    }' "$_out" >> "$PATHS_FILE"
    rm -f "$_out" "$_err"
    return 0
}

# ctx_run FILE -> loads CTX_* variables from "R<US>key<US>value" lines
ctx_run() {
    _out="$RUN_DIR/log/ctx_$1.out"
    _err="$RUN_DIR/log/ctx_$1.err"
    run_sql "$HERE/context/$1" 0 300 "$_out" "$_err"
    _rc=$?
    if [ $_rc -ne 0 ] || ! grep -q '^#dbtun-end' "$_out"; then
        CTX_ERROR="$(first_error "$_out" "$_err")"
        [ -n "$CTX_ERROR" ] || CTX_ERROR="exit code $_rc"
        log "context $1 failed: $CTX_ERROR"
        return 1
    fi
    awk -F"$US" -v q="'" '$1 == "R" && $2 ~ /^[a-z_]+$/ { v = $3; gsub(q, "", v); print "CTX_" $2 "=" q v q }' \
        "$_out" > "$RUN_DIR/log/ctx_$1.sh"
    . "$RUN_DIR/log/ctx_$1.sh"
    rm -f "$_out" "$_err" "$RUN_DIR/log/ctx_$1.sh"
    return 0
}

in_list() { [ -n "$2" ] || return 1; case ",$2," in *",$1,"*) return 0 ;; esac; return 1; }

# --- Job of the service (dbtun-job/1, spec §6): lib/common.sh — job_load ---------------------------------------
if [ -n "$JOB_FILE" ]; then
    job_load "$JOB_FILE"
    log "job $JOB_ID: checks $CHECKS (snapshot $JOB_SNAPSHOT)"
fi

# --- Stage 0: context -----------------------------------------------------------------------------------
log "dbtun-collector $VERSION, run $RUN_ID"
if ! ctx_run ctx_base.sql; then
    printf 'dbtun-collector: cannot read base context: %s\n' "$CTX_ERROR" >&2
    rm -rf "$RUN_DIR"
    exit 2
fi
case "$CTX_dbid" in ''|*[!0-9]*) rm -rf "$RUN_DIR"; fatal "bad dbid in context: '$CTX_dbid'" ;; esac
P_dbid=$CTX_dbid
VNUM=$(ver_num "$CTX_version")

UB=$(printf '%s' "$CTX_banner" | tr 'a-z' 'A-Z')
case "$UB" in
    *ENTERPRISE*) EDITION=EE ;;
    *EXPRESS*)    EDITION=XE ;;
    *PERSONAL*)   EDITION=PE ;;
    *" FREE"*)    EDITION=FREE ;;
    *STANDARD*)   EDITION=SE ;;
    *)            EDITION=UNKNOWN ;;
esac

case "$CTX_open_mode" in READ*) DB_OPEN=1 ;; *) DB_OPEN=0 ;; esac
CTX_isdba=${CTX_isdba:-}
CTX_pack_access=${CTX_pack_access:-}
CTX_statspack=${CTX_statspack:-0}
CTX_platform=${CTX_platform:-}
CTX_cdb=${CTX_cdb:-NO}
if [ "$DB_OPEN" = 1 ] && [ "$VNUM" -ge 1001 ]; then
    ctx_run ctx_open.sql || log "WARN: open-database context is not available; licenses treated as absent"
fi
if [ "$DB_OPEN" = 1 ] && [ "$VNUM" -ge 1201 ]; then
    ctx_run ctx_cdb.sql || log "WARN: multitenant context is not available"
fi
case "$CTX_cdb" in YES) CDB_FLAG=true ;; *) CDB_FLAG=false ;; esac
# container of the session in a CDB: PDB name or CDB$ROOT (two PDBs of one CDB share dbid, db_name and host)
CONTAINER=''
[ "$CDB_FLAG" = true ] && CONTAINER=${CTX_con_name:-}
# задание с базой (dbtun-prep pull): другая база этого сервера — не собирать, код 4 (--jobs оставит файл ей)
if [ -n "$JOB_DBID" ] && { [ "$JOB_DBID" != "$CTX_dbid" ] || [ "$JOB_CONTAINER" != "$CONTAINER" ]; }; then
    log "job $JOB_ID is for database DBID $JOB_DBID${JOB_CONTAINER:+ (container $JOB_CONTAINER)}; this connection is DBID $CTX_dbid${CONTAINER:+ (container $CONTAINER)} — skipped"
    rm -rf "$RUN_DIR"
    exit 4
fi

DIAG_OK=0
TUNING_OK=0
# Diagnostics/Tuning Pack: extra cost on EE, included in Free (23ai+); XE, SE, PE — no AWR
case "$EDITION" in EE|FREE) PACK_EDITION=1 ;; *) PACK_EDITION=0 ;; esac
if [ "$DIAG_ANSWER" = yes ] && [ "$PACK_EDITION" = 1 ] && [ "$DB_OPEN" = 1 ]; then
    if [ "$VNUM" -lt 1101 ]; then
        DIAG_OK=1
    else
        case "$CTX_pack_access" in *DIAGNOSTIC*) DIAG_OK=1 ;; esac
    fi
fi
if [ "$TUNING_ANSWER" = yes ] && [ "$DIAG_OK" = 1 ]; then
    if [ "$VNUM" -lt 1101 ]; then
        TUNING_OK=1
    else
        case "$CTX_pack_access" in *TUNING*) TUNING_OK=1 ;; esac
    fi
fi
STATSPACK_OK=0
case "$CTX_statspack" in ''|*[!0-9]*) ;; *) [ "$CTX_statspack" -gt 0 ] && STATSPACK_OK=1 ;; esac

AWR_SCOPE=db
SNAP_SOURCE=-
CTX_sp_level=-
CTX_begin_snap='-'
CTX_end_snap='-'
CTX_awr_oldest='-'
if [ "$DIAG_OK" = 1 ]; then
    # PDB with its own AWR snapshots (12.2+): AWR queries use CON_DBID; the manifest keeps the database dbid
    if [ "$CDB_FLAG" = true ] && [ "$VNUM" -ge 1202 ] && ctx_run ctx_awr_cdb.sql; then
        case "${CTX_awr_dbid:-}" in ''|*[!0-9]*) ;; *) P_dbid=$CTX_awr_dbid; AWR_SCOPE=pdb; log "AWR: own snapshots of the PDB" ;; esac
    fi
    ctx_run ctx_awr.sql || log "WARN: AWR window is not available"
    case "$CTX_begin_snap" in ''|*[!0-9]*) ;; *) P_begin_snap=$CTX_begin_snap ;; esac
    case "$CTX_end_snap" in ''|*[!0-9]*) ;; *) P_end_snap=$CTX_end_snap ;; esac
    [ -n "$P_begin_snap" ] && [ -n "$P_end_snap" ] && SNAP_SOURCE=awr
elif [ "$STATSPACK_OK" = 1 ] && [ "$DB_OPEN" = 1 ]; then
    # no Diagnostics Pack: the same AWR checks run their Statspack variants (PERFSTAT tables)
    if ctx_run ctx_statspack.sql; then
        case "$CTX_begin_snap" in ''|*[!0-9]*) ;; *) P_begin_snap=$CTX_begin_snap ;; esac
        case "$CTX_end_snap" in ''|*[!0-9]*) ;; *) P_end_snap=$CTX_end_snap ;; esac
        [ -n "$P_begin_snap" ] && [ -n "$P_end_snap" ] && SNAP_SOURCE=statspack
    else
        log "WARN: Statspack window is not available"
    fi
fi

# OS checks: Linux only and, by default, only on the database host itself (not over TNS from another machine)
OS_NAME=$(uname -s 2>/dev/null | tr 'A-Z' 'a-z')
OS_OK=0
OS_REASON=''
short_host() { printf '%s' "$1" | tr 'A-Z' 'a-z' | sed 's/\..*//'; }
if [ "$OS_ANSWER" = no ]; then
    OS_REASON=os_off
elif [ "$OS_NAME" != linux ]; then
    OS_REASON=no_os_access
elif [ "$OS_ANSWER" = auto ] && \
     [ "$(short_host "$(hostname 2>/dev/null || uname -n)")" != "$(short_host "${CTX_host_name:-}")" ]; then
    OS_REASON=not_db_host
else
    OS_OK=1
fi
PATHS_FILE="$RUN_DIR/log/paths.tsv"
: > "$PATHS_FILE"
if [ "$OS_OK" = 1 ] && [ "$LIST" = 0 ] && [ -z "$JOB_FILE" ] && { [ -z "$PACKS" ] || in_list os "$PACKS"; }; then
    paths_run ctx_paths.sql
    [ "$VNUM" -ge 1101 ] && paths_run ctx_paths_diag.sql
    [ "$DB_OPEN" = 1 ] && [ "$VNUM" -ge 1001 ] && paths_run ctx_paths_open.sql
fi
export DBTUN_PATHS="$PATHS_FILE"
export DBTUN_DBMS=oracle

# Sample instead of AWR (no Diagnostics Pack or no snapshots) and Statspack (none, or --sample N given)
SAMPLE_OK=0
SAMPLE_S=0
SAMPLE_BEGIN=''
SAMPLE_END=''
SAMPLE_REAL=0
case "$SAMPLE_ANSWER" in
    auto) [ "$SNAP_SOURCE" = - ] && SAMPLE_S=600 ;;
    *s)   SAMPLE_S=${SAMPLE_ANSWER%s} ;;
    *)    SAMPLE_S=$((SAMPLE_ANSWER * 60)) ;;
esac
# sample_wanted: a check with a sample variant passes --packs, --checks and --exclude
sample_wanted() {
    while IFS="$TAB" read -r _id _sc _pk _vr _fl _vmin _vmax _rq _rest; do
        [ "$_rq" = sample ] || continue
        if [ -n "$PACKS" ] && ! in_list "$_pk" "$PACKS"; then continue; fi
        if [ -n "$CHECKS" ] && ! in_list "$_id" "$CHECKS"; then continue; fi
        in_list "$_id" "$EXCLUDE" && continue
        return 0
    done < "$HERE/index.tsv"
    return 1
}
if [ "$SAMPLE_S" -gt 0 ] && [ "$SNAP_SOURCE" != awr ] && [ "$DB_OPEN" = 1 ] && [ "$VNUM" -ge 1002 ] && sample_wanted; then
    if [ "$LIST" = 1 ]; then
        SAMPLE_OK=1
        log "sample: ${SAMPLE_S}s would run before the checks (--sample 0 to skip)"
    elif run_sample; then
        SAMPLE_OK=1
        SNAP_SOURCE=sample
        CTX_awr_oldest='-'
        CTX_sp_level='-'
        P_begin_snap=1
        P_end_snap=2
        P_sample_begin=$SAMPLE_BEGIN
    fi
fi

log "target: Oracle $CTX_version $EDITION, $CTX_role, $CTX_open_mode, cdb=$CDB_FLAG${RUNTIME:+, in a $RUNTIME container}"
log "licenses: diag_pack answer=$DIAG_ANSWER param='$CTX_pack_access' -> $DIAG_OK, tuning_pack -> $TUNING_OK"
[ "$SNAP_SOURCE" != - ] && log "$SNAP_SOURCE window: snaps ${P_begin_snap:--}..${P_end_snap:--}, oldest snapshot $CTX_awr_oldest"
[ "$SNAP_SOURCE" = statspack ] && log "statspack: lowest snapshot level in the window $CTX_sp_level"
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
    if [ "$ed" != "-" ] && ! in_list "$EDITION" "$ed"; then REASON=edition; return 1; fi
    if [ "$cdb" != "-" ] && [ "$cdb" != "$CDB_FLAG" ]; then REASON=cdb; return 1; fi
    if [ "$DB_OPEN" = 0 ] && [ "$mok" != 1 ]; then REASON=not_open; return 1; fi
    [ "$req" = "-" ] && return 0
    _oifs=$IFS
    IFS=,
    for _r in $req; do
        case "$_r" in
            diag_pack)   [ "$DIAG_OK" = 1 ] || REASON=no_license
                         [ -n "$REASON" ] || [ -n "$P_begin_snap" ] || REASON=no_snapshots ;;
            tuning_pack) [ "$TUNING_OK" = 1 ] || REASON=no_license ;;
            sample)      [ "$SAMPLE_OK" = 1 ] || REASON=no_sample ;;
            statspack)   [ "$STATSPACK_OK" = 1 ] || REASON=no_statspack
                         [ -n "$REASON" ] || [ "$SNAP_SOURCE" = statspack ] || REASON=no_snapshots ;;
            sysdba)      [ "$CTX_isdba" = TRUE ] || REASON=no_privilege ;;
            awr_pdb)     [ "$AWR_SCOPE" = pdb ] || REASON=not_pdb_awr ;;
            os:linux)    [ "$OS_OK" = 1 ] || REASON=$OS_REASON ;;
            *)           REASON=unknown_requirement ;;
        esac
        [ -n "$REASON" ] && break
    done
    IFS=$_oifs
    [ -z "$REASON" ]
}

run_check() {
    _out="$RUN_DIR/log/$id.out"
    _err="$RUN_DIR/log/$id.stderr"
    _st="$RUN_DIR/log/$id.stat"
    _data="$RUN_DIR/data/$id.jsonl"
    _txn=0
    [ "$DB_OPEN" = 1 ] && _txn=1
    _tmo=$tmo
    case "${DBTUN_TIMEOUT_CAP:-}" in
        ''|*[!0-9]*) ;;
        *) [ "$DBTUN_TIMEOUT_CAP" -lt "$_tmo" ] && _tmo=$DBTUN_TIMEOUT_CAP ;;
    esac
    log "run  $id ($variant, timeout ${_tmo}s)"
    _t0=$(date +%s)
    _jp=$(job_param "$params")
    case "$file" in
        sample) : > "$_err"
                if [ -f "$SAMPLE_DIR/$id.out" ]; then cp "$SAMPLE_DIR/$id.out" "$_out"; else
                    : > "$_out"; echo "sample output for $id is missing" > "$_err"; false; fi ;;
        *.sh) run_os "$HERE/$file" "$_tmo" "$_out" "$_err" ;;
        *)    if [ -n "$_jp" ]; then run_portions "$HERE/$file" "$_txn" "$_tmo" "$_out" "$_err" "$_jp"
              else run_sql "$HERE/$file" "$_txn" "$_tmo" "$_out" "$_err"; fi ;;
    esac
    _rc=$?
    _el=$(( $(date +%s) - _t0 ))
    awk -v cols="$cols" -v maxrows="$maxr" -v statf="$_st" -f "$HERE/lib/to_jsonl.awk" "$_out" > "$_data"
    rows=0; truncated=0; endseen=0; bad=0
    [ -f "$_st" ] && . "$_st"
    _status=ok; _code=''; _msg=''
    if [ $_rc -eq 124 ]; then
        _status=timeout
    elif [ $_rc -ne 0 ]; then
        _status=error
        _msg=$(first_error "$_out" "$_err")
        [ -n "$_msg" ] || _msg=$(grep -v '^[[:space:]]*$' "$_err" 2>/dev/null | tail -n 1 | cut -c 1-200)
        _code=$(printf '%s' "$_msg" | grep -oE '(ORA|SP2|TNS)-[0-9]+' | head -n 1)
        [ -n "$_code" ] || _code="exit $_rc"
    elif [ "$endseen" != 1 ]; then
        _status=error; _code=no_end_marker
    elif [ "$bad" -gt 0 ]; then
        _status=error; _code=format; _msg="$bad rows do not match the schema"
    elif [ "$rows" -eq 0 ]; then
        _status=empty
    fi
    _tr=false
    [ "$truncated" = 1 ] && _tr=true
    case "$_status" in
        ok)
            rm -f "$_out" "$_err" "$_st"
            printf '{"id": "%s", "schema": %s, "variant": "%s", "status": "ok", "rows": %s, "truncated": %s, "elapsed_s": %s, "file": "data/%s.jsonl", "sha256": "%s"}\n' \
                "$id" "$schema" "$variant" "$rows" "$_tr" "$_el" "$id" "$(sha256_file "$_data")" >> "$CHECKS_PART"
            N_OK=$((N_OK + 1))
            log "     ok, $rows rows, ${_el}s"
            ;;
        empty)
            rm -f "$_out" "$_err" "$_st" "$_data"
            printf '{"id": "%s", "schema": %s, "variant": "%s", "status": "empty", "rows": 0, "elapsed_s": %s}\n' \
                "$id" "$schema" "$variant" "$_el" >> "$CHECKS_PART"
            N_OK=$((N_OK + 1))
            log "     empty, ${_el}s"
            ;;
        *)
            rm -f "$_data"
            cat "$_err" >> "$_out" 2>/dev/null
            mv "$_out" "$RUN_DIR/log/$id.err"
            rm -f "$_err" "$_st"
            printf '{"id": "%s", "schema": %s, "variant": "%s", "status": "%s", "code": "%s", "message": "%s", "elapsed_s": %s}\n' \
                "$id" "$schema" "$variant" "$_status" "$(json_str "$_code")" "$(json_str "$_msg")" "$_el" >> "$CHECKS_PART"
            FAILED=$((FAILED + 1))
            log "     $_status: $_code $_msg (details: log/$id.err)"
            ;;
    esac
}

# job_param USED -> the job parameter among the parameters a variant uses (not built-in), empty if none
job_param() {
    _o=$IFS; IFS=,
    for _u in $1; do
        case "$_u" in -|dbid|begin_snap|end_snap|window_days|since|sample_begin|snap|sample_id|sample_secs) ;;
            *) IFS=$_o; printf '%s' "$_u"; return ;; esac
    done
    IFS=$_o
}

# run_portions FILE TXN TIMEOUT OUT ERR PARAM: the values of the job parameter go in portions ('a','b',…; DEFINE of
# SQL*Plus holds 240 characters), one sqlplus run per portion; rows are joined, every portion must reach its end
run_portions() {
    awk -F"$TAB" -v c="$id" -v p="$6" '$1 == c && $2 == p { print $3 }' "$JOB_PARAMS" > "$4.values"
    : > "$4"; : > "$5"
    _k=0; _ends=0; _prc=0
    while :; do
        _chunk=$(awk -v from=$((_k * 14 + 1)) 'NR >= from && NR < from + 14 { printf "%s'"'"'%s'"'"'", s, $0; s = "," }' "$4.values")
        [ -n "$_chunk" ] || break
        JOB_DEF="define dbtun_$6 = \"$_chunk\""
        run_sql "$1" "$2" "$3" "$4.part" "$5.part"
        _prc=$?
        JOB_DEF=''
        cat "$4.part" >> "$4"; cat "$5.part" >> "$5"
        grep -q '^#dbtun-end' "$4.part" && _ends=$((_ends + 1))
        rm -f "$4.part" "$5.part"
        _k=$((_k + 1))
        [ $_prc -eq 0 ] || break
    done
    rm -f "$4.values"
    [ $_prc -eq 0 ] || return $_prc
    if [ "$_ends" -ne "$_k" ]; then
        grep -v '^#dbtun-end' "$4" > "$4.tmp"; mv "$4.tmp" "$4"     # a portion without its end: no end marker at all
    fi
    return 0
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

while IFS="$TAB" read -r id schema pack variant file vmin vmax req ed cdb mok tmo maxr params cols; do
    case "$id" in ''|'#'*) continue ;; esac
    if [ "$id" != "$cur_id" ]; then
        finish_check
        cur_id=$id; cur_schema=$schema; cur_done=0; cur_reason=''
        if [ -n "$PACKS" ] && ! in_list "$pack" "$PACKS"; then cur_done=1; continue; fi
        if [ -n "$CHECKS" ] && ! in_list "$id" "$CHECKS"; then cur_done=1; continue; fi
        if in_list "$id" "$EXCLUDE"; then record_skip "$id" "$schema" excluded; cur_done=1; continue; fi
        # a check with a job parameter runs only by a job: in other runs it is neither in the data nor in the manifest
        if [ -n "$(job_param "$params")" ] && [ -z "$JOB_FILE" ]; then cur_done=1; continue; fi
    fi
    [ "$cur_done" = 1 ] && continue
    if match_variant; then
        cur_done=1
        if [ "$LIST" = 1 ]; then
            printf 'RUN   %-34s %s\n' "$id" "$variant"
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
jbool() { [ "$1" = 1 ] && printf 'true' || printf 'false'; }

FINISHED=$(date -u +%Y-%m-%dT%H:%M:%SZ)
# window of the AWR checks: days of AWR/Statspack history or the length of the sample (history checks keep
# params.window_days)
WIN_DAYS=$WINDOW_DAYS
[ "$SNAP_SOURCE" = sample ] && WIN_DAYS=$(awk -v s="$SAMPLE_REAL" 'BEGIN { printf "%.6f", (s > 0 ? s : 1) / 86400 }')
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
    printf '  "collector": {"dbms": "oracle", "version": "%s"},\n' "$VERSION"
    printf '  "started_at": "%s",\n' "$STARTED"
    printf '  "finished_at": "%s",\n' "$FINISHED"
    printf '  "params": {"packs": %s, "checks": %s, "window_days": %s, "since": null, "excluded": %s},\n' \
        "$(jlist "$PACKS")" "$(jlist "$CHECKS")" "$WINDOW_DAYS" "$(jlist "$EXCLUDE")"
    printf '  "target": {\n'
    printf '    "dbms": "oracle", "version": %s, "edition": "%s", "cdb": %s,\n' "$(jstr "$CTX_version")" "$EDITION" "$CDB_FLAG"
    printf '    "role": %s, "open_mode": %s, "platform": %s,\n' "$(jstr "$CTX_role")" "$(jstr "$CTX_open_mode")" "$(jstr "$CTX_platform")"
    printf '    "dbid": %s, "db_name": %s, "instance": %s, "host": %s, "container": %s,\n' \
        "$(jnum "$CTX_dbid")" "$(jstr "$CTX_db_name")" "$(jstr "$CTX_instance_name")" "$(jstr "$CTX_host_name")" \
        "$(jstr "$CONTAINER")"
    printf '    "startup_time": %s, "db_tz": %s, "os_tz": "%s",\n' "$(jstr "$CTX_startup_time")" "$(jstr "$CTX_db_tz")" "$(date +%z)"
    printf '    "licenses": {"diag_pack_answer": "%s", "tuning_pack_answer": "%s", "pack_access": %s, "diag_pack": %s, "tuning_pack": %s},\n' \
        "$DIAG_ANSWER" "$TUNING_ANSWER" "$(jstr "$CTX_pack_access")" "$(jbool $DIAG_OK)" "$(jbool $TUNING_OK)"
    printf '    "statspack": %s, "sysdba": %s, "runtime": %s,\n' "$(jbool $STATSPACK_OK)" \
        "$( [ "$CTX_isdba" = TRUE ] && echo true || echo false )" "$( [ -n "$RUNTIME" ] && jstr "$RUNTIME" || echo null)"
    printf '    "os": {"name": %s, "checks": %s, "reason": %s},\n' "$(jstr "$OS_NAME")" "$(jbool $OS_OK)" "$(jstr "$OS_REASON")"
    printf '    "window": {"days": %s, "begin_snap": %s, "end_snap": %s, "awr_oldest": %s, "awr_scope": "%s",\n' \
        "$WIN_DAYS" "$(jnum "$P_begin_snap")" "$(jnum "$P_end_snap")" "$(jstr "$CTX_awr_oldest")" "$AWR_SCOPE"
    printf '               "source": %s, "statspack_level": %s,\n' "$(jstr "$SNAP_SOURCE")" "$(jnum "$CTX_sp_level")"
    printf '               "sample_s": %s, "ash_interval_s": %s, "begin_time": %s, "end_time": %s}\n' \
        "$( [ "$SNAP_SOURCE" = sample ] && echo "$SAMPLE_REAL" || echo null)" \
        "$( [ "$SNAP_SOURCE" = sample ] && echo "$SAMPLE_INTERVAL" || echo null)" "$(jstr "$SAMPLE_BEGIN")" "$(jstr "$SAMPLE_END")"
    printf '  },\n'
    printf '  "checks": [\n'
    sed -e '$!s/$/,/' -e 's/^/    /' "$CHECKS_PART"
    printf '  ]\n'
    printf '}\n'
} > "$RUN_DIR/manifest.json"
rm -f "$CHECKS_PART" "$PATHS_FILE" "$JOB_PARAMS"
rm -rf "$RUN_DIR/log/sample"

log "done: $N_OK ok/empty, $N_SKIP skipped, $FAILED failed"
log "run directory: $RUN_DIR"
RC=0
[ "$FAILED" -gt 0 ] && RC=1
send_run "$RUN_DIR" $RC
exit $?
