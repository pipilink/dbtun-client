// Package reveal — раскрытие псевдонимов в карточке изменения на стороне клиента (pseudonymization.md, 6.3).
//
// Сервис выдаёт файл карточки dbtun-card/1: скрипты с псевдонимами, подписанные Ed25519 ключом региона.
// Раскрытие проверяет подпись, key_id клиента и хеш скриптов, подставляет настоящие имена по карте (тело каждого
// псевдонима пересчитывается HMAC от имени на ключе) и проверяет, что имя безопасно для своего места в скрипте и
// что псевдонимов не осталось. Раскрытие только заменяет токены — больше в тексте ничего не меняется.
package reveal

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

const (
	Format    = "dbtun-card/1"
	PubFormat = "dbtun-signer/1"
	domain    = Format + "\n"
)

// Refusal — раскрытие остановлено: ничего не записано.
type Refusal struct{ Reasons []string }

func (r *Refusal) Error() string { return "refused:\n  - " + strings.Join(r.Reasons, "\n  - ") }

func refuse(format string, a ...any) error {
	return &Refusal{Reasons: []string{fmt.Sprintf(format, a...)}}
}

// IsRefusal — ошибка означает отказ (код выхода 1), а не сбой.
func IsRefusal(err error) bool {
	var r *Refusal
	return errors.As(err, &r)
}

// Signer — открытый ключ подписи карточек региона.
type Signer struct {
	ID     string
	Region string
	Pub    ed25519.PublicKey
}

// Pinned — ключи подписи регионов, закреплённые в выпуске. Пока ключи регионов не опубликованы, список пуст:
// доверенный ключ передаётся флагом --trust (стенд, разработка).
var Pinned []Signer

// SignerID — первые 8 байт SHA-256 открытого ключа в hex.
func SignerID(pub []byte) string {
	s := sha256.Sum256(pub)
	return hex.EncodeToString(s[:8])
}

type signerFile struct {
	Format string `json:"format"`
	Region string `json:"region"`
	ID     string `json:"id"`
	Public string `json:"public"`
}

// ParseSigner разбирает файл открытого ключа dbtun-signer/1 и сверяет id с ключом.
func ParseSigner(data []byte) (*Signer, error) {
	var f signerFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("signer: %v", err)
	}
	if f.Format != PubFormat {
		return nil, fmt.Errorf("signer: unknown format %q", f.Format)
	}
	if f.Region != "ru" && f.Region != "global" {
		return nil, fmt.Errorf("signer: unknown region %q", f.Region)
	}
	pub, err := base64.StdEncoding.DecodeString(f.Public)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return nil, errors.New("signer: bad public key")
	}
	if f.ID != SignerID(pub) {
		return nil, fmt.Errorf("signer: id %s does not match the key (%s)", f.ID, SignerID(pub))
	}
	return &Signer{ID: f.ID, Region: f.Region, Pub: pub}, nil
}

// LoadSigner читает файл открытого ключа.
func LoadSigner(path string) (*Signer, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s, err := ParseSigner(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	return s, nil
}

// File — подписанный файл карточки.
type File struct {
	Format  string `json:"format"`
	Region  string `json:"region"`
	Signer  string `json:"signer"`
	Payload string `json:"payload"`
	Sig     string `json:"sig"`
}

// Scripts — тексты скриптов карточки.
type Scripts struct {
	Check    string `json:"check"`
	Apply    string `json:"apply"`
	Rollback string `json:"rollback"`
}

// Card — содержимое файла карточки (payload).
type Card struct {
	Format   string `json:"format"`
	Card     string `json:"card"`
	Template string `json:"template"`
	Title    string `json:"title"`
	Approval string `json:"approval"`
	Finding  struct {
		Key   string `json:"key"`
		Rule  string `json:"rule"`
		Title string `json:"title"`
	} `json:"finding"`
	Client struct {
		KeyID  string `json:"key_id"`
		Region string `json:"region"`
	} `json:"client"`
	Snapshot struct {
		ID    string `json:"id,omitempty"` // снимок в сервисе (файлы карточек с 30.11.2026) — для отметки применения
		RunID string `json:"run_id"`
		Prep  string `json:"prep"`
	} `json:"snapshot"`
	Target struct {
		DBMS    string `json:"dbms"`
		Version string `json:"version"`
		Edition string `json:"edition"`
		CDB     bool   `json:"cdb"`
		DBID    string `json:"dbid"`
		DBName  string `json:"db_name"`
		// Oracle: контейнер сеанса снимка (псевдоним D_ PDB или CDB$ROOT; с 30.11.2026) — строка apply.conf для run
		Container string `json:"container,omitempty"`
		// PostgreSQL: база, в которой выполняется скрипт (псевдоним D_ или встроенное имя) — для команды psql
		Database string `json:"database,omitempty"`
	} `json:"target"`
	Window   string    `json:"window"`
	Steps    []string  `json:"steps"`
	Warnings []string  `json:"warnings"`
	Scripts  Scripts   `json:"scripts"`
	SHA256   string    `json:"sha256"`
	Approved *Approval `json:"approved"`
	IssuedAt string    `json:"issued_at"`
}

// Approval — одобрение карточки в сервисе: хеш скриптов, время, откуда (web, cli); ClientSig — подпись одобрения
// ключом клиента в браузере (для автоприменения, approve.go).
type Approval struct {
	SHA256     string     `json:"sha256"`
	ApprovedAt string     `json:"approved_at"`
	By         string     `json:"by"`
	ClientSig  *ClientSig `json:"client_sig,omitempty"`
}

// ScriptHash — хеш, к которому привязано одобрение: sha256(apply + "\n-- rollback --\n" + rollback), как в сервисе.
func ScriptHash(apply, rollback string) string {
	s := sha256.Sum256([]byte(apply + "\n-- rollback --\n" + rollback))
	return hex.EncodeToString(s[:])
}

// Open проверяет формат и подпись файла карточки доверенным ключом и возвращает содержимое.
func Open(data []byte, trusted []Signer) (*Card, *Signer, error) {
	var f File
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, nil, refuse("not a card file: %v", err)
	}
	if f.Format != Format {
		return nil, nil, refuse("unknown card format %q (want %s)", f.Format, Format)
	}
	if f.Sig == "" {
		return nil, nil, refuse("the card is not signed")
	}
	var signer *Signer
	ids := make([]string, 0, len(trusted))
	for i := range trusted {
		ids = append(ids, trusted[i].ID)
		if trusted[i].ID == f.Signer {
			signer = &trusted[i]
		}
	}
	if signer == nil {
		if len(ids) == 0 {
			return nil, nil, refuse("card signed by %s; no trusted signing key (pass --trust FILE)", f.Signer)
		}
		return nil, nil, refuse("card signed by an unknown key %s (trusted: %s)", f.Signer, strings.Join(ids, ", "))
	}
	if signer.Region != f.Region {
		return nil, nil, refuse("card region %q, signing key region %q", f.Region, signer.Region)
	}
	sig, err := base64.StdEncoding.DecodeString(f.Sig)
	if err != nil || !ed25519.Verify(signer.Pub, []byte(domain+f.Payload), sig) {
		return nil, nil, refuse("signature check failed: the card was changed after signing or signed by another key")
	}
	var c Card
	if err := json.Unmarshal([]byte(f.Payload), &c); err != nil {
		return nil, nil, refuse("card payload: %v", err)
	}
	if c.Format != Format {
		return nil, nil, refuse("card payload format %q", c.Format)
	}
	return &c, signer, nil
}
