package region

import (
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"testing"
	"testing/fstest"

	"filippo.io/age"
)

func key(t *testing.T, name, reg, env string) []byte {
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	pub := make([]byte, 32)
	pub[0] = byte(len(name))
	k := Key{Format: Format, Name: name, Region: reg, Env: env, Age: id.Recipient().String(),
		Signer: Signer{ID: SignerID(pub), Public: base64.StdEncoding.EncodeToString(pub)}}
	data, _ := json.Marshal(k)
	return data
}

func TestParse(t *testing.T) {
	good := key(t, "ru-dev", "ru", "dev")
	if _, err := Parse(good, "dev"); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(good, "prod"); err == nil {
		t.Error("dev key accepted as prod")
	}
	var k map[string]any
	_ = json.Unmarshal(good, &k)
	for field, val := range map[string]any{"format": "x/1", "region": "eu", "name": "global-dev", "age": "age1bad",
		"signer": map[string]string{"id": "0000000000000000", "public": k["signer"].(map[string]any)["public"].(string)}} {
		bad := map[string]any{}
		for kk, vv := range k {
			bad[kk] = vv
		}
		bad[field] = val
		data, _ := json.Marshal(bad)
		if _, err := Parse(data, "dev"); err == nil {
			t.Errorf("%s=%v accepted", field, val)
		}
	}
}

func TestForProdOrDev(t *testing.T) {
	defer func(p, d fs.FS) { prodFS, devFS = p, d }(prodFS, devFS)
	prodFS = fstest.MapFS{"keys/prod/ru-2026.json": {Data: key(t, "ru-2026", "ru", "prod")}}
	devFS = nil
	if k, err := For("ru"); err != nil || k == nil || k.Name != "ru-2026" || k.Dev() {
		t.Fatalf("release ru: %v %v", k, err)
	}
	if k, _ := For("global"); k != nil {
		t.Fatalf("release build must have no dev key, got %s", k.Name)
	}
	// сборка devkeys: стенд шифрует на ключ разработки, даже если боевой выпущен; нет ключа разработки — боевой
	devFS = fstest.MapFS{"keys/dev/ru-dev.json": {Data: key(t, "ru-dev", "ru", "dev")}}
	if k, _ := For("ru"); k == nil || k.Name != "ru-dev" || !k.Dev() {
		t.Fatalf("devkeys ru: %v", k)
	}
	devFS = fstest.MapFS{"keys/dev/global-dev.json": {Data: key(t, "global-dev", "global", "dev")}}
	if k, _ := For("ru"); k == nil || k.Name != "ru-2026" {
		t.Fatalf("devkeys ru without dev key: %v", k)
	}
	if k, _ := For("global"); k == nil || k.Name != "global-dev" {
		t.Fatalf("devkeys global: %v", k)
	}
}

// Ключи разработки в репозитории — валидные и только разработки.
func TestRepoDevKeys(t *testing.T) {
	ks, err := load(fstest.MapFS{}, ".", "dev")
	if err != nil || len(ks) != 0 {
		t.Fatal(err)
	}
	for _, n := range []string{"ru-dev", "global-dev"} {
		data, err := readRepo("keys/dev/" + n + ".json")
		if err != nil {
			t.Fatal(err)
		}
		k, err := Parse(data, "dev")
		if err != nil || k.Name != n {
			t.Fatalf("%s: %v", n, err)
		}
	}
	prod, err := load(prodEmbed, "keys/prod", "prod")
	if err != nil {
		t.Fatal(err)
	}
	regions := map[string]bool{}
	for _, k := range prod {
		if k.Dev() || k.Env != "prod" {
			t.Fatalf("%s: not a prod key", k.Name)
		}
		regions[k.Region] = true
	}
	for _, r := range []string{"ru", "global"} {
		if !regions[r] {
			t.Fatalf("no prod key for region %s", r)
		}
	}
}
