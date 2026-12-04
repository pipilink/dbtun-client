package prep

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/pipilink/dbtun/agent/internal/dict"
	"github.com/pipilink/dbtun/agent/internal/keys"
	"github.com/pipilink/dbtun/agent/internal/namemap"
	"github.com/pipilink/dbtun/agent/internal/pseud"
)

// Value — одно значение для псевдонимизации вне каталога запуска (эталон: expected.raw.yaml).
type Value struct {
	ID      string   `json:"id"`                // путь в исходном документе, возвращается как есть
	Class   string   `json:"class"`             // ident.<вид>, free_text, sql_text
	Kind    string   `json:"kind,omitempty"`    // префикс для ident.* (T, I, P, C…), если вид известен заранее
	Value   string   `json:"value"`             // исходное значение
	Out     string   `json:"out"`               // результат
	Words   []string `json:"words,omitempty"`   // free_text: латинские слова, оставшиеся как есть
	Suspect []string `json:"suspect,omitempty"` // free_text: слова со строгим именем внутри (между «_»)
}

// ValuesOptions — псевдонимизация значений по классам той же картой, что и запуски.
type ValuesOptions struct {
	Key     *keys.Key
	MapPath string
	Today   string
	DryRun  bool // не сохранять карту: сначала проверить результат, потом записать
}

var (
	rePseudonym = regexp.MustCompile(`^[A-Z]{1,2}_[0-9A-Z]{10}$`)
	reLatinWord = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_$#]{2,}$`)
	reSQLID     = regexp.MustCompile(`^[0-9a-z]{13}$`)
)

// Values псевдонимизирует значения. Словарь — карта имён (все запуски эталона упакованы до этого и одной картой),
// поэтому результат зависит только от карты. Детектор утечек проверяет все результаты; при находке ничего не
// пишется и карта не сохраняется.
func Values(o ValuesOptions, in io.Reader, out io.Writer) (int, error) {
	if o.Today == "" {
		o.Today = time.Now().UTC().Format("2006-01-02")
	}
	mp, err := namemap.Load(o.MapPath, o.Key.MapKey(), o.Key.ID())
	if err != nil {
		return 0, err
	}
	names := newNames(dict.Oracle)
	names.AddMap(mp)
	names.freeze()
	t := newTx(pseud.New(o.Key.Pseud(), mp, o.Today), names, dict.Oracle)

	var vals []*Value
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for n := 1; sc.Scan(); n++ {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		v := &Value{}
		if err := json.Unmarshal(sc.Bytes(), v); err != nil {
			return 0, fmt.Errorf("line %d: %v", n, err)
		}
		switch {
		case strings.HasPrefix(v.Class, "ident."):
			switch {
			case dict.IsBuiltinName(v.Value), v.Value == strings.ToUpper(v.Value) && dict.Kept(v.Value):
				v.Out = v.Value // встроенное имя или ключевое слово — видимо и в тексте SQL (3.3)
			case v.Kind != "":
				v.Out = t.name(pseud.NSName, v.Kind, v.Value)
			default:
				v.Out = t.ident(v.Class, "", v.Value, nil)
			}
		case v.Class == "free_text":
			v.Out = t.text(v.Value, false)
		case v.Class == "sql_text":
			v.Out = t.sql(v.Value, nil)
		default:
			return 0, fmt.Errorf("line %d: unsupported class %q", n, v.Class)
		}
		vals = append(vals, v)
	}
	if err := sc.Err(); err != nil {
		return 0, err
	}

	strict, warn, hostSubs, digits, _ := names.leakTerms()
	ls := newLeakScanner(dict.Oracle, strict, warn, hostSubs, digits)
	for _, v := range vals {
		v := v
		ls.Scan(v.Out, func() string { return v.ID })
		if v.Class == "free_text" {
			v.Words, v.Suspect = leftWords(v.Out, strict)
		}
	}
	if r := ls.refusal(); r != nil {
		return 0, r
	}
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	for _, v := range vals {
		if err := enc.Encode(v); err != nil {
			return 0, err
		}
	}
	if !o.DryRun {
		if err := mp.Save(o.MapPath, o.Key.MapKey(), o.Key.ID()); err != nil {
			return 0, err
		}
	}
	return len(vals), nil
}

// leftWords — латинские слова, которые остались в тексте как есть (не псевдоним и не встроенное слово), и
// подозрительные слова: внутри них между «_» стоит строгое имя (схема, пользователь, база, хост) — например,
// stats_<схема>_rollback. Детектор слов такое не видит; подозрительное слово нельзя разрешить, только заменить.
func leftWords(s string, strict map[string]string) (left, suspect []string) {
	seen := map[string]bool{}
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !wordRune(r) }) {
		if seen[w] || !reLatinWord.MatchString(w) || rePseudonym.MatchString(w) || reSQLID.MatchString(w) {
			continue
		}
		seen[w] = true
		up := strings.ToUpper(w)
		for n := range strict {
			if n != up && strings.Contains("_"+up+"_", "_"+n+"_") {
				suspect = append(suspect, w)
				break
			}
		}
		if !dict.Kept(up) {
			left = append(left, w)
		}
	}
	sort.Strings(suspect)
	return left, suspect
}
