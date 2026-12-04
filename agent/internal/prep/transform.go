package prep

import (
	"net"
	"regexp"
	"strconv"
	"strings"

	"github.com/pipilink/dbtun/agent/internal/dict"
	"github.com/pipilink/dbtun/agent/internal/pseud"
	"github.com/pipilink/dbtun/agent/internal/sqllex"
)

// tx — преобразование значений по классам (pseudonymization.md, раздел 4).
type tx struct {
	d      *dict.Dict
	pg     bool
	p      *pseud.Pseud
	names  *Names
	env    *sqllex.Env
	ByKind map[string]int // замен по видам
	Lex    sqllex.Result  // суммарные счётчики лексера
	Masked int            // масок в свободном тексте (?s, ?e)
}

func newTx(p *pseud.Pseud, names *Names, d *dict.Dict) *tx {
	t := &tx{d: d, pg: d == dict.Postgres, p: p, names: names, ByKind: map[string]int{}}
	t.env = &sqllex.Env{
		Postgres:      t.pg,
		Kept:          func(n string) bool { return d.Kept(n) || names.gucs[n] },
		IsKeyword:     d.IsKeyword,
		IsHint:        d.IsHint,
		BuiltinObject: d.IsBuiltinObject,
		Name: func(norm string, quoted bool, pos sqllex.Pos) string {
			if m := reAWRPartition.FindStringSubmatch(norm); m != nil {
				return t.awrPartition(m)
			}
			return t.name(pseud.NSName, names.Kind(norm, pos), norm)
		},
	}
	return t
}

func (t *tx) name(ns, kind, v string) string {
	t.ByKind[kind]++
	return t.p.Name(ns, kind, v)
}

func (t *tx) addLex(r sqllex.Result) {
	t.Lex.Names += r.Names
	t.Lex.Aliases += r.Aliases
	t.Lex.Strings += r.Strings
	t.Lex.Numbers += r.Numbers
	t.Lex.Dates += r.Dates
	t.Lex.Binds += r.Binds
	t.Lex.Comments += r.Comments
}

// sql — текст SQL или предикат плана; aliases — метки алиасов (nil — найти в самом тексте).
func (t *tx) sql(text string, aliases map[string]string) string {
	if aliases == nil {
		aliases = sqllex.Labels(sqllex.TableAliases(text, t.env))
	}
	r := sqllex.Transform(text, aliases, t.env)
	t.addLex(r)
	return r.Text
}

func objectKind(objType string) string {
	ot := strings.ToUpper(objType)
	switch {
	case strings.HasPrefix(ot, "TABLE"), ot == "NESTED TABLE", ot == "CLUSTER":
		return pseud.KindTable
	case strings.HasPrefix(ot, "INDEX"), ot == "LOBINDEX":
		return pseud.KindIndex
	case ot == "VIEW":
		return pseud.KindView
	case strings.HasPrefix(ot, "MATERIALIZED VIEW"), strings.HasPrefix(ot, "MAT_VIEW"):
		return pseud.KindMView
	case ot == "SEQUENCE":
		return pseud.KindSequence
	case ot == "SYNONYM":
		return pseud.KindSynonym
	case ot == "DATABASE LINK":
		return pseud.KindDBLink
	case strings.HasPrefix(ot, "PACKAGE"), ot == "PROCEDURE", ot == "FUNCTION", ot == "TRIGGER",
		strings.HasPrefix(ot, "TYPE"), strings.HasPrefix(ot, "JAVA"):
		return pseud.KindPLSQL
	}
	return pseud.KindUnknown
}

