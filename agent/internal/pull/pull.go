// Package pull — забор одобренных карточек сервером клиента (dbtun-prep pull). Сервер берёт по ключу загрузки
// с правом cards список одобренных карточек снимков своего ключа клиента, оставляет карточки своих баз (псевдоним
// DBID есть в его карте имён), забирает подписанный файл, проверяет его как dbtun-prep reveal (подпись ключом
// региона, одобрение, key_id, хеш) и раскрывает скрипты с настоящими именами в <out>/<карточка>/.
//
// Ничего не применяет: скрипты запускает DBA в своё окно, затем отмечает карточку (dbtun-prep applied).
// Что уже забрано — <out>/pulled.json (номер карточки, хеш, снимок; без имён). docs/spec/access.md, раздел 6.
package pull

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pipilink/dbtun/agent/internal/keys"
	"github.com/pipilink/dbtun/agent/internal/namemap"
	"github.com/pipilink/dbtun/agent/internal/reveal"
	"github.com/pipilink/dbtun/agent/internal/sealed"
	"github.com/pipilink/dbtun/agent/internal/upload"
)

// StateFile — что уже забрано, в каталоге карточек.
const StateFile = "pulled.json"

// Item — одобренная карточка из списка сервиса (имена — псевдонимы).
type Item struct {
	Snapshot   string   `json:"snapshot"`
	Card       string   `json:"card"`
	Template   string   `json:"template"`
	Title      string   `json:"title"`
	Window     string   `json:"window"`
	SHA256     string   `json:"sha256"`
	ApprovedAt string   `json:"approved_at"`
	ApprovedBy string   `json:"approved_by"`
	Auto       bool     `json:"auto"` // одобрение подписано ключом клиента с разрешением автоприменения
	Applied    *Applied `json:"applied"`
	Target     struct {
		DBMS      string `json:"dbms"` // postgres; пусто (сервис до 0.1.35) — oracle
		DBID      string `json:"dbid"`
		DBName    string `json:"db_name"`
		Host      string `json:"host"`
		Container string `json:"container"`
	} `json:"target"`
}

// Applied — отметка применения в сервисе.
type Applied struct {
	AppliedAt string `json:"applied_at"`
	By        string `json:"by"`
	ByKey     string `json:"by_key"`
}

// Status — что сделано с карточкой.
type Status string

const (
	New      Status = "new"      // раскрыта впервые
	Updated  Status = "updated"  // одобрен другой хеш — скрипты заменены
	Same     Status = "same"     // уже раскрыта с тем же хешем
	Done     Status = "applied"  // в сервисе уже отмечена применённой
	OtherDB  Status = "other-db" // карточка базы, которую этот сервер не упаковывал (DBID нет в карте)
	Refusing Status = "refused"  // проверка не прошла — ничего не записано
)

// Outcome — итог по карточке.
type Outcome struct {
	Item   Item
	Status Status
	Title  string // раскрытый заголовок (настоящие имена) — только у New и Updated
	Dir    string
	Err    error
}

// Options — откуда и куда.
type Options struct {
	Upload  *upload.Config
	HTTP    upload.Options
	Key     *keys.Key
	Map     *namemap.Map
	Signers []reveal.Signer
	Out     string // каталог карточек: <out>/<карточка>/
	Journal string // журнал раскрытий (только хеши)
	DryRun  bool   // проверить и показать, ничего не записывать
}

type entry struct {
	SHA256   string `json:"sha256"`
	Snapshot string `json:"snapshot"`
	Template string `json:"template"`
	Dir      string `json:"dir"`
	At       string `json:"at"`
}

// Doc — ответ сервиса: одобренные карточки и включено ли автоприменение в организации.
type Doc struct {
	Sealed    string `json:"sealed"`
	KeyID     string `json:"key_id"`
	AutoApply bool   `json:"auto_apply"`
	Cards     []Item `json:"cards"`
}

