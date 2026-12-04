package apply

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/pipilink/dbtun/agent/internal/pull"
	"github.com/pipilink/dbtun/agent/internal/reveal"
	"github.com/pipilink/dbtun/agent/internal/upload"
)

// StateFile — попытки автоприменения, в каталоге карточек (без имён).
const StateFile = "auto.json"

// Статусы попытки (как в сервисе, PUT /api/pull/cards/{снимок}/{карточка}/auto).
const (
	Applied = "applied" // check.sql и apply.sql прошли — карточка отмечена применённой
	Stopped = "stopped" // сработал предохранитель (ORA-200xx): база не изменена, стоп
	Failed  = "failed"  // другая ошибка: стоп, без отката — решает DBA по журналу
	// RolledBack — dbtun-prep run --rollback: rollback.sql прошёл, изменение карточки снято
	RolledBack = "rolled_back"
	Refused    = "refused" // файл или подпись одобрения не прошли проверку — скрипты не запускались
)

// Attempt — одна попытка: в окне, по карточке, чем кончилась. Reported — сервис знает.
type Attempt struct {
	Card     string `json:"card"`
	Snapshot string `json:"snapshot"`
	SHA256   string `json:"sha256"`
	Approved string `json:"approved_at"` // одобрение, по которому пробовали: одобрили заново — можно снова
	Template string `json:"template"`
	Window   string `json:"window"`
	Started  string `json:"started_at"`
	Finished string `json:"finished_at"`
	Status   string `json:"status"`
	Step     string `json:"step"`
	Code     string `json:"code"`
	Logs     string `json:"logs"`
	Reported bool   `json:"reported"`
}

// Skip — почему карточка не применяется.
type Skip struct {
	Item   pull.Item
	Reason string
}

// Options — откуда, куда и чем.
type Options struct {
	Pull   pull.Options // Out — каталог карточек; ключ, карта, ключи подписи, ключ загрузки
	Conf   *Conf
	Runner Runner
	Now    func() time.Time
	DryRun bool
}

// Report — что сделано за запуск.
type Report struct {
	Pulled      []pull.Outcome
	OrgOff      bool      // в организации автоприменение выключено
	WindowStart time.Time // открытое окно (нулевое — окно закрыто)
	WindowEnd   time.Time
	Next        time.Time // следующее окно, если сейчас закрыто
	TooLate     bool      // до конца окна меньше Margin
	Used        *Attempt  // в этом окне уже была попытка
	Candidates  []pull.Item
	Queue       []time.Time // ориентировочное начало каждой карточки Candidates (одна на окно); короче — окон нет
	QueueNow    bool        // первая карточка очереди — в текущем окне (оно свободно)
	Skipped     []Skip
	Attempt     *Attempt // попытка этого запуска
	Busy        bool     // другой apply ещё работает
	Resent      int      // досланные в сервис прежние итоги
}

func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

func loadState(dir string) ([]Attempt, error) {
	data, err := os.ReadFile(filepath.Join(dir, StateFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var st struct {
		Attempts []Attempt `json:"attempts"`
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("%s: %v", filepath.Join(dir, StateFile), err)
	}
	return st.Attempts, nil
}

func saveState(dir string, at []Attempt) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if len(at) > 200 {
		at = at[len(at)-200:]
	}
	data, _ := json.MarshalIndent(map[string]any{"attempts": at}, "", " ")
	tmp := filepath.Join(dir, StateFile+".tmp")
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, StateFile))
}

// lock — один apply за раз (cron может запустить следующий, пока идёт применение); замок старше 12 часов — брошен.
func lock(dir string) (func(), bool, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, false, err
	}
	p := filepath.Join(dir, ".apply.lock")
	for i := 0; i < 2; i++ {
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			fmt.Fprintf(f, "%d %s\n", os.Getpid(), time.Now().UTC().Format(time.RFC3339))
			f.Close()
			return func() { os.Remove(p) }, true, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, false, err
		}
		st, serr := os.Stat(p)
		if serr != nil || time.Since(st.ModTime()) < 12*time.Hour {
			return nil, false, nil
		}
		os.Remove(p)
	}
	return nil, false, nil
}

// revealName — настоящее имя по псевдониму (DBID, PDB, системный идентификатор) из карты сервера, формой своей СУБД.
func (o Options) revealName(dbms, what, s string) (string, error) {
	if s == "" {
		return "", nil
	}
	r := reveal.NewFor(o.Pull.Key, o.Pull.Map, dbms)
	v := r.Reveal(what, s, reveal.Text)
	if err := r.Err(); err != nil {
		return "", err
	}
	return v, nil
}