// identKind — вид для колонки класса ident.* с учётом соседних колонок строки.
func identKind(class, col string, row map[string]string) (ns, kind string, upper bool) {
	switch class {
	case "ident.db", "ident.instance":
		return pseud.NSName, pseud.KindDB, true
	case "ident.dbid":
		return pseud.NSDBID, pseud.KindDB, false
	case "ident.host":
		return pseud.NSHost, pseud.KindHost, false
	case "ident.service":
		return pseud.NSName, pseud.KindService, true
	case "ident.schema", "ident.user":
		return pseud.NSName, pseud.KindSchema, false
	case "ident.role":
		return pseud.NSName, pseud.KindRole, false
	case "ident.osuser":
		return pseud.NSOSUser, pseud.KindOSUser, false
	case "ident.table":
		// ora.inv.tab_columns: table_name — таблица, представление или кластер, вид из object_type той же строки
		if ot, ok := row["object_type"]; ok && col == "table_name" {
			if k := objectKind(ot); k != pseud.KindUnknown {
				return pseud.NSName, k, false
			}
		}
		return pseud.NSName, pseud.KindTable, false
	case "ident.index":
		return pseud.NSName, pseud.KindIndex, false
	case "ident.column":
		return pseud.NSName, pseud.KindColumn, false
	case "ident.tablespace":
		return pseud.NSName, pseud.KindTablespace, false
	case "ident.module", "ident.program":
		return pseud.NSApp, pseud.KindApp, false
	case "ident.object":
		switch col {
		case "object_name", "segment_name":
			if ot, ok := row["object_type"]; ok {
				return pseud.NSName, objectKind(ot), false
			}
			if st, ok := row["segment_type"]; ok {
				return pseud.NSName, objectKind(st), false
			}
		case "procedure_name":
			return pseud.NSName, pseud.KindPLSQL, false
		}
		return pseud.NSName, pseud.KindUnknown, false
	}
	return pseud.NSName, pseud.KindUnknown, false
}

// builtinMember — имя члена встроенного пакета (3.3): в плане функция в TABLE(…) — object_owner DBMS_SQLTUNE,
// object_name SELECT_CURSOR_CACHE; в ora.inv.procedures — object_name пакета и procedure_name. В тексте SQL после
// «ПАКЕТ.» лексер оставляет член как есть — в строках так же, иначе одно имя видно в тексте и под псевдонимом в плане,
// а детектор утечек принимал его за имя клиента.
func builtinMember(d *dict.Dict, col string, row map[string]string) bool {
	var pkg string
	switch col {
	case "object_name":
		pkg = row["object_owner"]
	case "procedure_name":
		pkg = row["object_name"]
	default:
		return false
	}
	return pkg != "" && d.IsBuiltinObject(strings.ToUpper(pkg))
}

var builtinOSUsers = map[string]bool{"oracle": true, "grid": true, "root": true, "postgres": true}

// reAWRPartition — партиции AWR: WRH$_SQLSTA_<dbid>_<snap> и «до последнего снимка» WRH$_LATCH_<dbid>_MXSN.
// DBID внутри имени — тоже имя клиента.
var reAWRPartition = regexp.MustCompile(`(?i)^(WR[HMI]\$_\w+?)_(\d{6,})_(\d+|MXSN)$`)

func (t *tx) awrPartition(m []string) string {
	return m[1] + "_" + t.name(pseud.NSDBID, pseud.KindDB, m[2]) + "_" + m[3]
}

// ident — значение класса ident.*.
func (t *tx) ident(class, col, v string, row map[string]string) string {
	if m := reAWRPartition.FindStringSubmatch(v); m != nil {
		return t.awrPartition(m)
	}
	if class == "ident.program" && col == "process" {
		return t.osProcess(v) // os.sec.ports: имя процесса ОС
	}
	ns, kind, upper := identKind(class, col, row)
	switch ns {
	case pseud.NSApp:
		return t.app(v)
	case pseud.NSHost:
		return t.host(v)
	case pseud.NSOSUser:
		if builtinOSUsers[v] {
			return v
		}
	case pseud.NSName:
		raw := v
		if t.pg {
			v = pseud.PGNorm(v) // нормальная форма: обычное — верхним регистром, иное — q:точная
		} else if upper {
			v = strings.ToUpper(v)
			raw = v
		}
		if t.d.IsBuiltinName(v) || builtinMember(t.d, col, row) {
			return raw
		}
		// имя, равное ключевому слову или функции (DAY, SUM, SIGN), лексер оставляет видимым в тексте SQL (3.3);
		// в словаре оно тоже остаётся как есть, иначе колонку из текста не связать с колонкой словаря
		if v == strings.ToUpper(v) && t.d.Kept(v) {
			return raw
		}
		if kind == pseud.KindUnknown && col != "subobject_name" && col != "partition_name" {
			kind = t.names.Kind(v, sqllex.Pos{})
		}
	}
	return t.name(ns, kind, v)
}

