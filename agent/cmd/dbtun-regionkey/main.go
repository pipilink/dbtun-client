// dbtun-regionkey — ключи региона для оператора сервиса (не для клиента): получатель age для архивов и ключ подписи
// карточек. Закрытые части пишутся в --out (права 0600, вне репозитория), открытая — dbtun-region/1 в --public
// (для keys/dev или keys/prod пакета region).
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"filippo.io/age"

	"github.com/pipilink/dbtun/agent/internal/region"
)

const usage = `dbtun-regionkey new --region ru|global --env dev|prod --out DIR --public DIR [--name NAME]

  DIR/<name>.age.key   identity age (AGE-SECRET-KEY-1…) — расшифровка архивов в сервисе региона (DBTUN_ARCHIVE_KEY)
  DIR/<name>.sign.key  ключ подписи карточек dbtun-sign-key/1 (DBTUN_CARD_SIGN_KEY)
  PUBLIC/<name>.json   открытая часть dbtun-region/1 — в agent/internal/region/keys/<env>/
`

func main() {
	if len(os.Args) < 2 || os.Args[1] != "new" {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	fs := flag.NewFlagSet("new", flag.ExitOnError)
	reg := fs.String("region", "", "ru | global")
	env := fs.String("env", "", "dev | prod")
	out := fs.String("out", "", "directory for private keys")
	pub := fs.String("public", "", "directory for the public key")
	name := fs.String("name", "", "key name (default <region>-<env>)")
	_ = fs.Parse(os.Args[2:])
	if err := run(*reg, *env, *out, *pub, *name); err != nil {
		fmt.Fprintln(os.Stderr, "dbtun-regionkey:", err)
		os.Exit(1)
	}
}

func writeNew(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%s already exists: refusing to overwrite a key", path)
		}
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func run(reg, env, out, pub, name string) error {
	if reg != "ru" && reg != "global" {
		return fmt.Errorf("--region ru|global")
	}
	if env != "dev" && env != "prod" {
		return fmt.Errorf("--env dev|prod")
	}
	if out == "" || pub == "" {
		return fmt.Errorf("--out and --public are required")
	}
	if name == "" {
		name = reg + "-" + env
	}
	id, err := age.GenerateX25519Identity()
	if err != nil {
		return err
	}
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return err
	}
	spub := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	now := time.Now().UTC()
	k := region.Key{Format: region.Format, Name: name, Region: reg, Env: env, Age: id.Recipient().String(),
		Signer: region.Signer{ID: region.SignerID(spub), Public: base64.StdEncoding.EncodeToString(spub)}}
	pj, _ := json.MarshalIndent(k, "", "  ")
	if _, err := region.Parse(pj, env); err != nil {
		return err
	}
	sk, _ := json.MarshalIndent(map[string]string{"format": "dbtun-sign-key/1", "region": reg, "env": env,
		"name": name, "created": now.Format("2006-01-02"), "seed": base64.StdEncoding.EncodeToString(seed)}, "", "  ")
	ak := fmt.Sprintf("# dbtun region key %s (%s)\n# created: %s\n# public key: %s\n%s\n", name, env,
		now.Format(time.RFC3339), id.Recipient(), id)
	if err := os.MkdirAll(out, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(pub, 0o755); err != nil {
		return err
	}
	files := []struct {
		path string
		data []byte
		mode os.FileMode
	}{
		{filepath.Join(out, name+".age.key"), []byte(ak), 0o600},
		{filepath.Join(out, name+".sign.key"), append(sk, '\n'), 0o600},
		{filepath.Join(pub, name+".json"), append(pj, '\n'), 0o644},
	}
	for _, f := range files {
		if _, err := os.Stat(f.path); err == nil {
			return fmt.Errorf("%s already exists: refusing to overwrite a key", f.path)
		}
	}
	for _, f := range files {
		if err := writeNew(f.path, f.data, f.mode); err != nil {
			return err
		}
	}
	fmt.Printf("region key %s (%s, %s)\n  age recipient: %s\n  signer:        %s\n", name, reg, env, id.Recipient(),
		k.Signer.ID)
	for _, f := range files {
		fmt.Printf("  %s\n", f.path)
	}
	if env == "prod" {
		fmt.Println("prod: the private keys belong to the region service only — move them to its secret store now")
	}
	return nil
}
