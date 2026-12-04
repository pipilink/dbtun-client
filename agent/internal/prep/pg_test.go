package prep

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pipilink/dbtun/agent/internal/dict"
	"github.com/pipilink/dbtun/agent/internal/namemap"
	"github.com/pipilink/dbtun/agent/internal/pseud"
)

// Синтетический запуск PostgreSQL: имена условные (shop, example.com).
var pgFixture = map[string][]map[string]any{
	"pg.inv.instance": {{"version": "16.4", "version_num": 160004, "cluster_name": "shopcl", "in_recovery": "false",
		"block_size": 8192, "server_encoding": "UTF8", "max_connections": 100, "connections": 7}},
	"pg.inv.settings": {
		{"name": "cluster_name", "setting": "shopcl", "vartype": "string", "source": "configuration file"},
		{"name": "data_directory", "setting": "/pgdata/shopdb/16", "vartype": "string", "source": "override"},
		{"name": "listen_addresses", "setting": "localhost, db01.example.com, 10.1.2.3", "vartype": "string"},
		{"name": "search_path", "setting": `"$user", public, Billing, "Mixed"`, "vartype": "string"},
		{"name": "shared_preload_libraries", "setting": "pg_stat_statements, shop_audit", "vartype": "string"},
		{"name": "temp_tablespaces", "setting": "fast_temp", "vartype": "string"},
		{"name": "DateStyle", "setting": "ISO, MDY", "vartype": "string"},
		{"name": "work_mem", "setting": "4096", "unit": "kB", "vartype": "integer"},
		{"name": "statement_timeout", "setting": "0", "unit": "ms", "vartype": "integer"},
		{"name": "synchronous_standby_names", "setting": "FIRST 1 (replica_msk, replica_spb)", "vartype": "string"},
		{"name": "archive_command", "setting": nil, "vartype": "string", "is_set": "true", "tool": "pgbackrest"},
		{"name": "port", "setting": "5432", "vartype": "integer"},
		{"name": "ssl_key_file", "setting": "server.key", "boot_val": "server.key", "vartype": "string"},
	},
	"pg.inv.databases": {
		{"datname": "shopdb", "owner": "shop_owner", "encoding": "UTF8", "size_bytes": 1000, "tablespace": "pg_default"},
		{"datname": "postgres", "owner": "postgres", "encoding": "UTF8", "size_bytes": 1000, "tablespace": "pg_default"},
	},
	"pg.inv.tables": {
		{"datname": "shopdb", "schema_name": "shop", "table_name": "orders", "relkind": "r", "n_live_tup": 10},
		{"datname": "shopdb", "schema_name": "shop", "table_name": "Order Lines", "relkind": "r", "n_live_tup": 10},
		{"datname": "shopdb", "schema_name": "pg_catalog", "table_name": "pg_class", "relkind": "r"},
	},
	"pg.inv.indexes": {{"datname": "shopdb", "schema_name": "shop", "table_name": "orders",
		"index_name": "orders_customer_idx", "access_method": "btree", "columns": 1}},
	"pg.inv.ind_columns": {
		{"datname": "shopdb", "schema_name": "shop", "table_name": "orders", "index_name": "orders_customer_idx",
			"position": 1, "column_name": "customer_id", "is_key": "true", "opclass": "int8_ops", "collation": nil,
			"sort_order": "ASC"},
		// колонки клиента port и key — те же слова, что имя параметра port и значение server.key (детектор молчит)
		{"datname": "shopdb", "schema_name": "shop", "table_name": "orders", "index_name": "orders_port_like",
			"position": 1, "column_name": "port", "is_key": "true", "opclass": "varchar_pattern_ops",
			"collation": "en_US.utf8", "sort_order": "DESC"},
		{"datname": "shopdb", "schema_name": "shop", "table_name": "orders", "index_name": "orders_port_like",
			"position": 2, "column_name": "key", "is_key": "false", "opclass": nil, "collation": nil, "sort_order": nil},
	},
	"pg.inv.cons_columns": {{"datname": "shopdb", "schema_name": "shop", "table_name": "Order Lines",
		"constraint_name": "order_lines_order_fk", "con_type": "f", "position": 1, "column_name": "order_id",
		"ref_schema": "shop", "ref_table": "orders", "ref_column": "id", "validated": "true"}},
	"pg.perf.statements": {{"queryid": "-42", "user_name": "shop_app", "datname": "shopdb", "calls": 5,
		"total_exec_ms": 1.5}},
	"pg.perf.statement_text": {
		{"queryid": "-42", "piece": 2, "sql_text": " = $1 and note = 'secret note'"},
		{"queryid": "-42", "piece": 1, "sql_text": `select o.id::text from shop.orders o join shop."Order Lines" l on l.order_id = o.id where o.customer_id`},
	},
	"pg.perf.activity": {
		{"pid": 1, "datname": "shopdb", "user_name": "shop_app", "application_name": "shop-backend",
			"client_addr": "10.1.2.50", "state": "idle in transaction", "query": "select * from shop.orders where id = 31337"},
		{"pid": 2, "datname": nil, "user_name": nil, "application_name": "", "backend_type": "checkpointer",
			"query": ""},
		{"pid": 3, "datname": "shopdb", "user_name": "postgres", "application_name": "psql", "query": "SET work_mem = '64MB'"},
	},
	// надёжность и безопасность (коллектор 0.1.15)
	"pg.rel.slots": {{"slot_name": "replica_spb_slot", "plugin": "pgoutput", "slot_type": "logical", "datname": "shopdb",
		"temporary": "false", "active": "false", "retained_bytes": 1024, "wal_status": "reserved"}},
	"pg.rel.replication": {{"pid": 9, "user_name": "shop_repl", "application_name": "replica_msk",
		"client_addr": "10.1.2.60", "state": "streaming", "sync_state": "async", "replay_lag_bytes": 0}},
	"pg.rel.prepared_xacts": {{"gid": "xa_shop_7", "age_s": 600, "user_name": "shop_app", "datname": "shopdb",
		"xid_age": 100}},
	"pg.sec.roles": {
		{"rolname": "shop_admin", "login": "true", "super": "true", "builtin": "false"},
		{"rolname": "postgres", "login": "true", "super": "true", "builtin": "true"},
		{"rolname": "pg_execute_server_program", "login": "false", "super": "false", "builtin": "true"},
	},
	"pg.sec.passwords":    {{"rolname": "shop_app", "kind": "md5", "weak": "true"}},
	"pg.sec.role_members": {{"role_name": "pg_execute_server_program", "member": "shop_etl", "admin_option": "false", "role_builtin": "true"}},
	"pg.sec.hba": {
		{"line_number": 90, "conn_type": "local", "db_kw": "all", "user_kw": "all", "addr_scope": "local",
			"auth_method": "trust", "has_error": "false"},
		{"line_number": 95, "conn_type": "host", "datname": "shopdb", "user_name": "shop_app", "addr_scope": "any",
			"auth_method": "scram-sha-256", "has_error": "false"},
	},
	"pg.sec.schema_privs": {{"datname": "shopdb", "schema_name": "public", "owner": "shop_owner", "public_create": "true",
		"public_usage": "true", "objects": 2, "other_owners": 1}},
	"pg.sec.public_grants": {{"datname": "shopdb", "schema_name": "shop", "relkind": "r", "privilege": "INSERT",
		"objects": 1, "example": "orders"}},
	"pg.sec.secdef_functions": {{"datname": "shopdb", "schema_name": "shop", "function_name": "shop_refresh",
		"owner": "postgres", "owner_super": "true", "public_execute": "true", "search_path_set": "false", "language": "plpgsql"}},
	"pg.sec.user_mappings": {{"datname": "shopdb", "server_name": "billing_remote", "fdw": "postgres_fdw",
		"user_name": "public", "for_public": "true", "has_password": "true"}},
	"pg.sec.connections": {{"user_name": "shop_app", "datname": "shopdb", "addr_scope": "private", "ssl": "false",
		"gss_encrypted": "false", "sessions": 3}},
	// выборка (коллектор 0.1.17)
	"pg.perf.statements_delta": {{"queryid": "-42", "user_name": "shop_app", "datname": "shopdb", "toplevel": "true",
		"calls": 50, "total_exec_ms": 2.5, "mean_exec_ms": 0.05, "interval_s": 600}},
	"pg.perf.activity_samples": {{"sample_no": 1, "sample_time": "2026-11-24T10:00:00", "pid": 4242, "datname": "shopdb",
		"user_name": "shop_app", "application_name": "shop-backend", "backend_type": "client backend", "state": "active",
		"wait_event_type": "Lock", "wait_event": "transactionid", "query_id": "-42", "xact_age_s": 3, "blocker_pid": 4343}},
	// сервер базы (коллектор 0.1.16): место, задания, бэкапы
	"os.rel.fs_usage": {{"role": "backup", "dir": "/srv/shopdb_backup/pgbackrest", "present": "true",
		"mount": "/srv/shopdb_backup", "fstype": "xfs", "dev": 2049, "size": 100, "used": 50, "avail": 50}},
	"os.rel.cron_jobs": {{"source": "spool", "run_as": "shop_os", "schedule": "30 1 * * *", "tools": "pg_dump",
		"script": "/home/shop_os/shop_dump.sh", "db_files": "false", "backup_mode": "false", "password": "true"}},
	"os.rel.pg_backups": {
		{"tool": "pgbackrest", "kind": "config", "stanza": "shop_stanza", "repo": 1, "repo_type": "posix",
			"repo_dir": "/srv/shopdb_backup/pgbackrest", "retention_full": 2, "cipher": "false", "code": 0,
			"status": "ok", "version": "2.54.0"},
		{"tool": "pgbackrest", "kind": "backup", "stanza": "shop_stanza", "repo": 1, "repo_type": "posix",
			"backup_type": "diff", "started": "2026-11-24T01:00:00", "finished": "2026-11-24T01:05:00",
			"age_s": 3600, "size_bytes": 1000, "stored_bytes": 10, "status": "ok", "version": "2.54.0"}},
}

