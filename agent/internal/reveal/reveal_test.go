package reveal

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pipilink/dbtun/agent/internal/keys"
	"github.com/pipilink/dbtun/agent/internal/namemap"
	"github.com/pipilink/dbtun/agent/internal/pseud"
)

var update = flag.Bool("update", false, "rewrite agent/testdata/reveal/vectors.json")

const testdata = "../../testdata/reveal"

// Ключ клиента 00 01 … 1f (как в векторах keys) и ключ подписи с зерном 20 21 … 3f — тестовые, не секрет.
func testKey(t *testing.T) *keys.Key {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = byte(i)
	}
	k, err := keys.FromRaw(raw, "ru")
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func testSigner() (ed25519.PrivateKey, Signer) {
	seed := make([]byte, 32)
	for i := range seed {
		seed[i] = byte(0x20 + i)
	}
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)
	return priv, Signer{ID: SignerID(pub), Region: "ru", Pub: pub}
}

type name struct{ NS, Kind, Value string }

// Имена условные: настоящих данных клиентов в тестах нет.
var names = []name{
	{pseud.NSName, "S", "SHOP_APP"}, {pseud.NSName, "T", "ORDERS"}, {pseud.NSName, "C", "CUSTOMER_ID"},
	{pseud.NSName, "C", "OrderDate"}, {pseud.NSName, "TS", "SHOP_DATA"}, {pseud.NSName, "X", "APP_PROFILE"},
	{pseud.NSDBID, "D", "1234567890"}, {pseud.NSName, "T", "MY TABLE"}, {pseud.NSName, "T", "ЗАКАЗЫ"},
	{pseud.NSHost, "H", "db01.example.com"}, {pseud.NSPath, "F", "shop_data01"}, {pseud.NSName, "I", "ORD_CUST_IX"},
}

func fixture(t *testing.T) (*keys.Key, *namemap.Map, map[string]string) {
	k := testKey(t)
	p := pseud.New(k.Pseud(), namemap.New(), "2026-11-13")
	ps := map[string]string{}
	for _, n := range names {
		ps[n.Kind+":"+n.Value] = p.Name(n.NS, n.Kind, n.Value)
	}
	return k, p.Map, ps
}

// sub подставляет псевдонимы вместо {вид:имя}; {P=вид:имя} — тело того же имени с префиксом P.
func sub(s string, ps map[string]string) string {
	for k, v := range ps {
		s = strings.ReplaceAll(s, "{"+k+"}", v)
		body := v[strings.IndexByte(v, '_')+1:]
		for _, p := range []string{"X", "V", "F"} {
			s = strings.ReplaceAll(s, "{"+p+"="+k+"}", p+"_"+body)
		}
	}
	return s
}

type vcase struct {
	Name   string `json:"name"`
	Mode   string `json:"mode"`
	In     string `json:"in"`
	Out    string `json:"out,omitempty"`
	Refuse string `json:"refuse,omitempty"`
}

