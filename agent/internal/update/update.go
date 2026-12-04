// Package update — обновление комплекта программ клиента на сервере базы: dbtun-prep update (docs/guide/01-setup.md).
//
// Комплект dbtun-kit/1 (backend/dbtun/kit.py) ставит install.sh: PREFIX/kit/<версия>/{dbtun-prep,collector,KIT,
// SHA256SUMS,SHA256SUMS.sig}, ссылка PREFIX/current → kit/<версия>, PREFIX/bin/{dbtun-prep,dbtun-collect} через
// current. update берёт выпуск с сервиса (/dl/, без входа) или из архива для установки без сети и сверяет подпись
// SHA256SUMS ключом региона, встроенным в этот dbtun-prep (Ed25519 над «dbtun-kit/1\n» + SHA256SUMS — тот же ключ,
// что подписывает карточки), затем sha256 каждого файла. Новый каталог собирается рядом, новый dbtun-prep
// запускается на пробу (версия, знает ли коллектор комплекта), current переключается одним rename. Прежние версии
// остаются для отката (Keep последних). Ключ клиента, карту имён, ключ загрузки, apply.conf и cron не трогает.
//
// В отличие от install.sh (подпись — только при OpenSSL 3), здесь подпись проверяется всегда: без неё не ставится.
package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pipilink/dbtun/agent/internal/tlsroots"
	"github.com/pipilink/dbtun/agent/internal/upload"
)

const (
	Format      = "dbtun-kit/1"
	Sums        = "SHA256SUMS"
	Sig         = "SHA256SUMS.sig"
	ServiceFile = "SERVICE" // адрес сервиса, с которого поставлена версия (пишут install.sh и update)
	DefaultKeep = 3
	lockName    = ".update.lock"
)

const (
	maxSmall  = 64 << 10
	maxPrep   = 512 << 20
	maxColl   = 64 << 20
	maxUnpack = 256 << 20
	maxBundle = 1 << 30
)

// Действие update.
const (
	UpToDate  = "up to date" // эта версия уже стоит
	Ahead     = "ahead"      // стоит более новая, чем предлагают (откат — только явной --version)
	Available = "available"  // --check: можно поставить, подпись верна
	Updated   = "updated"
)

