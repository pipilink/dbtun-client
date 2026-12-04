package pull

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pipilink/dbtun/agent/internal/pseud"
	"github.com/pipilink/dbtun/agent/internal/reveal"
)

func jobDoc(id, snap string) json.RawMessage {
	return json.RawMessage(`{"format": "dbtun-job/1", "job_id": "` + id + `", "collector_min": "0.1.24",
		"kind": "targeted", "baseline_run": null, "snapshot": "` + snap + `", "created_at": "2026-12-01T10:00:00Z",
		"checks": [{"id": "ora.job.sql_cursors", "params": {"sql_ids": ["29dyx0dp9g3sj", "61v8210zc97w9"]}},
		           {"id": "ora.job.sql_binds", "params": {"sql_ids": ["29dyx0dp9g3sj"]}}]}`)
}

func jobItem(id, snap, dbid, container string) JobItem {
	it := JobItem{Job: jobDoc(id, "aaaaaaaaaaaaaaaa"), Snapshot: snap}
	it.Target.DBMS, it.Target.DBID, it.Target.Container = "oracle", dbid, container
	return it
}

// Задания своей базы — в каталог с настоящими DBID и PDB; чужая база, собранное, не по форме — мимо; задание, которого
// сервис больше не выдаёт, — удалено.
func TestSyncJobs(t *testing.T) {
	f := fixture(t)
	pdb := pseud.New(f.k.Pseud(), f.m, "2026-11-20").Name(pseud.NSName, pseud.KindDB, "APP")
	doc := &JobDoc{Jobs: []JobItem{
		jobItem("j-000000000000000a", "aaaaaaaaaaaaaaaa", f.dbid, pdb),
		jobItem("j-000000000000000b", "aaaaaaaaaaaaaaaa", f.other, ""),
		jobItem("j-000000000000000c", "aaaaaaaaaaaaaaaa", f.dbid, ""),
		jobItem("j-000000000000000d", "bbbbbbbbbbbbbbbb", f.dbid, ""), // снимок в списке и в задании разный
	}}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, DoneDir), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(dir, DoneDir, "j-000000000000000c.json"), filepath.Join(dir, "j-00000000000000ee.json")} {
		if err := os.WriteFile(p, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	o := opts(f, "", dir)
	res, err := syncJobs(doc, o, dir)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]JobStatus{}
	for _, r := range res {
		got[r.ID] = r.Status
	}
	want := map[string]JobStatus{"j-000000000000000a": JobNew, "j-000000000000000b": JobOther,
		"j-000000000000000c": JobDone, "j-000000000000000d": JobRefused, "j-00000000000000ee": JobGone}
	for id, st := range want {
		if got[id] != st {
			t.Errorf("%s: %s, want %s (%v)", id, got[id], st, got)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "j-00000000000000ee.json")); !os.IsNotExist(err) {
		t.Error("a job the service no longer gives stays")
	}
	path := filepath.Join(dir, "j-000000000000000a.json")
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("job file: %v %v", st, err)
	}
	var job map[string]any
	data, _ := os.ReadFile(path)
	if err := json.Unmarshal(data, &job); err != nil {
		t.Fatal(err)
	}
	db, _ := job["db"].(map[string]any)
	if db["dbid"] != "1234567890" || db["container"] != "APP" {
		t.Errorf("db block: %v", db)
	}
	if job["collector_min"] != JobCollectorMin || job["baseline_run"] != nil || len(job["checks"].([]any)) != 2 {
		t.Errorf("job: %v", job)
	}
	for _, r := range res {
		if r.ID == "j-000000000000000a" && (r.SQLIDs != 2 || r.DB != "DBID 1234567890, container APP") {
			t.Errorf("outcome: %+v", r)
		}
	}
	// второй забор — то же самое; dry-run ничего не пишет и не удаляет
	res, _ = syncJobs(doc, o, dir)
	for _, r := range res {
		if r.ID == "j-000000000000000a" && r.Status != JobSame {
			t.Errorf("second sync: %s", r.Status)
		}
	}
	dry := o
	dry.DryRun = true
	if err := os.WriteFile(filepath.Join(dir, "j-00000000000000ff.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _ = syncJobs(&JobDoc{}, dry, dir)
	if _, err := os.Stat(filepath.Join(dir, "j-00000000000000ff.json")); err != nil {
		t.Error("dry run removed a job")
	}
	// задание от сервиса с блоком db — отказ: базу называет только этот сервер
	bad := jobItem("j-0000000000000001", "aaaaaaaaaaaaaaaa", f.dbid, "")
	bad.Job = json.RawMessage(`{"format": "dbtun-job/1", "job_id": "j-0000000000000001", "collector_min": "0.1.24",
		"snapshot": "aaaaaaaaaaaaaaaa", "db": {"dbid": "1"}, "checks": [{"id": "x"}]}`)
	res, _ = syncJobs(&JobDoc{Jobs: []JobItem{bad}}, o, dir)
	if len(res) == 0 || res[0].Status != JobRefused {
		t.Errorf("db from the service: %+v", res)
	}
}

// Забор по сети: GET /api/pull/jobs?key_id=… с ключом загрузки.
func TestSyncJobsHTTP(t *testing.T) {
	f := fixture(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/pull/jobs" || r.URL.Query().Get("key_id") != f.k.ID() ||
			r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, `{"detail": "no"}`, http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(JobDoc{KeyID: f.k.ID(), Jobs: []JobItem{jobItem("j-000000000000000a",
			"aaaaaaaaaaaaaaaa", f.dbid, "")}})
	}))
	defer srv.Close()
	dir := t.TempDir()
	res, err := SyncJobs(context.Background(), opts(f, srv.URL, dir), dir)
	if err != nil || len(res) != 1 || res[0].Status != JobNew {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "j-000000000000000a.json")); err != nil {
		t.Fatal(err)
	}
}

