package reveal

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/pipilink/dbtun/agent/internal/keys"
	"github.com/pipilink/dbtun/agent/internal/namemap"
)

var reCardID = regexp.MustCompile(`^[0-9a-z]{6,40}$`)

// FileNames — скрипты карточки в порядке запуска.
var FileNames = []string{"check", "apply", "rollback"}

// Result — раскрытая карточка.
type Result struct {
	Card         *Card
	Signer       *Signer
	Files        map[string]string // check/apply/rollback → раскрытый текст (пустые скрипты пропущены)
	Title        string
	FindingTitle string
	FindingKey   string
	Steps        []string
	WarningsText []string
	Database     string // PostgreSQL: база для команды psql (раскрытая)
	Uses         []Use
	Warnings     []string
	SHA256       string               // хеш одобрения: псевдонимизированные apply + rollback
	RevealedSHA  string               // тот же расчёт по раскрытым текстам
	FileSHA      map[string][2]string // файл → [sha256 псевдонимизированного, sha256 раскрытого]
}

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// RevealCard проверяет карточку против ключа клиента и раскрывает скрипты. approved — хеш (или его начало от 12 знаков),
// который клиент одобрил в сервисе; пусто — без сверки.
func RevealCard(c *Card, signer *Signer, k *keys.Key, m *namemap.Map, approved string) (*Result, error) {
	var reasons []string
	bad := func(format string, a ...any) { reasons = append(reasons, fmt.Sprintf(format, a...)) }
	if !reCardID.MatchString(c.Card) {
		bad("bad card id %q", c.Card)
	}
	if c.Client.KeyID != k.ID() {
		bad("the card is for key_id %q, the local key is %s: pseudonyms of another key cannot be revealed",
			c.Client.KeyID, k.ID())
	}
	if c.Client.Region != k.Region || (signer != nil && signer.Region != k.Region) {
		bad("region mismatch: card %q, local key %q", c.Client.Region, k.Region)
	}
	if c.Scripts.Apply == "" || c.Scripts.Rollback == "" {
		bad("the card has no apply or rollback script")
	}
	if got := ScriptHash(c.Scripts.Apply, c.Scripts.Rollback); got != c.SHA256 {
		bad("script hash %s does not match the card (%s)", got, c.SHA256)
	}
	switch {
	case c.Approved == nil:
		bad("the card is not approved: approve it in the service (hash %s) and download the file again", c.SHA256)
	case c.Approved.SHA256 != c.SHA256:
		bad("the approval is for another script hash (%s): approve the card again", c.Approved.SHA256)
	}
	if approved != "" {
		a := strings.ToLower(strings.TrimSpace(approved))
		if !reSHAHex.MatchString(a) {
			bad("--approved: give the sha256 shown at approval (at least 12 hex characters)")
		} else if !strings.HasPrefix(c.SHA256, a) {
			bad("the card hash %s is not the approved one (%s)", c.SHA256, a)
		}
	}
	if len(reasons) > 0 {
		return nil, &Refusal{Reasons: reasons}
	}
	r := NewFor(k, m, c.Target.DBMS)
	res := &Result{Card: c, Signer: signer, Files: map[string]string{}, FileSHA: map[string][2]string{},
		SHA256: c.SHA256}
	src := map[string]string{"check": c.Scripts.Check, "apply": c.Scripts.Apply, "rollback": c.Scripts.Rollback}
	for _, n := range FileNames {
		if src[n] == "" {
			continue
		}
		out := r.Reveal(n+".sql", src[n], Script)
		res.Files[n] = out
		res.FileSHA[n] = [2]string{sum(src[n]), sum(out)}
	}
	res.Title = r.Reveal("title", c.Title, Text)
	res.FindingTitle = r.Reveal("finding", c.Finding.Title, Text)
	res.FindingKey = r.Reveal("finding key", c.Finding.Key, Text)
	if c.Target.Database != "" {
		res.Database = r.Reveal("database", c.Target.Database, Text)
	}
	for i, s := range c.Steps {
		res.Steps = append(res.Steps, r.Reveal(fmt.Sprintf("step %d", i+1), s, Text))
	}
	for i, s := range c.Warnings {
		res.WarningsText = append(res.WarningsText, r.Reveal(fmt.Sprintf("warning %d", i+1), s, Text))
	}
	if err := r.Err(); err != nil {
		return nil, err
	}
	res.Uses = r.Uses()
	res.Warnings = r.Warnings()
	if c.Target.DBID == "" {
		res.Warnings = append(res.Warnings, "the card has no DBID: the script is not bound to a database")
	}
	res.RevealedSHA = ScriptHash(res.Files["apply"], res.Files["rollback"])
	return res, nil
}

