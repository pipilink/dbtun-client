package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/pipilink/dbtun/agent/internal/upload"
)

var regen = flag.Bool("update", false, "rewrite testdata/kit/signature.json")

const plat = "linux-test"

func seedKey(b byte) ed25519.PrivateKey {
	seed := make([]byte, 32)
	for i := range seed {
		seed[i] = b + byte(i)
	}
	return ed25519.NewKeyFromSeed(seed)
}

func signerOf(k ed25519.PrivateKey, region string) Signer {
	pub := k.Public().(ed25519.PublicKey)
	s := sha256.Sum256(pub)
	return Signer{ID: hex.EncodeToString(s[:8]), Name: region + "-test", Region: region, Pub: pub}
}

type kitSpec struct {
	version, collector, binVersion string
	key                            ed25519.PrivateKey
	unsigned                       bool
	evilCollector                  bool // ссылка в архиве коллектора (подписана честно)
	pg                             bool // в комплекте и коллектор PostgreSQL (0.1.30+)
	prepNoPG                       bool // а dbtun-prep его не знает
}

type entry struct {
	name string
	mode int64
	typ  byte
	data string
}

func targz(t *testing.T, entries []entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: e.mode, Typeflag: e.typ, Size: int64(len(e.data))}
		if e.typ == tar.TypeSymlink {
			h.Linkname, h.Size = e.data, 0
		}
		if e.typ == tar.TypeDir {
			h.Size = 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			tw.Write([]byte(e.data))
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func write(t *testing.T, p string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, mode); err != nil {
		t.Fatal(err)
	}
}

func fakePrep(v, cv string, pg bool) []byte {
	rel := "oracle-0.1.1, oracle-" + cv
	if pg {
		rel += ", postgres-" + cv
	}
	return []byte(fmt.Sprintf("#!/bin/sh\necho 'dbtun-prep %s (collector releases: %s)'\n", v, rel))
}

// makeKit — выпуск в root/<версия>/, как его кладёт dbtun kit build.
func makeKit(t *testing.T, root string, s kitSpec) string {
	t.Helper()
	if s.collector == "" {
		s.collector = "0.1.13"
	}
	if s.binVersion == "" {
		s.binVersion = s.version
	}
	d := filepath.Join(root, s.version)
	top := "dbtun-collector-oracle-" + s.collector
	ents := []entry{{top, 0o755, tar.TypeDir, ""}, {top + "/collect.sh", 0o755, tar.TypeReg, "#!/bin/bash\necho collect\n"},
		{top + "/packs", 0o755, tar.TypeDir, ""}, {top + "/packs/a.json", 0o644, tar.TypeReg, "{}\n"}}
	if s.evilCollector {
		ents = append(ents, entry{top + "/evil", 0o777, tar.TypeSymlink, "/etc/passwd"})
	}
	coll := top + ".tar.gz"
	write(t, filepath.Join(d, coll), targz(t, ents), 0o644)
	write(t, filepath.Join(d, "dbtun-prep-"+plat), fakePrep(s.binVersion, s.collector, s.pg && !s.prepNoPG), 0o755)
	kitText := fmt.Sprintf("format %s\nversion %s\ncollector oracle %s\n", Format, s.version, s.collector)
	names := []string{"KIT", coll, "dbtun-prep-" + plat}
	if s.pg {
		pgTop := "dbtun-collector-postgres-" + s.collector
		write(t, filepath.Join(d, pgTop+".tar.gz"), targz(t, []entry{{pgTop, 0o755, tar.TypeDir, ""},
			{pgTop + "/collect.sh", 0o755, tar.TypeReg, "#!/bin/bash\necho collect pg\n"}}), 0o644)
		kitText += "collector postgres " + s.collector + "\n"
		names = append(names, pgTop+".tar.gz")
	}
	write(t, filepath.Join(d, "KIT"), []byte(kitText), 0o644)
	sort.Strings(names)
	var sums strings.Builder
	for _, n := range names {
		data, _ := os.ReadFile(filepath.Join(d, n))
		h := sha256.Sum256(data)
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(h[:]), n)
	}
	write(t, filepath.Join(d, Sums), []byte(sums.String()), 0o644)
	if !s.unsigned {
		write(t, filepath.Join(d, Sig), ed25519.Sign(s.key, append([]byte(Format+"\n"), sums.String()...)), 0o644)
	}
	return d
}