// Задание PostgreSQL: колонка условия «схема.таблица.колонка» псевдонимами — настоящими именами по карте (как в
// базе: обычные имена — нижним регистром); queryid не трогается; имя не по правилам коллектора — отказ.
func TestRevealJobPostgres(t *testing.T) {
	f := fixture(t)
	p := pseud.NewDialect(f.k.Pseud(), f.m, "2026-11-24", pseud.Postgres)
	col := p.Name(pseud.NSName, pseud.KindSchema, pseud.PGNorm("shop")) + "." + p.Name(pseud.NSName, pseud.KindTable, pseud.PGNorm("customers")) +
		"." + p.Name(pseud.NSName, pseud.KindUnknown, pseud.PGNorm("name"))
	odd := p.Name(pseud.NSName, pseud.KindSchema, pseud.PGNorm("shop")) + "." + p.Name(pseud.NSName, pseud.KindTable, pseud.PGNorm("Заказы")) +
		"." + p.Name(pseud.NSName, pseud.KindUnknown, pseud.PGNorm("id"))
	mk := func(c string) map[string]any {
		var job map[string]any
		_ = json.Unmarshal([]byte(`{"format": "dbtun-job/1", "job_id": "j-00000000000000a1", "checks": [
			{"id": "pg.job.statements", "params": {"queryids": ["-2621159400721472257"]}},
			{"id": "pg.job.column_stats", "params": {"columns": ["`+c+`"]}}]}`), &job)
		return job
	}
	job := mk(col)
	if JobDBMS(job) != pseud.Postgres {
		t.Fatal("dbms by the checks")
	}
	n, err := RevealJob(job, reveal.NewFor(f.k, f.m, pseud.Postgres))
	if err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	checks := job["checks"].([]any)
	got := checks[1].(map[string]any)["params"].(map[string]any)["columns"].([]any)[0]
	if got != "shop.customers.name" {
		t.Errorf("revealed: %v", got)
	}
	if q := checks[0].(map[string]any)["params"].(map[string]any)["queryids"].([]any)[0]; q != "-2621159400721472257" {
		t.Errorf("queryid changed: %v", q)
	}
	if _, err := RevealJob(mk(odd), reveal.NewFor(f.k, f.m, pseud.Postgres)); err == nil || !strings.Contains(err.Error(), "not plain") {
		t.Errorf("non-plain name: %v", err)
	}
}
