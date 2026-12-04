// Package sqllex — лексер Oracle и PostgreSQL для текстов SQL и предикатов планов (pseudonymization.md, 4.2 и 16).
// Он идёт по токенам и не строит дерево разбора. Всё, что не встроено, заменяется: имена — псевдонимами
// (через Env.Name), литералы — метками ?s1, ?n1, ?d1, ?i1, bind — :b1, комментарии удаляются.
package sqllex

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Kind — вид токена.
type Kind int

const (
	WS Kind = iota
	LineComment
	BlockComment
	Hint     // /*+ … */, Val — содержимое
	LineHint // --+ …, Val — содержимое
	Ident    // Val — в верхнем регистре
	QIdent   // "…", Val — содержимое
	String   // '…', q'[…]', N'…'; Val — содержимое
	Number
	Bind // :имя, :1; Val — имя в верхнем регистре
	Op
	DateLit     // DATE '…', TIMESTAMP '…'
	IntervalLit // INTERVAL '…'
	Param       // PostgreSQL: $1 — параметр (в pg_stat_statements — константа после нормализации); остаётся
	BitLit      // PostgreSQL: B'…', X'…'
)

// Token — токен и его исходный текст.
type Token struct {
	K   Kind
	Raw string
	Val string
}

func identStart(r rune) bool { return unicode.IsLetter(r) }
func identPart(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '$' || r == '#'
}

var multiOps = []string{"||", "<=", ">=", "<>", "!=", "^=", ":=", "=>", "..", "**"}
var pgMultiOps = []string{"::", "->>", "->", "#>>", "#>", "@>", "<@", "||", "<=", ">=", "<>", "!=", ":=", "=>", ".."}

func pgIdentPart(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '$'
}

var rePGOrdinary = regexp.MustCompile(`^[a-z_][a-z0-9_$]*$`)

// pgKey — нормальная форма имени PostgreSQL (как pseud.PGNorm): обычное — верхним регистром, иное — "q:" + точная
// форма.
func pgKey(exact string) string {
	if rePGOrdinary.MatchString(exact) {
		return strings.ToUpper(exact)
	}
	return "q:" + exact
}

// asciiLower — свёртка имени без кавычек в PostgreSQL: только латиница (в многобайтных кодировках).
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// Tokenize разбивает текст Oracle на токены. Незакрытые строки, кавычки и комментарии тянутся до конца текста.
func Tokenize(s string) []Token { return tokenize(s, false) }

// TokenizePG — то же для PostgreSQL.
func TokenizePG(s string) []Token { return tokenize(s, true) }

