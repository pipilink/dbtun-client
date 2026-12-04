package keys

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pipilink/dbtun/agent/internal/b32"
)

func testKey(t *testing.T) *Key {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = byte(i)
	}
	k, err := FromRaw(raw, "global")
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestB32RoundTrip(t *testing.T) {
	for _, n := range []int{1, 3, 5, 8, 32} {
		in := make([]byte, n)
		for i := range in {
			in[i] = byte(i*37 + 11)
		}
		out, err := b32.Decode(b32.Encode(in), n)
		if err != nil || string(out) != string(in) {
			t.Fatalf("n=%d: %v", n, err)
		}
	}
}

// Векторы закрепляют вывод ключей: если они изменились, все псевдонимы клиентов сменятся.
func TestDeriveVectors(t *testing.T) {
	k := testKey(t)
	if got := k.ID(); got != testKeyID {
		t.Errorf("key_id = %s, want %s", got, testKeyID)
	}
	if got := k.Phrase(); got != testPhrase {
		t.Errorf("phrase = %s, want %s", got, testPhrase)
	}
	if _, err := k.X25519(); err != nil {
		t.Fatal(err)
	}
}

func TestPhrase(t *testing.T) {
	k := testKey(t)
	p := k.Phrase()
	if len(strings.ReplaceAll(p, "-", "")) != 56 || strings.Count(p, "-") != 13 {
		t.Fatalf("phrase shape: %s", p)
	}
	k2, err := ParsePhrase(strings.ToLower(strings.ReplaceAll(p, "-", " ")), "ru")
	if err != nil || k2.Raw != k.Raw {
		t.Fatalf("round trip: %v", err)
	}
	bad := []byte(p)
	if bad[0] == '0' {
		bad[0] = '1'
	} else {
		bad[0] = '0'
	}
	if _, err := ParsePhrase(string(bad), "ru"); err == nil {
		t.Fatal("typo not detected")
	}
}

func TestSaveLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "c.key")
	k := testKey(t)
	if err := k.Save(path); err != nil {
		t.Fatal(err)
	}
	if err := k.Save(path); err == nil {
		t.Fatal("overwrote an existing key")
	}
	k2, err := Load(path)
	if err != nil || k2.Raw != k.Raw || k2.Region != "global" {
		t.Fatalf("load: %v", err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("loaded a world-readable key")
	}
}
