// Package oscheck — проверка ядра Linux до любой работы с файлами. Рантайм Go на ядре старше 2.6.27 падает при
// первом открытии файла, запуске программы или соединении («fatal error: runtime: netpollinit failed»: нет
// epoll_create1 и eventfd2); проверено на openSUSE 10.3 с ядром 2.6.22. Самое старое ядро, которое Go поддерживал
// (1.21–1.23), — 2.6.32; Go 1.24 официально требует 3.2. Ниже Min dbtun-prep отказывает сразу и понятно; между Min и
// 3.2 решает самопроверка (dbtun-prep selftest, установщик запускает её до установки).
package oscheck

import (
	"fmt"
	"strconv"
	"strings"
)

// Min — самое старое ядро, на котором dbtun-prep запускается: RHEL и OL 6, SLES 11 SP1.
var Min = Version{2, 6, 32}

// Official — минимум Go 1.24; ниже — не отказ, а самопроверка.
var Official = Version{3, 2, 0}

// Version — major.minor.patch ядра.
type Version [3]int

func (v Version) String() string { return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2]) }

// Less — v старше (меньше) w.
func (v Version) Less(w Version) bool {
	for i := range v {
		if v[i] != w[i] {
			return v[i] < w[i]
		}
	}
	return false
}

// Parse разбирает uname -r: «2.6.22.19-0.4-bigsmp» → 2.6.22, «5.14.0-427.el9.x86_64» → 5.14.0. Не разобрать — ok false.
func Parse(release string) (Version, bool) {
	var v Version
	end := strings.IndexFunc(release, func(r rune) bool { return r != '.' && (r < '0' || r > '9') })
	if end >= 0 {
		release = release[:end]
	}
	parts := strings.Split(release, ".")
	if len(parts) < 2 {
		return v, false
	}
	for i := 0; i < 3 && i < len(parts); i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

// Release — uname -r; не Linux — пусто.
func Release() string { return release() }

// Check — ошибка, если ядро Linux старше Min; не Linux или не разобрать — nil.
func Check() error {
	rel := release()
	if rel == "" {
		return nil
	}
	return checkRelease(rel)
}

func checkRelease(rel string) error {
	v, ok := Parse(rel)
	if !ok || !v.Less(Min) {
		return nil
	}
	return fmt.Errorf("Linux kernel %s is too old: dbtun-prep needs %s or newer (RHEL and OL 6, SLES 11 SP1 and later); "+
		"this server is not supported", rel, Min)
}