func tokenize(s string, pg bool) []Token {
	var out []Token
	i := 0
	n := len(s)
	at := func(j int) rune {
		if j >= n {
			return 0
		}
		r, _ := utf8.DecodeRuneInString(s[j:])
		return r
	}
	for i < n {
		r, w := utf8.DecodeRuneInString(s[i:])
		start := i
		switch {
		case unicode.IsSpace(r):
			for i < n {
				r2, w2 := utf8.DecodeRuneInString(s[i:])
				if !unicode.IsSpace(r2) {
					break
				}
				i += w2
			}
			out = append(out, Token{K: WS, Raw: s[start:i]})
		case strings.HasPrefix(s[i:], "--"):
			j := strings.IndexByte(s[i:], '\n')
			end := n
			if j >= 0 {
				end = i + j
			}
			if strings.HasPrefix(s[i:], "--+") {
				out = append(out, Token{K: LineHint, Raw: s[i:end], Val: s[i+3 : end]})
			} else {
				out = append(out, Token{K: LineComment, Raw: s[i:end]})
			}
			i = end
		case strings.HasPrefix(s[i:], "/*"):
			j := strings.Index(s[i+2:], "*/")
			end, cend := n, n
			if j >= 0 {
				cend = i + 2 + j
				end = cend + 2
			}
			if pg { // в PostgreSQL комментарии вкладываются
				cend, end = pgCommentEnd(s, i)
			}
			if strings.HasPrefix(s[i:], "/*+") {
				out = append(out, Token{K: Hint, Raw: s[i:end], Val: s[min(i+3, cend):cend]})
			} else {
				out = append(out, Token{K: BlockComment, Raw: s[i:end]})
			}
			i = end
		case r == '\'':
			end, val := scanString(s, i+1)
			out = append(out, Token{K: String, Raw: s[i:end], Val: val})
			i = end
		case pg && (r == 'e' || r == 'E') && at(i+1) == '\'':
			end, val := scanEString(s, i+2)
			out = append(out, Token{K: String, Raw: s[i:end], Val: val})
			i = end
		case pg && (r == 'u' || r == 'U') && at(i+1) == '&' && at(i+2) == '\'':
			end, val := scanString(s, i+3)
			out = append(out, Token{K: String, Raw: s[i:end], Val: val})
			i = end
		case pg && (r == 'u' || r == 'U') && at(i+1) == '&' && at(i+2) == '"':
			end, val := scanQuoted(s, i+3)
			out = append(out, Token{K: QIdent, Raw: s[i:end], Val: val})
			i = end
		case pg && (r == 'b' || r == 'B' || r == 'x' || r == 'X') && at(i+1) == '\'':
			end, val := scanString(s, i+2)
			out = append(out, Token{K: BitLit, Raw: s[i:end], Val: val})
			i = end
		case pg && r == '$' && unicode.IsDigit(at(i+1)):
			i++
			for i < n && s[i] >= '0' && s[i] <= '9' {
				i++
			}
			out = append(out, Token{K: Param, Raw: s[start:i]})
		case pg && r == '$' && dollarTag(s, i) != "":
			tag := dollarTag(s, i)
			body := i + len(tag)
			end, val := n, s[body:]
			if j := strings.Index(s[body:], tag); j >= 0 {
				end, val = body+j+len(tag), s[body:body+j]
			}
			out = append(out, Token{K: String, Raw: s[i:end], Val: val})
			i = end
		case !pg && (r == 'q' || r == 'Q') && at(i+1) == '\'':
			end, val := scanQQuote(s, i+2)
			out = append(out, Token{K: String, Raw: s[i:end], Val: val})
			i = end
		case !pg && (r == 'n' || r == 'N') && (at(i+1) == 'q' || at(i+1) == 'Q') && at(i+2) == '\'':
			end, val := scanQQuote(s, i+3)
			out = append(out, Token{K: String, Raw: s[i:end], Val: val})
			i = end
		case (r == 'n' || r == 'N') && at(i+1) == '\'':
			end, val := scanString(s, i+2)
			out = append(out, Token{K: String, Raw: s[i:end], Val: val})
			i = end
		case pg && r == '"':
			end, val := scanQuoted(s, i+1)
			out = append(out, Token{K: QIdent, Raw: s[i:end], Val: val})
			i = end
		case r == '"':
			j := strings.IndexByte(s[i+1:], '"')
			end, val := n, s[i+1:]
			if j >= 0 {
				end, val = i+1+j+1, s[i+1:i+1+j]
			}
			out = append(out, Token{K: QIdent, Raw: s[i:end], Val: val})
			i = end
		case pg && (unicode.IsDigit(r) || (r == '.' && unicode.IsDigit(at(i+1)))):
			i = scanNumberPG(s, i)
			out = append(out, Token{K: Number, Raw: s[start:i]})
		case unicode.IsDigit(r) || (r == '.' && unicode.IsDigit(at(i+1))):
			i = scanNumber(s, i)
			out = append(out, Token{K: Number, Raw: s[start:i]})
		case pg && (unicode.IsLetter(r) || r == '_'):
			for i < n {
				r2, w2 := utf8.DecodeRuneInString(s[i:])
				if !pgIdentPart(r2) {
					break
				}
				i += w2
			}
			out = append(out, Token{K: Ident, Raw: s[start:i], Val: strings.ToUpper(s[start:i])})
		case pg:
			op := ""
			for _, m := range pgMultiOps {
				if strings.HasPrefix(s[i:], m) {
					op = m
					break
				}
			}
			if op == "" {
				op = s[i : i+w]
			}
			i += len(op)
			out = append(out, Token{K: Op, Raw: op})
		case r == ':' && at(i+1) == '"':
			j := strings.IndexByte(s[i+2:], '"')
			end, val := n, s[i+2:]
			if j >= 0 {
				end, val = i+2+j+1, s[i+2:i+2+j]
			}
			out = append(out, Token{K: Bind, Raw: s[i:end], Val: val})
			i = end
		case r == ':' && identPart(at(i+1)):
			i += w
			for i < n {
				r2, w2 := utf8.DecodeRuneInString(s[i:])
				if !identPart(r2) {
					break
				}
				i += w2
			}
			out = append(out, Token{K: Bind, Raw: s[start:i], Val: strings.ToUpper(s[start+1 : i])})
		case identStart(r):
			for i < n {
				r2, w2 := utf8.DecodeRuneInString(s[i:])
				if !identPart(r2) {
					break
				}
				i += w2
			}
			out = append(out, Token{K: Ident, Raw: s[start:i], Val: strings.ToUpper(s[start:i])})
		default:
			op := ""
			for _, m := range multiOps {
				if strings.HasPrefix(s[i:], m) {
					op = m
					break
				}
			}
			if op == "" {
				op = s[i : i+w]
			}
			i += len(op)
			out = append(out, Token{K: Op, Raw: op})
		}
	}
	return mergeLiterals(out, pg)
}

