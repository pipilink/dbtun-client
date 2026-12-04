// Package apply — автоприменение одобренных карточек в окно на сервере базы (dbtun-prep apply,
// docs/guide/07-cards.md#автоприменение). Включают двое: администратор — в настройках организации, DBA — файлом
// ~/.dbtun/apply.conf на сервере. Применяется только карточка, одобрение которой подписано ключом клиента в браузере
// с разрешением «применить автоматически» (reveal.VerifyApproval), шаблон из списка Eligible (и apply.conf), база —
// с подключением в apply.conf, в окно, не больше одной за окно; любая ошибка или предохранитель — стоп, без отката.
package apply

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // часовые пояса окон (строка timezone) — и на серверах без базы поясов в ОС
)

// ConfFormat — файл настроек автоприменения.
const ConfFormat = "dbtun-apply/1"

// Margin — не начинать, если до конца окна меньше: применение не должно выйти за окно.
const Margin = 30 * time.Minute

// Eligible — шаблоны, которые вообще можно применять автоматически: без простоя и перезапуска, с предохранителем —
// Oracle: индексы, статистика, блокировка учётки, аудит; PostgreSQL: индекс CONCURRENTLY, VACUUM, автоочистка таблицы
// (rules/templates.yaml, auto: true; сверяет backend/tests/test_auto.py). apply.conf может только сузить список;
// ручные карточки и карточки с перезапуском не применяются никогда.
var Eligible = []string{"account_lock_guarded", "audit_enable", "fixed_objects_stats", "index_create_guarded",
	"index_create_invisible", "pg_autovacuum_reset", "pg_index_create", "pg_vacuum_table", "stats_gather",
	"stats_pending_compare", "stats_publish", "stats_unlock"}

// СУБД строки подключения.
const (
	Oracle   = "oracle"
	Postgres = "postgres"
)

// Window — окно: дни недели (по дню начала) и время местное, конец не позже начала — через полночь.
type Window struct {
	Days       [7]bool // time.Weekday: 0 — воскресенье
	Start, End int     // минуты от полуночи
	Text       string
}

// DB — подключение к базе карточки. Oracle (строка db): DBID и контейнер (PDB; пусто — не CDB или CDB$ROOT).
// PostgreSQL (строка pg): системный идентификатор кластера в DBID, строка подключения libpq без dbname — базу берёт
// из карточки apply (Database).
type DB struct {
	DBMS      string
	DBID      string
	Container string // PDB
	Connect   string
	Database  string
	Exec      *Exec // база в контейнере Docker или Podman (строка docker/podman); nil — на этом сервере
}

// id — как в строках db, pg, docker: DBID[:PDB] или системный идентификатор.
func (d DB) id() string {
	if d.Container != "" {
		return d.DBID + ":" + d.Container
	}
	return d.DBID
}

// Conf — ~/.dbtun/apply.conf.
type Conf struct {
	Path       string
	TZ         string         // строка timezone: окна и дни — по этому поясу; пусто — часы сервера
	Loc        *time.Location // разобранный TZ
	Windows    []Window
	Templates  []string
	DBs        []DB
	OracleHome string
	OracleSID  string
	PGBin      string
}

// DefaultPath — ~/.dbtun/apply.conf.
func DefaultPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ".dbtun/apply.conf"
	}
	return filepath.Join(home, ".dbtun", "apply.conf")
}

