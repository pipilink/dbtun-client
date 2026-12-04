// Package sealed — формат «сервис → клиент» dbtun-sealed/1 (pseudonymization.md, 2.1 и 14): отчёты, карточки и
// файлы карточек, зашифрованные на открытый ключ клиента X25519 (K_x25519 из ключа клиента).
//
//	"dbtun-sealed/1\n" | fp (8 байт: sha256(открытый ключ получателя)[0:8]) | eph (32) | nonce (12) | AES-256-GCM
//	ключ = HKDF-SHA256(X25519(eph, получатель), соль = eph ‖ получатель, info "dbtun-sealed/1"), AAD = всё до nonce
//
// Только примитивы WebCrypto: браузер расшифровывает тем же способом, что и dbtun-prep.
package sealed

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
)

const Magic = "dbtun-sealed/1\n"

const head = len(Magic) + 8 + 32

// Is — данные в формате dbtun-sealed/1.
func Is(b []byte) bool { return bytes.HasPrefix(b, []byte(Magic)) }

// Fingerprint — первые 8 байт sha256 открытого ключа.
func Fingerprint(pub []byte) []byte {
	s := sha256.Sum256(pub)
	return s[:8]
}

func key(shared, eph, to []byte) ([]byte, error) {
	if bytes.Equal(shared, make([]byte, 32)) {
		return nil, errors.New("sealed: weak ephemeral key")
	}
	return hkdf.Key(sha256.New, shared, append(append([]byte{}, eph...), to...), Magic[:len(Magic)-1], 32)
}

func gcm(k []byte) (cipher.AEAD, error) {
	b, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

// Seal шифрует на открытый ключ X25519 (для тестов и инструментов; шифрует сервис).
func Seal(to []byte, plain []byte) ([]byte, error) {
	pub, err := ecdh.X25519().NewPublicKey(to)
	if err != nil {
		return nil, err
	}
	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	shared, err := eph.ECDH(pub)
	if err != nil {
		return nil, err
	}
	ep := eph.PublicKey().Bytes()
	k, err := key(shared, ep, to)
	if err != nil {
		return nil, err
	}
	a, err := gcm(k)
	if err != nil {
		return nil, err
	}
	out := append([]byte(Magic), Fingerprint(to)...)
	out = append(out, ep...)
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	aad := append([]byte{}, out...)
	out = append(out, nonce...)
	return a.Seal(out, nonce, plain, aad), nil
}

// Open расшифровывает своим закрытым ключом. Не тот ключ, изменённые или оборванные данные — ошибка.
func Open(priv *ecdh.PrivateKey, b []byte) ([]byte, error) {
	if !Is(b) || len(b) < head+12+16 {
		return nil, errors.New("not a dbtun-sealed/1 file")
	}
	me := priv.PublicKey().Bytes()
	if !bytes.Equal(b[len(Magic):len(Magic)+8], Fingerprint(me)) {
		return nil, fmt.Errorf("sealed for another client key (fingerprint %x, local %x)", b[len(Magic):len(Magic)+8],
			Fingerprint(me))
	}
	ep := b[len(Magic)+8 : head]
	epk, err := ecdh.X25519().NewPublicKey(ep)
	if err != nil {
		return nil, err
	}
	shared, err := priv.ECDH(epk)
	if err != nil {
		return nil, err
	}
	k, err := key(shared, ep, me)
	if err != nil {
		return nil, err
	}
	a, err := gcm(k)
	if err != nil {
		return nil, err
	}
	plain, err := a.Open(nil, b[head:head+12], b[head+12:], b[:head])
	if err != nil {
		return nil, errors.New("sealed data was changed or truncated")
	}
	return plain, nil
}
