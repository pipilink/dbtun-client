#!/bin/bash
# Поддельный sqlplus для тестов collect.sh: читает скрипт из stdin, отвечает на контекст
# и на проверки синтетическими строками по типам колонок из обёрнутого варианта.
# FAKE_FAIL=<check_id> — проверка падает с ORA-00942; FAKE_HANG=<check_id> — зависает (тайм-аут).
# FAKE_VERSION, FAKE_BANNER, FAKE_OPEN_MODE, FAKE_PACK_ACCESS, FAKE_STATSPACK (таблиц PERFSTAT), FAKE_CDB, FAKE_CON,
# FAKE_AWR_PDB (у PDB свои снимки AWR)
# (контейнер сеанса) — подменяют контекст.
script=$(cat)
file=$(printf '%s\n' "$script" | sed -n 's/^@//p' | head -n 1)
# FAKE_SQL_LOG — куда записать параметры задания (define dbtun_sql_ids …): тест порций
[ -n "${FAKE_SQL_LOG:-}" ] && printf '%s\n' "$script" | grep '^define dbtun_sql_ids' | sed "s|^|$(basename "$(dirname "$file")") |" >> "$FAKE_SQL_LOG"
US=$(printf '\037')
r() { printf 'R%s%s%s%s\n' "$US" "$1" "$US" "$2"; }
P() { printf 'P%s%s%s%s\n' "$US" "$1" "$US" "$2"; }

# Сеанс выборки (sample/*.sql): снимки 1 и 2, выборки сеансов, атрибуты курсоров — синтетические, с известными дельтами:
# SQL a — 100 → 150 выполнений; b — только в снимке 2 (новый курсор); c — перезагружен (50 → 10); d — без изменений;
# e — buffer_gets переполнился на 2^32 (4294967000 → 100).
j() {  # j поле… — строка с разделителем US
    _l=$1
    shift
    for _f in "$@"; do _l="$_l$US$_f"; done
    printf '%s\n' "$_l"
}
case "$script" in
    *"/sample/snap"*)
        snap=0
        printf '%s\n' "$script" | while IFS= read -r line; do
            case "$line" in
                @*/sample/snap*.sql)
                    snap=$((snap + 1))
                    if [ $snap = 1 ]; then t=2026-11-13T10:00:00; e=1794564000; else t=2026-11-13T10:10:00; e=1794564600; fi
                    j T $snap $t 2026-11-10T03:00:00 1 orcl db01.example.com 11.2.0.1.0 $e
                    j M $snap 'DB time' $((1000000000 + snap * 600000000))
                    j M $snap 'DB CPU' $((500000000 + snap * 300000000))
                    j E $snap 'db file sequential read' 'User I/O' $((snap * 1000)) 0 $((snap * 5000000)) '\N' '\N'
                    j Y $snap 'user calls' $((snap * 7000))
                    j O $snap NUM_CPUS 4
                    j O $snap BUSY_TIME $((snap * 60000))
                    q() {  # sql_id executions elapsed buffer_gets: executions, elapsed, 6 waits, gets, reads, rows, 6 more
                        j Q $snap "$1" 777 '\N' "$2" "$3" 0 0 0 0 0 0 "$4" 0 "$2" 0 0 0 0 0 0 1 5000
                    }
                    if [ $snap = 1 ]; then
                        q aaaaaaaaaaaa1 100 1000000 2000; q cccccccccccc1 50 900000 900; q dddddddddddd1 5 10 10
                        q eeeeeeeeeeee1 10 1000 4294967000
                    else
                        q aaaaaaaaaaaa1 150 1600000 3000; q bbbbbbbbbbbb1 7 70000 700; q cccccccccccc1 10 50000 40
                        q dddddddddddd1 5 10 10; q eeeeeeeeeeee1 20 3000 100
                    fi
                    echo '#dbtun-snap-end'
                    ;;
                @*/sample/ash.sql)
                    # 36 колонок ora.perf.awr_ash: сеанс 101 ждёт enq: TM на объекте 12345, его держит сеанс 102
                    j H 1 2026-11-13T10:05:00 1 101 7 FOREGROUND 80 aaaaaaaaaaaa1 0 '\N' '\N' '\N' '\N' '\N' '\N' '\N' \
                        'enq: TM - contention' Application 1414332420 12345 0 WAITING '\N' VALID 102 '\N' 12345 4 100 \
                        '\N' '\N' '\N' '\N' 'JDBC Thin Client' app app01
                    ;;
                @*/sample/attr.sql)
                    j A aaaaaaaaaaaa1 777 APP billing '\N' 42 0 0
                    echo '#dbtun-sample-end'
                    ;;
            esac
        done
        exit 0
        ;;
