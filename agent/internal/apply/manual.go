package apply

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pipilink/dbtun/agent/internal/reveal"
)

// dbtun-prep run — скрипты раскрытой карточки запускает DBA сам, когда решит (не по окну apply.conf), тем же способом,
// что автоприменение: check.sql (если есть), затем apply.sql; ошибка или предохранитель — стоп, без отката. Итог — в
// журнал запусков runs.json рядом с ключом (без имён). Применённую карточку сервис отмечает по времени начала
// apply.sql: сразу (ключ загрузки с правом cards) или по следующему снимку этого сервера (prep.applied манифеста).
// dbtun-prep run --rollback — тем же способом rollback.sql (одобрен вместе с карточкой: хеш одобрения — применение и
// откат); итог rolled_back, сервис отмечает карточку откаченной так же — сразу или со снимком.

// RunsFile — журнал запусков dbtun-prep run, рядом с ключом клиента.
const RunsFile = "runs.json"

// PendingDays — сколько дней неотмеченный запуск уходит с каждым снимком этого сервера.
const PendingDays = 90

// ManualRun — один запуск карточки. Reported — сервис знает об отметке (ответ на PUT …/applied или принятый снимок).
type ManualRun struct {
	Card     string `json:"card"`
	Snapshot string `json:"snapshot,omitempty"`
	RunID    string `json:"run_id"`
	KeyID    string `json:"key_id"`
	SHA256   string `json:"sha256"`
	Template string `json:"template"`
	Started  string `json:"started_at"` // начало apply.sql (у отката — rollback.sql) — время для сервиса
	Finished string `json:"finished_at"`
	Status   string `json:"status"` // applied, rolled_back, stopped, failed
	Step     string `json:"step"`
	Code     string `json:"code"`
	Logs     string `json:"logs"`
	Reported bool   `json:"reported"`
	Via      string `json:"via,omitempty"` // run — отметил сам run; snapshot — ушла со снимком
}

// ManualOptions — что и чем запускать.
type ManualOptions struct {
	Dir    string // каталог карточки: check.sql, apply.sql, card.json
	Info   reveal.Info
	DB     DB
	Runner Runner
	Now    func() time.Time
	// Step — перед каждым скриптом (check, apply): вывод «что запускаем»; nil — молча.
	Step func(step, script string)
	// Rollback — только rollback.sql (dbtun-prep run --rollback): итог rolled_back
	Rollback bool
}

func (o ManualOptions) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

