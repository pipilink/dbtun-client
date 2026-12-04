package prep

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"

	"github.com/pipilink/dbtun/agent/internal/region"
)

var updateAge = flag.Bool("update-age", false, "rewrite agent/testdata/age (age samples for the service)")

const ageData = "../../testdata/age"

// testRegion — ключ региона с тестовой identity из testdata/age (тестовая, не секрет).
func testRegion(t *testing.T) (*region.Key, *age.X25519Identity) {
	raw, err := os.ReadFile(filepath.Join(ageData, "identity.txt"))
	if err != nil {
		t.Fatal(err)
	}
	ids, err := age.ParseIdentities(bytes.NewReader(raw))
	if err != nil || len(ids) != 1 {
		t.Fatalf("identity: %v", err)
	}
	id := ids[0].(*age.X25519Identity)
	pub := bytes.Repeat([]byte{7}, 32)
	data, _ := json.Marshal(region.Key{Format: region.Format, Name: "ru-test", Region: "ru", Env: "dev",
		Age: id.Recipient().String(), Signer: region.Signer{ID: region.SignerID(pub),
			Public: base64.StdEncoding.EncodeToString(pub)}})
	k, err := region.Parse(data, "dev")
	if err != nil {
		t.Fatal(err)
	}
	return k, id
}

func decrypt(t *testing.T, path string, id age.Identity) []byte {
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := age.Decrypt(f, id)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPackEncrypted(t *testing.T) {
	k, id := testRegion(t)
	dir := t.TempDir()
	run := writeRun(t, dir, nil)
	rep, err := Pack(Options{RunDir: run, OutDir: filepath.Join(dir, "out"), Key: testKey(t),
		MapPath: filepath.Join(dir, "m"), Today: "2026-11-09", Version: "test", Encrypt: k})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Encrypted != strings.TrimSuffix(rep.Archive, ".tar.gz")+".age" {
		t.Fatalf("encrypted path %q", rep.Encrypted)
	}
	plain, _ := os.ReadFile(rep.Archive)
	if !bytes.Equal(decrypt(t, rep.Encrypted, id), plain) {
		t.Fatal(".age does not decrypt to the open copy")
	}
	man := readManifest(t, rep.Archive)
	prep := man["prep"].(map[string]any)
	enc, _ := prep["encryption"].(map[string]any)
	if prep["encrypted"] != true || enc["format"] != "age" || enc["region_key"] != "ru-test" || enc["env"] != "dev" ||
		enc["recipient"] != k.Age {
		t.Fatalf("prep: %v", prep)
	}
	report, _ := os.ReadFile(filepath.Join(filepath.Dir(rep.Archive), "report.txt"))
	if !strings.Contains(string(report), "encrypted: dbtun-") || !strings.Contains(string(report), "region key ru-test") ||
		strings.Contains(string(report), "not encrypted") {
		t.Fatalf("report.txt: %s", report)
	}
	other, _ := age.GenerateX25519Identity() // чужой ключ архив не откроет
	f, _ := os.Open(rep.Encrypted)
	defer f.Close()
	if _, err := age.Decrypt(f, other); err == nil {
		t.Fatal("decrypted with another identity")
	}
}

func readManifest(t *testing.T, archive string) map[string]any {
	for name, data := range readArchive(t, archive) {
		if strings.HasSuffix(name, "/manifest.json") {
			var m map[string]any
			if err := json.Unmarshal([]byte(data), &m); err != nil {
				t.Fatal(err)
			}
			return m
		}
	}
	t.Fatal("no manifest")
	return nil
}

// sample — открытый текст образца: детерминированные байты, их же строит тест сервиса (backend/tests/test_age.py).
func sample(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte((i*31 + 7) % 251)
	}
	return b
}

// Образцы age для сервиса на Python: шифрует эталонная реализация (filippo.io/age), расшифровывает сервис.
// Размеры: пустой, ровно один кусок 64 КиБ, несколько кусков с неполным последним.
func TestAgeSamples(t *testing.T) {
	k, id := testRegion(t)
	for _, n := range []int{0, 65536, 140000} {
		p := filepath.Join(ageData, fmt.Sprintf("sample-%d.age", n))
		if *updateAge {
			var buf bytes.Buffer
			w, err := age.Encrypt(&buf, k.Recipient())
			if err != nil {
				t.Fatal(err)
			}
			_, _ = w.Write(sample(n))
			_ = w.Close()
			if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if !bytes.Equal(decrypt(t, p, id), sample(n)) {
			t.Fatalf("%s: wrong plaintext", p)
		}
	}
}