var cases = []vcase{
	{Name: "code, quoted, literal, comment", Mode: "script",
		In: "-- card: index on {T:ORDERS} ({C:CUSTOMER_ID})\nprompt === {S:SHOP_APP}.{T:ORDERS} ===\n" +
			"create index \"{S:SHOP_APP}\".\"{I:ORD_CUST_IX}\" on {S:SHOP_APP}.{T:ORDERS} (\"{C:OrderDate}\");\n" +
			"select 1 from dba_tables where owner = '{S:SHOP_APP}' and table_name = '{T:ORDERS}';\n" +
			"exec dbms_output.put_line('it''s {T:ORDERS} in {TS:SHOP_DATA}')\n" +
			"execute immediate 'alter profile \"{X:APP_PROFILE}\" limit failed_login_attempts 10';\n" +
			"if d <> '{D:1234567890}' then raise_application_error(-20010, 'DBID {D:1234567890}'); end if;\n" +
			"/* {C:OrderDate} in a comment */ select '/u01/{F:shop_data01}.dbf' from dual;\n",
		Out: "-- card: index on ORDERS (CUSTOMER_ID)\nprompt === SHOP_APP.ORDERS ===\n" +
			"create index \"SHOP_APP\".\"ORD_CUST_IX\" on SHOP_APP.ORDERS (\"OrderDate\");\n" +
			"select 1 from dba_tables where owner = 'SHOP_APP' and table_name = 'ORDERS';\n" +
			"exec dbms_output.put_line('it''s ORDERS in SHOP_DATA')\n" +
			"execute immediate 'alter profile \"APP_PROFILE\" limit failed_login_attempts 10';\n" +
			"if d <> '1234567890' then raise_application_error(-20010, 'DBID 1234567890'); end if;\n" +
			"/* OrderDate in a comment */ select '/u01/shop_data01.dbf' from dual;\n"},
	{Name: "prefix is a hint: X_ and T_ of one body", Mode: "script",
		In:  "select * from {S:SHOP_APP}.{X=T:ORDERS} where {T:ORDERS}.x = 1;\n",
		Out: "select * from SHOP_APP.ORDERS where ORDERS.x = 1;\n"},
	{Name: "mixed case outside quotes", Mode: "script", In: "create index i on t ({C:OrderDate});\n",
		Refuse: "Oracle would change its case"},
	{Name: "mixed case in dynamic SQL without quotes", Mode: "script",
		In: "execute immediate 'create index i on t ({C:OrderDate})';\n", Refuse: "dynamic SQL"},
	{Name: "mixed case as a dictionary value", Mode: "script",
		In:  "select 1 from dba_tab_columns where column_name = '{C:OrderDate}';\n",
		Out: "select 1 from dba_tab_columns where column_name = 'OrderDate';\n"},
	{Name: "name with a space", Mode: "script", In: "drop table \"{T:MY TABLE}\";\n",
		Refuse: "not a plain identifier"},
	{Name: "non-ASCII name", Mode: "script", In: "select count(*) from \"{T:ЗАКАЗЫ}\";\n",
		Refuse: "not a plain identifier"},
	{Name: "host outside a literal", Mode: "script", In: "connect x@{H:db01.example.com}\n",
		Refuse: "outside a string literal"},
	{Name: "unknown pseudonym", Mode: "script", In: "select * from T_0123456789;\n", Refuse: "unknown pseudonym"},
	{Name: "glued pseudonym", Mode: "script", In: "select * from {T:ORDERS}_OLD;\n", Refuse: "glued"},
	{Name: "text: a glued pseudonym stays as is", Mode: "text", In: "trace/{F=T:ORDERS}84827.trc и {T:ORDERS}",
		Out: "trace/{F=T:ORDERS}84827.trc и ORDERS"},
	{Name: "text: steps keep any name", Mode: "text", In: "создать индекс по ({C:OrderDate}) на {T:MY TABLE}",
		Out: "создать индекс по (OrderDate) на MY TABLE"},
	{Name: "not a pseudonym: body of 9, lower case, inside a word", Mode: "script",
		In:  "select SYS_SQLPROF_0123456789, T_012345678, t_0123456789, IX_DBTUN_7F3A2B1C from dual;\n",
		Out: "select SYS_SQLPROF_0123456789, T_012345678, t_0123456789, IX_DBTUN_7F3A2B1C from dual;\n"},
}

type vectors struct {
	Comment string `json:"comment"`
	Key     string `json:"key"`
	Phrase  string `json:"phrase"`
	Region  string `json:"region"`
	KeyID   string `json:"key_id"`
	Map     string `json:"map"`
	Names   []struct {
		NS        string `json:"ns"`
		Kind      string `json:"kind"`
		Value     string `json:"value"`
		Pseudonym string `json:"pseudonym"`
	} `json:"names"`
	Cases []vcase `json:"cases"`
}

func run(k *keys.Key, m *namemap.Map, c vcase) (string, error) {
	r := New(k, m)
	mode := Script
	if c.Mode == "text" {
		mode = Text
	}
	out := r.Reveal("t.sql", c.In, mode)
	return out, r.Err()
}