func (t *tx) host(v string) string {
	h := pseud.Normalize(pseud.NSHost, v)
	if h == "" || h == "localhost" || h == "localhost.localdomain" || h == "*" {
		return v
	}
	if isIPLiteral(v) {
		return t.ip(v) // адрес в колонке хоста (HOST=0.0.0.0 у listener) — как IP
	}
	return t.name(pseud.NSHost, pseud.KindHost, v)
}

var (
	reAppTemplate = regexp.MustCompile(`^(.+?)@([A-Za-z0-9][A-Za-z0-9._\-]*)(\s+\([^()]*\))?$`)
	reAppRest     = regexp.MustCompile(`^\s+\((?:TNS V1-V3|[A-Za-z0-9]{3,5})\)$`)
)

// app — модуль или программа: шаблон «программа@хост (процесс)» или имя целиком.
func (t *tx) app(v string) string {
	if m := reAppTemplate.FindStringSubmatch(v); m != nil {
		prog, host, rest := m[1], m[2], m[3]
		// известная программа остаётся, если только она не совпадает с именем клиента (пользователь БД с тем же именем, что у программы)
		if !t.d.KnownProgram(prog) || t.names.Known(strings.ToUpper(prog)) {
			prog = t.name(pseud.NSApp, pseud.KindApp, prog)
		}
		if rest != "" && !reAppRest.MatchString(rest) {
			rest = " " + t.name(pseud.NSApp, pseud.KindApp, strings.TrimSpace(rest))
		}
		return prog + "@" + t.host(host) + rest
	}
	if v == "" || t.d.BuiltinModule(v) {
		return v
	}
	return t.name(pseud.NSApp, pseud.KindApp, v)
}

func (t *tx) ip(v string) string {
	s := strings.TrimSpace(v)
	switch s {
	case "127.0.0.1", "::1", "0.0.0.0", "::", "":
		return v
	}
	return t.name(pseud.NSIP, pseud.KindIP, s)
}

// --- Пути (4.4) ---

var (
	reNameFile  = regexp.MustCompile(`^(spfile|init|orapw|alert_|hc_|lk|snapcf_)([A-Za-z0-9_$#]+?)(\.\w+)?$`)
	reAutobkp   = regexp.MustCompile(`^c-(\d+)-(\d{8}-[0-9a-fA-F]{2})$`)
	reNumbered  = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9_$#]*?)(\d*)(\.[A-Za-z0-9]+)?$`)
	builtinStem = map[string]bool{"control": true, "redo": true, "system": true, "sysaux": true, "undotbs": true,
		"temp": true, "users": true, "example": true, "log": true}
)

func (t *tx) pathComponent(c string) string {
	if c == "" || t.d.PathCommon(c) {
		return c
	}
	if m := reAutobkp.FindStringSubmatch(c); m != nil {
		return "c-" + t.name(pseud.NSDBID, pseud.KindDB, m[1]) + "-" + m[2]
	}
	if m := reNameFile.FindStringSubmatch(c); m != nil {
		return m[1] + t.pathName(m[2]) + m[3]
	}
	if t.names.hosts[strings.ToLower(c)] {
		return t.host(c) // каталог по имени хоста (diag/tnslsnr/<хост>) — псевдоним хоста
	}
	if m := reNumbered.FindStringSubmatch(c); m != nil {
		if builtinStem[strings.ToLower(m[1])] {
			return c
		}
		return t.pathName(m[1]) + m[2] + m[3]
	}
	ext := ""
	if i := strings.LastIndexByte(c, '.'); i > 0 {
		c, ext = c[:i], c[i:]
	}
	return t.name(pseud.NSPath, pseud.KindPath, c) + ext
}