// serve — /dl/ сервиса: latest.json и файлы выпусков из root.
func serve(t *testing.T, root string, latest *string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rel := strings.TrimPrefix(r.URL.Path, "/dl/")
		if rel == "latest.json" {
			json.NewEncoder(w).Encode(map[string]any{"format": Format, "version": *latest, "platforms": []string{plat}})
			return
		}
		p := filepath.Join(root, filepath.FromSlash(rel))
		if strings.Contains(rel, "..") || !strings.HasPrefix(r.URL.Path, "/dl/") {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, p)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// installed — PREFIX с версиями vs, current → последняя из них.
func installed(t *testing.T, vs ...string) string {
	t.Helper()
	prefix := filepath.Join(t.TempDir(), "dbtun")
	for _, v := range vs {
		write(t, filepath.Join(prefix, "kit", v, "dbtun-prep"), fakePrep(v, "0.1.13", false), 0o755)
	}
	if len(vs) > 0 {
		if err := os.Symlink("kit/"+vs[len(vs)-1], filepath.Join(prefix, "current")); err != nil {
			t.Fatal(err)
		}
	}
	return prefix
}

type env struct {
	prefix, root string
	srv          *httptest.Server
	latest       string
	key          ed25519.PrivateKey
}

func newEnv(t *testing.T, have []string, kits ...kitSpec) *env {
	e := &env{prefix: installed(t, have...), root: t.TempDir(), key: seedKey(0)}
	for _, k := range kits {
		if k.key == nil {
			k.key = e.key
		}
		makeKit(t, e.root, k)
		e.latest = k.version
	}
	e.srv = serve(t, e.root, &e.latest)
	return e
}

func (e *env) opts() Options {
	return Options{Prefix: e.prefix, Service: e.srv.URL, AllowHTTP: true, Platform: plat, Self: "0.1.0",
		Signers: []Signer{signerOf(e.key, "ru")}, Region: "ru", Keep: DefaultKeep}
}

func current(t *testing.T, prefix string) string {
	t.Helper()
	l, err := os.Readlink(filepath.Join(prefix, "current"))
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func clean(t *testing.T, prefix string) {
	t.Helper()
	ents, _ := os.ReadDir(prefix)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".update") || strings.HasPrefix(e.Name(), ".current") {
			t.Errorf("left behind: %s", e.Name())
		}
	}
}

