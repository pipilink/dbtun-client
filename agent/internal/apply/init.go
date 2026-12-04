package apply

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// InitOptions — dbtun-prep apply init: строка apply.conf для одной базы (docs/guide/07-cards.md#настройка-сервера-базы).
// Окна и шаблоны — общие для всех баз сервера: init их заменяет; строки других баз остаются.
type InitOptions struct {
	Path       string   // ~/.dbtun/apply.conf
	DBMS       string   // Oracle | Postgres
	DBID       string   // настоящий DBID (Oracle) или системный идентификатор кластера (PostgreSQL)
	Container  string   // PDB (Oracle); пусто — не CDB или CDB$ROOT
	Connect    string   // как в строке db или pg
	Windows    []string // "ДНИ ЧЧ:ММ-ЧЧ:ММ"
	Templates  []string // пусто — все допустимые для этой СУБД
	TZ         string   // пояс окон (IANA); пусто — оставить, что было в файле (нет — часы сервера)
	OracleHome string   // из окружения; пусто — оставить, что было в файле
	OracleSID  string
	PGBin      string
	Exec       *Exec  // база в контейнере (--docker, --podman); User пусто — oracle или postgres
	Runner     Runner // проверка подключения; nil — без проверки
	Now        func() time.Time
	DryRun     bool // показать файл, ничего не писать
}

// InitResult — что получилось: новый файл, заменена ли строка этой базы, копия прежнего файла, итог проверки.
type InitResult struct {
	Conf     *Conf
	Text     []byte
	Replaced bool   // строка этой базы уже была — заменена
	Previous string // копия прежнего файла (apply.conf.prev)
	Checked  string // что сверено с базой; пусто — проверки не было
	Role     string // PostgreSQL в контейнере без --connect: роль из POSTGRES_USER контейнера (пусто — postgres)
	RoleFrom string // откуда роль: "container <имя>" или "this container"
}

// InContainer — dbtun-prep сам работает в контейнере Docker или Podman (файлы, которые они кладут в корень).
var InContainer = func() bool {
	for _, f := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(f); err == nil {
			return true
		}
	}
	return false
}

