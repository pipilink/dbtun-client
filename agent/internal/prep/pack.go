// Package prep — этап подготовки: каталог запуска → архив с псевдонимами (pseudonymization.md, раздел 5).
package prep

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pipilink/dbtun/agent/internal/dict"
	"github.com/pipilink/dbtun/agent/internal/keys"
	"github.com/pipilink/dbtun/agent/internal/namemap"
	"github.com/pipilink/dbtun/agent/internal/pseud"
	"github.com/pipilink/dbtun/agent/internal/region"
	"github.com/pipilink/dbtun/agent/internal/registry"
	"github.com/pipilink/dbtun/agent/internal/sqllex"
)

// Options — параметры pack.
type Options struct {
	RunDir    string
	OutDir    string // родительский каталог для dbtun-out-<run_id>
	Key       *keys.Key
	MapPath   string
	Today     string // дата first_seen в карте; пусто — сегодня
	Version   string // версия dbtun-prep
	DeleteRaw bool
	Encrypt   *region.Key // ключ региона: архив ещё и шифруется age на него (<run>.age); nil — без шифрования
	// Applied — карточки, применённые на этом сервере dbtun-prep run, о которых сервис ещё не знает: уходят в
	// prep.applied манифеста, сервис отмечает их применёнными при загрузке снимка (без имён: номер, снимок, хеш, время)
	Applied []Applied
}

// Applied — запись prep.applied: карточка снимка run_id (в сервисе — snapshot), одобренный хеш, начало apply.sql;
// откат (dbtun-prep run --rollback) — rolled_back_at, начало rollback.sql, без applied_at.
type Applied struct {
	Card         string `json:"card"`
	Snapshot     string `json:"snapshot,omitempty"`
	RunID        string `json:"run_id"`
	SHA256       string `json:"sha256"`
	AppliedAt    string `json:"applied_at,omitempty"`
	RolledBackAt string `json:"rolled_back_at,omitempty"`
	Finished     string `json:"finished_at"`
}

// Report — итог pack.
type Report struct {
	RunID      string
	OutDir     string
	Archive    string
	Encrypted  string // <run>.age — то, что загружается в сервис; пусто — без шифрования
	Checks     []CheckReport
	ByKind     map[string]int
	Lex        sqllex.Result
	Masked     int
	Glued      []string
	MapNew     int
	MapTotal   int
	Warnings   []string // найденные имена таблиц, колонок и т. п.
	Visible    []string // имена, совпадающие с ключевыми словами: видимы по решению 3.3
	Dropped    []string // поля манифеста, которые не ушли
	DictNames  int
	DictHosts  int
	SourceRows int
}

// CheckReport — строка отчёта по проверке.
type CheckReport struct {
	ID, Status string
	RowsIn     int
	RowsOut    int
}

type checkEntry struct {
	raw    map[string]json.RawMessage
	id     string
	status string
	file   string
	schema registry.Check
}