func TestUpdateFromService(t *testing.T) {
	e := newEnv(t, []string{"0.1.0"}, kitSpec{version: "0.2.0"})
	res, err := Run(context.Background(), e.opts())
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != Updated || res.Installed != "0.1.0" || res.Version != "0.2.0" || res.Collector != "0.1.13" ||
		res.Signer.Region != "ru" || !reflect.DeepEqual(res.Kept, []string{"0.1.0"}) {
		t.Fatalf("%+v", res)
	}
	if current(t, e.prefix) != "kit/0.2.0" {
		t.Fatal(current(t, e.prefix))
	}
	k := filepath.Join(e.prefix, "kit", "0.2.0")
	for name, mode := range map[string]os.FileMode{"dbtun-prep": 0o755, "collector/collect.sh": 0o755,
		"collector/packs/a.json": 0o644, "KIT": 0o644, Sums: 0o644, Sig: 0o644} {
		st, err := os.Stat(filepath.Join(k, name))
		if err != nil || st.Mode().Perm() != mode {
			t.Errorf("%s: %v %v", name, err, st)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(k, ServiceFile)); strings.TrimSpace(string(b)) != e.srv.URL {
		t.Errorf("SERVICE %q", b)
	}
	if l, _ := os.Readlink(filepath.Join(e.prefix, "bin", "dbtun-prep")); l != "../current/dbtun-prep" {
		t.Errorf("bin link %q", l)
	}
	if b, _ := os.ReadFile(filepath.Join(e.prefix, "bin", "dbtun-collect")); !strings.Contains(string(b),
		"'"+e.prefix+"/current/collector/collect.sh'") {
		t.Errorf("wrapper %s", b)
	}
	clean(t, e.prefix)
	// второй раз — уже стоит; --check — тоже
	for _, check := range []bool{false, true} {
		o := e.opts()
		o.Check = check
		if res, err := Run(context.Background(), o); err != nil || res.Action != UpToDate {
			t.Fatalf("again (check %v): %v %+v", check, err, res)
		}
	}
	// --force — заново та же версия
	o := e.opts()
	o.Force = true
	if res, err := Run(context.Background(), o); err != nil || res.Action != Updated {
		t.Fatalf("force: %v %+v", err, res)
	}
	clean(t, e.prefix)
}

func TestCheckAheadAndRollBack(t *testing.T) {
	e := newEnv(t, []string{"0.1.0"}, kitSpec{version: "0.2.0"})
	o := e.opts()
	o.Check = true
	res, err := Run(context.Background(), o)
	if err != nil || res.Action != Available || res.Version != "0.2.0" || res.Signer == nil {
		t.Fatalf("check: %v %+v", err, res)
	}
	if current(t, e.prefix) != "kit/0.1.0" {
		t.Fatal("check installed something")
	}
	if _, err := os.Stat(filepath.Join(e.prefix, "kit", "0.2.0")); err == nil {
		t.Fatal("check wrote kit/0.2.0")
	}

	// стоит более новая: без --version — ничего; с --version — откат
	e2 := newEnv(t, []string{"0.2.0", "0.3.0"}, kitSpec{version: "0.2.0"})
	if res, err := Run(context.Background(), e2.opts()); err != nil || res.Action != Ahead {
		t.Fatalf("ahead: %v %+v", err, res)
	}
	o = e2.opts()
	o.Version = "0.2.0"
	res, err = Run(context.Background(), o)
	if err != nil || res.Action != Updated || current(t, e2.prefix) != "kit/0.2.0" ||
		!reflect.DeepEqual(res.Kept, []string{"0.3.0"}) {
		t.Fatalf("roll back: %v %+v %s", err, res, current(t, e2.prefix))
	}
	o.Version = "0.9.0"
	if _, err := Run(context.Background(), o); err == nil || !strings.Contains(err.Error(), "is there kit 0.9.0") {
		t.Fatalf("missing version: %v", err)
	}
}

func TestRefusals(t *testing.T) {
	other := seedKey(100)
	cases := []struct {
		name string
		spec kitSpec
		prep func(e *env, o *Options)
		want string
	}{
		{"tampered file", kitSpec{version: "0.2.0"}, func(e *env, o *Options) {
			p := filepath.Join(e.root, "0.2.0", "dbtun-prep-"+plat)
			b, _ := os.ReadFile(p)
			os.WriteFile(p, append(b, '#'), 0o755)
		}, "does not match SHA256SUMS"},
		{"other key", kitSpec{version: "0.2.0", key: other}, nil, "does not match the region keys"},
		{"unsigned", kitSpec{version: "0.2.0", unsigned: true}, nil, "not signed"},
		{"other region", kitSpec{version: "0.2.0"}, func(e *env, o *Options) { o.Region = "global" },
			"client key of this server is region global"},
		{"inconsistent binary", kitSpec{version: "0.2.0", binVersion: "0.1.9"}, nil, "kit is inconsistent"},
		{"collector link", kitSpec{version: "0.2.0", evilCollector: true}, nil, "only directories and files"},
		{"http", kitSpec{version: "0.2.0"}, func(e *env, o *Options) { o.AllowHTTP = false }, "https only"},
		{"no region keys", kitSpec{version: "0.2.0"}, func(e *env, o *Options) { o.Signers = nil }, "no region keys"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, []string{"0.1.0"}, c.spec)
			o := e.opts()
			if c.prep != nil {
				c.prep(e, &o)
			}
			_, err := Run(context.Background(), o)
			if !upload.IsRefusal(err) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want refusal %q, got %v", c.want, err)
			}
			if current(t, e.prefix) != "kit/0.1.0" {
				t.Fatal("current switched")
			}
			if _, err := os.Stat(filepath.Join(e.prefix, "kit", "0.2.0")); err == nil {
				t.Fatal("kit/0.2.0 written")
			}
			if _, err := os.Stat(filepath.Join(e.prefix, lockName)); err == nil {
				t.Fatal("lock left")
			}
			clean(t, e.prefix)
		})
	}
	// сервис недоступен — Unreachable (код 3)
	e := newEnv(t, []string{"0.1.0"}, kitSpec{version: "0.2.0"})
	o := e.opts()
	e.srv.Close()
	if _, err := Run(context.Background(), o); !upload.IsUnreachable(err) {
		t.Fatalf("unreachable: %v", err)
	}
}

