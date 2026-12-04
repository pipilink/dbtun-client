package apply

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeDocker — docker, который выполняет команду exec на этой машине (в каталоге -w) и записывает аргументы;
// fake sqlplus печатает скрипт, указанный после @, и каталог запуска; fake psql — свои аргументы.
func fakeDocker(t *testing.T) (log string) {
	t.Helper()
	bin := t.TempDir()
	log = filepath.Join(bin, "docker.log")
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("docker", `#!/bin/sh
echo "$*" >> "$FAKE_DOCKER_LOG"
[ "$1" = exec ] || exit 9
shift
dir=
while :; do
  case "$1" in
    -i) shift ;;
    -u|-e) shift 2 ;;
    -w) dir=$2; shift 2 ;;
    *) break ;;
  esac
done
shift
if [ -n "$dir" ]; then cd "$dir" || exit 8; fi
exec "$@"
`)
	write("sqlplus", `#!/bin/sh
in=$(cat)
f=$(printf '%s\n' "$in" | sed -n 's/^@"\(.*\)"$/\1/p')
printf '%s\n' "$in" | head -n 4
cat "$f"
echo "PWD=$(pwd)"
`)
	write("psql", `#!/bin/sh
for a in "$@"; do printf '%s\n' "$a"; done
`)
	if err := os.Symlink(filepath.Join(bin, "docker"), filepath.Join(bin, "podman")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_DOCKER_LOG", log)
	t.Setenv("ORACLE_HOME", "")
	return log
}

func cardDir(t *testing.T) (string, string) {
	dir := filepath.Join(t.TempDir(), "c0ffee0001")
	os.MkdirAll(filepath.Join(dir, "auto-20261128T020000"), 0o700)
	os.WriteFile(filepath.Join(dir, "apply.sql"), []byte("prompt applied by dbtun\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "check.sql"), []byte("prompt check\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "old.log"), []byte("journal of an earlier run\n"), 0o600)
	return dir, filepath.Join(dir, "auto-20261128T020000", "apply.log")
}

func TestSQLPlusInContainer(t *testing.T) {
	dlog := fakeDocker(t)
	dir, log := cardDir(t)
	db := DB{DBMS: Oracle, DBID: "42", Container: "APP", Connect: "/ as sysdba",
		Exec: &Exec{Runtime: "docker", Name: "oracle-db", User: "oracle"}}
	code, err := SQLPlus{Home: "/host/oracle", SID: "HOSTSID"}.Run(context.Background(), db, filepath.Join(dir, "apply.sql"), log)
	if err != nil || code != 0 {
		t.Fatalf("code %d, %v", code, err)
	}
	out, _ := os.ReadFile(log)
	if !strings.Contains(string(out), "prompt applied by dbtun") || !strings.Contains(string(out), "PWD=/") ||
		!strings.Contains(string(out), "connect / as sysdba") || !strings.Contains(string(out), `alter session set container = "APP"`) {
		t.Fatalf("journal on the host:\n%s", out)
	}
	calls, _ := os.ReadFile(dlog)
	c := string(calls)
	for _, want := range []string{"exec -u oracle oracle-db mktemp -d /tmp/dbtun-apply.XXXXXX",
		"exec -i -u oracle oracle-db sh -c umask 077 && cat > \"$1\" sh /tmp/dbtun-apply.",
		"exec -i -u oracle -w /tmp/dbtun-apply.", "oracle-db sh -c " + sqlplusInside, "exec -u oracle oracle-db rm -rf /tmp/dbtun-apply."} {
		if !strings.Contains(c, want) {
			t.Fatalf("no %q in docker calls:\n%s", want, c)
		}
	}
	if strings.Contains(c, "old.log") || strings.Contains(c, "auto-2026") || strings.Contains(c, "HOSTSID") {
		t.Fatalf("journals or host environment went into the container:\n%s", c)
	}
	tmp := strings.Fields(strings.SplitN(c, "rm -rf ", 2)[1])[0]
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatalf("%s left behind", tmp)
	}
}