var (
	reVersion  = regexp.MustCompile(`^\d{1,4}\.\d{1,5}\.\d{1,6}$`)
	reSumLine  = regexp.MustCompile(`^([0-9a-f]{64})  ([A-Za-z0-9._-]+)$`)
	rePlatform = regexp.MustCompile(`^[a-z0-9]+-[a-z0-9_]+$`)
	reFlat     = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

var domain = []byte(Format + "\n")

// Valid — версия комплекта вида 0.1.27.
func Valid(v string) bool { return reVersion.MatchString(v) }

func parts(v string) [3]int {
	var p [3]int
	for i, s := range strings.SplitN(v, ".", 3) {
		p[i], _ = strconv.Atoi(s)
	}
	return p
}

// Newer — версия a новее b (обе Valid; иначе false).
func Newer(a, b string) bool {
	if !Valid(a) || !Valid(b) {
		return false
	}
	pa, pb := parts(a), parts(b)
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

// Platform — платформа комплекта этой машины, как у install.sh; DBTUN_KIT_PLATFORM — подмена.
func Platform() (string, error) {
	if p := os.Getenv("DBTUN_KIT_PLATFORM"); p != "" {
		return p, nil
	}
	if runtime.GOOS != "linux" {
		return "", fmt.Errorf("%s is not supported yet: the kit is for Linux (x86_64, aarch64, ppc64le)", runtime.GOOS)
	}
	switch runtime.GOARCH {
	case "amd64":
		return "linux-x86_64", nil
	case "arm64":
		return "linux-aarch64", nil
	case "ppc64le":
		return "linux-ppc64le", nil
	}
	return "", fmt.Errorf("architecture %s is not supported yet: the kit is for x86_64, aarch64 and ppc64le", runtime.GOARCH)
}

// Locate — каталог установки по пути dbtun-prep: PREFIX/kit/<версия>/dbtun-prep (ссылки bin/ и current разрешаются).
func Locate(exe string) (string, error) {
	real, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(real)
	if Valid(filepath.Base(dir)) && filepath.Base(filepath.Dir(dir)) == "kit" {
		return filepath.Dir(filepath.Dir(dir)), nil
	}
	return "", fmt.Errorf("%s is not from an installed kit (PREFIX/kit/<version>/dbtun-prep): install the kit with "+
		"install.sh (the Programs page of the service), or give --prefix DIR", real)
}

// Installed — версия, на которую указывает PREFIX/current ("" — ссылки нет).
func Installed(prefix string) string {
	t, err := os.Readlink(filepath.Join(prefix, "current"))
	if err != nil {
		return ""
	}
	if v := filepath.Base(t); Valid(v) {
		return v
	}
	return ""
}

// Signer — ключ подписи региона, встроенный в сборку.
type Signer struct {
	ID, Name, Region string
	Pub              ed25519.PublicKey
}

func (s Signer) String() string { return strings.TrimSpace(s.Name + " " + s.ID) }

// Verify — каким ключом из signers подписан SHA256SUMS (nil — ни одним).
func Verify(signers []Signer, sums, sig []byte) *Signer {
	msg := append(append([]byte(nil), domain...), sums...)
	for i := range signers {
		if len(signers[i].Pub) == ed25519.PublicKeySize && ed25519.Verify(signers[i].Pub, msg, sig) {
			return &signers[i]
		}
	}
	return nil
}

// Options — что и куда ставить.
type Options struct {
	Prefix    string   // каталог установки (kit/, current, bin/)
	Service   string   // адрес сервиса; пусто — только From
	From      string   // архив dbtun-kit-<версия>-<платформа>.tar.gz или его распакованный каталог
	AllowHTTP bool     // http — только стенд разработки
	Version   string   // нужная версия (в том числе старее — откат); пусто — последняя на сервисе или та, что в From
	Platform  string   // linux-x86_64 …
	Self      string   // версия работающего dbtun-prep
	Signers   []Signer // ключи подписи регионов этой сборки
	Region    string   // регион ключа клиента; пусто — не сверяется
	Keep      int      // сколько последних версий оставить в PREFIX/kit (0 — все)
	Check     bool     // только узнать и проверить подпись, ничего не ставить
	Force     bool     // поставить заново ту же версию
	Client    *http.Client
	UserAgent string
}

// Result — итог.
type Result struct {
	Action    string
	Installed string // версия в current до запуска ("" — нет)
	Version   string // версия, которую предлагает сервис или архив
	Collector string
	Postgres  bool // в выпуске и коллектор PostgreSQL (той же версии)
	Signer    *Signer
	Source    string
	Dir       string   // каталог новой версии
	Kept      []string // прежние версии, оставленные для отката
	Removed   []string // удалённые старые версии
}

// Run — обновить комплект (или, с Check, только проверить).
func Run(ctx context.Context, o Options) (*Result, error) {
	if o.Prefix == "" {
		return nil, errors.New("no installation directory")
	}
	if !rePlatform.MatchString(o.Platform) {
		return nil, fmt.Errorf("platform %q", o.Platform)
	}
	if o.Version != "" && !Valid(o.Version) {
		return nil, fmt.Errorf("--version %q: expected N.N.N", o.Version)
	}
	if len(o.Signers) == 0 {
		return nil, &upload.Refused{Detail: "this dbtun-prep has no region keys built in, so it cannot check the kit " +
			"signature: update the kit with install.sh"}
	}
	cur := filepath.Join(o.Prefix, "current")
	if st, err := os.Lstat(cur); err == nil && st.Mode()&os.ModeSymlink == 0 {
		return nil, fmt.Errorf("%s is not a link: move it away first", cur)
	}
	res := &Result{Installed: Installed(o.Prefix)}
	base := res.Installed
	if base == "" {
		base = o.Self
	}
	if err := os.MkdirAll(filepath.Join(o.Prefix, "kit"), 0o755); err != nil {
		return nil, fmt.Errorf("cannot write to %s: %v", o.Prefix, err)
	}
	unlock, ok, err := lock(o.Prefix)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("another dbtun-prep update is running (%s)", filepath.Join(o.Prefix, lockName))
	}
	defer unlock()
	tmp, err := os.MkdirTemp(o.Prefix, ".update.")
	if err != nil {
		return nil, fmt.Errorf("cannot write to %s: %v", o.Prefix, err)
	}
	defer os.RemoveAll(tmp)

	var src source
	service := ""
	if o.From != "" {
		if src, err = openFrom(o.From, tmp); err != nil {
			return nil, err
		}
		res.Source = o.From
	} else {
		w, err := newWeb(o)
		if err != nil {
			return nil, err
		}
		res.Source, service = w.service, w.service
		v := o.Version
		if v == "" {
			if v, err = w.latest(ctx, o.Platform); err != nil {
				return nil, err
			}
		}
		res.Version = v
		if decide(res, o, base) {
			return res, nil
		}
		w.version = v
		src = w
	}

	// подпись SHA256SUMS ключом региона этой сборки, затем KIT
	sums, err := src.read(ctx, Sums, maxSmall)
	if err != nil {
		return nil, err
	}
	sig, err := src.read(ctx, Sig, 1024)
	if isMissing(err) {
		return nil, &upload.Refused{Detail: "the kit is not signed (no SHA256SUMS.sig): update installs only a kit " +
			"signed with a region key"}
	}
	if err != nil {
		return nil, err
	}
	signer := Verify(o.Signers, sums, sig)
	if signer == nil {
		return nil, &upload.Refused{Detail: fmt.Sprintf("SHA256SUMS signature does not match the region keys built "+
			"into this dbtun-prep (%s): the kit is damaged, replaced or from another service — nothing installed",
			signerNames(o.Signers))}
	}
	if o.Region != "" && signer.Region != o.Region {
		return nil, &upload.Refused{Detail: fmt.Sprintf("the kit is signed by region key %s (region %s), the client "+
			"key of this server is region %s: a kit of another region is not installed", signer, signer.Region, o.Region)}
	}
	res.Signer = signer
	files, err := parseSums(sums)
	if err != nil {
		return nil, &upload.Refused{Detail: err.Error()}
	}
	kitText, err := src.read(ctx, "KIT", maxSmall)
	if err != nil {
		return nil, err
	}
	if err := match(files, "KIT", kitText); err != nil {
		return nil, err
	}
	kv, cv, err := parseKit(kitText)
	if err != nil {
		return nil, &upload.Refused{Detail: err.Error()}
	}
	if res.Version != "" && kv != res.Version {
		return nil, &upload.Refused{Detail: fmt.Sprintf("asked for kit %s, the files are kit %s", res.Version, kv)}
	}
	res.Version, res.Collector = kv, cv
	if o.From != "" {
		if o.Version != "" && o.Version != kv {
			return nil, fmt.Errorf("--version %s, but %s holds kit %s", o.Version, o.From, kv)
		}
		if decide(res, o, base) {
			return res, nil
		}
	}
	prepName, collName := "dbtun-prep-"+o.Platform, "dbtun-collector-oracle-"+cv+".tar.gz"
	if _, ok := files[prepName]; !ok {
		return nil, fmt.Errorf("kit %s has no dbtun-prep for %s", kv, o.Platform)
	}
	if _, ok := files[collName]; !ok {
		return nil, &upload.Refused{Detail: fmt.Sprintf("SHA256SUMS of kit %s has no %s", kv, collName)}
	}
	pgName := "dbtun-collector-postgres-" + cv + ".tar.gz" // коллектор PostgreSQL — с комплекта 0.1.30
	_, hasPG := files[pgName]
	res.Postgres = hasPG
	if o.Check {
		res.Action = Available
		return res, nil
	}

	// файлы, хеши, каталог новой версии
	dl := filepath.Join(tmp, "files")
	kit := filepath.Join(tmp, "kit")
	if err := os.Mkdir(dl, 0o700); err != nil {
		return nil, err
	}
	if err := os.Mkdir(kit, 0o755); err != nil {
		return nil, err
	}
	fetchList := []struct {
		name string
		max  int64
	}{{prepName, maxPrep}, {collName, maxColl}}
	if hasPG {
		fetchList = append(fetchList, struct {
			name string
			max  int64
		}{pgName, maxColl})
	}
	for _, f := range fetchList {
		p := filepath.Join(dl, f.name)
		if err := src.fetch(ctx, f.name, f.max, p); err != nil {
			return nil, err
		}
		if err := matchFile(files, f.name, p); err != nil {
			return nil, err
		}
	}
	if err := os.Rename(filepath.Join(dl, prepName), filepath.Join(kit, "dbtun-prep")); err != nil {
		return nil, err
	}
	if err := os.Chmod(filepath.Join(kit, "dbtun-prep"), 0o755); err != nil {
		return nil, err
	}
	if err := unpackCollector(filepath.Join(dl, collName), filepath.Join(kit, "collector"),
		"dbtun-collector-oracle-"+cv); err != nil {
		return nil, &upload.Refused{Detail: fmt.Sprintf("%s: %v", collName, err)}
	}
	if hasPG {
		if err := unpackCollector(filepath.Join(dl, pgName), filepath.Join(kit, "collector-pg"),
			"dbtun-collector-postgres-"+cv); err != nil {
			return nil, &upload.Refused{Detail: fmt.Sprintf("%s: %v", pgName, err)}
		}
	}
	if service == "" { // из архива без сети: адрес сервиса прежней версии остаётся
		if b, err := os.ReadFile(filepath.Join(o.Prefix, "current", ServiceFile)); err == nil {
			service = strings.TrimSpace(string(b))
		}
	}
	extra := map[string][]byte{"KIT": kitText, Sums: sums, Sig: sig}
	if service != "" {
		extra[ServiceFile] = []byte(service + "\n")
	}
	for name, data := range extra {
		if err := os.WriteFile(filepath.Join(kit, name), data, 0o644); err != nil {
			return nil, err
		}
	}
	if err := probe(ctx, filepath.Join(kit, "dbtun-prep"), kv, cv, o.Prefix, hasPG); err != nil {
		return nil, err
	}
	if err := install(o.Prefix, tmp, kv); err != nil {
		return nil, err
	}
	res.Action, res.Dir = Updated, filepath.Join(o.Prefix, "kit", kv)
	res.Kept, res.Removed, err = prune(o.Prefix, o.Keep, kv, res.Installed)
	return res, err
}

// decide — true: ставить нечего (res.Action заполнен).
func decide(res *Result, o Options, base string) bool {
	switch {
	case res.Version == res.Installed && !o.Force:
		res.Action = UpToDate
		return true
	case o.Version == "" && Newer(base, res.Version):
		res.Action = Ahead
		return true
	}
	return false
}

func signerNames(ss []Signer) string {
	out := make([]string, 0, len(ss))
	for _, s := range ss {
		out = append(out, s.String())
	}
	return strings.Join(out, ", ")
}

// --- источники: сервис и архив без сети ------------------------------------------------------------------------------

type source interface {
	read(ctx context.Context, name string, max int64) ([]byte, error)
	fetch(ctx context.Context, name string, max int64, dst string) error
}

// missing — файла нет (404 сервиса, нет в каталоге).
type missing struct{ what string }

func (e *missing) Error() string { return e.what + ": not found" }

func isMissing(err error) bool {
	var m *missing
	return errors.As(err, &m)
}

// NewClient — HTTPS с прокси из окружения (HTTPS_PROXY, NO_PROXY), без перехода по перенаправлениям.
func NewClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = time.Minute
	t.TLSClientConfig = tlsroots.Config() // корни системы и встроенные ISRG: старый набор корней не мешает
	return &http.Client{Transport: t, Timeout: 30 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

type web struct {
	service, version, ua string
	client               *http.Client
}

func newWeb(o Options) (*web, error) {
	s := strings.TrimRight(o.Service, "/")
	if s == "" {
		return nil, errors.New("no service address: give --service URL, or --from FILE with an offline kit")
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("service %q: expected https://host[:port][/path]", s)
	}
	if u.Scheme == "http" && !o.AllowHTTP {
		return nil, &upload.Refused{Detail: fmt.Sprintf("service %s is http: the kit is fetched over https only "+
			"(--allow-http is for a development stand)", s)}
	}
	c := o.Client
	if c == nil {
		c = NewClient()
	}
	return &web{service: s, ua: o.UserAgent, client: c}, nil
}

func (w *web) get(ctx context.Context, rel string, max int64, dst io.Writer) error {
	u := w.service + "/dl/" + rel
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	if w.ua != "" {
		req.Header.Set("User-Agent", w.ua)
	}
	resp, err := w.client.Do(req)
	if err != nil {
		return &upload.Unreachable{Err: err}
	}
	defer resp.Body.Close()
	switch s := resp.StatusCode; {
	case s == http.StatusOK:
	case s == http.StatusNotFound:
		return &missing{what: u}
	case s == http.StatusTooManyRequests || s >= 500:
		return &upload.Unreachable{Err: fmt.Errorf("%s: HTTP %d", u, s)}
	case s >= 300 && s < 400:
		return &upload.Refused{Status: s, Detail: fmt.Sprintf("%s redirects to %s: give the final address with "+
			"--service", u, resp.Header.Get("Location"))}
	default:
		return fmt.Errorf("%s: HTTP %d", u, s)
	}
	n, err := io.Copy(dst, io.LimitReader(resp.Body, max+1))
	if err != nil {
		return &upload.Unreachable{Err: fmt.Errorf("%s: %v", u, err)}
	}
	if n > max {
		return fmt.Errorf("%s: larger than %d bytes", u, max)
	}
	return nil
}

func (w *web) read(ctx context.Context, name string, max int64) ([]byte, error) {
	var b bytes.Buffer
	err := w.get(ctx, w.version+"/"+name, max, &b)
	if isMissing(err) && name != Sig {
		return nil, fmt.Errorf("%v (is there kit %s on the service?)", err, w.version)
	}
	return b.Bytes(), err
}

func (w *web) fetch(ctx context.Context, name string, max int64, dst string) error {
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	err = w.get(ctx, w.version+"/"+name, max, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// latest — последняя версия на сервисе (/dl/latest.json): есть ли в ней платформа этой машины.
func (w *web) latest(ctx context.Context, platform string) (string, error) {
	var b bytes.Buffer
	if err := w.get(ctx, "latest.json", maxSmall, &b); err != nil {
		if isMissing(err) {
			return "", fmt.Errorf("%s has no kit published (/dl/latest.json: 404)", w.service)
		}
		return "", err
	}
	var doc struct {
		Format    string   `json:"format"`
		Version   string   `json:"version"`
		Platforms []string `json:"platforms"`
	}
	if err := json.Unmarshal(b.Bytes(), &doc); err != nil || doc.Format != Format || !Valid(doc.Version) {
		return "", fmt.Errorf("%s/dl/latest.json: not a %s description (is this a dbtun service?)", w.service, Format)
	}
	for _, p := range doc.Platforms {
		if p == platform {
			return doc.Version, nil
		}
	}
	return "", fmt.Errorf("kit %s has no dbtun-prep for %s (platforms: %s)", doc.Version, platform,
		strings.Join(doc.Platforms, ", "))
}

type dir struct{ path string }

func (d *dir) open(name string, max int64) (*os.File, error) {
	p := filepath.Join(d.path, name)
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, &missing{what: p}
	}
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err == nil && (!st.Mode().IsRegular() || st.Size() > max) {
		err = fmt.Errorf("%s: not a kit file (%d bytes)", p, st.Size())
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func (d *dir) read(_ context.Context, name string, max int64) ([]byte, error) {
	f, err := d.open(name, max)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, max))
}

func (d *dir) fetch(_ context.Context, name string, max int64, dst string) error {
	f, err := d.open(name, max)
	if err != nil {
		return err
	}
	defer f.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, io.LimitReader(f, max))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// openFrom — каталог распакованного комплекта или архив dbtun-kit-<версия>-<платформа>.tar.gz (распаковывается
// в tmp: только плоские файлы в одном каталоге — до проверки подписи содержимому не доверяем).
func openFrom(from, tmp string) (source, error) {
	st, err := os.Stat(from)
	if err != nil {
		return nil, err
	}
	if st.IsDir() {
		if _, err := os.Stat(filepath.Join(from, Sums)); err != nil {
			return nil, fmt.Errorf("%s has no %s: not an unpacked dbtun kit", from, Sums)
		}
		return &dir{path: from}, nil
	}
	out := filepath.Join(tmp, "from")
	if err := os.Mkdir(out, 0o700); err != nil {
		return nil, err
	}
	if err := unpackBundle(from, out); err != nil {
		return nil, fmt.Errorf("%s: %v (expected dbtun-kit-<version>-<platform>.tar.gz from the Programs page)", from, err)
	}
	return &dir{path: out}, nil
}

func unpackBundle(archive, out string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	top, total := "", int64(0)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(strings.TrimPrefix(h.Name, "./"), "/")
		d, base := path.Split(name)
		d = strings.TrimSuffix(d, "/")
		if h.Typeflag == tar.TypeDir && !strings.Contains(name, "/") && top == "" {
			top = name
			continue
		}
		if top == "" && d != "" && !strings.Contains(d, "/") { // архив без записи каталога
			top = d
		}
		if h.Typeflag != tar.TypeReg || d == "" || d != top || !reFlat.MatchString(base) {
			return fmt.Errorf("unexpected entry %q", h.Name)
		}
		if total += h.Size; total > maxBundle {
			return errors.New("too large")
		}
		w, err := os.OpenFile(filepath.Join(out, base), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(w, io.LimitReader(tr, h.Size))
		if cerr := w.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
	if _, err := os.Stat(filepath.Join(out, Sums)); err != nil {
		return fmt.Errorf("no %s inside", Sums)
	}
	return nil
}

// --- проверки ----------------------------------------------------------------------------------------------------

func parseSums(b []byte) (map[string]string, error) {
	out := map[string]string{}
	for _, line := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		m := reSumLine.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("%s: bad line %q", Sums, line)
		}
		out[m[2]] = m[1]
	}
	return out, nil
}

func match(files map[string]string, name string, data []byte) error {
	s := sha256.Sum256(data)
	return compare(files, name, hex.EncodeToString(s[:]))
}

func matchFile(files map[string]string, name, p string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	return compare(files, name, hex.EncodeToString(h.Sum(nil)))
}

func compare(files map[string]string, name, have string) error {
	want, ok := files[name]
	if !ok || want != have {
		if !ok {
			want = "no line"
		}
		return &upload.Refused{Detail: fmt.Sprintf("%s: sha256 %s does not match SHA256SUMS (%s): the file is damaged "+
			"or replaced, nothing installed", name, have, want)}
	}
	return nil
}

// parseKit — версия комплекта и коллектора из KIT.
func parseKit(b []byte) (version, collector string, err error) {
	format := ""
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		switch {
		case len(f) == 2 && f[0] == "format":
			format = f[1]
		case len(f) == 2 && f[0] == "version":
			version = f[1]
		case len(f) == 3 && f[0] == "collector" && f[1] == "oracle":
			collector = f[2]
		}
	}
	if format != Format || !Valid(version) || !Valid(collector) {
		return "", "", fmt.Errorf("KIT: not a %s description", Format)
	}
	return version, collector, nil
}

// unpackCollector — выпуск коллектора: всё под одним каталогом top, только каталоги и обычные файлы.
func unpackCollector(archive, dst, top string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	if err := os.Mkdir(dst, 0o755); err != nil {
		return err
	}
	total := int64(0)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		name := path.Clean(strings.TrimPrefix(h.Name, "./"))
		if name == top && h.Typeflag == tar.TypeDir {
			continue
		}
		if !strings.HasPrefix(name, top+"/") {
			return fmt.Errorf("entry %q is outside %s/", h.Name, top)
		}
		p := filepath.Join(dst, filepath.FromSlash(strings.TrimPrefix(name, top+"/")))
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(p, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if total += h.Size; total > maxUnpack {
				return errors.New("too large")
			}
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(0o644)
			if h.Mode&0o111 != 0 {
				mode = 0o755
			}
			w, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
			if err != nil {
				return err
			}
			_, err = io.Copy(w, io.LimitReader(tr, h.Size))
			if cerr := w.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
		default:
			return fmt.Errorf("entry %q: only directories and files are expected", h.Name)
		}
	}
	if _, err := os.Stat(filepath.Join(dst, "collect.sh")); err != nil {
		return fmt.Errorf("no %s/collect.sh inside", top)
	}
	return nil
}

