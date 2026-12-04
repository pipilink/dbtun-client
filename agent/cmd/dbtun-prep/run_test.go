package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pipilink/dbtun/agent/internal/upload"
)

// Каталог карточки для run: путь, <--out>/<карточка>, последний каталог в журнале раскрытий.
func TestFindCardDir(t *testing.T) {
	root := t.TempDir()
	mk := func(d string) string {
		os.MkdirAll(d, 0o700)
		os.WriteFile(filepath.Join(d, "apply.sql"), []byte("select 1 from dual;\n"), 0o600)
		return d
	}
	a := mk(filepath.Join(root, "x", "c0ffee0001"))
	if d, err := findCardDir(a, "", ""); err != nil || d != a {
		t.Fatalf("dir: %v %s", err, d)
	}
	if d, err := findCardDir("c0ffee0001", filepath.Join(root, "x"), ""); err != nil || d != a {
		t.Fatalf("--out: %v %s", err, d)
	}
	b := mk(filepath.Join(root, "y", "c0ffee0002"))
	j := filepath.Join(root, "reveal.log")
	os.WriteFile(j, []byte(`{"card":"c0ffee0002","out":"/nowhere"}`+"\n"+`{"card":"c0ffee0002","out":"`+b+`"}`+"\n"), 0o600)
	if d, err := findCardDir("c0ffee0002", "", j); err != nil || d != b {
		t.Fatalf("journal: %v %s", err, d)
	}
	if _, err := findCardDir("c0ffee0003", "", j); err == nil || !strings.Contains(err.Error(), "reveal it first") {
		t.Fatalf("missing: %v", err)
	}
}

// pull: ключ без права «карточки» — карточки пропускаются, задания берутся; сервис без пути заданий — не ошибка pull.
func TestPullRefusals(t *testing.T) {
	no := &upload.Refused{Status: 403, Detail: "у ключа загрузки нет права забирать карточки"}
	if why, ok := cardsRightMissing(fmt.Errorf("card list: %w", no)); !ok || why != no.Detail {
		t.Fatalf("403: %q %v", why, ok)
	}
	if _, ok := cardsRightMissing(&upload.Refused{Status: 401, Detail: "ключ загрузки не действует"}); ok {
		t.Fatal("401 is not a missing right")
	}
	if !jobsUnsupported(&upload.Refused{Status: 404, Detail: "Not Found"}) {
		t.Fatal("old service: no jobs path")
	}
	if jobsUnsupported(&upload.Refused{Status: 404, Detail: "ключ клиента ffff не привязан к организации"}) || jobsUnsupported(nil) {
		t.Fatal("a refusal by the client key is an error, not an old service")
	}
}