// RunManual — check.sql (если есть), затем apply.sql; журналы — <каталог>/run-<время>/<скрипт>.log.
func RunManual(ctx context.Context, o ManualOptions) ManualRun {
	r := ManualRun{Card: o.Info.Card, Snapshot: o.Info.Snapshot, RunID: o.Info.RunID, KeyID: o.Info.KeyID,
		SHA256: o.Info.SHA256, Template: o.Info.Template}
	done := func(status, step, code string) ManualRun {
		r.Status, r.Step, r.Code = status, step, code
		r.Finished = o.now().UTC().Format(time.RFC3339)
		return r
	}
	firstCode := FirstCode
	if o.DB.DBMS == Postgres {
		firstCode = FirstCodePG
	}
	steps, prefix, ok := []string{"check", "apply"}, "run-", Applied
	if o.Rollback {
		steps, prefix, ok = []string{"rollback"}, "rollback-", RolledBack
	}
	logs := filepath.Join(o.Dir, prefix+o.now().Format("20060102T150405"))
	if err := os.MkdirAll(logs, 0o700); err != nil {
		r.Logs = err.Error()
		return done(Failed, steps[0], "")
	}
	r.Logs = logs
	for _, step := range steps {
		script := filepath.Join(o.Dir, step+".sql")
		if _, err := os.Stat(script); err != nil {
			if step == "check" {
				continue
			}
			return done(Failed, step, "")
		}
		if step != "check" {
			r.Started = o.now().UTC().Format(time.RFC3339)
		}
		if o.Step != nil {
			o.Step(step, script)
		}
		log := filepath.Join(logs, step+".log")
		exit, err := o.Runner.Run(ctx, o.DB, script, log)
		if err != nil {
			os.WriteFile(filepath.Join(logs, step+".error"), []byte(err.Error()+"\n"), 0o600)
			r.Logs = err.Error()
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
	return done(ok, steps[len(steps)-1], "")
}

// LoadRuns — журнал запусков; нет файла — пусто.
func LoadRuns(path string) ([]ManualRun, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var st struct {
		Runs []ManualRun `json:"runs"`
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	return st.Runs, nil
}

// SaveRuns — журнал запусков (последние 200), файл 0600.
func SaveRuns(path string, runs []ManualRun) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if len(runs) > 200 {
		runs = runs[len(runs)-200:]
	}
	data, _ := json.MarshalIndent(map[string]any{"runs": runs}, "", " ")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Pending — применённые и откаченные запуски ключа keyID, о которых сервис ещё не знает, не старше PendingDays:
// уходят со снимком. Одна карточка — последний применённый запуск и откат после него (в порядке журнала: сервис
// отмечает сначала применение, потом откат).
func Pending(runs []ManualRun, keyID string, now time.Time) []ManualRun {
	last, back := map[string]int{}, map[string]int{}
	for i, r := range runs {
		if r.KeyID != keyID {
			continue
		}
		switch r.Status {
		case Applied:
			last[r.Card] = i
		case RolledBack:
			back[r.Card] = i
		}
	}
	var out []ManualRun
	for i, r := range runs {
		if r.KeyID != keyID || r.Reported {
			continue
		}
		a, okA := last[r.Card]
		b, okB := back[r.Card]
		if !(r.Status == Applied && okA && a == i) && !(r.Status == RolledBack && okB && b == i && (!okA || b > a)) {
			continue
		}
		t, err := time.Parse(time.RFC3339, r.Started)
		if err != nil || now.Sub(t) > PendingDays*24*time.Hour {
			continue
		}
		out = append(out, r)
	}
	return out
}

// Delivered — отметить запуски сервису известными (снимок с ними принят).
func Delivered(runs []ManualRun, sent []ManualRun, via string) {
	for _, s := range sent {
		for i := range runs {
			if runs[i].Card == s.Card && runs[i].Started == s.Started && runs[i].KeyID == s.KeyID {
				runs[i].Reported, runs[i].Via = true, via
			}
		}
	}
}

// ManualDB — подключение для run: строка apply.conf этой базы (если файл есть), поверх — --connect и контейнер;
// без того и другого — как в команде next: у reveal ('/ as sysdba' на этом сервере, psql по сокету). from — откуда.
func ManualDB(conf *Conf, dbms, dbid, pdb, connect string, ex *Exec) (DB, string, error) {
	db := DB{DBMS: dbms, DBID: dbid, Connect: "/ as sysdba"}
	if dbms == Postgres {
		db.Connect = ""
	}
	from := "default"
	if conf != nil {
		var found *DB
		if dbms == Postgres {
			found = conf.FindPG(dbid)
		} else {
			found = conf.Find(dbid, pdb)
		}
		if found != nil {
			db, from = *found, "conf"
		}
	}
	if connect != "" {
		if dbms == Postgres {
			if err := checkLibpq(strings.Fields(connect)); err != nil {
				return db, "", err
			}
		} else if err := checkConnect(connect); err != nil {
			return db, "", err
		}
		db.Connect, from = strings.TrimSpace(connect), "flags"
	}
	if ex != nil {
		e := *ex
		if e.User == "" {
			e.User = map[string]string{Oracle: "oracle", Postgres: "postgres"}[dbms]
		}
		if err := e.check(); err != nil {
			return db, "", err
		}
		db.Exec, from = &e, "flags"
	}
	return db, from, nil
}