// List — одобренные карточки снимков ключа клиента; список на ключ клиента (шифрование отчётов) открывается здесь.
func List(ctx context.Context, o Options) (*Doc, error) {
	raw, err := upload.Get(ctx, o.Upload, "/api/pull/cards?key_id="+url.QueryEscape(o.Key.ID()), o.HTTP)
	if err != nil {
		return nil, err
	}
	var doc Doc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("card list: %v", err)
	}
	if doc.Sealed != "" {
		blob, err := base64.StdEncoding.DecodeString(doc.Sealed)
		if err != nil {
			return nil, fmt.Errorf("card list: %v", err)
		}
		priv, err := o.Key.X25519()
		if err != nil {
			return nil, err
		}
		plain, err := sealed.Open(priv, blob)
		if err != nil {
			return nil, &reveal.Refusal{Reasons: []string{"card list: " + err.Error()}}
		}
		doc.Cards = nil
		if err := json.Unmarshal(plain, &doc); err != nil {
			return nil, fmt.Errorf("card list: %v", err)
		}
	}
	return &doc, nil
}

// Mine — база карточки из тех, что этот сервер упаковывал: тело псевдонима DBID есть в его карте имён.
func Mine(m *namemap.Map, dbid string) bool {
	body, ok := strings.CutPrefix(dbid, "D_")
	if !ok || body == "" {
		return false
	}
	_, ok = m.Entries[body]
	return ok
}

func loadState(out string) (map[string]entry, error) {
	st := map[string]entry{}
	data, err := os.ReadFile(filepath.Join(out, StateFile))
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("%s: %v", filepath.Join(out, StateFile), err)
	}
	return st, nil
}

func saveState(out string, st map[string]entry) error {
	if err := os.MkdirAll(out, 0o700); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(st, "", " ")
	tmp := filepath.Join(out, StateFile+".tmp")
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(out, StateFile))
}

// Record — запомнить забранную карточку в <out>/pulled.json (apply раскрывает карточку заново перед запуском).
func Record(out string, it Item, dir string) error {
	st, err := loadState(out)
	if err != nil {
		return err
	}
	st[it.Card] = entry{SHA256: it.SHA256, Snapshot: it.Snapshot, Template: it.Template, Dir: dir,
		At: time.Now().UTC().Format(time.RFC3339)}
	return saveState(out, st)
}

// Snapshot — снимок, из которого карточка забрана (для dbtun-prep applied без --snapshot).
func Snapshot(out, card string) (string, error) {
	st, err := loadState(out)
	if err != nil {
		return "", err
	}
	e, ok := st[card]
	if !ok {
		return "", fmt.Errorf("card %s was not pulled into %s — give --snapshot", card, out)
	}
	return e.Snapshot, nil
}

// Run забирает и раскрывает новые одобренные карточки своих баз. Ошибка — только если сервис недоступен или
// каталог не записать; отказ проверки по карточке — в её Outcome, остальные карточки обрабатываются.
func Run(ctx context.Context, o Options) ([]Outcome, error) {
	out, _, err := RunDoc(ctx, o)
	return out, err
}

// RunDoc — Run и ответ сервиса (для dbtun-prep apply: флаг организации и признаки одобрений).
func RunDoc(ctx context.Context, o Options) ([]Outcome, *Doc, error) {
	doc, err := List(ctx, o)
	if err != nil {
		return nil, nil, err
	}
	out, err := run(ctx, o, doc.Cards)
	return out, doc, err
}