var pgDatabaseScope = map[string]bool{"pg.inv.tables": true, "pg.sec.schema_privs": true, "pg.sec.public_grants": true,
	"pg.sec.secdef_functions": true, "pg.sec.user_mappings": true}

var pgReal = []string{"shopcl", "shopdb", "shop_owner", "shop_app", "orders", "order lines", "order_id", "customer_id",
	"orders_customer_idx", "order_lines_order_fk", "billing", "mixed", "shop_audit", "fast_temp", "replica_msk",
	"replica_spb", "example.com", "db01", "10.1.2.3", "10.1.2.50", "shop-backend", "secret", "31337", "\"shop\"",
	"9876543210123456789", "replica_spb_slot", "shop_repl", "10.1.2.60", "xa_shop_7", "shop_admin", "shop_etl",
	"shop_refresh", "billing_remote", "shop_stanza", "shopdb_backup", "shop_os", "shop_dump"}

// встроенное остаётся как есть: роли pg_*, методы входа, обёртки FDW, плагины, схема public, PUBLIC
var pgKept = []string{`"pg_execute_server_program"`, `"trust"`, `"scram-sha-256"`, `"postgres_fdw"`, `"pgoutput"`,
	`"schema_name":"public"`, `"user_name":"public"`, `"owner":"postgres"`, `"addr_scope":"any"`, `"tool":"pgbackrest"`,
	`"backup_type":"diff"`, `"repo_type":"posix"`, `"tools":"pg_dump"`, `"wait_event_type":"Lock"`, `"queryid":"-42"`}

