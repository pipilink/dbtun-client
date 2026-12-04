# dbtun-collector (PostgreSQL): rows of the sample checks from two snapshots and the session samples.
#   awk -v dir=DIR -f convert.awk snap0.tsv snap1.tsv act.tsv
# snap0/snap1 — output of sample/pgss-*.sql, db-*.sql, tables.sql at the start (T0) and at the end (T1) of the sample:
#   T<US>kind<US>database<US>epoch          — time of the snapshot (kind: stmt, db, tab; database — for tab)
#   S<US>stmt<US>userid<US>dbid<US>queryid<US>user<US>database<US>toplevel<US>calls<US>plans<US>exec_ms<US>plan_ms
#            <US>rows<US>hit<US>read<US>dirtied<US>written<US>temp_r<US>temp_w<US>blk_read_ms<US>blk_write_ms<US>wal
#   S<US>db<US>datid<US>database<US>xact_commit…<US>sessions
#   S<US>tab<US>relid<US>schema<US>table<US>seq_scan…<US>autoanalyze_count   (database — from the T line before)
# act.tsv — <sample_no><US>A<US>time<US>pid<US>database<US>user<US>application<US>backend_type<US>state
#           <US>wait_event_type<US>wait_event<US>query_id<US>xact_age_s<US>blocker_pid
# Output (DIR/<check>.out): rows R<US>v1<US>…<US> of pg.perf.statements_delta, pg.perf.tables_delta,
# pg.perf.db_stats_delta (T1 − T0; an entry reset or new in the window — its T1 values), pg.perf.activity_samples,
# each file ends with #dbtun-end. Strings: backslash doubled, empty — \N (as in the wrapper of the checks).

BEGIN { FS = "\037"; US = "\037" }

function f(v,   n, i, p, o) {
    if (v == "") return "\\N" US
    n = split(v, p, "\\")
    o = p[1]
    for (i = 2; i <= n; i++) o = o "\\\\" p[i]
    return o US
}
function d(a, b, reset) {               # delta of a cumulative value: T1 − T0, after a reset — T1
    if (b == "") return ""
    if (a == "" || reset) return b
    return b - a
}
function num(v, prec) { return (v == "") ? "" : sprintf(prec ? "%.3f" : "%.0f", v) }

FNR == 1 { file++ }

file <= 2 && $1 == "T" {
    if ($2 == "tab") TT[file, $3] = $4; else TT[file, $2] = $4
    if ($2 == "tab") curdb = $3
    next
}
file <= 2 && $1 == "S" && $2 == "stmt" {
    k = $3 US $4 US $5 US $8
    if (file == 1) { for (i = 9; i <= 22; i++) S0[k, i] = $i; S0[k] = 1; next }
    SK[++ns] = k; SN[k] = $6 US $7 US $8
    for (i = 9; i <= 22; i++) S1[k, i] = $i
    SQ[k] = $5
    next
}
file <= 2 && $1 == "S" && $2 == "db" {
    k = $3
    if (file == 1) { for (i = 5; i <= 20; i++) D0[k, i] = $i; D0[k] = 1; next }
    DK[++nd] = k; DN[k] = $4
    for (i = 5; i <= 20; i++) D1[k, i] = $i
    next
}
file <= 2 && $1 == "S" && $2 == "tab" {
    k = curdb US $3
    if (file == 1) { for (i = 6; i <= 17; i++) T0[k, i] = $i; T0[k] = 1; next }
    TK[++nt] = k; TN[k] = curdb US $4 US $5; TD[k] = curdb
    for (i = 6; i <= 17; i++) T1[k, i] = $i
    next
}
file == 3 && $2 == "A" {
    printf "R%s", US > (dir "/pg.perf.activity_samples.out")
    printf "%s", f($1) f($3) f($4) f($5) f($6) f($7) f($8) f($9) f($10) f($11) f($12) f($13) f($14) > (dir "/pg.perf.activity_samples.out")
    printf "\n" > (dir "/pg.perf.activity_samples.out")
    next
}

END {
    out = dir "/pg.perf.statements_delta.out"
    iv = (TT[2, "stmt"] != "" && TT[1, "stmt"] != "") ? TT[2, "stmt"] - TT[1, "stmt"] : ""
    for (j = 1; j <= ns; j++) {
        k = SK[j]
        reset = !(k in S0) || (S1[k, 9] + 0 < S0[k, 9] + 0)
        calls = d(S0[k, 9], S1[k, 9], reset)
        if (calls == "" || calls + 0 <= 0) continue
        split(SN[k], nm, US)
        ex = d(S0[k, 11], S1[k, 11], reset)
        line = "R" US f(SQ[k]) f(nm[1]) f(nm[2]) f(nm[3]) f(num(calls)) f(num(d(S0[k, 10], S1[k, 10], reset))) \
            f(num(ex, 1)) f(ex == "" ? "" : num(ex / calls, 1)) f(num(d(S0[k, 12], S1[k, 12], reset), 1)) \
            f(num(d(S0[k, 13], S1[k, 13], reset)))
        for (i = 14; i <= 19; i++) line = line f(num(d(S0[k, i], S1[k, i], reset)))
        line = line f(num(d(S0[k, 20], S1[k, 20], reset), 1)) f(num(d(S0[k, 21], S1[k, 21], reset), 1)) \
            f(num(d(S0[k, 22], S1[k, 22], reset))) f(iv)
        print line > out
    }
    print "#dbtun-end" > out

    out = dir "/pg.perf.db_stats_delta.out"
    iv = (TT[2, "db"] != "" && TT[1, "db"] != "") ? TT[2, "db"] - TT[1, "db"] : ""
    for (j = 1; j <= nd; j++) {
        k = DK[j]
        reset = !(k in D0) || (D1[k, 5] + 0 < D0[k, 5] + 0)
        line = "R" US f(DN[k])
        for (i = 5; i <= 17; i++) line = line f(num(d(D0[k, i], D1[k, i], reset)))
        line = line f(num(d(D0[k, 18], D1[k, 18], reset), 1)) f(num(d(D0[k, 19], D1[k, 19], reset), 1))
        print line f(num(d(D0[k, 20], D1[k, 20], reset))) f(iv) > out
    }
    print "#dbtun-end" > out

    out = dir "/pg.perf.tables_delta.out"
    for (j = 1; j <= nt; j++) {
        k = TK[j]
        reset = !(k in T0) || (T1[k, 6] + 0 < T0[k, 6] + 0)
        act = 0
        for (i = 6; i <= 13; i++) if (d(T0[k, i], T1[k, i], reset) + 0 > 0) act = 1
        if (!act) continue
        split(TN[k], nm, US)
        db = TD[k]
        iv = (TT[2, db] != "" && TT[1, db] != "") ? TT[2, db] - TT[1, db] : ""
        line = "R" US f(nm[1]) f(nm[2]) f(nm[3])
        for (i = 6; i <= 13; i++) line = line f(num(d(T0[k, i], T1[k, i], reset)))
        line = line f(T1[k, 14]) f(T1[k, 15]) f(num(d(T0[k, 16], T1[k, 16], reset))) f(num(d(T0[k, 17], T1[k, 17], reset)))
        print line f(iv) > out
    }
    print "#dbtun-end" > out
    out = dir "/pg.perf.activity_samples.out"
    print "#dbtun-end" > out
}