// pgCommentEnd — конец вложенного комментария PostgreSQL с позиции i ("/*"): конец содержимого и токена.
func pgCommentEnd(s string, i int) (int, int) {
	depth := 0
	for j := i; j < len(s)-1; j++ {
		switch {
		case s[j] == '/' && s[j+1] == '*':
			depth++
			j++
		case s[j] == '*' && s[j+1] == '/':
			depth--
			j++
			if depth == 0 {
				return j - 1, j + 1
			}
		}
	}
	return len(s), len(s)
}

// scanEString — строка E'…' PostgreSQL: обратная косая экранирует следующий знак.
func scanEString(s string, i int) (int, string) {
	var sb strings.Builder
	for i < len(s) {
		switch {
		case s[i] == '\\' && i+1 < len(s):
			sb.WriteByte(s[i+1])
			i += 2
			continue
		case s[i] == '\'':
			if i+1 < len(s) && s[i+1] == '\'' {
				sb.WriteByte('\'')
				i += 2
				continue
			}
			return i + 1, sb.String()
		}
		sb.WriteByte(s[i])
		i++
	}
	return len(s), sb.String()
}

// scanQuoted — имя в кавычках PostgreSQL: "" внутри — кавычка.
func scanQuoted(s string, i int) (int, string) {
	var sb strings.Builder
	for i < len(s) {
		if s[i] == '"' {
			if i+1 < len(s) && s[i+1] == '"' {
				sb.WriteByte('"')
				i += 2
				continue
			}
			return i + 1, sb.String()
		}
		sb.WriteByte(s[i])
		i++
	}
	return len(s), sb.String()
}

// dollarTag — открывающий тег строки в долларах ($$ или $тег$) с позиции i или "".
func dollarTag(s string, i int) string {
	j := i + 1
	for j < len(s) {
		c := s[j]
		if c == '$' {
			return s[i : j+1]
		}
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || (j > i+1 && c >= '0' && c <= '9') || c >= 0x80) {
			return ""
		}
		j++
	}
	return ""
}

// scanNumberPG — число PostgreSQL: 1_000, 0x1F, 0o17, 0b101, 1.5e3.
func scanNumberPG(s string, i int) int {
	n := len(s)
	if i+1 < n && s[i] == '0' && strings.IndexByte("xXoObB", s[i+1]) >= 0 {
		j := i + 2
		for j < n && (isHex(s[j]) || s[j] == '_') {
			j++
		}
		if j > i+2 {
			return j
		}
	}
	digits := func() {
		for i < n && (s[i] >= '0' && s[i] <= '9' || s[i] == '_' && i+1 < n && s[i+1] >= '0' && s[i+1] <= '9') {
			i++
		}
	}
	digits()
	if i < n && s[i] == '.' && !(i+1 < n && s[i+1] == '.') {
		i++
		digits()
	}
	if i < n && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < n && (s[j] == '+' || s[j] == '-') {
			j++
		}
		if j < n && s[j] >= '0' && s[j] <= '9' {
			i = j
			digits()
		}
	}
	return i
}

func isHex(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }

func scanString(s string, i int) (int, string) {
	var sb strings.Builder
	for i < len(s) {
		if s[i] == '\'' {
			if i+1 < len(s) && s[i+1] == '\'' {
				sb.WriteByte('\'')
				i += 2
				continue
			}
			return i + 1, sb.String()
		}
		sb.WriteByte(s[i])
		i++
	}
	return len(s), sb.String()
}

