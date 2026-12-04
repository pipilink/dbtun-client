package tlsroots

import (
	"crypto/tls"
	"testing"
	"time"
)

func TestEmbedded(t *testing.T) {
	cs, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 2 {
		t.Fatalf("roots: %d", len(cs))
	}
	seen := map[string]bool{}
	for _, c := range cs {
		seen[c.Subject.CommonName] = true
		if !c.IsCA || c.Subject.String() != c.Issuer.String() {
			t.Errorf("%s: not a self-signed CA", c.Subject)
		}
		if err := c.CheckSignatureFrom(c); err != nil {
			t.Errorf("%s: %v", c.Subject, err)
		}
		if time.Now().After(c.NotAfter) {
			t.Errorf("%s: expired %s", c.Subject, c.NotAfter)
		}
	}
	for name := range Fingerprints {
		if !seen[name] {
			t.Errorf("%s: not embedded", name)
		}
	}
}

func TestConfig(t *testing.T) {
	c := Config()
	if c.RootCAs == nil || c.MinVersion != tls.VersionTLS12 {
		t.Fatalf("config: %+v", c)
	}
}
