package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pipilink/dbtun/agent/internal/apply"
	"github.com/pipilink/dbtun/agent/internal/pull"
)

func TestSameKey(t *testing.T) {
	if err := sameKey("448ea88ba76be059", "", "k"); err != nil {
		t.Fatal(err)
	}
	if err := sameKey("448ea88ba76be059", "448EA88BA76BE059", "k"); err != nil {
		t.Fatal(err)
	}
	err := sameKey("448ea88ba76be059", "0878d2bca497dd48", "/home/oracle/.dbtun/client.key")
	if err == nil || !strings.Contains(err.Error(), "this server's client key is 448ea88ba76be059") ||
		!strings.Contains(err.Error(), "packed with 0878d2bca497dd48") || !strings.Contains(err.Error(), "map stats") {
		t.Fatalf("%v", err)
	}
	if !isPseudonym("D_TK8W2032N2") || isPseudonym("3630897378") {
		t.Fatal("isPseudonym")
	}
}

func TestUploadNote(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "upload.token")
	if s, http := uploadNote(p); http || !strings.Contains(s, "upload:  no "+p) || !strings.Contains(s, "cards right") ||
		!strings.Contains(s, "Organization → Upload keys") {
		t.Fatalf("missing: %q", s)
	}
	tok := "dbtun_up_ab12cd34_abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQ"
	if err := os.WriteFile(p, []byte("format dbtun-upload/1\nservice http://192.168.0.5:8766\ntoken "+tok+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, http := uploadNote(p)
	if !http || !strings.Contains(s, "key ab12cd34 for http://192.168.0.5:8766") ||
		!strings.Contains(s, "send --check --allow-http") || strings.Contains(s, tok) {
		t.Fatalf("http: %q", s)
	}
	if err := os.Chmod(p, 0o644); err != nil {
		t.Fatal(err)
	}
	if s, _ := uploadNote(p); !strings.Contains(s, "readable by other users") {
		t.Fatalf("mode: %q", s)
	}
}

// Строка cron — ссылка PREFIX/bin/dbtun-prep (переживает dbtun-prep update), а не файл выпуска kit/<версия>/: в Linux
// os.Executable даёт именно его. Комплект в ~/dbtun — через $HOME; не из комплекта — как есть.
func TestCronPathAndLines(t *testing.T) {
	mk := func(prefix string) string {
		exe := filepath.Join(prefix, "kit", "0.1.48", "dbtun-prep")
		if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
			t.Fatal(err)
		}
		os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755)
		os.MkdirAll(filepath.Join(prefix, "bin"), 0o755)
		if err := os.Symlink("../current/dbtun-prep", filepath.Join(prefix, "bin", "dbtun-prep")); err != nil {
			t.Fatal(err)
		}
		os.Symlink("kit/0.1.48", filepath.Join(prefix, "current"))
		return exe
	}
	root, err := filepath.EvalSymlinks(t.TempDir()) // macOS: /var → /private/var, Locate разрешает ссылки
	if err != nil {
		t.Fatal(err)
	}
	opt := filepath.Join(root, "opt", "dbtun")
	exe := mk(opt)
	if got := cronPath(exe, filepath.Join(root, "root")); got != filepath.Join(opt, "bin", "dbtun-prep") {
		t.Fatalf("/opt: %s", got)
	}
	home := filepath.Join(root, "home", "oracle")
	if got := cronPath(mk(filepath.Join(home, "dbtun")), home); got != "$HOME/dbtun/bin/dbtun-prep" {
		t.Fatalf("home: %s", got)
	}
	if got := cronPath("/usr/local/bin/dbtun-prep", filepath.Join(root, "nobody")); got != "/usr/local/bin/dbtun-prep" {
		t.Fatalf("outside a kit: %s", got)
	}
	tab, sys := cronLines("$HOME/dbtun/bin/dbtun-prep", "/home/oracle", "oracle", " --allow-http")
	if tab != "*/15 * * * *  $HOME/dbtun/bin/dbtun-prep apply --quiet --allow-http 2>&1 | logger -t dbtun-apply" ||
		sys != "*/15 * * * *  oracle  /home/oracle/dbtun/bin/dbtun-prep apply --quiet --allow-http 2>&1 | logger -t dbtun-apply" {
		t.Fatalf("%q\n%q", tab, sys)
	}
	if _, sys := cronLines("/opt/dbtun/bin/dbtun-prep", "/root", "root", ""); sys !=
		"*/15 * * * *  root  /opt/dbtun/bin/dbtun-prep apply --quiet 2>&1 | logger -t dbtun-apply" {
		t.Fatalf("%q", sys)
	}
}

// Очередь в выводе apply (с 0.1.51): номер, карточка, шаблон, когда одобрена, ориентировочное начало; первая в
// свободном окне — «now»; без окна впереди — так и сказано; пусто — одна строка.
func TestPrintQueue(t *testing.T) {
	loc := time.FixedZone("KRAT", 7*3600)
	conf := &apply.Conf{Path: "/root/.dbtun/apply.conf"}
	clock := func(x time.Time) string { return x.In(loc).Format("Mon 2006-01-02 15:04") }
	sun := time.Date(2026, 11, 29, 2, 0, 0, 0, loc)
	rep := &apply.Report{Candidates: []pull.Item{
		{Card: "48aa562544", Template: "pg_index_create", ApprovedAt: "2026-11-28T08:02:00Z"},
		{Card: "5c1e0f77ab", Template: "pg_vacuum_table", ApprovedAt: "2026-11-28T08:10:00Z"},
		{Card: "7d3a000001", Template: "pg_index_create", ApprovedAt: "2026-11-28T08:20:00Z"}},
		Queue: []time.Time{sun, sun.AddDate(0, 0, 1)}}
	out := capture(t, func() { printQueue(rep, conf, clock) })
	for _, want := range []string{"queue:   3 card(s) for automatic apply, one per window",
		"  1. 48aa562544 pg_index_create ", "— Sun 2026-11-29 02:00", "  2. 5c1e0f77ab", "— Mon 2026-11-30 02:00",
		"  3. 7d3a000001", "— no window ahead in /root/.dbtun/apply.conf"} {
		if !strings.Contains(out, want) {
			t.Fatalf("no %q in\n%s", want, out)
		}
	}
	rep.QueueNow, rep.WindowEnd = true, sun.Add(3*time.Hour)
	if out := capture(t, func() { printQueue(rep, conf, clock) }); !strings.Contains(out, "— now (window until 05:00)") {
		t.Fatalf("now:\n%s", out)
	}
	if out := capture(t, func() { printQueue(&apply.Report{}, conf, clock) }); !strings.Contains(out, "queue:   empty") {
		t.Fatalf("empty:\n%s", out)
	}
}

func capture(t *testing.T, f func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	f()
	w.Close()
	os.Stdout = old
	data, _ := io.ReadAll(r)
	return string(data)
}
