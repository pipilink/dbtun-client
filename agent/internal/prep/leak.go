package prep

import (
	"fmt"
	"github.com/pipilink/dbtun/agent/internal/dict"
	"sort"
	"strings"
	"unicode"
)

func wordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '$' || r == '#'
}

func isWord(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !wordRune(r) {
			return false
		}
	}
	return true
}

// Hit — найденное в выходе настоящее имя.
type Hit struct {
	Where string // файл:строка:поле
	Term  string
	Kind  string
}

// leakScanner — детектор утечек (pseudonymization.md, 5, шаг 6): ищет настоящие имена в выходе, с границами слова,
// без учёта регистра.
type leakScanner struct {
	d        *dict.Dict
	strict   map[string]string
	warn     map[string]string
	hostSubs []string
	digits   []string // DBID: ищется и внутри слов, по границам цифр
	Hits     []Hit
	NHits    int
	Warn     map[string]int // термин (вид) → число находок
	WarnAt   map[string]string
}

func newLeakScanner(d *dict.Dict, strict, warn map[string]string, hostSubs, digits []string) *leakScanner {
	return &leakScanner{d: d, strict: strict, warn: warn, hostSubs: hostSubs, digits: digits, Warn: map[string]int{},
		WarnAt: map[string]string{}}
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

func before(s string, i int) byte {
	if i == 0 {
		return 0
	}
	return s[i-1]
}

// isLabel — метка, которую поставил сам dbtun-prep: ?s1, ?n2, ?d3, ?i4 (литералы) и :b1 (bind). Совпадение метки
// с именем клиента (колонка N11, схема S1) — не утечка.
func isLabel(w string, prev byte) bool {
	if len(w) < 2 || !(prev == '?' && strings.IndexByte("sndix", w[0]) >= 0 || prev == ':' && w[0] == 'b') {
		return false
	}
	for i := 1; i < len(w); i++ {
		if !isDigit(w[i]) {
			return false
		}
	}
	return true
}

func (l *leakScanner) hit(where, term, kind string) {
	l.NHits++
	if len(l.Hits) < 50 {
		l.Hits = append(l.Hits, Hit{Where: where, Term: term, Kind: kind})
	}
}

// Scan проверяет одну строку выхода; where вычисляется лениво.
func (l *leakScanner) Scan(s string, where func() string) { l.scan(s, where, true) }

// ScanStrict — то же без предупреждений: поле из словаря СУБД (класс enum, param_value — имя и значение параметра).
// Слово port в имени параметра или key в server.key — не колонка клиента с тем же именем; строгие виды (схема,
// пользователь, база, хост) ищутся и здесь.
func (l *leakScanner) ScanStrict(s string, where func() string) { l.scan(s, where, false) }

func (l *leakScanner) scan(s string, where func() string, warn bool) {
	if s == "" {
		return
	}
	start := -1
	prevWord, prevEnd := "", -1 // предыдущее слово и позиция сразу за ним
	check := func(w string, at int, prev, next byte) {
		if len(w) < 3 || isLabel(w, prev) {
			return
		}
		// член встроенного пакета (DBMS_SQLTUNE.SELECT_CURSOR_CACHE, SYS.DBMS_ASSERT.SCHEMA_NAME) преобразование
		// оставляет как есть (3.3): совпадение с колонкой или процедурой клиента — не утечка; строгие виды ищутся
		member := prev == '.' && prevEnd == at-1 && l.d != nil && l.d.IsBuiltinObject(strings.ToUpper(prevWord))
		// общий компонент пути (/u01/app/oracle) преобразование оставляет как есть (4.4): внутри пути совпадение
		// с именем клиента (схема APP) — не утечка; вне пути то же слово ищется как обычно
		if (prev == '/' || prev == '\\' || next == '/' || next == '\\') && l.d.PathCommon(w) {
			return
		}
		up := strings.ToUpper(w)
		if k, ok := l.strict[up]; ok {
			l.hit(where(), up, k)
		} else if k, ok := l.warn[up]; ok && warn && !member {
			key := up + " (" + k + ")"
			if l.Warn[key] == 0 {
				l.WarnAt[key] = where()
			}
			l.Warn[key]++
		}
	}
	for i, r := range s {
		if wordRune(r) {
			if start < 0 {
				start = i
			}
		} else if start >= 0 {
			check(s[start:i], start, before(s, start), s[i])
			prevWord, prevEnd = s[start:i], i
			start = -1
		}
	}
	if start >= 0 {
		check(s[start:], start, before(s, start), 0)
	}
	for _, d := range l.digits {
		for off := 0; ; {
			j := strings.Index(s[off:], d)
			if j < 0 {
				break
			}
			a, b := off+j, off+j+len(d)
			if (a == 0 || !isDigit(s[a-1])) && (b == len(s) || !isDigit(s[b])) {
				l.hit(where(), d, "D")
				break
			}
			off = a + 1
		}
	}
	if len(l.hostSubs) > 0 && strings.ContainsAny(s, ".-") {
		low := strings.ToLower(s)
		for _, h := range l.hostSubs {
			for off := 0; ; {
				j := strings.Index(low[off:], h)
				if j < 0 {
					break
				}
				a, b := off+j, off+j+len(h)
				if (a == 0 || !wordRune(rune(low[a-1]))) && (b == len(low) || !wordRune(rune(low[b]))) {
					l.hit(where(), h, "H")
					break
				}
				off = a + 1
			}
		}
	}
}

// Refusal — упаковка остановлена: наружу ничего не ушло.
type Refusal struct {
	Reasons []string
}

func (r *Refusal) Error() string {
	return "refused:\n  - " + strings.Join(r.Reasons, "\n  - ")
}

func (l *leakScanner) refusal() *Refusal {
	if l.NHits == 0 {
		return nil
	}
	r := &Refusal{}
	r.Reasons = append(r.Reasons, fmt.Sprintf("real names found in the output: %d (schema, user, database, host, "+
		"service); first ones:", l.NHits))
	for _, h := range l.Hits {
		r.Reasons = append(r.Reasons, fmt.Sprintf("%s: %s (%s)", h.Where, h.Term, h.Kind))
	}
	return r
}

func (l *leakScanner) warnings() []string {
	keys := make([]string, 0, len(l.Warn))
	for k := range l.Warn {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if l.Warn[keys[i]] != l.Warn[keys[j]] {
			return l.Warn[keys[i]] > l.Warn[keys[j]]
		}
		return keys[i] < keys[j]
	})
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, fmt.Sprintf("%s: %d, first at %s", k, l.Warn[k], l.WarnAt[k]))
	}
	return out
}