func scanQQuote(s string, i int) (int, string) {
	if i >= len(s) {
		return len(s), ""
	}
	d, w := utf8.DecodeRuneInString(s[i:])
	closing := d
	switch d {
	case '[':
		closing = ']'
	case '{':
		closing = '}'
	case '(':
		closing = ')'
	case '<':
		closing = '>'
	}
	term := string(closing) + "'"
	j := strings.Index(s[i+w:], term)
	if j < 0 {
		return len(s), s[i+w:]
	}
	return i + w + j + len(term), s[i+w : i+w+j]
}

func scanNumber(s string, i int) int {
	n := len(s)
	digits := func() {
		for i < n && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	}
	digits()
	if i < n && s[i] == '.' && !(i+1 < n && s[i+1] == '.') {
		i++
		digits()
	}
	if i < n && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < n && (s[j] == '+' || s[j] == '-') {
			j++
		}
		if j < n && s[j] >= '0' && s[j] <= '9' {
			i = j
			digits()
		}
	}
	if i < n && strings.ContainsRune("fFdD", rune(s[i])) && !(i+1 < n && identPart(rune(s[i+1]))) {
		i++
	}
	return i
}

// mergeLiterals склеивает DATE '…', TIMESTAMP '…', INTERVAL '…' в один токен (PostgreSQL — ещё TIME, TIMESTAMPTZ).
func mergeLiterals(in []Token, pg bool) []Token {
	out := make([]Token, 0, len(in))
	for i := 0; i < len(in); i++ {
		t := in[i]
		if t.K == Ident && (t.Val == "DATE" || t.Val == "TIMESTAMP" || t.Val == "INTERVAL" ||
			pg && (t.Val == "TIME" || t.Val == "TIMESTAMPTZ" || t.Val == "TIMETZ")) {
			j := i + 1
			if j < len(in) && in[j].K == WS {
				j++
			}
			if j < len(in) && in[j].K == String {
				k := DateLit
				if t.Val == "INTERVAL" {
					k = IntervalLit
				}
				var raw strings.Builder
				for _, x := range in[i : j+1] {
					raw.WriteString(x.Raw)
				}
				out = append(out, Token{K: k, Raw: raw.String(), Val: in[j].Val})
				i = j
				continue
			}
		}
		out = append(out, t)
	}
	return out
}

// Pos — соседи имени: стоит ли перед ним или после него точка, скобка.
type Pos struct {
	PrevDot, NextDot, NextParen bool
}

// Env — словарь и способ получить псевдоним.
type Env struct {
	Kept      func(norm string) bool // ключевые слова, функции, встроенные имена
	IsKeyword func(norm string) bool // синтаксис: не может быть алиасом
	IsHint    func(norm string) bool
	// BuiltinObject — встроенный пакет или представление: имя после него через точку не псевдонимизируется.
	BuiltinObject func(norm string) bool
	// Name возвращает псевдоним. norm — имя в верхнем регистре (для обычного) или точная форма (quoted=true).
	// PostgreSQL: norm — нормальная форма (обычное — верхним регистром, иное — "q:" + точная форма).
	Name func(norm string, quoted bool, pos Pos) string
	// Postgres — диалект PostgreSQL: $1, ::, E'…', $$…$$, вложенные комментарии, без bind :имя.
	Postgres bool
}

func (e *Env) tokenize(s string) []Token { return tokenize(s, e.Postgres) }

// qnorm — ключ имени в кавычках для алиасов и словаря: в PostgreSQL "orders" — то же, что orders.
func (e *Env) qnorm(v string) string {
	if e.Postgres && rePGOrdinary.MatchString(v) {
		return strings.ToUpper(v)
	}
	return v
}

// Result — текст и счётчики замен.
type Result struct {
	Text                                           string
	Names, Aliases, Strings, Numbers, Dates, Binds int
	Comments                                       int
}

var reOrdinary = regexp.MustCompile(`^[A-Z][A-Z0-9_$#]*$`)

func significant(k Kind) bool {
	return k != WS && k != LineComment && k != BlockComment && k != Hint && k != LineHint
}