// osProcess — имя процесса ОС (ss -ltnp): процессы экземпляра ora_<имя>_<SID> — SID получает псевдоним базы,
// известные программы (tnslsnr, sshd, java…) остаются, если не совпадают с именем клиента; прочее — как программа.
func (t *tx) osProcess(v string) string {
	if m := reOraProc.FindStringSubmatch(v); m != nil {
		return m[1] + "_" + m[2] + "_" + t.name(pseud.NSName, pseud.KindDB, strings.ToUpper(m[3]))
	}
	if (t.d.KnownProgram(v) || t.d.OSProcess(v)) && !t.names.Known(strings.ToUpper(v)) {
		return v
	}
	return t.app(v)
}

var reOraProc = regexp.MustCompile(`^(ora|asm|apx|xe)_([a-z0-9]{3,5})_(.+)$`)

// netNodes — параметры Oracle Net со списком узлов (адреса и хосты клиентов, узлы регистрации)
var netNodes = map[string]bool{"TCP.INVITED_NODES": true, "TCP.EXCLUDED_NODES": true,
	"REGISTRATION_INVITED_NODES": true, "REGISTRATION_EXCLUDED_NODES": true}

// netValue — значение параметра listener.ora или sqlnet.ora (класс net_value, имя — в колонке param): список узлов —
// хосты и адреса по отдельности; остальное — как значение параметра экземпляра: слова синтаксиса Oracle Net
// остаются, пути и хосты получают псевдонимы, прочие слова — тоже.
func (t *tx) netValue(param, v string) string {
	if !netNodes[strings.ToUpper(param)] {
		return t.text(v, true)
	}
	var sb strings.Builder
	start := -1
	for i, r := range v {
		if r == '(' || r == ')' || r == ',' || r == ' ' || r == '\t' {
			if start >= 0 {
				sb.WriteString(t.node(v[start:i]))
				start = -1
			}
			sb.WriteRune(r)
		} else if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		sb.WriteString(t.node(v[start:]))
	}
	return sb.String()
}

// node — узел из списка Oracle Net: адрес, сеть с маской (10.0.0.0/8) или имя хоста.
func (t *tx) node(s string) string {
	if i := strings.IndexByte(s, '/'); i > 0 && isIPLiteral(s[:i]) {
		return t.ip(s[:i]) + s[i:]
	}
	return t.host(s)
}

// pathName — компонент, совпадающий с известным именем (база, табличное пространство), получает его псевдоним.
func (t *tx) pathName(s string) string {
	up := strings.ToUpper(s)
	if t.d.IsBuiltinName(up) {
		return s
	}
	if t.names.Known(up) {
		return t.name(pseud.NSName, t.names.Kind(up, sqllex.Pos{}), up)
	}
	return t.name(pseud.NSPath, pseud.KindPath, s)
}

func (t *tx) path(p string) string {
	sep := "/"
	if !strings.Contains(p, "/") && strings.Contains(p, `\`) {
		sep = `\`
	}
	parts := strings.Split(p, sep)
	for i, c := range parts {
		if i == 0 && len(c) == 2 && c[1] == ':' {
			continue // буква диска
		}
		parts[i] = t.pathComponent(c)
	}
	return strings.Join(parts, sep)
}

// --- Свободный текст и значения параметров ---

var (
	reEmail    = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[A-Za-z]{2,}$`)
	reIPv4     = regexp.MustCompile(`^(\d{1,3}(?:\.\d{1,3}){3})(:\d+)?$`)
	reHostName = regexp.MustCompile(`^[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+$`)
	reIdent    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_$#]*$`)
	reNumeric  = regexp.MustCompile(`^[0-9][0-9A-Za-z._]*$`)
)

func tokenRune(r rune) bool {
	return wordRune(r) || r == '.' || r == '-' || r == '@' || r == '/' || r == '\\' || r == ':'
}