// Векторы — общие с браузерной частью (web): псевдонимы тестового ключа и тексты «до → после» или отказ.
func TestVectors(t *testing.T) {
	k, m, ps := fixture(t)
	path := filepath.Join(testdata, "vectors.json")
	if *update {
		v := vectors{Comment: "dbtun reveal test vectors: client key 00..1f (test only), its recovery phrase, " +
			"pseudonyms, the encrypted name map (names.map, base64) and texts; generated by go test ./internal/reveal " +
			"-update", Key: base64.StdEncoding.EncodeToString(k.Raw[:]), Phrase: k.Phrase(), Region: k.Region,
			KeyID: k.ID()}
		// зашифрованная карта тех же имён — для расшифровки в браузере (web/src/names)
		mp := filepath.Join(t.TempDir(), "names.map")
		if err := m.Save(mp, k.MapKey(), k.ID()); err != nil {
			t.Fatal(err)
		}
		raw, _ := os.ReadFile(mp)
		v.Map = base64.StdEncoding.EncodeToString(raw)
		for _, n := range names {
			v.Names = append(v.Names, struct {
				NS        string `json:"ns"`
				Kind      string `json:"kind"`
				Value     string `json:"value"`
				Pseudonym string `json:"pseudonym"`
			}{n.NS, n.Kind, n.Value, ps[n.Kind+":"+n.Value]})
		}
		for _, c := range cases {
			c.In, c.Out = sub(c.In, ps), sub(c.Out, ps)
			v.Cases = append(v.Cases, c)
		}
		data, _ := json.MarshalIndent(v, "", " ")
		if err := os.MkdirAll(testdata, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (go test ./internal/reveal -update)", err)
	}
	var v vectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	if v.KeyID != k.ID() || v.Phrase != k.Phrase() || len(v.Names) != len(names) || len(v.Cases) != len(cases) {
		t.Fatal("vectors are stale: go test ./internal/reveal -update")
	}
	raw, err := base64.StdEncoding.DecodeString(v.Map)
	mp := filepath.Join(t.TempDir(), "names.map")
	if err != nil || os.WriteFile(mp, raw, 0o600) != nil {
		t.Fatal("vectors: bad map")
	}
	enc, err := namemap.Load(mp, k.MapKey(), k.ID())
	if err != nil || string(enc.Encode()) != string(m.Encode()) {
		t.Fatalf("vectors: the map is stale or unreadable (%v): go test ./internal/reveal -update", err)
	}
	for _, n := range v.Names {
		if got := ps[n.Kind+":"+n.Value]; got != n.Pseudonym {
			t.Errorf("%s %s: pseudonym %s, vectors %s", n.NS, n.Value, got, n.Pseudonym)
		}
	}
	for _, c := range v.Cases {
		out, err := run(k, m, c)
		switch {
		case c.Refuse != "":
			if err == nil || !IsRefusal(err) || !strings.Contains(err.Error(), c.Refuse) {
				t.Errorf("%s: want refusal %q, got %v", c.Name, c.Refuse, err)
			}
		case err != nil:
			t.Errorf("%s: %v", c.Name, err)
		case out != c.Out:
			t.Errorf("%s:\n got %q\nwant %q", c.Name, out, c.Out)
		}
	}
}

func TestPlaces(t *testing.T) {
	s := "select 'a''b \"x\"' x, \"Q\" -- c 'd\nprompt it's\n/* e */ f"
	at := places(s)
	want := map[int]place{
		strings.Index(s, "a''"): inLiteral, strings.Index(s, "\"x\""): inLiteral,
		strings.Index(s, "\"Q\"") + 1: inQuoted, strings.Index(s, "c 'd"): inComment,
		strings.Index(s, "it's"): inComment, strings.Index(s, " e "): inComment, strings.LastIndex(s, "f"): inCode,
		strings.Index(s, " x,") + 1: inCode,
	}
	for i, p := range want {
		if at[i] != p {
			t.Errorf("pos %d (%q): %v, want %v", i, s[i:min(len(s), i+4)], at[i], p)
		}
	}
}

func TestTamperedMap(t *testing.T) {
	k, m, ps := fixture(t)
	body := strings.SplitN(ps["S:SHOP_APP"], "_", 2)[1]
	m.Entries[body].Forms["oracle"] = "OTHER_APP" // подмена имени в карте
	_, err := run(k, m, vcase{Mode: "script", In: "alter user " + ps["S:SHOP_APP"] + " account lock;\n"})
	if !IsRefusal(err) || !strings.Contains(err.Error(), "does not match the key") {
		t.Fatalf("want refusal on tampered map, got %v", err)
	}
	// чужой ключ: та же карта, другой K_pseud
	other, _ := keys.FromRaw(make([]byte, 32), "ru")
	_, m2, ps2 := fixture(t)
	_, err = run(other, m2, vcase{Mode: "script", In: "select * from " + ps2["T:ORDERS"] + ";\n"})
	if !IsRefusal(err) || !strings.Contains(err.Error(), "does not match the key") {
		t.Fatalf("want refusal with another key, got %v", err)
	}
	// префикс не того пространства: H_ у имени объекта
	_, m3, ps3 := fixture(t)
	h := "H_" + strings.SplitN(ps3["T:ORDERS"], "_", 2)[1]
	_, err = run(k, m3, vcase{Mode: "script", In: "select '" + h + "' from dual;\n"})
	if !IsRefusal(err) || !strings.Contains(err.Error(), "does not fit") {
		t.Fatalf("want refusal on prefix of another namespace, got %v", err)
	}
}

func signed(t *testing.T, priv ed25519.PrivateKey, s Signer, c *Card) []byte {
	payload, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	f := File{Format: Format, Region: s.Region, Signer: s.ID, Payload: string(payload),
		Sig: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(domain+string(payload))))}
	data, _ := json.Marshal(f)
	return data
}