esac

case "$file" in
    */ctx_base.sql)
        r version "${FAKE_VERSION:-11.2.0.1.0}"
        r banner "${FAKE_BANNER:-Oracle Database 11g Enterprise Edition Release 11.2.0.1.0 - 64bit Production}"
        r open_mode "${FAKE_OPEN_MODE:-READ WRITE}"
        r role PRIMARY
        r dbid 1234567890
        r db_name ORCL
        r instance_name orcl
        r host_name db01.example.com
        r startup_time 2026-10-28T03:12:44
        r db_tz +03:00
        ;;
    */ctx_open.sql)
        r isdba TRUE
        r pack_access "${FAKE_PACK_ACCESS:-DIAGNOSTIC+TUNING}"
        r statspack "${FAKE_STATSPACK:-0}"
        r platform 'Linux x86 64-bit'
        ;;
    */ctx_cdb.sql)
        r cdb "${FAKE_CDB:-NO}"
        r con_name "${FAKE_CON:-ORCL}"
        ;;
    */ctx_awr_cdb.sql)
        [ -n "${FAKE_AWR_PDB:-}" ] && r awr_dbid 431211856     # PDB со своими снимками AWR
        ;;
    */ctx_statspack.sql)
        r begin_snap 120
        r end_snap 168
        r awr_oldest 2026-09-01T00:00:00
        r sp_level 7
        ;;
    */ctx_paths.sql)
        P datafile /u01/oradata/ORCL
        P redo /u01/oradata/ORCL
        P control /u01/oradata/ORCL
        P fra /u01/fra
        P audit /u01/app/oracle/admin/ORCL/adump
        P archive 'LOCATION=/u01/arch MANDATORY'
        P archive 'SERVICE=stby ASYNC'
        P archive 'location="USE_DB_RECOVERY_FILE_DEST"'
        P diag /u01/app/oracle
        P trace '?/rdbms/log'
        ;;
    */ctx_paths_diag.sql)
        P trace /u01/app/oracle/diag/rdbms/orcl/orcl/trace
        P adr /u01/app/oracle
        ;;
    */ctx_paths_open.sql)
        P dump /u01/app/oracle/admin/ORCL/dpdump/
        ;;
    */ctx_awr.sql)
        r begin_snap 41210
        r end_snap 41378
        r awr_oldest 2026-10-05T00:00:00
        ;;
    *)
        id=$(basename "$(dirname "$file")")
        if [ "$id" = "${FAKE_FAIL:-}" ]; then
            echo "ERROR at line 5:"
            echo "ORA-00942: table or view does not exist"
            exit 3
        fi
        if [ "$id" = "${FAKE_HANG:-}" ]; then
            sleep 30
        fi
        row=R
        while IFS= read -r line; do
            case "$line" in
                *"|| chr(31) ||"*)
                    case "$line" in
                        *"'TM9'"*)     v=7 ;;
                        *YYYY-MM-DD*)  v=2026-11-09T10:00:00 ;;
                        *)             v='a "q" \\ b' ;;
                    esac
                    row="$row$US$v"
                    ;;
                *"|| chr(31)")
                    row="$row$US"
                    ;;
            esac
        done < "$file"
        printf '%s\n%s\n' "$row" "$row"
        ;;
esac
echo '#dbtun-end'
exit 0