// text — свободный текст (strict=false) или значение параметра (strict=true: неизвестные слова тоже заменяются).
func (t *tx) text(s string, strict bool) string {
	var sb strings.Builder
	labels := map[string]string{}
	rs := []rune(s)
	for i := 0; i < len(rs); {
		r := rs[i]
		switch {
		case r == '\'':
			j := i + 1
			for j < len(rs) && rs[j] != '\'' {
				j++
			}
			val := string(rs[i+1 : min(j, len(rs))])
			l, ok := labels[val]
			if !ok {
				l = "?s" + strconv.Itoa(len(labels)+1)
				labels[val] = l
				t.Masked++
			}
			sb.WriteString(l)
			i = min(j+1, len(rs))
		case r == '"':
			j := i + 1
			for j < len(rs) && rs[j] != '"' {
				j++
			}
			val := string(rs[i+1 : min(j, len(rs))])
			key := val
			if t.pg {
				key = pseud.PGNorm(val)
			}
			if t.d.Kept(key) {
				sb.WriteString(`"` + val + `"`)
			} else {
				sb.WriteString(t.name(pseud.NSName, t.names.Kind(key, sqllex.Pos{}), key))
			}
			i = min(j+1, len(rs))
		case wordRune(r) || r == '/' || r == '\\':
			j := i
			for j < len(rs) && tokenRune(rs[j]) {
				j++
			}
			tok := string(rs[i:j])
			trail := ""
			for len(tok) > 1 && strings.ContainsAny(tok[len(tok)-1:], ".:-@") {
				trail = tok[len(tok)-1:] + trail
				tok = tok[:len(tok)-1]
			}
			sb.WriteString(t.token(tok, strict))
			sb.WriteString(trail)
			i = j
		default:
			sb.WriteRune(r)
			i++
		}
	}
	return sb.String()
}