// Report — reveal.txt: что раскрыто и чем проверено. Содержит настоящие имена — остаётся у клиента.
func (res *Result) Report() string {
	c := res.Card
	var b strings.Builder
	fmt.Fprintf(&b, "dbtun card %s: %s\n", c.Card, res.Title)
	fmt.Fprintf(&b, "template:  %s (approval: %s, window: %s)\n", c.Template, c.Approval, c.Window)
	fmt.Fprintf(&b, "finding:   %s\n", res.FindingTitle)
	fmt.Fprintf(&b, "  key:     %s\n", res.FindingKey)
	if c.Target.DBMS == "postgres" {
		fmt.Fprintf(&b, "target:    PostgreSQL %s, database %s\n", c.Target.Version, res.Database)
	} else {
		fmt.Fprintf(&b, "target:    Oracle %s %s, cdb=%v\n", c.Target.Version, c.Target.Edition, c.Target.CDB)
	}
	fmt.Fprintf(&b, "snapshot:  %s, issued %s\n", c.Snapshot.RunID, c.IssuedAt)
	if res.Signer != nil {
		fmt.Fprintf(&b, "signed by: %s (region %s) - signature OK\n", res.Signer.ID, res.Signer.Region)
	}
	fmt.Fprintf(&b, "key_id:    %s - matches the local key\n", c.Client.KeyID)
	if c.Approved != nil {
		fmt.Fprintf(&b, "approved:  %s (%s)\n", c.Approved.ApprovedAt, c.Approved.By)
	}
	fmt.Fprintf(&b, "\napproval hash (pseudonymized apply + rollback): %s\n", res.SHA256)
	fmt.Fprintf(&b, "revealed hash (same, with real names):          %s\n", res.RevealedSHA)
	fmt.Fprintf(&b, "\nfiles (sha256 pseudonymized -> revealed):\n")
	for _, n := range FileNames {
		if h, ok := res.FileSHA[n]; ok {
			fmt.Fprintf(&b, "  %-13s %s -> %s\n", n+".sql", h[0][:16], h[1][:16])
		}
	}
	fmt.Fprintf(&b, "\nnames (%d):\n", len(res.Uses))
	for _, u := range res.Uses {
		fmt.Fprintf(&b, "  %-16s %-40s %s x%d\n", u.Pseudonym, u.Name, u.NS, u.Count)
	}
	if len(res.Steps) > 0 {
		fmt.Fprintf(&b, "\nsteps:\n")
		for i, s := range res.Steps {
			fmt.Fprintf(&b, "  %d. %s\n", i+1, s)
		}
	}
	if len(res.WarningsText) > 0 {
		fmt.Fprintf(&b, "\ncard warnings:\n")
		for _, s := range res.WarningsText {
			fmt.Fprintf(&b, "  - %s\n", s)
		}
	}
	if len(res.Warnings) > 0 {
		fmt.Fprintf(&b, "\nreveal notes:\n")
		for _, s := range res.Warnings {
			fmt.Fprintf(&b, "  - %s\n", s)
		}
	}
	return b.String()
}

// InfoFormat — card.json рядом со скриптами.
const InfoFormat = "dbtun-cardinfo/1"

// InfoFile — что за карточка лежит в каталоге, без имён: для dbtun-prep run (запуск, отметка применения).
const InfoFile = "card.json"

