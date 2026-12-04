// Package tlsroots — корни для https к сервису: корни системы плюс ISRG Root X1 и X2 (Let's Encrypt), встроенные в
// dbtun-prep. На серверах со старым набором корней (SLES 11, RHEL 6 без обновлений ca-certificates) корней Let's
// Encrypt нет, и send, pull, update отказали бы с «certificate signed by unknown authority». Корни системы (и
// SSL_CERT_FILE, SSL_CERT_DIR) остаются — прокси с перехватом TLS работает, как раньше. TLS — свой, Go: OpenSSL
// сервера (на SLES 11 — 0.9.8, только TLS 1.0) не участвует.
package tlsroots

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"encoding/hex"
	"encoding/pem"
	"fmt"
)

//go:embed isrg-root-x1.pem
var rootX1 []byte

//go:embed isrg-root-x2.pem
var rootX2 []byte

// Fingerprints — SHA-256 встроенных корней (DER), как их публикует Let's Encrypt; тест сверяет файлы с ними.
var Fingerprints = map[string]string{
	"ISRG Root X1": "96bcec06264976f37460779acf28c5a7cfe8a3c0aae11a8ffcee05c0bddf08c6",
	"ISRG Root X2": "69729b8e15a86efc177a57afb7171dfc64add28c2fca8cf1507e34453ccb1470",
}

// Embedded — встроенные корни.
func Embedded() ([]*x509.Certificate, error) {
	var out []*x509.Certificate
	for _, p := range [][]byte{rootX1, rootX2} {
		b, _ := pem.Decode(p)
		if b == nil || b.Type != "CERTIFICATE" {
			return nil, fmt.Errorf("tlsroots: bad embedded PEM")
		}
		c, err := x509.ParseCertificate(b.Bytes)
		if err != nil {
			return nil, fmt.Errorf("tlsroots: %w", err)
		}
		sum := sha256.Sum256(c.Raw)
		if want, ok := Fingerprints[c.Subject.CommonName]; !ok || want != hex.EncodeToString(sum[:]) {
			return nil, fmt.Errorf("tlsroots: %q does not match its fingerprint", c.Subject.CommonName)
		}
		out = append(out, c)
	}
	return out, nil
}

// Pool — корни системы и встроенные.
func Pool() *x509.CertPool {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if cs, err := Embedded(); err == nil {
		for _, c := range cs {
			pool.AddCert(c)
		}
	}
	return pool
}

// Config — TLS 1.2 и новее с корнями Pool.
func Config() *tls.Config {
	return &tls.Config{RootCAs: Pool(), MinVersion: tls.VersionTLS12}
}
