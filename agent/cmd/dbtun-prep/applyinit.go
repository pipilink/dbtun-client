package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"github.com/pipilink/dbtun/agent/internal/apply"
	"github.com/pipilink/dbtun/agent/internal/keys"
	"github.com/pipilink/dbtun/agent/internal/namemap"
	"github.com/pipilink/dbtun/agent/internal/reveal"
	"github.com/pipilink/dbtun/agent/internal/update"
	"github.com/pipilink/dbtun/agent/internal/upload"
)

// cmdApplyInit — apply.conf для базы снимка: псевдонимы DBID и PDB из веба (страница снимка → «Автоприменение для этой
// базы») раскрываются картой имён этого сервера, подключение сверяется с базой, файл пишется с правами 0600.
func cmdApplyInit(args []string) error {
	fs := flag.NewFlagSet("apply init", flag.ContinueOnError)
	confPath := fs.String("conf", apply.DefaultPath(), "auto-apply settings to write (dbtun-apply/1)")
	keyID := fs.String("key-id", "", "key_id of the snapshot (from the web): must be this server's client key")
	dbid := fs.String("dbid", "", "DBID of the snapshot: pseudonym D_… from the web or the real number")
	pdb := fs.String("pdb", "", "PDB of the snapshot (Oracle CDB): pseudonym D_… or the name")
	dbms := fs.String("dbms", apply.Oracle, "oracle or postgres")
	var windows multi
	fs.Var(&windows, "window", "window 'DAYS HH:MM-HH:MM' (mon..sun, mon-fri, *; local time), may repeat")
	tpls := fs.String("templates", "", "allowed templates separated by spaces (default: every allowed one)")
	tz := fs.String("tz", "", "time zone of the windows (IANA, e.g. Asia/Novosibirsk); default: this server's clock")
	connect := fs.String("connect", "", "connect: Oracle '/ as sysdba' (default), '/@alias' or user@alias with "+
		"DBTUN_PASSWORD; PostgreSQL libpq key=value without password and dbname (default: socket)")
	keyPath := fs.String("key", keys.DefaultPath(), "key file")
	mp := fs.String("map", "", "name map file")
	docker := fs.String("docker", "", "the database runs in this Docker container: scripts run inside it via docker exec")
	podman := fs.String("podman", "", "the database runs in this Podman container")
	execUser := fs.String("exec-user", "", "the database OS user in the container (default: oracle or postgres)")
	noCheck := fs.Bool("no-check", false, "do not connect to the database to check DBID and PDB")
	dry := fs.Bool("dry-run", false, "show the file, write nothing")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return fmt.Errorf("apply init takes no arguments")
	}
	if *dbms != apply.Oracle && *dbms != apply.Postgres {
		return fmt.Errorf("--dbms: oracle or postgres")
	}
	if *dbid == "" {
		return fmt.Errorf("--dbid: the DBID pseudonym from the web (Snapshot -> Automatic apply) or the real number")
	}
	realID, realPDB := *dbid, *pdb
	if *keyID != "" || isPseudonym(*dbid) || isPseudonym(*pdb) {
		k, err := keys.Load(*keyPath)
		if err != nil {
			return err
		}
		if err := sameKey(k.ID(), *keyID, *keyPath); err != nil {
			return err
		}
		path := mapPath(*keyPath, *mp)
		m, err := namemap.Load(path, k.MapKey(), k.ID())
		if err != nil {
			return fmt.Errorf("name map %s: %v", path, err)
		}
		r := reveal.NewFor(k, m, *dbms)
		if isPseudonym(*dbid) {
			realID = r.Reveal("dbid", *dbid, reveal.Text)
		}
		if isPseudonym(*pdb) {
			realPDB = r.Reveal("pdb", *pdb, reveal.Text)
		}
		if err := r.Err(); err != nil {
			return fmt.Errorf("%v\nthis server's client key is %s (%s): the snapshot was packed on another server or "+
				"with another key — run init where it was packed, or pass --key FILE --map FILE of that key",
				err, k.ID(), *keyPath)
		}
	}
	o := apply.InitOptions{Path: *confPath, DBMS: *dbms, DBID: realID, Container: realPDB, Connect: *connect,
		Windows: windows, Templates: strings.Fields(*tpls), TZ: *tz, DryRun: *dry}
	switch {
	case *docker != "" && *podman != "":
		return fmt.Errorf("--docker or --podman, not both")
	case *docker != "":
		o.Exec = &apply.Exec{Runtime: "docker", Name: *docker, User: *execUser}
	case *podman != "":
		o.Exec = &apply.Exec{Runtime: "podman", Name: *podman, User: *execUser}
	case *execUser != "":
		return fmt.Errorf("--exec-user goes with --docker or --podman")
	}
	// база в контейнере: sqlplus и psql — внутри, со своим окружением; ORACLE_HOME и psql хоста ни при чём
	if o.Exec == nil && *dbms == apply.Oracle {
		o.OracleHome, o.OracleSID = os.Getenv("ORACLE_HOME"), os.Getenv("ORACLE_SID")
	} else if o.Exec == nil {
		if p, err := exec.LookPath("psql"); err == nil {
			o.PGBin = filepath.Dir(p)
		}
	}
	if !*noCheck {
		o.Runner = apply.Runners{
			Oracle:   apply.SQLPlus{Home: o.OracleHome, SID: o.OracleSID, Password: os.Getenv("DBTUN_PASSWORD")},
			Postgres: apply.Psql{Bin: o.PGBin}}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	res, err := apply.Init(ctx, o)
	if err != nil {
		return err
	}
	where := "DBID " + realID
	if *dbms == apply.Postgres {
		where = "cluster " + realID
	} else if realPDB != "" {
		where += ", PDB " + strings.ToUpper(realPDB)
	}
	fmt.Print(string(res.Text))
	fmt.Println()
	switch {
	case *dry:
		fmt.Printf("dry-run: %s is not written\n", *confPath)
	case res.Previous != "":
		fmt.Printf("written: %s (0600); the previous file is %s\n", *confPath, res.Previous)
	default:
		fmt.Printf("written: %s (0600)\n", *confPath)
	}
	if res.Replaced {
		fmt.Printf("db:      the line for %s is replaced; windows and templates apply to every database of the file\n", where)
	} else {
		fmt.Printf("db:      %s added\n", where)
	}
	now := time.Now()
	if loc := res.Conf.Location(); res.Conf.TZ != "" && loc.String() != time.Local.String() {
		fmt.Printf("time:    now %s %s (this server: %s %s); windows follow %s\n", now.In(loc).Format("Mon 15:04"),
			res.Conf.TZ, now.Format("Mon 15:04"), now.Format("MST"), res.Conf.TZ)
	} else if res.Conf.TZ == "" {
		fmt.Printf("time:    windows follow this server's clock (now %s %s); --tz sets the zone of the windows\n",
			now.Format("Mon 15:04"), now.Format("MST"))
	}
	if o.Exec != nil {
		fmt.Printf("in:      %s container %s, scripts run as %s; cron of this user needs %s without a password\n",
			o.Exec.Runtime, o.Exec.Name, userOf(res.Conf, o.Exec.Name), o.Exec.Runtime)
	}
	if res.Role != "" {
		fmt.Printf("role:    %s — POSTGRES_USER of %s (the official image has no role postgres then): written as "+
			"user=%s in the pg line\n", res.Role, res.RoleFrom, res.Role)
	}
	if res.Checked != "" {
		fmt.Printf("checked: the connect string reaches %s\n", res.Checked)
	} else {
		fmt.Println("checked: no (--no-check)")
	}
	note, http := uploadNote(upload.DefaultPath())
	fmt.Println(note)
	extra := ""
	if http {
		extra = " --allow-http"
	}
	fmt.Printf("next:    dbtun-prep apply --dry-run%s      what would be applied now and why the rest is skipped\n", extra)
	exe, _ := os.Executable()
	home, _ := os.UserHomeDir()
	tab, sys := cronLines(cronPath(exe, home), home, osUser(), extra)
	fmt.Printf("cron:    %s\n", tab)
	fmt.Println("         the crontab of this user (crontab -e), or a system file with the user name —")
	fmt.Printf("cron.d:  %s\n", sys)
	fmt.Println("         as /etc/cron.d/dbtun-apply (root, 0644) or a line in /etc/crontab; events go to the system log: " +
		"journalctl -t dbtun-apply. The organization admin allows automatic apply in the web (Organization), each card — " +
		"the checkbox when approving")
	return nil
}