// Info — содержимое card.json: номер, шаблон, снимок, хеш одобрения и база — псевдонимами, как в файле карточки.
type Info struct {
	Format    string `json:"format"`
	Card      string `json:"card"`
	Template  string `json:"template"`
	Snapshot  string `json:"snapshot,omitempty"` // снимок в сервисе (нет у файлов карточек до 30.11.2026)
	RunID     string `json:"run_id"`
	KeyID     string `json:"key_id"`
	SHA256    string `json:"sha256"`
	DBMS      string `json:"dbms"`
	DBID      string `json:"dbid"`
	Container string `json:"container,omitempty"`
	Database  string `json:"database,omitempty"`
}

// Info — card.json этой карточки.
func (res *Result) Info() Info {
	c := res.Card
	dbms := c.Target.DBMS
	if dbms == "" {
		dbms = "oracle"
	}
	return Info{Format: InfoFormat, Card: c.Card, Template: c.Template, Snapshot: c.Snapshot.ID, RunID: c.Snapshot.RunID,
		KeyID: c.Client.KeyID, SHA256: res.SHA256, DBMS: dbms, DBID: c.Target.DBID, Container: c.Target.Container,
		Database: c.Target.Database}
}

// ReadInfo — card.json каталога карточки.
func ReadInfo(dir string) (*Info, error) {
	data, err := os.ReadFile(filepath.Join(dir, InfoFile))
	if err != nil {
		return nil, err
	}
	var in Info
	if err := json.Unmarshal(data, &in); err != nil {
		return nil, fmt.Errorf("%s: %v", filepath.Join(dir, InfoFile), err)
	}
	if in.Format != InfoFormat || !reCardID.MatchString(in.Card) || !reSHAHex.MatchString(in.SHA256) {
		return nil, fmt.Errorf("%s: not a %s file", filepath.Join(dir, InfoFile), InfoFormat)
	}
	return &in, nil
}

// Write кладёт раскрытые скрипты, reveal.txt и card.json в <out>/<card>/ (каталог 0700, файлы 0600). Возвращает
// каталог.
func (res *Result) Write(out string) (string, error) {
	dir := filepath.Join(out, res.Card.Card)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", err
	}
	info, _ := json.MarshalIndent(res.Info(), "", " ")
	files := map[string]string{"reveal.txt": res.Report(), InfoFile: string(info) + "\n"}
	for n, t := range res.Files {
		files[n+".sql"] = t
	}
	for name, text := range files {
		p := filepath.Join(dir, name)
		tmp, err := os.CreateTemp(dir, ".reveal-*")
		if err != nil {
			return "", err
		}
		_, werr := tmp.WriteString(text)
		cerr := tmp.Close()
		if werr == nil {
			werr = cerr
		}
		if werr == nil {
			werr = os.Chmod(tmp.Name(), 0o600)
		}
		if werr == nil {
			werr = os.Rename(tmp.Name(), p)
		}
		if werr != nil {
			os.Remove(tmp.Name())
			return "", werr
		}
	}
	return dir, nil
}

type journalFile struct {
	Pseud    string `json:"sha256"`
	Revealed string `json:"revealed_sha256"`
}

type journalEntry struct {
	Time     string                 `json:"time"`
	Card     string                 `json:"card"`
	Template string                 `json:"template"`
	RunID    string                 `json:"run_id"`
	KeyID    string                 `json:"key_id"`
	Signer   string                 `json:"signer"`
	SHA256   string                 `json:"sha256"`
	Revealed string                 `json:"revealed_sha256"`
	Files    map[string]journalFile `json:"files"`
	Out      string                 `json:"out,omitempty"`
}

// Journal дописывает строку в локальный журнал раскрытий: только хеши, без имён.
func (res *Result) Journal(path, outDir string) error {
	e := journalEntry{Time: time.Now().UTC().Format(time.RFC3339), Card: res.Card.Card, Template: res.Card.Template,
		RunID: res.Card.Snapshot.RunID, KeyID: res.Card.Client.KeyID, SHA256: res.SHA256, Revealed: res.RevealedSHA,
		Files: map[string]journalFile{}, Out: outDir}
	if res.Signer != nil {
		e.Signer = res.Signer.ID
	}
	for n, h := range res.FileSHA {
		e.Files[n] = journalFile{Pseud: h[0], Revealed: h[1]}
	}
	line, _ := json.Marshal(e)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
