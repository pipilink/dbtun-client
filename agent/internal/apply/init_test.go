package apply

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeDB — вместо sqlplus и psql: пишет в журнал, что «ответила» база, и запоминает, куда подключались.
type fakeDB struct {
	out  string
	code int
	got  []DB
}

func (f *fakeDB) Run(_ context.Context, db DB, script, log string) (int, error) {
	f.got = append(f.got, db)
	q, _ := os.ReadFile(script)
	if !strings.Contains(string(q), "DBTUN-DBID=") {
		panic("probe without the DBID marker")
	}
	return f.code, os.WriteFile(log, []byte(f.out), 0o600)
}

var at = func() time.Time { return time.Date(2026, 11, 27, 18, 0, 0, 0, time.Local) }

func TestInitWritesMergesReplaces(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".dbtun", "apply.conf")
	db := &fakeDB{out: "DBTUN-DBID=3630897378\nDBTUN-CON=APP\n"}
	res, err := Init(context.Background(), InitOptions{Path: path, DBMS: Oracle, DBID: "3630897378", Container: "app",
		Windows: []string{"sat,sun 02:00-05:00", "* 01:00-01:30"}, Templates: []string{"index_create_guarded"},
		OracleHome: "/u01/app/oracle/product/19c", OracleSID: "ORCLCDB", Runner: db, Now: at})
	if err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0o600 || res.Previous != "" || res.Replaced {
		t.Fatalf("mode %o, previous %q, replaced %v", st.Mode().Perm(), res.Previous, res.Replaced)
	}
	if res.Checked != "DBID 3630897378, PDB APP" || db.got[0].Container != "APP" || db.got[0].Connect != "/ as sysdba" {
		t.Fatalf("checked %q, probe %+v", res.Checked, db.got[0])
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Windows) != 2 || c.Templates[0] != "index_create_guarded" || c.Find("3630897378", "app") == nil ||
		c.OracleHome != "/u01/app/oracle/product/19c" || c.OracleSID != "ORCLCDB" {
		t.Fatalf("conf %+v", c)
	}

	// другая база того же сервера: её строка добавляется, окна и шаблоны — новые для всех, прежний файл — в .prev
	db2 := &fakeDB{out: "DBTUN-DBID=1111\n"}
	res, err = Init(context.Background(), InitOptions{Path: path, DBMS: Oracle, DBID: "1111", Connect: "/@hr",
		Windows: []string{"mon-fri 22:00-23:30"}, Runner: db2, Now: at})
	if err != nil {
		t.Fatal(err)
	}
	c, _ = Load(path)
	if len(c.DBs) != 2 || len(c.Windows) != 1 || len(c.Templates) != len(Eligible) || c.Find("1111", "") == nil ||
		c.OracleSID != "ORCLCDB" || res.Previous != path+".prev" {
		t.Fatalf("merged conf %+v, previous %q", c, res.Previous)
	}
	if !strings.Contains(string(res.Text), "# no templates line: every template allowed") {
		t.Fatalf("text:\n%s", res.Text)
	}

	// та же база ещё раз — строка заменяется, а не дублируется
	res, err = Init(context.Background(), InitOptions{Path: path, DBMS: Oracle, DBID: "3630897378", Container: "APP",
		Connect: "/ as sysdba", Windows: []string{"* 03:00-04:00"}, Runner: db, Now: at})
	if err != nil || !res.Replaced {
		t.Fatalf("replace: %v %v", err, res)
	}
	c, _ = Load(path)
	if len(c.DBs) != 2 {
		t.Fatalf("dbs %+v", c.DBs)
	}
}

func TestInitRefuses(t *testing.T) {
	dir := t.TempDir()
	ok := []string{"sat 02:00-05:00"}
	for name, o := range map[string]InitOptions{
		"another database": {DBMS: Oracle, DBID: "42", Windows: ok, Runner: &fakeDB{out: "DBTUN-DBID=43\n"}},
		"container":        {DBMS: Oracle, DBID: "42", Container: "APP", Windows: ok, Runner: &fakeDB{out: "DBTUN-DBID=42\nDBTUN-CON=CDB$ROOT\n"}},
		"could not connect": {DBMS: Oracle, DBID: "42", Windows: ok,
			Runner: &fakeDB{out: "ORA-01017: invalid username/password\n", code: 1}},
		"is not for oracle": {DBMS: Oracle, DBID: "42", Windows: ok, Templates: []string{"pg_index_create"}},
		"cannot be applied": {DBMS: Oracle, DBID: "42", Windows: ok, Templates: []string{"index_drop"}},
		"HH:MM-HH:MM":       {DBMS: Oracle, DBID: "42", Windows: []string{"sat 2-5"}},
		"no window":         {DBMS: Oracle, DBID: "42"},
		"password in the":   {DBMS: Oracle, DBID: "42", Windows: ok, Connect: "system/secret@db"},
		"no dbname":         {DBMS: Postgres, DBID: "7311234567890123456", Windows: ok, Connect: "dbname=x"},
		"digits":            {DBMS: Postgres, DBID: "D_ABC", Windows: ok},
	} {
		o.Path = filepath.Join(dir, name, "apply.conf")
		if _, err := Init(context.Background(), o); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := os.Stat(o.Path); err == nil {
			t.Errorf("%s: file written after a refusal", name)
		}
	}
	// файл, в который может писать группа, — не трогаем
	bad := filepath.Join(dir, "bad.conf")
	os.WriteFile(bad, []byte("format dbtun-apply/1\nwindow * 01:00-02:00\ndb 1 / as sysdba\n"), 0o664)
	os.Chmod(bad, 0o664)
	if _, err := Init(context.Background(), InitOptions{Path: bad, DBMS: Oracle, DBID: "42", Windows: ok}); err == nil ||
		!strings.Contains(err.Error(), "fix or remove") {
		t.Errorf("group-writable file: %v", err)
	}
}

