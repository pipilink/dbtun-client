package apply

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// Psql — psql -X -q -v ON_ERROR_STOP=1 -d '<строка apply.conf> dbname=<база карточки>' -f скрипт; пароль — только
// ~/.pgpass или PGPASSWORD (окружение), в аргументы не попадает.
type Psql struct {
	Bin  string    // каталог с psql (пусто — psql из PATH)
	Echo io.Writer // ещё и сюда (dbtun-prep run — на экран); nil — только в журнал
}

// libpqQuote — значение для строки подключения libpq: в '…', \ и ' экранированы.
func libpqQuote(v string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(v) + "'"
}

func (p Psql) Run(ctx context.Context, db DB, script, log string) (int, error) {
	if db.Database == "" {
		return 0, fmt.Errorf("the card names no database to run psql in")
	}
	conn := strings.TrimSpace(db.Connect + " dbname=" + libpqQuote(db.Database) + " application_name=dbtun-apply")
	if db.Exec != nil { // кластер в контейнере: psql — через exec от пользователя базы, пароль — PGPASSWORD по имени
		return db.Exec.runInside(ctx, script, log, []string{"PGPASSWORD"}, p.Echo, func(inner string) ([]string, []byte) {
			return []string{"psql", "-X", "-q", "-v", "ON_ERROR_STOP=1", "-d", conn, "-f", inner}, nil
		})
	}
	bin := "psql"
	env := os.Environ()
	if p.Bin != "" {
		bin = filepath.Join(p.Bin, "psql")
		env = append(env, "PATH="+p.Bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	out, err := os.OpenFile(log, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	defer out.Close()
	cmd := exec.CommandContext(ctx, bin, "-X", "-q", "-v", "ON_ERROR_STOP=1", "-d", conn, "-f", script)
	cmd.Dir = filepath.Dir(script)
	cmd.Env = env
	w := sink(out, p.Echo)
	cmd.Stdout, cmd.Stderr = w, w
	err = cmd.Run()
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), nil
	}
	if err != nil {
		return 0, fmt.Errorf("psql: %v (set pg_bin in apply.conf, or PATH)", err)
	}
	return 0, nil
}

// Runners — запуск по СУБД строки подключения: sqlplus для Oracle, psql для PostgreSQL.
type Runners struct {
	Oracle   Runner
	Postgres Runner
}

func (r Runners) Run(ctx context.Context, db DB, script, log string) (int, error) {
	if db.DBMS == Postgres {
		return r.Postgres.Run(ctx, db, script, log)
	}
	return r.Oracle.Run(ctx, db, script, log)
}

var (
	rePGStop  = regexp.MustCompile(`ERROR:\s+(?:[0-9A-Z]{5}:\s+)?STOP (2\d{4})\b`)
	rePGState = regexp.MustCompile(`(?:ERROR|FATAL|PANIC):\s+([0-9A-Z]{5}):`)
)

// FirstCodePG — код первой ошибки в журнале psql: предохранитель карточки (RAISE EXCEPTION 'STOP 200NN: …') —
// STOP-200NN, иначе SQLSTATE (VERBOSITY verbose) — PG-XXXXX; ошибка подключения psql без кода — пусто.
func FirstCodePG(log string) string {
	data, err := os.ReadFile(log)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if m := rePGStop.FindStringSubmatch(line); m != nil {
			return "STOP-" + m[1]
		}
		if m := rePGState.FindStringSubmatch(line); m != nil {
			return "PG-" + m[1]
		}
	}
	return ""
}