// Run: забрать карточки (как pull), затем — если организация разрешила, окно открыто и в нём ещё не применяли —
// применить одну подходящую карточку: самую раннюю по времени одобрения.
func Run(ctx context.Context, o Options) (*Report, error) {
	rep := &Report{}
	out := o.Pull.Out
	outs, doc, err := pull.RunDoc(ctx, o.Pull)
	rep.Pulled = outs
	if err != nil {
		return rep, err
	}
	state, err := loadState(out)
	if err != nil {
		return rep, err
	}
	if !o.DryRun { // итоги, которые не дошли до сервиса в прошлый раз
		for i := range state {
			if !state[i].Reported && report(ctx, o.Pull, &state[i]) == nil {
				rep.Resent++
			}
		}
		if rep.Resent > 0 {
			if err := saveState(out, state); err != nil {
				return rep, err
			}
		}
	}
	if !doc.AutoApply {
		rep.OrgOff = true
		return rep, nil
	}
	now := o.now()
	// очередь и пропуски — всегда, и вне окна (с 0.1.51): какие карточки пойдут, в каком порядке и когда примерно,
	// а какие и почему не пойдут — видно до окна, а не в окне ночью
	rep.Candidates, rep.Skipped = o.candidates(doc.Cards, state)
	start, end, open := o.Conf.Active(now)
	if open {
		win := start.Format(time.RFC3339)
		for i := range state {
			if state[i].Window == win {
				rep.Used = &state[i]
			}
		}
	}
	rep.QueueNow = open && rep.Used == nil && end.Sub(now) >= Margin && len(rep.Candidates) > 0
	rep.Queue = o.Conf.Schedule(now, len(rep.Candidates), rep.QueueNow)
	if !open {
		rep.Next = o.Conf.Next(now)
		return rep, nil
	}
	rep.WindowStart, rep.WindowEnd = start, end
	if rep.Used != nil || len(rep.Candidates) == 0 {
		return rep, nil
	}
	if end.Sub(now) < Margin {
		rep.TooLate = true
		return rep, nil
	}
	if o.DryRun {
		return rep, nil
	}
	unlock, ok, err := lock(out)
	if err != nil {
		return rep, err
	}
	if !ok {
		rep.Busy = true
		return rep, nil
	}
	defer unlock()
	it := rep.Candidates[0]
	a := o.attempt(ctx, it, start.Format(time.RFC3339))
	rep.Attempt = &a
	if report(ctx, o.Pull, &a) != nil {
		a.Reported = false // дошлём в следующий запуск
	}
	state = append(state, a)
	if err := saveState(out, state); err != nil {
		return rep, err
	}
	return rep, nil
}

// candidates — карточки своих баз, ещё не применённые, с одобрением, подписанным для автоприменения, разрешённым
// шаблоном, подключением в apply.conf и без прежней неудачи того же хеша; раньше одобренные — первыми.
func (o Options) candidates(items []pull.Item, state []Attempt) ([]pull.Item, []Skip) {
	var ok []pull.Item
	var skip []Skip
	seen := map[string]bool{}
	failed := map[string]bool{}
	for _, a := range state {
		if a.Status != Applied {
			failed[a.Card+" "+a.SHA256+" "+a.Approved] = true
		}
	}
	for _, it := range items { // новые снимки сверху: карточка из нескольких снимков — по самому новому
		if seen[it.Card] {
			continue
		}
		seen[it.Card] = true
		if !pull.Mine(o.Pull.Map, it.Target.DBID) || it.Applied != nil {
			continue
		}
		why := ""
		switch {
		case !it.Auto:
			why = "the approval is not signed for automatic apply (approve in the browser with the client key, " +
				"\"apply automatically\" checked)"
		case !o.Conf.Allowed(it.Template):
			why = "template " + it.Template + " is not allowed in " + o.Conf.Path
		case failed[it.Card+" "+it.SHA256+" "+it.ApprovedAt]:
			why = "an automatic apply of this approval already stopped: read the logs, then apply by hand or approve again"
		}
		if why == "" {
			db, err := o.findDB(it)
			switch {
			case err != nil:
				why = "cannot reveal the database name: " + err.Error()
			case db == nil && dbmsOf(it) == Postgres:
				sysid, _ := o.revealName(Postgres, "dbid", it.Target.DBID)
				why = fmt.Sprintf("no pg line for system identifier %s in %s", sysid, o.Conf.Path)
			case db == nil:
				dbid, _ := o.revealName(Oracle, "dbid", it.Target.DBID)
				pdb, _ := o.revealName(Oracle, "container", it.Target.Container)
				why = fmt.Sprintf("no db line for DBID %s%s in %s", dbid, map[bool]string{true: ":" + pdb}[pdb != "" &&
					pdb != "CDB$ROOT"], o.Conf.Path)
			}
		}
		if why != "" {
			skip = append(skip, Skip{Item: it, Reason: why})
			continue
		}
		ok = append(ok, it)
	}
	sort.SliceStable(ok, func(i, j int) bool { return ok[i].ApprovedAt < ok[j].ApprovedAt })
	return ok, skip
}

// dbmsOf — СУБД карточки из списка сервиса (пусто у сервиса до 0.1.35 — Oracle).
func dbmsOf(it pull.Item) string {
	if it.Target.DBMS == Postgres {
		return Postgres
	}
	return Oracle
}

