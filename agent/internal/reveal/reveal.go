package reveal

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/pipilink/dbtun/agent/internal/keys"
	"github.com/pipilink/dbtun/agent/internal/namemap"
	"github.com/pipilink/dbtun/agent/internal/pseud"
)

// Место псевдонима в скрипте SQL*Plus.
type place int

const (
	inCode    place = iota // голый идентификатор: Oracle поднимет регистр
	inQuoted               // "…": точный регистр
	inLiteral              // '…': значение или текст динамического SQL (генератор ставит имена в "…")
	inComment              // -- …, /* … */, prompt, remark, \echo (psql): только показ
)

func (p place) String() string {
	return [...]string{"code", "quoted identifier", "string literal", "comment"}[p]
}

// Mode — что раскрывается: скрипт (все проверки) или текст для чтения (шаги, заголовки).
type Mode int

const (
	Script Mode = iota
	Text
)

const bodyAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

var (
	kinds2   = []string{"TS", "IP"}
	kinds1   = "DHNSROTVMIPQYLCXAF"
	reName   = regexp.MustCompile(`^[A-Za-z0-9_$#]{1,128}$`)
	reOrd    = regexp.MustCompile(`^[A-Z][A-Z0-9_$#]{0,127}$`)
	rePGOrd  = regexp.MustCompile(`^[a-z_][a-z0-9_$]{0,62}$`)
	reDBID   = regexp.MustCompile(`^[0-9]{1,20}$`)
	rePath   = regexp.MustCompile(`^[A-Za-z0-9_.$#+-]{1,255}$`)
	reHost   = regexp.MustCompile(`^[a-z0-9.-]{1,253}$`)
	reIP     = regexp.MustCompile(`^[0-9a-fA-F.:]{2,45}$`)
	reSHAHex = regexp.MustCompile(`^[0-9a-f]{12,64}$`)
)