// pgClause — слова PostgreSQL, после которых алиаса таблицы нет.
var pgClause = map[string]bool{"LIMIT": true, "OFFSET": true, "WINDOW": true, "EXCEPT": true, "FETCH": true,
	"CONFLICT": true, "DO": true}

var fromLike = map[string]bool{"FROM": true, "JOIN": true, "UPDATE": true, "INTO": true, "USING": true,
	"DELETE": true}
var clauseWords = map[string]bool{"SELECT": true, "FROM": true, "WHERE": true, "GROUP": true, "HAVING": true,
	"ORDER": true, "JOIN": true, "ON": true, "USING": true, "INTO": true, "UPDATE": true, "SET": true, "VALUES": true,
	"CONNECT": true, "START": true, "MODEL": true, "WITH": true, "RETURNING": true, "WHEN": true, "THEN": true,
	"UNION": true, "INTERSECT": true, "MINUS": true, "DELETE": true, "INSERT": true, "MERGE": true}

// TableAliases находит алиасы таблиц: имя сразу после ссылки на таблицу в FROM, JOIN, UPDATE, INTO, USING.
// Возвращает имена в порядке первого появления (обычные — в верхнем регистре).
func TableAliases(text string, env *Env) []string {
	var sig []Token
	for _, t := range env.tokenize(text) {
		if significant(t.K) {
			sig = append(sig, t)
		}
	}
	clause := []string{""}
	seen := map[string]bool{}
	var out []string
	for i, t := range sig {
		d := len(clause) - 1
		switch {
		case t.K == Op && t.Raw == "(":
			clause = append(clause, "")
			continue
		case t.K == Op && t.Raw == ")":
			if d > 0 {
				clause = clause[:d]
			}
			continue
		case t.K == Ident && (clauseWords[t.Val] || env.Postgres && pgClause[t.Val]):
			clause[d] = t.Val
			continue
		}
		if !fromLike[clause[d]] || i == 0 {
			continue
		}
		norm := ""
		switch t.K {
		case Ident:
			if env.IsKeyword(t.Val) {
				continue // алиасом может быть любое имя, кроме ключевого слова (даже HTP или DUAL)
			}
			norm = t.Val
		case QIdent:
			norm = env.qnorm(t.Val)
		default:
			continue
		}
		p := sig[i-1]
		okPrev := (p.K == Ident && (!env.IsKeyword(p.Val) || p.Val == "AS")) || p.K == QIdent ||
			(p.K == Op && p.Raw == ")")
		if !okPrev {
			continue
		}
		if i+1 < len(sig) {
			nx := sig[i+1]
			if nx.K == Op && (nx.Raw == "." || nx.Raw == "(" || nx.Raw == "@") {
				continue
			}
		}
		if !seen[norm] {
			seen[norm] = true
			out = append(out, norm)
		}
	}
	return out
}

// Labels — метки алиасов a1, a2… по порядку.
func Labels(aliases []string) map[string]string {
	m := make(map[string]string, len(aliases))
	for i, a := range aliases {
		m[a] = "a" + strconv.Itoa(i+1)
	}
	return m
}

type state struct {
	env     *Env
	aliases map[string]string
	labels  map[Kind]map[string]string
	res     Result
}

func (st *state) label(k Kind, prefix, key string) string {
	m := st.labels[k]
	if m == nil {
		m = map[string]string{}
		st.labels[k] = m
	}
	if l, ok := m[key]; ok {
		return l
	}
	l := prefix + strconv.Itoa(len(m)+1)
	m[key] = l
	switch k {
	case String:
		st.res.Strings++
	case Number:
		st.res.Numbers++
	case DateLit, IntervalLit:
		st.res.Dates++
	case Bind:
		st.res.Binds++
	case BitLit:
		st.res.Strings++
	}
	return l
}

// Transform псевдонимизирует текст. aliases — метки алиасов таблиц (общие для текста и плана одного sql_id).
func Transform(text string, aliases map[string]string, env *Env) Result {
	st := &state{env: env, aliases: aliases, labels: map[Kind]map[string]string{}}
	var sb strings.Builder
	st.emit(&sb, env.tokenize(text), false)
	st.res.Text = sb.String()
	return st.res
}

