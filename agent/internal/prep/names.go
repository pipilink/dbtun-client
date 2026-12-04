package prep

import (
	"sort"
	"strings"

	"github.com/pipilink/dbtun/agent/internal/dict"
	"github.com/pipilink/dbtun/agent/internal/namemap"
	"github.com/pipilink/dbtun/agent/internal/pseud"
	"github.com/pipilink/dbtun/agent/internal/sqllex"
)

// Names — словарь имён клиента (pseudonymization.md, 4.3): вид имени в тексте SQL, замена известных имён
// в свободном тексте и детектор утечек.
type Names struct {
	d      *dict.Dict
	kinds  map[string]map[string]bool // имя (ns name, норм.) → виды
	hosts  map[string]bool            // хосты, нижний регистр
	dbids  map[string]bool
	labels map[string]bool // части имён хостов, которые выдают клиента (верхний регистр); строит freeze
	gucs   map[string]bool // PostgreSQL: имена параметров сервера с «_» из pg.inv.settings (верхний регистр)
}

func newNames(d *dict.Dict) *Names {
	return &Names{d: d, kinds: map[string]map[string]bool{}, hosts: map[string]bool{}, dbids: map[string]bool{},
		gucs: map[string]bool{}}
}

// Add добавляет имя вида kind. Встроенные и пустые имена не добавляются.
func (n *Names) Add(name, kind string) {
	if name == "" {
		return
	}
	switch kind {
	case pseud.KindHost:
		if isIPLiteral(name) || strings.Contains(name, "*") {
			return // адрес или маска (0.0.0.0, 10.0.0.*) — не имя хоста: части не ищутся как имена
		}
		n.hosts[pseud.Normalize(pseud.NSHost, name)] = true
		return
	}
	if n.d.IsBuiltinName(name) {
		return
	}
	m := n.kinds[name]
	if m == nil {
		m = map[string]bool{}
		n.kinds[name] = m
	}
	m[kind] = true
}

// AddMap добавляет имена из карты для детектора утечек. Имена неизвестного вида (X: идентификатор из текста SQL, которого
// нет в словаре) не добавляются: это не подтверждённые имена клиента, а совпадения с ними дают ложные предупреждения.
// Формы обеих СУБД: имя таблицы из Oracle ищется и в архиве PostgreSQL.
func (n *Names) AddMap(m *namemap.Map) {
	for _, e := range m.Entries {
		for d, form := range e.Forms {
			switch e.NS {
			case pseud.NSName:
				name := strings.TrimPrefix(form, "q:")
				if d == pseud.Postgres {
					name = pseud.PGNorm(form)
				}
				for _, k := range e.Kinds {
					if k != pseud.KindUnknown {
						n.Add(name, k)
					}
				}
			case pseud.NSHost:
				n.hosts[form] = true
			case pseud.NSDBID:
				n.dbids[form] = true
			}
		}
	}
}

// freeze строит части имён хостов после сбора словаря.
func (n *Names) freeze() {
	n.labels = map[string]bool{}
	for h := range n.hosts {
		for i, l := range strings.Split(h, ".") {
			if (i == 0 && len(l) >= 3) || !dict.GenericHostLabel(l) {
				n.labels[strings.ToUpper(l)] = true
			}
		}
	}
}

// HostLabel — слово совпадает с частью имени известного хоста.
func (n *Names) HostLabel(up string) bool { return n.labels[up] }

// Known — имя есть в словаре.
func (n *Names) Known(name string) bool { return len(n.kinds[name]) > 0 }

var (
	orderPlain     = []string{"T", "V", "M", "Y", "P", "Q", "I", "C", "S", "TS", "D", "N", "R", "O"}
	orderQualifier = []string{"S", "T", "V", "M", "Y", "P", "Q", "D"}
	orderMember    = []string{"C", "P", "Q", "T", "V", "M", "I", "Y"}
	orderCall      = []string{"P", "T", "V", "M", "Y", "Q"}
)

// Kind — вид имени по словарю и соседям; неизвестное имя — X.
func (n *Names) Kind(name string, pos sqllex.Pos) string {
	ks := n.kinds[name]
	if len(ks) == 0 {
		return pseud.KindUnknown
	}
	order := orderPlain
	switch {
	case pos.NextDot:
		order = orderQualifier
	case pos.PrevDot:
		order = orderMember
	case pos.NextParen:
		order = orderCall
	}
	for _, k := range order {
		if ks[k] {
			return k
		}
	}
	for _, k := range orderPlain {
		if ks[k] {
			return k
		}
	}
	return pseud.KindUnknown
}

// strictKinds — найденное в выходе имя такого вида останавливает упаковку.
var strictKinds = map[string]bool{"S": true, "D": true, "N": true, "R": true, "O": true}

// leakTerms строит термины детектора утечек: строгие (отказ) и предупреждения.
func (n *Names) leakTerms() (strict, warn map[string]string, hostSubs, digits []string, visible []string) {
	strict, warn = map[string]string{}, map[string]string{}
	seenVisible := map[string]bool{}
	for name, ks := range n.kinds {
		up := strings.ToUpper(strings.TrimPrefix(name, "q:")) // PostgreSQL: необычное имя — "q:" + точная форма
		if len([]rune(up)) < 3 {
			continue
		}
		isStrict := false
		var kind string
		for k := range ks {
			if strictKinds[k] {
				isStrict = true
				kind = k
			} else if kind == "" {
				kind = k
			}
		}
		if n.d.Kept(up) || dict.ProductWord(up) || n.d.DefaultDBName(up) {
			if !seenVisible[up] {
				seenVisible[up] = true
				visible = append(visible, up+" ("+kind+")")
			}
			continue
		}
		if !isWord(up) {
			continue // составные имена (с пробелами, точками) детектор слов не ищет
		}
		if isStrict {
			strict[up] = kind
		} else {
			warn[up] = kind
		}
	}
	for h := range n.hosts {
		if h == "" || h == "localhost" {
			continue
		}
		labels := strings.Split(h, ".")
		if len(labels) > 1 {
			hostSubs = append(hostSubs, h)
			// хвост из одного слова, равного ключевому (хост <имя>.log), видим по решению 3.3, как и такие же части
			if suffix := strings.Join(labels[1:], "."); len(labels) > 2 || !n.d.Kept(strings.ToUpper(suffix)) {
				hostSubs = append(hostSubs, suffix)
			}
		}
		for i, l := range labels {
			if (i == 0 && len(l) >= 3) || !dict.GenericHostLabel(l) {
				// часть имени хоста, совпадающая с ключевым словом (log, data), видима по решению 3.3, как и такие же
				// имена объектов: преобразование её не трогает, отказ на ней был бы ложным
				if up := strings.ToUpper(l); n.d.Kept(up) || dict.ProductWord(up) || n.d.DefaultDBName(up) {
					if !seenVisible[up] {
						seenVisible[up] = true
						visible = append(visible, up+" (H)")
					}
					continue
				}
				if isWord(strings.ToUpper(l)) {
					strict[strings.ToUpper(l)] = "H"
				} else {
					hostSubs = append(hostSubs, l)
				}
			}
		}
	}
	for d := range n.dbids {
		if len(d) >= 6 {
			digits = append(digits, d)
		} else {
			strict[d] = "D"
		}
	}
	sort.Strings(digits)
	return strict, warn, dedup(hostSubs), digits, visible
}

func dedup(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if s != "" && !seen[s] && !dict.GenericHostLabel(s) {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
