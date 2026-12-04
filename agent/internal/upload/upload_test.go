package upload

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const token = "dbtun_up_ab12cd34_abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQ"

func cfg(url string) *Config { return &Config{Service: url, Token: token} }

func ageFile(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "dbtun-run.age")
	if err := os.WriteFile(p, []byte(ageIntro+body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func fast() Options {
	return Options{AllowHTTP: true, UserAgent: "dbtun-prep/test", Backoff: []time.Duration{time.Millisecond}}
}

func TestParse(t *testing.T) {
	c, err := Parse([]byte("# dbtun: ключ «db01»\nformat dbtun-upload/1\nservice  https://dbtun.example/ru/\n" +
		"token " + token + "\nfuture value\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Service != "https://dbtun.example/ru" || c.KeyID() != "ab12cd34" {
		t.Fatalf("%+v", c)
	}
	for _, bad := range []string{
		"service https://x\n",                           // нет ключа
		"token " + token + "\n",                         // нет адреса
		"service https://x\ntoken dbtun_up_short\n",     // не ключ загрузки
		"service ftp://x\ntoken " + token + "\n",        // не http(s)
		"service https://u:p@x\ntoken " + token + "\n",  // учётка в адресе
		"service https://x/?a=1\ntoken " + token + "\n", // запрос в адресе
		"format dbtun-upload/9\nservice https://x\ntoken " + token + "\n",
		"service https://x extra\ntoken " + token + "\n",
	} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestLoadPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("права файлов Unix")
	}
	p := filepath.Join(t.TempDir(), "upload.token")
	os.WriteFile(p, []byte("service https://x\ntoken "+token+"\n"), 0o644)
	if _, err := Load(p); !IsRefusal(err) || !strings.Contains(err.Error(), "chmod 600") {
		t.Fatalf("readable by others: %v", err)
	}
	os.Chmod(p, 0o600)
	c, err := Load(p)
	if err != nil || c.Path != p {
		t.Fatalf("%v %+v", err, c)
	}
	if _, err := Load(p + ".missing"); err == nil || !strings.Contains(err.Error(), "Upload keys") {
		t.Fatalf("missing: %v", err)
	}
}

func TestSend(t *testing.T) {
	var got struct {
		auth, csrf, ua, name, body string
		length                     int64
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/snapshots" {
			http.Error(w, "path", 404)
			return
		}
		got.auth, got.csrf, got.ua, got.length = r.Header.Get("Authorization"), r.Header.Get("X-Dbtun"),
			r.Header.Get("User-Agent"), r.ContentLength
		_, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		mr := multipart.NewReader(r.Body, params["boundary"])
		part, err := mr.NextPart()
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		b, _ := io.ReadAll(part)
		got.name, got.body = part.FormName()+"/"+part.FileName(), string(b)
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{"id": "02f15a3e6ae78647", "findings": map[string]int{"low": 3, "high": 1}})
	}))
	defer srv.Close()
	arc := ageFile(t, "ciphertext")
	res, err := Send(context.Background(), cfg(srv.URL), arc, fast())
	if err != nil {
		t.Fatal(err)
	}
	if !res.Created || res.Snapshot != "02f15a3e6ae78647" || res.Link != srv.URL+"/#/s/02f15a3e6ae78647" ||
		Summary(res.Findings) != "high 1, low 3" {
		t.Fatalf("%+v", res)
	}
	if got.auth != "Bearer "+token || got.csrf != "1" || got.ua != "dbtun-prep/test" || got.length <= 0 ||
		got.name != "file/dbtun-run.age" || got.body != ageIntro+"ciphertext" {
		t.Fatalf("request %+v", got)
	}
}