// probe — новый dbtun-prep запускается здесь, его версия — версия KIT, и он знает коллекторы комплекта.
func probe(ctx context.Context, bin, version, collector, prefix string, pg bool) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "version").CombinedOutput()
	first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	if err != nil {
		return fmt.Errorf("the new dbtun-prep does not run here (%v %s): is %s on a noexec file system? Give --prefix "+
			"on another one", err, first, prefix)
	}
	if !strings.HasPrefix(first, "dbtun-prep "+version+" ") {
		f := strings.Fields(first)
		return &upload.Refused{Detail: fmt.Sprintf("the new dbtun-prep reports %q, KIT says %s: the kit is "+
			"inconsistent, nothing installed", strings.Join(f[:min(2, len(f))], " "), version)}
	}
	if !strings.Contains(string(out), "oracle-"+collector) {
		return &upload.Refused{Detail: fmt.Sprintf("dbtun-prep %s does not know collector %s: the kit is "+
			"inconsistent, nothing installed", version, collector)}
	}
	if pg && !strings.Contains(string(out), "postgres-"+collector) {
		return &upload.Refused{Detail: fmt.Sprintf("dbtun-prep %s does not know collector postgres %s: the kit is "+
			"inconsistent, nothing installed", version, collector)}
	}
	return nil
}

