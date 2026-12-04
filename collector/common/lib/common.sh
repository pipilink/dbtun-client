# dbtun-collector: общие функции. bash 3.0+, только POSIX-утилиты.
# Подключается из collect.sh: . "$HERE/lib/common.sh"

LOG_FILE=${LOG_FILE:-}

ts_now() { date '+%Y-%m-%d %H:%M:%S'; }

log() {
    [ -n "$LOG_FILE" ] && printf '[%s] %s\n' "$(ts_now)" "$*" >> "$LOG_FILE"
    printf '%s\n' "$*" >&2
}

fatal() {
    [ -n "$LOG_FILE" ] && printf '[%s] FATAL: %s\n' "$(ts_now)" "$*" >> "$LOG_FILE"
    printf 'dbtun-collector: %s\n' "$*" >&2
    exit 2
}

# sha256 файла; пустая строка, если нет ни одной утилиты (тогда хеш посчитает этап подготовки)
sha256_file() {
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$1" | awk '{ print $1 }'
    elif command -v shasum >/dev/null 2>&1; then
        shasum -a 256 "$1" | awk '{ print $1 }'
    elif command -v openssl >/dev/null 2>&1; then
        openssl dgst -sha256 "$1" | awk '{ print $NF }'
    fi
}

# Экранирование короткой строки для JSON (свои значения, сообщения об ошибках)
json_str() {
    printf '%s' "$1" | tr '\n\r\t' '   ' | tr -d '\000-\037' | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g'
}

# 11.2.0.1.0 -> 1102, 9.2.0.8.0 -> 902, 19.0.0.0.0 -> 1900
ver_num() {
    printf '%s\n' "$1" | awk -F. '{ printf "%d\n", $1 * 100 + $2 }'
}

# Первая строка с кодом ошибки Oracle / SQL*Plus / TNS из файлов
first_error() {
    cat "$@" 2>/dev/null | grep -E '(ORA|SP2|TNS)-[0-9]+' | head -n 1
}

# --send (с коллектора 0.1.22): после сбора упаковать каталог запуска dbtun-prep (псевдонимы, шифрование) и отправить
# в сервис по ключу загрузки (~/.dbtun/upload.token) — один запуск для cron. Сырой каталог с настоящими именами
# удаляется (--keep-raw — оставить). dbtun-prep — из того же комплекта (kit/<версия>/dbtun-prep рядом с collector/),
# иначе из PATH; DBTUN_PREP — свой путь. Ключи разбирает collect.sh (и container_mode — на хосте).
SEND=0
KEEP_RAW=0
ALLOW_HTTP=0

# prep_bin — dbtun-prep: DBTUN_PREP, того же комплекта (kit/<версия>/dbtun-prep рядом с collector/) или из PATH;
# не найден — пусто.
prep_bin() {
    if [ -n "${DBTUN_PREP:-}" ]; then
        printf '%s\n' "$DBTUN_PREP"
    elif [ -x "$HERE/../dbtun-prep" ]; then
        printf '%s\n' "$HERE/../dbtun-prep"
    elif command -v dbtun-prep >/dev/null 2>&1; then
        printf '%s\n' dbtun-prep
    fi
}

# send_run RUN_DIR RC — код: без --send — RC сбора; dbtun-prep не найден — 2; pack или отправка отказали — код
# dbtun-prep (3 — сервис недоступен, зашифрованный архив остался на месте: загрузить в вебе); иначе RC сбора.
send_run() {
    _sr_run=$1
    _sr_rc=$2
    [ "$SEND" = 1 ] || return "$_sr_rc"
    _sr_prep=$(prep_bin)
    if [ -z "$_sr_prep" ]; then
        log "send: dbtun-prep not found (installed kit or PATH; DBTUN_PREP): pack by hand — dbtun-prep pack $_sr_run --send"
        return 2
    fi
    set -- pack "$_sr_run" --out "${_sr_run%/*}" --send      # архив — рядом с каталогом запуска, не в каталоге cron
    [ "$KEEP_RAW" = 1 ] || set -- "$@" --delete-raw
    [ "$ALLOW_HTTP" = 0 ] || set -- "$@" --allow-http
    log "send: $_sr_prep $*"
    "$_sr_prep" "$@"
    _sr_p=$?
    if [ $_sr_p -ne 0 ]; then
        log "send: dbtun-prep exited $_sr_p (3 — the service is unreachable: the .age archive stays, upload it in the web)"
        return $_sr_p
    fi
    return "$_sr_rc"
}