var (
	reMarkDBID = regexp.MustCompile(`DBTUN-DBID=(\d+)`)
	reMarkCon  = regexp.MustCompile(`DBTUN-CON=(\S+)`)
	reNoRole   = regexp.MustCompile(`role "([^"]+)" does not exist`)
	rePGRole   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_$.-]{0,62}$`)
)

// RoleHint — подсказка к отказу psql «role … does not exist»: роль кластера задают --connect 'user=…'.
const RoleHint = "give --connect 'user=<role>' — the role the cluster was created with (POSTGRES_USER in the " +
	"official postgres image: docker exec <container> printenv POSTGRES_USER)"

// Init собирает apply.conf: окна, шаблоны, строка этой базы (прежняя строка той же базы заменяется), окружение;
// проверяет подключение к базе (тот же DBID, та же PDB) и пишет файл с правами 0600, прежний — в apply.conf.prev.
func Init(ctx context.Context, o InitOptions) (*InitResult, error) {
	if o.DBMS != Oracle && o.DBMS != Postgres {
		return nil, fmt.Errorf("dbms: %s or %s", Oracle, Postgres)
	}
	if len(o.Windows) == 0 {
		return nil, errors.New("no window: --window 'sat,sun 02:00-05:00' (days mon..sun, mon-fri or *; local time)")
	}
	c := &Conf{Path: o.Path}
	old, err := Load(o.Path)
	switch {
	case err == nil:
		c.DBs, c.OracleHome, c.OracleSID, c.PGBin = old.DBs, old.OracleHome, old.OracleSID, old.PGBin
		c.TZ, c.Loc = old.TZ, old.Loc
	case errors.Is(err, os.ErrNotExist):
	default:
		return nil, fmt.Errorf("%v — fix or remove the file, then run init again", err)
	}
	if o.TZ != "" {
		loc, err := time.LoadLocation(o.TZ)
		if err != nil {
			return nil, fmt.Errorf("timezone %q: unknown (IANA name like Europe/Moscow, Asia/Novosibirsk or UTC)", o.TZ)
		}
		c.TZ, c.Loc = o.TZ, loc
	}
	for _, w := range o.Windows {
		f := strings.Fields(w)
		if len(f) != 2 {
			return nil, fmt.Errorf("window %q: DAYS HH:MM-HH:MM, e.g. 'sat,sun 02:00-05:00'", w)
		}
		pw, err := parseWindow(f[0], f[1])
		if err != nil {
			return nil, err
		}
		c.Windows = append(c.Windows, pw)
	}
	for _, t := range o.Templates {
		if !isEligible(t) {
			return nil, fmt.Errorf("template %s cannot be applied automatically (allowed: %s)", t,
				strings.Join(Eligible, ", "))
		}
		if strings.HasPrefix(t, "pg_") != (o.DBMS == Postgres) {
			return nil, fmt.Errorf("template %s is not for %s", t, o.DBMS)
		}
		c.Templates = append(c.Templates, t)
	}
	db := DB{DBMS: o.DBMS, DBID: o.DBID, Container: strings.ToUpper(o.Container), Connect: strings.TrimSpace(o.Connect)}
	if o.Exec != nil {
		e := *o.Exec
		if e.User == "" {
			e.User = map[string]string{Oracle: "oracle", Postgres: "postgres"}[o.DBMS]
		}
		if err := e.check(); err != nil {
			return nil, err
		}
		db.Exec = &e
	}
	if db.Container == "CDB$ROOT" { // весь CDB: в файле — без PDB (Find считает пустой контейнер корнем)
		db.Container = ""
	}
	if o.DBMS == Oracle {
		if !reDBID.MatchString(db.DBID + map[bool]string{true: ":" + db.Container}[db.Container != ""]) {
			return nil, fmt.Errorf("DBID %q, PDB %q: digits and a PDB name", db.DBID, db.Container)
		}
		if db.Connect == "" {
			db.Connect = "/ as sysdba"
		}
		if err := checkConnect(db.Connect); err != nil {
			return nil, err
		}
	} else {
		if !reSysID.MatchString(db.DBID) {
			return nil, fmt.Errorf("system identifier %q: digits (select system_identifier from pg_control_system())", db.DBID)
		}
		db.Container = ""
		if err := checkLibpq(strings.Fields(db.Connect)); err != nil {
			return nil, err
		}
	}
	res := &InitResult{Conf: c}
	// PostgreSQL в контейнере без --connect: роль — POSTGRES_USER официального образа, как у коллектора с --docker
	// (netbox-docker и подобные создают кластер с ролью netbox, роли postgres там нет); строка pg запоминает её.
	// dbtun-prep внутри самого контейнера (без --docker) — та же переменная из своего окружения.
	if db.DBMS == Postgres && db.Connect == "" {
		where, u := "", ""
		if db.Exec != nil {
			where, u = "container "+db.Exec.Name, db.Exec.Env(ctx, "POSTGRES_USER")
		} else if InContainer() {
			where, u = "this container", os.Getenv("POSTGRES_USER")
		}
		if u != "" && u != "postgres" {
			if !rePGRole.MatchString(u) {
				return nil, fmt.Errorf("POSTGRES_USER %q in %s: %s", u, where, RoleHint)
			}
			db.Connect, res.Role, res.RoleFrom = "user="+u, u, where
		}
	}
	keep := c.DBs[:0:0]
	for _, d := range c.DBs {
		if d.DBMS == db.DBMS && d.DBID == db.DBID && d.Container == db.Container {
			res.Replaced = true
			continue
		}
		keep = append(keep, d)
	}
	c.DBs = append(keep, db)
	if o.OracleHome != "" {
		c.OracleHome = o.OracleHome
	}
	if o.OracleSID != "" {
		c.OracleSID = o.OracleSID
	}
	if o.PGBin != "" {
		c.PGBin = o.PGBin
	}
	if o.Runner != nil {
		if res.Checked, err = checkDB(ctx, o.Runner, db); err != nil {
			return nil, err
		}
	}
	now := time.Now
	if o.Now != nil {
		now = o.Now
	}
	res.Text = Render(c, now())
	if _, err := Parse(res.Text); err != nil { // то, что пишем, должно читаться
		return nil, fmt.Errorf("internal: rendered apply.conf does not parse: %v", err)
	}
	if o.DryRun {
		return res, nil
	}
	if err := os.MkdirAll(filepath.Dir(o.Path), 0o700); err != nil {
		return nil, err
	}
	if prev, err := os.ReadFile(o.Path); err == nil {
		res.Previous = o.Path + ".prev"
		if err := os.WriteFile(res.Previous, prev, 0o600); err != nil {
			return nil, err
		}
	}
	tmp := o.Path + ".tmp"
	if err := os.WriteFile(tmp, res.Text, 0o600); err != nil {
		return nil, err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, o.Path); err != nil {
		return nil, err
	}
	return res, nil
}

// checkDB — подключиться так, как будет подключаться apply, и сверить: тот же DBID (Oracle — и та же PDB) или тот же
// системный идентификатор кластера (PostgreSQL). Не та база — отказ: строка apply.conf вела бы не туда.
func checkDB(ctx context.Context, r Runner, db DB) (string, error) {
	dir, err := os.MkdirTemp("", "dbtun-apply-init-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	script, log := filepath.Join(dir, "check.sql"), filepath.Join(dir, "check.log")
	q := "select 'DBTUN-DBID=' || system_identifier from pg_control_system();\n"
	probe := db
	if db.DBMS == Oracle {
		q = "set heading off feedback off pagesize 0 verify off echo off\n" +
			"select 'DBTUN-DBID=' || dbid from v$database;\n"
		if db.Container != "" {
			q += "select 'DBTUN-CON=' || sys_context('userenv', 'con_name') from dual;\n"
		}
	} else {
		probe.Database = "postgres"
	}
	if err := os.WriteFile(script, []byte(q), 0o600); err != nil {
		return "", err
	}
	code, err := r.Run(ctx, probe, script, log)
	if err != nil {
		return "", err
	}
	out, _ := os.ReadFile(log)
	text := string(out)
	tool := map[bool]string{true: "psql", false: "sqlplus"}[db.DBMS == Postgres]
	if code != 0 {
		err := fmt.Errorf("could not connect with %q (%s exit %d): %s", db.Connect, tool, code, lastLines(text, 6))
		if db.DBMS == Postgres && reNoRole.MatchString(text) {
			err = fmt.Errorf("%v; %s", err, RoleHint)
		}
		return "", err
	}
	m := reMarkDBID.FindStringSubmatch(text)
	if m == nil {
		return "", fmt.Errorf("%s gave no DBID: %s", tool, lastLines(text, 6))
	}
	what := map[bool]string{true: "system identifier", false: "DBID"}[db.DBMS == Postgres]
	if m[1] != db.DBID {
		return "", fmt.Errorf("%q connects to another database: %s %s, the snapshot is of %s — check the connect string "+
			"(or ORACLE_SID)", db.Connect, what, m[1], db.DBID)
	}
	checked := fmt.Sprintf("%s %s", what, m[1])
	if db.Container != "" {
		con := reMarkCon.FindStringSubmatch(text)
		if con == nil || !strings.EqualFold(con[1], db.Container) {
			got := "?"
			if con != nil {
				got = con[1]
			}
			return "", fmt.Errorf("%q lands in container %s, the snapshot is of PDB %s", db.Connect, got, db.Container)
		}
		checked += ", PDB " + db.Container
	}
	return checked, nil
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

// Render — текст apply.conf (dbtun-apply/1) с пояснениями; Parse читает его обратно.
func Render(c *Conf, at time.Time) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "# dbtun automatic apply on this server (docs: Cards — automatic apply).\n")
	fmt.Fprintf(&b, "# Written by dbtun-prep apply init %s. Windows and templates apply to every database below.\n",
		at.Format("2006-01-02 15:04"))
	fmt.Fprintf(&b, "format %s\n", ConfFormat)
	if c.TZ != "" {
		fmt.Fprintf(&b, "timezone %s\n", c.TZ)
	} else {
		b.WriteString("# no timezone line: windows follow this server's clock\n")
	}
	for _, w := range c.Windows {
		fmt.Fprintf(&b, "window %s\n", w.Text)
	}
	if len(c.Templates) > 0 {
		fmt.Fprintf(&b, "templates %s\n", strings.Join(c.Templates, " "))
	} else {
		b.WriteString("# no templates line: every template allowed for automatic apply\n")
	}
	for _, d := range c.DBs {
		if d.DBMS == Postgres {
			fmt.Fprintf(&b, "%s\n", strings.TrimSpace("pg "+d.DBID+" "+d.Connect))
		} else {
			fmt.Fprintf(&b, "db %s %s\n", d.id(), d.Connect)
		}
		if d.Exec != nil {
			fmt.Fprintf(&b, "%s %s %s %s   # runs in this container as %s\n", d.Exec.Runtime, d.id(), d.Exec.Name,
				d.Exec.User, d.Exec.User)
		}
	}
	if c.OracleHome != "" {
		fmt.Fprintf(&b, "oracle_home %s\n", c.OracleHome)
	}
	if c.OracleSID != "" {
		fmt.Fprintf(&b, "oracle_sid %s\n", c.OracleSID)
	}
	if c.PGBin != "" {
		fmt.Fprintf(&b, "pg_bin %s\n", c.PGBin)
	}
	return []byte(b.String())
}