func run(ctx context.Context, o Options, items []Item) ([]Outcome, error) {
	st, err := loadState(o.Out)
	if err != nil {
		return nil, err
	}
	var out []Outcome
	seen := map[string]bool{}
	changed := false
	for _, it := range items { // новые снимки сверху: карточка из нескольких снимков — по самому новому
		if seen[it.Card] {
			continue
		}
		seen[it.Card] = true
		oc := Outcome{Item: it}
		prev, had := st[it.Card]
		switch {
		case !Mine(o.Map, it.Target.DBID):
			oc.Status = OtherDB
		case it.Applied != nil:
			oc.Status = Done
			oc.Dir = prev.Dir
		case had && prev.SHA256 == it.SHA256 && exists(prev.Dir) && fileExists(filepath.Join(prev.Dir, reveal.InfoFile)):
			// без card.json (забрана dbtun-prep до 0.1.53) — забрать заново: без него не работает dbtun-prep run
			oc.Status, oc.Dir = Same, prev.Dir
		default:
			res, err := o.Fetch(ctx, it)
			if upload.IsUnreachable(err) {
				return out, err
			}
			if err != nil {
				oc.Status, oc.Err = Refusing, err
				break
			}
			oc.Status, oc.Title = New, res.Title
			if had {
				oc.Status = Updated
			}
			if o.DryRun {
				break
			}
			dir, err := res.Write(o.Out)
			if err != nil {
				return out, err
			}
			if err := res.Journal(o.Journal, dir); err != nil {
				return out, fmt.Errorf("journal %s: %v", o.Journal, err)
			}
			oc.Dir = dir
			st[it.Card] = entry{SHA256: it.SHA256, Snapshot: it.Snapshot, Template: it.Template, Dir: dir,
				At: time.Now().UTC().Format(time.RFC3339)}
			changed = true
		}
		out = append(out, oc)
	}
	if changed && !o.DryRun {
		if err := saveState(o.Out, st); err != nil {
			return out, err
		}
	}
	return out, nil
}

// Fetch — подписанный файл карточки и все проверки reveal; результат с настоящими именами.
func (o Options) Fetch(ctx context.Context, it Item) (*reveal.Result, error) {
	path := fmt.Sprintf("/api/pull/cards/%s/%s/file", url.PathEscape(it.Snapshot), url.PathEscape(it.Card))
	data, err := upload.Get(ctx, o.Upload, path, o.HTTP)
	if err != nil {
		return nil, err
	}
	if sealed.Is(data) {
		priv, err := o.Key.X25519()
		if err != nil {
			return nil, err
		}
		if data, err = sealed.Open(priv, data); err != nil {
			return nil, &reveal.Refusal{Reasons: []string{err.Error()}}
		}
	}
	card, signer, err := reveal.Open(data, o.Signers)
	if err != nil {
		return nil, err
	}
	if card.Card != it.Card {
		return nil, &reveal.Refusal{Reasons: []string{fmt.Sprintf("the file is card %s, the list said %s", card.Card,
			it.Card)}}
	}
	return reveal.RevealCard(card, signer, o.Key, o.Map, it.SHA256)
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

func exists(dir string) bool {
	if dir == "" {
		return false
	}
	st, err := os.Stat(dir)
	return err == nil && st.IsDir()
}

// MarkApplied отмечает карточку применённой в сервисе от имени ключа; at — ISO 8601 (пусто — сейчас); via — run, если
// отметку ставит dbtun-prep run по своему запуску (в сервисе видно, откуда отметка).
// MarkRolledBack — отметить карточку откаченной (dbtun-prep run --rollback): at — начало rollback.sql; ответ — время
// отката в сервисе.
func MarkRolledBack(ctx context.Context, c *upload.Config, snapshot, card, at string, o upload.Options) (string, error) {
	path := fmt.Sprintf("/api/pull/cards/%s/%s/rolled-back", url.PathEscape(snapshot), url.PathEscape(card))
	raw, err := upload.PutJSON(ctx, c, path, map[string]string{"rolled_back_at": at, "via": "run"}, o)
	if err != nil {
		return "", err
	}
	var r struct {
		RolledBackAt string `json:"rolled_back_at"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return "", fmt.Errorf("answer: %v", err)
	}
	return r.RolledBackAt, nil
}

func MarkApplied(ctx context.Context, c *upload.Config, snapshot, card, at, via string, o upload.Options) (string, error) {
	body := map[string]string{}
	if at != "" {
		body["applied_at"] = at
	}
	if via != "" {
		body["via"] = via
	}
	path := fmt.Sprintf("/api/pull/cards/%s/%s/applied", url.PathEscape(snapshot), url.PathEscape(card))
	raw, err := upload.PutJSON(ctx, c, path, body, o)
	if err != nil {
		return "", err
	}
	var r Applied
	if err := json.Unmarshal(raw, &r); err != nil {
		return "", fmt.Errorf("answer: %v", err)
	}
	return r.AppliedAt, nil
}