# --jobs DIR (с коллектора 0.1.25): задания точечного сбора, которые забрал dbtun-prep pull (DIR/j-….json), — по одному,
# каждое тем же запуском с --job. С --send сеть есть: сначала dbtun-prep pull --jobs-only забирает выданные задания
# своих баз (одна строка для cron). Собрано (код 0 или 1 — часть проверок не прошла) — файл уходит в DIR/done/;
# задание другой базы этого сервера (код 4) остаётся для запуска с её подключением; иной код — остаётся, следующий
# запуск попробует снова. Код — 0, если ни одно задание не отказало, иначе код первого отказа.
jobs_wanted() {
    for _a in "$@"; do
        [ "$_a" = --jobs ] && return 0
    done
    return 1
}

# jobs_main COLLECT_SH ARGS...
jobs_main() {
    _jm_self=$1
    shift
    _jm_dir=''
    _jm_send=0
    _jm_http=0
    _jm_args=()
    while [ $# -gt 0 ]; do
        case "$1" in
            --jobs)
                [ $# -ge 2 ] || fatal "option --jobs needs a directory"
                _jm_dir=$2; shift 2 ;;
            --job|--packs|--checks|--exclude|--list)
                fatal "--jobs runs the job files of the directory: do not combine it with $1" ;;
            --send) _jm_send=1; _jm_args[${#_jm_args[@]}]=$1; shift ;;
            --allow-http) _jm_http=1; _jm_args[${#_jm_args[@]}]=$1; shift ;;
            *) _jm_args[${#_jm_args[@]}]=$1; shift ;;
        esac
    done
    case "$_jm_dir" in ''|-*) fatal "--jobs needs a directory (dbtun-prep pull writes the jobs to ~/dbtun/jobs)" ;; esac
    mkdir -p "$_jm_dir" 2>/dev/null
    [ -d "$_jm_dir" ] || fatal "cannot create the jobs directory $_jm_dir"
    if [ $_jm_send = 1 ]; then
        _jm_prep=$(prep_bin)
        if [ -z "$_jm_prep" ]; then
            log "jobs: dbtun-prep not found (installed kit or PATH; DBTUN_PREP) — running the jobs already in $_jm_dir"
        else
            set -- pull --jobs-only --jobs-dir "$_jm_dir" --quiet
            [ $_jm_http = 0 ] || set -- "$@" --allow-http
            "$_jm_prep" "$@"
            _c=$?
            [ $_c = 0 ] || log "jobs: dbtun-prep pull exited $_c — running the jobs already in $_jm_dir"
        fi
    fi
    _jm_rc=0
    _jm_n=0
    for _jm_f in "$_jm_dir"/j-*.json; do
        [ -f "$_jm_f" ] || continue
        _jm_n=$((_jm_n + 1))
        log "jobs: ${_jm_f##*/}"
        bash "$_jm_self" "${_jm_args[@]}" --job "$_jm_f"
        _c=$?
        case $_c in
            0|1) mkdir -p "$_jm_dir/done" && mv -f "$_jm_f" "$_jm_dir/done/" &&
                     log "jobs: ${_jm_f##*/} collected, moved to $_jm_dir/done/" ;;
            4)   log "jobs: ${_jm_f##*/} is for another database of this server — left for the run with its connection" ;;
            *)   log "jobs: ${_jm_f##*/} exited $_c — left in place, the next run tries again"
                 [ $_jm_rc -ne 0 ] || _jm_rc=$_c ;;
        esac
    done
    [ $_jm_n -gt 0 ] || log "jobs: no jobs in $_jm_dir"
    return $_jm_rc
}