// cronPath — путь dbtun-prep для cron: ссылка PREFIX/bin/dbtun-prep, которая переживает dbtun-prep update, а не файл
// выпуска kit/<версия>/dbtun-prep (os.Executable в Linux даёт его — ссылка разрешена; update со временем удаляет
// старые выпуски, и cron тихо перестал бы работать). Комплект в ~/dbtun — через $HOME.
func cronPath(exe, home string) string {
	viaHome := func(prefix string) bool { // Locate разрешает ссылки — домашний каталог тоже (/home → /export/home)
		if home == "" {
			return false
		}
		h, err := filepath.EvalSymlinks(home)
		if err != nil {
			h = home
		}
		return prefix == filepath.Join(h, "dbtun")
	}
	if prefix, err := update.Locate(exe); err == nil {
		if _, err := os.Stat(filepath.Join(prefix, "bin", "dbtun-prep")); err == nil {
			if viaHome(prefix) {
				return "$HOME/dbtun/bin/dbtun-prep"
			}
			return filepath.Join(prefix, "bin", "dbtun-prep")
		}
	}
	if home != "" {
		if _, err := os.Stat(filepath.Join(home, "dbtun", "bin", "dbtun-prep")); err == nil {
			return "$HOME/dbtun/bin/dbtun-prep"
		}
	}
	if exe == "" {
		return "dbtun-prep"
	}
	return exe
}

