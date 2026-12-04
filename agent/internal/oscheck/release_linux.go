//go:build linux

package oscheck

import "syscall"

// release — uname -r прямым вызовом: чтение /proc на старом ядре уронило бы рантайм (открытие файла — netpoll).
func release() string {
	var u syscall.Utsname
	if syscall.Uname(&u) != nil {
		return ""
	}
	return cstr(u.Release[:])
}

// cstr — поле utsname до нуля: int8 на 386, amd64, arm64; uint8 на ppc64le.
func cstr[T int8 | uint8](a []T) string {
	b := make([]byte, 0, len(a))
	for _, c := range a {
		if c == 0 {
			break
		}
		b = append(b, byte(c))
	}
	return string(b)
}
