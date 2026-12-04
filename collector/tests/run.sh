#!/bin/bash
# Тесты коллектора без Oracle: конвертер, статический анализатор, collect.sh с поддельным sqlplus.
# Запуск из корня репозитория: /bin/bash collector/tests/run.sh  (на macOS это bash 3.2 — заодно проверка совместимости)
set -u
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
T=$(mktemp -d "${TMPDIR:-/tmp}/dbtun-test.XXXXXX")
trap 'rm -rf "$T"' EXIT
FAILS=0
ok()   { printf 'ok    %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; FAILS=$((FAILS + 1)); }
US=$(printf '\037')

# --- 1. Конвертер ---------------------------------------------------------------------------------------
AWK="$ROOT/collector/common/lib/to_jsonl.awk"
{
    printf 'noise line\n'
    printf 'R%sabc%s42%s-.5%s2026-11-09T10:00:00\n' "$US" "$US" "$US" "$US"
    printf 'R%sq "x" \\\\ y%s\\N%s.25%s\\N\n' "$US" "$US" "$US" "$US"
    printf 'R%sctl\001z%s-7%s1.0E+40%s2026-01-02T03:04:05\n' "$US" "$US" "$US" "$US"
    printf '#dbtun-end\n'
} > "$T/conv.in"
cat > "$T/conv.expected" <<'EOF'
{"s":"abc","i":42,"n":-0.5,"t":"2026-11-09T10:00:00"}
{"s":"q \"x\" \\ y","i":null,"n":0.25,"t":null}
{"s":"ctl\u0001z","i":-7,"n":1.0E+40,"t":"2026-01-02T03:04:05"}
EOF
awk -v cols="s:string,i:int,n:number,t:time" -v maxrows=10 -v statf="$T/conv.stat" -f "$AWK" "$T/conv.in" > "$T/conv.out"
if diff -u "$T/conv.expected" "$T/conv.out" >/dev/null; then ok "converter: types and escaping"; else fail "converter: types and escaping"; diff -u "$T/conv.expected" "$T/conv.out"; fi
printf 'R%stail  %s\nR%sold  \n#dbtun-end\n' "$US" "$US" "$US" > "$T/conv2.in"
awk -v cols="s:string" -v maxrows=10 -v statf="$T/conv2.stat" -f "$AWK" "$T/conv2.in" > "$T/conv2.out"
if [ "$(cat "$T/conv2.out")" = '{"s":"tail  "}
{"s":"old  "}' ]; then ok "converter: row terminator keeps trailing blanks"; else fail "converter: row terminator keeps trailing blanks"; cat "$T/conv2.out"; fi
grep -q '^rows=3$' "$T/conv.stat" && grep -q '^endseen=1$' "$T/conv.stat" && ok "converter: counters" || fail "converter: counters"

awk -v cols="s:string,i:int,n:number,t:time" -v maxrows=2 -v statf="$T/conv2.stat" -f "$AWK" "$T/conv.in" > /dev/null
grep -q '^truncated=1$' "$T/conv2.stat" && grep -q '^rows=2$' "$T/conv2.stat" && ok "converter: max_rows" || fail "converter: max_rows"

printf 'R%s1%sx\n#dbtun-end\n' "$US" "$US" > "$T/bad.in"
awk -v cols="a:int,b:int" -v maxrows=10 -v statf="$T/bad.stat" -f "$AWK" "$T/bad.in" > /dev/null
grep -q '^bad=1$' "$T/bad.stat" && ok "converter: bad value" || fail "converter: bad value"

if python3 -c 'import json,sys; [json.loads(l) for l in open(sys.argv[1])]' "$T/conv.out" 2>/dev/null; then
    ok "converter: output is valid JSON"; else fail "converter: output is valid JSON"; fi

# --- 2. Сборка и статический анализатор ----------------------------------------------------------------
if python3 "$ROOT/collector/build/build.py" --out "$T/dist" > "$T/build.log" 2>&1; then ok "build"; else fail "build"; cat "$T/build.log"; fi
REL=$(ls -d "$T"/dist/dbtun-collector-oracle-*/ | head -n 1)

lint_case() {  # name sql must_fail_with
    python3 - "$ROOT" "$2" "$3" <<'PY'
import sys
sys.path.insert(0, sys.argv[1] + "/collector/build")
import build
try:
    build.lint_sql(sys.argv[2], "t", [], [], {"v$instance", "dba_objects"})
except build.BuildError as e:
    sys.exit(0 if sys.argv[3] in str(e) else 2)
sys.exit(1)
PY
    if [ $? -eq 0 ]; then ok "lint rejects: $1"; else fail "lint rejects: $1"; fi
}
lint_case "DML"            "select 1 from dual where 1 = (delete from t)" "forbidden word 'delete'"
lint_case "ampersand"      "select 1 from v\$instance -- 2>&1"            "'&' outside"
lint_case "db link"        "select 1 from t@remote"                       "'@' is not allowed"
lint_case "semicolon"      "select 1 from dual; select 2 from dual"       "';' is not allowed"
lint_case "not allowlisted" "select 1 from dba_users"                     "not in allowlist"
lint_case "AWR w/o license" "select 1 from dba_hist_sqlstat"              "diag_pack"
lint_case "AWR root w/o license" "select 1 from awr_root_active_sess_history" "diag_pack"
lint_case "secret column"  "select password from dba_objects"             "secret column"
lint_case "unknown param"  "select &&dbtun_foo from dual"                 "neither built-in"
lint_case "extra paren"    "select 1 from dba_objects where owner not in ('A'))" "extra ')'"
lint_case "missing paren"  "select (1 from dba_objects"                   "missing ')'"

sh_lint_case() {  # name script must_fail_with
    python3 - "$ROOT" "$2" "$3" <<'PY'
import sys
sys.path.insert(0, sys.argv[1] + "/collector/build")
import build
try:
    build.lint_sh(sys.argv[2], "t")
except build.BuildError as e:
    sys.exit(0 if sys.argv[3] in str(e) else 2)
sys.exit(1)
PY
    if [ $? -eq 0 ]; then ok "shell lint rejects: $1"; else fail "shell lint rejects: $1"; fi
}
sh_lint_case "rm"              'check() { rm -f /tmp/x; }'                      "forbidden command 'rm'"
sh_lint_case "write to file"   'check() { echo x > /tmp/x; }'                   "redirection to a file"
sh_lint_case "append"          'check() { echo x >> /tmp/x; }'                  "redirection to a file"
sh_lint_case "sed -i"          "check() { sed -i 's/a/b/' /etc/hosts; }"        "sed -i"
sh_lint_case "find -delete"    'check() { find / -name x -delete; }'            "find -delete"
sh_lint_case "awk system"      "check() { awk '{ system(\"id\") }' /etc/passwd; }" "awk:"
sh_lint_case "awk to file"     "check() { awk '{ print \$1 > \"/tmp/x\" }' f; }" "awk:"
sh_lint_case "sqlplus"         'check() { sqlplus -s / as sysdba; }'           "forbidden command 'sqlplus'"
sh_lint_case "crontab -e"      'check() { crontab -e; }'                        "forbidden command 'crontab'"
sh_lint_case "pgbackrest backup" 'check() { pgbackrest --stanza=main backup; }'    "forbidden command 'pgbackrest'"
sh_lint_case "wal-g delete"    'check() { wal-g delete retain 2 --confirm; }'    "forbidden command 'wal-g'"
sh_lint_case "psql"            'check() { psql -c "drop table t"; }'           "forbidden command 'psql'"
python3 - "$ROOT" <<'PY' && ok "shell lint accepts: backup tools only as list commands (pgbackrest info, wal-g backup-list)" || fail "shell lint accepts backup list commands"
import sys
sys.path.insert(0, sys.argv[1] + "/collector/build")
import build
build.lint_sh("""check() {
    command -v pgbackrest >/dev/null 2>&1 && pgbackrest version
    t60 pgbackrest --output=json --log-level-file=off --log-level-console=off --log-level-stderr=error info
    t60 envdir "$envd" wal-g backup-list --json --detail; wal-g --version
}""", "t")
PY
python3 - "$ROOT" <<'PY' && ok "shell lint accepts: stdout, 2>/dev/null, 2>&1, crontab -l, awk regex with tar" || fail "shell lint accepts"
import sys
sys.path.insert(0, sys.argv[1] + "/collector/build")
import build
build.lint_sh("""check() {
    x=$(crontab -l 2>/dev/null); command -v crontab >/dev/null 2>&1
    awk '/^(tar|cp|rm)$/ { if ($1 > 0) print "a" }' f 2>&1 | head -n 1 >&2
    emit "$(printf '%s' "$x" | cut -f 1)" "a'b"   # comment with > and rm
}""", "t")
PY

# --- 3. collect.sh с поддельным sqlplus ----------------------------------------------------------------
FAKE="$ROOT/collector/tests/fake_sqlplus.sh"
chmod +x "$FAKE"
run_collect() { SQLPLUS="$FAKE" /bin/bash "$REL/collect.sh" "$@"; }

run_collect --diag-pack yes --tuning-pack yes --window-days 40 --out "$T/runs" > "$T/c1.log" 2>&1
rc=$?
RUN=$(ls -d "$T"/runs/dbtun-run-*/ 2>/dev/null | head -n 1)
[ $rc -eq 0 ] && [ -n "$RUN" ] && ok "collect: full run exit 0" || { fail "collect: full run exit 0 (rc=$rc)"; cat "$T/c1.log"; }
python3 - "$RUN" "$REL" <<'PY' && ok "collect: manifest and data match schemas" || fail "collect: manifest and data match schemas"
import json, os, sys
run, rel = sys.argv[1], sys.argv[2]
m = json.load(open(os.path.join(run, "manifest.json")))
sch = json.load(open(os.path.join(rel, "schemas.json")))["checks"]
assert m["format"] == "dbtun-run/1" and m["target"]["licenses"]["diag_pack"] is True
st = {c["id"]: c["status"] for c in m["checks"]}
jobs = {i for i in sch if i.startswith("ora.job.")}                      # только по заданию: в обычном запуске их нет
assert jobs and set(st) == set(sch) - jobs, (set(sch) - jobs) ^ set(st)
assert not os.path.exists(os.path.join(run, "data", "ora.job.sql_cursors.jsonl"))
assert all(s == "ok" for i, s in st.items() if not i.startswith("os.")), st
osr = {c["reason"] for c in m["checks"] if c["id"].startswith("os.")}
assert osr <= {"no_os_access", "not_db_host"} and len(osr) == 1, osr          # не Linux или не сервер базы
assert m["target"]["os"]["checks"] is False and m["target"]["os"]["reason"] in osr
for c in (c for c in m["checks"] if c.get("file")):
    names = [col["name"] for col in sch[c["id"]]["columns"]]
    for line in open(os.path.join(run, c["file"])):
        assert list(json.loads(line)) == names, c["id"]
PY

run_collect --window-days 40 --sample 0 --out "$T/runs2" > "$T/c2.log" 2>&1
RUN2=$(ls -d "$T"/runs2/dbtun-run-*/ | head -n 1)
python3 - "$RUN2" <<'PY' && ok "collect: no license -> AWR skipped, rest ok" || fail "collect: no license -> AWR skipped, rest ok"
import json, sys
m = json.load(open(sys.argv[1] + "/manifest.json"))
st = {c["id"]: c for c in m["checks"]}
assert st["ora.perf.awr_sqlstat"]["status"] == "skipped" and st["ora.perf.awr_sqlstat"]["reason"] == "no_license"
assert st["ora.perf.sql_profiles"]["reason"] == "no_license"
assert st["ora.perf.log_history"]["status"] == "ok" and st["ora.inv.objects"]["status"] == "ok"
assert m["target"]["licenses"]["diag_pack"] is False
PY

FAKE_PACK_ACCESS=NONE run_collect --diag-pack yes --packs perf --sample 0 --out "$T/runs3" > "$T/c3.log" 2>&1
RUN3=$(ls -d "$T"/runs3/dbtun-run-*/ | head -n 1)
python3 - "$RUN3" <<'PY' && ok "collect: answer yes but pack access NONE -> no AWR; --packs filters" || fail "collect: pack access NONE / --packs"
import json, sys
m = json.load(open(sys.argv[1] + "/manifest.json"))
st = {c["id"]: c for c in m["checks"]}
assert st["ora.perf.awr_ash"]["reason"] == "no_license"
assert not any(i.startswith("ora.inv.") for i in st)
PY

run_collect --checks ora.inv.users,ora.perf.tab_stats_history --out "$T/runs3b" > "$T/c3b.log" 2>&1
RUN3B=$(ls -d "$T"/runs3b/dbtun-run-*/ | head -n 1)
python3 - "$RUN3B" <<'PY' && ok "collect: --checks runs only the listed checks" || fail "collect: --checks"
import json, sys
m = json.load(open(sys.argv[1] + "/manifest.json"))
assert sorted(c["id"] for c in m["checks"]) == ["ora.inv.users", "ora.perf.tab_stats_history"], [c["id"] for c in m["checks"]]
assert m["params"]["checks"] == ["ora.inv.users", "ora.perf.tab_stats_history"]
PY

# --connect: пароль — только до @; EZConnect (//host:port/service) после @ — законный адрес
DBTUN_PASSWORD=x run_collect --connect 'sys@//localhost:1521/XEPDB1 as sysdba' --checks ora.inv.users \
    --out "$T/runs3c" > "$T/c3c.log" 2>&1
rc1=$?
run_collect --connect 'sys/secret@//localhost:1521/XEPDB1' --out "$T/runs3d" > "$T/c3d.log" 2>&1
rc2=$?
run_collect --connect 'sys/secret' --out "$T/runs3d" >> "$T/c3d.log" 2>&1
rc3=$?
[ $rc1 -eq 0 ] && [ $rc2 -ne 0 ] && [ $rc3 -ne 0 ] && [ "$(grep -c 'password in --connect' "$T/c3d.log")" = 2 ] \
    && ok "collect: --connect EZConnect ok, password before @ refused" \
    || { fail "collect: --connect EZConnect / password (rc=$rc1 $rc2 $rc3)"; cat "$T/c3c.log" "$T/c3d.log"; }

FAKE_FAIL=ora.inv.users run_collect --exclude ora.inv.segments --sample 0 --out "$T/runs4" > "$T/c4.log" 2>&1
rc=$?
RUN4=$(ls -d "$T"/runs4/dbtun-run-*/ | head -n 1)
python3 - "$RUN4" <<'PY' && [ $rc -eq 1 ] && ok "collect: failing check -> error, exit 1, --exclude" || fail "collect: failing check (rc=$rc)"
import json, os, sys
m = json.load(open(sys.argv[1] + "/manifest.json"))
st = {c["id"]: c for c in m["checks"]}
assert st["ora.inv.users"]["status"] == "error" and st["ora.inv.users"]["code"] == "ORA-00942", st["ora.inv.users"]
assert os.path.exists(sys.argv[1] + "/log/ora.inv.users.err")
assert st["ora.inv.segments"]["reason"] == "excluded"
PY

FAKE_OPEN_MODE=MOUNTED run_collect --diag-pack yes --out "$T/runs5" > "$T/c5.log" 2>&1
RUN5=$(ls -d "$T"/runs5/dbtun-run-*/ | head -n 1)
python3 - "$RUN5" <<'PY' && ok "collect: MOUNTED -> only mounted_ok checks" || fail "collect: MOUNTED"
import json, sys
m = json.load(open(sys.argv[1] + "/manifest.json"))
st = {c["id"]: c for c in m["checks"]}
assert st["ora.inv.instance"]["status"] == "ok" and st["ora.perf.log_history"]["status"] == "ok"
assert st["ora.inv.objects"]["reason"] == "not_open"
assert st["ora.perf.awr_sqlstat"]["reason"] == "not_open"
assert m["target"]["licenses"]["diag_pack"] is False
PY

FAKE_VERSION=9.2.0.8.0 FAKE_BANNER="Oracle9i Enterprise Edition Release 9.2.0.8.0 - 64bit Production" \
    run_collect --diag-pack yes --out "$T/runs6" > "$T/c6.log" 2>&1
RUN6=$(ls -d "$T"/runs6/dbtun-run-*/ | head -n 1)
python3 - "$RUN6" <<'PY' && ok "collect: 9i -> 9i variants, newer checks skipped by version" || fail "collect: 9i"
import json, sys
m = json.load(open(sys.argv[1] + "/manifest.json"))
st = {c["id"]: c for c in m["checks"]}
assert st["ora.inv.instance"]["variant"] == "9i" and st["ora.inv.parameters"]["variant"] == "9i"
assert st["ora.inv.procedures"]["reason"] == "version"
PY

FAKE_VERSION=23.0.0.0.0 FAKE_BANNER="Oracle AI Database 26ai Free Release 23.26.0.0.0 - Develop, Learn, and Run for Free" \
    FAKE_CDB=YES FAKE_CON=APP run_collect --diag-pack yes --tuning-pack yes --packs perf --out "$T/runsF" > "$T/cF.log" 2>&1
FAKE_VERSION=11.2.0.2.0 FAKE_BANNER="Oracle Database 11g Express Edition Release 11.2.0.2.0 - 64bit Production" \
    run_collect --diag-pack yes --packs perf --sample 0 --out "$T/runsX" > "$T/cX.log" 2>&1
python3 - "$(ls -d "$T"/runsF/dbtun-run-*/ | head -n 1)" "$(ls -d "$T"/runsX/dbtun-run-*/ | head -n 1)" <<'PY' \
    && ok "collect: Free includes Diagnostics/Tuning Pack, XE does not; container only in a CDB" \
    || fail "collect: Free/XE packs, container"
import json, sys
free, xe = (json.load(open(d + "/manifest.json")) for d in sys.argv[1:])
assert free["target"]["edition"] == "FREE" and free["target"]["licenses"]["diag_pack"] is True
assert free["target"]["licenses"]["tuning_pack"] is True
assert {c["id"]: c["status"] for c in free["checks"]}["ora.perf.awr_sqlstat"] == "ok"
assert xe["target"]["edition"] == "XE" and xe["target"]["licenses"]["diag_pack"] is False
assert free["target"]["cdb"] is True and free["target"]["container"] == "APP"
assert xe["target"]["cdb"] is False and xe["target"]["container"] is None
assert {c["id"]: c.get("variant") for c in free["checks"]}["ora.perf.awr_ash"] == "awr"      # AWR уровня CDB
PY

FAKE_CDB=YES FAKE_CON=APP FAKE_AWR_PDB=1 FAKE_VERSION=19.0.0.0.0 \
    run_collect --diag-pack yes --packs perf --sample 0 --out "$T/runsPDB" > "$T/cPDB.log" 2>&1
python3 - "$(ls -d "$T"/runsPDB/dbtun-run-*/ | head -n 1)" <<'PY' \
    && ok "collect: PDB with own AWR -> ASH variant awr_pdb (falls back to the CDB-level ASH of the PDB)" \
    || { fail "collect: PDB AWR ASH variant"; tail -5 "$T/cPDB.log"; }
import json, sys
m = json.load(open(sys.argv[1] + "/manifest.json"))
st = {c["id"]: c for c in m["checks"]}
assert m["target"]["window"]["awr_scope"] == "pdb", m["target"]["window"]
assert st["ora.perf.awr_ash"]["variant"] == "awr_pdb" and st["ora.perf.awr_ash"]["status"] == "ok", st["ora.perf.awr_ash"]
assert st["ora.perf.awr_sqlstat"]["variant"] == "awr"
PY

FAKE_STATSPACK=1 run_collect --packs perf --out "$T/runsS" > "$T/cS.log" 2>&1
FAKE_STATSPACK=1 run_collect --diag-pack yes --packs perf --out "$T/runsA" > "$T/cA.log" 2>&1
python3 - "$(ls -d "$T"/runsS/dbtun-run-*/ | head -n 1)" "$(ls -d "$T"/runsA/dbtun-run-*/ | head -n 1)" <<'PY' \
    && ok "collect: no Diagnostics Pack + Statspack -> statspack variants, window from PERFSTAT" || fail "collect: statspack"
import json, sys
sp, awr = (json.load(open(d + "/manifest.json")) for d in sys.argv[1:])
st = {c["id"]: c for c in sp["checks"]}
assert st["ora.perf.awr_sqlstat"]["status"] == "ok" and st["ora.perf.awr_sqlstat"]["variant"] == "statspack"
assert st["ora.perf.awr_system_event"]["variant"] == "statspack"
assert st["ora.perf.awr_ash"]["reason"] == "no_license"                       # ASH в Statspack нет
w = sp["target"]["window"]
assert (w["source"], w["begin_snap"], w["end_snap"], w["statspack_level"]) == ("statspack", 120, 168, 7), w
assert sp["target"]["statspack"] is True and sp["target"]["licenses"]["diag_pack"] is False
sa = {c["id"]: c for c in awr["checks"]}
assert sa["ora.perf.awr_sqlstat"]["variant"] == "awr" and awr["target"]["window"]["source"] == "awr"
PY

DBTUN_ASH_INTERVAL=1 run_collect --packs perf --sample 3s --out "$T/runsP" > "$T/cP.log" 2>&1
rc=$?
RUNP=$(ls -d "$T"/runsP/dbtun-run-*/ 2>/dev/null | head -n 1)
python3 - "$RUNP" <<'PY' && [ $rc -eq 0 ] && ok "collect: no AWR, no Statspack -> sample: AWR checks from v\$ deltas" || { fail "collect: sample (rc=$rc)"; cat "$T/cP.log"; }
import json, os, sys
run = sys.argv[1]
m = json.load(open(os.path.join(run, "manifest.json")))
st = {c["id"]: c for c in m["checks"]}
rows = lambda i: [json.loads(l) for l in open(os.path.join(run, st[i]["file"]))]
w = m["target"]["window"]
assert (w["source"], w["begin_snap"], w["end_snap"], w["sample_s"], w["ash_interval_s"]) == ("sample", 1, 2, 600, 1), w
assert abs(w["days"] - 600 / 86400) < 1e-5 and w["begin_time"] == "2026-11-13T10:00:00", w
assert w["statspack_level"] is None and w["awr_oldest"] is None
for i in ("ora.perf.awr_snapshots", "ora.perf.awr_time_model", "ora.perf.awr_system_event", "ora.perf.awr_sysstat",
          "ora.perf.awr_osstat", "ora.perf.awr_sqlstat", "ora.perf.awr_ash", "ora.perf.awr_sqltext",
          "ora.perf.awr_sql_plan"):
    assert st[i]["status"] == "ok" and st[i]["variant"] == "sample", st[i]
assert st["ora.perf.awr_seg_stat"]["reason"] == "no_license" and st["ora.perf.sql_profiles"]["reason"] == "no_license"
snaps = rows("ora.perf.awr_snapshots")
assert [(s["snap_id"], s["begin_time"], s["end_time"]) for s in snaps] == [
    (1, "2026-11-13T10:00:00", "2026-11-13T10:00:00"), (2, "2026-11-13T10:00:00", "2026-11-13T10:10:00")], snaps
tm = {(r["snap_id"], r["stat_name"]): r["value"] for r in rows("ora.perf.awr_time_model")}
assert tm[(2, "DB time")] - tm[(1, "DB time")] == 600000000
sq = {r["sql_id"]: r for r in rows("ora.perf.awr_sqlstat")}
assert set(sq) == {"aaaaaaaaaaaa1", "bbbbbbbbbbbb1", "cccccccccccc1", "eeeeeeeeeeee1"}, set(sq)   # d — без выполнений
a = sq["aaaaaaaaaaaa1"]
assert (a["snap_id"], a["executions"], a["elapsed_us"], a["buffer_gets"], a["rows_processed"]) == (2, 50, 600000, 1000, 50), a
assert (a["parsing_schema_name"], a["module"], a["optimizer_cost"], a["plan_hash_value"]) == ("APP", "billing", 42, 777), a
assert sq["bbbbbbbbbbbb1"]["executions"] == 7 and sq["bbbbbbbbbbbb1"]["parsing_schema_name"] is None   # новый курсор
assert sq["cccccccccccc1"]["executions"] == 10 and sq["cccccccccccc1"]["elapsed_us"] == 50000          # перезагружен
assert sq["eeeeeeeeeeee1"]["buffer_gets"] == 396 and sq["eeeeeeeeeeee1"]["executions"] == 10           # 2^32
ash = rows("ora.perf.awr_ash")
assert len(ash) == 3 and ash[0]["event"] == "enq: TM - contention" and ash[0]["p2"] == 12345, ash[0]
assert ash[0]["blocking_session"] == 102 and ash[0]["current_obj"] == 12345 and ash[0]["program"] == "JDBC Thin Client"
assert not os.path.exists(os.path.join(run, "log", "sample"))
PY

FAKE_STATSPACK=1 DBTUN_ASH_INTERVAL=1 run_collect --packs perf --sample 2s --out "$T/runsQ" > "$T/cQ.log" 2>&1
FAKE_STATSPACK=1 run_collect --packs perf --out "$T/runsR" > "$T/cR.log" 2>&1
python3 - "$(ls -d "$T"/runsQ/dbtun-run-*/ | head -n 1)" "$(ls -d "$T"/runsR/dbtun-run-*/ | head -n 1)" <<'PY' \
    && ok "collect: --sample N replaces Statspack; auto keeps Statspack" || fail "collect: sample vs Statspack"
import json, sys
q, r = (json.load(open(d + "/manifest.json")) for d in sys.argv[1:])
assert q["target"]["window"]["source"] == "sample"
assert {c["id"]: c for c in q["checks"]}["ora.perf.awr_sqlstat"]["variant"] == "sample"
assert r["target"]["window"]["source"] == "statspack" and r["target"]["window"]["sample_s"] is None
assert {c["id"]: c for c in r["checks"]}["ora.perf.awr_sqlstat"]["variant"] == "statspack"
PY

run_collect --list --packs perf --out "$T" > "$T/listS.log" 2>&1
grep -q '^RUN   ora.perf.awr_sqlstat *sample' "$T/listS.log" && grep -q 'sample: 600s would run' "$T/listS.log" \
    && ok "collect: --list plans a 10-minute sample without AWR and Statspack" || { fail "collect: --list sample"; cat "$T/listS.log"; }

run_collect --list --diag-pack yes --out "$T" > "$T/list.log" 2>&1
grep -q '^RUN   ora.perf.awr_ash' "$T/list.log" && ! ls -d "$T"/.dbtun-list-* >/dev/null 2>&1 \
    && ok "collect: --list prints plan and leaves nothing" || fail "collect: --list"

run_collect --list --diag-pack yes --out "$T" 2>&1 | head -1 > /dev/null
sleep 1
! ls -d "$T"/.dbtun-list-* >/dev/null 2>&1 \
    && ok "collect: --list cut short by a pipe leaves nothing" || fail "collect: --list | head left a directory"

FAKE_HANG=ora.inv.version DBTUN_TIMEOUT_CAP=2 run_collect --packs inv --out "$T/runs7" > "$T/c7.log" 2>&1
RUN7=$(ls -d "$T"/runs7/dbtun-run-*/ | head -n 1)
python3 - "$RUN7" <<'PY' && ok "collect: hung check -> timeout (watchdog without coreutils timeout)" || fail "collect: timeout"
import json, sys
m = json.load(open(sys.argv[1] + "/manifest.json"))
st = {c["id"]: c for c in m["checks"]}
assert st["ora.inv.version"]["status"] == "timeout", st["ora.inv.version"]
PY

run_collect --os no --packs os,inv --out "$T/runs8" > "$T/c8.log" 2>&1
python3 - "$(ls -d "$T"/runs8/dbtun-run-*/ | head -n 1)" <<'PY' && ok "collect: --os no -> OS checks skipped (os_off)" || fail "collect: --os no"
import json, sys
m = json.load(open(sys.argv[1] + "/manifest.json"))
st = {c["id"]: c for c in m["checks"]}
assert st["os.inv.host"]["status"] == "skipped" and st["os.inv.host"]["reason"] == "os_off"
assert st["ora.inv.instance"]["status"] == "ok"
assert m["target"]["os"]["checks"] is False and m["target"]["os"]["reason"] == "os_off"
PY

# --- 3a. Задание сервиса (--job, dbtun-job/1): только его проверки, значения по шаблону, порции по 14 sql_id --------
mkjob() {  # файл min ids_cursors ids_binds [лишнее поле]
    {
        printf '{"format": "dbtun-job/1", "job_id": "j-0123456789abcdef", "collector_min": "%s", "kind": "targeted",\n' "$2"
        printf ' "baseline_run": "20261109T143000Z-4f2a", "snapshot": "fedcba9876543210", "created_at": "2026-12-01T10:00:00Z",%s\n' "${5:-}"
        printf ' "checks": [\n  {"id": "ora.job.sql_cursors", "params": {"sql_ids": [%s]}},\n' "$3"
        printf '  {"id": "ora.job.sql_shared_cursor", "params": {"sql_ids": [%s]}},\n' "$3"
        printf '  {"id": "ora.job.sql_binds", "params": {"sql_ids": [%s]}},\n' "$4"
        printf '  {"id": "ora.job.sql_plan_cache", "params": {"sql_ids": [%s]}}\n ]\n}\n' "$4"
    } > "$1"
}
IDS20=$(i=0; while [ $i -lt 20 ]; do printf '%s"%013d"' "${s:-}" $i; s=,; i=$((i + 1)); done)
mkjob "$T/job1.json" 0.1.0 "$IDS20" '"7h35uxf5uhmm1", "g0bggfqrddc4w"'
FAKE_SQL_LOG="$T/job1.sql" run_collect --job "$T/job1.json" --out "$T/runsj" > "$T/cj.log" 2>&1
rc=$?
RUNJ=$(ls -d "$T"/runsj/dbtun-run-*/ 2>/dev/null | head -n 1)
[ $rc -eq 0 ] && [ -n "$RUNJ" ] && ok "job: run exit 0" || { fail "job: run exit 0 (rc=$rc)"; cat "$T/cj.log"; }
python3 - "$RUNJ" "$T/job1.sql" <<'PY' && ok "job: only its checks, kind targeted, job and baseline in the manifest, portions of 14" || fail "job: manifest and portions"
import json, sys
m = json.load(open(sys.argv[1] + "/manifest.json"))
assert m["kind"] == "targeted" and m["baseline_run"] == "20261109T143000Z-4f2a", m["kind"]
assert m["job"] == {"id": "j-0123456789abcdef", "snapshot": "fedcba9876543210"}, m.get("job")
st = {c["id"]: c for c in m["checks"]}
assert sorted(st) == ["ora.job.sql_binds", "ora.job.sql_cursors", "ora.job.sql_plan_cache", "ora.job.sql_shared_cursor"], sorted(st)
assert st["ora.job.sql_cursors"]["rows"] == 4 and st["ora.job.sql_binds"]["rows"] == 2   # 2 порции × 2 строки, 1 × 2
lines = open(sys.argv[2]).read().splitlines()
cur = [l for l in lines if l.startswith("ora.job.sql_cursors ")]
assert len(cur) == 2 and cur[0].count("'") == 28 and cur[1].count("'") == 12, cur
assert all(len(l.split('"')[1]) <= 240 for l in lines), max(len(l.split('"')[1]) for l in lines)  # значение DEFINE
assert "define dbtun_sql_ids = \"'7h35uxf5uhmm1','g0bggfqrddc4w'\"" in [l.split(" ", 1)[1] for l in lines]
PY
job_refused() {  # имя файл ожидаемый-текст
    rm -rf "$T/runsjx"
    run_collect --job "$2" --out "$T/runsjx" > "$T/cjx.log" 2>&1
    rc=$?
    if [ $rc -eq 2 ] && grep -q "the job is refused: .*$3" "$T/cjx.log" && ! ls -d "$T"/runsjx/dbtun-run-* >/dev/null 2>&1; then
        ok "job refused: $1"; else fail "job refused: $1 (rc=$rc)"; cat "$T/cjx.log"; fi
}
mkjob "$T/job2.json" 0.1.0 '"7h35uxf5uhmm1", "x'"'"') or 1=1--"' '"7h35uxf5uhmm1"'
job_refused "value not by the pattern" "$T/job2.json" "does not match"
mkjob "$T/job3.json" 9.9.9 '"7h35uxf5uhmm1"' '"7h35uxf5uhmm1"'
job_refused "collector too old" "$T/job3.json" "needs collector 9.9.9"
mkjob "$T/job4.json" 0.1.0 '"7h35uxf5uhmm1"' '"7h35uxf5uhmm1"' ' "sql": "select 1 from dual",'
job_refused "unknown field" "$T/job4.json" "unknown field sql"
sed 's/ora.job.sql_binds/ora.inv.users/' "$T/job1.json" > "$T/job5.json"
job_refused "check without job parameters" "$T/job5.json" "takes no job parameters"
IDS60=$(i=0; while [ $i -lt 60 ]; do printf '%s"%013d"' "${s2:-}" $i; s2=,; i=$((i + 1)); done)
mkjob "$T/job6.json" 0.1.0 "$IDS60" '"7h35uxf5uhmm1"'
job_refused "too many values" "$T/job6.json" "at most 50"
printf '{"format": "dbtun-job/1", "checks": [' > "$T/job7.json"
job_refused "broken JSON" "$T/job7.json" "expected"
sed 's/"ora.job.sql_plan_cache"/"ora.job.sql_ash"/' "$T/job1.json" > "$T/job9.json"
run_collect --job "$T/job9.json" --out "$T/runsj9" > "$T/cj9.log" 2>&1
python3 - "$(ls -d "$T"/runsj9/dbtun-run-*/ | head -n 1)" <<'PY' && ok "job: ASH without Diagnostics Pack — skipped, no_license" || fail "job: ASH without license"
import json, sys
st = {c["id"]: c for c in json.load(open(sys.argv[1] + "/manifest.json"))["checks"]}
assert st["ora.job.sql_ash"]["status"] == "skipped" and st["ora.job.sql_ash"]["reason"] == "no_license", st["ora.job.sql_ash"]
assert st["ora.job.sql_cursors"]["status"] == "ok"
PY
run_collect --job "$T/job1.json" --packs inv > "$T/cj8.log" 2>&1
[ $? -ne 0 ] && grep -q "do not combine it with --packs" "$T/cj8.log" && ok "job: not with --packs" || fail "job: not with --packs"

# --- 3b. База задания (блок db от dbtun-prep pull) и --jobs DIR: каждое задание каталога, собранное — в done/ -------
mkjob "$T/jobdb.json" 0.1.0 '"7h35uxf5uhmm1"' '"7h35uxf5uhmm1"' ' "db": {"dbid": "1234567890", "container": ""},'
mkjob "$T/jobot.json" 0.1.0 '"7h35uxf5uhmm1"' '"7h35uxf5uhmm1"' ' "db": {"dbid": "999", "container": null},'
sed -i.bak 's/j-0123456789abcdef/j-00000000000000ff/' "$T/jobot.json"
run_collect --job "$T/jobot.json" --out "$T/runsjo" > "$T/cjo.log" 2>&1
rc=$?
if [ $rc -eq 4 ] && grep -q "is for database DBID 999; this connection is DBID 1234567890 — skipped" "$T/cjo.log" &&
    ! ls -d "$T"/runsjo/dbtun-run-* >/dev/null 2>&1; then ok "job: another database — exit 4, nothing collected"
else fail "job: another database (rc=$rc)"; cat "$T/cjo.log"; fi
mkjob "$T/jobbad.json" 0.1.0 '"7h35uxf5uhmm1"' '"7h35uxf5uhmm1"' ' "db": {"dbid": "1; drop", "container": ""},'
job_refused "bad db.dbid" "$T/jobbad.json" "bad db.dbid"
mkdir -p "$T/jobs"
cp "$T/jobdb.json" "$T/jobs/j-0123456789abcdef.json"
cp "$T/jobot.json" "$T/jobs/j-00000000000000ff.json"
run_collect --jobs "$T/jobs" --out "$T/runsjj" > "$T/cjj.log" 2>&1
rc=$?
n=$(ls -d "$T"/runsjj/dbtun-run-* 2>/dev/null | wc -l | tr -d ' ')
if [ $rc -eq 0 ] && [ "$n" = 1 ] && [ -f "$T/jobs/done/j-0123456789abcdef.json" ] && [ -f "$T/jobs/j-00000000000000ff.json" ] &&
    grep -q "j-00000000000000ff.json is for another database" "$T/cjj.log"; then
    ok "jobs: the job of this database collected and moved to done/, another database's job stays"
else fail "jobs: directory run (rc=$rc, runs=$n)"; cat "$T/cjj.log"; fi
run_collect --jobs "$T/jobs" --packs inv > "$T/cjk.log" 2>&1
[ $? -ne 0 ] && grep -q "do not combine it with --packs" "$T/cjk.log" && ok "jobs: not with --packs" || fail "jobs: not with --packs"

# --- 4. Проверки ОС по дереву с образцами (только Linux: GNU find -printf, stat -c) -------------------------
if [ "$(uname -s)" = Linux ]; then
    FIX="$ROOT/collector/tests/os_root"
    DBTUN_OS_ROOT="$FIX" ORACLE_HOME=/u01/app/oracle/product/19.0.0/dbhome_1 TNS_ADMIN='' \
        run_collect --os yes --packs os --out "$T/runs9" > "$T/c9.log" 2>&1
    rc=$?
    RUN9=$(ls -d "$T"/runs9/dbtun-run-*/ | head -n 1)
    [ $rc -eq 0 ] && ok "os: run exit 0" || { fail "os: run exit 0 (rc=$rc)"; cat "$T/c9.log"; }
    python3 - "$RUN9" "$REL" <<'PY' && ok "os: rows match schemas and fixtures" || fail "os: rows match schemas and fixtures"
import json, os, sys
run, rel = sys.argv[1], sys.argv[2]
m = json.load(open(os.path.join(run, "manifest.json")))
sch = json.load(open(os.path.join(rel, "schemas.json")))["checks"]
st = {c["id"]: c for c in m["checks"]}
assert m["target"]["os"] == {"name": "linux", "checks": True, "reason": None}, m["target"]["os"]
assert all(c["status"] in ("ok", "empty") for c in st.values()), st
D = {}
for c in m["checks"]:
    rows = [json.loads(l) for l in open(os.path.join(run, c["file"]))] if c.get("file") else []
    for r in rows:
        assert list(r) == [col["name"] for col in sch[c["id"]]["columns"]], c["id"]
    D[c["id"]] = rows
[h] = D["os.inv.host"]
assert (h["os_name"], h["thp_enabled"], h["thp_defrag"], h["cpus"]) == ("Oracle Linux Server 8.9", "always", "never", 2), h
assert h["mem_total"] == 16384000 * 1024 and h["hugepages_total"] == 0 and h["pswpin"] == 2600000, h
assert (h["db_nofile_soft"], h["db_nofile_hard"], h["db_nproc_soft"]) == (1024, 4096, 16384), h
nf = {r["file"]: r for r in D["os.sec.net_files"]}
assert nf["listener.ora"]["present"] == "true" and nf["tnsnames.ora"]["present"] == "false"
assert nf["sqlnet.ora"]["dir"] == "/u01/app/oracle/product/19.0.0/dbhome_1/network/admin"
assert nf["sqlnet.ora"]["source"] == "oracle_home"
P = {(r["file"], r["listener"], r["param"]): r["value"] for r in D["os.sec.net_params"]}
assert P[("listener.ora", "LISTENER", "LOGGING")] == "OFF", P
assert P[("listener.ora", "LISTENER", "SID_DESC.EXTPROC_DLLS")] == "ANY", P
assert P[("listener.ora", "LISTENER", "LOCAL_REGISTRATION_ADDRESS")].startswith("(ADDRESS"), P
assert P[("listener.ora", "STARTUP_SECRET_LSNR", "?")] is None, P              # неизвестный ключ — без значения
assert P[("sqlnet.ora", None, "SQLNET.ENCRYPTION_SERVER")] == "requested"
assert P[("sqlnet.ora", None, "TCP.INVITED_NODES")] == "(10.0.0.5, app01.example.com, 192.168.1.0/24)"
assert ("sqlnet.ora", None, "?") in P and "secret_value" not in json.dumps(D["os.sec.net_params"])
progs = sorted(str(r["value"]) for r in D["os.sec.net_params"] if r["param"] == "SID_DESC")
assert progs == ["None", "extproc"], progs
A = [(r["listener"], r["protocol"], r["host"], r["port"], r["host_scope"]) for r in D["os.sec.listener_addresses"]]
assert A == [("LISTENER", "IPC", None, None, None), ("LISTENER", "TCP", "db01.example.com", 1521, "NAME"),
             ("LISTENER", "TCP", "0.0.0.0", 1522, "ANY")], A
ports = {(r["proto"], r["address"], r["port"], r["scope"], r["owner"]) for r in D["os.sec.ports"]}
assert ports == {("tcp", "0.0.0.0", 1521, "ANY", "oracle"), ("tcp", "127.0.0.1", 22, "LOOPBACK", "root"),
                 ("tcp", "10.0.0.1", 5500, "PRIVATE", "oracle"), ("tcp6", "::", 8080, "ANY", "oracle"),
                 ("tcp6", "::1", 25, "LOOPBACK", "root"),
                 ("tcp6", "::ffff:127.0.0.1", 2100, "LOOPBACK", "oracle")}, ports
fs = {(r["role"], r["dir"]): r for r in D["os.rel.fs_usage"]}
assert fs[("datafile", "/u01/oradata/ORCL")]["present"] == "true" and fs[("datafile", "/u01/oradata/ORCL")]["size"] > 0
assert fs[("archive", "/u01/arch")]["present"] == "false" and fs[("fra", "/u01/fra")]["present"] == "false"
assert ("trace", "/u01/app/oracle/product/19.0.0/dbhome_1/rdbms/log") in fs          # ? -> ORACLE_HOME
assert not any(r == "archive" and d != "/u01/arch" for r, d in fs), fs                # SERVICE= и FRA пропущены
du = {(r["role"], r["dir"]): r for r in D["os.rel.dir_usage"]}
assert du[("audit", "/u01/app/oracle/admin/ORCL/adump")]["files"] == 3
assert du[("dump", "/u01/app/oracle/admin/ORCL/dpdump")]["files"] == 1
assert du[("trace", "/u01/app/oracle/diag/rdbms/orcl/orcl/trace")]["files"] == 1
assert du[("listener_log", "/u01/app/oracle/diag/tnslsnr/db01/listener/trace")]["files"] == 1
cron = {(r["source"], r["script"] or "", r["tools"] or "", r["script_tools"] or "", r["db_files"], r["password"])
        for r in D["os.rel.cron_jobs"]}
assert cron == {("cron.d", "/home/oracle/scripts/rman_full.sh", "", "rman", "false", "true"),
                ("cron.d", "", "tar", "", "true", "false"),
                ("spool", "/home/oracle/scripts/exp_full.sh", "", "expdp", "false", "false"),
                ("systemd", "/home/oracle/scripts/copy_files.sh", "", "tar", "true", "false"),   # ExecStart из дополнения
                ("systemd-user", "", "rman", "", "false", "false")}, cron      # выключенный и logrotate — нет
assert {r["run_as"] for r in D["os.rel.cron_jobs"]} == {"oracle"}
assert {r["schedule"] for r in D["os.rel.cron_jobs"]} == {"15 2 * * *", "0 3 * * 0", "30 1 * * *", "*-*-* 02:30:00",
                                                          "OnBootSec=15min; OnUnitActiveSec=4h"}
assert {r["backup_mode"] for r in D["os.rel.cron_jobs"]} == {"false"}               # BEGIN BACKUP в комментарии — не в счёт
ag = {(r["product"], r["running"], r["oracle_module"], r["version"]) for r in D["os.rel.backup_agents"]}
assert ag == {("netbackup", "true", "true", "10.1.1"), ("tsm", "false", "false", None),
              ("sbt_libobk", None, "true", None)}, ag
PY
    if ls "$RUN9"/log/paths.tsv >/dev/null 2>&1; then fail "os: paths.tsv removed after the run"
    else ok "os: paths.tsv removed after the run"; fi
else
    printf 'skip  os: checks on fixtures need Linux (GNU find, stat)\n'
fi

# --- 5. PostgreSQL: сборка, анализатор, collect.sh с поддельным psql ---------------------------------------
if python3 "$ROOT/collector/build/build.py" --dbms postgres --out "$T/pgdist" > "$T/pgbuild.log" 2>&1; then
    ok "pg: build"; else fail "pg: build"; cat "$T/pgbuild.log"; fi
PGREL=$(ls -d "$T"/pgdist/dbtun-collector-postgres-*/ | head -n 1)
PGV=$(cat "$ROOT/collector/VERSION")
if cmp -s "$ROOT/agent/internal/registry/schemas/postgres-$PGV.json" "$PGREL/schemas.json"; then
    ok "pg: dbtun-prep registry holds the schemas of this release (postgres-$PGV.json)"
else fail "pg: agent/internal/registry/schemas/postgres-$PGV.json differs from the release schemas.json"; fi
[ -d "$PGREL/checks/os.inv.host" ] && [ -d "$PGREL/checks/os.rel.pg_backups" ] && [ ! -d "$PGREL/checks/os.sec.net_files" ] \
    && [ -d "$REL/checks/os.sec.net_files" ] && [ ! -d "$REL/checks/os.rel.pg_backups" ] \
    && ok "pg: OS pack — common checks in both releases, listener.ora only for Oracle, backups of PostgreSQL only for it" \
    || fail "pg: OS pack by dbms"

pg_lint_case() {  # name sql must_fail_with
    python3 - "$ROOT" "$2" "$3" <<'PY'
import sys
sys.path.insert(0, sys.argv[1] + "/collector/build")
import build
try:
    build.lint_pg_sql(sys.argv[2], "t", [], {"pg_class", "pg_settings"})
except build.BuildError as e:
    sys.exit(0 if sys.argv[3] in str(e) else 2)
sys.exit(1)
PY
    if [ $? -eq 0 ]; then ok "pg lint rejects: $1"; else fail "pg lint rejects: $1"; fi
}
pg_lint_case "vacuum"          "select 1 from pg_class where 1 = (vacuum)"           "forbidden word 'vacuum'"
pg_lint_case "select into"     "select relname into t from pg_class"                  "forbidden word 'into'"
pg_lint_case "set_config"      "select set_config('a', 'b', false)"                   "set_config"
pg_lint_case "query_to_xml"    "select query_to_xml('delete from t', true, true, '')" "query_to_xml"
pg_lint_case "psql variable"   "select :foo from pg_class"                            "psql variable"
pg_lint_case "meta-command"    "select 1 from pg_class \\gexec"                        "backslash"
pg_lint_case "E string"        "select E'a' from pg_class"                            "E'' strings"
pg_lint_case "not allowlisted" "select pg_read_file('/etc/passwd')"                   "not in allowlist"
pg_lint_case "semicolon"       "select 1 from pg_class; select 2"                     "';' is not allowed"
pg_lint_case "pgss w/o requires" "select calls from pg_stat_statements"               "requires: [ext:pg_stat_statements]"
pg_lint_case "secret"          "select rolpassword from pg_class"                     "secret column"
pg_lint_case "secret in an expression" "select md5(a.rolpassword) from pg_class a"    "rolpassword only in a predicate"
pg_lint_case "pg_authid w/o superuser" "select (a.rolpassword is null)::text from pg_authid a" "requires: [superuser]"
pg_lint_case "pg_ls_waldir w/o monitor" "select count(*) from pg_ls_waldir()"          "requires: [monitor]"
python3 - "$ROOT" <<'PY' && ok "pg lint accepts: rolpassword in a predicate (verdict) with requires: [superuser]" || fail "pg lint accepts verdict"
import sys
sys.path.insert(0, sys.argv[1] + "/collector/build")
import build
build.lint_pg_sql("select a.rolname, case when a.rolpassword is null then 'none' when a.rolpassword like 'md5%' "
                  "then 'md5' end as kind, (a.rolpassword in ('md5' || md5('x' || a.rolname)))::text as weak "
                  "from pg_authid a", "t", ["superuser"], {"pg_authid"})
PY
python3 - "$ROOT" <<'PY' && ok "pg lint accepts: casts, literals with ; and :, regex classes" || fail "pg lint accepts"
import sys
sys.path.insert(0, sys.argv[1] + "/collector/build")
import build
build.lint_pg_sql("select c.relname::text, 'a;b:c' as x, (c.relname ~ '[[:cntrl:]]')::text as y\n"
                  "from pg_class c where c.relkind in ('r', 'p') and c.reltuples > 0.5", "t", [], {"pg_class"})
PY

FAKEPG="$ROOT/collector/tests/fake_psql.sh"
chmod +x "$FAKEPG"
# выборка (--sample) по умолчанию — 10 минут: в тестах без неё, кроме своего теста (PGSAMPLE)
run_pg() { PSQL="$FAKEPG" FAKE_PG_LOG="$T/pgconn.log" /bin/bash "$PGREL/collect.sh" --sample "${PGSAMPLE:-0}" "$@"; }

: > "$T/pgconn.log"
run_pg --os no --out "$T/pg1" > "$T/pg1.log" 2>&1
rc=$?
PG1=$(ls -d "$T"/pg1/dbtun-run-*/ 2>/dev/null | head -n 1)
[ $rc -eq 0 ] && [ -n "$PG1" ] && ok "pg collect: full run exit 0" || { fail "pg collect: full run exit 0 (rc=$rc)"; cat "$T/pg1.log"; }
python3 - "$PG1" "$PGREL" "$T/pgconn.log" <<'PY' && ok "pg collect: manifest, data by schemas, checks of each database in every database" \
    || fail "pg collect: manifest and data"
import json, os, sys
run, rel, connlog = sys.argv[1:]
m = json.load(open(os.path.join(run, "manifest.json")))
sch = json.load(open(os.path.join(rel, "schemas.json")))["checks"]
t = m["target"]
assert m["collector"]["dbms"] == "postgres" and t["dbms"] == "postgres" and t["version_num"] == 160004, t
assert t["dbid"] == 7300000000000000001 and t["db_name"] == "postgres" and t["instance"] == "main", t
assert t["role"] == "PRIMARY" and t["edition"] == "COMMUNITY" and t["superuser"] is True and t["db_tz"] == "+00:00"
assert t["extensions"]["pg_stat_statements"] == {"version": "1.10", "works": True, "reset": "2026-11-15T00:00:00"}, t
assert t["databases"] == {"total": 4, "checked": 3} and t["window"]["source"] == "cumulative", t
st = {c["id"]: c for c in m["checks"]}
jobs = {i for i in sch if i.startswith("pg.job.")}                       # только по заданию: в обычном запуске их нет
assert jobs and set(st) == set(sch) - jobs, (set(sch) - jobs) ^ set(st)
SAMPLE = {"pg.perf.statements_delta", "pg.perf.tables_delta", "pg.perf.db_stats_delta", "pg.perf.activity_samples"}
assert all(c["status"] == "ok" for i, c in st.items() if not i.startswith("os.") and i not in SAMPLE), \
    {i: c["status"] for i, c in st.items()}
assert all(st[i]["status"] == "skipped" and st[i]["reason"] == "no_sample" for i in SAMPLE), {i: st[i] for i in SAMPLE}
assert t["window"]["source"] == "cumulative"
assert all(c["status"] == "skipped" and c["reason"] == "os_off" for i, c in st.items() if i.startswith("os."))
assert t["os"]["checks"] is False and t["os"]["reason"] == "os_off", t["os"]
assert "os.sec.net_files" not in sch and "os.rel.pg_backups" in sch          # listener.ora — только Oracle
assert st["pg.perf.statements"]["variant"] == "pgss-1.10" and st["pg.inv.tables"]["variant"] == "16+"
for c in [c for c in m["checks"] if c["status"] == "ok"]:
    names = [col["name"] for col in sch[c["id"]]["columns"]]
    rows = [json.loads(l) for l in open(os.path.join(run, c["file"]))]
    for r in rows:
        assert list(r) == names, c["id"]
    if sch[c["id"]]["scope"] == "database":
        assert names[0] == "datname" and c["databases"] == 3 and c["failed_dbs"] == 0, c
        assert sorted({r["datname"] for r in rows}) == ["app", "it's db", "postgres"], c["id"]
    else:
        assert "databases" not in c, c
conns = open(connlog).read().split("\n")
assert "it's db" in conns, conns                      # dbname='it\'s db' в строке подключения
PY

FAKE_PGSS= run_pg --out "$T/pg2" > "$T/pg2.log" 2>&1
FAKE_PGSS_BROKEN=1 run_pg --out "$T/pg3" > "$T/pg3.log" 2>&1
python3 - "$(ls -d "$T"/pg2/dbtun-run-*/ | head -n 1)" "$(ls -d "$T"/pg3/dbtun-run-*/ | head -n 1)" <<'PY' \
    && ok "pg collect: no pg_stat_statements or library not loaded -> statements skipped no_extension" \
    || fail "pg collect: pg_stat_statements absent / not loaded"
import json, sys
none, broken = (json.load(open(d + "/manifest.json")) for d in sys.argv[1:])
for m in (none, broken):
    st = {c["id"]: c for c in m["checks"]}
    assert st["pg.perf.statements"]["reason"] == "no_extension" and st["pg.perf.statement_text"]["reason"] == "no_extension"
    assert st["pg.inv.tables"]["status"] == "ok"
assert none["target"]["extensions"] == {}
assert broken["target"]["extensions"]["pg_stat_statements"]["works"] is False
PY
grep -q 'shared_preload_libraries' "$T/pg3.log" && ok "pg collect: warns that the library is not loaded" || fail "pg collect: warning about shared_preload_libraries"

FAKE_PG_VERSION_NUM=90624 FAKE_PGSS=1.4 run_pg --out "$T/pg4" > "$T/pg4.log" 2>&1
FAKE_PG_VERSION_NUM=180001 FAKE_PGSS=1.12 run_pg --packs perf --out "$T/pg5" > "$T/pg5.log" 2>&1
FAKE_PG_VERSION_NUM=140010 FAKE_PGSS=1.8 run_pg --packs perf --out "$T/pg5b" > "$T/pg5b.log" 2>&1
FAKE_PG_VERSION_NUM=190000 FAKE_PGSS=1.13 run_pg --out "$T/pg5c" > "$T/pg5c.log" 2>&1
python3 - "$(ls -d "$T"/pg4/dbtun-run-*/ | head -n 1)" "$(ls -d "$T"/pg5/dbtun-run-*/ | head -n 1)" \
    "$(ls -d "$T"/pg5b/dbtun-run-*/ | head -n 1)" "$(ls -d "$T"/pg5c/dbtun-run-*/ | head -n 1)" <<'PY' \
    && ok "pg collect: variants by server version (9.6, 18, 19) and by pg_stat_statements version (old extension on 14)" \
    || fail "pg collect: variants by version"
import json, sys
v96, v18, v14, v19 = ({c["id"]: c for c in json.load(open(d + "/manifest.json"))["checks"]} for d in sys.argv[1:])
# 19 (pg_stat_statements 1.13): варианты открыты сверху — те же, что у 16–18; проверено и на стенде pg19
assert v19["pg.perf.statements"]["variant"] == "pgss-1.11" and v19["pg.perf.bgwriter"]["variant"] == "17+"
assert v19["pg.inv.tables"]["variant"] == "16+" and v19["pg.inv.indexes"]["variant"] == "16+", v19["pg.inv.indexes"]
assert v19["pg.perf.activity"]["variant"] == "14+" and v19["pg.perf.wal"]["status"] == "ok"
assert not [c for c in v19.values() if c["status"] == "failed"], [c for c in v19.values() if c["status"] == "failed"]
assert v96["pg.perf.wal"]["reason"] == "version" and v96["pg.perf.statements"]["variant"] == "pgss-1.4"
assert v96["pg.inv.tables"]["variant"] == "9.6" and v96["pg.perf.activity"]["variant"] == "9.6"
assert v18["pg.perf.statements"]["variant"] == "pgss-1.11" and v18["pg.perf.bgwriter"]["variant"] == "17+"
assert not any(i.startswith("pg.inv.") for i in v18)
assert v14["pg.perf.statements"]["variant"] == "pgss-1.8" and v14["pg.perf.wal"]["status"] == "ok"   # после pg_upgrade
PY

FAKE_PG_VERSION_NUM=90510 run_pg --out "$T/pg6" > "$T/pg6.log" 2>&1
rc=$?
[ $rc -eq 2 ] && grep -q '9.6 or newer' "$T/pg6.log" && [ -z "$(ls -A "$T/pg6" 2>/dev/null)" ] \
    && ok "pg collect: 9.5 -> exit 2, no run directory" || { fail "pg collect: 9.5 refused (rc=$rc)"; cat "$T/pg6.log"; }

FAKE_FAIL_DB=app run_pg --checks pg.inv.tables,pg.inv.instance --out "$T/pg7" > "$T/pg7.log" 2>&1
rc=$?
PG7=$(ls -d "$T"/pg7/dbtun-run-*/ | head -n 1)
python3 - "$PG7" <<'PY' && [ $rc -eq 1 ] && grep -q '== database app' "$PG7/log/pg.inv.tables.err" \
    && ok "pg collect: error in one database -> rows of the others kept, failed_dbs, exit 1" \
    || fail "pg collect: error in one database (rc=$rc)"
import json, sys
m = json.load(open(sys.argv[1] + "/manifest.json"))
c = {c["id"]: c for c in m["checks"]}["pg.inv.tables"]
assert c["status"] == "ok" and c["databases"] == 3 and c["failed_dbs"] == 1 and c["code"] == "42P01", c
rows = [json.loads(l) for l in open(sys.argv[1] + "/" + c["file"])]
assert sorted({r["datname"] for r in rows}) == ["it's db", "postgres"], rows
PY

FAKE_FAIL=pg.inv.settings run_pg --databases app,nosuch --out "$T/pg8" > "$T/pg8.log" 2>&1
python3 - "$(ls -d "$T"/pg8/dbtun-run-*/ | head -n 1)" <<'PY' && grep -q 'nosuch is not available' "$T/pg8.log" \
    && ok "pg collect: --databases filters; failing check -> error with SQLSTATE" || fail "pg collect: --databases / error"

import json, sys
m = json.load(open(sys.argv[1] + "/manifest.json"))
st = {c["id"]: c for c in m["checks"]}
assert m["target"]["databases"]["checked"] == 1
assert st["pg.inv.extensions"]["databases"] == 1
assert st["pg.inv.settings"]["status"] == "error" and st["pg.inv.settings"]["code"] == "42P01", st["pg.inv.settings"]
PY

# --- PostgreSQL: задание (--job) — queryid и колонки «схема.таблица.колонка» в psql через -v; псевдонимы — отказ ------
mkpgjob() {  # файл колонки [лишнее]
    printf '{"format": "dbtun-job/1", "job_id": "j-00000000000000a1", "collector_min": "0.1.0", "kind": "targeted",
 "baseline_run": null, "snapshot": "fedcba9876543210", "created_at": "2026-12-02T10:00:00Z",%s
 "checks": [{"id": "pg.job.statements", "params": {"queryids": ["-2621159400721472257", "42"]}},
            {"id": "pg.job.column_stats", "params": {"columns": [%s]}}]}\n' "${3:-}" "$2" > "$1"
}
mkpgjob "$T/pgj1.json" '"shop.customers.name", "shop.orders.cust_id"' ' "db": {"dbid": "7300000000000000001", "container": ""},'
: > "$T/pgvars.log"
FAKE_PG_VARS="$T/pgvars.log" run_pg --job "$T/pgj1.json" --out "$T/pgj" > "$T/pgj.log" 2>&1
rc=$?
PGJ=$(ls -d "$T"/pgj/dbtun-run-*/ 2>/dev/null | head -n 1)
python3 - "$PGJ" "$T/pgvars.log" <<'PY' && [ $rc -eq 0 ] && ok "pg job: only its checks, kind targeted, job in the manifest, values in psql variables" \
    || { fail "pg job (rc=$rc)"; cat "$T/pgj.log"; }
import json, sys
m = json.load(open(sys.argv[1] + "/manifest.json"))
assert m["kind"] == "targeted" and m["job"] == {"id": "j-00000000000000a1", "snapshot": "fedcba9876543210"}, m
st = {c["id"]: c for c in m["checks"]}
assert sorted(st) == ["pg.job.column_stats", "pg.job.statements"], sorted(st)
assert st["pg.job.column_stats"]["databases"] == 3, st["pg.job.column_stats"]
v = open(sys.argv[2]).read().splitlines()
assert any(l.endswith(" dbtun_queryids=-2621159400721472257,42") for l in v), v
cs = [l for l in v if "dbtun_columns=shop.customers.name,shop.orders.cust_id" in l]
assert len(cs) == 3, v                                                       # колонки — в каждой базе кластера
PY
mkpgjob "$T/pgj2.json" '"S_MK1SXEEH64.T_M8T5RN090D.X_61RF6QG19J"'
PSQL="$FAKEPG" /bin/bash "$PGREL/collect.sh" --job "$T/pgj2.json" --out "$T/pgj2" > "$T/pgj2.log" 2>&1
rc=$?
[ $rc -eq 2 ] && grep -q "names pseudonyms .*dbtun-prep job" "$T/pgj2.log" && ok "pg job: pseudonyms — refused, reveal with dbtun-prep job" \
    || { fail "pg job: pseudonyms (rc=$rc)"; cat "$T/pgj2.log"; }
mkpgjob "$T/pgj3.json" '"shop.customers.name"' ' "db": {"dbid": "999", "container": ""},'
run_pg --job "$T/pgj3.json" --out "$T/pgj3" > "$T/pgj3.log" 2>&1
rc=$?
[ $rc -eq 4 ] && ! ls -d "$T"/pgj3/dbtun-run-* >/dev/null 2>&1 && ok "pg job: another cluster — exit 4, nothing collected" \
    || { fail "pg job: another cluster (rc=$rc)"; cat "$T/pgj3.log"; }
mkpgjob "$T/pgj4.json" '"shop.customers.name; drop"'
run_pg --job "$T/pgj4.json" --out "$T/pgj4" > "$T/pgj4.log" 2>&1
[ $? -eq 2 ] && grep -q "does not match" "$T/pgj4.log" && ok "pg job: value not by the pattern — refused" || fail "pg job: pattern"

run_pg --connect 'host=db01 user=dbtun password=secret' --out "$T/pg9" > "$T/pg9.log" 2>&1
rc1=$?
run_pg --connect 'postgresql://dbtun@db01/postgres' --out "$T/pg9" >> "$T/pg9.log" 2>&1
rc2=$?
run_pg --connect 'host=db01 port=5433 user=dbtun' --checks pg.inv.instance --out "$T/pg10" > "$T/pg10.log" 2>&1
rc3=$?
[ $rc1 -eq 2 ] && [ $rc2 -eq 2 ] && [ $rc3 -eq 0 ] && grep -q 'password in --connect' "$T/pg9.log" \
    && grep -q '"host": "db01"' "$(ls -d "$T"/pg10/dbtun-run-*/ | head -n 1)/manifest.json" \
    && ok "pg collect: --connect: password and URI refused, host= goes to the manifest" \
    || { fail "pg collect: --connect (rc=$rc1 $rc2 $rc3)"; cat "$T/pg9.log" "$T/pg10.log"; }

run_pg --list > "$T/pg11.log" 2>&1
grep -q '^RUN   pg.inv.tables .*16+ (3 databases)' "$T/pg11.log" && [ -z "$(ls -A "$T" | grep '^.dbtun-list')" ] \
    && ok "pg collect: --list" || { fail "pg collect: --list"; cat "$T/pg11.log"; }

rm -f "$T"/pgconn.log.tick.*
PGSAMPLE=3s DBTUN_ASH_INTERVAL=1 run_pg --os no --packs perf --out "$T/pg14" > "$T/pg14.log" 2>&1
rc=$?
PGSAMPLE=1s DBTUN_ASH_INTERVAL=1 FAKE_PGSS= run_pg --os no --packs perf --out "$T/pg15" > "$T/pg15.log" 2>&1
python3 - "$(ls -d "$T"/pg14/dbtun-run-*/ | head -n 1)" "$(ls -d "$T"/pg15/dbtun-run-*/ | head -n 1)" <<'PY' && [ $rc -eq 0 ] \
    && ok "pg collect: sample — deltas of pg_stat_statements, databases, tables of every database, sessions; window sample" \
    || { fail "pg collect: sample (rc=$rc)"; cat "$T/pg14.log"; }
import json, os, sys
run, nopgss = sys.argv[1:]
m = json.load(open(os.path.join(run, "manifest.json")))
w = m["target"]["window"]
assert w["source"] == "sample" and w["sample_s"] >= 3 and w["ash_interval_s"] == 1 and w["stats_reset"], w
st = {c["id"]: c for c in m["checks"]}
D = {i: [json.loads(l) for l in open(os.path.join(run, c["file"]))] for i, c in st.items() if c.get("file")}
S = {r["queryid"]: r for r in D["pg.perf.statements_delta"]}
assert set(S) == {"111", "333"}, S                                    # 333 — новый за окно: значения конца
q = S["111"]
assert (q["calls"], q["total_exec_ms"], q["mean_exec_ms"], q["rows"], q["interval_s"]) == (100, 50.0, 0.5, 7, 60), q
assert S["333"]["calls"] == 4 and S["333"]["total_exec_ms"] == 8.0
[db] = D["pg.perf.db_stats_delta"]
assert (db["datname"], db["xact_commit"], db["blks_read"], db["blks_hit"], db["sessions"]) == ("app", 1000, 10, 900, 1), db
T = D["pg.perf.tables_delta"]
assert sorted(r["datname"] for r in T) == ["app", "it's db", "postgres"] and {r["table_name"] for r in T} == {"orders"}, T
assert all((r["seq_scan"], r["seq_tup_read"], r["n_live_tup"], r["n_dead_tup"]) == (5, 500000, 100000, 3) for r in T), T
A = D["pg.perf.activity_samples"]
assert len(A) >= 3 and {r["wait_event_type"] for r in A} == {"Lock"} and A[0]["blocker_pid"] == 4343, A
assert A[-1]["sample_no"] == len(A)
n = {c["id"]: c for c in json.load(open(os.path.join(nopgss, "manifest.json")))["checks"]}
assert n["pg.perf.statements_delta"]["reason"] == "no_extension" and n["pg.perf.db_stats_delta"]["status"] == "ok", n
PY
run_pg --list --sample 2 > "$T/pg16.log" 2>&1
grep -q 'sample: 120s would run' "$T/pg16.log" && grep -q '^RUN   pg.perf.statements_delta *sample' "$T/pg16.log" \
    && ok "pg collect: --list plans the sample" || { fail "pg collect: --list sample"; cat "$T/pg16.log"; }

FAKE_CLOUD=rds FAKE_PGPRO=true run_pg --checks pg.inv.instance,os.inv.host --out "$T/pg17" > "$T/pg17.log" 2>&1
rc=$?
run_pg --cloud no --checks pg.inv.instance --out "$T/pg18" > "$T/pg18.log" 2>&1
run_pg --cloud yandex --checks pg.inv.instance --out "$T/pg19" > "$T/pg19.log" 2>&1
python3 - "$(ls -d "$T"/pg17/dbtun-run-*/ | head -n 1)" "$(ls -d "$T"/pg18/dbtun-run-*/ | head -n 1)" \
    "$(ls -d "$T"/pg19/dbtun-run-*/ | head -n 1)" <<'PY' && [ $rc -eq 0 ] \
    && ! run_pg --cloud heroku --list > "$T/pg20.log" 2>&1 && grep -q -- '--cloud must be' "$T/pg20.log" \
    && ok "pg collect: cloud by provider roles (OS off), --cloud no|NAME, Postgres Pro edition" \
    || { fail "pg collect: cloud and Postgres Pro"; cat "$T/pg17.log"; }
import json, os, sys
t = [json.load(open(os.path.join(d, "manifest.json")))["target"] for d in sys.argv[1:]]
assert (t[0]["cloud"], t[0]["edition"], t[0]["variant"]) == ("rds", "PGPRO", "enterprise"), t[0]
assert t[0]["os"]["checks"] is False and t[0]["os"]["reason"] == "cloud", t[0]["os"]
assert t[1]["cloud"] is None and t[1]["variant"] is None and t[1]["edition"] == "COMMUNITY", t[1]
assert t[2]["cloud"] == "yandex", t[2]
PY

run_pg --connect 'host=db01 user=dbtun' --checks pg.inv.instance,os.inv.host --out "$T/pg12" > "$T/pg12.log" 2>&1
python3 - "$(ls -d "$T"/pg12/dbtun-run-*/ | head -n 1)" <<'PY' && ok "pg collect: another host -> OS checks skipped (not_db_host or no_os_access)" \
    || fail "pg collect: OS checks on another host"
import json, sys
m = json.load(open(sys.argv[1] + "/manifest.json"))
st = {c["id"]: c for c in m["checks"]}
assert st["os.inv.host"]["status"] == "skipped" and st["os.inv.host"]["reason"] in ("not_db_host", "no_os_access"), st
assert m["target"]["os"]["checks"] is False
PY

# --- 6. PostgreSQL: проверки ОС по дереву с образцами и поддельным инструментам бэкапа (только Linux) -------------
if [ "$(uname -s)" = Linux ]; then
    FIXPG="$ROOT/collector/tests/os_root_pg"
    chmod +x "$ROOT"/collector/tests/fake_pg_tools/*
    TZ=UTC HOME=/var/lib/postgresql DBTUN_OS_ROOT="$FIXPG" PATH="$ROOT/collector/tests/fake_pg_tools:$PATH" \
        FAKE_PG_PATHS="pgdata|/var/lib/postgresql/16/main pgwal|/var/lib/postgresql/16/main/pg_wal pglog|/var/log/postgresql archive|/arch" \
        run_pg --os yes --packs os --out "$T/pg13" > "$T/pg13.log" 2>&1
    rc=$?
    PG13=$(ls -d "$T"/pg13/dbtun-run-*/ | head -n 1)
    [ $rc -eq 0 ] && ok "pg os: run exit 0" || { fail "pg os: run exit 0 (rc=$rc)"; cat "$T/pg13.log"; }
    python3 - "$PG13" "$PGREL" <<'PY' && ok "pg os: host, fs, dirs, cron, backups of pgBackRest, WAL-G, pg_probackup; secrets stay" \
        || fail "pg os: rows match fixtures"
