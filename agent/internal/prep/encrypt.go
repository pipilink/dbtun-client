package prep

import (
	"fmt"
	"io"
	"os"

	"filippo.io/age"

	"github.com/pipilink/dbtun/agent/internal/region"
)

// encryptFile — архив в формате age на получателя региона (pseudonymization.md, 5.1): X25519, ChaCha20-Poly1305,
// потоковый. Открытая копия .tar.gz остаётся у клиента — ровно то, что зашифровано.
func encryptFile(src, dst string, k *region.Key) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	w, err := age.Encrypt(out, k.Recipient())
	if err != nil {
		out.Close()
		return fmt.Errorf("age: %v", err)
	}
	if _, err := io.Copy(w, in); err != nil {
		out.Close()
		return err
	}
	if err := w.Close(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