func TestPsqlInContainer(t *testing.T) {
	dlog := fakeDocker(t)
	t.Setenv("PGPASSWORD", "not-in-args")
	dir, log := cardDir(t)
	db := DB{DBMS: Postgres, DBID: "7311234567890123456", Connect: "host=/var/run/postgresql user=postgres", Database: "shop",
		Exec: &Exec{Runtime: "podman", Name: "pg16", User: "postgres"}}
	if code, err := (Psql{Bin: "/host/pg/bin"}).Run(context.Background(), db, filepath.Join(dir, "apply.sql"), log); err != nil || code != 0 {
		t.Fatalf("code %d, %v", code, err)
	}
	out, _ := os.ReadFile(log)
	if !strings.Contains(string(out), "dbname='shop' application_name=dbtun-apply") || !strings.Contains(string(out), "/tmp/dbtun-apply.") {
		t.Fatalf("psql args:\n%s", out)
	}
	calls, _ := os.ReadFile(dlog)
	if !strings.Contains(string(calls), "-e PGPASSWORD pg16 psql") || strings.Contains(string(calls), "not-in-args") {
		t.Fatalf("PGPASSWORD by name only:\n%s", calls)
	}
}

func TestContainerLines(t *testing.T) {
	c, err := Parse([]byte("format dbtun-apply/1\nwindow * 01:00-02:00\ndocker 3630897378:app oracle-db\n" +
		"db 3630897378:APP / as sysdba\npg 7311234567890123456\npodman 7311234567890123456 pg16 pguser\ndb 1 / as sysdba\n"))
	if err != nil {
		t.Fatal(err)
	}
	if e := c.DBs[0].Exec; e == nil || e.Runtime != "docker" || e.Name != "oracle-db" || e.User != "oracle" {
		t.Fatalf("oracle: %+v", e)
	}
	if e := c.DBs[1].Exec; e == nil || e.Runtime != "podman" || e.User != "pguser" {
		t.Fatalf("pg: %+v", e)
	}
	if c.DBs[2].Exec != nil {
		t.Fatal("db 1 is on the host")
	}
	text := string(Render(c, at()))
	if !strings.Contains(text, "docker 3630897378:APP oracle-db oracle") || !strings.Contains(text, "podman 7311234567890123456 pg16 pguser") {
		t.Fatal(text)
	}
	if _, err := Parse([]byte(text)); err != nil {
		t.Fatalf("rendered: %v\n%s", err, text)
	}
	for in, want := range map[string]string{
		"docker 999 oracle-db\n":               "no db or pg line",
		"docker 1 oracle-db\ndocker 1 other\n": "a second container",
		"docker 1 'x y'\n":                     "container name",
		"docker 1\n":                           "docker DBID",
		"docker 1 oracle-db oracle extra\n":    "docker DBID",
	} {
		_, err := Parse([]byte("format dbtun-apply/1\nwindow * 01:00-02:00\ndb 1 / as sysdba\n" + in))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%q: %v", in, err)
		}
	}
}

func TestInitInContainer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "apply.conf")
	res, err := Init(context.Background(), InitOptions{Path: path, DBMS: Oracle, DBID: "42", Container: "APP",
		Windows: []string{"sat 02:00-05:00"}, Exec: &Exec{Runtime: "docker", Name: "oracle-db"},
		Runner: &fakeDB{out: "DBTUN-DBID=42\nDBTUN-CON=APP\n"}, Now: at})
	if err != nil || res.Conf.DBs[0].Exec.User != "oracle" || !strings.Contains(string(res.Text), "docker 42:APP oracle-db oracle") {
		t.Fatalf("%v\n%s", err, res.Text)
	}
	if _, err := Init(context.Background(), InitOptions{Path: path, DBMS: Oracle, DBID: "42", Windows: []string{"sat 02:00-05:00"},
		Exec: &Exec{Runtime: "lxc", Name: "x"}, Now: at}); err == nil || !strings.Contains(err.Error(), "docker or podman") {
		t.Fatalf("lxc: %v", err)
	}
}