func card(k *keys.Key, ps map[string]string) *Card {
	c := &Card{Format: Format, Card: "c0ffee0001", Template: "account_lock_guarded", Title: "блокировка " +
		ps["S:SHOP_APP"]}
	c.Client.KeyID, c.Client.Region = k.ID(), k.Region
	c.Target.DBID = ps["D:1234567890"]
	c.Snapshot.ID = "0123456789abcdef"
	c.Scripts = Scripts{Check: "select 1 from dual;\n",
		Apply:    "-- DBID " + c.Target.DBID + "\nalter user \"" + ps["S:SHOP_APP"] + "\" account lock;\n",
		Rollback: "alter user \"" + ps["S:SHOP_APP"] + "\" account unlock;\n"}
	c.Steps = []string{"заблокировать " + ps["S:SHOP_APP"]}
	c.SHA256 = ScriptHash(c.Scripts.Apply, c.Scripts.Rollback)
	c.Approved = &Approval{SHA256: c.SHA256, ApprovedAt: "2026-11-13T00:00:00+00:00", By: "web"}
	return c
}

func TestOpenAndRevealCard(t *testing.T) {
	k, m, ps := fixture(t)
	priv, s := testSigner()
	c := card(k, ps)
	data := signed(t, priv, s, c)

	got, sg, err := Open(data, []Signer{s})
	if err != nil {
		t.Fatal(err)
	}
	res, err := RevealCard(got, sg, k, m, c.SHA256[:12])
	if err != nil {
		t.Fatal(err)
	}
	if res.Files["apply"] != "-- DBID 1234567890\nalter user \"SHOP_APP\" account lock;\n" ||
		res.Steps[0] != "заблокировать SHOP_APP" || res.Title != "блокировка SHOP_APP" {
		t.Fatalf("revealed: %q %q", res.Files["apply"], res.Steps)
	}
	if res.RevealedSHA == res.SHA256 || len(res.Uses) != 2 {
		t.Fatalf("hashes or uses: %+v", res)
	}

	dir := t.TempDir()
	out, err := res.Write(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"check.sql", "apply.sql", "rollback.sql", "reveal.txt", "card.json"} {
		st, err := os.Stat(filepath.Join(out, n))
		if err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", n, err, st)
		}
	}
	// card.json — для dbtun-prep run: номер, снимок, хеш одобрения, база псевдонимом; без имён
	info, err := ReadInfo(out)
	if err != nil || info.Card != "c0ffee0001" || info.SHA256 != c.SHA256 || info.Snapshot != "0123456789abcdef" ||
		info.DBID != ps["D:1234567890"] || info.DBMS != "oracle" || info.KeyID != k.ID() {
		t.Fatalf("card.json: %v %+v", err, info)
	}
	if raw, _ := os.ReadFile(filepath.Join(out, "card.json")); strings.Contains(string(raw), "SHOP_APP") ||
		strings.Contains(string(raw), "1234567890") {
		t.Errorf("card.json holds real names: %s", raw)
	}
	jp := filepath.Join(dir, "reveal.log")
	if err := res.Journal(jp, out); err != nil {
		t.Fatal(err)
	}
	j, _ := os.ReadFile(jp)
	if strings.Contains(string(j), "SHOP_APP") || !strings.Contains(string(j), c.SHA256) {
		t.Errorf("journal must hold hashes, not names: %s", j)
	}

	// подпись: изменённый payload, чужой ключ, без доверенных ключей, без подписи
	var f File
	_ = json.Unmarshal(data, &f)
	f.Payload = strings.Replace(f.Payload, "account lock", "account unlock", 1)
	bad, _ := json.Marshal(f)
	for name, tc := range map[string]struct {
		data    []byte
		trusted []Signer
		want    string
	}{
		"tampered": {bad, []Signer{s}, "signature check failed"},
		"unknown":  {data, []Signer{{ID: "0000000000000000", Region: "ru", Pub: s.Pub}}, "unknown key"},
		"no trust": {data, nil, "--trust"},
		"region":   {data, []Signer{{ID: s.ID, Region: "global", Pub: s.Pub}}, "region"},
	} {
		if _, _, err := Open(tc.data, tc.trusted); !IsRefusal(err) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: want refusal %q, got %v", name, tc.want, err)
		}
	}
	f.Sig = ""
	unsigned, _ := json.Marshal(f)
	if _, _, err := Open(unsigned, []Signer{s}); !IsRefusal(err) || !strings.Contains(err.Error(), "not signed") {
		t.Errorf("unsigned: %v", err)
	}

	// карточка не того ключа, не тот хеш, не одобренный хеш
	other := *c
	other.Client.KeyID = "0000000000000000"
	if _, err := RevealCard(&other, s.ptr(), k, m, ""); !IsRefusal(err) || !strings.Contains(err.Error(), "key_id") {
		t.Errorf("key_id: %v", err)
	}
	broken := *c
	broken.Scripts.Rollback += "drop user x;\n"
	if _, err := RevealCard(&broken, s.ptr(), k, m, ""); !IsRefusal(err) || !strings.Contains(err.Error(), "hash") {
		t.Errorf("hash: %v", err)
	}
	unapproved := *c
	unapproved.Approved = nil
	if _, err := RevealCard(&unapproved, s.ptr(), k, m, ""); !IsRefusal(err) || !strings.Contains(err.Error(),
		"not approved") {
		t.Errorf("unapproved: %v", err)
	}
	stale := *c
	stale.Approved = &Approval{SHA256: strings.Repeat("0", 64)}
	if _, err := RevealCard(&stale, s.ptr(), k, m, ""); !IsRefusal(err) || !strings.Contains(err.Error(),
		"another script hash") {
		t.Errorf("stale approval: %v", err)
	}
	if _, err := RevealCard(c, s.ptr(), k, m, "abcdefabcdef"); !IsRefusal(err) ||
		!strings.Contains(err.Error(), "not the approved") {
		t.Errorf("approved: %v", err)
	}
}

