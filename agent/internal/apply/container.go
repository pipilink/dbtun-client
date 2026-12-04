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
	"strings"
)

// Exec — база в контейнере (строка docker или podman в apply.conf): dbtun-prep, ключ и карта имён — на хосте, скрипт
// выполняется внутри контейнера от пользователя базы, как у коллектора с --docker.
type Exec struct {
	Runtime string // docker или podman
	Name    string // имя или id контейнера
	User    string // пользователь базы в контейнере (oracle, postgres)
}

var (
	reCtrName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	reCtrUser = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,31}$`)
)

// Runtimes — чем запускать: строки apply.conf и ключи apply init.
var Runtimes = []string{"docker", "podman"}

func (e *Exec) check() error {
	if e.Runtime != "docker" && e.Runtime != "podman" {
		return fmt.Errorf("container runtime %q: docker or podman", e.Runtime)
	}
	if !reCtrName.MatchString(e.Name) {
		return fmt.Errorf("container name %q: letters, digits, '_', '.', '-'", e.Name)
	}
	if !reCtrUser.MatchString(e.User) {
		return fmt.Errorf("container user %q: an OS user name", e.User)
	}
	return nil
}

// cmd — runtime exec [-i] -u <user> [-w dir] [-e VAR…] <контейнер> argv…; переменные — по имени (значение runtime
// берёт из окружения, в аргументах его не видно).
func (e *Exec) cmd(ctx context.Context, stdin bool, dir string, vars []string, argv ...string) *exec.Cmd {
	a := []string{"exec"}
	if stdin {
		a = append(a, "-i")
	}
	a = append(a, "-u", e.User)
	if dir != "" {
		a = append(a, "-w", dir)
	}
	for _, v := range vars {
		if _, ok := os.LookupEnv(v); ok {
			a = append(a, "-e", v)
		}
	}
	a = append(a, e.Name)
	return exec.CommandContext(ctx, e.Runtime, append(a, argv...)...)
}

func (e *Exec) run(ctx context.Context, stdin []byte, argv ...string) (string, error) {
	c := e.cmd(ctx, stdin != nil, "", nil, argv...)
	if stdin != nil {
		c.Stdin = bytes.NewReader(stdin)
	}
	out, err := c.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if _, nf := err.(*exec.Error); nf {
			msg = fmt.Sprintf("%v (is %s installed and in PATH of this user and of cron?)", err, e.Runtime)
		}
		return "", fmt.Errorf("%s exec %s: %s", e.Runtime, e.Name, firstLine(msg, err))
	}
	return strings.TrimSpace(string(out)), nil
}

// Env — переменная окружения контейнера (docker exec … printenv), как её видит пользователь базы; нет — "".
// POSTGRES_USER официального образа postgres — роль, с которой создан кластер (роли postgres там может не быть).
func (e *Exec) Env(ctx context.Context, name string) string {
	out, err := e.run(ctx, nil, "printenv", name)
	if err != nil {
		return ""
	}
	l, _, _ := strings.Cut(out, "\n")
	return strings.TrimSpace(l)
}

func firstLine(s string, err error) string {
	if s == "" {
		return err.Error()
	}
	l, _, _ := strings.Cut(s, "\n")
	return l
}

// stage — файлы каталога скрипта во временный каталог контейнера, созданный пользователем базы; файлы идут через
// стандартный ввод (docker cp создал бы их от root, и пользователь базы мог бы их не прочитать). Подкаталоги
// (журналы прошлых попыток) не копируются. Возвращает путь скрипта внутри и уборку.
func (e *Exec) stage(ctx context.Context, script string) (string, func(), error) {
	tmp, err := e.run(ctx, nil, "mktemp", "-d", "/tmp/dbtun-apply.XXXXXX")
	if err != nil {
		return "", nil, err
	}
	if !strings.HasPrefix(tmp, "/tmp/dbtun-apply.") || strings.ContainsAny(tmp, " \n'\"") {
		return "", nil, fmt.Errorf("%s exec %s: mktemp returned %q", e.Runtime, e.Name, tmp)
	}
	clean := func() { _, _ = e.run(context.Background(), nil, "rm", "-rf", tmp) }
	dir := filepath.Dir(script)
	ents, err := os.ReadDir(dir)
	if err != nil {
		clean()
		return "", nil, err
	}
	for _, d := range ents {
		if !d.Type().IsRegular() || strings.HasSuffix(d.Name(), ".log") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, d.Name()))
		if err != nil {
			clean()
			return "", nil, err
		}
		if _, err := e.run(ctx, data, "sh", "-c", `umask 077 && cat > "$1"`, "sh", tmp+"/"+d.Name()); err != nil {
			clean()
			return "", nil, err
		}
	}
	return tmp + "/" + filepath.Base(script), clean, nil
}

// runInside — запустить команду в контейнере в каталоге скрипта; build по пути скрипта внутри даёт аргументы и
// стандартный ввод (nil — без ввода); вывод — в журнал на хосте (и в echo, если задан).
func (e *Exec) runInside(ctx context.Context, script, log string, vars []string, echo io.Writer,
	build func(inner string) ([]string, []byte)) (int, error) {
	inner, clean, err := e.stage(ctx, script)
	if err != nil {
		return 0, err
	}
	defer clean()
	out, err := os.OpenFile(log, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	defer out.Close()
	argv, stdin := build(inner)
	c := e.cmd(ctx, stdin != nil, filepath.Dir(inner), vars, argv...)
	if stdin != nil {
		c.Stdin = bytes.NewReader(stdin)
	}
	w := sink(out, echo)
	c.Stdout, c.Stderr = w, w
	err = c.Run()
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), nil
	}
	if err != nil {
		return 0, fmt.Errorf("%s exec %s: %v", e.Runtime, e.Name, err)
	}
	return 0, nil
}

// sqlplusInside — sqlplus внутри контейнера: окружение (ORACLE_HOME, ORACLE_SID) — контейнера, oracle_home и
// oracle_sid из apply.conf относятся к хосту и здесь не действуют.
const sqlplusInside = `[ -n "$ORACLE_HOME" ] && PATH="$ORACLE_HOME/bin:$PATH"; exec sqlplus -s -L /nolog`