// PostgreSQL в контейнере без --connect: роль — POSTGRES_USER контейнера (netbox-docker: роль netbox, роли postgres
// нет), как у коллектора; postgres, пусто или свой --connect — без изменений; странное имя — отказ с подсказкой.
func TestInitPostgresRoleFromContainer(t *testing.T) {
	fakeDocker(t)
	path := filepath.Join(t.TempDir(), "apply.conf")
	o := func(connect string) InitOptions {
		return InitOptions{Path: path, DBMS: Postgres, DBID: "7311234567890123456", Connect: connect,
			Windows: []string{"* 02:00-05:00"}, Exec: &Exec{Runtime: "docker", Name: "netbox-docker-postgres-1"},
			Runner: &fakeDB{out: "DBTUN-DBID=7311234567890123456\n"}, Now: at, DryRun: true}
	}
	t.Setenv("POSTGRES_USER", "netbox")
	db := &fakeDB{out: "DBTUN-DBID=7311234567890123456\n"}
	opt := o("")
	opt.Runner = db
	res, err := Init(context.Background(), opt)
	if err != nil || res.Role != "netbox" || db.got[0].Connect != "user=netbox" ||
		!strings.Contains(string(res.Text), "pg 7311234567890123456 user=netbox\n") {
		t.Fatalf("netbox: %v %+v\n%s", err, db.got, res.Text)
	}
	if res, err := Init(context.Background(), o("user=app host=/run/pg")); err != nil || res.Role != "" ||
		!strings.Contains(string(res.Text), "pg 7311234567890123456 user=app host=/run/pg\n") {
		t.Fatalf("own connect: %v\n%s", err, res.Text)
	}
	for _, u := range []string{"postgres", ""} {
		t.Setenv("POSTGRES_USER", u)
		if res, err := Init(context.Background(), o("")); err != nil || res.Role != "" ||
			!strings.Contains(string(res.Text), "pg 7311234567890123456\n") {
			t.Fatalf("%q: %v\n%s", u, err, res.Text)
		}
	}
	t.Setenv("POSTGRES_USER", "my role")
	if _, err := Init(context.Background(), o("")); err == nil || !strings.Contains(err.Error(), RoleHint) {
		t.Fatalf("bad name: %v", err)
	}
	// dbtun-prep внутри самого контейнера (без --docker): та же переменная из своего окружения; не в контейнере — нет
	t.Setenv("POSTGRES_USER", "netbox")
	in := InContainer
	defer func() { InContainer = in }()
	opt = o("")
	opt.Exec = nil
	InContainer = func() bool { return true }
	if res, err := Init(context.Background(), opt); err != nil || res.Role != "netbox" || res.RoleFrom != "this container" {
		t.Fatalf("inside: %v %+v", err, res)
	}
	InContainer = func() bool { return false }
	if res, err := Init(context.Background(), opt); err != nil || res.Role != "" {
		t.Fatalf("host without --docker: %v %+v", err, res)
	}
	// отказ psql «нет роли» — с подсказкой про --connect
	t.Setenv("POSTGRES_USER", "")
	opt = o("")
	opt.Runner = &fakeDB{code: 2, out: `psql: error: connection to server on socket "/var/run/postgresql/.s.PGSQL.5432" failed: ` +
		`FATAL:  role "postgres" does not exist` + "\n"}
	if _, err := Init(context.Background(), opt); err == nil || !strings.Contains(err.Error(), RoleHint) ||
		!strings.Contains(err.Error(), `role "postgres" does not exist`) {
		t.Fatalf("no role: %v", err)
	}
}