import datetime as dt, json, os, sys
run, rel = sys.argv[1:]
m = json.load(open(os.path.join(run, "manifest.json")))
sch = json.load(open(os.path.join(rel, "schemas.json")))["checks"]
st = {c["id"]: c for c in m["checks"]}
assert m["target"]["os"] == {"name": "linux", "checks": True, "reason": None}, m["target"]["os"]
assert set(st) == {"os.inv.host", "os.sec.ports", "os.rel.fs_usage", "os.rel.dir_usage", "os.rel.cron_jobs",
                   "os.rel.backup_agents", "os.rel.pg_backups"}, set(st)
assert all(c["status"] in ("ok", "empty") for c in st.values()), st
D, raw = {}, ""
for c in m["checks"]:
    if c.get("file"):
        text = open(os.path.join(run, c["file"])).read()
        raw += text
        D[c["id"]] = [json.loads(l) for l in text.splitlines()]
        for r in D[c["id"]]:
            assert list(r) == [col["name"] for col in sch[c["id"]]["columns"]], c["id"]
for secret in ("SECRETKEY123", "SECRETPASS456", "SHOULDNOTLEAK", "s3cr3t"):
    assert secret not in raw, secret
[h] = D["os.inv.host"]
assert (h["os_name"], h["overcommit_memory"], h["db_oom_score_adj"], h["db_nofile_soft"]) == ("Ubuntu 24.04.1 LTS", 0, 0, 1024), h
fs = {(r["role"], r["dir"]) for r in D["os.rel.fs_usage"]}
assert fs == {("pgdata", "/var/lib/postgresql/16/main"), ("pgwal", "/var/lib/postgresql/16/main/pg_wal"),
              ("pglog", "/var/log/postgresql"), ("archive", "/arch"), ("backup", "/var/lib/pgbackrest"),
              ("backup", "/backup/probackup"), ("backup", "/backup/walg")}, fs          # repo2 — S3, не каталог
