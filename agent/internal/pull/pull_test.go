package pull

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
	"strings"
	"testing"
	"time"

	"github.com/pipilink/dbtun/agent/internal/keys"
	"github.com/pipilink/dbtun/agent/internal/namemap"
	"github.com/pipilink/dbtun/agent/internal/pseud"
	"github.com/pipilink/dbtun/agent/internal/reveal"
	"github.com/pipilink/dbtun/agent/internal/sealed"
	"github.com/pipilink/dbtun/agent/internal/upload"
)

const token = "dbtun_up_ab12cd34_abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQ"

// Ключ клиента 00 01 … 1f и ключ подписи с зерном 20 21 … 3f — тестовые, как в reveal; имена условные.
type fx struct {
	k      *keys.Key
	m      *namemap.Map
	priv   ed25519.PrivateKey
	signer reveal.Signer
	schema string // псевдоним схемы
	dbid   string // псевдоним DBID этой базы
	other  string // псевдоним DBID чужой базы (нет в карте)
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
	p := pseud.New(k.Pseud(), namemap.New(), "2026-11-20")
	f := &fx{k: k, schema: p.Name(pseud.NSName, "S", "SHOP_APP"), dbid: p.Name(pseud.NSDBID, "D", "1234567890")}
	f.m = p.Map
	other := pseud.New(k.Pseud(), namemap.New(), "2026-11-20")
	f.other = other.Name(pseud.NSDBID, "D", "999")
	f.priv = ed25519.NewKeyFromSeed(seed)
	pub := f.priv.Public().(ed25519.PublicKey)
	f.signer = reveal.Signer{ID: reveal.SignerID(pub), Region: "ru", Pub: pub}
	return f
}

func (f *fx) card(id, dbid, lock string) (*reveal.Card, []byte) {
	c := &reveal.Card{Format: reveal.Format, Card: id, Template: "account_lock_guarded", Title: "блокировка " + f.schema}
	c.Client.KeyID, c.Client.Region = f.k.ID(), f.k.Region
	c.Target.DBID = dbid
	c.Scripts = reveal.Scripts{Check: "select 1 from dual;\n",
		Apply:    "-- DBID " + dbid + "\nalter user \"" + f.schema + "\" account " + lock + ";\n",
		Rollback: "alter user \"" + f.schema + "\" account unlock;\n"}
	c.SHA256 = reveal.ScriptHash(c.Scripts.Apply, c.Scripts.Rollback)
	c.Approved = &reveal.Approval{SHA256: c.SHA256, ApprovedAt: "2026-11-20T00:00:00+00:00", By: "dba@acme.test"}
	payload, _ := json.Marshal(c)
	file := reveal.File{Format: reveal.Format, Region: "ru", Signer: f.signer.ID, Payload: string(payload),
		Sig: base64.StdEncoding.EncodeToString(ed25519.Sign(f.priv, []byte(reveal.Format+"\n"+string(payload))))}
	data, _ := json.Marshal(file)
	return c, data
}

type service struct {
	items   []Item
	files   map[string][]byte // карточка → файл
	seal    []byte            // открытый ключ клиента: список и файлы — на него
	hits    map[string]int
	applied map[string]string
}

func (s *service) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.hits[r.Method+" "+r.URL.Path]++
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(401)
			return
		}
		out := func(b []byte) {
			if s.seal != nil {
				var err error
				if b, err = sealed.Seal(s.seal, b); err != nil {
					t.Fatal(err)
				}
			}
			w.Write(b)
		}
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/pull/cards":
			doc, _ := json.Marshal(map[string]any{"cards": s.items, "key_id": r.URL.Query().Get("key_id")})
			if s.seal != nil {
				blob, _ := sealed.Seal(s.seal, doc)
				doc, _ = json.Marshal(map[string]any{"sealed": base64.StdEncoding.EncodeToString(blob)})
			}
			w.Write(doc)
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/file"):
			parts := strings.Split(r.URL.Path, "/") // /api/pull/cards/<sid>/<cid>/file
			out(s.files[parts[5]])
		case r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/applied"):
			var body map[string]string
			b, _ := io.ReadAll(r.Body)
			json.Unmarshal(b, &body)
			s.applied[r.URL.Path] = body["applied_at"]
			json.NewEncoder(w).Encode(map[string]string{"applied_at": "2026-11-20T10:00:00+00:00", "by": "upload-key:ab12cd34"})
		default:
			w.WriteHeader(404)
		}
	}
}