func (s Signer) ptr() *Signer { return &s }

// Карточка, подписанная сервисом на Python (backend/tests/test_sign.py), раскрывается в тот же скрипт, что генератор
// выдаёт по настоящим именам: так проверяется, что Python и Go одинаково понимают формат, подпись и хеш.
func TestPythonCard(t *testing.T) {
	k, m, _ := fixture(t)
	_, s := testSigner()
	data, err := os.ReadFile(filepath.Join(testdata, "card.json"))
	if err != nil {
		t.Skipf("no Python fixture yet: %v", err)
	}
	c, sg, err := Open(data, []Signer{s})
	if err != nil {
		t.Fatal(err)
	}
	res, err := RevealCard(c, sg, k, m, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range FileNames {
		want, err := os.ReadFile(filepath.Join(testdata, "expected", n+".sql"))
		if err != nil {
			t.Fatal(err)
		}
		if res.Files[n] != string(want) {
			t.Errorf("%s.sql differs from the script rendered with real names:\n%s", n, res.Files[n])
		}
	}
}

// Начало скрипта карточки для PDB (backend/dbtun/cards/script.py header): псевдоним PDB снимка — в execute immediate
// с двойными кавычками, в сравнении и в тексте ошибки; раскрывается в настоящее имя, как DBID.
func TestContainerInScript(t *testing.T) {
	k := testKey(t)
	p := pseud.New(k.Pseud(), namemap.New(), "2026-11-13")
	con := p.Name(pseud.NSName, pseud.KindDB, "APP")
	dbid := p.Name(pseud.NSDBID, pseud.KindDB, "1234567890")
	s := "-- Run as SYSDBA (from CDB$ROOT the script switches to PDB " + con + " itself), output to a log:\n" +
		"  if d <> '" + dbid + "' then\n" +
		"    raise_application_error(-20010, 'DBID ' || d || ', the card is for DBID " + dbid + " - stop');\n" +
		"  end if;\n" +
		"  c := sys_context('USERENV', 'CON_NAME');\n" +
		"  if c = 'CDB$ROOT' then\n" +
		"    execute immediate 'alter session set container = \"" + con + "\"';\n" +
		"  elsif c <> '" + con + "' then\n" +
		"    raise_application_error(-20002, 'connected to PDB ' || c || ', the card is for PDB " + con + " - stop');\n" +
		"  end if;\n"
	r := New(k, p.Map)
	out := r.Reveal("apply.sql", s, Script)
	if err := r.Err(); err != nil {
		t.Fatal(err)
	}
	want := strings.ReplaceAll(strings.ReplaceAll(s, con, "APP"), dbid, "1234567890")
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}
