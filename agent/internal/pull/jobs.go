package pull

// Задания точечного сбора (dbtun-job/1, docs/spec/check-pack-format.md, раздел 6): сервис выдаёт их к снимку по
// находке-гипотезе; сервер клиента забирает задания своих баз (тело псевдонима DBID есть в его карте имён) любым ключом
// загрузки организации и кладёт в каталог заданий с блоком db — настоящими DBID и PDB по карте. Коллектор
// (dbtun-collect --jobs DIR) собирает по каждому и сверяет базу: задание другой базы этого сервера он не соберёт.
// Ничего не запускает и в базу не ходит.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/pipilink/dbtun/agent/internal/pseud"
	"github.com/pipilink/dbtun/agent/internal/reveal"
	"github.com/pipilink/dbtun/agent/internal/upload"
)

// DoneDir — подкаталог каталога заданий: собранные задания (туда их переносит коллектор).
const DoneDir = "done"

// JobCollectorMin — коллектор, который понимает блок db задания (0.1.25): со старым — понятный отказ «нужен новее».
const JobCollectorMin = "0.1.25"

var (
	reJob     = regexp.MustCompile(`^j-[0-9a-f]{16}$`)
	reJobFile = regexp.MustCompile(`^(j-[0-9a-f]{16})\.json$`)
	reSnap    = regexp.MustCompile(`^[0-9a-f]{16}$`)
	reVer     = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
)

// JobItem — выданное задание из списка сервиса (база — псевдонимами).
type JobItem struct {
	Job       json.RawMessage `json:"job"`
	Snapshot  string          `json:"snapshot"`
	CreatedAt string          `json:"created_at"`
	FetchedAt string          `json:"fetched_at"`
	Target    struct {
		DBMS      string `json:"dbms"`
		DBID      string `json:"dbid"`
		Container string `json:"container"`
	} `json:"target"`
}

// JobDoc — ответ сервиса на GET /api/pull/jobs.
type JobDoc struct {
	KeyID string    `json:"key_id"`
	Jobs  []JobItem `json:"jobs"`
}

// JobStatus — что сделано с заданием.
type JobStatus string

const (
	JobNew     JobStatus = "new"       // записано в каталог
	JobSame    JobStatus = "same"      // уже в каталоге, то же
	JobDone    JobStatus = "collected" // уже собрано (в done/), итог ещё не принят сервисом
	JobOther   JobStatus = "other-db"  // база, которую этот сервер не упаковывал (DBID нет в карте)
	JobGone    JobStatus = "removed"   // было в каталоге, сервис его больше не выдаёт (итог пришёл или срок вышел)
	JobRefused JobStatus = "refused"   // задание не по форме или база не раскрылась — ничего не записано
)

// JobOutcome — итог по заданию.
type JobOutcome struct {
	ID       string
	Snapshot string
	DBMS     string
	SQLIDs   int
	DB       string // раскрытая база: «DBID 3630897378, PDB APP» — только у записанных
	Path     string
	Status   JobStatus
	Err      error
}

// ListJobs — выданные задания без итога к снимкам ключа клиента.
func ListJobs(ctx context.Context, o Options) (*JobDoc, error) {
	raw, err := upload.Get(ctx, o.Upload, "/api/pull/jobs?key_id="+url.QueryEscape(o.Key.ID()), o.HTTP)
	if err != nil {
		return nil, err
	}
	var doc JobDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("job list: %v", err)
	}
	return &doc, nil
}

// SyncJobs — задания своих баз — в dir/<задание>.json; задания каталога, которых сервис больше не выдаёт, удаляются.
func SyncJobs(ctx context.Context, o Options, dir string) ([]JobOutcome, error) {
	doc, err := ListJobs(ctx, o)
	if err != nil {
		return nil, err
	}
	return syncJobs(doc, o, dir)
}

