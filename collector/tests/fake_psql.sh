#!/bin/bash
# Поддельный psql для тестов collector/postgres/collect.sh: читает сценарий из stdin (пролог, BEGIN, файл, COMMIT),
# узнаёт контекст или проверку по первой строке файла и отвечает синтетическими строками по типам колонок обёртки.
# База сеанса — последний dbname= строки подключения (-d); каждое подключение пишется в FAKE_PG_LOG.
# FAKE_PG_VERSION_NUM (160004), FAKE_PGSS (версия расширения, пусто — не создано), FAKE_PGSS_BROKEN=1 (создано, но
# библиотека не загружена), FAKE_PG_SUPER (true), FAKE_FAIL=<check_id>, FAKE_FAIL_DB=<база> — ошибка в одной базе.
conn=''
vars=''
while [ $# -gt 0 ]; do
    case "$1" in
        -d) conn=$2; shift 2 ;;
        -v) case "$2" in dbtun_*) vars="$vars $2" ;; esac; shift 2 ;;
        *)  shift ;;
    esac
done
script=$(cat)
US=$(printf '\037')
r() { printf 'R%s%s%s%s\n' "$US" "$1" "$US" "$2"; }
# j ПОЛЕ… -> поля через US в одну строку
j() {
    _jo=$1
    shift
    for _jx in "$@"; do _jo="$_jo$US$_jx"; done
    printf '%s\n' "$_jo"
}
# fake_tick NAME -> номер снимка выборки (1, 2…): счётчик в каталоге FAKE_PG_LOG
fake_tick() {
    _tf="${FAKE_PG_LOG:-/tmp/fake_pg}.tick.$1"
    _tn=$(( $(cat "$_tf" 2>/dev/null || echo 0) + 1 ))
    printf '%s\n' "$_tn" > "$_tf"
    printf '%s' "$_tn"
}

# dbname='a\'b' -> a'b (последний dbname побеждает, как в libpq)
db=$(printf '%s\n' "$conn" | awk '{
    s = $0; out = ""
    while ((i = index(s, "dbname=")) > 0) {
        s = substr(s, i + 7); v = ""
        if (substr(s, 1, 1) == "\047") {
            k = 2
            while (k <= length(s)) {
                c = substr(s, k, 1)
                if (c == "\\") { v = v substr(s, k + 1, 1); k += 2; continue }
                if (c == "\047") break
                v = v c; k++
            }
        } else { split(s, a, " "); v = a[1] }
        out = v
    }
    print out }')
[ -n "$db" ] || db=postgres
[ -n "${FAKE_PG_LOG:-}" ] && printf '%s\n' "$db" >> "$FAKE_PG_LOG"
# параметры задания (-v dbtun_…) — в FAKE_PG_VARS: «база параметры»
[ -n "${FAKE_PG_VARS:-}" ] && [ -n "$vars" ] && printf '%s%s\n' "$db" "$vars" >> "$FAKE_PG_VARS"

