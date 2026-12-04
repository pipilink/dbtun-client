package sealed

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"

	"github.com/pipilink/dbtun/agent/internal/keys"
)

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

func TestRoundtripAndRefusals(t *testing.T) {
	k := testKey(t)
	priv, _ := k.X25519()
	pub := priv.PublicKey().Bytes()
	blob, err := Seal(pub, []byte("отчёт"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := Open(priv, blob)
	if err != nil || string(got) != "отчёт" {
		t.Fatalf("%q %v", got, err)
	}
	other, _ := keys.FromRaw(make([]byte, 32), "ru")
	op, _ := other.X25519()
	if _, err := Open(op, blob); err == nil {
		t.Error("opened with another key")
	}
	bad := bytes.Clone(blob)
	bad[len(bad)-1] ^= 1
	if _, err := Open(priv, bad); err == nil {
		t.Error("tampered data accepted")
	}
	if _, err := Open(priv, blob[:40]); err == nil {
		t.Error("truncated data accepted")
	}
}

// Образец, зашифрованный сервисом на Python (backend/tests/test_sealed.py): тот же открытый ключ клиента и текст.
func TestServiceSample(t *testing.T) {
	data, err := os.ReadFile("../../testdata/reveal/sealed.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx struct {
		ClientPub string `json:"client_pub"`
		Plain     string `json:"plain"`
		Sealed    string `json:"sealed"`
	}
	if err := json.Unmarshal(data, &fx); err != nil {
		t.Fatal(err)
	}
	k := testKey(t)
	if k.ClientPub() != fx.ClientPub {
		t.Fatalf("client_pub %s, service %s", k.ClientPub(), fx.ClientPub)
	}
	blob, _ := base64.StdEncoding.DecodeString(fx.Sealed)
	priv, _ := k.X25519()
	got, err := Open(priv, blob)
	if err != nil || string(got) != fx.Plain {
		t.Fatalf("%q %v", got, err)
	}
}
