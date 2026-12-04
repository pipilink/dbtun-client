package apply

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pipilink/dbtun/agent/internal/reveal"
)

// scripted — запуск скрипта по таблице: имя скрипта → код выхода и текст журнала.
type scripted struct {
	exits map[string]int
	logs  map[string]string
	ran   []string
	db    DB
}

func (s *scripted) Run(_ context.Context, db DB, script, log string) (int, error) {
	n := filepath.Base(script)
	s.ran, s.db = append(s.ran, n), db
	os.WriteFile(log, []byte(s.logs[n]), 0o600)
	return s.exits[n], nil
}

func manualDir(t *testing.T, check bool) string {
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "apply.sql"), []byte("select 1 from dual;\n"), 0o600)
	if check {
		os.WriteFile(filepath.Join(d, "check.sql"), []byte("select 2 from dual;\n"), 0o600)
	}
	return d
}

func TestRunManual(t *testing.T) {
	info := reveal.Info{Card: "c0ffee0001", Template: "stats_gather", Snapshot: "0123456789abcdef", RunID: "r1",
		KeyID: "k1", SHA256: strings.Repeat("ab", 32)}
	clock := time.Date(2026, 11, 30, 7, 5, 12, 0, time.UTC)
	now := func() time.Time { clock = clock.Add(time.Second); return clock }

	// check.sql и apply.sql прошли — applied; время применения — начало apply.sql
	r := &scripted{}
	dir := manualDir(t, true)
	var steps []string
	got := RunManual(context.Background(), ManualOptions{Dir: dir, Info: info, DB: DB{DBMS: Oracle,
		Connect: "/ as sysdba"}, Runner: r, Now: now, Step: func(s, _ string) { steps = append(steps, s) }})
	if got.Status != Applied || strings.Join(r.ran, ",") != "check.sql,apply.sql" || got.Started == "" ||
		got.Card != info.Card || got.Snapshot != info.Snapshot || got.SHA256 != info.SHA256 ||
		strings.Join(steps, ",") != "check,apply" {
		t.Fatalf("applied: %+v ran %v steps %v", got, r.ran, steps)
	}
	if _, err := os.Stat(filepath.Join(got.Logs, "apply.log")); err != nil || !strings.HasPrefix(got.Logs, dir) {
		t.Fatalf("logs: %v %s", err, got.Logs)
	}

	// без check.sql — только apply.sql
	r = &scripted{}
	if got := RunManual(context.Background(), ManualOptions{Dir: manualDir(t, false), Info: info, DB: DB{DBMS: Oracle},
		Runner: r, Now: now}); got.Status != Applied || strings.Join(r.ran, ",") != "apply.sql" {
		t.Fatalf("no check: %+v %v", got, r.ran)
	}

	// предохранитель в check.sql — стоп, apply.sql не запускался, времени применения нет
	r = &scripted{exits: map[string]int{"check.sql": 1}, logs: map[string]string{"check.sql": "ORA-20047: guard\n"}}
	got = RunManual(context.Background(), ManualOptions{Dir: manualDir(t, true), Info: info, DB: DB{DBMS: Oracle},
		Runner: r, Now: now})
	if got.Status != Stopped || got.Step != "check" || got.Code != "ORA-20047" || got.Started != "" ||
		len(r.ran) != 1 {
		t.Fatalf("guard: %+v %v", got, r.ran)
	}
	// ошибка apply.sql у PostgreSQL — failed с SQLSTATE
	r = &scripted{exits: map[string]int{"apply.sql": 3}, logs: map[string]string{"apply.sql": "ERROR:  42P01: x\n"}}
	got = RunManual(context.Background(), ManualOptions{Dir: manualDir(t, false), Info: info, DB: DB{DBMS: Postgres},
		Runner: r, Now: now})
	if got.Status != Failed || got.Step != "apply" || got.Code != "PG-42P01" {
		t.Fatalf("pg failed: %+v", got)
	}
}

func TestRunsJournal(t *testing.T) {
	path := filepath.Join(t.TempDir(), RunsFile)
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	runs := []ManualRun{
		{Card: "a", KeyID: "k1", Status: Applied, Started: "2026-11-29T10:00:00Z"},
		{Card: "a", KeyID: "k1", Status: Applied, Started: "2026-11-30T10:00:00Z"}, // тот же — последний
		{Card: "b", KeyID: "k1", Status: Stopped, Started: ""},                     // не применена
		{Card: "c", KeyID: "k2", Status: Applied, Started: "2026-11-30T10:00:00Z"}, // другой ключ
		{Card: "d", KeyID: "k1", Status: Applied, Started: "2026-11-30T09:00:00Z", Reported: true},
		{Card: "e", KeyID: "k1", Status: Applied, Started: "2026-07-01T09:00:00Z"}, // старше 90 дней
	}
	if err := SaveRuns(path, runs); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	back, err := LoadRuns(path)
	if err != nil || len(back) != len(runs) {
		t.Fatalf("load: %v %d", err, len(back))
	}
	p := Pending(back, "k1", now)
	if len(p) != 1 || p[0].Card != "a" || p[0].Started != "2026-11-30T10:00:00Z" {
		t.Fatalf("pending: %+v", p)
	}
	Delivered(back, p, "snapshot")
	if len(Pending(back, "k1", now)) != 0 || !back[1].Reported || back[1].Via != "snapshot" || back[0].Reported {
		t.Fatalf("delivered: %+v", back)
	}
	if none, err := LoadRuns(filepath.Join(t.TempDir(), "none.json")); err != nil || none != nil {
		t.Fatalf("missing file: %v %v", err, none)
	}
}