func writePGRun(t *testing.T, dir string) string {
	t.Helper()
	run := filepath.Join(dir, "dbtun-run-20261124T101010Z-beef")
	if err := os.MkdirAll(filepath.Join(run, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	var checks []map[string]any
	for _, id := range []string{"pg.inv.instance", "pg.inv.settings", "pg.inv.databases", "pg.inv.tables",
		"pg.inv.indexes", "pg.inv.ind_columns", "pg.inv.cons_columns", "pg.perf.statements", "pg.perf.statement_text",
		"pg.perf.activity", "pg.rel.slots", "pg.rel.replication", "pg.rel.prepared_xacts", "pg.sec.roles",
		"pg.sec.passwords", "pg.sec.role_members", "pg.sec.hba", "pg.sec.schema_privs", "pg.sec.public_grants",
		"pg.sec.secdef_functions", "pg.sec.user_mappings", "pg.sec.connections", "os.rel.fs_usage", "os.rel.cron_jobs",
		"os.rel.pg_backups", "pg.perf.statements_delta", "pg.perf.activity_samples"} {
		var b bytes.Buffer
		for _, r := range pgFixture[id] {
			line, _ := json.Marshal(r)
			b.Write(line)
			b.WriteByte('\n')
		}
		f := "data/" + id + ".jsonl"
		if err := os.WriteFile(filepath.Join(run, f), b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(b.Bytes())
		c := map[string]any{"id": id, "schema": 1, "variant": "all", "status": "ok", "rows": len(pgFixture[id]),
			"truncated": false, "elapsed_s": 0, "file": f, "sha256": hex.EncodeToString(sum[:])}
		if pgDatabaseScope[id] {
			c["databases"], c["failed_dbs"] = 2, 0
		}
		checks = append(checks, c)
	}
	checks = append(checks, map[string]any{"id": "pg.perf.wal", "schema": 1, "status": "error", "code": "42P01",
		"message": `ERROR:  42P01: relation "shop.orders" does not exist`, "elapsed_s": 0})
	man := map[string]any{"format": "dbtun-run/1", "run_id": "20261124T101010Z-beef", "kind": "baseline",
		"baseline_run": nil, "collector": map[string]any{"dbms": "postgres", "version": "0.1.20"},
		"started_at": "2026-11-24T10:10:10Z", "finished_at": "2026-11-24T10:11:10Z",
		"params": map[string]any{"packs": []string{}, "checks": []string{}, "excluded": []string{}},
		"target": map[string]any{"dbms": "postgres", "version": "16.4", "version_num": 160004, "edition": "COMMUNITY",
			"cdb": false, "role": "PRIMARY", "dbid": json.Number("9876543210123456789"), "db_name": "shopdb",
			"instance": "shopcl", "host": "db01.example.com", "container": nil, "superuser": false, "monitor": true,
			"cloud": "yandex", "variant": "Shop Edition", "runtime": "docker",
			"extensions": map[string]any{"pg_stat_statements": map[string]any{"version": "1.10", "works": true}},
			"databases":  map[string]any{"total": 2, "checked": 2},
			"window":     map[string]any{"days": nil, "source": "cumulative", "stats_reset": "2026-11-20T00:00:00"}},
		"checks": checks}
	data, _ := json.MarshalIndent(man, "", " ")
	if err := os.WriteFile(filepath.Join(run, "manifest.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return run
}

func TestPackPostgres(t *testing.T) {
	dir := t.TempDir()
	run := writePGRun(t, dir)
	mapPath := filepath.Join(dir, "names.map")
	rep, err := pack(t, run, filepath.Join(dir, "out"), mapPath)
	if err != nil {
		t.Fatal(err)
	}
	files := readArchive(t, rep.Archive)
	var all strings.Builder
	for _, v := range files {
		all.WriteString(strings.ToLower(v))
	}
	for _, w := range pgReal {
		if strings.Contains(all.String(), strings.ToLower(w)) {
			t.Errorf("real value %q in the archive", w)
		}
	}
	var relsec strings.Builder
	for name, v := range files {
		if strings.Contains(name, "/data/pg.sec.") || strings.Contains(name, "/data/pg.rel.") || strings.Contains(name, "/data/os.") ||
			strings.Contains(name, "_delta.") || strings.Contains(name, "/data/pg.perf.activity_samples") {
			relsec.WriteString(strings.ReplaceAll(v, " ", ""))
		}
	}
	for _, w := range pgKept {
		if !strings.Contains(relsec.String(), w) {
			t.Errorf("built-in value %s is missing from rel/sec data", w)
		}
	}
	base := "dbtun-20261124T101010Z-beef/"
	man := files[base+"manifest.json"]
	for _, want := range []string{`"dialect":"postgres"`, `"version_num":160004`, `"databases":2`, `"failed_dbs":0`,
		`"db_name":"D_`, `"instance":"D_`, `"source":"cumulative"`, `"cloud":"yandex"`, `"variant":null`, `"runtime":"docker"`} {
		if !strings.Contains(strings.ReplaceAll(man, " ", ""), want) {
			t.Errorf("manifest: no %s", want)
		}
	}
	text := field(t, files[base+"data/pg.perf.statement_text.jsonl"], "sql_text")
	// куски склеены; $1 и приведение типа остались; "Order Lines" — другое имя, чем order_lines
	if !strings.Contains(text, "= $1 and") || !strings.Contains(text, "a1.C_") || !strings.Contains(text, "::text") ||
		!strings.Contains(text, "?s1") {
		t.Errorf("sql_text: %s", text)
	}
	settings := files[base+"data/pg.inv.settings.jsonl"]
	for _, want := range []string{`"setting":"ISO, MDY"`, `"setting":"4096"`, `"$user\", public, S_`,
		`"setting":"pg_stat_statements, A_`, `"setting":"FIRST 1 (`, `"tool":"pgbackrest"`, `"setting":"localhost, H_`,
		`"setting":"/pgdata/D_`} {
		if !strings.Contains(settings, want) {
			t.Errorf("settings: no %s\n%s", want, settings)
		}
	}
	act := files[base+"data/pg.perf.activity.jsonl"]
	for _, want := range []string{`"application_name":""`, `"query":""`, `"application_name":"psql"`,
		`"user_name":"postgres"`, `"query":"SET work_mem = ?s1"`, `"client_addr":"IP_`} {
		if !strings.Contains(act, want) {
			t.Errorf("activity: no %s\n%s", want, act)
		}
	}
	ic := files[base+"data/pg.inv.ind_columns.jsonl"]
	for _, want := range []string{`"opclass":"varchar_pattern_ops"`, `"collation":"en_US.utf8"`, `"sort_order":"DESC"`,
		`"opclass":"int8_ops"`} {
		if !strings.Contains(ic, want) {
			t.Errorf("ind_columns: no %s\n%s", want, ic)
		}
	}
	for _, w := range rep.Warnings {
		if strings.HasPrefix(w, "PORT (") || strings.HasPrefix(w, "KEY (") {
			t.Errorf("false warning on a PostgreSQL parameter: %s", w)
		}
	}
	tables := files[base+"data/pg.inv.tables.jsonl"]
	if !strings.Contains(tables, `"schema_name":"pg_catalog","table_name":"pg_class"`) {
		t.Errorf("builtin names: %s", tables)
	}

	// карта: точная форма PostgreSQL, тело — как у ORDERS из Oracle (то же имя в другой СУБД клиента)
	k := testKey(t)
	m, err := namemap.Load(mapPath, k.MapKey(), k.ID())
	if err != nil {
		t.Fatal(err)
	}
	ora := pseud.RawBody(k.Pseud(), pseud.NSName, "ORDERS")
	e := m.Entries[ora]
	if e == nil || e.Forms[pseud.Postgres] != "orders" {
		t.Fatalf("orders: map entry %+v", e)
	}
	q := m.Entries[pseud.RawBody(k.Pseud(), pseud.NSName, "q:Order Lines")]
	if q == nil || q.Forms[pseud.Postgres] != "Order Lines" {
		t.Fatalf("\"Order Lines\": map entry %+v", q)
	}
	if !strings.Contains(tables, "T_"+ora) {
		t.Errorf("orders: pseudonym T_%s not in tables", ora)
	}
}

// TestPGNameAcrossDialects — имя, которое уже есть в карте из Oracle, получает в PostgreSQL то же тело и вторую форму.
func TestPGNameAcrossDialects(t *testing.T) {
	k := testKey(t)
	m := namemap.New()
	ora := pseud.New(k.Pseud(), m, "2026-11-24").Name(pseud.NSName, pseud.KindTable, "ORDERS")
	pg := pseud.NewDialect(k.Pseud(), m, "2026-11-24", pseud.Postgres).Name(pseud.NSName, pseud.KindTable,
		pseud.PGNorm("orders"))
	if ora != pg {
		t.Fatalf("oracle %s, postgres %s", ora, pg)
	}
	e := m.Entries[strings.TrimPrefix(ora, "T_")]
	if e.Forms[pseud.Oracle] != "ORDERS" || e.Forms[pseud.Postgres] != "orders" {
		t.Fatalf("forms %v", e.Forms)
	}
	// новая установка с картой из Oracle: запись находится по нормальной форме
	p2 := pseud.NewDialect(k.Pseud(), m, "2026-11-24", pseud.Postgres)
	if p2.Name(pseud.NSName, pseud.KindTable, "ORDERS") != ora || p2.New != 0 {
		t.Fatal("postgres pseud does not reuse the entry")
	}
}

// Поле из словаря СУБД (enum, param_value): совпадение с колонкой клиента — не предупреждение, строгие виды — отказ.
func TestLeakScanStrict(t *testing.T) {
	ls := newLeakScanner(nil, map[string]string{"SHOPDB": "D"}, map[string]string{"PORT": "C", "KEY": "C"}, nil, nil)
	where := func() string { return "f:1:name" }
	ls.ScanStrict("port", where)
	ls.ScanStrict("server.key", where)
	if len(ls.Warn) != 0 || ls.NHits != 0 {
		t.Fatalf("dictionary field: warn %v, hits %d", ls.Warn, ls.NHits)
	}
	ls.ScanStrict("shopdb port", where)
	if ls.NHits != 1 {
		t.Fatalf("strict kind in a dictionary field: hits %d", ls.NHits)
	}
	ls.Scan("key", where)
	if ls.Warn["KEY (C)"] != 1 {
		t.Fatalf("other fields still warn: %v", ls.Warn)
	}
}

// Имена проверок в манифесте (ora.inv.version, data/ora.inv.instance.jsonl) — словарь dbtun: колонка клиента VERSION
// не даёт предупреждения; в других полях манифеста — даёт, строгие виды ищутся везде.
func TestManifestCheckNamesNotLeak(t *testing.T) {
	ls := newLeakScanner(dict.Oracle, map[string]string{"SHOPDB": "D"}, map[string]string{"VERSION": "C", "INSTANCE": "C"}, nil, nil)
	man := []byte(`{"checks": [{"id": "ora.inv.version", "file": "data/ora.inv.instance.jsonl", "status": "ok"}],
		"target": {"note": "version"}, "x": {"checks": [{"id": "shopdb"}]}}`)
	scanJSON(ls, "manifest.json", man)
	if ls.Warn["VERSION (C)"] != 1 || ls.Warn["INSTANCE (C)"] != 0 || ls.NHits != 1 {
		t.Fatalf("warn %v, hits %d", ls.Warn, ls.NHits)
	}
	ls2 := newLeakScanner(dict.Oracle, map[string]string{"SHOPDB": "D"}, nil, nil, nil)
	scanJSON(ls2, "manifest.json", []byte(`{"checks": [{"id": "shopdb.x"}]}`))
	if ls2.NHits != 1 {
		t.Fatalf("strict kind in a check id: hits %d", ls2.NHits)
	}
	// точечный сбор (стенд ora19, 02.12): список проверок задания в params — тоже словарь dbtun, колонки JOB и
	// SQL_BINDS клиента с ним совпадают
	ls3 := newLeakScanner(dict.Oracle, map[string]string{"SHOPDB": "D"}, map[string]string{"JOB": "Y", "SQL_BINDS": "Y"},
		nil, nil)
	scanJSON(ls3, "manifest.json", []byte(`{"params": {"checks": ["ora.job.sql_cursors", "ora.job.sql_binds"],
		"excluded": ["ora.job.sql_ash"], "packs": ["job"], "note": "job"}}`))
	if ls3.Warn["JOB (Y)"] != 1 || ls3.Warn["SQL_BINDS (Y)"] != 0 {
		t.Fatalf("params lists: warn %v", ls3.Warn)
	}
}
