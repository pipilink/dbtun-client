// Package upload — отправка архива dbtun-prep в сервис по ключу загрузки: сервер клиента с выходом в сеть отдаёт
// снимок сам (dbtun-prep send, pack --send). Уходит только зашифрованный на ключ региона .age; ключ клиента, карта
// имён и открытый архив не уходят никогда. Нет сети — архив остаётся на диске для загрузки в вебе, как раньше.
//
// Файл ключа загрузки dbtun-upload/1 (выдаёт администратор организации на странице «Организация», права 0600):
//
//	# комментарий
//	format  dbtun-upload/1
//	service https://dbtun.example
//	token   dbtun_up_<id>_<секрет>
//
// Ключ загрузки годится для загрузки снимков своей организации и, с правом cards, для забора одобренных карточек
// (dbtun-prep pull, пакет pull); docs/spec/access.md, раздел 6.
package upload

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/pipilink/dbtun/agent/internal/tlsroots"
)

// Format — версия файла ключа загрузки.
const Format = "dbtun-upload/1"

// KitHeader — заголовок ответов сервиса на запросы по ключу загрузки: последняя версия комплекта программ клиента
// (dbtun-prep подсказывает «dbtun-prep update», если она новее его самого).
const KitHeader = "X-Dbtun-Kit"

const ageIntro = "age-encryption.org/v1\n"

var tokenRE = regexp.MustCompile(`^dbtun_up_([0-9a-f]{8})_[A-Za-z0-9_-]{43}$`)

// Config — адрес сервиса и ключ загрузки.
type Config struct {
	Service string // без «/» на конце
	Token   string
	Path    string
}

// KeyID — открытая часть ключа (8 hex): по ней ключ виден в журнале и списке ключей; секрет не печатается.
func (c *Config) KeyID() string {
	if m := tokenRE.FindStringSubmatch(c.Token); m != nil {
		return m[1]
	}
	return ""
}

// DefaultPath — ~/.dbtun/upload.token, рядом с ключом клиента.
func DefaultPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ".dbtun/upload.token"
	}
	return filepath.Join(home, ".dbtun", "upload.token")
}

// Load читает файл ключа загрузки; файл, который читают другие пользователи сервера, — отказ (как у ssh).
func Load(path string) (*Config, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("upload key %s: %v (an organization admin issues one in the web: Organization → Upload keys)",
			path, err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		return nil, &Refused{Detail: fmt.Sprintf("upload key %s is readable by other users (mode %04o): chmod 600 %s",
			path, st.Mode().Perm(), path)}
	}
	if st.Size() > 64<<10 {
		return nil, fmt.Errorf("upload key %s: %d bytes — not an upload key file", path, st.Size())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("upload key %s: %v", path, err)
	}
	c.Path = path
	return c, nil
}

// Parse разбирает файл dbtun-upload/1: строки «имя значение», # — комментарий, незнакомые имена пропускаются.
func Parse(data []byte) (*Config, error) {
	c := &Config{}
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 2 {
			return nil, fmt.Errorf("line %d: expected \"name value\"", i+1)
		}
		switch f[0] {
		case "format":
			if f[1] != Format {
				return nil, fmt.Errorf("format %q, this dbtun-prep reads %s", f[1], Format)
			}
		case "service":
			c.Service = f[1]
		case "token":
			c.Token = f[1]
		}
	}
	if c.Token == "" || c.Service == "" {
		return nil, fmt.Errorf("needs \"service\" and \"token\" lines")
	}
	if !tokenRE.MatchString(c.Token) {
		return nil, fmt.Errorf("token is not an upload key (dbtun_up_…)")
	}
	u, err := url.Parse(c.Service)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("service %q: expected https://host[:port][/path]", c.Service)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("service %q: no user, query or fragment in the address", c.Service)
	}
	c.Service = strings.TrimRight(u.String(), "/")
	return c, nil
}

// Refused — отказ: сервис ответил «нет» (ключ, права, архив) или отправлять нельзя (не .age, http). Повтор не поможет.
type Refused struct {
	Status int // HTTP; 0 — отказ до отправки
	Detail string
}

func (e *Refused) Error() string {
	if e.Status == 0 {
		return e.Detail
	}
	return fmt.Sprintf("refused by the service (HTTP %d): %s", e.Status, e.Detail)
}

// Unreachable — сервис недоступен: сеть, время ожидания, перегрузка, сбой сервиса. Можно повторить позже.
type Unreachable struct{ Err error }

func (e *Unreachable) Error() string { return "service unreachable: " + e.Err.Error() }
func (e *Unreachable) Unwrap() error { return e.Err }

// IsRefusal — отказ (код выхода 1).
func IsRefusal(err error) bool {
	var r *Refused
	return errors.As(err, &r)
}

// IsUnreachable — сервис недоступен (код выхода 3: архив на месте, повторить позже или загрузить в вебе).
func IsUnreachable(err error) bool {
	var u *Unreachable
	return errors.As(err, &u)
}