// findDB — строка apply.conf для базы карточки: Oracle — DBID и PDB, PostgreSQL — системный идентификатор кластера.
func (o Options) findDB(it pull.Item) (*DB, error) {
	dbms := dbmsOf(it)
	dbid, err := o.revealName(dbms, "dbid", it.Target.DBID)
	if err != nil {
		return nil, err
	}
	if dbms == Postgres {
		return o.Conf.FindPG(dbid), nil
	}
	pdb, err := o.revealName(dbms, "container", it.Target.Container)
	if err != nil {
		return nil, err
	}
	return o.Conf.Find(dbid, pdb), nil
}

// attempt — свежий файл карточки, все проверки (подпись региона, одобрение, подпись одобрения ключом клиента),
// раскрытие, затем check.sql и apply.sql. Ошибка или предохранитель — стоп.
func (o Options) attempt(ctx context.Context, it pull.Item, win string) Attempt {
	a := Attempt{Card: it.Card, Snapshot: it.Snapshot, SHA256: it.SHA256, Approved: it.ApprovedAt, Template: it.Template,
		Window:  win,
		Started: o.now().UTC().Format(time.RFC3339), Reported: true}
	done := func(status, step, code string) Attempt {
		a.Status, a.Step, a.Code = status, step, code
		a.Finished = o.now().UTC().Format(time.RFC3339)
		return a
	}
	res, err := o.Pull.Fetch(ctx, it)
	if err == nil {
		var st *reveal.ApprovalStatement
		st, err = reveal.VerifyApproval(res.Card, it.Snapshot, o.Pull.Key)
		if err == nil && !st.Auto {
			err = &reveal.Refusal{Reasons: []string{"the signed approval does not allow automatic apply"}}
		}
	}
	if err != nil {
		a.Logs = err.Error()
		return done(Refused, "verify", "")
	}
	dir, err := res.Write(o.Pull.Out)
	if err == nil {
		err = pull.Record(o.Pull.Out, it, dir)
	}
	if err == nil && o.Pull.Journal != "" {
		err = res.Journal(o.Pull.Journal, dir)
	}
	if err != nil {
		a.Logs = err.Error()
		return done(Failed, "verify", "")
	}
	found, err := o.findDB(it)
	if err != nil || found == nil || (res.Card.Target.DBMS == Postgres) != (found.DBMS == Postgres) {
		a.Logs = "the card does not match a db or pg line of " + o.Conf.Path
		return done(Refused, "verify", "")
	}
	db := *found
	if db.DBMS == Postgres {
		db.Database = res.Database // база карточки (раскрытая), в ней выполняются скрипты
	}
	firstCode := FirstCode
	if db.DBMS == Postgres {
		firstCode = FirstCodePG
	}
	logs := filepath.Join(dir, "auto-"+o.now().Format("20060102T150405"))
	if err := os.MkdirAll(logs, 0o700); err != nil {
		a.Logs = err.Error()
		return done(Failed, "check", "")
	}
	a.Logs = logs
	for _, step := range []string{"check", "apply"} {
		script := filepath.Join(dir, step+".sql")
		if _, err := os.Stat(script); err != nil {
			if step == "check" {
				continue
			}
			return done(Failed, step, "")
		}
		log := filepath.Join(logs, step+".log")
		exit, err := o.Runner.Run(ctx, db, script, log)
		if err != nil {
			os.WriteFile(filepath.Join(logs, step+".error"), []byte(err.Error()+"\n"), 0o600)
			return done(Failed, step, "")
		}
		if exit != 0 {
			code := firstCode(log)
			if Guard(code) {
				return done(Stopped, step, code)
			}
			return done(Failed, step, code)
		}
	}
	return done(Applied, "apply", "")
}

// report — итог попытки в сервис (PUT …/auto); applied — сервис и отмечает карточку применённой.
func report(ctx context.Context, o pull.Options, a *Attempt) error {
	body := map[string]string{"status": a.Status, "step": a.Step, "code": a.Code, "started_at": a.Started,
		"finished_at": a.Finished}
	path := fmt.Sprintf("/api/pull/cards/%s/%s/auto", url.PathEscape(a.Snapshot), url.PathEscape(a.Card))
	_, err := upload.PutJSON(ctx, o.Upload, path, body, o.HTTP)
	// сервис ответил отказом (4xx: одобрение сняли, карточку удалили) — итог доставлен, повторять незачем
	a.Reported = err == nil || upload.IsRefusal(err)
	return err
}

// Describe — строка про базу карточки для вывода (настоящие DBID и PDB; у PostgreSQL — системный идентификатор).
func (o Options) Describe(it pull.Item) string {
	if dbmsOf(it) == Postgres {
		sysid, _ := o.revealName(Postgres, "dbid", it.Target.DBID)
		return "PostgreSQL, system identifier " + sysid
	}
	dbid, _ := o.revealName(Oracle, "dbid", it.Target.DBID)
	pdb, _ := o.revealName(Oracle, "container", it.Target.Container)
	if pdb != "" {
		return "DBID " + dbid + ", " + strings.ToUpper(pdb)
	}
	return "DBID " + dbid
}