# --- Job of the service (dbtun-job/1, spec §6): which checks to run and the values of their parameters ------------
job_fail() {
    printf 'dbtun-collector: the job is refused: %s\n' "$1" >&2
    rm -rf "$RUN_DIR"
    exit 2
}
matches() { printf '%s\n' "$1" | grep -Eq "$2"; }
# ver_ge A B: semver A >= B
ver_ge() {
    awk -v a="$1" -v b="$2" 'BEGIN { split(a, x, "."); split(b, y, ".")
        for (i = 1; i <= 3; i++) { if (x[i] + 0 > y[i] + 0) exit 0; if (x[i] + 0 < y[i] + 0) exit 1 } exit 0 }'
}
# job_load FILE -> CHECKS, JOB_ID, JOB_SNAPSHOT, JOB_BASELINE, JOB_PARAMS (check<TAB>param<TAB>value)
job_load() {
    JOB_SRC=$1
    _sz=$(wc -c < "$1" | tr -d ' ')
    [ "$_sz" -le 65536 ] || job_fail "the job file is larger than 64 KB"
    _flat="$RUN_DIR/log/job.flat"
    if ! awk -f "$HERE/lib/job.awk" "$1" > "$_flat"; then
        job_fail "$(sed -n 's/^!error'"$TAB"'//p' "$_flat" | head -n 1)"
    fi
    _ids="$RUN_DIR/log/job.ids"
    _vals="$RUN_DIR/log/job.vals"
    JOB_PARAMS="$RUN_DIR/log/job_params.tsv"
    : > "$_ids"; : > "$_vals"; : > "$JOB_PARAMS"
    _fmt=''; _kind=''; _min=''
    while IFS="$TAB" read -r _p _v; do
        case "$_p" in
            format)        _fmt=$_v ;;
            kind)          _kind=$_v ;;
            job_id)        JOB_ID=$_v ;;
            snapshot)      JOB_SNAPSHOT=$_v ;;
            baseline_run)  JOB_BASELINE=$_v ;;
            collector_min) _min=$_v ;;
            created_at)    ;;
            # база задания — дописывает dbtun-prep pull на сервере клиента (настоящие DBID и PDB по карте имён)
            db.dbid)       JOB_DBID=$_v ;;
            db.container)  JOB_CONTAINER=$_v ;;
            checks.[0-9]*.id)
                _n=${_p#checks.}; printf '%s\t%s\n' "${_n%%.*}" "$_v" >> "$_ids" ;;
            checks.[0-9]*.params.*.[0-9]*)
                _n=${_p#checks.}; _n=${_n%%.*}; _r=${_p#checks.$_n.params.}
                printf '%s\t%s\t%s\n' "$_n" "${_r%.*}" "$_v" >> "$_vals" ;;
            *) job_fail "unknown field $_p" ;;
        esac
    done < "$_flat"
    [ "$_fmt" = dbtun-job/1 ] || job_fail "format must be dbtun-job/1, not '$_fmt'"
    [ "$_kind" = targeted ] || job_fail "kind must be targeted, not '$_kind'"
    matches "$JOB_ID" '^j-[0-9a-f]{16}$' || job_fail "bad job_id '$JOB_ID'"
    matches "$JOB_SNAPSHOT" '^[0-9a-f]{16}$' || job_fail "bad snapshot '$JOB_SNAPSHOT'"
    case "$JOB_BASELINE" in '\N'|'') JOB_BASELINE='' ;;
        *) matches "$JOB_BASELINE" '^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{4}$' || job_fail "bad baseline_run '$JOB_BASELINE'" ;;
    esac
    case "$JOB_DBID" in '\N') JOB_DBID='' ;; esac
    case "$JOB_CONTAINER" in '\N') JOB_CONTAINER='' ;; esac
    [ -z "$JOB_DBID" ] || matches "$JOB_DBID" '^[0-9]{1,20}$' || job_fail "bad db.dbid '$JOB_DBID'"
    [ -z "$JOB_CONTAINER" ] || matches "$JOB_CONTAINER" '^[A-Za-z0-9_$#]{1,128}$' || job_fail "bad db.container '$JOB_CONTAINER'"
    matches "$_min" '^[0-9]+\.[0-9]+\.[0-9]+$' || job_fail "bad collector_min '$_min'"
    ver_ge "$VERSION" "$_min" || job_fail "the job needs collector $_min or newer, this one is $VERSION (dbtun-prep update)"
    [ -s "$_ids" ] || job_fail "no checks in the job"
    CHECKS=''
    while IFS="$TAB" read -r _n _id; do
        awk -F"$TAB" -v id="$_id" '$1 == id { f = 1 } END { exit !f }' "$HERE/index.tsv" ||
            job_fail "check $_id is not in collector $VERSION"
        awk -F"$TAB" -v id="$_id" '$1 == id { f = 1 } END { exit !f }' "$HERE/params.tsv" ||
            job_fail "check $_id takes no job parameters"
        in_list "$_id" "$CHECKS" && job_fail "check $_id is listed twice"
        CHECKS=${CHECKS:+$CHECKS,}$_id
        # every declared parameter: name, number and form of the values
        while IFS="$TAB" read -r _c _name _type _max _pat; do
            [ "$_c" = "$_id" ] || continue
            _cnt=0
            while IFS="$TAB" read -r _vn _vname _v; do
                [ "$_vn" = "$_n" ] && [ "$_vname" = "$_name" ] || continue
                matches "$_v" "$_pat" || job_fail "$_id: value '$_v' of $_name does not match $_pat"
                # список уходит в psql одной строкой через запятую (PostgreSQL) — в значении её быть не может
                case "$_v" in *,*) job_fail "$_id: value '$_v' of $_name has a comma" ;; esac
                # имена в задании сервиса — псевдонимы: их раскрывает dbtun-prep на этом сервере (pull — сам)
                if printf '%s\n' "$_v" | grep -Eq '(^|[.])[A-Z]_[0-9A-HJKMNP-TV-Z]{10}([.]|$)'; then
                    job_fail "$_id: $_name names pseudonyms ($_v): reveal the job on this server first — dbtun-prep job $JOB_SRC (a job taken by dbtun-prep pull is revealed already)"
                fi
                in_list "$_v" "$(awk -F"$TAB" -v c="$_id" -v p="$_name" '$1 == c && $2 == p { printf "%s%s", s, $3; s = "," }' "$JOB_PARAMS")" &&
                    continue
                printf '%s\t%s\t%s\n' "$_id" "$_name" "$_v" >> "$JOB_PARAMS"
                _cnt=$((_cnt + 1))
            done < "$_vals"
            [ "$_cnt" -ge 1 ] || job_fail "$_id: no values for $_name"
            [ "$_cnt" -le "$_max" ] || job_fail "$_id: $_cnt values of $_name, at most $_max"
        done < "$HERE/params.tsv"
        # a parameter the check does not declare
        while IFS="$TAB" read -r _vn _vname _v; do
            [ "$_vn" = "$_n" ] || continue
            awk -F"$TAB" -v c="$_id" -v p="$_vname" '$1 == c && $2 == p { f = 1 } END { exit !f }' "$HERE/params.tsv" ||
                job_fail "$_id has no parameter $_vname"
        done < "$_vals"
    done < "$_ids"
    rm -f "$_flat" "$_ids" "$_vals"
}