var (
	reRunID   = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{4,16}$`)
	reCheckID = regexp.MustCompile(`^[a-z]+\.[a-z]+\.[a-z0-9_]+$`)
)

func refuse(format string, a ...any) error {
	return &Refusal{Reasons: []string{fmt.Sprintf(format, a...)}}
}

func rawString(r json.RawMessage) (string, bool) {
	if len(r) == 0 || string(r) == "null" {
		return "", false
	}
	var s string
	if err := json.Unmarshal(r, &s); err != nil {
		// число (dbid, int в классе ident.*) — берём как текст
		t := strings.TrimSpace(string(r))
		if t != "" && (t[0] == '-' || (t[0] >= '0' && t[0] <= '9')) {
			return t, true
		}
		return "", false
	}
	return s, true
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// eachLine читает JSON Lines; fn получает номер строки (с 1) и объект.
func eachLine(path string, fn func(n int, row map[string]json.RawMessage) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	n := 0
	for sc.Scan() {
		n++
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var row map[string]json.RawMessage
		if err := json.Unmarshal(line, &row); err != nil {
			return refuse("%s:%d: not a JSON object: %v", filepath.Base(path), n, err)
		}
		if err := fn(n, row); err != nil {
			return err
		}
	}
	return sc.Err()
}

// Pack выполняет шаги 1–8.
func Pack(o Options) (*Report, error) {
	if o.Today == "" {
		o.Today = time.Now().UTC().Format("2006-01-02")
	}
	rep := &Report{}

	// 1. Проверка входа.
	manData, err := os.ReadFile(filepath.Join(o.RunDir, "manifest.json"))
	if err != nil {
		return nil, err
	}
	var man map[string]json.RawMessage
	if err := json.Unmarshal(manData, &man); err != nil {
		return nil, refuse("manifest.json: %v", err)
	}
	if f, _ := rawString(man["format"]); f != "dbtun-run/1" {
		return nil, refuse("manifest.json: unknown format %q", f)
	}
	runID, _ := rawString(man["run_id"])
	if !reRunID.MatchString(runID) {
		return nil, refuse("manifest.json: bad run_id %q", runID)
	}
	rep.RunID = runID
	var coll struct{ DBMS, Version string }
	if err := json.Unmarshal(man["collector"], &coll); err != nil {
		return nil, refuse("manifest.json: bad collector block")
	}
	rel, err := registry.Get(coll.DBMS, coll.Version)
	if err != nil {
		return nil, refuse("%v", err)
	}
	var rawChecks []map[string]json.RawMessage
	if err := json.Unmarshal(man["checks"], &rawChecks); err != nil {
		return nil, refuse("manifest.json: bad checks list")
	}
	var checks []*checkEntry
	for _, rc := range rawChecks {
		c := &checkEntry{raw: rc}
		c.id, _ = rawString(rc["id"])
		c.status, _ = rawString(rc["status"])
		sch, ok := rel.Checks[c.id]
		if !reCheckID.MatchString(c.id) || !ok {
			return nil, refuse("check %q is not in collector release %s %s", c.id, coll.DBMS, coll.Version)
		}
		if n, _ := rawString(rc["schema"]); n != strconv.Itoa(sch.Schema) {
			return nil, refuse("%s: schema %s, release has %d", c.id, n, sch.Schema)
		}
		c.schema = sch
		if f, ok := rawString(rc["file"]); ok {
			if f != "data/"+c.id+".jsonl" {
				return nil, refuse("%s: unexpected file %q", c.id, f)
			}
			want, _ := rawString(rc["sha256"])
			got, err := fileSHA256(filepath.Join(o.RunDir, f))
			if err != nil {
				return nil, refuse("%s: %v", c.id, err)
			}
			if got != want {
				return nil, refuse("%s: sha256 mismatch: the run directory was changed after collection", c.id)
			}
			c.file = filepath.Join(o.RunDir, f)
		}
		checks = append(checks, c)
	}

	// 4. Словарь: проверки inv, манифест, карта.
	mp, err := namemap.Load(o.MapPath, o.Key.MapKey(), o.Key.ID())
	if err != nil {
		return nil, err
	}
	// словарь строится только из этого запуска: карта прошлых запусков усиливает детектор утечек (шаг 6), но не меняет
	// преобразование — иначе результат зависел бы от того, что и в каком порядке упаковано раньше
	d := dict.Of(coll.DBMS) // диалект: словарь встроенного, лексер, нормальная форма имён
	pg := d == dict.Postgres
	names := newNames(d)
	var target map[string]json.RawMessage
	_ = json.Unmarshal(man["target"], &target)
	addTarget(names, target, pg)
	for _, c := range checks {
		if c.file == "" || !hasIdent(c.schema) && c.id != "pg.inv.settings" {
			continue
		}
		if err := collectNames(names, c, pg); err != nil {
			return nil, err
		}
	}
	names.freeze()
	rep.DictNames, rep.DictHosts = len(names.kinds), len(names.hosts)

	p := pseud.NewDialect(o.Key.Pseud(), mp, o.Today, d.Name)
	t := newTx(p, names, d)

	// 5. Преобразование. Сначала проверки с кусками текста: их алиасы нужны планам того же sql_id.
	if err := os.MkdirAll(o.OutDir, 0o755); err != nil {
		return nil, err
	}
	outName := "dbtun-out-" + runID
	finalDir := filepath.Join(o.OutDir, outName)
	if _, err := os.Stat(finalDir); err == nil {
		return nil, fmt.Errorf("%s already exists", finalDir)
	}
	stage, err := os.MkdirTemp(o.OutDir, ".dbtun-stage-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	base := "dbtun-" + runID
	if err := os.MkdirAll(filepath.Join(stage, base, "data"), 0o755); err != nil {
		return nil, err
	}

	aliases := map[string]map[string]string{} // sql_id → метки алиасов
	results := map[string]*CheckReport{}
	outSums := map[string]string{}
	order := make([]*checkEntry, 0, len(checks))
	for _, c := range checks {
		if isGlue(c.schema) {
			order = append(order, c)
		}
	}
	for _, c := range checks {
		if !isGlue(c.schema) {
			order = append(order, c)
		}
	}
	for _, c := range order {
		cr := &CheckReport{ID: c.id, Status: c.status}
		results[c.id] = cr
		if c.file == "" {
			continue
		}
		rel := "data/" + c.id + ".jsonl"
		dst := filepath.Join(stage, base, rel)
		if isGlue(c.schema) {
			rep.Glued = append(rep.Glued, c.id)
			err = t.processGlue(c, dst, aliases, cr)
		} else {
			err = t.processRows(c, dst, aliases, cr)
		}
		if err != nil {
			return nil, err
		}
		rep.SourceRows += cr.RowsIn
		if outSums[rel], err = fileSHA256(dst); err != nil {
			return nil, err
		}
	}

	// Манифест.
	outMan, dropped := t.manifest(man, target, checks, results, outSums, o, rep)
	rep.Dropped = dropped
	manOut, _ := json.MarshalIndent(outMan, "", "  ")
	manOut = append(manOut, '\n')

	// 6. Детектор утечек: словарь этого запуска и карта (прошлые запуски и новые записи этого).
	names.AddMap(mp)
	strict, warn, hostSubs, digits, visible := names.leakTerms()
	sort.Strings(visible)
	rep.Visible = visible
	ls := newLeakScanner(d, strict, warn, hostSubs, digits)
	scanJSON(ls, "manifest.json", manOut)
	for _, c := range checks {
		if c.file == "" {
			continue
		}
		rel := "data/" + c.id + ".jsonl"
		if err := scanFile(ls, filepath.Join(stage, base, rel), rel, c.schema); err != nil {
			return nil, err
		}
	}
	if r := ls.refusal(); r != nil {
		return nil, r
	}
	rep.Warnings = ls.warnings()

	// 7. Запись: manifest.json, SHA256SUMS, tar.gz, report.txt; карта — только после успеха.
	if err := os.WriteFile(filepath.Join(stage, base, "manifest.json"), manOut, 0o644); err != nil {
		return nil, err
	}
	outSums["manifest.json"], _ = fileSHA256(filepath.Join(stage, base, "manifest.json"))
	var sums strings.Builder
	keysSorted := make([]string, 0, len(outSums))
	for k := range outSums {
		keysSorted = append(keysSorted, k)
	}
	sort.Strings(keysSorted)
	for _, k := range keysSorted {
		fmt.Fprintf(&sums, "%s  %s\n", outSums[k], k)
	}
	if err := os.WriteFile(filepath.Join(stage, base, "SHA256SUMS"), []byte(sums.String()), 0o644); err != nil {
		return nil, err
	}
	mtime := time.Unix(0, 0).UTC()
	if fin, ok := rawString(man["finished_at"]); ok {
		if tm, err := time.Parse(time.RFC3339, fin); err == nil {
			mtime = tm
		}
	}
	finalStage := filepath.Join(stage, outName)
	if err := os.MkdirAll(finalStage, 0o755); err != nil {
		return nil, err
	}
	archive := filepath.Join(finalStage, base+".tar.gz")
	if err := writeTarGz(archive, filepath.Join(stage, base), base, mtime); err != nil {
		return nil, err
	}
	rep.ByKind, rep.Lex, rep.Masked = t.ByKind, t.Lex, t.Masked
	rep.MapNew, rep.MapTotal = p.New, len(mp.Entries)
	for _, c := range checks {
		rep.Checks = append(rep.Checks, *results[c.id])
	}
	if o.Encrypt != nil {
		if err := encryptFile(archive, filepath.Join(finalStage, base+".age"), o.Encrypt); err != nil {
			return nil, err
		}
	}
	if err := os.WriteFile(filepath.Join(finalStage, "report.txt"), []byte(rep.Text(o)), 0o644); err != nil {
		return nil, err
	}
	if err := os.Rename(finalStage, finalDir); err != nil {
		return nil, err
	}
	rep.OutDir, rep.Archive = finalDir, filepath.Join(finalDir, base+".tar.gz")
	if o.Encrypt != nil {
		rep.Encrypted = filepath.Join(finalDir, base+".age")
	}
	if err := mp.Save(o.MapPath, o.Key.MapKey(), o.Key.ID()); err != nil {
		return nil, fmt.Errorf("archive written, but the map was not saved: %v", err)
	}
	// 8. Уборка.
	if o.DeleteRaw {
		if err := os.RemoveAll(o.RunDir); err != nil {
			return rep, fmt.Errorf("archive written, but the run directory was not deleted: %v", err)
		}
	}
	return rep, nil
}

func addTarget(n *Names, target map[string]json.RawMessage, pg bool) {
	norm := strings.ToUpper
	if pg {
		norm = pseud.PGNorm // база подключения и cluster_name
	}
	if v, ok := rawString(target["db_name"]); ok {
		n.Add(norm(v), pseud.KindDB)
	}
	if v, ok := rawString(target["instance"]); ok {
		n.Add(norm(v), pseud.KindDB)
	}
	if v, ok := rawString(target["container"]); ok {
		n.Add(strings.ToUpper(v), pseud.KindDB) // PDB сеанса в CDB; CDB$ROOT встроенное
	}
	if v, ok := rawString(target["host"]); ok {
		n.Add(v, pseud.KindHost)
	}
	if v, ok := rawString(target["dbid"]); ok {
		n.dbids[pseud.Normalize(pseud.NSDBID, v)] = true
	}
}

func hasIdent(s registry.Check) bool {
	for _, c := range s.Columns {
		if strings.HasPrefix(c.Class, "ident.") {
			return true
		}
	}
	return false
}

// collectNames добавляет в словарь имена из колонок ident.* (и параметров с именами базы, сервисов, домена).
func collectNames(n *Names, c *checkEntry, pg bool) error {
	return eachLine(c.file, func(_ int, row map[string]json.RawMessage) error {
		vals := map[string]string{}
		for k, r := range row {
			if s, ok := rawString(r); ok {
				vals[k] = s
			}
		}
		if c.id == "pg.inv.settings" {
			if g := strings.ToUpper(vals["name"]); strings.Contains(g, "_") {
				n.gucs[g] = true // имя параметра в тексте SET видно, как и в самой проверке
			}
			switch vals["name"] {
			case "cluster_name":
				if v := strings.TrimSpace(vals["setting"]); v != "" {
					n.Add(pseud.PGNorm(v), pseud.KindDB)
				}
			case "listen_addresses":
				for _, h := range strings.Split(vals["setting"], ",") {
					if h = strings.TrimSpace(h); h != "" && h != "*" {
						n.Add(h, pseud.KindHost)
					}
				}
			}
			return nil
		}
		if c.id == "ora.inv.parameters" {
			name := strings.ToLower(vals["name"])
			v := vals["value"]
			switch name {
			case "db_name", "db_unique_name", "instance_name":
				n.Add(strings.ToUpper(strings.TrimSpace(v)), pseud.KindDB)
			case "service_names":
				for _, s := range strings.Split(v, ",") {
					s = strings.TrimSpace(s)
					n.Add(strings.ToUpper(s), pseud.KindService)
					n.hosts[strings.ToLower(s)] = true
				}
			case "db_domain":
				if d := strings.TrimSpace(v); d != "" {
					n.hosts[strings.ToLower(d)] = true
				}
			}
			return nil
		}
		for _, col := range c.schema.Columns {
			v, ok := vals[col.Name]
			if !ok || !strings.HasPrefix(col.Class, "ident.") {
				continue
			}
			ns, kind, upper := identKind(col.Class, col.Name, vals)
			switch ns {
			case pseud.NSName:
				if pg {
					v = pseud.PGNorm(v)
				} else if upper {
					v = strings.ToUpper(v)
				}
				n.Add(v, kind)
			case pseud.NSHost:
				n.Add(v, pseud.KindHost)
			case pseud.NSDBID:
				n.dbids[pseud.Normalize(pseud.NSDBID, v)] = true
			case pseud.NSApp:
				if m := reAppTemplate.FindStringSubmatch(v); m != nil {
					n.Add(m[2], pseud.KindHost)
				}
			}
		}
		return nil
	})
}

// isGlue — проверка с кусками длинного текста: колонки piece и одна колонка sql_text.
func isGlue(s registry.Check) bool {
	piece, text := false, 0
	for _, c := range s.Columns {
		if c.Name == "piece" && c.Class == "metric" {
			piece = true
		}
		if c.Class == "sql_text" {
			text++
		}
	}
	return piece && text == 1
}

func (t *tx) processGlue(c *checkEntry, dst string, aliases map[string]map[string]string, cr *CheckReport) error {
	textCol := ""
	var keyCols []string
	for _, col := range c.schema.Columns {
		switch {
		case col.Class == "sql_text":
			textCol = col.Name
		case col.Name != "piece":
			keyCols = append(keyCols, col.Name)
		}
	}
	type group struct {
		row    map[string]json.RawMessage
		pieces map[int]string
	}
	groups := map[string]*group{}
	var order []string
	err := eachLine(c.file, func(n int, row map[string]json.RawMessage) error {
		cr.RowsIn++
		var kb strings.Builder
		for _, k := range keyCols {
			kb.Write(row[k])
			kb.WriteByte(0)
		}
		key := kb.String()
		g := groups[key]
		if g == nil {
			g = &group{row: row, pieces: map[int]string{}}
			groups[key] = g
			order = append(order, key)
		}
		ps, _ := rawString(row["piece"])
		pn, err := strconv.Atoi(ps)
		if err != nil {
			return refuse("%s:%d: bad piece %q", c.id, n, ps)
		}
		txt, _ := rawString(row[textCol])
		g.pieces[pn] = txt
		return nil
	})
	if err != nil {
		return err
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	w := bufio.NewWriterSize(f, 1<<20)
	for _, key := range order {
		g := groups[key]
		nums := make([]int, 0, len(g.pieces))
		for pn := range g.pieces {
			nums = append(nums, pn)
		}
		sort.Ints(nums)
		var full strings.Builder
		for _, pn := range nums {
			full.WriteString(g.pieces[pn])
		}
		row := g.row
		textJSON := mustJSON(full.String())
		row[textCol] = textJSON
		row["piece"] = json.RawMessage("1")
		sqlID, _ := rawString(row["sql_id"])
		al := sqllex.Labels(sqllex.TableAliases(full.String(), t.env))
		if sqlID != "" {
			aliases[sqlID] = al
		}
		line, err := t.row(c, row, al)
		if err != nil {
			return err
		}
		w.Write(line)
		cr.RowsOut++
	}
	if err := w.Flush(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func (t *tx) processRows(c *checkEntry, dst string, aliases map[string]map[string]string, cr *CheckReport) error {
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	w := bufio.NewWriterSize(f, 1<<20)
	err = eachLine(c.file, func(n int, row map[string]json.RawMessage) error {
		cr.RowsIn++
		var al map[string]string
		if id, ok := rawString(row["sql_id"]); ok {
			al = aliases[id]
		}
		line, err := t.row(c, row, al)
		if err != nil {
			return err
		}
		w.Write(line)
		cr.RowsOut++
		return nil
	})
	if err != nil {
		f.Close()
		return err
	}
	if err := w.Flush(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// row собирает выходную строку: колонки схемы по порядку, ключи вне схемы отбрасываются.
func (t *tx) row(c *checkEntry, row map[string]json.RawMessage, al map[string]string) ([]byte, error) {
	vals := map[string]string{}
	for _, col := range c.schema.Columns {
		if s, ok := rawString(row[col.Name]); ok {
			vals[col.Name] = s
		}
	}
	var b bytes.Buffer
	b.WriteByte('{')
	for i, col := range c.schema.Columns {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(mustJSON(col.Name))
		b.WriteByte(':')
		raw, present := row[col.Name]
		v, notNull := vals[col.Name]
		if !present || !notNull {
			b.WriteString("null")
			continue
		}
		if v == "" && raw[0] == '"' { // пустая строка (PostgreSQL: application_name, query) — как есть
			b.WriteString(`""`)
			continue
		}
		switch {
		case col.Class == "metric" || col.Class == "time" || col.Class == "enum" || strings.HasPrefix(col.Class, "id."):
			b.Write(raw)
		case strings.HasPrefix(col.Class, "ident."):
			b.Write(mustJSON(t.ident(col.Class, col.Name, v, vals)))
		case col.Class == "sql_text":
			if al == nil {
				al = sqllex.Labels(sqllex.TableAliases(v, t.env))
			}
			b.Write(mustJSON(t.sql(v, al)))
		case col.Class == "plan_text":
			if al == nil {
				al = map[string]string{}
			}
			b.Write(mustJSON(t.sql(v, al)))
		case col.Class == "free_text":
			b.Write(mustJSON(t.text(v, false)))
		case col.Class == "param_value":
			b.Write(mustJSON(t.param(vals["name"], v, vals)))
		case col.Class == "net_value":
			b.Write(mustJSON(t.netValue(vals["param"], v)))
		case col.Class == "path":
			b.Write(mustJSON(t.path(v)))
		case col.Class == "ip":
			b.Write(mustJSON(t.ip(v)))
		default:
			return nil, refuse("%s.%s: unknown class %q", c.id, col.Name, col.Class)
		}
	}
	b.WriteString("}\n")
	return b.Bytes(), nil
}

func mustJSON(s string) json.RawMessage {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return bytes.TrimRight(b.Bytes(), "\n")
}

// ordered — JSON-объект с ключами в заданном порядке.
type ordered []kv

type kv struct {
	K string
	V any
}

func (o ordered) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, x := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(mustJSON(x.K))
		b.WriteByte(':')
		v, err := json.Marshal(x.V)
		if err != nil {
			return nil, err
		}
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func pick(src map[string]json.RawMessage, keys []string, dropped *[]string, prefix string) ordered {
	known := map[string]bool{}
	var out ordered
	for _, k := range keys {
		known[k] = true
		if v, ok := src[k]; ok {
			out = append(out, kv{k, v})
		}
	}
	extra := make([]string, 0)
	for k := range src {
		if !known[k] {
			extra = append(extra, prefix+k)
		}
	}
	sort.Strings(extra)
	*dropped = append(*dropped, extra...)
	return out
}

// cloudNames — провайдеры управляемого PostgreSQL, которые знает коллектор (--cloud).
var cloudNames = map[string]bool{"rds": true, "aurora": true, "yandex": true, "cloudsql": true, "azure": true,
	"managed": true}

// runtimeNames — среды контейнеров, которые различает коллектор (lib/container.sh, detect_runtime).
var runtimeNames = map[string]bool{"docker": true, "podman": true, "kubernetes": true, "container": true}

var reVariant = regexp.MustCompile(`^[a-z0-9_-]{1,24}$`)

// Задание сервиса (коллектор 0.1.23, collect.sh --job): номер задания и снимок, к которому оно, — служебные id сервиса.
var (
	reJobID   = regexp.MustCompile(`^j-[0-9a-f]{16}$`)
	reJobSnap = regexp.MustCompile(`^[0-9a-f]{16}$`)
)

// jobBlock — поле job манифеста точечного сбора: только id и snapshot по шаблону, иначе поле отбрасывается.
func jobBlock(raw json.RawMessage) (ordered, bool) {
	var j map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &j) != nil || len(j) != 2 {
		return nil, false
	}
	id, ok1 := rawString(j["id"])
	snap, ok2 := rawString(j["snapshot"])
	if !ok1 || !ok2 || !reJobID.MatchString(id) || !reJobSnap.MatchString(snap) {
		return nil, false
	}
	return ordered{{"id", id}, {"snapshot", snap}}, true
}

func (t *tx) manifest(man, target map[string]json.RawMessage, checks []*checkEntry, results map[string]*CheckReport,
	sums map[string]string, o Options, rep *Report) (ordered, []string) {
	var dropped []string
	str := func(s string) json.RawMessage { return mustJSON(s) }

	tg := pick(target, []string{"dbms", "version", "edition", "cdb", "role", "open_mode", "platform", "dbid",
		"db_name", "instance", "host", "container", "startup_time", "db_tz", "os_tz", "licenses", "statspack", "sysdba",
		"window", "os", "version_num", "server_tz", "superuser", "monitor", "extensions", "databases", "cloud", "variant",
		"runtime"},
		&dropped, "target.")
	for i, x := range tg {
		raw := x.V.(json.RawMessage)
		v, ok := rawString(raw)
		if !ok {
			continue
		}
		switch x.K {
		case "cloud": // провайдер управляемого сервиса — только из списка коллектора
			if !cloudNames[v] {
				tg[i].V = json.RawMessage("null")
				dropped = append(dropped, "target.cloud")
			}
		case "runtime": // база в контейнере (коллектор 0.1.19): только тип среды, без имени контейнера
			if !runtimeNames[v] {
				tg[i].V = json.RawMessage("null")
				dropped = append(dropped, "target.runtime")
			}
		case "variant": // редакция форка (pgpro_edition): короткое слово
			if !reVariant.MatchString(v) {
				tg[i].V = json.RawMessage("null")
				dropped = append(dropped, "target.variant")
			}
		case "dbid":
			tg[i].V = str(t.ident("ident.dbid", "dbid", v, nil))
		case "db_name":
			tg[i].V = str(t.ident("ident.db", "db_name", v, nil))
		case "instance":
			tg[i].V = str(t.ident("ident.instance", "instance", v, nil))
		case "container":
			tg[i].V = str(t.ident("ident.db", "container", v, nil))
		case "host":
			tg[i].V = str(t.ident("ident.host", "host", v, nil))
		}
	}

	var params map[string]json.RawMessage
	_ = json.Unmarshal(man["params"], &params)
	pr := pick(params, []string{"packs", "checks", "window_days", "since", "excluded"}, &dropped, "params.")

	var outChecks []ordered
	for _, c := range checks {
		oc := pick(c.raw, []string{"id", "schema", "variant", "status", "reason", "code", "message", "rows",
			"truncated", "elapsed_s", "file", "sha256", "databases", "failed_dbs"}, &dropped, "checks["+c.id+"].")
		for i, x := range oc {
			switch x.K {
			case "message":
				if v, ok := rawString(x.V.(json.RawMessage)); ok {
					oc[i].V = str(t.text(v, false))
				}
			case "rows":
				if c.file != "" {
					oc[i].V = results[c.id].RowsOut
				}
			case "sha256":
				oc[i].V = sums["data/"+c.id+".jsonl"]
			}
		}
		outChecks = append(outChecks, oc)
	}
	counters := ordered{{"names", sumKinds(t.ByKind)}, {"aliases", t.Lex.Aliases}, {"strings", t.Lex.Strings + t.Masked},
		{"numbers", t.Lex.Numbers}, {"dates", t.Lex.Dates}, {"binds", t.Lex.Binds}, {"comments", t.Lex.Comments}}
	glued := rep.Glued
	if glued == nil {
		glued = []string{}
	}
	prepBlock := ordered{{"version", o.Version}, {"key_id", o.Key.ID()}, {"client_pub", o.Key.ClientPub()},
		{"region", o.Key.Region}, {"dialect", t.d.Name}, {"encrypted", o.Encrypt != nil}}
	if o.Encrypt != nil { // на какой ключ региона зашифрован архив: сервис сверит его со своим (dev в бою — отказ)
		prepBlock = append(prepBlock, kv{"encryption", ordered{{"format", "age"}, {"region_key", o.Encrypt.Name},
			{"env", o.Encrypt.Env}, {"recipient", o.Encrypt.Age}}})
	}
	prepBlock = append(prepBlock, kv{"glued", glued}, kv{"counters", counters})
	if len(o.Applied) > 0 {
		prepBlock = append(prepBlock, kv{"applied", o.Applied})
	}

	out := ordered{}
	for _, k := range []string{"format", "run_id", "kind", "baseline_run", "collector", "started_at", "finished_at"} {
		if v, ok := man[k]; ok {
			out = append(out, kv{k, v})
		}
		if k == "baseline_run" {
			if raw, ok := man["job"]; ok {
				if jb, ok := jobBlock(raw); ok {
					out = append(out, kv{"job", jb})
				} else {
					dropped = append(dropped, "job")
				}
			}
		}
	}
	out = append(out, kv{"params", pr}, kv{"target", tg}, kv{"checks", outChecks}, kv{"prep", prepBlock})
	for k := range man {
		switch k {
		case "format", "run_id", "kind", "baseline_run", "collector", "started_at", "finished_at", "params", "target",
			"checks", "job":
		default:
			dropped = append(dropped, k)
		}
	}
	return out, dropped
}

func sumKinds(m map[string]int) int {
	s := 0
	for _, v := range m {
		s += v
	}
	return s
}

// scanJSON проверяет все строковые значения JSON-документа (ключи — наши, их не проверяем).
func scanJSON(ls *leakScanner, file string, data []byte) {
	var doc any
	if err := json.Unmarshal(data, &doc); err != nil {
		return
	}
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch x := v.(type) {
		case string:
			where := func() string { return file + ":" + path }
			if file == "manifest.json" && reManifestVocab.MatchString(path) {
				ls.ScanStrict(x, where) // имя проверки и её файла — словарь dbtun (ora.inv.version), не имена клиента
			} else {
				ls.Scan(x, where)
			}
		case map[string]any:
			for k, e := range x {
				walk(path+"."+k, e)
			}
		case []any:
			for i, e := range x {
				walk(fmt.Sprintf("%s[%d]", path, i), e)
			}
		}
	}
	walk("", doc)
}

// reManifestVocab — поля манифеста со словом из словаря самого dbtun: id проверки (ora.inv.version), её файл, вариант,
// состояние; списки проверок и пакетов запуска в params (точечный сбор: ora.job.sql_binds). Колонка клиента VERSION,
// INSTANCE или JOB с ними совпадает — это не утечка; строгие виды (схема, хост, база) ищутся и здесь.
var reManifestVocab = regexp.MustCompile(`^(\.checks\[\d+\]\.(id|file|variant|status|reason|skip_reason)|` +
	`\.params\.(checks|excluded|packs)\[\d+\])$`)

// dictClass — значения поля берутся из словаря СУБД: предупреждения детектора в нём — ложные (leak.go, ScanStrict).
func dictClass(class string) bool { return class == "enum" || class == "param_value" }

func scanFile(ls *leakScanner, path, rel string, sch registry.Check) error {
	strictOnly := map[string]bool{}
	for _, col := range sch.Columns {
		if dictClass(col.Class) {
			strictOnly[col.Name] = true
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	n := 0
	for sc.Scan() {
		n++
		var row map[string]json.RawMessage
		if err := json.Unmarshal(sc.Bytes(), &row); err != nil {
			return err
		}
		strs := map[string]string{}
		for k, v := range row {
			if len(v) == 0 || v[0] != '"' {
				continue
			}
			var s string
			_ = json.Unmarshal(v, &s)
			strs[k] = s
		}
		for k, s := range strs {
			kk, nn := k, n
			where := func() string { return fmt.Sprintf("%s:%d:%s", rel, nn, kk) }
			// член встроенного пакета (object_name у object_owner DBMS_SQLTUNE) преобразование оставило как есть:
			// совпадение с процедурой из прежней карты — не утечка
			if strictOnly[k] || ls.d != nil && builtinMember(ls.d, k, strs) {
				ls.ScanStrict(s, where)
			} else {
				ls.Scan(s, where)
			}
		}
	}
	return sc.Err()
}

// writeTarGz пакует каталог dir под именем base; вывод детерминирован (порядок, время, владелец).
func writeTarGz(dst, dir, base string, mtime time.Time) error {
	var files []string
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return err
	}
	sort.Strings(files)
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	gz, _ := gzip.NewWriterLevel(f, gzip.BestCompression)
	tw := tar.NewWriter(gz)
	dirs := map[string]bool{}
	addDir := func(name string) error {
		if dirs[name] {
			return nil
		}
		dirs[name] = true
		return tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: name + "/", Mode: 0o755, ModTime: mtime,
			Format: tar.FormatUSTAR})
	}
	for _, p := range files {
		rel, _ := filepath.Rel(dir, p)
		name := base + "/" + filepath.ToSlash(rel)
		parts := strings.Split(name, "/")
		for i := 1; i < len(parts); i++ {
			if err := addDir(strings.Join(parts[:i], "/")); err != nil {
				return err
			}
		}
		src, err := os.Open(p)
		if err != nil {
			return err
		}
		st, err := src.Stat()
		if err == nil {
			err = tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o644, Size: st.Size(),
				ModTime: mtime, Format: tar.FormatUSTAR})
		}
		if err == nil {
			_, err = io.Copy(tw, src)
		}
		src.Close()
		if err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	return f.Close()
}

// IsRefusal — ошибка означает отказ (код выхода 1), а не сбой.
func IsRefusal(err error) bool {
	var r *Refusal
	return errors.As(err, &r)
}