func syncJobs(doc *JobDoc, o Options, dir string) ([]JobOutcome, error) {
	if !o.DryRun {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	keep := map[string]bool{}
	var out []JobOutcome
	for _, it := range doc.Jobs {
		r := JobOutcome{Snapshot: it.Snapshot, DBMS: it.Target.DBMS}
		if r.DBMS == "" {
			r.DBMS = "oracle"
		}
		job, err := parseJob(it)
		if err != nil {
			var head struct {
				ID string `json:"job_id"`
			}
			if json.Unmarshal(it.Job, &head) == nil && reJob.MatchString(head.ID) {
				r.ID = head.ID
			}
			r.Status, r.Err = JobRefused, err
			out = append(out, r)
			continue
		}
		r.ID, r.SQLIDs = job["job_id"].(string), sqlIDs(job)
		if !Mine(o.Map, it.Target.DBID) {
			r.Status = JobOther
			out = append(out, r)
			continue
		}
		keep[r.ID] = true
		r.Path = filepath.Join(dir, r.ID+".json")
		if fileExists(filepath.Join(dir, DoneDir, r.ID+".json")) {
			r.Status, r.Path = JobDone, filepath.Join(dir, DoneDir, r.ID+".json")
			out = append(out, r)
			continue
		}
		rv := reveal.NewFor(o.Key, o.Map, map[bool]string{true: pseud.Postgres, false: "oracle"}[r.DBMS == pseud.Postgres])
		dbid := rv.Reveal("dbid", it.Target.DBID, reveal.Text)
		cont := ""
		if it.Target.Container != "" {
			cont = rv.Reveal("container", it.Target.Container, reveal.Text)
		}
		if err := rv.Err(); err != nil {
			r.Status, r.Err = JobRefused, err
			out = append(out, r)
			continue
		}
		if _, err := RevealJob(job, rv); err != nil {
			r.Status, r.Err = JobRefused, err
			out = append(out, r)
			continue
		}
		r.DB = "DBID " + dbid
		if cont != "" {
			r.DB += ", container " + cont
		}
		job["db"] = map[string]any{"dbid": dbid, "container": cont}
		if v, _ := job["collector_min"].(string); !verGE(v, JobCollectorMin) {
			job["collector_min"] = JobCollectorMin
		}
		data, err := json.MarshalIndent(job, "", " ")
		if err != nil {
			return out, err
		}
		data = append(data, '\n')
		if old, err := os.ReadFile(r.Path); err == nil && bytes.Equal(old, data) {
			r.Status = JobSame
			out = append(out, r)
			continue
		}
		r.Status = JobNew
		if !o.DryRun {
			if err := writeFile0600(r.Path, data); err != nil {
				return out, err
			}
		}
		out = append(out, r)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		m := reJobFile.FindStringSubmatch(e.Name())
		if m == nil || e.IsDir() || keep[m[1]] {
			continue
		}
		r := JobOutcome{ID: m[1], Path: filepath.Join(dir, e.Name()), Status: JobGone}
		if !o.DryRun {
			if err := os.Remove(r.Path); err != nil {
				return out, err
			}
		}
		out = append(out, r)
	}
	return out, nil
}

// parseJob — задание dbtun-job/1 из списка: формат, номер, снимок, только проверки с параметрами; числа — как есть.
func parseJob(it JobItem) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(it.Job))
	dec.UseNumber()
	var job map[string]any
	if err := dec.Decode(&job); err != nil {
		return nil, fmt.Errorf("job: %v", err)
	}
	id, _ := job["job_id"].(string)
	if f, _ := job["format"].(string); f != "dbtun-job/1" {
		return nil, fmt.Errorf("job %s: format %q, expected dbtun-job/1", id, f)
	}
	if !reJob.MatchString(id) {
		return nil, fmt.Errorf("job: bad job_id %q", id)
	}
	if s, _ := job["snapshot"].(string); !reSnap.MatchString(s) || s != it.Snapshot {
		return nil, fmt.Errorf("job %s: snapshot %q does not match the list (%s)", id, s, it.Snapshot)
	}
	if _, ok := job["db"]; ok {
		return nil, fmt.Errorf("job %s: the service must not name the database (db is written here)", id)
	}
	if v, _ := job["collector_min"].(string); !reVer.MatchString(v) {
		return nil, fmt.Errorf("job %s: bad collector_min %q", id, v)
	}
	if c, _ := job["checks"].([]any); len(c) == 0 {
		return nil, fmt.Errorf("job %s: no checks", id)
	}
	return job, nil
}