func item(c *reveal.Card, sid string) Item {
	it := Item{Snapshot: sid, Card: c.Card, Template: c.Template, Title: c.Title, Window: "вне пика", SHA256: c.SHA256}
	it.Target.DBID = c.Target.DBID
	return it
}

func opts(f *fx, url, out string) Options {
	return Options{Upload: &upload.Config{Service: url, Token: token},
		HTTP: upload.Options{AllowHTTP: true, Backoff: []time.Duration{time.Millisecond}},
		Key:  f.k, Map: f.m, Signers: []reveal.Signer{f.signer}, Out: out, Journal: filepath.Join(out, "reveal.log")}
}

func byCard(ocs []Outcome) map[string]Outcome {
	m := map[string]Outcome{}
	for _, o := range ocs {
		m[o.Item.Card] = o
	}
	return m
}

func TestRun(t *testing.T) {
	f := fixture(t)
	mine, mineFile := f.card("c0ffee0001", f.dbid, "lock")
	foreign, foreignFile := f.card("c0ffee0002", f.other, "lock")
	done, doneFile := f.card("c0ffee0003", f.dbid, "lock")
	bad, badFile := f.card("c0ffee0004", f.dbid, "lock")
	badFile = []byte(strings.Replace(string(badFile), "account lock", "account unlock", 1)) // подпись не сойдётся
	s := &service{files: map[string][]byte{"c0ffee0001": mineFile, "c0ffee0002": foreignFile, "c0ffee0003": doneFile,
		"c0ffee0004": badFile}, hits: map[string]int{}, applied: map[string]string{}}
	di := item(done, "s1")
	di.Applied = &Applied{AppliedAt: "2026-11-19T00:00:00+00:00"}
	s.items = []Item{item(mine, "s2"), item(mine, "s1"), item(foreign, "s2"), di, item(bad, "s2")}
	srv := httptest.NewServer(s.handler(t))
	defer srv.Close()
	out := t.TempDir()

	res, err := Run(context.Background(), opts(f, srv.URL, out))
	if err != nil {
		t.Fatal(err)
	}
	got := byCard(res)
	if len(res) != 4 || got["c0ffee0001"].Status != New || got["c0ffee0002"].Status != OtherDB ||
		got["c0ffee0003"].Status != Done || got["c0ffee0004"].Status != Refusing {
		t.Fatalf("%+v", res)
	}
	if got["c0ffee0001"].Item.Snapshot != "s2" || got["c0ffee0001"].Title != "блокировка SHOP_APP" {
		t.Fatalf("newest snapshot wins, title revealed: %+v", got["c0ffee0001"])
	}
	apply, err := os.ReadFile(filepath.Join(out, "c0ffee0001", "apply.sql"))
	if err != nil || !strings.Contains(string(apply), `alter user "SHOP_APP" account lock`) ||
		!strings.Contains(string(apply), "DBID 1234567890") {
		t.Fatalf("apply.sql: %v %q", err, apply)
	}
	if !reveal.IsRefusal(got["c0ffee0004"].Err) {
		t.Fatalf("tampered card: %v", got["c0ffee0004"].Err)
	}
	if _, err := os.Stat(filepath.Join(out, "c0ffee0004")); !os.IsNotExist(err) {
		t.Fatal("refused card was written")
	}
	if s.hits["GET /api/pull/cards/s2/c0ffee0002/file"]+s.hits["GET /api/pull/cards/s1/c0ffee0003/file"] != 0 {
		t.Fatalf("files of other databases or applied cards fetched: %v", s.hits)
	}
	if sid, err := Snapshot(out, "c0ffee0001"); err != nil || sid != "s2" {
		t.Fatalf("state: %v %s", err, sid)
	}
	journal, _ := os.ReadFile(filepath.Join(out, "reveal.log"))
	if !strings.Contains(string(journal), "c0ffee0001") || strings.Contains(string(journal), "SHOP_APP") {
		t.Fatalf("journal: %s", journal)
	}

	// второй раз — без запросов файлов: тот же хеш уже раскрыт
	s.hits = map[string]int{}
	res, err = Run(context.Background(), opts(f, srv.URL, out))
	if err != nil || byCard(res)["c0ffee0001"].Status != Same || s.hits["GET /api/pull/cards/s2/c0ffee0001/file"] != 0 {
		t.Fatalf("second run: %v %+v %v", err, res, s.hits)
	}

	// карточка забрана до 0.1.53 (без card.json) — забирается заново, иначе dbtun-prep run её не запустит
	if err := os.Remove(filepath.Join(out, "c0ffee0001", reveal.InfoFile)); err != nil {
		t.Fatal(err)
	}
	s.hits = map[string]int{}
	res, err = Run(context.Background(), opts(f, srv.URL, out))
	if err != nil || byCard(res)["c0ffee0001"].Status != Updated || s.hits["GET /api/pull/cards/s2/c0ffee0001/file"] != 1 {
		t.Fatalf("without card.json: %v %+v %v", err, res, s.hits)
	}
	if info, err := reveal.ReadInfo(filepath.Join(out, "c0ffee0001")); err != nil || info.Card != "c0ffee0001" {
		t.Fatalf("card.json: %v %+v", err, info)
	}

	// одобрен новый хеш — скрипты заменены
	newer, newerFile := f.card("c0ffee0001", f.dbid, "lock /* v2 */")
	s.files["c0ffee0001"] = newerFile
	s.items[0] = item(newer, "s3")
	res, _ = Run(context.Background(), opts(f, srv.URL, out))
	if byCard(res)["c0ffee0001"].Status != Updated {
		t.Fatalf("updated: %+v", res)
	}
	apply, _ = os.ReadFile(filepath.Join(out, "c0ffee0001", "apply.sql"))
	if !strings.Contains(string(apply), "v2") {
		t.Fatalf("not replaced: %s", apply)
	}

	// отметка применения: снимок — из pulled.json
	sid, _ := Snapshot(out, "c0ffee0001")
	at, err := MarkApplied(context.Background(), &upload.Config{Service: srv.URL, Token: token}, sid, "c0ffee0001",
		"2026-11-20T10:00:00Z", "", opts(f, srv.URL, out).HTTP)
	if err != nil || at == "" || s.applied["/api/pull/cards/s3/c0ffee0001/applied"] != "2026-11-20T10:00:00Z" {
		t.Fatalf("applied: %v %q %v", err, at, s.applied)
	}
}

func TestDryRunAndSealed(t *testing.T) {
	f := fixture(t)
	c, file := f.card("c0ffee0001", f.dbid, "lock")
	priv, _ := f.k.X25519()
	s := &service{items: []Item{item(c, "s1")}, files: map[string][]byte{"c0ffee0001": file},
		seal: priv.PublicKey().Bytes(), hits: map[string]int{}, applied: map[string]string{}}
	srv := httptest.NewServer(s.handler(t))
	defer srv.Close()
	out := filepath.Join(t.TempDir(), "cards")
	o := opts(f, srv.URL, out)
	o.DryRun = true
	res, err := Run(context.Background(), o)
	if err != nil || len(res) != 1 || res[0].Status != New || res[0].Title != "блокировка SHOP_APP" {
		t.Fatalf("sealed dry run: %v %+v", err, res)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("dry run wrote files")
	}
}

func TestUnreachable(t *testing.T) {
	f := fixture(t)
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	o := opts(f, url, t.TempDir())
	o.HTTP.Attempts = 1
	if _, err := Run(context.Background(), o); !upload.IsUnreachable(err) {
		t.Fatalf("closed port: %v", err)
	}
}