// Options — как отправлять.
type Options struct {
	AllowHTTP bool            // http вместо https — только стенд разработки: ключ пошёл бы по сети открытым
	UserAgent string          // dbtun-prep/<версия>
	Client    *http.Client    // nil — NewClient()
	Attempts  int             // 0 — 3 попытки, если сервис недоступен
	Backoff   []time.Duration // паузы между попытками; nil — 10 с, 30 с
	Log       io.Writer       // о повторах; nil — молча
	Kit       func(string)    // версия комплекта из заголовка KitHeader ответа (если есть)
}

// do — запрос и версия комплекта из ответа.
func (o Options) do(client *http.Client, req *http.Request) (*http.Response, error) {
	resp, err := client.Do(req)
	if err == nil && o.Kit != nil {
		if v := resp.Header.Get(KitHeader); v != "" {
			o.Kit(v)
		}
	}
	return resp, err
}

// NewClient — HTTPS с прокси из окружения (HTTPS_PROXY, NO_PROXY) и корнями системы (SSL_CERT_FILE); без перехода по
// перенаправлениям: ключ уходит только по адресу из файла.
func NewClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 15 * time.Minute // ответ — после разбора снимка
	t.TLSClientConfig = tlsroots.Config()      // корни системы и встроенные ISRG: старый набор корней не мешает
	return &http.Client{Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

func (o Options) client() *http.Client {
	if o.Client != nil {
		return o.Client
	}
	return NewClient()
}

func (c *Config) guard(o Options) error {
	if strings.HasPrefix(c.Service, "http://") && !o.AllowHTTP {
		return &Refused{Detail: fmt.Sprintf("service %s is http: the upload key would cross the network in clear text — "+
			"use https (--allow-http only for a development stand)", c.Service)}
	}
	return nil
}

func (c *Config) request(ctx context.Context, method, path string, body io.Reader, o Options) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.Service+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("X-Dbtun", "1")
	if o.UserAgent != "" {
		req.Header.Set("User-Agent", o.UserAgent)
	}
	return req, nil
}

// Result — что ответил сервис на загрузку.
type Result struct {
	Snapshot string
	Created  bool // false — этот архив уже был загружен (тот же снимок)
	Findings map[string]int
	Link     string // страница снимка в вебе
}

// Send отправляет зашифрованный архив; сервис недоступен — до Attempts попыток с паузами.
func Send(ctx context.Context, c *Config, archive string, o Options) (*Result, error) {
	if err := c.guard(o); err != nil {
		return nil, err
	}
	f, err := os.Open(archive)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	intro := make([]byte, len(ageIntro))
	_, rerr := io.ReadFull(f, intro)
	f.Close()
	if rerr != nil || string(intro) != ageIntro {
		return nil, &Refused{Detail: fmt.Sprintf("%s is not an encrypted archive (.age from dbtun-prep pack): only the "+
			"archive encrypted to the region key leaves this server", filepath.Base(archive))}
	}
	// тело multipart с известной длиной: заголовок части, файл, хвост — без буфера на весь архив
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if _, err := mw.CreateFormFile("file", filepath.Base(archive)); err != nil {
		return nil, err
	}
	n := buf.Len()
	if err := mw.Close(); err != nil {
		return nil, err
	}
	head, tail := append([]byte(nil), buf.Bytes()[:n]...), append([]byte(nil), buf.Bytes()[n:]...)
	size := st.Size()
	client := o.client()
	return retry(ctx, o, func() (*Result, error) {
		fh, err := os.Open(archive)
		if err != nil {
			return nil, err
		}
		defer fh.Close()
		body := io.MultiReader(bytes.NewReader(head), io.LimitReader(fh, size), bytes.NewReader(tail))
		req, err := c.request(ctx, http.MethodPost, "/api/snapshots", body, o)
		if err != nil {
			return nil, err
		}
		req.ContentLength = int64(len(head)) + size + int64(len(tail))
		req.Header.Set("Content-Type", mw.FormDataContentType())
		return c.result(o.do(client, req))
	})
}

// retry — до Attempts попыток, пока сервис недоступен (Unreachable); отказ и успех — сразу.
func retry[T any](ctx context.Context, o Options, f func() (T, error)) (T, error) {
	attempts, backoff := o.Attempts, o.Backoff
	if attempts <= 0 {
		attempts = 3
	}
	if backoff == nil {
		backoff = []time.Duration{10 * time.Second, 30 * time.Second}
	}
	var zero T
	var last error
	for i := 1; i <= attempts; i++ {
		res, err := f()
		if err == nil || !IsUnreachable(err) {
			return res, err
		}
		last = err
		if i < attempts {
			d := backoff[min(i-1, len(backoff)-1)]
			if o.Log != nil {
				fmt.Fprintf(o.Log, "attempt %d of %d: %v — next in %s\n", i, attempts, err, d)
			}
			select {
			case <-time.After(d):
			case <-ctx.Done():
				return zero, &Unreachable{Err: ctx.Err()}
			}
		}
	}
	return zero, last
}