// reName — имя PostgreSQL после раскрытия: «схема.таблица.колонка» без кавычек — такие имена коллектор принимает.
var reName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}(\.[A-Za-z_][A-Za-z0-9_]{0,62})*$`)

// JobDBMS — СУБД задания по его проверкам: pg.* — postgres, иначе oracle.
func JobDBMS(job map[string]any) string {
	checks, _ := job["checks"].([]any)
	for _, c := range checks {
		cm, _ := c.(map[string]any)
		if id, _ := cm["id"].(string); strings.HasPrefix(id, "pg.") {
			return pseud.Postgres
		}
	}
	return "oracle"
}

// RevealJob — имена в параметрах задания (псевдонимы сервиса, например «S_….T_….X_…» колонок условия PostgreSQL) —
// настоящими по карте имён; sql_id и queryid не меняются. Возвращает число раскрытых значений. Раскрытое имя с
// знаками вне латиницы, цифр и «_» — отказ: коллектор такие не принимает (и не подставит в запрос).
func RevealJob(job map[string]any, rv *reveal.Revealer) (int, error) {
	n := 0
	id, _ := job["job_id"].(string)
	checks, _ := job["checks"].([]any)
	for _, c := range checks {
		cm, _ := c.(map[string]any)
		cid, _ := cm["id"].(string)
		params, _ := cm["params"].(map[string]any)
		for name, list := range params {
			vals, _ := list.([]any)
			for i, x := range vals {
				v, ok := x.(string)
				if !ok || !rePseud.MatchString(v) {
					continue
				}
				real := rv.Reveal(fmt.Sprintf("job %s %s %s", id, cid, name), v, reveal.Text)
				if err := rv.Err(); err != nil {
					return n, err
				}
				if real == v || !reName.MatchString(real) {
					return n, fmt.Errorf("job %s: %s of %s — the real name %q is not plain (letters, digits, _): "+
						"the collector takes only such names", id, name, cid, real)
				}
				vals[i] = real
				n++
			}
		}
	}
	return n, nil
}

// rePseud — в значении есть псевдоним (префикс и 10 знаков тела).
var rePseud = regexp.MustCompile(`(^|[.])[A-Z]_[0-9A-HJKMNP-TV-Z]{10}([.]|$)`)

// sqlIDs — сколько разных SQL в задании (sql_id или queryid).
func sqlIDs(job map[string]any) int {
	seen := map[string]bool{}
	checks, _ := job["checks"].([]any)
	for _, c := range checks {
		cm, _ := c.(map[string]any)
		params, _ := cm["params"].(map[string]any)
		for _, name := range []string{"sql_ids", "queryids"} { // Oracle — sql_id, PostgreSQL — queryid
			ids, _ := params[name].([]any)
			for _, x := range ids {
				if s, ok := x.(string); ok {
					seen[s] = true
				}
			}
		}
	}
	return len(seen)
}

// verGE — версия a не старше b (x.y.z); не версия — нет.
func verGE(a, b string) bool {
	if !reVer.MatchString(a) {
		return false
	}
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < 3; i++ {
		var x, y int
		fmt.Sscan(pa[i], &x)
		fmt.Sscan(pb[i], &y)
		if x != y {
			return x > y
		}
	}
	return true
}

func writeFile0600(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// JobsSorted — итоги по номеру задания (для печати).
func JobsSorted(res []JobOutcome) []JobOutcome {
	out := append([]JobOutcome(nil), res...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
