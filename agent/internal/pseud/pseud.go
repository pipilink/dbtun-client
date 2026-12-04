// Package pseud — тела и префиксы псевдонимов (pseudonymization.md, раздел 3).
package pseud

import (
	"crypto/hmac"
	"crypto/sha256"
	"net"
	"regexp"
	"strconv"
	"strings"

	"github.com/pipilink/dbtun/agent/internal/b32"
	"github.com/pipilink/dbtun/agent/internal/namemap"
)

// Пространства имён (ns).
const (
	NSName   = "name"
	NSHost   = "host"
	NSOSUser = "osuser"
	NSApp    = "app"
	NSPath   = "path"
	NSIP     = "ip"
	NSDBID   = "dbid"
)

// Виды (префикс без подчёркивания).
const (
	KindDB         = "D"
	KindHost       = "H"
	KindService    = "N"
	KindSchema     = "S"
	KindRole       = "R"
	KindOSUser     = "O"
	KindTable      = "T"
	KindView       = "V"
	KindMView      = "M"
	KindIndex      = "I"
	KindPLSQL      = "P"
	KindSequence   = "Q"
	KindSynonym    = "Y"
	KindDBLink     = "L"
	KindTablespace = "TS"
	KindColumn     = "C"
	KindUnknown    = "X"
	KindApp        = "A"
	KindPath       = "F"
	KindIP         = "IP"
)

var (
	reOracleOrdinary = regexp.MustCompile(`^[A-Z][A-Z0-9_$#]*$`)
	rePGOrdinary     = regexp.MustCompile(`^[a-z_][a-z0-9_$]*$`)
)

// Диалекты: ключ формы имени в карте (namemap.Entry.Forms).
const (
	Oracle   = "oracle"
	Postgres = "postgres"
)

// PGNorm — нормальная форма имени PostgreSQL в пространстве name (таблица 3.1): обычный идентификатор
// (^[a-z_][a-z0-9_$]*$) — верхним регистром, иной — "q:" + точная форма. orders и ORDERS из Oracle — одно тело.
func PGNorm(exact string) string {
	if rePGOrdinary.MatchString(exact) {
		return strings.ToUpper(exact)
	}
	return "q:" + exact
}

// PGExact — точная форма имени PostgreSQL по нормальной (обратное PGNorm).
func PGExact(norm string) string {
	if strings.HasPrefix(norm, "q:") {
		return norm[2:]
	}
	return strings.ToLower(norm)
}

// Normalize — нормализация значения в пространстве ns (таблица 3.1). Диалект — Oracle.
func Normalize(ns, v string) string {
	switch ns {
	case NSName:
		if reOracleOrdinary.MatchString(v) {
			return v
		}
		return "q:" + v
	case NSHost:
		return strings.TrimSuffix(strings.ToLower(v), ".")
	case NSIP:
		if ip := net.ParseIP(v); ip != nil {
			return ip.String()
		}
		return v
	case NSDBID:
		if n, err := strconv.ParseUint(strings.TrimSpace(v), 10, 64); err == nil {
			return strconv.FormatUint(n, 10)
		}
		return v
	}
	return v
}

// Pseud считает тела, разрешает совпадения и ведёт карту.
type Pseud struct {
	key     []byte
	today   string
	dialect string
	Map     *namemap.Map
	byName  map[string]string // ns|норм → тело
	New     int               // новых записей карты в этом запуске
}

// New — псевдонимизатор Oracle на ключе kPseud поверх существующей карты.
func New(kPseud []byte, m *namemap.Map, today string) *Pseud {
	return NewDialect(kPseud, m, today, Oracle)
}

// NewDialect — псевдонимизатор диалекта. В PostgreSQL значения пространства name приходят уже в нормальной форме
// (PGNorm), а в карту пишется точная форма (forms.postgres).
func NewDialect(kPseud []byte, m *namemap.Map, today, dialect string) *Pseud {
	p := &Pseud{key: kPseud, today: today, dialect: dialect, Map: m, byName: map[string]string{}}
	for b, e := range m.Entries {
		if f, ok := e.Forms[Oracle]; ok {
			p.byName[e.NS+"|"+f] = b
		}
		if f, ok := e.Forms[Postgres]; ok {
			if e.NS == NSName {
				f = PGNorm(f)
			}
			p.byName[e.NS+"|"+f] = b
		}
	}
	return p
}

// norm — нормальная форма значения и форма для карты в диалекте псевдонимизатора.
func (p *Pseud) norm(ns, v string) (norm, form string) {
	if p.dialect == Postgres && ns == NSName {
		return v, PGExact(v)
	}
	n := Normalize(ns, v)
	return n, n
}

func (p *Pseud) formKey() string {
	if p.dialect == Postgres {
		return Postgres
	}
	return Oracle
}

// RawBody — тело без учёта совпадений: base32(HMAC(K_pseud, "v1|ns|норм"))[0:10].
func RawBody(key []byte, ns, norm string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("v1|" + ns + "|" + norm))
	return b32.Encode(mac.Sum(nil))[:10]
}

// Body — тело для значения v в пространстве ns; запись в карте получает вид kind.
func (p *Pseud) Body(ns, kind, v string) string {
	norm, form := p.norm(ns, v)
	id := ns + "|" + norm
	if b, ok := p.byName[id]; ok {
		e := p.Map.Entries[b]
		e.AddKind(kind)
		if _, has := e.Forms[p.formKey()]; !has {
			e.Forms[p.formKey()] = form // то же имя в другой СУБД клиента
		}
		return b
	}
	for c := 0; ; c++ {
		in := norm
		if c > 0 {
			in = norm + "|" + strconv.Itoa(c)
		}
		b := RawBody(p.key, ns, in)
		if _, taken := p.Map.Entries[b]; taken {
			continue // тело занято другим именем: совпадение, берём следующий номер
		}
		p.Map.Entries[b] = &namemap.Entry{B: b, NS: ns, Forms: map[string]string{p.formKey(): form},
			Kinds: []string{kind}, C: c, FirstSeen: p.today}
		p.byName[id] = b
		p.New++
		return b
	}
}

// Name — псевдоним «префикс_тело».
func (p *Pseud) Name(ns, kind, v string) string { return kind + "_" + p.Body(ns, kind, v) }