func TestInitPostgresDryRunRoot(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "apply.conf")
	db := &fakeDB{out: " ?column? \n DBTUN-DBID=7311234567890123456\n(1 row)\n"}
	res, err := Init(context.Background(), InitOptions{Path: path, DBMS: Postgres, DBID: "7311234567890123456",
		Connect: "host=/var/run/postgresql user=postgres", Windows: []string{"* 01:00-04:00"},
		Templates: []string{"pg_index_create", "pg_vacuum_table"}, PGBin: "/usr/lib/postgresql/16/bin", Runner: db,
		Now: at, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("dry-run wrote the file")
	}
	if db.got[0].Database != "postgres" || res.Checked != "system identifier 7311234567890123456" {
		t.Fatalf("probe %+v, checked %q", db.got[0], res.Checked)
	}
	c, err := Parse(res.Text)
	if err != nil || c.FindPG("7311234567890123456") == nil || c.PGBin != "/usr/lib/postgresql/16/bin" {
		t.Fatalf("conf %+v %v\n%s", c, err, res.Text)
	}
	// весь CDB: в файле без PDB, проверка — без контейнера
	res, err = Init(context.Background(), InitOptions{Path: path, DBMS: Oracle, DBID: "42", Container: "CDB$ROOT",
		Windows: []string{"* 01:00-02:00"}, Runner: &fakeDB{out: "DBTUN-DBID=42\n"}, Now: at})
	if err != nil || !strings.Contains(string(res.Text), "db 42 / as sysdba\n") {
		t.Fatalf("root: %v\n%s", err, res.Text)
	}
}

func TestTimezoneWindows(t *testing.T) {
	c, err := Parse([]byte("format dbtun-apply/1\ntimezone Asia/Novosibirsk\nwindow sat,sun 02:00-05:00\ndb 42 / as sysdba\n"))
	if err != nil {
		t.Fatal(err)
	}
	fri := time.Date(2026, 11, 27, 13, 35, 0, 0, time.UTC) // пт 20:35 по Новосибирску
	if _, _, open := c.Active(fri); open {
		t.Fatal("window open on Friday evening")
	}
	sat := time.Date(2026, 11, 27, 19, 30, 0, 0, time.UTC) // в UTC пятница, по Новосибирску — сб 02:30
	s, e, open := c.Active(sat)
	if !open || s.Format("Mon 15:04 MST") != "Sat 02:00 +07" || e.Format("15:04") != "05:00" {
		t.Fatalf("Saturday 02:30 in Novosibirsk: open=%v %v %v", open, s, e)
	}
	next := c.Next(fri)
	if !next.Equal(time.Date(2026, 11, 27, 19, 0, 0, 0, time.UTC)) {
		t.Fatalf("next window %v, want Sat 02:00 +07 = Fri 19:00 UTC", next)
	}
	if _, err := Parse([]byte("format dbtun-apply/1\ntimezone Новосибирск\nwindow * 01:00-02:00\ndb 1 / as sysdba\n")); err == nil ||
		!strings.Contains(err.Error(), "unknown") {
		t.Fatalf("bad zone: %v", err)
	}
}

func TestInitTimezone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "apply.conf")
	base := InitOptions{Path: path, DBMS: Oracle, DBID: "42", Windows: []string{"sat,sun 02:00-05:00"}, Now: at}
	o := base
	o.TZ = "Asia/Novosibirsk"
	res, err := Init(context.Background(), o)
	if err != nil || !strings.Contains(string(res.Text), "timezone Asia/Novosibirsk\n") {
		t.Fatalf("%v\n%s", err, res.Text)
	}
	res, err = Init(context.Background(), base) // без --tz — пояс файла остаётся
	if err != nil || res.Conf.TZ != "Asia/Novosibirsk" {
		t.Fatalf("kept zone: %v %q", err, res.Conf.TZ)
	}
	o.TZ = "Mars/Olympus"
	if _, err := Init(context.Background(), o); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("bad zone: %v", err)
	}
	empty := filepath.Join(t.TempDir(), "apply.conf")
	res, err = Init(context.Background(), InitOptions{Path: empty, DBMS: Oracle, DBID: "42", Windows: []string{"* 01:00-02:00"}, Now: at})
	if err != nil || !strings.Contains(string(res.Text), "# no timezone line: windows follow this server's clock") {
		t.Fatalf("%v\n%s", err, res.Text)
	}
}