func bundle(t *testing.T, kitDir, version string, extra ...entry) string {
	top := "dbtun-kit-" + version + "-" + plat
	ents := []entry{{top + "/", 0o755, tar.TypeDir, ""}}
	for _, n := range []string{"KIT", Sums, Sig, "dbtun-prep-" + plat, "dbtun-collector-oracle-0.1.13.tar.gz"} {
		b, err := os.ReadFile(filepath.Join(kitDir, n))
		if err != nil {
			t.Fatal(err)
		}
		ents = append(ents, entry{top + "/" + n, 0o644, tar.TypeReg, string(b)})
	}
	ents = append(ents, extra...)
	p := filepath.Join(t.TempDir(), top+".tar.gz")
	write(t, p, targz(t, ents), 0o644)
	return p
}

func TestFromOfflineKit(t *testing.T) {
	e := newEnv(t, []string{"0.1.0"})
	write(t, filepath.Join(e.prefix, "kit", "0.1.0", ServiceFile), []byte("https://dbtun.example\n"), 0o644)
	kd := makeKit(t, e.root, kitSpec{version: "0.2.0", key: e.key})
	o := e.opts()
	o.Service, o.From = "", bundle(t, kd, "0.2.0")
	res, err := Run(context.Background(), o)
	if err != nil || res.Action != Updated || current(t, e.prefix) != "kit/0.2.0" {
		t.Fatalf("%v %+v", err, res)
	}
	// адрес сервиса прежней версии сохраняется
	if b, _ := os.ReadFile(filepath.Join(e.prefix, "kit", "0.2.0", ServiceFile)); string(b) != "https://dbtun.example\n" {
		t.Errorf("SERVICE %q", b)
	}
	// распакованный каталог; версия не та, что просили
	o.From, o.Version = kd, "0.3.0"
	if _, err := Run(context.Background(), o); err == nil || !strings.Contains(err.Error(), "holds kit 0.2.0") {
		t.Fatalf("version mismatch: %v", err)
	}
	o.Version, o.Force = "", true
	if res, err := Run(context.Background(), o); err != nil || res.Action != Updated {
		t.Fatalf("dir: %v %+v", err, res)
	}
	// чужое в архиве — отказ до проверок
	o.From = bundle(t, kd, "0.2.0", entry{"dbtun-kit-0.2.0-" + plat + "/../evil", 0o644, tar.TypeReg, "x"})
	if _, err := Run(context.Background(), o); err == nil || !strings.Contains(err.Error(), "unexpected entry") {
		t.Fatalf("evil bundle: %v", err)
	}
	clean(t, e.prefix)
}

func TestPrune(t *testing.T) {
	e := newEnv(t, []string{"0.1.1", "0.1.2", "0.1.3", "0.1.4", "0.1.5"}, kitSpec{version: "0.2.0"})
	res, err := Run(context.Background(), e.opts())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.Kept, []string{"0.1.5", "0.1.4"}) ||
		!reflect.DeepEqual(res.Removed, []string{"0.1.3", "0.1.2", "0.1.1"}) {
		t.Fatalf("kept %v removed %v", res.Kept, res.Removed)
	}
	// прежняя current остаётся, даже если она старше keep последних; keep 0 — все
	e2 := newEnv(t, []string{"0.1.3", "0.1.4", "0.1.5", "0.1.1"}, kitSpec{version: "0.2.0"})
	o := e2.opts()
	o.Keep = 2
	if res, err := Run(context.Background(), o); err != nil || !reflect.DeepEqual(res.Kept, []string{"0.1.5", "0.1.1"}) {
		t.Fatalf("protect: %v %+v", err, res)
	}
	e3 := newEnv(t, []string{"0.1.1", "0.1.2", "0.1.3", "0.1.4"}, kitSpec{version: "0.2.0"})
	o = e3.opts()
	o.Keep = 0
	if res, err := Run(context.Background(), o); err != nil || len(res.Removed) != 0 || len(res.Kept) != 4 {
		t.Fatalf("keep all: %v %+v", err, res)
	}
}

