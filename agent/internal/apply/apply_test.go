package apply

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pipilink/dbtun/agent/internal/keys"
	"github.com/pipilink/dbtun/agent/internal/namemap"
	"github.com/pipilink/dbtun/agent/internal/pseud"
	"github.com/pipilink/dbtun/agent/internal/pull"
	"github.com/pipilink/dbtun/agent/internal/reveal"
	"github.com/pipilink/dbtun/agent/internal/upload"
)

const token = "dbtun_up_ab12cd34_abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQ"

// --- настройки и окна -------------------------------------------------------------------------------------------
func TestParse(t *testing.T) {
	c, err := Parse([]byte(`format dbtun-apply/1
# окна — местное время
window sat,sun 02:00-05:00
window mon-fri 23:30-01:00
templates index_create_guarded stats_gather
db 1234567890:app / as sysdba
db 99 sys@//localhost:1521/ORCL as sysdba
oracle_home /opt/oracle/product/19c/dbhome_1
oracle_sid ORCLCDB
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Windows) != 2 || strings.Join(c.Templates, " ") != "index_create_guarded stats_gather" ||
		c.Find("1234567890", "APP") == nil || c.Find("1234567890", "OTHER") != nil || c.Find("99", "CDB$ROOT") == nil ||
		c.OracleSID != "ORCLCDB" {
		t.Fatalf("%+v", c)
	}
	all, err := Parse([]byte("format dbtun-apply/1\nwindow * 01:00-02:00\ndb 1 / as sysdba\n"))
	if err != nil || len(all.Templates) != len(Eligible) {
		t.Fatalf("default templates: %v %v", err, all)
	}
	for _, bad := range []string{
		"window sat 02:00-05:00\ndb 1 / as sysdba\n",                                                    // нет format
		"format dbtun-apply/1\ndb 1 / as sysdba\n",                                                      // нет окна
		"format dbtun-apply/1\nwindow sat 02:00-05:00\n",                                                // нет db
		"format dbtun-apply/1\nwindow sat 02:00-05:00\ndb 1 / as sysdba\ntemplates archivelog_enable\n", // перезапуск
		"format dbtun-apply/1\nwindow sat 02:00-05:00\ndb 1 sys/secret@ORCL as sysdba\n",                // пароль
		"format dbtun-apply/1\nwindow xyz 02:00-05:00\ndb 1 / as sysdba\n",
		"format dbtun-apply/1\nwindow sat 02:00-02:00\ndb 1 / as sysdba\n",
		"format dbtun-apply/1\nwindow sat 02:00-05:00\ndb 1 / as sysdba\nauto_rollback yes\n",
	} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("accepted:\n%s", bad)
		}
	}
}

func TestWindows(t *testing.T) {
	c, _ := Parse([]byte("format dbtun-apply/1\nwindow sat 02:00-05:00\nwindow fri 23:00-01:00\ndb 1 / as sysdba\n"))
	loc := time.FixedZone("T", 7*3600)
	// окна — в поясе apply.conf, без строки timezone — в поясе машины: на Mac +07 сходилось, в CI (UTC) — нет
	c.Loc = loc
	sat := time.Date(2026, 11, 21, 3, 0, 0, 0, loc) // суббота
	if s, e, ok := c.Active(sat); !ok || s.Hour() != 2 || e.Hour() != 5 {
		t.Fatalf("sat 03:00: %v %v %v", s, e, ok)
	}
	if _, _, ok := c.Active(sat.Add(3 * time.Hour)); ok {
		t.Fatal("sat 06:00 is outside")
	}
	// окно пятницы через полночь: суббота 00:30 — внутри, начало — в пятницу
	if s, _, ok := c.Active(time.Date(2026, 11, 21, 0, 30, 0, 0, loc)); !ok || s.Weekday() != time.Friday {
		t.Fatalf("after midnight: %v %v", s, ok)
	}
	if n := c.Next(sat.Add(3 * time.Hour)); n.Weekday() != time.Friday || n.Hour() != 23 {
		t.Fatalf("next: %v", n)
	}
}

// --- прогон против сервиса ----------------------------------------------------------------------------------------
type fx struct {
	k      *keys.Key
	m      *namemap.Map
	priv   ed25519.PrivateKey
	signer reveal.Signer
	schema string
	dbid   string
	pdb    string
}

func fixture(t *testing.T) *fx {
	raw := make([]byte, 32)
	seed := make([]byte, 32)
	for i := range raw {
		raw[i], seed[i] = byte(i), byte(0x20+i)
	}
	k, err := keys.FromRaw(raw, "ru")
	if err != nil {
		t.Fatal(err)
	}
	p := pseud.New(k.Pseud(), namemap.New(), "2026-11-21")
	f := &fx{k: k, schema: p.Name(pseud.NSName, "S", "SHOP_APP"), dbid: p.Name(pseud.NSDBID, "D", "1234567890"),
		pdb: p.Name(pseud.NSName, "D", "APP")}
	f.m = p.Map
	f.priv = ed25519.NewKeyFromSeed(seed)
	pub := f.priv.Public().(ed25519.PublicKey)
	f.signer = reveal.Signer{ID: reveal.SignerID(pub), Region: "ru", Pub: pub}
	return f
}

// card — подписанный файл одобренной карточки; signedBy — чьим ключом подписано одобрение (nil — без подписи).
func (f *fx) card(id, template, sid string, signedBy *keys.Key, auto bool) (pull.Item, []byte) {
	c := &reveal.Card{Format: reveal.Format, Card: id, Template: template, Title: "index on " + f.schema}
	c.Client.KeyID, c.Client.Region = f.k.ID(), f.k.Region
	c.Target.DBID = f.dbid
	c.Scripts = reveal.Scripts{Check: "select 1 from dual;\n", Apply: "create index \"" + f.schema + "\".X on T(A);\n",
		Rollback: "drop index \"" + f.schema + "\".X;\n"}
	c.SHA256 = reveal.ScriptHash(c.Scripts.Apply, c.Scripts.Rollback)
	c.Approved = &reveal.Approval{SHA256: c.SHA256, ApprovedAt: "2026-11-21T00:00:00+00:00", By: "dba@acme.test"}
	if signedBy != nil {
		c.Approved.ClientSig, _ = reveal.SignApproval(signedBy, reveal.ApprovalStatement{KeyID: f.k.ID(), Snapshot: sid,
			Card: id, Template: template, SHA256: c.SHA256, DBID: f.dbid, Auto: auto, By: "dba@acme.test"})
	}
	payload, _ := json.Marshal(c)
	file := reveal.File{Format: reveal.Format, Region: "ru", Signer: f.signer.ID, Payload: string(payload),
		Sig: base64.StdEncoding.EncodeToString(ed25519.Sign(f.priv, []byte(reveal.Format+"\n"+string(payload))))}
	data, _ := json.Marshal(file)
	it := pull.Item{Snapshot: sid, Card: id, Template: template, SHA256: c.SHA256, Auto: signedBy != nil && auto,
		ApprovedAt: c.Approved.ApprovedAt}
	it.Target.DBID, it.Target.Container = f.dbid, f.pdb
	return it, data
}

type service struct {
	mu      sync.Mutex
	org     bool
	items   []pull.Item
	files   map[string][]byte
	results []map[string]string
	down    bool
}

func (s *service) handler(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.down && r.Method == "PUT" {
		w.WriteHeader(503)
		return
	}
	switch {
	case r.URL.Path == "/api/pull/cards":
		json.NewEncoder(w).Encode(map[string]any{"cards": s.items, "auto_apply": s.org})
	case strings.HasSuffix(r.URL.Path, "/file"):
		w.Write(s.files[strings.Split(r.URL.Path, "/")[5]])
	case r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/auto"):
		var body map[string]string
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &body)
		body["card"] = strings.Split(r.URL.Path, "/")[5]
		s.results = append(s.results, body)
		w.Write([]byte(`{}`))
	default:
		w.WriteHeader(404)
	}
}

// runner — вместо sqlplus: запоминает шаги, код выхода и журнал по шагу.
type runner struct {
	steps []string
	exit  map[string]int
	log   map[string]string
	dbs   []DB
}

func (r *runner) Run(_ context.Context, db DB, script, log string) (int, error) {
	step := strings.TrimSuffix(filepath.Base(script), ".sql")
	r.steps = append(r.steps, step)
	r.dbs = append(r.dbs, db)
	os.WriteFile(log, []byte(r.log[step]), 0o600)
	return r.exit[step], nil
}

func setup(t *testing.T, f *fx, s *service, conf string, at time.Time) (Options, *runner) {
	srv := httptest.NewServer(http.HandlerFunc(s.handler))
	t.Cleanup(srv.Close)
	c, err := Parse([]byte(conf))
	if err != nil {
		t.Fatal(err)
	}
	c.Path = "apply.conf"
	out := t.TempDir()
	r := &runner{exit: map[string]int{}, log: map[string]string{}}
	return Options{Pull: pull.Options{Upload: &upload.Config{Service: srv.URL, Token: token},
		HTTP: upload.Options{AllowHTTP: true, Attempts: 1, Backoff: []time.Duration{time.Millisecond}},
		Key:  f.k, Map: f.m, Signers: []reveal.Signer{f.signer}, Out: out, Journal: filepath.Join(out, "reveal.log")},
		Conf: c, Runner: r, Now: func() time.Time { return at }}, r
}

const conf = "format dbtun-apply/1\nwindow sat 02:00-05:00\ndb 1234567890:APP / as sysdba\n"

var inWindow = time.Date(2026, 11, 21, 2, 15, 0, 0, time.Local) // суббота

func TestRunApplies(t *testing.T) {
	f := fixture(t)
	it, file := f.card("c0ffee0001", "index_create_guarded", "s1", f.k, true)
	s := &service{org: true, items: []pull.Item{it}, files: map[string][]byte{"c0ffee0001": file}}
	o, r := setup(t, f, s, conf, inWindow)
	rep, err := Run(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	a := rep.Attempt
	if a == nil || a.Status != Applied || strings.Join(r.steps, ",") != "check,apply" || len(s.results) != 1 ||
		s.results[0]["status"] != "applied" || !a.Reported {
		t.Fatalf("%+v %v %v", a, r.steps, s.results)
	}
	if r.dbs[0].Container != "APP" || r.dbs[0].Connect != "/ as sysdba" {
		t.Fatalf("db: %+v", r.dbs[0])
	}
	apply, _ := os.ReadFile(filepath.Join(o.Pull.Out, "c0ffee0001", "apply.sql"))
	if !strings.Contains(string(apply), `"SHOP_APP".X`) {
		t.Fatalf("scripts are not revealed: %s", apply)
	}
	// одна карточка за окно: второй запуск в том же окне ничего не запускает
	it2, file2 := f.card("c0ffee0002", "stats_gather", "s1", f.k, true)
	s.items, s.files["c0ffee0002"] = append(s.items, it2), file2
	r.steps = nil
	rep, _ = Run(context.Background(), o)
	if rep.Used == nil || rep.Attempt != nil || len(r.steps) != 0 {
		t.Fatalf("window used twice: %+v %v", rep, r.steps)
	}
}

func TestRunGuardStopsAndNoRetry(t *testing.T) {
	f := fixture(t)
	it, file := f.card("c0ffee0001", "index_create_guarded", "s1", f.k, true)
	s := &service{org: true, items: []pull.Item{it}, files: map[string][]byte{"c0ffee0001": file}}
	o, r := setup(t, f, s, conf, inWindow)
	r.exit["apply"] = 1
	r.log["apply"] = "ERROR at line 4:\nORA-20013: index \"SHOP_APP\".\"X\" already exists - stop\nORA-06512: at line 9\n"
	rep, err := Run(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	a := rep.Attempt
	if a.Status != Stopped || a.Code != "ORA-20013" || a.Step != "apply" || s.results[0]["code"] != "ORA-20013" {
		t.Fatalf("%+v %v", a, s.results)
	}
	if strings.Contains(s.results[0]["code"]+s.results[0]["status"], "SHOP_APP") {
		t.Fatal("names leaked to the service")
	}
	// следующее окно: та же карточка с тем же хешем не повторяется
	o.Now = func() time.Time { return inWindow.AddDate(0, 0, 7) }
	r.steps = nil
	rep, _ = Run(context.Background(), o)
	if rep.Attempt != nil || len(rep.Skipped) != 1 || !strings.Contains(rep.Skipped[0].Reason, "already stopped") {
		t.Fatalf("retried: %+v", rep)
	}
	// одобрили заново (те же скрипты — новое время одобрения) — в следующее окно снова пробует
	s.items[0].ApprovedAt = "2026-11-28T00:00:00+00:00"
	o.Now = func() time.Time { return inWindow.AddDate(0, 0, 14) }
	r.exit["apply"] = 0
	if rep, _ = Run(context.Background(), o); rep.Attempt == nil || rep.Attempt.Status != Applied {
		t.Fatalf("approved again: %+v", rep)
	}
}

func TestRunRefusesAndSkips(t *testing.T) {
	f := fixture(t)
	other, _ := keys.FromRaw(make([]byte, 32), "ru")
	forged, forgedFile := f.card("c0ffee0001", "index_create_guarded", "s1", other, true) // подпись не клиента
	forged.ApprovedAt = "2026-11-20T00:00:00+00:00"
	plain, plainFile := f.card("c0ffee0002", "index_create_guarded", "s1", nil, false) // без подписи
	stats, statsFile := f.card("c0ffee0003", "stats_gather", "s1", f.k, true)          // шаблон не разрешён
	s := &service{org: true, items: []pull.Item{forged, plain, stats},
		files: map[string][]byte{"c0ffee0001": forgedFile, "c0ffee0002": plainFile, "c0ffee0003": statsFile}}
	o, r := setup(t, f, s, conf+"templates index_create_guarded\n", inWindow)
	rep, err := Run(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Attempt == nil || rep.Attempt.Status != Refused || len(r.steps) != 0 || s.results[0]["status"] != "refused" {
		t.Fatalf("forged approval: %+v %v %v", rep.Attempt, r.steps, s.results)
	}
	reasons := map[string]string{}
	for _, sk := range rep.Skipped {
		reasons[sk.Item.Card] = sk.Reason
	}
	if !strings.Contains(reasons["c0ffee0002"], "not signed") || !strings.Contains(reasons["c0ffee0003"], "not allowed") {
		t.Fatalf("skips: %v", reasons)
	}
}

func TestRunGates(t *testing.T) {
	f := fixture(t)
	it, file := f.card("c0ffee0001", "index_create_guarded", "s1", f.k, true)
	s := &service{org: false, items: []pull.Item{it}, files: map[string][]byte{"c0ffee0001": file}}
	o, r := setup(t, f, s, conf, inWindow)
	if rep, _ := Run(context.Background(), o); !rep.OrgOff || len(r.steps) != 0 {
		t.Fatalf("org off: %+v", rep)
	}
	s.org = true
	o.Now = func() time.Time { return inWindow.Add(5 * time.Hour) } // 07:15 — окно закрыто
	if rep, _ := Run(context.Background(), o); rep.Next.IsZero() || rep.Attempt != nil {
		t.Fatalf("outside window: %+v", rep)
	}
	o.Now = func() time.Time { return inWindow.Add(2*time.Hour + 40*time.Minute) } // 04:55 — меньше 30 минут
	if rep, _ := Run(context.Background(), o); !rep.TooLate || rep.Attempt != nil {
		t.Fatalf("too late: %+v", rep)
	}
	o.Now = func() time.Time { return inWindow }
	o.DryRun, o.Pull.DryRun = true, true
	if rep, _ := Run(context.Background(), o); len(rep.Candidates) != 1 || rep.Attempt != nil || len(r.steps) != 0 {
		t.Fatalf("dry run: %+v", rep)
	}
	o.DryRun, o.Pull.DryRun = false, false
	o.Conf.DBs = []DB{{DBID: "1234567890", Container: "OTHER", Connect: "/ as sysdba"}}
	if rep, _ := Run(context.Background(), o); rep.Attempt != nil || !strings.Contains(rep.Skipped[0].Reason, "no db line") {
		t.Fatalf("no db line: %+v", rep)
	}
}

func TestResendUnreported(t *testing.T) {
	f := fixture(t)
	it, file := f.card("c0ffee0001", "index_create_guarded", "s1", f.k, true)
	s := &service{org: true, items: []pull.Item{it}, files: map[string][]byte{"c0ffee0001": file}, down: true}
	o, _ := setup(t, f, s, conf, inWindow)
	rep, err := Run(context.Background(), o)
	if err != nil || rep.Attempt.Status != Applied || rep.Attempt.Reported {
		t.Fatalf("%v %+v", err, rep.Attempt)
	}
	s.down = false
	s.items[0].Applied = &pull.Applied{AppliedAt: "2026-11-21T02:15:00Z"}
	rep, _ = Run(context.Background(), o)
	if rep.Resent != 1 || len(s.results) != 1 || s.results[0]["status"] != "applied" {
		t.Fatalf("resend: %+v %v", rep, s.results)
	}
}

// --- sqlplus: строка подключения, контейнер, код выхода (поддельный sqlplus) ------------------------------------
func TestSQLPlus(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, "bin"), 0o755)
	fake := "#!/bin/sh\ncat > \"$FAKE_IN\"\necho \"ORA-20021: guard - stop\"\nexit 3\n"
	os.WriteFile(filepath.Join(home, "bin", "sqlplus"), []byte(fake), 0o755)
	in := filepath.Join(t.TempDir(), "stdin")
	t.Setenv("FAKE_IN", in)
	dir := t.TempDir()
	script := filepath.Join(dir, "apply.sql")
	os.WriteFile(script, []byte("select 1 from dual;\n"), 0o600)
	log := filepath.Join(dir, "apply.log")
	s := SQLPlus{Home: home, SID: "ORCLCDB", Password: "p@ss"}
	exit, err := s.Run(context.Background(), DB{Container: "APP", Connect: "/ as sysdba"}, script, log)
	if err != nil || exit != 3 || FirstCode(log) != "ORA-20021" || !Guard(FirstCode(log)) {
		t.Fatalf("%v %d %q", err, exit, FirstCode(log))
	}
	got, _ := os.ReadFile(in)
	if !strings.Contains(string(got), "whenever sqlerror exit failure\n") ||
		!strings.Contains(string(got), "connect / as sysdba\nalter session set container = \"APP\";\n") ||
		!strings.Contains(string(got), "@\""+script+"\"\nexit\n") {
		t.Fatalf("stdin:\n%s", got)
	}
	exit, err = s.Run(context.Background(), DB{Container: "APP", Connect: "sys@APP as sysdba"}, script, log)
	got, _ = os.ReadFile(in)
	if err != nil || !strings.Contains(string(got), "connect sys/\"p@ss\"@APP as sysdba\n") ||
		strings.Contains(string(got), "alter session") {
		t.Fatalf("password connect: %v %d\n%s", err, exit, got)
	}
	if _, err := (SQLPlus{Home: home}).Run(context.Background(), DB{Connect: "sys@APP"}, script, log); err == nil {
		t.Fatal("no DBTUN_PASSWORD accepted")
	}
	if Guard("ORA-01017") || Guard("SP2-0310") || !Guard("ORA-20999") {
		t.Fatal("guard codes")
	}
}

// --- PostgreSQL: строка pg, psql, предохранитель STOP 200NN ---------------------------------------------------------
func TestParsePostgres(t *testing.T) {
	c, err := Parse([]byte("format dbtun-apply/1\nwindow * 01:00-04:00\n" +
		"templates pg_index_create pg_vacuum_table\n" +
		"pg 7311234567890123456 host=/var/run/postgresql port=5432 user=postgres\npg 42\npg_bin /usr/lib/postgresql/16/bin\n"))
	if err != nil {
		t.Fatal(err)
	}
	d := c.FindPG("7311234567890123456")
	if d == nil || d.DBMS != Postgres || d.Connect != "host=/var/run/postgresql port=5432 user=postgres" ||
		c.FindPG("42") == nil || c.FindPG("42").Connect != "" || c.Find("42", "") != nil ||
		c.PGBin != "/usr/lib/postgresql/16/bin" || strings.Join(c.Templates, " ") != "pg_index_create pg_vacuum_table" {
		t.Fatalf("%+v", c)
	}
	for _, bad := range []string{
		"pg 7311 host=db password=secret\n",            // пароль
		"pg 7311 host=db dbname=app\n",                 // база — из карточки
		"pg 7311 postgresql://db/app\n",                // URI
		"pg 7311 host = db\n",                          // не key=value
		"pg app host=db\n",                             // не системный идентификатор
		"pg_bin bin\n",                                 // не абсолютный путь
		"pg 7311\ntemplates pg_index_drop_duplicate\n", // нет в Eligible
	} {
		if _, err := Parse([]byte("format dbtun-apply/1\nwindow sat 02:00-05:00\n" + bad)); err == nil {
			t.Errorf("accepted:\n%s", bad)
		}
	}
}

// pgCard — подписанная карточка PostgreSQL: системный идентификатор и база — псевдонимы диалекта PostgreSQL.
func (f *fx) pgCard(t *testing.T, id, template, sid string) (pull.Item, []byte) {
	pg := pseud.NewDialect(f.k.Pseud(), f.m, "2026-11-24", pseud.Postgres)
	sysid := pg.Name(pseud.NSDBID, pseud.KindDB, "7311234567890123456")
	db := pg.Name(pseud.NSName, pseud.KindDB, pseud.PGNorm("shopdb"))
	tbl := pg.Name(pseud.NSName, pseud.KindTable, pseud.PGNorm("orders"))
	c := &reveal.Card{Format: reveal.Format, Card: id, Template: template, Title: "vacuum " + tbl}
	c.Client.KeyID, c.Client.Region = f.k.ID(), f.k.Region
	c.Target.DBMS, c.Target.DBID, c.Target.Database = "postgres", sysid, db
	c.Scripts = reveal.Scripts{Apply: "VACUUM (ANALYZE) \"" + tbl + "\";\n", Rollback: "\\echo nothing to roll back\n"}
	c.SHA256 = reveal.ScriptHash(c.Scripts.Apply, c.Scripts.Rollback)
	c.Approved = &reveal.Approval{SHA256: c.SHA256, ApprovedAt: "2026-11-24T00:00:00+00:00", By: "dba@acme.test"}
	c.Approved.ClientSig, _ = reveal.SignApproval(f.k, reveal.ApprovalStatement{KeyID: f.k.ID(), Snapshot: sid,
		Card: id, Template: template, SHA256: c.SHA256, DBID: sysid, Auto: true, By: "dba@acme.test"})
	payload, _ := json.Marshal(c)
	file := reveal.File{Format: reveal.Format, Region: "ru", Signer: f.signer.ID, Payload: string(payload),
		Sig: base64.StdEncoding.EncodeToString(ed25519.Sign(f.priv, []byte(reveal.Format+"\n"+string(payload))))}
	data, _ := json.Marshal(file)
	it := pull.Item{Snapshot: sid, Card: id, Template: template, SHA256: c.SHA256, Auto: true, ApprovedAt: c.Approved.ApprovedAt}
	it.Target.DBMS, it.Target.DBID = "postgres", sysid
	return it, data
}

func TestRunPostgres(t *testing.T) {
	f := fixture(t)
	it, file := f.pgCard(t, "c0ffee00a1", "pg_vacuum_table", "s9")
	s := &service{org: true, items: []pull.Item{it}, files: map[string][]byte{"c0ffee00a1": file}}
	// нет строки pg — пропуск с системным идентификатором
	o, r := setup(t, f, s, conf, inWindow)
	rep, err := Run(context.Background(), o)
	if err != nil || len(rep.Candidates) != 0 || len(rep.Skipped) != 1 ||
		!strings.Contains(rep.Skipped[0].Reason, "no pg line for system identifier 7311234567890123456") {
		t.Fatalf("%v %+v", err, rep.Skipped)
	}
	o, r = setup(t, f, s, conf+"pg 7311234567890123456 host=/tmp user=postgres\n", inWindow)
	rep, err = Run(context.Background(), o)
	if err != nil || rep.Attempt == nil || rep.Attempt.Status != Applied || strings.Join(r.steps, ",") != "apply" {
		t.Fatalf("%v %+v %v", err, rep.Attempt, r.steps)
	}
	if d := r.dbs[0]; d.DBMS != Postgres || d.Database != "shopdb" || d.Connect != "host=/tmp user=postgres" {
		t.Fatalf("db: %+v", d)
	}
	if got, _ := os.ReadFile(filepath.Join(o.Pull.Out, "c0ffee00a1", "apply.sql")); string(got) != "VACUUM (ANALYZE) \"orders\";\n" {
		t.Fatalf("apply.sql: %q", got)
	}
	if !strings.Contains(o.Describe(it), "system identifier 7311234567890123456") {
		t.Fatal(o.Describe(it))
	}
	// предохранитель psql — стоп, код STOP-200NN уходит в сервис
	it2, file2 := f.pgCard(t, "c0ffee00a2", "pg_vacuum_table", "s9")
	s2 := &service{org: true, items: []pull.Item{it2}, files: map[string][]byte{"c0ffee00a2": file2}}
	o, r = setup(t, f, s2, conf+"pg 7311234567890123456\n", inWindow)
	r.exit["apply"] = 3
	r.log["apply"] = "psql:apply.sql:31: ERROR:  P0001: STOP 20005: 1 transaction(s) older than 60 s\nCONTEXT:  PL/pgSQL\n"
	rep, _ = Run(context.Background(), o)
	if a := rep.Attempt; a == nil || a.Status != Stopped || a.Code != "STOP-20005" || s2.results[0]["code"] != "STOP-20005" {
		t.Fatalf("%+v %v", rep.Attempt, s2.results)
	}
}

func TestPsql(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	bin := t.TempDir()
	fake := "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\"; done > \"$FAKE_ARGS\"\n" +
		"echo 'psql:/x/apply.sql:12: ERROR:  P0001: STOP 20041: index is unique'\nexit 3\n"
	os.WriteFile(filepath.Join(bin, "psql"), []byte(fake), 0o755)
	args := filepath.Join(t.TempDir(), "args")
	t.Setenv("FAKE_ARGS", args)
	dir := t.TempDir()
	script := filepath.Join(dir, "apply.sql")
	os.WriteFile(script, []byte("select 1;\n"), 0o600)
	log := filepath.Join(dir, "apply.log")
	r := Runners{Oracle: SQLPlus{}, Postgres: Psql{Bin: bin}}
	exit, err := r.Run(context.Background(), DB{DBMS: Postgres, Connect: "host=/tmp user=postgres", Database: "it's db"},
		script, log)
	if err != nil || exit != 3 || FirstCodePG(log) != "STOP-20041" || !Guard(FirstCodePG(log)) {
		t.Fatalf("%v %d %q", err, exit, FirstCodePG(log))
	}
	got, _ := os.ReadFile(args)
	want := "-X\n-q\n-v\nON_ERROR_STOP=1\n-d\nhost=/tmp user=postgres dbname='it\\'s db' application_name=dbtun-apply\n-f\n" +
		script + "\n"
	if string(got) != want {
		t.Fatalf("args:\n%s\nwant:\n%s", got, want)
	}
	if _, err := (Psql{Bin: bin}).Run(context.Background(), DB{DBMS: Postgres}, script, log); err == nil {
		t.Fatal("no database accepted")
	}
	os.WriteFile(log, []byte("psql:/x/apply.sql:3: ERROR:  42P01: relation \"t\" does not exist\n"), 0o600)
	if FirstCodePG(log) != "PG-42P01" || Guard("PG-42P01") || Guard("STOP-19999") || !Guard("STOP-20999") {
		t.Fatal("pg codes")
	}
	os.WriteFile(log, []byte("psql: error: connection to server on socket failed: FATAL:  role \"x\" does not exist\n"), 0o600)
	if FirstCodePG(log) != "" {
		t.Fatalf("connection error: %q", FirstCodePG(log))
	}
}

// Очередь (с 0.1.51): одна карточка на окно — текущее, если оно свободно, затем начала следующих окон; окон нет — пусто.
func TestSchedule(t *testing.T) {
	c, _ := Parse([]byte("format dbtun-apply/1\nwindow * 02:00-05:00\ndb 1 / as sysdba\n"))
	sat := time.Date(2026, 11, 21, 3, 0, 0, 0, time.Local)
	got := c.Schedule(sat, 3, true)
	if len(got) != 3 || !got[0].Equal(sat) || got[1].Day() != 22 || got[1].Hour() != 2 || got[2].Day() != 23 {
		t.Fatalf("current free: %v", got)
	}
	if got := c.Schedule(sat, 2, false); len(got) != 2 || got[0].Day() != 22 || got[1].Day() != 23 {
		t.Fatalf("current used: %v", got)
	}
	two, _ := Parse([]byte("format dbtun-apply/1\nwindow * 01:00-02:30\nwindow * 03:00-04:30\ndb 1 / as sysdba\n"))
	if got := two.Schedule(sat.Add(-3*time.Hour), 3, false); len(got) != 3 || got[0].Hour() != 1 || got[1].Hour() != 3 ||
		got[2].Day() != 22 { // суббота 00:00: 01:00 и 03:00 сегодня, затем воскресенье
		t.Fatalf("two windows a night: %v", got)
	}
	if got := (&Conf{}).Schedule(sat, 2, false); len(got) != 0 { // файл без окон Parse не примет — пустой Conf
		t.Fatalf("no windows: %v", got)
	}
}

// Вне окна очередь и пропуски тоже считаются: какая карточка пойдёт и когда, какая и почему нет — видно заранее.
func TestRunQueueOutsideWindow(t *testing.T) {
	f := fixture(t)
	a, fa := f.card("c0ffee0001", "index_create_guarded", "s1", f.k, true)
	b, fb := f.card("c0ffee0002", "stats_gather", "s1", f.k, true)
	n, fn := f.card("c0ffee0003", "stats_unlock", "s1", f.k, false) // одобрена без галочки
	b.ApprovedAt = "2026-11-21T00:05:00+00:00"
	s := &service{org: true, items: []pull.Item{b, n, a}, files: map[string][]byte{"c0ffee0001": fa, "c0ffee0002": fb,
		"c0ffee0003": fn}}
	o, r := setup(t, f, s, conf, inWindow.Add(5*time.Hour)) // суббота 07:15 — окно закрыто
	o.DryRun, o.Pull.DryRun = true, true
	rep, err := Run(context.Background(), o)
	if err != nil || rep.Attempt != nil || len(r.steps) != 0 || rep.Next.IsZero() || rep.QueueNow {
		t.Fatalf("%v %+v", err, rep)
	}
	if len(rep.Candidates) != 2 || rep.Candidates[0].Card != "c0ffee0001" || rep.Candidates[1].Card != "c0ffee0002" {
		t.Fatalf("order by approval: %+v", rep.Candidates)
	}
	if len(rep.Queue) != 2 || !rep.Queue[0].Equal(rep.Next) || rep.Queue[1].Sub(rep.Queue[0]) != 7*24*time.Hour {
		t.Fatalf("queue: %v (next %v)", rep.Queue, rep.Next)
	}
	if len(rep.Skipped) != 1 || rep.Skipped[0].Item.Card != "c0ffee0003" {
		t.Fatalf("skipped: %+v", rep.Skipped)
	}
	// в свободном окне первая — сейчас
	o.Now = func() time.Time { return inWindow }
	if rep, _ := Run(context.Background(), o); !rep.QueueNow || !rep.Queue[0].Equal(inWindow) {
		t.Fatalf("in window: %+v", rep)
	}
}
