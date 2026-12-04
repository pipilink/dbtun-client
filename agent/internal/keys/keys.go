// Package keys — ключ клиента K и ключи, выведенные из него через HKDF (pseudonymization.md, раздел 2).
package keys

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pipilink/dbtun/agent/internal/b32"
)

const (
	fileFormat = "dbtun-key/1"
	salt       = "dbtun"
)

// Key — 32 случайных байта и регион, для которого ключ создан.
type Key struct {
	Raw     [32]byte
	Region  string
	Created string
}

type keyFile struct {
	Format  string `json:"format"`
	Region  string `json:"region"`
	Created string `json:"created"`
	Key     string `json:"key"`
}

// ValidRegion — ru или global.
func ValidRegion(r string) bool { return r == "ru" || r == "global" }

// Generate создаёт новый ключ.
func Generate(region string) (*Key, error) {
	if !ValidRegion(region) {
		return nil, fmt.Errorf("unknown region %q (ru|global)", region)
	}
	k := &Key{Region: region, Created: time.Now().UTC().Format("2006-01-02")}
	if _, err := rand.Read(k.Raw[:]); err != nil {
		return nil, err
	}
	return k, nil
}

// FromRaw — ключ из известных байт (тесты, восстановление).
func FromRaw(raw []byte, region string) (*Key, error) {
	if len(raw) != 32 {
		return nil, errors.New("key must be 32 bytes")
	}
	k := &Key{Region: region, Created: time.Now().UTC().Format("2006-01-02")}
	copy(k.Raw[:], raw)
	return k, nil
}

// Derive — HKDF-SHA256(K, соль "dbtun", info).
func (k *Key) Derive(info string, n int) []byte {
	out, err := hkdf.Key(sha256.New, k.Raw[:], []byte(salt), info, n)
	if err != nil {
		panic(err) // n ≤ 255·32, ошибка невозможна
	}
	return out
}

// Pseud — ключ HMAC для тел псевдонимов.
func (k *Key) Pseud() []byte { return k.Derive("v1/pseud", 32) }

// MapKey — ключ AES-256-GCM для карты имён.
func (k *Key) MapKey() []byte { return k.Derive("v1/map", 32) }

// X25519 — пара для шифрования «сервис → клиент».
func (k *Key) X25519() (*ecdh.PrivateKey, error) {
	return ecdh.X25519().NewPrivateKey(k.Derive("v1/x25519", 32))
}

// ClientPub — открытый ключ X25519 клиента в base64: на него сервис шифрует отчёты и карточки (dbtun-sealed/1).
func (k *Key) ClientPub() string {
	priv, err := k.X25519()
	if err != nil {
		panic(err) // 32 байта HKDF — всегда допустимый ключ X25519
	}
	return base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes())
}

// Approve — ключ подписи одобрения карточки (Ed25519 из HKDF "v1/approve"): браузер клиента подписывает им
// одобрение для автоприменения, dbtun-prep apply проверяет тем же выводом — сервис подделать подпись не может.
func (k *Key) Approve() ed25519.PrivateKey { return ed25519.NewKeyFromSeed(k.Derive("v1/approve", 32)) }

// ID — key_id: первые 8 байт HKDF(info "v1/key-id") в hex. По нему сервис узнаёт ключ архива.
func (k *Key) ID() string { return hex.EncodeToString(k.Derive("v1/key-id", 8)) }

// Phrase — фраза восстановления: 52 знака base32 Crockford группами по 4 и группа контрольной суммы
// (первые 20 бит SHA-256 ключа).
func (k *Key) Phrase() string {
	body := b32.Encode(k.Raw[:])
	sum := sha256.Sum256(k.Raw[:])
	check := b32.Encode(sum[:3])[:4]
	var groups []string
	for i := 0; i < len(body); i += 4 {
		groups = append(groups, body[i:i+4])
	}
	return strings.Join(append(groups, check), "-")
}

// ParsePhrase восстанавливает ключ из фразы; пробелы и дефисы игнорируются.
func ParsePhrase(phrase, region string) (*Key, error) {
	s := strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, phrase)
	if len(s) != 56 {
		return nil, fmt.Errorf("phrase must have 56 characters without separators, got %d", len(s))
	}
	raw, err := b32.Decode(s[:52], 32)
	if err != nil {
		return nil, fmt.Errorf("phrase: %v", err)
	}
	k, _ := FromRaw(raw, region)
	want := k.Phrase()
	if !strings.EqualFold(strings.ReplaceAll(want, "-", "")[52:], normCheck(s[52:])) {
		return nil, errors.New("phrase checksum mismatch: check for typos")
	}
	return k, nil
}

func normCheck(s string) string {
	return strings.NewReplacer("O", "0", "o", "0", "I", "1", "i", "1", "L", "1", "l", "1").Replace(s)
}

// DefaultPath — ~/.dbtun/client.key.
func DefaultPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ".dbtun/client.key"
	}
	return filepath.Join(home, ".dbtun", "client.key")
}

// Save пишет файл ключа с правами 0600; существующий файл не перезаписывается.
func (k *Key) Save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(keyFile{
		Format: fileFormat, Region: k.Region, Created: k.Created,
		Key: base64.StdEncoding.EncodeToString(k.Raw[:]),
	}, "", "  ")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%s already exists: refusing to overwrite a key", path)
		}
		return err
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Load читает файл ключа. Файл, доступный группе или всем, — ошибка.
func Load(path string) (*Key, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s: permissions %o, must be 0600", path, st.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var kf keyFile
	if err := json.Unmarshal(data, &kf); err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	if kf.Format != fileFormat {
		return nil, fmt.Errorf("%s: unknown format %q", path, kf.Format)
	}
	raw, err := base64.StdEncoding.DecodeString(kf.Key)
	if err != nil || len(raw) != 32 {
		return nil, fmt.Errorf("%s: bad key", path)
	}
	k, _ := FromRaw(raw, kf.Region)
	k.Created = kf.Created
	return k, nil
}
