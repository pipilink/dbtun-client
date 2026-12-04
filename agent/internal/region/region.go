// Package region — открытые ключи регионов, закреплённые в выпуске dbtun-prep (pseudonymization.md, 5.1 и 12):
// получатель age (X25519), на которого шифруется архив, и ключ подписи карточек сервиса (Ed25519).
//
// Боевые ключи (keys/prod) встраиваются всегда. Ключи разработки (keys/dev) — только в сборку с тегом devkeys:
// выпуск для клиента их не знает, поэтому не раскроет карточку, подписанную ключом разработки, и не зашифрует на
// него архив.
package region

import (
	"crypto/ed25519"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"

	"filippo.io/age"
)

const Format = "dbtun-region/1"

//go:embed keys/prod
var prodEmbed embed.FS

// prodFS — боевые ключи (тест подменяет).
var prodFS fs.FS = prodEmbed

// devFS — ключи разработки; задаётся в keys_dev.go только при сборке с тегом devkeys.
var devFS fs.FS

var reName = regexp.MustCompile(`^[a-z]+-[a-z0-9-]{1,32}$`)

// Signer — открытый ключ подписи карточек.
type Signer struct {
	ID     string `json:"id"`
	Public string `json:"public"`
}

// Key — открытый ключ региона.
type Key struct {
	Format string `json:"format"`
	Name   string `json:"name"`   // ru-dev, ru-2026 …
	Region string `json:"region"` // ru | global
	Env    string `json:"env"`    // dev | prod
	Age    string `json:"age"`    // age1… — получатель для архивов
	Signer Signer `json:"signer"`

	recipient *age.X25519Recipient
	pub       ed25519.PublicKey
}

// Recipient — получатель age.
func (k *Key) Recipient() *age.X25519Recipient { return k.recipient }

// SignerKey — открытый ключ подписи.
func (k *Key) SignerKey() ed25519.PublicKey { return k.pub }

// Dev — ключ разработки.
func (k *Key) Dev() bool { return k.Env == "dev" }

// SignerID — первые 8 байт SHA-256 открытого ключа подписи в hex (как в сервисе и reveal).
func SignerID(pub []byte) string {
	s := sha256.Sum256(pub)
	return hex.EncodeToString(s[:8])
}

// Parse разбирает и проверяет открытый ключ региона.
func Parse(data []byte, env string) (*Key, error) {
	var k Key
	if err := json.Unmarshal(data, &k); err != nil {
		return nil, err
	}
	if k.Format != Format {
		return nil, fmt.Errorf("unknown format %q", k.Format)
	}
	if k.Region != "ru" && k.Region != "global" {
		return nil, fmt.Errorf("unknown region %q", k.Region)
	}
	if k.Env != env {
		return nil, fmt.Errorf("%s: env %q, expected %q", k.Name, k.Env, env)
	}
	if !reName.MatchString(k.Name) || !strings.HasPrefix(k.Name, k.Region+"-") {
		return nil, fmt.Errorf("bad key name %q", k.Name)
	}
	r, err := age.ParseX25519Recipient(k.Age)
	if err != nil {
		return nil, fmt.Errorf("%s: age recipient: %v", k.Name, err)
	}
	pub, err := base64.StdEncoding.DecodeString(k.Signer.Public)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%s: bad signer key", k.Name)
	}
	if SignerID(pub) != k.Signer.ID {
		return nil, fmt.Errorf("%s: signer id does not match the key", k.Name)
	}
	k.recipient, k.pub = r, pub
	return &k, nil
}

func load(fsys fs.FS, dir, env string) ([]*Key, error) {
	if fsys == nil {
		return nil, nil
	}
	ents, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	var out []*Key
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := fs.ReadFile(fsys, path.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		k, err := Parse(data, env)
		if err != nil {
			return nil, fmt.Errorf("region key %s: %v", e.Name(), err)
		}
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// All — боевые ключи, затем ключи разработки (если сборка с devkeys).
func All() ([]*Key, error) {
	prod, err := load(prodFS, "keys/prod", "prod")
	if err != nil {
		return nil, err
	}
	dev, err := load(devFS, "keys/dev", "dev")
	if err != nil {
		return nil, err
	}
	return append(prod, dev...), nil
}

// DevBuild — в сборке есть ключи разработки.
func DevBuild() bool { return devFS != nil }

// For — ключ для шифрования архива региона: в выпуске — боевой; в сборке devkeys (стенд, сервис разработки) —
// ключ разработки, иначе архив стенда уйдёт на боевой ключ и сервис разработки его не прочтёт; нет ключа своего
// вида — другой. nil — ключа региона в этой сборке нет.
func For(region string) (*Key, error) {
	all, err := All()
	if err != nil {
		return nil, err
	}
	var prod, dev *Key
	for _, k := range all {
		switch {
		case k.Region != region:
		case k.Dev() && dev == nil:
			dev = k
		case !k.Dev() && prod == nil:
			prod = k
		}
	}
	if DevBuild() && dev != nil || prod == nil {
		return dev, nil
	}
	return prod, nil
}
