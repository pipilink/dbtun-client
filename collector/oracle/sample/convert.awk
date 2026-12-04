# dbtun-collector: вывод сеанса выборки (sample/*.sql) -> строки проверок ora.perf.awr_* в каталоге dir.
# Вход: строки "T|M|E|Y|O|Q<US>снимок<US>…", "H<US>…" (выборка сеансов), "A<US>…" (атрибуты курсоров v$sql).
# Выход: <dir>/<проверка>.out — строки "R<US>…<US>" в порядке колонок схемы и маркер "#dbtun-end", как у SQL-вариантов.
# Снимок 1 — начало выборки (T0), снимок 2 — конец (T1): накопительные значения (время, ожидания, статистики, ОС) —
# по строке на снимок, дельты по ним считает сервис, как у AWR; статистика SQL — дельта T1 − T0 в снимке 2.
# Портабельно для gawk, mawk и BWK awk.

BEGIN {
    FS = "\037"
    US = "\037"
    NQ = 17            # счётчиков SQL в строке Q: executions … px_servers_executions
    WRAP = 4294967296  # 11.2.0.1: накопительный buffer_gets в v$sqlstats переполняется на 2^32
    f_snap = dir "/ora.perf.awr_snapshots.out"
    f_tm = dir "/ora.perf.awr_time_model.out"
    f_ev = dir "/ora.perf.awr_system_event.out"
    f_ss = dir "/ora.perf.awr_sysstat.out"
    f_os = dir "/ora.perf.awr_osstat.out"
    f_sql = dir "/ora.perf.awr_sqlstat.out"
    f_ash = dir "/ora.perf.awr_ash.out"
}

$1 == "T" { tm[$2] = $3; startup = $4; inst = $5; iname = $6; host = $7; ver = $8; epoch[$2] = $9; next }
$1 == "M" { print "R" US $2 US inst US $3 US $4 US > f_tm; next }
$1 == "E" { print "R" US $2 US inst US $3 US $4 US $5 US $6 US $7 US $8 US $9 US > f_ev; next }
$1 == "Y" { print "R" US $2 US inst US $3 US $4 US > f_ss; next }
$1 == "O" { print "R" US $2 US inst US $3 US $4 US > f_os; next }
$1 == "Q" {
    key = $3 US $4
    if ($2 == 1) { q1[key] = $0; next }
    q2[key] = $0
    order[++nq2] = key
    next
}
$1 == "A" { attr[$2 US $3] = $4 US $5 US $6 US $7 US $8 US $9; next }
$1 == "H" { print "R" substr($0, 2) US > f_ash; nash++; next }

END {
    if (tm[1] != "") print "R" US 1 US inst US tm[1] US tm[1] US startup US "\\N" US 0 US iname US host US ver US > f_snap
    if (tm[2] != "") print "R" US 2 US inst US tm[1] US tm[2] US startup US "\\N" US 0 US iname US host US ver US > f_snap
    for (i = 1; i <= nq2; i++) {
        key = order[i]
        n2 = split(q2[key], b, US)
        have = (key in q1)
        if (have) split(q1[key], a, US)
        # курсор перезагружен (выполнений или времени стало меньше) — счётчики с нуля: берётся значение T1
        reload = !have || b[6] + 0 < a[6] + 0 || b[7] + 0 < a[7] + 0
        out = ""
        for (k = 6; k < 6 + NQ; k++) {
            d = reload ? b[k] + 0 : b[k] - a[k]
            if (d < 0 && k == 14) d += WRAP                  # buffer_gets (11.2.0.1)
            if (d < 0) d = b[k] + 0
            dv[k] = d
            out = out sprintf("%.0f", d) US
        }
        if (dv[6] <= 0 && dv[7] <= 0) continue               # в окне не выполнялся
        at = (key in attr) ? attr[key] : "\\N" US "\\N" US "\\N" US "\\N" US "\\N" US "\\N"
        split(at, c, US)
        # snap_id, instance_number, sql_id, plan_hash_value, force_matching_signature, parsing_schema_name, module,
        # sql_profile, optimizer_cost, version_count, sharable_mem, executions … px_execs, program_id, program_line
        print "R" US 2 US inst US b[3] US b[4] US b[5] US c[1] US c[2] US c[3] US c[4] US b[23] US b[24] US out \
              c[5] US c[6] US > f_sql
    }
    files = f_snap " " f_tm " " f_ev " " f_ss " " f_os " " f_sql " " f_ash
    n = split(files, ff, " ")
    for (i = 1; i <= n; i++) {
        print "#dbtun-end" > ff[i]
        close(ff[i])
    }
}