func TestManualDB(t *testing.T) {
	c, err := Parse([]byte("format dbtun-apply/1\nwindow * 01:00-02:00\ndb 1234567890:APP sys@//h:1521/APP as sysdba\n" +
		"pg 7312345678901234567 host=/var/run/postgresql\ndocker 7312345678901234567 pg16\n"))
	if err != nil {
		t.Fatal(err)
	}
	// по умолчанию — как next: у reveal
	if db, from, err := ManualDB(nil, Oracle, "1", "", "", nil); err != nil || db.Connect != "/ as sysdba" ||
		from != "default" {
		t.Fatalf("default: %+v %s %v", db, from, err)
	}
	// строка apply.conf этой базы (PDB — по карте), PostgreSQL — с контейнером
	if db, from, _ := ManualDB(c, Oracle, "1234567890", "app", "", nil); from != "conf" ||
		db.Connect != "sys@//h:1521/APP as sysdba" {
		t.Fatalf("conf: %+v %s", db, from)
	}
	if db, from, _ := ManualDB(c, Postgres, "7312345678901234567", "", "", nil); from != "conf" || db.Exec == nil ||
		db.Exec.Name != "pg16" {
		t.Fatalf("conf pg: %+v %s", db, from)
	}
	// ключи поверх; пароль в строке и dbname — отказ; пользователь контейнера по умолчанию — по СУБД
	if db, from, _ := ManualDB(c, Oracle, "1234567890", "APP", "", &Exec{Runtime: "docker", Name: "ora19"}); from !=
		"flags" || db.Exec.User != "oracle" {
		t.Fatalf("flags: %+v %s", db, from)
	}
	for _, bad := range [][2]string{{Oracle, "sys/secret@ORCL"}, {Postgres, "dbname=x"}, {Postgres, "password=x"}} {
		if _, _, err := ManualDB(nil, bad[0], "1", "", bad[1], nil); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
}

// dbtun-prep run --rollback: только rollback.sql, журнал rollback-<время>/, итог rolled_back; в журнале запусков откат
// после применения уходит со снимком вслед за применением (сервис отмечает сначала применение, потом откат).
func TestRunManualRollbackAndPending(t *testing.T) {
	info := reveal.Info{Card: "c0ffee0002", Template: "index_create_guarded", KeyID: "k1", SHA256: strings.Repeat("cd", 32)}
	clock := time.Date(2026, 12, 2, 7, 0, 0, 0, time.UTC)
	now := func() time.Time { clock = clock.Add(time.Second); return clock }
	dir := manualDir(t, true)
	os.WriteFile(filepath.Join(dir, "rollback.sql"), []byte("select 3 from dual;\n"), 0o600)
	r := &scripted{}
	got := RunManual(context.Background(), ManualOptions{Dir: dir, Info: info, DB: DB{DBMS: Oracle}, Runner: r, Now: now,
		Rollback: true})
	if got.Status != RolledBack || strings.Join(r.ran, ",") != "rollback.sql" || got.Step != "rollback" ||
		got.Started == "" || !strings.Contains(filepath.Base(got.Logs), "rollback-") {
		t.Fatalf("rollback: %+v ran %v", got, r.ran)
	}
	r = &scripted{exits: map[string]int{"rollback.sql": 1}, logs: map[string]string{"rollback.sql": "ORA-20040: guard\n"}}
	if got := RunManual(context.Background(), ManualOptions{Dir: dir, Info: info, DB: DB{DBMS: Oracle}, Runner: r,
		Now: now, Rollback: true}); got.Status != Stopped || got.Code != "ORA-20040" {
		t.Fatalf("rollback guard: %+v", got)
	}

	n := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	runs := []ManualRun{
		{Card: "a", KeyID: "k1", Status: Applied, Started: "2026-12-02T08:00:00Z"},
		{Card: "a", KeyID: "k1", Status: RolledBack, Started: "2026-12-02T09:00:00Z"},
		{Card: "b", KeyID: "k1", Status: Applied, Started: "2026-12-01T08:00:00Z", Reported: true},
		{Card: "b", KeyID: "k1", Status: RolledBack, Started: "2026-12-02T10:00:00Z"},
		{Card: "c", KeyID: "k1", Status: RolledBack, Started: "2026-12-02T07:00:00Z"},
		{Card: "c", KeyID: "k1", Status: Applied, Started: "2026-12-02T11:00:00Z"}, // применили снова после отката
	}
	var got2 []string
	for _, p := range Pending(runs, "k1", n) {
		got2 = append(got2, p.Card+":"+p.Status)
	}
	if strings.Join(got2, ",") != "a:applied,a:rolled_back,b:rolled_back,c:applied" {
		t.Fatalf("pending: %v", got2)
	}
}