du = {r["role"]: r["files"] for r in D["os.rel.dir_usage"]}
assert du == {"pglog": 3, "archive": 3}, du                                          # .txt в архиве — не сегмент
cron = {(r["tools"], r["password"], r["script"]) for r in D["os.rel.cron_jobs"]}
assert cron == {("pg_dump", "true", None), ("pg_probackup", "false", None)}, cron    # > файл и бинарник — не скрипт
B = D["os.rel.pg_backups"]
cfg = {(r["tool"], r["stanza"], r["repo"]): r for r in B if r["kind"] == "config"}
assert set(cfg) == {("pgbackrest", "main", 1), ("pgbackrest", "main", 2), ("walg", None, None),
                    ("pg_probackup", "node1", None)}, set(cfg)
r1, r2 = cfg[("pgbackrest", "main", 1)], cfg[("pgbackrest", "main", 2)]
assert (r1["repo_type"], r1["repo_dir"], r1["retention_full"], r1["cipher"], r1["code"]) == ("posix", "/var/lib/pgbackrest", 2, "false", 0), r1
assert (r2["repo_type"], r2["repo_dir"], r2["cipher"], r1["version"]) == ("s3", None, "true", "2.54.0"), r2
assert (cfg[("walg", None, None)]["repo_type"], cfg[("walg", None, None)]["repo_dir"]) == ("file", "/backup/walg")
assert cfg[("pg_probackup", "node1", None)]["repo_dir"] == "/backup/probackup"
bk = sorted((r["tool"], r["repo"], r["backup_type"], r["status"], r["finished"]) for r in B if r["kind"] == "backup")
utc = lambda s: dt.datetime.fromtimestamp(s, dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%S")
assert bk == sorted([("pgbackrest", 1, "full", "ok", utc(1795309500)), ("pgbackrest", 1, "diff", "error", utc(1795395660)),
                     ("pgbackrest", 2, "full", "ok", utc(1795482600)),
                     ("walg", None, "full", "ok", "2026-11-23T03:00:05"), ("walg", None, "delta", "ok", "2026-11-24T03:00:02"),
                     ("pg_probackup", None, "delta", "error", "2026-11-23T23:01:00"),
                     ("pg_probackup", None, "full", "ok", "2026-11-22T22:40:00")]), bk   # +03, +03:30 -> UTC
assert all(isinstance(r["age_s"], int) for r in B if r["kind"] == "backup")
PY
else
    printf 'skip  pg os: checks on fixtures need Linux (GNU find, stat)\n'
fi

# --- База в контейнере: --docker NAME (поддельный docker — «контейнер» здесь же) ------------------------------
FAKEDOCKER="$ROOT/collector/tests/fake_docker.sh"
chmod +x "$FAKEDOCKER"
run_dk() { DBTUN_DOCKER="$FAKEDOCKER" FAKE_DOCKER_LOG="$T/docker.log" PSQL="$FAKEPG" SQLPLUS="$FAKE" FAKE_PG_LOG="$T/pgconn2.log" "$@"; }
: > "$T/docker.log"; : > "$T/pgconn2.log"
run_dk env FAKE_PG_USER="net'box" /bin/bash "$PGREL/collect.sh" --docker pgdb --sample 0 --os no --out "$T/dk1" > "$T/dk1.log" 2>&1
rc=$?
DK1=$(ls -d "$T"/dk1/dbtun-run-*/ 2>/dev/null | head -n 1)
[ $rc -eq 0 ] && [ -n "$DK1" ] && ok "container: pg --docker exit 0, run directory back on the host" \
    || { fail "container: pg --docker (rc=$rc)"; cat "$T/dk1.log"; }
python3 - "$DK1" "$T/docker.log" "$T/pgconn2.log" "$T/dk1.log" <<'PY' && ok "container: user, connect from POSTGRES_USER, runtime docker, temporary removed" \
    || fail "container: pg --docker details"
import json, os, re, sys
run, dlog, clog, out = sys.argv[1:]
m = json.load(open(os.path.join(run, "manifest.json")))
assert m["target"]["runtime"] == "docker", m["target"].get("runtime")
calls = open(dlog).read().splitlines()
main = [c for c in calls if c.startswith("exec -e DBTUN_RUNTIME=docker ")]
tmp = re.search(r"-w (/tmp/dbtun-collect\.\w+)", main[0]).group(1)                 # не шаблон mktemp
assert len(main) == 1 and " -u postgres -w " + tmp + " pgdb bash " + tmp + "/collector/collect.sh --out " + tmp + "/runs" in main[0], main
assert "--connect user='net\\'box' dbname=postgres --sample 0 --os no" in main[0], main[0]
assert any(c == "exec -u 0 pgdb rm -rf " + tmp for c in calls), calls[-3:]          # уборка в контейнере
assert not os.path.exists(tmp), tmp
assert "postgres" in open(clog).read()
assert "run directory on this host: " in open(out).read() and "next: dbtun-prep pack " in open(out).read()
PY
run_dk env FAKE_DOCKER_NOBASH=1 /bin/bash "$PGREL/collect.sh" --docker pgdb --out "$T/dk2" > "$T/dk2.log" 2>&1
rc=$?
[ $rc -eq 2 ] && grep -q "no bash in container pgdb" "$T/dk2.log" && [ ! -d "$T/dk2" ] && ok "container: no bash — refused, nothing copied" \
    || { fail "container: no bash (rc=$rc)"; cat "$T/dk2.log"; }
run_dk env FAKE_DOCKER_STATE=false /bin/bash "$PGREL/collect.sh" --docker pgdb > "$T/dk3.log" 2>&1
rc=$?
[ $rc -eq 2 ] && grep -q "container pgdb is not running" "$T/dk3.log" && ok "container: not running — refused" || { fail "container: not running (rc=$rc)"; cat "$T/dk3.log"; }
: > "$T/docker.log"
run_dk /bin/bash "$REL/collect.sh" --docker oradb --exec-user dbadmin --diag-pack yes --out "$T/dk4" > "$T/dk4.log" 2>&1
rc=$?
DK4=$(ls -d "$T"/dk4/dbtun-run-*/ 2>/dev/null | head -n 1)
if [ $rc -eq 0 ] && [ -n "$DK4" ] && grep -q '"runtime": "docker"' "$DK4/manifest.json" && \
   grep -q -- "-u dbadmin -w /tmp/dbtun-collect\..* oradb bash .*--diag-pack yes" "$T/docker.log" && \
   ! grep -q -- "--connect" "$T/docker.log"; then
    ok "container: oracle --docker, --exec-user, no --connect added"
else
    fail "container: oracle --docker (rc=$rc)"; cat "$T/dk4.log"; tail -3 "$T/docker.log"
fi
: > "$T/docker.log"
run_dk /bin/bash "$REL/collect.sh" --docker oradb --job "$T/job1.json" --out "$T/dk6" > "$T/dk6.log" 2>&1
rc=$?
DK6=$(ls -d "$T"/dk6/dbtun-run-*/ 2>/dev/null | head -n 1)
if [ $rc -eq 0 ] && [ -n "$DK6" ] && grep -q '"kind": "targeted"' "$DK6/manifest.json" && \
   grep -q "^cp $T/job1.json oradb:/tmp/dbtun-collect\..*/job.json" "$T/docker.log" && \
   grep -q -- "--job /tmp/dbtun-collect\..*/job.json" "$T/docker.log"; then
    ok "container: --job — the job file is copied into the container"
else
    fail "container: --job (rc=$rc)"; cat "$T/dk6.log"; tail -5 "$T/docker.log"
fi
DBTUN_RUNTIME=podman PSQL="$FAKEPG" /bin/bash "$PGREL/collect.sh" --sample 0 --os no --out "$T/dk5" > /dev/null 2>&1
HOST_RT=$(. "$ROOT/collector/common/lib/container.sh"; detect_runtime)   # тесты сами в контейнере (ci/check.sh linux)
if [ -n "$HOST_RT" ]; then OUTSIDE="\"runtime\": \"$HOST_RT\""; else OUTSIDE='"runtime": null'; fi
grep -q '"runtime": "podman"' "$T"/dk5/dbtun-run-*/manifest.json && grep -q "$OUTSIDE" "$PG1/manifest.json" \
    && ok "container: runtime detected inside (DBTUN_RUNTIME), null outside" || fail "container: runtime inside/outside"

# --- --send: сбор, упаковка и отправка одной командой (cron); dbtun-prep — поддельный, пишет свои аргументы -------
cat > "$T/fake_prep.sh" <<'SH'
#!/bin/sh
printf '%s\n' "$*" >> "$FAKE_PREP_LOG"
exit "${FAKE_PREP_RC:-0}"
SH
chmod +x "$T/fake_prep.sh"
: > "$T/prep.log"
DBTUN_PREP="$T/fake_prep.sh" FAKE_PREP_LOG="$T/prep.log" PSQL="$FAKEPG" \
    /bin/bash "$PGREL/collect.sh" --sample 0 --os no --out "$T/sd1" --send > "$T/sd1.log" 2>&1
rc=$?
SD1=$(ls -d "$T"/sd1/dbtun-run-* 2>/dev/null | head -n 1)
[ -z "$SD1" ] || SD1=$(cd "$SD1" && pwd)                                  # как у коллектора: TMPDIR с «/» в конце
if [ $rc -eq 0 ] && [ "$(cat "$T/prep.log")" = "pack $SD1 --out ${SD1%/*} --send --delete-raw" ] && grep -q "send: " "$T/sd1.log"; then
    ok "send: pg --send — dbtun-prep pack RUN --out PARENT --send --delete-raw, exit 0"
else
    fail "send: pg --send (rc=$rc)"; cat "$T/prep.log"; tail -3 "$T/sd1.log"
fi
: > "$T/prep.log"
DBTUN_PREP="$T/fake_prep.sh" FAKE_PREP_LOG="$T/prep.log" FAKE_PREP_RC=3 PSQL="$FAKEPG" \
    /bin/bash "$PGREL/collect.sh" --sample 0 --os no --out "$T/sd2" --send --keep-raw --allow-http > "$T/sd2.log" 2>&1
rc=$?
if [ $rc -eq 3 ] && grep -q -- "--send --allow-http$" "$T/prep.log" && ! grep -q -- "--delete-raw" "$T/prep.log" && \
   grep -q "service is unreachable" "$T/sd2.log"; then
    ok "send: --keep-raw, --allow-http; the service unreachable — exit 3"
else
    fail "send: --keep-raw/--allow-http/exit 3 (rc=$rc)"; cat "$T/prep.log"
fi
: > "$T/prep.log"; : > "$T/docker.log"
run_dk env DBTUN_PREP="$T/fake_prep.sh" FAKE_PREP_LOG="$T/prep.log" \
    /bin/bash "$PGREL/collect.sh" --docker pgdb --sample 0 --os no --out "$T/sd3" --send > "$T/sd3.log" 2>&1
rc=$?
SD3=$(ls -d "$T"/sd3/dbtun-run-* 2>/dev/null | head -n 1)
[ -z "$SD3" ] || SD3=$(cd "$SD3" && pwd)                                  # как у коллектора: TMPDIR с «/» в конце
if [ $rc -eq 0 ] && [ -n "$SD3" ] && [ "$(cat "$T/prep.log")" = "pack $SD3 --out ${SD3%/*} --send --delete-raw" ] && \
   ! grep -q -- "--send" "$T/docker.log" && ! grep -q "next: dbtun-prep pack" "$T/sd3.log"; then
    ok "send: --docker — pack on the host after the run directory is back, --send not passed into the container"
else
    fail "send: --docker (rc=$rc)"; cat "$T/prep.log"; grep -- "--send" "$T/docker.log"
fi
: > "$T/prep.log"
DBTUN_PREP="$T/fake_prep.sh" FAKE_PREP_LOG="$T/prep.log" PSQL="$FAKEPG" \
    /bin/bash "$PGREL/collect.sh" --list --send > /dev/null 2>&1
[ ! -s "$T/prep.log" ] && ok "send: --list sends nothing" || fail "send: --list called dbtun-prep"
: > "$T/prep.log"
DBTUN_PREP="$T/fake_prep.sh" FAKE_PREP_LOG="$T/prep.log" run_collect --packs inv --os no --out "$T/sd4" --send > "$T/sd4.log" 2>&1
rc=$?
SD4=$(ls -d "$T"/sd4/dbtun-run-* 2>/dev/null | head -n 1)
[ -z "$SD4" ] || SD4=$(cd "$SD4" && pwd)
[ $rc -eq 0 ] && [ "$(cat "$T/prep.log")" = "pack $SD4 --out ${SD4%/*} --send --delete-raw" ] && ok "send: oracle --send" \
    || { fail "send: oracle --send (rc=$rc)"; cat "$T/prep.log"; tail -3 "$T/sd4.log"; }

echo
[ $FAILS -eq 0 ] && echo "all tests passed" || echo "$FAILS test(s) failed"
exit $FAILS