func TestSendRefusesBeforeNetwork(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	plain := filepath.Join(t.TempDir(), "dbtun-run.tar.gz")
	os.WriteFile(plain, []byte("\x1f\x8b not encrypted"), 0o600)
	if _, err := Send(context.Background(), cfg(srv.URL), plain, fast()); !IsRefusal(err) ||
		!strings.Contains(err.Error(), "not an encrypted archive") {
		t.Fatalf("plain archive: %v", err)
	}
	o := fast()
	o.AllowHTTP = false
	if _, err := Send(context.Background(), cfg(srv.URL), ageFile(t, "x"), o); !IsRefusal(err) ||
		!strings.Contains(err.Error(), "clear text") {
		t.Fatalf("http without --allow-http: %v", err)
	}
	if _, err := Check(context.Background(), cfg(srv.URL), o); !IsRefusal(err) {
		t.Fatalf("check over http: %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("%d requests reached the service", hits.Load())
	}
}

func TestSendStatuses(t *testing.T) {
	cases := []struct {
		status      int
		refused     bool
		unreachable bool
		hits        int32
		want        string
	}{
		{401, true, false, 1, "ключ загрузки не действует"},
		{403, true, false, 1, "ключ загрузки не действует"},
		{422, true, false, 1, "ключ загрузки не действует"},
		{302, true, false, 1, "redirects to https://elsewhere"},
		{503, false, true, 3, "HTTP 503"},
		{429, false, true, 3, "HTTP 429"},
	}
	for _, tc := range cases {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			io.Copy(io.Discard, r.Body)
			w.Header().Set("Location", "https://elsewhere/")
			w.WriteHeader(tc.status)
			w.Write([]byte(`{"detail": "ключ загрузки не действует"}`))
		}))
		_, err := Send(context.Background(), cfg(srv.URL), ageFile(t, "x"), fast())
		srv.Close()
		if err == nil || IsRefusal(err) != tc.refused || IsUnreachable(err) != tc.unreachable ||
			!strings.Contains(err.Error(), tc.want) || hits.Load() != tc.hits {
			t.Fatalf("%d: err=%v hits=%d", tc.status, err, hits.Load())
		}
	}
}

func TestSendRetryThenOK(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		if hits.Add(1) == 1 {
			w.WriteHeader(502)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"id": "abc", "findings": map[string]int{}}) // 200 — уже загружен
	}))
	defer srv.Close()
	var log strings.Builder
	o := fast()
	o.Log = &log
	res, err := Send(context.Background(), cfg(srv.URL), ageFile(t, "x"), o)
	if err != nil || res.Created || hits.Load() != 2 || !strings.Contains(log.String(), "attempt 1 of 3") {
		t.Fatalf("err=%v res=%+v hits=%d log=%q", err, res, hits.Load(), log.String())
	}
}

func TestUnreachableNetwork(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // порт закрыт: соединения нет
	o := fast()
	o.Attempts = 2
	_, err := Send(context.Background(), cfg(url), ageFile(t, "x"), o)
	var u *Unreachable
	if !errors.As(err, &u) || IsRefusal(err) {
		t.Fatalf("closed port: %v", err)
	}
	if _, err := Check(context.Background(), cfg(url), o); !IsUnreachable(err) {
		t.Fatalf("check closed port: %v", err)
	}
}

func TestCheck(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/upload-keys/current" || r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(401)
			w.Write([]byte(`{"detail":"нет"}`))
			return
		}
		w.Write([]byte(`{"id":"ab12cd34","name":"db01","org":"acme","org_name":"ACME","region":"ru","env":"dev",
			"encryption":true,"max_upload_mb":512,"key_ids":["93033b204ef2d561"]}`))
	}))
	defer srv.Close()
	info, err := Check(context.Background(), cfg(srv.URL), fast())
	if err != nil || info.Name != "db01" || info.Region != "ru" || len(info.KeyIDs) != 1 || info.MaxUploadMB != 512 {
		t.Fatalf("%v %+v", err, info)
	}
	bad := cfg(srv.URL)
	bad.Token = strings.Replace(token, "ab12", "ffff", 1)
	if _, err := Check(context.Background(), bad, fast()); !IsRefusal(err) {
		t.Fatalf("bad key: %v", err)
	}
}

// Версия комплекта из заголовка ответа — и при отказе: подсказка «dbtun-prep update» не зависит от итога запроса.
func TestKitHeader(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(KitHeader, "0.9.1")
		w.WriteHeader(status)
		w.Write([]byte(`{"cards": []}`))
	}))
	defer srv.Close()
	var got []string
	o := fast()
	o.Kit = func(v string) { got = append(got, v) }
	if _, err := Get(context.Background(), cfg(srv.URL), "/api/pull/cards", o); err != nil {
		t.Fatal(err)
	}
	status = http.StatusForbidden
	if _, err := PutJSON(context.Background(), cfg(srv.URL), "/x", map[string]string{}, o); !IsRefusal(err) {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "0.9.1,0.9.1" {
		t.Fatalf("kit versions %v", got)
	}
	o.Kit = nil // без обработчика — как раньше
	status = http.StatusOK
	if _, err := Get(context.Background(), cfg(srv.URL), "/api/pull/cards", o); err != nil {
		t.Fatal(err)
	}
}