// --- установка ---------------------------------------------------------------------------------------------------

// install — tmp/kit → PREFIX/kit/<версия>, current — одним rename ссылки, bin/ — как у install.sh.
func install(prefix, tmp, version string) error {
	dst := filepath.Join(prefix, "kit", version)
	if _, err := os.Lstat(dst); err == nil {
		if err := os.Rename(dst, filepath.Join(tmp, "old")); err != nil {
			return err
		}
	}
	if err := os.Rename(filepath.Join(tmp, "kit"), dst); err != nil {
		return err
	}
	link := filepath.Join(prefix, ".current.new")
	os.Remove(link)
	if err := os.Symlink(filepath.Join("kit", version), link); err != nil {
		return err
	}
	if err := os.Rename(link, filepath.Join(prefix, "current")); err != nil {
		os.Remove(link)
		return err
	}
	return binLinks(prefix)
}

func binLinks(prefix string) error {
	b := filepath.Join(prefix, "bin")
	if err := os.MkdirAll(b, 0o755); err != nil {
		return err
	}
	p := filepath.Join(b, "dbtun-prep")
	if t, err := os.Readlink(p); err != nil || t != "../current/dbtun-prep" {
		os.Remove(p)
		if err := os.Symlink("../current/dbtun-prep", p); err != nil {
			return err
		}
	}
	c := filepath.Join(b, "dbtun-collect")
	if _, err := os.Lstat(c); errors.Is(err, os.ErrNotExist) && !strings.Contains(prefix, "'") {
		wrapper := fmt.Sprintf("#!/bin/sh\n# dbtun: collector of the installed kit (%s/current), written by dbtun-install\n"+
			"exec bash '%s/current/collector/collect.sh' \"$@\"\n", prefix, prefix)
		if err := os.WriteFile(c, []byte(wrapper), 0o755); err != nil {
			return err
		}
	}
	// коллектор PostgreSQL (комплект 0.1.30+): установка прежней версией его обёртку не писала
	c = filepath.Join(b, "dbtun-collect-pg")
	if _, err := os.Lstat(c); errors.Is(err, os.ErrNotExist) && !strings.Contains(prefix, "'") {
		wrapper := fmt.Sprintf("#!/bin/sh\n# dbtun: PostgreSQL collector of the installed kit (%s/current), written by "+
			"dbtun-install\n[ -f '%s/current/collector-pg/collect.sh' ] || { echo 'dbtun-collect-pg: the installed kit "+
			"has no PostgreSQL collector (kit 0.1.30 and later)' >&2; exit 2; }\n"+
			"exec bash '%s/current/collector-pg/collect.sh' \"$@\"\n", prefix, prefix, prefix)
		return os.WriteFile(c, []byte(wrapper), 0o755)
	}
	return nil
}

