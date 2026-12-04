package prep

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/pipilink/dbtun/agent/internal/dict"
	"github.com/pipilink/dbtun/agent/internal/keys"
	"github.com/pipilink/dbtun/agent/internal/namemap"
	"github.com/pipilink/dbtun/agent/internal/pseud"
)

// Синтетический запуск: имена условные (SHOP, example.com), настоящих данных клиентов в тестах нет.
var fixture = map[string][]map[string]any{
	"ora.inv.instance": {{"instance_name": "shop1", "host_name": "db01.example.com", "version": "11.2.0.4.0",
		"dbid": 1234567890, "db_name": "SHOP", "database_role": "PRIMARY", "open_mode": "READ WRITE"}},
	"ora.inv.users": {
		{"username": "SYS", "user_id": 0, "account_status": "OPEN", "default_tablespace": "SYSTEM", "profile": "DEFAULT"},
		{"username": "SHOP_APP", "user_id": 90, "account_status": "OPEN", "default_tablespace": "SHOP_DATA",
			"profile": "APP_PROFILE"},
		{"username": "REPORTER", "user_id": 91, "account_status": "LOCKED", "default_tablespace": "USERS"},
	},
	"ora.inv.objects": {
		{"owner": "SHOP_APP", "object_name": "ORDERS", "object_type": "TABLE", "object_id": 100},
		{"owner": "SHOP_APP", "object_name": "ORD_CUST_IX", "object_type": "INDEX", "object_id": 101},
		{"owner": "SHOP_APP", "object_name": "ORDER_PKG", "object_type": "PACKAGE", "object_id": 102},
		{"owner": "SYSTEM", "object_name": "STATBKP1027", "object_type": "TABLE", "object_id": 103},
		{"owner": "SHOP_APP", "object_name": "TYPE", "object_type": "TABLE", "object_id": 104},
		{"owner": "SHOP_APP", "object_name": "ORDERS_V", "object_type": "VIEW", "object_id": 105},
	},
	"ora.inv.tab_columns": {
		{"owner": "SHOP_APP", "table_name": "ORDERS", "object_type": "TABLE", "column_name": "ORDER_NO", "column_id": 1,
			"data_type": "NUMBER", "nullable": "N", "num_distinct": 1000, "density": 0.001},
		{"owner": "SHOP_APP", "table_name": "ORDERS", "object_type": "TABLE", "column_name": "NOTE", "column_id": 2,
			"data_type": "VARCHAR2", "data_length": 200, "nullable": "Y", "histogram": "NONE"},
		{"owner": "SHOP_APP", "table_name": "ORDERS_V", "object_type": "VIEW", "column_name": "ORDER_NO", "column_id": 1,
			"data_type": "NUMBER", "nullable": "N"},
	},
	"ora.inv.ind_columns": {{"index_owner": "SHOP_APP", "index_name": "ORD_CUST_IX", "table_owner": "SHOP_APP",
		"table_name": "ORDERS", "column_name": "CUSTOMER_ID", "column_position": 1}},
	"ora.inv.parameters": {
		{"name": "db_name", "value": "shop"},
		{"name": "db_domain", "value": "example.com"},
		{"name": "service_names", "value": "shop.example.com, shoprpt"},
		{"name": "control_files", "value": "/u01/oradata/shop/control01.ctl, /u02/fra/shop/control02.ctl"},
		{"name": "local_listener", "value": "(ADDRESS=(PROTOCOL=TCP)(HOST=db01.example.com)(PORT=1521))"},
		{"name": "spfile", "value": "/u01/app/oracle/product/11.2.0/dbhome_1/dbs/spfileshop1.ora"},
		{"name": "audit_file_dest", "value": "/u01/app/oracle/admin/shop/adump"},
		{"name": "cursor_sharing", "value": "EXACT"},
		{"name": "sga_target", "value": "4294967296"},
		{"name": "nls_language", "value": "AMERICAN"},
	},
	"ora.perf.awr_sqltext": {
		{"sql_id": "abc123def4567", "command_type": 3, "piece": 2,
			"text": "e = 'secret note' AND o.order_no > 100 -- by reporter"},
		{"sql_id": "abc123def4567", "command_type": 3, "piece": 1,
			"text": "SELECT o.order_no FROM shop_app.orders o WHERE o.customer_id = :c AND o.not"},
	},
	"ora.perf.awr_sql_plan": {{"sql_id": "abc123def4567", "plan_hash_value": 42, "id": 1, "operation": "TABLE ACCESS",
		"options": "BY INDEX ROWID", "object_owner": "SHOP_APP", "object_name": "ORDERS", "object_type": "TABLE",
		"access_predicates": `"O"."CUSTOMER_ID"=:C`, "filter_predicates": `"O"."NOTE"='secret note'`}},
	"ora.perf.awr_ash": {{"sample_id": 1, "sample_time": "2026-11-09T10:00:00", "session_id": 10,
		"sql_id": "abc123def4567", "event": "db file sequential read", "wait_class": "User I/O",
		"module": "shopapp@web01.example.com (TNS V1-V3)", "program": "oracle@db01.example.com (LGWR)",
		"machine": "web01.example.com"}},
	"ora.inv.segments": {{"owner": "SYS", "segment_name": "WRH$_SQLSTAT", "segment_type": "TABLE PARTITION",
		"partition_name": "WRH$_SQLSTA_1234567890_100", "tablespace_name": "SYSAUX", "bytes": 65536},
		{"owner": "SYS", "segment_name": "WRH$_LATCH_PK", "segment_type": "INDEX PARTITION",
			"partition_name": "WRH$_LATCH_1234567890_MXSN", "tablespace_name": "SYSAUX", "bytes": 65536}},
	"ora.perf.optstat_operations": {{"operation": "gather_table_stats", "target": "SHOP_APP.ORDERS",
		"start_time": "2026-11-09T10:00:00"}, {"operation": "gather_table_stats",
		"target": "SYS.WRH$_SQLSTAT.WRH$_SQLSTA_1234567890_100", "start_time": "2026-11-09T10:00:00"}},
}