func isWord(c byte) bool {
	return c == '_' || c == '$' || c == '#' || (c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}

func isBody(c byte) bool { return strings.IndexByte(bodyAlphabet, c) >= 0 }

// match — псевдоним «префикс_тело», начинающийся в позиции i (без проверки границ); длина или 0.
func match(t string, i int) (kind, body string, n int) {
	try := func(k string) bool {
		j := i + len(k)
		if !strings.HasPrefix(t[i:], k) || j+11 > len(t) || t[j] != '_' {
			return false
		}
		for x := j + 1; x < j+11; x++ {
			if !isBody(t[x]) {
				return false
			}
		}
		kind, body, n = k, t[j+1:j+11], len(k)+11
		return true
	}
	for _, k := range kinds2 {
		if try(k) {
			return
		}
	}
	if i < len(t) && strings.IndexByte(kinds1, t[i]) >= 0 {
		try(t[i : i+1])
	}
	return
}

// bounded — псевдоним в позиции i, отделённый от соседних знаков (не часть другого идентификатора).
func bounded(t string, i int) (kind, body string, n int) {
	if i > 0 && isWord(t[i-1]) {
		return "", "", 0
	}
	kind, body, n = match(t, i)
	if n > 0 && i+n < len(t) && isWord(t[i+n]) {
		return "", "", 0
	}
	return
}

// places размечает каждый байт скрипта SQL*Plus: код, "…", '…' или комментарий (включая строки prompt и remark).
func places(t string) []place {
	out := make([]place, len(t))
	st := inCode
	lineStart := true
	for i := 0; i < len(t); i++ {
		c := t[i]
		switch st {
		case inCode:
			if lineStart {
				j := i
				for j < len(t) && (t[j] == ' ' || t[j] == '\t') {
					j++
				}
				w := strings.ToLower(t[j:min(len(t), j+8)])
				if strings.HasPrefix(w, "prompt") || strings.HasPrefix(w, "remark") || strings.HasPrefix(w, "rem ") ||
					strings.HasPrefix(w, "pro ") || strings.HasPrefix(w, `\echo`) {
					for i < len(t) && t[i] != '\n' {
						out[i] = inComment
						i++
					}
					lineStart = true
					continue
				}
				lineStart = false
			}
			switch {
			case c == '\n':
				lineStart = true
			case c == '-' && i+1 < len(t) && t[i+1] == '-':
				for i < len(t) && t[i] != '\n' {
					out[i] = inComment
					i++
				}
				lineStart = true
				continue
			case c == '/' && i+1 < len(t) && t[i+1] == '*':
				out[i] = inComment
				st = inComment
				continue
			case c == '\'':
				out[i] = inLiteral
				st = inLiteral
				continue
			case c == '"':
				out[i] = inQuoted
				st = inQuoted
				continue
			}
			out[i] = inCode
		case inLiteral:
			out[i] = inLiteral
			if c == '\'' {
				if i+1 < len(t) && t[i+1] == '\'' {
					out[i+1] = inLiteral
					i++
				} else {
					st = inCode
				}
			}
		case inQuoted:
			out[i] = inQuoted
			if c == '"' {
				st = inCode
			}
		case inComment: // /* … */
			out[i] = inComment
			if c == '*' && i+1 < len(t) && t[i+1] == '/' {
				out[i+1] = inComment
				i++
				st = inCode
			}
		}
	}
	return out
}

// Use — раскрытый псевдоним.
type Use struct {
	Pseudonym string
	Name      string
	NS        string
	Count     int
}

// Revealer — раскрытие по ключу и карте одного клиента.
type Revealer struct {
	pg       bool // карточка PostgreSQL: имена — форма forms.postgres (точная), скрипт psql
	key      []byte
	m        *namemap.Map
	uses     map[string]*Use
	warnings map[string]bool
	reasons  []string
}

// New — раскрытие на ключе клиента и его карте имён (карточка Oracle).
func New(k *keys.Key, m *namemap.Map) *Revealer {
	return &Revealer{key: k.Pseud(), m: m, uses: map[string]*Use{}, warnings: map[string]bool{}}
}

// NewFor — раскрытие для карточки СУБД dbms (oracle, postgres).
func NewFor(k *keys.Key, m *namemap.Map, dbms string) *Revealer {
	r := New(k, m)
	r.pg = dbms == pseud.Postgres
	return r
}

// form — форма имени в карте для диалекта карточки и значение, от которого считалось тело.
func (r *Revealer) form(e *namemap.Entry) (form, in string, ok bool) {
	if r.pg {
		if f, has := e.Forms[pseud.Postgres]; has && f != "" {
			if e.NS == pseud.NSName {
				return f, pseud.PGNorm(f), true
			}
			return f, f, true
		}
		if e.NS != pseud.NSName { // хосты, адреса, DBID — форма не зависит от СУБД
			f, has := e.Forms[pseud.Oracle]
			return f, f, has && f != ""
		}
		return "", "", false
	}
	f, has := e.Forms[pseud.Oracle]
	return f, f, has && f != ""
}

func (r *Revealer) fail(format string, a ...any) {
	r.reasons = append(r.reasons, fmt.Sprintf(format, a...))
}

// nsFor — пространство имён, допустимое для префикса.
func nsOK(kind, ns string) bool {
	switch kind {
	case "D":
		return ns == pseud.NSName || ns == pseud.NSDBID
	case "H":
		return ns == pseud.NSHost
	case "IP":
		return ns == pseud.NSIP
	case "F":
		return ns == pseud.NSPath
	case "A":
		return ns == pseud.NSApp
	case "O":
		return ns == pseud.NSOSUser
	}
	return ns == pseud.NSName
}

// resolve — настоящее значение псевдонима по карте с пересчётом тела на ключе; "" и причина в r.reasons — отказ.
func (r *Revealer) resolve(where, kind, body string) (string, string) {
	ps := kind + "_" + body
	e, ok := r.m.Entries[body]
	if !ok {
		r.fail("%s: unknown pseudonym %s (not in the name map: another key, or the map of another installation — "+
			"dbtun-prep map merge)", where, ps)
		return "", ""
	}
	form, in, ok := r.form(e)
	if !ok {
		dialect := "Oracle"
		if r.pg {
			dialect = "PostgreSQL"
		}
		r.fail("%s: map entry of %s has no %s form", where, ps, dialect)
		return "", ""
	}
	if e.C > 0 {
		in = form + "|" + strconv.Itoa(e.C)
	}
	if pseud.RawBody(r.key, e.NS, in) != body {
		r.fail("%s: map entry of %s does not match the key (the map was changed or belongs to another key)", where, ps)
		return "", ""
	}
	if !nsOK(kind, e.NS) {
		r.fail("%s: %s is a %s name in the map, the prefix %s_ does not fit", where, ps, e.NS, kind)
		return "", ""
	}
	known := false
	for _, k := range e.Kinds {
		known = known || k == kind
	}
	if !known {
		r.warnings[fmt.Sprintf("%s: prefix %s_ not seen for this name when packing (map kinds %s)", ps, kind,
			strings.Join(e.Kinds, ","))] = true
	}
	v := form
	if e.NS == pseud.NSName && !r.pg {
		v = strings.TrimPrefix(form, "q:")
	}
	return v, e.NS
}

// safe — имя можно вставить в это место скрипта: только знаки, не меняющие разбор, и регистр, который сохранится.
func safe(ns, v string, at place, pg bool) string {
	switch ns {
	case pseud.NSName:
		if !reName.MatchString(v) {
			return "not a plain identifier (letters, digits, _ $ #; the card needs manual steps)"
		}
		if pg && at == inCode && !rePGOrd.MatchString(v) {
			return "not lower case and stands outside quotes in the script: PostgreSQL would change its case"
		}
		if !pg && at == inCode && !reOrd.MatchString(v) {
			return "not upper case and stands outside quotes in the script: Oracle would change its case"
		}
	case pseud.NSDBID:
		if !reDBID.MatchString(v) {
			return "not a DBID"
		}
	case pseud.NSPath, pseud.NSHost, pseud.NSIP:
		re := map[string]*regexp.Regexp{pseud.NSPath: rePath, pseud.NSHost: reHost, pseud.NSIP: reIP}[ns]
		if !re.MatchString(v) {
			return "has characters not allowed in a script"
		}
		if at == inCode {
			return "a " + ns + " outside a string literal"
		}
	default:
		return "a " + ns + " name is never expected in a script"
	}
	return ""
}

// Reveal раскрывает текст; where — имя для сообщений (apply.sql). Ошибки копятся до Err.
func (r *Revealer) Reveal(where, t string, mode Mode) string {
	var at []place
	if mode == Script {
		at = places(t)
	}
	var b strings.Builder
	b.Grow(len(t) + len(t)/4)
	inserted := map[string]bool{}
	last := 0
	for i := 0; i < len(t); {
		kind, body, n := bounded(t, i)
		if n == 0 {
			i++
			continue
		}
		line := 1 + strings.Count(t[:i], "\n")
		loc := fmt.Sprintf("%s:%d", where, line)
		v, ns := r.resolve(loc, kind, body)
		if v != "" && mode == Script {
			why := safe(ns, v, at[i], r.pg)
			// динамический SQL Oracle (execute immediate); генератор PostgreSQL имён в динамический SQL не ставит
			if why == "" && !r.pg && ns == pseud.NSName && at[i] == inLiteral && !reOrd.MatchString(v) && dynamic(t, i, n) {
				why = "not upper case and stands in dynamic SQL without double quotes: Oracle would change its case"
			}
			if why != "" {
				r.fail("%s: %s_%s (%s): the name %q is %s", loc, kind, body, at[i], v, why)
				v = ""
			}
		}
		if mode == Script {
			r.glued(where, t, last, i)
		}
		if v == "" {
			v = t[i : i+n]
		} else {
			ps := kind + "_" + body
			u := r.uses[ps]
			if u == nil {
				u = &Use{Pseudonym: ps, Name: v, NS: ns}
				r.uses[ps] = u
			}
			u.Count++
			inserted[v] = true
		}
		b.WriteString(t[last:i])
		b.WriteString(v)
		i += n
		last = i
	}
	b.WriteString(t[last:])
	out := b.String()
	// склеенный и оставшийся псевдоним опасны только в исполняемом скрипте; в тексте для чтения (шаги, отчёт)
	// такой токен просто остаётся как есть — как при показе в браузере
	if mode == Script {
		r.glued(where, t, last, len(t))
		r.residual(where, out, inserted)
		for i := 0; i < len(out); i++ {
			if out[i] >= 0x80 {
				r.fail("%s: non-ASCII text after reveal (line %d)", where, 1+strings.Count(out[:i], "\n"))
				break
			}
		}
	}
	return out
}

// dynamic — псевдоним в позиции i стоит в тексте динамического SQL (строка с execute immediate) не в "…": там имя
// разбирается как голый идентификатор. В сравнении со словарём ('…' как значение) регистр сохраняется.
func dynamic(t string, i, n int) bool {
	if i > 0 && t[i-1] == '"' && i+n < len(t) && t[i+n] == '"' {
		return false
	}
	start := strings.LastIndexByte(t[:i], '\n') + 1
	end := strings.IndexByte(t[i:], '\n')
	if end < 0 {
		end = len(t) - i
	}
	return strings.Contains(strings.ToLower(t[start:i+end]), "execute immediate")
}

// glued — псевдоним из карты, склеенный с соседними знаками (T_…X, AT_…): так его не раскрыть — отказ.
func (r *Revealer) glued(where, t string, from, to int) {
	for i := from; i < to; i++ {
		kind, body, n := match(t, i)
		if n == 0 || i+n > to {
			continue
		}
		if _, ok := r.m.Entries[body]; ok {
			r.fail("%s:%d: pseudonym %s_%s is glued to other characters", where, 1+strings.Count(t[:i], "\n"), kind, body)
		}
	}
}

// residual — после замены не осталось псевдонимов из карты (кроме настоящих имён, похожих на псевдоним).
func (r *Revealer) residual(where, out string, inserted map[string]bool) {
	for i := 0; i < len(out); i++ {
		kind, body, n := bounded(out, i)
		if n == 0 {
			continue
		}
		if _, ok := r.m.Entries[body]; ok && !inserted[out[i:i+n]] {
			r.fail("%s:%d: pseudonym %s_%s left after reveal", where, 1+strings.Count(out[:i], "\n"), kind, body)
		}
		i += n - 1
	}
}

// Err — отказ со всеми причинами или nil.
func (r *Revealer) Err() error {
	if len(r.reasons) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var rs []string
	for _, s := range r.reasons {
		if !seen[s] {
			seen[s] = true
			rs = append(rs, s)
		}
	}
	if len(rs) > 20 {
		rs = append(rs[:20], fmt.Sprintf("… and %d more", len(rs)-20))
	}
	return &Refusal{Reasons: rs}
}

// Uses — раскрытые псевдонимы по алфавиту.
func (r *Revealer) Uses() []Use {
	out := make([]Use, 0, len(r.uses))
	for _, u := range r.uses {
		out = append(out, *u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Pseudonym < out[j].Pseudonym })
	return out
}

// Warnings — замечания, не останавливающие раскрытие.
func (r *Revealer) Warnings() []string {
	out := make([]string, 0, len(r.warnings))
	for w := range r.warnings {
		out = append(out, w)
	}
	sort.Strings(out)
	return out
}
