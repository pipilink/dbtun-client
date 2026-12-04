// Package registry — схемы классов по выпускам коллектора, встроенные в dbtun-prep (pseudonymization.md, 5, шаг 1).
// Файлы schemas/<субд>-<версия>.json пишет сборщик коллектора (collector/build/build.py).
package registry

import (
	"embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

//go:embed schemas/*.json
var files embed.FS

// Column — колонка схемы вывода.
type Column struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Class  string `json:"class"`
	MaxLen int    `json:"max_len,omitempty"`
	Unit   string `json:"unit,omitempty"`
}

// Check — схема одной проверки.
type Check struct {
	Title   string   `json:"title"`
	Pack    string   `json:"pack"`
	Schema  int      `json:"schema"`
	Columns []Column `json:"columns"`
}

// Release — схемы одного выпуска коллектора.
type Release struct {
	Format    string `json:"format"`
	Collector struct {
		DBMS    string `json:"dbms"`
		Version string `json:"version"`
	} `json:"collector"`
	Checks map[string]Check `json:"checks"`
}

// Get возвращает выпуск; неизвестный выпуск — ошибка.
func Get(dbms, version string) (*Release, error) {
	data, err := files.ReadFile("schemas/" + dbms + "-" + version + ".json")
	if err != nil {
		return nil, fmt.Errorf("unknown collector release %s %s (known: %s)", dbms, version, strings.Join(Known(), ", "))
	}
	var r Release
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, err
	}
	if r.Format != "dbtun-schemas/1" {
		return nil, fmt.Errorf("release %s %s: unknown schemas format %q", dbms, version, r.Format)
	}
	return &r, nil
}

// Known — список встроенных выпусков.
func Known() []string {
	entries, _ := files.ReadDir("schemas")
	var out []string
	for _, e := range entries {
		out = append(out, strings.TrimSuffix(e.Name(), ".json"))
	}
	sort.Strings(out)
	return out
}