// prune — оставить keep последних версий и защищённые (новую и прежнюю current); keep 0 — все.
func prune(prefix string, keep int, protect ...string) (kept, removed []string, err error) {
	ents, err := os.ReadDir(filepath.Join(prefix, "kit"))
	if err != nil {
		return nil, nil, err
	}
	var vs []string
	for _, e := range ents {
		if e.IsDir() && Valid(e.Name()) {
			vs = append(vs, e.Name())
		}
	}
	sort.Slice(vs, func(i, j int) bool { return Newer(vs[i], vs[j]) })
	safe := map[string]bool{}
	for _, p := range protect {
		safe[p] = true
	}
	for i, v := range vs {
		switch {
		case v == protect[0]:
		case keep == 0 || i < keep || safe[v]:
			kept = append(kept, v)
		default:
			if err := os.RemoveAll(filepath.Join(prefix, "kit", v)); err != nil {
				return kept, removed, err
			}
			removed = append(removed, v)
		}
	}
	return kept, removed, nil
}

// lock — один update за раз; замок старше часа — брошен.
func lock(prefix string) (func(), bool, error) {
	p := filepath.Join(prefix, lockName)
	for i := 0; i < 2; i++ {
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			fmt.Fprintf(f, "%d %s\n", os.Getpid(), time.Now().UTC().Format(time.RFC3339))
			f.Close()
			return func() { os.Remove(p) }, true, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, false, err
		}
		st, serr := os.Stat(p)
		if serr != nil || time.Since(st.ModTime()) < time.Hour {
			return nil, false, nil
		}
		os.Remove(p)
	}
	return nil, false, nil
}
