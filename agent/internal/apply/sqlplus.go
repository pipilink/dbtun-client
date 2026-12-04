package apply

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Runner запускает скрипт в базе и пишет журнал; ошибка — только если запустить не удалось.
type Runner interface {
	Run(ctx context.Context, db DB, script, log string) (exit int, err error)
}

// SQLPlus — sqlplus -s -L /nolog; подключение и скрипт — через стандартный ввод (пароль не попадает в аргументы).
type SQLPlus struct {
	Home     string    // ORACLE_HOME (пусто — sqlplus из PATH)
	SID      string    // ORACLE_SID для '/ as sysdba'
	Password string    // DBTUN_PASSWORD для user@alias
	Echo     io.Writer // ещё и сюда (dbtun-prep run — на экран, как tee); nil — только в журнал
}

// sink — журнал и, если задано, экран.
func sink(log io.Writer, echo io.Writer) io.Writer {
	if echo == nil {
		return log
	}
	return io.MultiWriter(log, echo)
}

// connectLine — как у коллектора: пароль только из переменной, только в часть до @.
func (s SQLPlus) connectLine(conn string) (string, error) {
	if strings.HasPrefix(conn, "/") {
		return "connect " + conn, nil
	}
	user, rest, _ := strings.Cut(conn, "@")
	if s.Password == "" {
		return "", fmt.Errorf("DBTUN_PASSWORD is not set for %s", conn)
	}
	if strings.ContainsAny(s.Password, "\"\n") {
		return "", fmt.Errorf("DBTUN_PASSWORD contains a quote or a newline")
	}
	return fmt.Sprintf("connect %s/\"%s\"@%s", user, s.Password, rest), nil
}

func (s SQLPlus) Run(ctx context.Context, db DB, script, log string) (int, error) {
	line, err := s.connectLine(db.Connect)
	if err != nil {
		return 0, err
	}
	input := func(script string) []byte {
		var in bytes.Buffer
		in.WriteString("whenever sqlerror exit failure\nwhenever oserror exit failure\n")
		in.WriteString(line + "\n")
		if db.Container != "" && strings.HasPrefix(db.Connect, "/ ") {
			fmt.Fprintf(&in, "alter session set container = \"%s\";\n", db.Container)
		}
		fmt.Fprintf(&in, "@\"%s\"\nexit\n", script)
		return in.Bytes()
	}
	if db.Exec != nil { // база в контейнере: скрипт — внутрь, sqlplus — через exec от пользователя базы
		return db.Exec.runInside(ctx, script, log, nil, s.Echo, func(inner string) ([]string, []byte) {
			return []string{"sh", "-c", sqlplusInside}, input(inner)
		})
	}
	bin := "sqlplus"
	env := os.Environ()
	if s.Home != "" {
		bin = filepath.Join(s.Home, "bin", "sqlplus")
		env = append(env, "ORACLE_HOME="+s.Home, "PATH="+filepath.Join(s.Home, "bin")+string(os.PathListSeparator)+
			os.Getenv("PATH"), "LD_LIBRARY_PATH="+filepath.Join(s.Home, "lib"))
	}
	if s.SID != "" {
		env = append(env, "ORACLE_SID="+s.SID)
	}
	out, err := os.OpenFile(log, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	defer out.Close()
	cmd := exec.CommandContext(ctx, bin, "-s", "-L", "/nolog")
	cmd.Dir = filepath.Dir(script)
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(input(script))
	w := sink(out, s.Echo)
	cmd.Stdout, cmd.Stderr = w, w
	err = cmd.Run()
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), nil
	}
	if err != nil {
		return 0, fmt.Errorf("sqlplus: %v (set oracle_home in apply.conf, or ORACLE_HOME and PATH)", err)
	}
	return 0, nil
}

var reCode = regexp.MustCompile(`\b(ORA|SP2|TNS)-(\d{4,5})\b`)

// FirstCode — первый код ошибки в журнале (ORA-, SP2-, TNS-); в сервис уходит только он, без текста журнала.
func FirstCode(log string) string {
	data, err := os.ReadFile(log)
	if err != nil {
		return ""
	}
	m := reCode.FindSubmatch(data)
	if m == nil {
		return ""
	}
	return string(m[1]) + "-" + string(m[2])
}

// Guard — код предохранителя карточки: ORA-20000…20999 (raise_application_error в скриптах dbtun Oracle) или
// STOP-20000…20999 (RAISE EXCEPTION 'STOP 200NN' в скриптах PostgreSQL).
func Guard(code string) bool {
	for _, pfx := range []string{"ORA-", "STOP-"} {
		if strings.HasPrefix(code, pfx) {
			n, err := strconv.Atoi(strings.TrimPrefix(code, pfx))
			return err == nil && n >= 20000 && n <= 20999
		}
	}
	return false
}
