// Package namemap — карта «тело → настоящее имя» (pseudonymization.md, 6.1).
// Файл: магия, nonce 12 байт, AES-256-GCM(K_map) от JSON Lines, отсортированных по телу; key_id — в AAD.
package namemap

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const magic = "dbtun-map/1\n"

// Entry — запись карты. C — номер разрешённого совпадения тел (0 — совпадения не было).
type Entry struct {
	B         string            `json:"b"`
	NS        string            `json:"ns"`
	Forms     map[string]string `json:"forms"`
	Kinds     []string          `json:"kinds"`
	C         int               `json:"c,omitempty"`
	FirstSeen string            `json:"first_seen"`
}

// Map — записи по телу.
type Map struct {
	Entries map[string]*Entry
}

// New — пустая карта.
func New() *Map { return &Map{Entries: map[string]*Entry{}} }

// AddKind добавляет вид в запись, если его там нет.
func (e *Entry) AddKind(kind string) {
	for _, k := range e.Kinds {
		if k == kind {
			return
		}
	}
	e.Kinds = append(e.Kinds, kind)
	sort.Strings(e.Kinds)
}

// Encode — открытый текст карты: JSON Lines по возрастанию тела.
func (m *Map) Encode() []byte {
	bodies := make([]string, 0, len(m.Entries))
	for b := range m.Entries {
		bodies = append(bodies, b)
	}
	sort.Strings(bodies)
	var buf bytes.Buffer
	for _, b := range bodies {
		line, _ := json.Marshal(m.Entries[b])
		buf.Write(line)
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

// Decode разбирает открытый текст карты.
func Decode(data []byte) (*Map, error) {
	m := New()
	for i, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var e Entry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			return nil, fmt.Errorf("map line %d: %v", i+1, err)
		}
		if e.B == "" {
			return nil, fmt.Errorf("map line %d: empty body", i+1)
		}
		m.Entries[e.B] = &e
	}
	return m, nil
}

func gcm(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Load читает зашифрованную карту; если файла нет — пустая карта.
func Load(path string, key []byte, keyID string) (*Map, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return New(), nil
	}
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(data, []byte(magic)) || len(data) < len(magic)+12 {
		return nil, fmt.Errorf("%s: not a dbtun map", path)
	}
	aead, err := gcm(key)
	if err != nil {
		return nil, err
	}
	nonce := data[len(magic) : len(magic)+12]
	plain, err := aead.Open(nil, nonce, data[len(magic)+12:], []byte(magic+keyID))
	if err != nil {
		return nil, fmt.Errorf("%s: cannot decrypt (another key?)", path)
	}
	return Decode(plain)
}

// Save шифрует карту со свежим nonce и пишет атомарно: временный файл и переименование.
func (m *Map) Save(path string, key []byte, keyID string) error {
	aead, err := gcm(key)
	if err != nil {
		return err
	}
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	out := append([]byte(magic), nonce...)
	out = aead.Seal(out, nonce, m.Encode(), []byte(magic+keyID))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".map-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(out); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Merge сливает карту other в m. Конфликт — одно тело у разных имён: такие тела возвращаются, запись m не меняется.
func (m *Map) Merge(other *Map) (conflicts []string) {
	for b, e := range other.Entries {
		cur, ok := m.Entries[b]
		if !ok {
			cp := *e
			m.Entries[b] = &cp
			continue
		}
		if cur.NS != e.NS || cur.C != e.C || !sameForms(cur.Forms, e.Forms) {
			conflicts = append(conflicts, b)
			continue
		}
		for _, k := range e.Kinds {
			cur.AddKind(k)
		}
		for d, f := range e.Forms { // форма того же имени из другой СУБД (oracle, postgres)
			if _, ok := cur.Forms[d]; !ok {
				cur.Forms[d] = f
			}
		}
		if e.FirstSeen < cur.FirstSeen {
			cur.FirstSeen = e.FirstSeen
		}
	}
	sort.Strings(conflicts)
	return conflicts
}

func sameForms(a, b map[string]string) bool {
	for k, v := range a {
		if w, ok := b[k]; ok && w != v {
			return false
		}
	}
	return true
}