head=$(printf '%s\n' "$script" | grep -m 1 -E '^-- dbtun')
case "$head" in
    *"context: server version"*)
        r version_num "${FAKE_PG_VERSION_NUM:-160004}" ;;
    *"context: base facts"*)
        v=${FAKE_PG_VERSION_NUM:-160004}
        r version "$((v / 10000)).$((v % 100))"
        r banner "PostgreSQL $((v / 10000)).$((v % 100)) on x86_64-pc-linux-gnu, compiled by gcc 12.2.0, 64-bit"
        r in_recovery false
        r db_name "$db"
        r cluster_name main
        r startup_time 2026-11-20T03:00:00
        r server_tz Europe/Moscow
        r superuser "${FAKE_PG_SUPER:-true}"
        r monitor true
        r pgpro "${FAKE_PGPRO:-false}"
        r cloud "${FAKE_CLOUD:-}"
        if [ -n "${FAKE_PGSS-1.10}" ]; then
            r pgss_version "${FAKE_PGSS-1.10}"
            r pgss_schema public
        fi
        r stats_reset 2026-11-01T00:00:00 ;;
    *"context: Postgres Pro edition"*)
        r pgpro_edition "${FAKE_PGPRO_EDITION:-Enterprise}" ;;
    *"context: cluster identifier"*)
        r dbid 7300000000000000001 ;;
    *"context: databases"*)
        printf 'D%spostgres\nD%sapp\nD%sit'"'"'s db\n' "$US" "$US" "$US"
        r db_total 4 ;;
    *"context: pg_stat_statements is created"*)
        if [ "${FAKE_PGSS_BROKEN:-0}" = 1 ]; then
            echo 'ERROR:  55000: pg_stat_statements must be loaded via "shared_preload_libraries"' >&2
            exit 3
        fi
        r pgss_rows 10 ;;
    *"context: last reset"*)
        r pgss_reset 2026-11-15T00:00:00 ;;
    *"dbtun sample: pg_stat_statements"*)
        # счётчики растут на 100 вызовов и 50 мс между снимками; queryid 333 — только во втором снимке (новый)
        k=$(fake_tick stmt)
        j T stmt '' $((1000 + k * 60))
        j S stmt 10 5 111 app_user app true $((k * 100)) 0 $((k * 50)).25 0 $((k * 7)) 0 0 0 0 0 0 0 0.5 100
        [ "$k" -gt 1 ] && j S stmt 10 5 333 app_user app true 4 0 8 0 1 0 0 0 0 0 0 0 0 0
        ;;
    *"dbtun sample: pg_stat_database"*)
        k=$(fake_tick db)
        j T db '' $((1000 + k * 60))
        j S db 16384 app $((k * 1000)) 0 $((k * 10)) $((k * 900)) 0 0 0 0 0 0 0 0 0 1.5 0 $k
        ;;
    *"dbtun sample: pg_stat_user_tables"*)
        k=$(fake_tick "tab_$db")
        j T tab "$db" $((1000 + k * 60))
        j S tab 16400 shop orders $((k * 5)) $((k * 500000)) 0 0 0 0 0 0 100000 3 0 0
        j S tab 16401 shop idle_t 0 0 0 0 0 0 0 0 10 0 0 0
        ;;
    *"dbtun sample: sessions now"*)
        j A 2026-11-24T10:00:00 4242 app app_user shop-backend 'client backend' active Lock transactionid -77 12 4343
        ;;
    *"context: directories"*)
        # каталоги кластера для проверок ОС: FAKE_PG_PATHS — "роль|каталог" через пробел
        for _p in ${FAKE_PG_PATHS:-}; do printf 'P%s%s%s%s\n' "$US" "${_p%%|*}" "$US" "${_p#*|}"; done ;;
    *"dbtun-collector "*)
        id=$(printf '%s\n' "$head" | sed 's/^-- dbtun-collector [^ ]*: \([^ ]*\) .*/\1/')
        if [ "$id" = "${FAKE_FAIL:-}" ] || { [ -n "${FAKE_FAIL_DB:-}" ] && [ "$db" = "$FAKE_FAIL_DB" ]; }; then
            echo 'ERROR:  42P01: relation "pg_nosuch" does not exist' >&2
            echo 'LINE 3: from pg_nosuch' >&2
            exit 3
        fi
        case "$script" in *"SET search_path = pg_catalog, public;"*) ;; *)
            case "$id" in pg.perf.statement*) echo 'ERROR:  42P01: relation "pg_stat_statements" does not exist' >&2; exit 3 ;; esac ;;
        esac
        row=R
        while IFS= read -r line; do
            case "$line" in
                *"|| chr(31) || "*)
                    e=${line#*"|| chr(31) || "}
                    case "$e" in
                        *"current_database()"*) v=$db ;;
                        *"::bigint::text"*)     v=7 ;;
                        *"to_char("*)           v=2026-11-09T10:00:00 ;;
                        *"substr(("*)           v='a "q" \\ b' ;;
                        *)                      v=1.5 ;;
                    esac
                    row="$row$US$v"
                    ;;
                *"|| chr(31)")
                    row="$row$US"
                    ;;
            esac
        done <<EOF
$script
EOF
        printf '%s\n%s\n' "$row" "$row" ;;
    *)
        echo "fake psql: unknown script: $head" >&2
        exit 3 ;;
esac
echo '#dbtun-end'
exit 0