func (st *state) emit(sb *strings.Builder, toks []Token, inHint bool) {
	prevSig := make([]int, len(toks))
	nextSig := make([]int, len(toks))
	last := -1
	for i, t := range toks {
		prevSig[i] = last
		if significant(t.K) {
			last = i
		}
	}
	last = -1
	for i := len(toks) - 1; i >= 0; i-- {
		nextSig[i] = last
		if significant(toks[i].K) {
			last = i
		}
	}
	isOp := func(j int, op string) bool { return j >= 0 && toks[j].K == Op && toks[j].Raw == op }
	for i, t := range toks {
		pos := Pos{PrevDot: isOp(prevSig[i], "."), NextDot: isOp(nextSig[i], "."),
			NextParen: isOp(nextSig[i], "(")}
		switch t.K {
		case WS:
			sb.WriteString(t.Raw)
		case LineComment:
			st.res.Comments++
		case BlockComment:
			st.res.Comments++
			if m := InternalMarker(t.Raw); m != "" && !st.env.Postgres {
				sb.WriteString("/* " + m + " */") // служебный SQL Oracle: правила его пропускают
			} else {
				sb.WriteByte(' ')
			}
		case Hint, LineHint:
			if inHint {
				continue
			}
			if t.K == Hint {
				sb.WriteString("/*+")
			} else {
				sb.WriteString("--+")
			}
			st.emit(sb, st.env.tokenize(t.Val), true)
			if t.K == Hint {
				sb.WriteString("*/")
			}
		case Ident:
			v := t.Val
			qualBuiltin := false
			if pos.PrevDot && st.env.BuiltinObject != nil {
				if q := prevSig[prevSig[i]]; q >= 0 && toks[q].K == Ident {
					qualBuiltin = st.aliases[toks[q].Val] == "" && st.env.BuiltinObject(toks[q].Val)
				}
			}
			switch {
			case qualBuiltin:
				sb.WriteString(t.Raw)
			case inHint && st.env.IsHint(v):
				sb.WriteString(t.Raw)
			case !pos.PrevDot && st.aliases[v] != "":
				sb.WriteString(st.aliases[v])
				st.res.Aliases++
			case st.env.Kept(v):
				sb.WriteString(t.Raw)
			case st.env.Postgres:
				k := pgKey(asciiLower(t.Raw))
				sb.WriteString(st.env.Name(k, strings.HasPrefix(k, "q:"), pos))
				st.res.Names++
			default:
				sb.WriteString(st.env.Name(v, false, pos))
				st.res.Names++
			}
		case QIdent:
			v := t.Val
			ord := reOrdinary.MatchString(v)
			if st.env.Postgres {
				ord = rePGOrdinary.MatchString(v)
				if ord {
					v = strings.ToUpper(v)
				}
			}
			switch {
			case ord && !pos.PrevDot && st.aliases[v] != "":
				sb.WriteString(st.aliases[v])
				st.res.Aliases++
			case ord && st.env.Kept(v):
				sb.WriteString(t.Raw)
			case st.env.Postgres && !ord:
				sb.WriteString(st.env.Name("q:"+v, true, pos))
				st.res.Names++
			default:
				sb.WriteString(st.env.Name(v, !ord, pos))
				st.res.Names++
			}
		case String:
			sb.WriteString(st.label(String, "?s", t.Val))
		case Number:
			sb.WriteString(st.label(Number, "?n", t.Raw))
		case DateLit:
			sb.WriteString(st.label(DateLit, "?d", t.Val))
		case IntervalLit:
			sb.WriteString(st.label(IntervalLit, "?i", t.Val))
		case Bind:
			sb.WriteString(st.label(Bind, ":b", t.Val))
		case Param:
			sb.WriteString(t.Raw)
		case BitLit:
			sb.WriteString(st.label(BitLit, "?x", t.Val))
		default:
			sb.WriteString(t.Raw)
		}
	}
}

// Метки служебных SQL Oracle в комментариях: разбор SQL Analyze (автонастройка, SPA), динамическая выборка.
// Комментарий с меткой заменяется самой меткой — остальной текст комментария не выходит.
var internalMarkers = []string{"SQL Analyze", "DS_SVC", "OPT_DYN_SAMP"}

// InternalMarker — метка служебного SQL в комментарии или "".
func InternalMarker(comment string) string {
	low := strings.ToLower(comment)
	for _, m := range internalMarkers {
		if strings.Contains(low, strings.ToLower(m)) {
			return m
		}
	}
	return ""
}