func (t *tx) token(tok string, strict bool) string {
	switch {
	case reEmail.MatchString(tok):
		t.Masked++
		return "?e"
	case reIPv4.MatchString(tok):
		m := reIPv4.FindStringSubmatch(tok)
		if net.ParseIP(m[1]) != nil {
			return t.ip(m[1]) + m[2]
		}
	case strings.Contains(tok, `\`) || strings.Contains(tok, "/") && looksLikePath(tok):
		return t.path(tok)
	case strings.Contains(tok, "/"):
		// слова через косую: PL/SQL, DELETE/UPDATE, 415/703, мс/вызов — не путь
		parts := strings.Split(tok, "/")
		for i := range parts {
			parts[i] = t.token(parts[i], strict)
		}
		return strings.Join(parts, "/")
	case strings.Contains(tok, "@"):
		i := strings.LastIndexByte(tok, '@')
		return t.token(tok[:i], strict) + "@" + t.host(tok[i+1:])
	case strings.Contains(tok, ":") && !reNumeric.MatchString(tok):
		parts := strings.Split(tok, ":")
		for i := range parts {
			parts[i] = t.token(parts[i], strict)
		}
		return strings.Join(parts, ":")
	}
	if i := strings.LastIndexByte(tok, '.'); i > 0 && fileExt[strings.ToLower(tok[i+1:])] &&
		!strings.Contains(tok[:i], ".") && reIdent.MatchString(tok[:i]) {
		return t.fileName(tok[:i], tok[i:], strict)
	}
	if strings.Contains(tok, ".") && !reNumeric.MatchString(tok) {
		parts := strings.Split(tok, ".")
		allIdent, anyKnown, allBuiltin := true, false, true
		for _, p := range parts {
			up := strings.ToUpper(p)
			if !reIdent.MatchString(p) {
				allIdent = false
			}
			if t.names.Known(up) {
				anyKnown = true
			}
			if !t.d.Kept(up) {
				allBuiltin = false
			}
		}
		if !(allIdent && (anyKnown || allBuiltin)) && reHostName.MatchString(tok) && isAlpha(parts[len(parts)-1]) {
			return t.host(tok)
		}
		for i, p := range parts {
			parts[i] = t.word(p, strict)
		}
		return strings.Join(parts, ".")
	}
	return t.word(tok, strict)
}

// looksLikePath — токен с «/» похож на путь: начинается с корня, домашнего или текущего каталога, буквы диска,
// содержит две косые и больше или кончается именем файла с расширением.
func looksLikePath(tok string) bool {
	switch {
	case strings.HasPrefix(tok, "/"), strings.HasPrefix(tok, "~"), strings.HasPrefix(tok, "./"),
		strings.HasPrefix(tok, "../"), len(tok) > 2 && tok[1] == ':':
		return true
	case strings.Count(tok, "/") >= 2:
		return true
	}
	last := tok[strings.LastIndexByte(tok, '/')+1:]
	if i := strings.LastIndexByte(last, '.'); i > 0 && i < len(last)-1 && isAlpha(last[i+1:]) {
		return true
	}
	return false
}

// fileExt — расширения файлов: alert.log, listener.ora, collect.sh — имя файла, а не хост.
var fileExt = map[string]bool{"log": true, "trc": true, "trm": true, "txt": true, "sql": true, "sh": true, "ora": true,
	"dbf": true, "ctl": true, "aud": true, "xml": true, "lst": true, "dmp": true, "par": true, "rsp": true, "arc": true,
	"bkp": true, "out": true, "csv": true, "json": true, "yaml": true, "yml": true, "cfg": true, "conf": true, "ini": true}

// fileName — имя файла в свободном тексте: известное имя целиком (ORDERS.sql) или по частям через «_»
// (alert_<sid>.log) получает псевдоним, остальное остаётся.
func (t *tx) fileName(stem, ext string, strict bool) string {
	if w := t.word(stem, strict); w != stem {
		return w + ext
	}
	parts := strings.Split(stem, "_")
	for i, p := range parts {
		parts[i] = t.word(p, strict)
	}
	return strings.Join(parts, "_") + ext
}

func isAlpha(s string) bool {
	if len(s) < 2 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return true
}

func (t *tx) word(w string, strict bool) string {
	if w == "" || reNumeric.MatchString(w) {
		return w
	}
	if m := reAWRPartition.FindStringSubmatch(w); m != nil {
		return t.awrPartition(m)
	}
	up := strings.ToUpper(w)
	if t.d.Kept(up) {
		return w
	}
	if t.names.Known(up) {
		return t.name(pseud.NSName, t.names.Kind(up, sqllex.Pos{}), up)
	}
	if t.names.HostLabel(up) {
		return t.host(w)
	}
	if strict && !t.d.ParamWord(up) && !strings.HasPrefix(w, "-") {
		if strings.Contains(w, "-") {
			return t.name(pseud.NSApp, pseud.KindUnknown, w)
		}
		return t.name(pseud.NSName, pseud.KindUnknown, up)
	}
	return w
}

// param — значение параметра экземпляра; row — строка проверки (vartype у PostgreSQL).
func (t *tx) param(name, v string, row map[string]string) string {
	if t.pg {
		return t.pgParam(name, v, row)
	}
	n := strings.ToLower(name)
	switch {
	case t.d.ParamSafe(n):
		return v
	case n == "db_name" || n == "db_unique_name" || n == "instance_name":
		return t.name(pseud.NSName, pseud.KindDB, strings.ToUpper(strings.TrimSpace(v)))
	case n == "service_names":
		parts := strings.Split(v, ",")
		for i, p := range parts {
			lead := p[:len(p)-len(strings.TrimLeft(p, " "))]
			parts[i] = lead + t.name(pseud.NSName, pseud.KindService, strings.ToUpper(strings.TrimSpace(p)))
		}
		return strings.Join(parts, ",")
	case n == "db_domain":
		return t.host(strings.TrimSpace(v))
	}
	return t.text(v, true)
}

// isIPLiteral — IPv4 или IPv6 адрес (net.ParseIP), в том числе 0.0.0.0 и ::.
func isIPLiteral(v string) bool { return net.ParseIP(strings.TrimSpace(v)) != nil }