// Load читает файл; нет файла — ошибка os.ErrNotExist (автоприменение выключено). Файл, в который могут писать группа
// или все, — отказ: он решает, что применять в базе.
func Load(path string) (*Conf, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if runtime.GOOS != "windows" && st.Mode().Perm()&0o022 != 0 {
		return nil, fmt.Errorf("%s: mode %04o — group or others can write it; chmod 600 %s", path, st.Mode().Perm(), path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	c.Path = path
	return c, nil
}

var (
	reTime  = regexp.MustCompile(`^([01]?\d|2[0-3]):([0-5]\d)-([01]?\d|2[0-3]):([0-5]\d)$`)
	reDBID  = regexp.MustCompile(`^(\d{1,20})(?::([A-Za-z][A-Za-z0-9_$#]{0,127}))?$`)
	reSysID = regexp.MustCompile(`^\d{1,20}$`)
	reLibpq = regexp.MustCompile(`^([a-z_]+)=(\S*)$`)
	days    = map[string]int{"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6}
)

// pendingExec — строка docker/podman: относится к строке db или pg с тем же идентификатором (порядок строк любой).
type pendingExec struct {
	id   string
	e    *Exec
	line int
}

// Parse разбирает строки «ключ значение»; # — комментарий. Неизвестный ключ — ошибка.
func Parse(data []byte) (*Conf, error) {
	c := &Conf{}
	format := ""
	tpl := map[string]bool{}
	var execs []pendingExec
	for i, line := range strings.Split(string(data), "\n") {
		n := i + 1
		if j := strings.IndexByte(line, '#'); j >= 0 {
			line = line[:j]
		}
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		bad := func(format string, a ...any) error {
			return fmt.Errorf("line %d: %s", i+1, fmt.Sprintf(format, a...))
		}
		switch f[0] {
		case "format":
			if len(f) != 2 {
				return nil, bad("format VALUE")
			}
			format = f[1]
		case "window":
			if len(f) != 3 {
				return nil, bad("window DAYS HH:MM-HH:MM, e.g. window sat,sun 02:00-05:00")
			}
			w, err := parseWindow(f[1], f[2])
			if err != nil {
				return nil, bad("%v", err)
			}
			c.Windows = append(c.Windows, w)
		case "timezone":
			if len(f) != 2 {
				return nil, bad("timezone NAME, e.g. timezone Europe/Moscow (IANA)")
			}
			loc, err := time.LoadLocation(f[1])
			if err != nil {
				return nil, bad("timezone %q: unknown (IANA name like Europe/Moscow, Asia/Novosibirsk or UTC)", f[1])
			}
			c.TZ, c.Loc = f[1], loc
		case "templates":
			if len(f) < 2 {
				return nil, bad("templates NAME...")
			}
			for _, t := range f[1:] {
				if !isEligible(t) {
					return nil, bad("template %s cannot be applied automatically (allowed: %s)", t,
						strings.Join(Eligible, ", "))
				}
				if !tpl[t] {
					tpl[t] = true
					c.Templates = append(c.Templates, t)
				}
			}
		case "db":
			if len(f) < 3 {
				return nil, bad("db DBID[:PDB] CONNECT, e.g. db 1234567890:APP / as sysdba")
			}
			m := reDBID.FindStringSubmatch(f[1])
			if m == nil {
				return nil, bad("db: %q is not DBID or DBID:PDB", f[1])
			}
			conn := strings.Join(f[2:], " ")
			if err := checkConnect(conn); err != nil {
				return nil, bad("%v", err)
			}
			c.DBs = append(c.DBs, DB{DBMS: Oracle, DBID: m[1], Container: strings.ToUpper(m[2]), Connect: conn})
		case "pg":
			if len(f) < 2 || !reSysID.MatchString(f[1]) {
				return nil, bad("pg SYSTEM_IDENTIFIER [key=value...], e.g. pg 7311234567890123456 host=/var/run/postgresql " +
					"user=postgres (select system_identifier from pg_control_system())")
			}
			conn := strings.Join(f[2:], " ")
			if err := checkLibpq(f[2:]); err != nil {
				return nil, bad("%v", err)
			}
			c.DBs = append(c.DBs, DB{DBMS: Postgres, DBID: f[1], Connect: conn})
		case "docker", "podman":
			if len(f) < 3 || len(f) > 4 {
				return nil, bad("%s DBID[:PDB]|SYSTEM_IDENTIFIER CONTAINER [USER], e.g. %s 1234567890:APP oracle-db oracle "+
					"(the database of that db or pg line runs in this container)", f[0], f[0])
			}
			e := &Exec{Runtime: f[0], Name: f[2]}
			if len(f) == 4 {
				e.User = f[3]
			}
			id := f[1]
			if m := reDBID.FindStringSubmatch(id); m != nil && m[2] != "" {
				id = m[1] + ":" + strings.ToUpper(m[2])
			}
			execs = append(execs, pendingExec{id: id, e: e, line: n})
		case "pg_bin":
			if len(f) != 2 || !filepath.IsAbs(f[1]) {
				return nil, bad("pg_bin ABSOLUTE_PATH (directory with psql)")
			}
			c.PGBin = f[1]
		case "oracle_home":
			if len(f) != 2 || !filepath.IsAbs(f[1]) {
				return nil, bad("oracle_home ABSOLUTE_PATH")
			}
			c.OracleHome = f[1]
		case "oracle_sid":
			if len(f) != 2 {
				return nil, bad("oracle_sid SID")
			}
			c.OracleSID = f[1]
		default:
			return nil, bad("unknown key %q (format, timezone, window, templates, db, pg, docker, podman, oracle_home, oracle_sid, pg_bin)", f[0])
		}
	}
	if format != ConfFormat {
		return nil, fmt.Errorf("first line must be: format %s", ConfFormat)
	}
	if len(c.Windows) == 0 {
		return nil, errors.New("no window: add e.g. window sat 02:00-05:00")
	}
	if len(c.DBs) == 0 {
		return nil, errors.New("no db or pg line: add e.g. db 1234567890:APP / as sysdba (DBID: select dbid from " +
			"v$database) or pg 7311234567890123456 host=/var/run/postgresql (select system_identifier from " +
			"pg_control_system())")
	}
	for _, x := range execs {
		found := false
		for i := range c.DBs {
			if c.DBs[i].id() != x.id {
				continue
			}
			if c.DBs[i].Exec != nil {
				return nil, fmt.Errorf("line %d: a second container for %s", x.line, x.id)
			}
			if x.e.User == "" {
				x.e.User = map[string]string{Oracle: "oracle", Postgres: "postgres"}[c.DBs[i].DBMS]
			}
			if err := x.e.check(); err != nil {
				return nil, fmt.Errorf("line %d: %v", x.line, err)
			}
			c.DBs[i].Exec, found = x.e, true
		}
		if !found {
			return nil, fmt.Errorf("line %d: %s %s — no db or pg line with this DBID (PDB) or system identifier", x.line,
				x.e.Runtime, x.id)
		}
	}
	if len(c.Templates) == 0 {
		c.Templates = append([]string(nil), Eligible...)
	}
	sort.Strings(c.Templates)
	return c, nil
}

func isEligible(t string) bool {
	for _, e := range Eligible {
		if e == t {
			return true
		}
	}
	return false
}

// checkConnect — как у коллектора: '/ as sysdba', '/@alias' (wallet) или user@alias (пароль — DBTUN_PASSWORD);
// пароль в строке — отказ.
func checkConnect(s string) error {
	user, _, at := strings.Cut(strings.Fields(s)[0], "@")
	switch {
	case strings.HasPrefix(s, "/"):
		return nil
	case at && !strings.Contains(user, "/") && user != "":
		return nil
	case strings.Contains(user, "/"):
		return errors.New("password in the connect string is not allowed: use '/ as sysdba', a wallet (/@alias) " +
			"or user@alias with DBTUN_PASSWORD")
	}
	return fmt.Errorf("bad connect %q: use '/ as sysdba', '/@alias' or user@alias", s)
}

// checkLibpq — строка подключения psql как у коллектора PostgreSQL: только key=value (не URI), без password
// (~/.pgpass или PGPASSWORD) и без dbname — базу задаёт карточка. Пусто — подключение по умолчанию (сокет, PGHOST…).
func checkLibpq(fields []string) error {
	for _, kv := range fields {
		m := reLibpq.FindStringSubmatch(kv)
		switch {
		case strings.Contains(kv, "://"):
			return errors.New("pg: use key=value (host=... user=...), not a URI")
		case m == nil:
			return fmt.Errorf("pg: %q is not key=value (values without spaces)", kv)
		case m[1] == "password":
			return errors.New("pg: password in the connect string is not allowed: use ~/.pgpass or PGPASSWORD")
		case m[1] == "dbname":
			return errors.New("pg: no dbname — the database is taken from the card")
		}
	}
	return nil
}

func parseWindow(dayspec, tspec string) (Window, error) {
	w := Window{Text: dayspec + " " + tspec}
	m := reTime.FindStringSubmatch(tspec)
	if m == nil {
		return w, fmt.Errorf("time %q: HH:MM-HH:MM", tspec)
	}
	h1, _ := strconv.Atoi(m[1])
	m1, _ := strconv.Atoi(m[2])
	h2, _ := strconv.Atoi(m[3])
	m2, _ := strconv.Atoi(m[4])
	w.Start, w.End = h1*60+m1, h2*60+m2
	if w.Start == w.End {
		return w, fmt.Errorf("window %q is empty", tspec)
	}
	for _, part := range strings.Split(strings.ToLower(dayspec), ",") {
		switch {
		case part == "*" || part == "daily":
			for d := range w.Days {
				w.Days[d] = true
			}
		case strings.Contains(part, "-"):
			a, b, _ := strings.Cut(part, "-")
			da, oka := days[a]
			db, okb := days[b]
			if !oka || !okb {
				return w, fmt.Errorf("days %q: mon..sun, ranges like mon-fri, or *", part)
			}
			for d := da; ; d = (d + 1) % 7 {
				w.Days[d] = true
				if d == db {
					break
				}
			}
		default:
			d, ok := days[part]
			if !ok {
				return w, fmt.Errorf("days %q: mon..sun, ranges like mon-fri, or *", part)
			}
			w.Days[d] = true
		}
	}
	return w, nil
}

// span — начало и конец окна, начавшегося в день day (местное время).
func (w Window) span(day time.Time) (time.Time, time.Time) {
	y, mo, d := day.Date()
	start := time.Date(y, mo, d, w.Start/60, w.Start%60, 0, 0, day.Location())
	dur := time.Duration(w.End-w.Start) * time.Minute
	if w.End <= w.Start {
		dur += 24 * time.Hour
	}
	return start, start.Add(dur)
}

// Location — пояс окон: строка timezone, иначе часы сервера.
func (c *Conf) Location() *time.Location {
	if c.Loc != nil {
		return c.Loc
	}
	return time.Local
}

// Active — открытое сейчас окно: начало, конец и ok (время — в поясе окон).
func (c *Conf) Active(now time.Time) (time.Time, time.Time, bool) {
	now = now.In(c.Location())
	for _, w := range c.Windows {
		for _, back := range []int{0, -1} { // окно через полночь могло начаться вчера
			day := now.AddDate(0, 0, back)
			if !w.Days[day.Weekday()] {
				continue
			}
			s, e := w.span(day)
			if !now.Before(s) && now.Before(e) {
				return s, e, true
			}
		}
	}
	return time.Time{}, time.Time{}, false
}

// Next — начало ближайшего следующего окна.
func (c *Conf) Next(now time.Time) time.Time {
	now = now.In(c.Location())
	var best time.Time
	for _, w := range c.Windows {
		for i := 0; i <= 7; i++ {
			day := now.AddDate(0, 0, i)
			if !w.Days[day.Weekday()] {
				continue
			}
			if s, _ := w.span(day); s.After(now) && (best.IsZero() || s.Before(best)) {
				best = s
			}
		}
	}
	return best
}

// Schedule — когда ориентировочно начнутся n карточек очереди: по одной на окно, по порядку. current — текущее окно
// ещё свободно (открыто, попытки в нём не было, до конца не меньше Margin): первая карточка — сейчас. Дальше — начала
// следующих окон. Оценка: сбудется, если cron запускает apply в каждом окне (неудачная попытка занимает своё окно,
// время остальных не сдвигает). Окон нет — пусто.
func (c *Conf) Schedule(now time.Time, n int, current bool) []time.Time {
	var out []time.Time
	if n > 0 && current {
		out = append(out, now.In(c.Location()))
	}
	for t := now; len(out) < n; {
		s := c.Next(t)
		if s.IsZero() {
			break
		}
		out = append(out, s)
		t = s
	}
	return out
}

// Allowed — шаблон разрешён этим файлом.
func (c *Conf) Allowed(template string) bool {
	for _, t := range c.Templates {
		if t == template {
			return true
		}
	}
	return false
}

// Find — подключение к базе карточки Oracle: тот же DBID и контейнер (пустой в файле — не CDB или CDB$ROOT).
func (c *Conf) Find(dbid, container string) *DB {
	container = strings.ToUpper(container)
	for i, d := range c.DBs {
		if d.DBID != dbid || d.DBMS != Oracle {
			continue
		}
		if d.Container == container || (d.Container == "" && container == "CDB$ROOT") {
			return &c.DBs[i]
		}
	}
	return nil
}

// FindPG — подключение к кластеру PostgreSQL карточки по системному идентификатору.
func (c *Conf) FindPG(sysid string) *DB {
	for i, d := range c.DBs {
		if d.DBMS == Postgres && d.DBID == sysid {
			return &c.DBs[i]
		}
	}
	return nil
}