// Get — GET по ключу загрузки (путь API от адреса сервиса) с повторами, пока сервис недоступен; тело ответа.
func Get(ctx context.Context, c *Config, path string, o Options) ([]byte, error) {
	if err := c.guard(o); err != nil {
		return nil, err
	}
	client := o.client()
	return retry(ctx, o, func() ([]byte, error) {
		req, err := c.request(ctx, http.MethodGet, path, nil, o)
		if err != nil {
			return nil, err
		}
		return reply(o.do(client, req))
	})
}

// PutJSON — PUT с телом JSON по ключу загрузки (повтор безопасен: запрос идемпотентный).
func PutJSON(ctx context.Context, c *Config, path string, body any, o Options) ([]byte, error) {
	if err := c.guard(o); err != nil {
		return nil, err
	}
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	client := o.client()
	return retry(ctx, o, func() ([]byte, error) {
		req, err := c.request(ctx, http.MethodPut, path, bytes.NewReader(data), o)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		return reply(o.do(client, req))
	})
}

func (c *Config) result(resp *http.Response, err error) (*Result, error) {
	raw, err := reply(resp, err)
	if err != nil {
		return nil, err
	}
	var m struct {
		ID       string         `json:"id"`
		Findings map[string]int `json:"findings"`
	}
	if err := json.Unmarshal(raw, &m); err != nil || m.ID == "" {
		return nil, &Unreachable{Err: fmt.Errorf("unexpected answer: %.120s", raw)}
	}
	return &Result{Snapshot: m.ID, Created: resp.StatusCode == http.StatusCreated, Findings: m.Findings,
		Link: c.Service + "/#/s/" + m.ID}, nil
}

// reply — тело успешного ответа; иначе Unreachable (сеть, 429, 5xx) или Refused (остальное).
func reply(resp *http.Response, err error) ([]byte, error) {
	if err != nil {
		return nil, &Unreachable{Err: err}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch s := resp.StatusCode; {
	case s == http.StatusOK || s == http.StatusCreated:
		return raw, nil
	case s == http.StatusTooManyRequests || s >= 500:
		return nil, &Unreachable{Err: fmt.Errorf("HTTP %d: %s", s, detail(raw))}
	case s >= 300 && s < 400:
		return nil, &Refused{Status: s, Detail: fmt.Sprintf("the service redirects to %s — put the final address in "+
			"the upload key file", resp.Header.Get("Location"))}
	default:
		return nil, &Refused{Status: s, Detail: detail(raw)}
	}
}

func detail(raw []byte) string {
	var j struct {
		Detail any `json:"detail"`
	}
	if json.Unmarshal(raw, &j) == nil {
		if s, ok := j.Detail.(string); ok && s != "" {
			return s
		}
	}
	s := strings.Join(strings.Fields(string(raw)), " ")
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	if s == "" {
		s = "no details"
	}
	return s
}

// Info — чей ключ и что за сервис (GET /api/upload-keys/current).
type Info struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Scopes      []string `json:"scopes"` // upload — всегда; cards — забор одобренных карточек (dbtun-prep pull)
	Org         string   `json:"org"`
	OrgName     string   `json:"org_name"`
	Region      string   `json:"region"`
	Env         string   `json:"env"`
	Encryption  bool     `json:"encryption"`
	MaxUploadMB int      `json:"max_upload_mb"`
	KeyIDs      []string `json:"key_ids"`
}

// Check проверяет путь до сервиса и ключ, ничего не отправляя; одна попытка.
func Check(ctx context.Context, c *Config, o Options) (*Info, error) {
	if err := c.guard(o); err != nil {
		return nil, err
	}
	req, err := c.request(ctx, http.MethodGet, "/api/upload-keys/current", nil, o)
	if err != nil {
		return nil, err
	}
	raw, err := reply(o.do(o.client(), req))
	if err != nil {
		return nil, err
	}
	var info Info
	if err := json.Unmarshal(raw, &info); err != nil || info.ID == "" {
		return nil, &Unreachable{Err: fmt.Errorf("unexpected answer (is this a dbtun service?): %.120s", raw)}
	}
	return &info, nil
}

// Summary — находки ответа по приоритетам: «high 2, medium 5».
func Summary(f map[string]int) string {
	order := map[string]int{"high": 0, "medium": 1, "low": 2, "info": 3}
	ks := make([]string, 0, len(f))
	for k := range f {
		ks = append(ks, k)
	}
	sort.Slice(ks, func(i, j int) bool {
		oi, iok := order[ks[i]]
		oj, jok := order[ks[j]]
		if iok != jok {
			return iok
		}
		if oi != oj {
			return oi < oj
		}
		return ks[i] < ks[j]
	})
	parts := make([]string, 0, len(ks))
	for _, k := range ks {
		parts = append(parts, fmt.Sprintf("%s %d", k, f[k]))
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}