// real — что не должно встретиться в архиве ни в каком регистре.
var real = []string{"shop_app", "reporter", "orders", "ord_cust_ix", "order_pkg", "statbkp1027", "customer_id",
	"order_no", "note", "example.com", "db01", "web01", "shop1", "1234567890", "secret", "shopapp", "shop_data",
	"app_profile", "shoprpt", "\"shop\"", "/shop/"}

func writeRun(t *testing.T, dir string, mutate func(id string, rows []map[string]any)) string {
	t.Helper()
	run := filepath.Join(dir, "dbtun-run-20261109T101010Z-abcd")
	if err := os.MkdirAll(filepath.Join(run, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	var checks []map[string]any
	for _, id := range []string{"ora.inv.instance", "ora.inv.users", "ora.inv.objects", "ora.inv.ind_columns",
		"ora.inv.tab_columns", "ora.inv.parameters", "ora.inv.segments", "ora.perf.awr_sqltext", "ora.perf.awr_sql_plan", "ora.perf.awr_ash",
		"ora.perf.optstat_operations"} {
		var rows []map[string]any // копия: mutate не должен менять общую фикстуру для других тестов
		for _, r := range fixture[id] {
			c := map[string]any{}
			for k, v := range r {
				c[k] = v
			}
			rows = append(rows, c)
		}
		if mutate != nil {
			mutate(id, rows)
		}
		var b bytes.Buffer
		for _, r := range rows {
			line, _ := json.Marshal(r)
			b.Write(line)
			b.WriteByte('\n')
		}
		f := "data/" + id + ".jsonl"
		if err := os.WriteFile(filepath.Join(run, f), b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(b.Bytes())
		checks = append(checks, map[string]any{"id": id, "schema": 1, "variant": "all", "status": "ok",
			"rows": len(rows), "truncated": false, "elapsed_s": 0, "file": f, "sha256": hex.EncodeToString(sum[:])})
	}
	checks = append(checks, map[string]any{"id": "ora.perf.sql_profiles", "schema": 1, "variant": "all",
		"status": "error", "code": "ORA-00942", "message": "ORA-00942: table SHOP_APP.ORDERS does not exist",
		"elapsed_s": 0})
	man := map[string]any{"format": "dbtun-run/1", "run_id": "20261109T101010Z-abcd", "kind": "baseline",
		"baseline_run": nil, "collector": map[string]any{"dbms": "oracle", "version": "0.1.2"},
		"started_at": "2026-11-09T10:10:10Z", "finished_at": "2026-11-09T10:11:10Z",
		"params": map[string]any{"packs": []string{}, "window_days": 7, "since": nil, "excluded": []string{}},
		"target": map[string]any{"dbms": "oracle", "version": "11.2.0.4.0", "edition": "EE", "cdb": false,
			"role": "PRIMARY", "open_mode": "READ WRITE", "platform": "Linux x86 64-bit", "dbid": 1234567890,
			"db_name": "SHOP", "instance": "shop1", "host": "db01.example.com", "startup_time": "2026-11-01T00:00:00",
			"db_tz": "+03:00", "os_tz": "+0300", "licenses": map[string]any{"diag_pack": true}, "statspack": false,
			"sysdba": true, "window": map[string]any{"days": 7}, "run_dir": "/home/oracle/dbtun/runs/x"},
		"checks": checks}
	data, _ := json.MarshalIndent(man, "", " ")
	if err := os.WriteFile(filepath.Join(run, "manifest.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return run
}

func testKey(t *testing.T) *keys.Key {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = byte(i)
	}
	k, _ := keys.FromRaw(raw, "global")
	return k
}

func readArchive(t *testing.T, path string) map[string]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	out := map[string]string{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			b, _ := io.ReadAll(tr)
			out[h.Name] = string(b)
		}
	}
	return out
}

func pack(t *testing.T, run, out, mapPath string) (*Report, error) {
	return Pack(Options{RunDir: run, OutDir: out, Key: testKey(t), MapPath: mapPath, Today: "2026-11-09",
		Version: "test"})
}

func TestPackEndToEnd(t *testing.T) {
	dir := t.TempDir()
	run := writeRun(t, dir, nil)
	mapPath := filepath.Join(dir, "k.map")
	rep, err := pack(t, run, filepath.Join(dir, "out1"), mapPath)
	if err != nil {
		t.Fatal(err)
	}
	files := readArchive(t, rep.Archive)
	base := "dbtun-20261109T101010Z-abcd/"
	all := strings.ToLower(strings.Join(mapValues(files), "\n"))
	for _, r := range real {
		if strings.Contains(all, r) {
			t.Errorf("real name %q in the archive", r)
		}
	}
	if strings.Contains(all, "run_dir") {
		t.Error("unknown target field passed through")
	}

	// склейка кусков и одна метка на одинаковый литерал
	text := files[base+"data/ora.perf.awr_sqltext.jsonl"]
	if strings.Count(text, "\n") != 1 || !strings.Contains(text, `"piece":1`) || !strings.Contains(text, "?s1") {
		t.Errorf("glue: %s", text)
	}
	// алиас из текста и псевдоним колонки — те же в плане и в словаре
	col := field(t, files[base+"data/ora.inv.ind_columns.jsonl"], "column_name")
	plan := field(t, files[base+"data/ora.perf.awr_sql_plan.jsonl"], "access_predicates")
	if plan != "a1."+col+"=:b1" || !strings.HasPrefix(col, "C_") {
		t.Errorf("plan predicate %q, column %q", plan, col)
	}
	if !strings.Contains(text, "a1."+col) {
		t.Errorf("text does not use the same column pseudonym: %s", text)
	}
	// колонки из ora.inv.tab_columns известны: в тексте нет X_; представление — V_, тип данных как есть
	if strings.Contains(text, "X_") {
		t.Errorf("unknown names in the text: %s", text)
	}
	tc := strings.Split(strings.TrimSpace(files[base+"data/ora.inv.tab_columns.jsonl"]), "\n")
	if len(tc) != 3 || !regexp.MustCompile(`"table_name":"T_[0-9A-Z]{10}"`).MatchString(tc[0]) ||
		!regexp.MustCompile(`"table_name":"V_[0-9A-Z]{10}"`).MatchString(tc[2]) ||
		!strings.Contains(tc[0], `"data_type":"NUMBER"`) || !strings.Contains(tc[0], `"density":0.001`) {
		t.Errorf("tab_columns: %v", tc)
	}
	// база в пути получает тот же псевдоним, что и в манифесте
	var man map[string]any
	if err := json.Unmarshal([]byte(files[base+"manifest.json"]), &man); err != nil {
		t.Fatal(err)
	}
	dbName := man["target"].(map[string]any)["db_name"].(string)
	params := files[base+"data/ora.inv.parameters.jsonl"]
	if !strings.HasPrefix(dbName, "D_") || !strings.Contains(params, "/u01/oradata/"+dbName+"/control01.ctl") {
		t.Errorf("db %s, params %s", dbName, params)
	}
	if !strings.Contains(params, `"value":"EXACT"`) || !strings.Contains(params, `"value":"AMERICAN"`) ||
		!strings.Contains(params, "(ADDRESS=(PROTOCOL=TCP)(HOST=H_") {
		t.Errorf("params: %s", params)
	}
	// партиция AWR: имя встроенное, DBID внутри — псевдоним базы
	seg := field(t, files[base+"data/ora.inv.segments.jsonl"], "partition_name")
	if !regexp.MustCompile(`^WRH\$_SQLSTA_D_[0-9A-Z]{10}_100$`).MatchString(seg) {
		t.Errorf("AWR partition: %s", seg)
	}
	// партиция «до последнего снимка» (…_<dbid>_MXSN) — DBID тоже заменяется (нашёл стенд 19c PDB 13.11)
	if segs := files[base+"data/ora.inv.segments.jsonl"]; !regexp.MustCompile(`"WRH\$_LATCH_D_[0-9A-Z]{10}_MXSN"`).MatchString(segs) {
		t.Errorf("AWR MXSN partition: %s", segs)
	}
	// встроенное остаётся, программа Oracle — шаблон с хостом
	if !strings.Contains(files[base+"data/ora.inv.users.jsonl"], `"username":"SYS"`) {
		t.Error("SYS was pseudonymized")
	}
	ash := files[base+"data/ora.perf.awr_ash.jsonl"]
	if !regexp.MustCompile(`"program":"oracle@H_[0-9A-Z]{10} \(LGWR\)"`).MatchString(ash) ||
		!regexp.MustCompile(`"module":"A_[0-9A-Z]{10}@H_[0-9A-Z]{10} \(TNS V1-V3\)"`).MatchString(ash) {
		t.Errorf("ash: %s", ash)
	}
	// имя таблицы, совпадающее с ключевым словом, видно по решению 3.3 и отмечено в отчёте
	// EXAMPLE — часть домена, совпадающая со встроенным именем (табличное пространство EXAMPLE); сам домен ловит детектор
	if strings.Join(rep.Visible, ",") != "EXAMPLE (H),TYPE (T)" {
		t.Errorf("visible: %v", rep.Visible)
	}
	if man["prep"].(map[string]any)["key_id"] != testKey(t).ID() {
		t.Error("prep.key_id")
	}

	// детерминированность: второй прогон с той же картой — архив байт в байт
	rep2, err := pack(t, run, filepath.Join(dir, "out2"), mapPath)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := os.ReadFile(rep.Archive)
	b, _ := os.ReadFile(rep2.Archive)
	if !bytes.Equal(a, b) {
		t.Error("archives differ between two runs")
	}
	if rep2.MapNew != 0 {
		t.Errorf("second run added %d map entries", rep2.MapNew)
	}
}

func TestPackRefusesLeak(t *testing.T) {
	dir := t.TempDir()
	run := writeRun(t, dir, func(id string, rows []map[string]any) {
		if id == "ora.perf.awr_ash" {
			rows[0] = cloneWith(rows[0], "event", "enq: SHOP_APP contention")
		}
	})
	mapPath := filepath.Join(dir, "k.map")
	_, err := pack(t, run, filepath.Join(dir, "out"), mapPath)
	if !IsRefusal(err) || !strings.Contains(err.Error(), "SHOP_APP") {
		t.Fatalf("want refusal naming SHOP_APP, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "out", "dbtun-out-20261109T101010Z-abcd")); err == nil {
		t.Error("output written despite refusal")
	}
	if _, err := os.Stat(mapPath); err == nil {
		t.Error("map saved despite refusal")
	}
}

func TestPackRefusesTamperedAndUnknown(t *testing.T) {
	dir := t.TempDir()
	run := writeRun(t, dir, nil)
	f := filepath.Join(run, "data", "ora.inv.users.jsonl")
	data, _ := os.ReadFile(f)
	_ = os.WriteFile(f, append(data, '\n'), 0o644)
	if _, err := pack(t, run, filepath.Join(dir, "o1"), filepath.Join(dir, "m")); !IsRefusal(err) ||
		!strings.Contains(err.Error(), "sha256") {
		t.Errorf("tampered file: %v", err)
	}
	run2 := writeRun(t, t.TempDir(), nil)
	mf := filepath.Join(run2, "manifest.json")
	m, _ := os.ReadFile(mf)
	_ = os.WriteFile(mf, bytes.Replace(m, []byte(`"0.1.2"`), []byte(`"9.9.9"`), 1), 0o644)
	if _, err := pack(t, run2, filepath.Join(dir, "o2"), filepath.Join(dir, "m")); !IsRefusal(err) ||
		!strings.Contains(err.Error(), "unknown collector release") {
		t.Errorf("unknown release: %v", err)
	}
}

func cloneWith(m map[string]any, k string, v any) map[string]any {
	out := map[string]any{}
	for a, b := range m {
		out[a] = b
	}
	out[k] = v
	return out
}

func mapValues(m map[string]string) []string {
	var out []string
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

func field(t *testing.T, jsonl, name string) string {
	t.Helper()
	var row map[string]any
	if err := json.Unmarshal([]byte(strings.SplitN(jsonl, "\n", 2)[0]), &row); err != nil {
		t.Fatal(err)
	}
	s, _ := row[name].(string)
	return s
}

func TestLeakScannerSkipsLabels(t *testing.T) {
	// метки ?s10, ?n11, :b12 совпадают с именами клиента — не утечка; те же имена без ? и : — утечка
	l := newLeakScanner(dict.Oracle, map[string]string{"S10": "S", "B12": "S"}, map[string]string{"N11": "C"}, nil, nil)
	l.Scan("where a1.C_X = ?s10 and b = ?n11 and c = :b12", func() string { return "x" })
	if l.NHits != 0 || len(l.Warn) != 0 {
		t.Fatalf("labels reported: %v %v", l.Hits, l.Warn)
	}
	l.Scan("grant to s10; n11 = b12", func() string { return "y" })
	if l.NHits != 2 || l.Warn["N11 (C)"] != 1 {
		t.Fatalf("real names missed: %v %v", l.Hits, l.Warn)
	}
}

// Результат не зависит от порядка: запуск, упакованный после другого (карта уже знает его имена из текста SQL
// с видом X), даёт тот же архив, что и на чистой карте.
func TestPackOrderIndependent(t *testing.T) {
	dir := t.TempDir()
	run := writeRun(t, dir, nil)
	// в тексте SQL другого запуска — идентификатор EXIST (вид X); в этом запуске то же слово стоит в сообщении
	// об ошибке ("does not exist") и должно остаться как есть
	// плюс таблица EXIST есть в словаре другого запуска (как таблица, пересозданная между шагами)
	other := writeRun(t, filepath.Join(dir, "other"), func(id string, rows []map[string]any) {
		if id == "ora.inv.objects" {
			rows[4]["object_name"] = "EXIST"
		}
		if id == "ora.perf.awr_sqltext" {
			for _, r := range rows {
				if r["piece"] == 1 {
					r["text"] = "SELECT o.exist, o.order_no FROM shop_app.orders o WHERE o.customer_id = :c AND o.not"
				}
			}
		}
	})
	clean, err := pack(t, run, filepath.Join(dir, "a"), filepath.Join(dir, "a.map"))
	if err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(dir, "b.map")
	if _, err := pack(t, other, filepath.Join(dir, "b1"), shared); err != nil {
		t.Fatal(err)
	}
	after, err := pack(t, run, filepath.Join(dir, "b2"), shared)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readArchive(t, clean.Archive)["dbtun-20261109T101010Z-abcd/manifest.json"], "does not exist") {
		t.Fatal("free text changed on a clean map")
	}
	a, _ := os.ReadFile(clean.Archive)
	b, _ := os.ReadFile(after.Archive)
	if !bytes.Equal(a, b) {
		t.Error("archive depends on what was packed before with the same map")
	}
}

func TestValues(t *testing.T) {
	dir := t.TempDir()
	run := writeRun(t, dir, nil)
	mapPath := filepath.Join(dir, "k.map")
	rep, err := pack(t, run, filepath.Join(dir, "out"), mapPath)
	if err != nil {
		t.Fatal(err)
	}
	files := readArchive(t, rep.Archive)
	tables := field(t, files["dbtun-20261109T101010Z-abcd/data/ora.inv.ind_columns.jsonl"], "table_name")
	col := field(t, files["dbtun-20261109T101010Z-abcd/data/ora.inv.ind_columns.jsonl"], "column_name")
	in := strings.Join([]string{
		`{"id":"a","class":"ident.table","value":"ORDERS"}`,
		`{"id":"b","class":"ident.object","kind":"P","value":"ORDER_PKG"}`,
		`{"id":"c","class":"sql_text","value":"LOWER(CUSTOMER_ID)"}`,
		`{"id":"d","class":"free_text","value":"полный скан ORDERS по CUSTOMER_ID в SHOP_APP; DPI; откат stats_shop_app_rollback"}`,
		`{"id":"e","class":"ident.schema","value":"SYSTEM"}`,
	}, "\n")
	var out bytes.Buffer
	n, err := Values(ValuesOptions{Key: testKey(t), MapPath: mapPath, Today: "2026-11-09"}, strings.NewReader(in), &out)
	if err != nil || n != 5 {
		t.Fatal(n, err)
	}
	var got []Value
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var v Value
		_ = json.Unmarshal([]byte(line), &v)
		got = append(got, v)
	}
	if got[0].Out != tables || got[2].Out != "LOWER("+col+")" || !strings.HasPrefix(got[1].Out, "P_") || got[4].Out != "SYSTEM" {
		t.Errorf("values: %+v (table %s, column %s)", got, tables, col)
	}
	d := got[3]
	if strings.Contains(d.Out, "ORDERS") || strings.Contains(d.Out, "SHOP_APP ") || !strings.Contains(d.Out, col) {
		t.Errorf("free text: %s", d.Out)
	}
	if strings.Join(d.Words, ",") != "DPI,stats_shop_app_rollback" || strings.Join(d.Suspect, ",") != "stats_shop_app_rollback" {
		t.Errorf("words %v suspect %v", d.Words, d.Suspect)
	}
}

// Часть имени хоста, совпадающая с ключевым словом, видима по решению 3.3 и не останавливает упаковку.
func TestHostLabelEqualToKeyword(t *testing.T) {
	n := newNames(dict.Oracle)
	n.Add("log.example.com", pseud.KindHost)
	n.Add("db01.example.com", pseud.KindHost)
	n.Add("collector.log", pseud.KindHost)
	strict, _, subs, _, visible := n.leakTerms()
	for _, h := range subs {
		if h == "log" {
			t.Error("host suffix equal to a keyword is searched as a substring")
		}
	}
	if _, ok := strict["LOG"]; ok || strict["DB01"] != "H" {
		t.Errorf("strict: %v", strict)
	}
	sort.Strings(visible)
	if strings.Join(visible, ",") != "EXAMPLE (H),LOG (H)" {
		t.Errorf("visible: %v", visible)
	}
}

func TestFreeTextTokens(t *testing.T) {
	n := newNames(dict.Oracle)
	n.Add("SHOP1", pseud.KindDB)
	n.Add("ORDERS", pseud.KindTable)
	n.freeze()
	k := testKey(t)
	tx := newTx(pseud.New(k.Pseud(), namemap.New(), "2026-11-10"), n, dict.Oracle)
	keep := "PL/SQL вызывает SQL; 415/703 мс; DELETE/UPDATE родителя; мс/вызов; alert.log; collect.sh"
	if got := tx.text(keep, false); got != keep {
		t.Errorf("changed:\n%s\n%s", keep, got)
	}
	got := tx.text("файл /u01/app/oracle/x.dbf, oradata/shopdb/redo01.log, alert_SHOP1.log, ORDERS.sql", false)
	if !regexp.MustCompile(`^файл /u01/app/oracle/F_[0-9A-Z]{10}\.dbf, oradata/F_[0-9A-Z]{10}/redo01\.log, alert_D_[0-9A-Z]{10}\.log, T_[0-9A-Z]{10}\.sql$`).MatchString(got) {
		t.Errorf("paths and files: %s", got)
	}
}

// Колонка с именем ключевого слова видима и в тексте SQL, и в словаре — одно имя (решение 3.3).
func TestKeywordColumnKept(t *testing.T) {
	in := strings.Join([]string{
		`{"id":"a","class":"ident.column","kind":"C","value":"DAY"}`,
		`{"id":"b","class":"ident.column","kind":"C","value":"CUSTOMER_ID"}`,
		`{"id":"c","class":"sql_text","value":"SELECT SUM(V) FROM T WHERE DAY >= :b1"}`,
	}, "\n")
	var out bytes.Buffer
	if _, err := Values(ValuesOptions{Key: testKey(t), MapPath: filepath.Join(t.TempDir(), "k.map"), Today: "2026-11-10"},
		strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	var got []Value
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var v Value
		_ = json.Unmarshal([]byte(line), &v)
		got = append(got, v)
	}
	if got[0].Out != "DAY" || !strings.HasPrefix(got[1].Out, "C_") || !strings.Contains(got[2].Out, "WHERE DAY >=") {
		t.Errorf("keyword column: %+v", got)
	}
}

// База клиента с именем продукта (DBTUN): имя псевдонимизируется, а слово в наших строках ("dbtun-run/1") — не утечка.
func TestProductWordNotLeak(t *testing.T) {
	n := newNames(dict.Oracle)
	n.Add("DBTUN", pseud.KindDB)
	strict, _, _, _, visible := n.leakTerms()
	if _, ok := strict["DBTUN"]; ok || strings.Join(visible, ",") != "DBTUN (D)" {
		t.Errorf("strict %v visible %v", strict, visible)
	}
}

// База Oracle Free (FREE): имя псевдонимизируется, а слово во встроенном событии "free buffer waits" — не утечка.
func TestDefaultDBNameNotLeak(t *testing.T) {
	n := newNames(dict.Oracle)
	n.Add("FREE", pseud.KindDB)
	n.Add("SHOP", pseud.KindDB)
	strict, _, _, _, visible := n.leakTerms()
	if _, ok := strict["FREE"]; ok || strings.Join(visible, ",") != "FREE (D)" {
		t.Errorf("strict %v visible %v", strict, visible)
	}
	if _, ok := strict["SHOP"]; !ok {
		t.Errorf("client database name is not searched: %v", strict)
	}
}

// Схема клиента APP и путь /u01/app/oracle: компонент пути — не утечка, то же слово вне пути — утечка.
func TestPathComponentNotLeak(t *testing.T) {
	l := newLeakScanner(dict.Oracle, map[string]string{"APP": "S"}, map[string]string{}, nil, nil)
	l.Scan("/u01/app/oracle/admin/XE/adump", func() string { return "p" })
	if l.NHits != 0 {
		t.Errorf("path component flagged: %+v", l.Hits)
	}
	l.Scan("select * from app.orders", func() string { return "q" })
	if l.NHits != 1 {
		t.Errorf("schema outside a path not flagged: %+v", l.Hits)
	}
}

// Адрес в колонке хоста (listener HOST=0.0.0.0, ACL 10.0.0.*) — не имя хоста: его части не ищутся как имена.
func TestHostColumnIPNotHostName(t *testing.T) {
	n := newNames(dict.Oracle)
	n.Add("0.0.0.0", pseud.KindHost)
	n.Add("10.0.0.*", pseud.KindHost)
	n.Add("db01.example.com", pseud.KindHost)
	_, _, hostSubs, _, _ := n.leakTerms()
	for _, h := range hostSubs {
		if strings.HasPrefix(h, "0.") || strings.Contains(h, "*") || strings.HasPrefix(h, "10.") {
			t.Errorf("address treated as host name: %v", hostSubs)
		}
	}
	if len(hostSubs) == 0 {
		t.Errorf("real host name lost: %v", hostSubs)
	}
}

// Контейнер сеанса в CDB: PDB — псевдоним D_ (не тот, что у базы), CDB$ROOT — встроенное, остаётся как есть.
func TestPackContainer(t *testing.T) {
	for _, tc := range []struct{ con, want string }{{"SHOPPDB", "D_"}, {"CDB$ROOT", "CDB$ROOT"}} {
		dir := t.TempDir()
		run := writeRun(t, dir, nil)
		mf := filepath.Join(run, "manifest.json")
		var man map[string]any
		data, _ := os.ReadFile(mf)
		if err := json.Unmarshal(data, &man); err != nil {
			t.Fatal(err)
		}
		tg := man["target"].(map[string]any)
		tg["cdb"], tg["container"] = true, tc.con
		data, _ = json.MarshalIndent(man, "", " ")
		_ = os.WriteFile(mf, data, 0o644)
		rep, err := pack(t, run, filepath.Join(dir, "out"), filepath.Join(dir, "k.map"))
		if err != nil {
			t.Fatal(err)
		}
		files := readArchive(t, rep.Archive)
		var out map[string]any
		if err := json.Unmarshal([]byte(files["dbtun-20261109T101010Z-abcd/manifest.json"]), &out); err != nil {
			t.Fatal(err)
		}
		got, _ := out["target"].(map[string]any)["container"].(string)
		db, _ := out["target"].(map[string]any)["db_name"].(string)
		if !strings.HasPrefix(got, tc.want) || got == db {
			t.Errorf("container %s -> %q (db %q)", tc.con, got, db)
		}
		if strings.Contains(strings.ToLower(strings.Join(mapValues(files), "\n")), "shoppdb") {
			t.Error("real PDB name in the archive")
		}
	}
}

// Член встроенного пакета (стенды ora23, ora11ee, ora19x, 28.11): в тексте SQL после «ПАКЕТ.» он видим по замыслу
// (3.3), и совпадение с процедурой из плана или колонкой системной таблицы — не утечка; то же слово вне пакета и
// строгие виды ищутся как раньше.
func TestBuiltinPackageMemberNotLeak(t *testing.T) {
	l := newLeakScanner(dict.Oracle, map[string]string{"SHOPDB": "D"},
		map[string]string{"SELECT_CURSOR_CACHE": "P", "SCHEMA_NAME": "C", "TRANSFORM_SQLSET_CURSOR": "P"}, nil, nil)
	for _, s := range []string{
		"SELECT VALUE(a1) FROM TABLE(DBMS_SQLTUNE.SELECT_CURSOR_CACHE( X_62XBRY",
		"TABLE(dbms_sqltune.transform_sqlset_cursor(:b1)) a2",
		"execute immediate X using SYS.DBMS_ASSERT.SCHEMA_NAME(X_ABCNS67900)",
	} {
		l.Scan(s, func() string { return "q" })
	}
	if len(l.Warn) != 0 {
		t.Errorf("package members warned: %v", l.Warn)
	}
	l.Scan("select schema_name from t", func() string { return "c" })
	l.Scan("select x from app. schema_name", func() string { return "d" })
	if l.Warn["SCHEMA_NAME (C)"] != 2 {
		t.Errorf("column outside a package member not warned: %v", l.Warn)
	}
	l.Scan("dbms_output.shopdb", func() string { return "s" })
	if l.NHits != 1 {
		t.Errorf("strict kind after a package not flagged: %+v", l.Hits)
	}
}

// В плане функция в TABLE(…) — object_owner встроенного пакета: имя остаётся как есть, как в тексте SQL.
func TestPlanBuiltinPackageMemberKept(t *testing.T) {
	tx := osTx(t)
	row := map[string]string{"object_owner": "DBMS_SQLTUNE", "object_name": "SELECT_CURSOR_CACHE", "object_type": "PROCEDURE"}
	if got := tx.ident("ident.object", "object_name", "SELECT_CURSOR_CACHE", row); got != "SELECT_CURSOR_CACHE" {
		t.Errorf("package member in plan: %s", got)
	}
	proc := map[string]string{"owner": "SYS", "object_name": "DBMS_SPACE", "procedure_name": "OBJECT_GROWTH_TREND"}
	if got := tx.ident("ident.object", "procedure_name", "OBJECT_GROWTH_TREND", proc); got != "OBJECT_GROWTH_TREND" {
		t.Errorf("package member in procedures: %s", got)
	}
	app := map[string]string{"object_owner": "SHOP", "object_name": "ORDERS", "object_type": "TABLE"}
	if got := tx.ident("ident.object", "object_name", "ORDERS", app); !strings.HasPrefix(got, "T_") {
		t.Errorf("client table in plan: %s", got)
	}
}

// prep.applied — карточки, применённые на сервере dbtun-prep run, уходят со снимком: номер, снимок, хеш, время.
func TestPackApplied(t *testing.T) {
	dir := t.TempDir()
	run := writeRun(t, dir, nil)
	mark := Applied{Card: "c0ffee0001", Snapshot: "0123456789abcdef", RunID: "dbtun-20261101T000000Z-aaaa",
		SHA256: strings.Repeat("ab", 32), AppliedAt: "2026-11-30T07:05:12Z", Finished: "2026-11-30T07:06:00Z"}
	rep, err := Pack(Options{RunDir: run, OutDir: filepath.Join(dir, "out"), Key: testKey(t),
		MapPath: filepath.Join(dir, "k.map"), Today: "2026-11-09", Version: "test", Applied: []Applied{mark}})
	if err != nil {
		t.Fatal(err)
	}
	files := readArchive(t, rep.Archive)
	var man struct {
		Prep struct {
			Applied []Applied `json:"applied"`
		} `json:"prep"`
	}
	if err := json.Unmarshal([]byte(files["dbtun-20261109T101010Z-abcd/manifest.json"]), &man); err != nil {
		t.Fatal(err)
	}
	if len(man.Prep.Applied) != 1 || man.Prep.Applied[0] != mark {
		t.Fatalf("prep.applied: %+v", man.Prep.Applied)
	}
	if len(rep.Warnings) != 0 {
		t.Errorf("warnings: %v", rep.Warnings)
	}
	// без запусков — поля нет
	rep2, err := pack(t, run, filepath.Join(dir, "out2"), filepath.Join(dir, "k.map"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(readArchive(t, rep2.Archive)["dbtun-20261109T101010Z-abcd/manifest.json"], `"applied"`) {
		t.Error("prep.applied without runs")
	}
}

// Точечный сбор по заданию сервиса (коллектор 0.1.23): поле job уходит как есть, если номер задания и снимок — по
// шаблону; иначе поле отбрасывается (в нём могло бы оказаться что угодно).
func TestPackJob(t *testing.T) {
	for _, tc := range []struct {
		job  any
		keep bool
	}{
		{map[string]any{"id": "j-0123456789abcdef", "snapshot": "fedcba9876543210"}, true},
		{map[string]any{"id": "j-0123456789abcdef", "snapshot": "SHOP.ORDERS"}, false},
		{map[string]any{"id": "j-0123456789abcdef", "snapshot": "fedcba9876543210", "host": "db01"}, false},
		{"j-0123456789abcdef", false},
	} {
		dir := t.TempDir()
		run := writeRun(t, dir, nil)
		mf := filepath.Join(run, "manifest.json")
		var man map[string]any
		data, _ := os.ReadFile(mf)
		if err := json.Unmarshal(data, &man); err != nil {
			t.Fatal(err)
		}
		man["kind"], man["baseline_run"], man["job"] = "targeted", "20261109T101010Z-abcd", tc.job
		data, _ = json.MarshalIndent(man, "", " ")
		_ = os.WriteFile(mf, data, 0o644)
		rep, err := pack(t, run, filepath.Join(dir, "out"), filepath.Join(dir, "k.map"))
		if err != nil {
			t.Fatal(err)
		}
		files := readArchive(t, rep.Archive)
		var out map[string]any
		if err := json.Unmarshal([]byte(files["dbtun-20261109T101010Z-abcd/manifest.json"]), &out); err != nil {
			t.Fatal(err)
		}
		got, has := out["job"]
		if has != tc.keep || out["kind"] != "targeted" || out["baseline_run"] != "20261109T101010Z-abcd" {
			t.Errorf("job %v -> %v (kind %v)", tc.job, got, out["kind"])
		}
		if tc.keep && got.(map[string]any)["snapshot"] != "fedcba9876543210" {
			t.Errorf("job snapshot changed: %v", got)
		}
	}
}