// cronLines — строка для crontab пользователя и для системного файла (/etc/cron.d, /etc/crontab) с именем
// пользователя; вывод — в системный журнал с меткой dbtun-apply (apply --quiet печатает только события).
func cronLines(bin, home, usr, extra string) (crontab, system string) {
	cmd := bin + " apply --quiet" + extra + " 2>&1 | logger -t dbtun-apply"
	abs := cmd
	if home != "" {
		abs = strings.Replace(cmd, "$HOME", home, 1)
	}
	if usr == "" {
		usr = "<user>"
	}
	return "*/15 * * * *  " + cmd, "*/15 * * * *  " + usr + "  " + abs
}

// osUser — имя пользователя ОС для строки /etc/cron.d.
func osUser() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	for _, v := range []string{"USER", "LOGNAME"} {
		if s := os.Getenv(v); s != "" {
			return s
		}
	}
	return ""
}

// uploadNote — строка «upload:» итога: apply забирает одобренные карточки по ключу загрузки с правом cards, без
// него первый же запуск откажет; права знает только сервис — их покажет send --check. http — сервис стенда по http:
// apply нужен --allow-http.
func uploadNote(path string) (string, bool) {
	c, err := upload.Load(path)
	if err != nil {
		if _, serr := os.Stat(path); errors.Is(serr, os.ErrNotExist) {
			return fmt.Sprintf("upload:  no %s — apply pulls approved cards with an upload key with the cards right: an "+
				"organization admin issues it in the web (Organization → Upload keys); put it here with mode 0600", path), false
		}
		return "upload:  " + err.Error(), false
	}
	http, flag := strings.HasPrefix(c.Service, "http://"), ""
	if http {
		flag = " --allow-http"
	}
	return fmt.Sprintf("upload:  key %s for %s (%s); apply needs its cards right — dbtun-prep send --check%s shows it",
		c.KeyID(), c.Service, path, flag), http
}

func isPseudonym(s string) bool { return strings.HasPrefix(s, "D_") }

// sameKey — ключ клиента этого сервера тот, которым упакован снимок (--key-id из веба); не тот — понятный отказ.
func sameKey(have, want, path string) error {
	if want == "" || strings.EqualFold(have, want) {
		return nil
	}
	return fmt.Errorf("this server's client key is %s (%s), the snapshot was packed with %s: run init on the server "+
		"that packed it (dbtun-prep map stats shows the key_id), or pass --key FILE --map FILE of that key", have, path, want)
}

// zoneNote — у времени окна — пояс apply.conf и сколько это на часах сервера, если пояс другой.
func zoneNote(c *apply.Conf) string {
	if c == nil || c.TZ == "" {
		return ""
	}
	return " " + c.TZ
}

// userOf — пользователь базы в контейнере по строке файла (по умолчанию oracle или postgres).
func userOf(c *apply.Conf, name string) string {
	for _, d := range c.DBs {
		if d.Exec != nil && d.Exec.Name == name {
			return d.Exec.User
		}
	}
	return "?"
}