func TestVersionsAndLocate(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"0.1.27", "0.1.26", true}, {"0.1.26", "0.1.27", false}, {"0.2.0", "0.1.99", true}, {"1.0.0", "0.9.9", true},
		{"0.1.10", "0.1.9", true}, {"0.1.9", "0.1.9", false}, {"x", "0.1.0", false}, {"0.1.0", "", false}} {
		if Newer(c.a, c.b) != c.want {
			t.Errorf("Newer(%q, %q) != %v", c.a, c.b, c.want)
		}
	}
	prefix := installed(t, "0.1.0")
	os.MkdirAll(filepath.Join(prefix, "bin"), 0o755)
	os.Symlink("../current/dbtun-prep", filepath.Join(prefix, "bin", "dbtun-prep"))
	want, _ := filepath.EvalSymlinks(prefix)
	if got, err := Locate(filepath.Join(prefix, "bin", "dbtun-prep")); err != nil || got != want {
		t.Fatalf("Locate: %q %v (want %q)", got, err, want)
	}
	loose := filepath.Join(t.TempDir(), "dbtun-prep")
	write(t, loose, []byte("x"), 0o755)
	if _, err := Locate(loose); err == nil || !strings.Contains(err.Error(), "install.sh") {
		t.Fatalf("loose binary: %v", err)
	}
	if Installed(prefix) != "0.1.0" || Installed(t.TempDir()) != "" {
		t.Fatal("Installed")
	}
}

// Вектор подписи комплекта — общий с сервисом (backend/tests/test_kit.py: Releases.signature тем же ключом).
type sigVector struct {
	Comment string `json:"comment"`
	Seed    string `json:"seed"`
	Pub     string `json:"pub"`
	Signer  string `json:"signer"`
	Sums    string `json:"sums"`
	Sig     string `json:"sig"`
}

func TestSignatureVector(t *testing.T) {
	k := seedKey(0)
	s := signerOf(k, "ru")
	sums := strings.Repeat("ab", 32) + "  KIT\n" + strings.Repeat("cd", 32) + "  dbtun-prep-linux-x86_64\n"
	sig := ed25519.Sign(k, append([]byte(Format+"\n"), sums...))
	path := filepath.Join("..", "..", "testdata", "kit", "signature.json")
	if *regen {
		v := sigVector{Comment: "dbtun kit signature: Ed25519 over \"dbtun-kit/1\\n\" + SHA256SUMS with the region " +
			"signing key (seed 00..1f, test only); generated by go test ./internal/update -update",
			Seed: base64.StdEncoding.EncodeToString(k.Seed()), Pub: base64.StdEncoding.EncodeToString(s.Pub),
			Signer: s.ID, Sums: sums, Sig: base64.StdEncoding.EncodeToString(sig)}
		data, _ := json.MarshalIndent(v, "", " ")
		write(t, path, append(data, '\n'), 0o644)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v sigVector
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	raw, _ := base64.StdEncoding.DecodeString(v.Sig)
	if v.Sums != sums || v.Signer != s.ID || !bytes.Equal(raw, sig) {
		t.Fatalf("vector drifted (go test ./internal/update -update)")
	}
	if Verify([]Signer{signerOf(seedKey(100), "ru"), s}, []byte(v.Sums), raw) == nil {
		t.Fatal("Verify")
	}
	if Verify([]Signer{s}, []byte(v.Sums+" "), raw) != nil {
		t.Fatal("Verify edited")
	}
}

// TestUpdatePostgresCollector — комплект 0.1.30+: коллектор PostgreSQL в kit/<версия>/collector-pg, обёртка
// bin/dbtun-collect-pg; dbtun-prep, который его не знает, — отказ.
func TestUpdatePostgresCollector(t *testing.T) {
	e := newEnv(t, []string{"0.1.0"}, kitSpec{version: "0.2.0", pg: true})
	if _, err := Run(context.Background(), e.opts()); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(filepath.Join(e.prefix, "kit", "0.2.0", "collector-pg", "collect.sh")); err != nil ||
		st.Mode().Perm() != 0o755 {
		t.Fatalf("collector-pg: %v", err)
	}
	b, _ := os.ReadFile(filepath.Join(e.prefix, "bin", "dbtun-collect-pg"))
	if !strings.Contains(string(b), "'"+e.prefix+"/current/collector-pg/collect.sh'") {
		t.Fatalf("wrapper %s", b)
	}
	clean(t, e.prefix)

	e = newEnv(t, []string{"0.1.0"}, kitSpec{version: "0.2.0", pg: true, prepNoPG: true})
	if _, err := Run(context.Background(), e.opts()); err == nil || !strings.Contains(err.Error(), "postgres") {
		t.Fatalf("want a refusal, got %v", err)
	}
	clean(t, e.prefix)
}
