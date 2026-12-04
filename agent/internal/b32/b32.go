// Package b32 — base32 Crockford без выравнивания: тела псевдонимов и фраза восстановления.
package b32

import (
	"errors"
	"strings"
)

// Alphabet — 0-9 A-Z без I L O U.
const Alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// Encode кодирует байты старшими битами вперёд; хвост дополняется нулями до 5 бит.
func Encode(b []byte) string {
	var sb strings.Builder
	sb.Grow((len(b)*8 + 4) / 5)
	var buf uint32
	bits := 0
	for _, x := range b {
		buf = buf<<8 | uint32(x)
		bits += 8
		for bits >= 5 {
			bits -= 5
			sb.WriteByte(Alphabet[(buf>>uint(bits))&31])
		}
		buf &= (1 << uint(bits)) - 1
	}
	if bits > 0 {
		sb.WriteByte(Alphabet[(buf<<uint(5-bits))&31])
	}
	return sb.String()
}

// Decode принимает строку без разделителей; регистр не важен, O читается как 0, I и L — как 1.
// Возвращает n байт; лишние младшие биты должны быть нулевыми.
func Decode(s string, n int) ([]byte, error) {
	out := make([]byte, 0, n)
	var buf uint32
	bits := 0
	for _, r := range strings.ToUpper(s) {
		switch r {
		case 'O':
			r = '0'
		case 'I', 'L':
			r = '1'
		}
		v := strings.IndexRune(Alphabet, r)
		if v < 0 {
			return nil, errors.New("invalid character in base32 string")
		}
		buf = buf<<5 | uint32(v)
		bits += 5
		if bits >= 8 {
			bits -= 8
			out = append(out, byte(buf>>uint(bits)))
			buf &= (1 << uint(bits)) - 1
		}
	}
	if len(out) != n {
		return nil, errors.New("wrong length")
	}
	if buf != 0 {
		return nil, errors.New("non-zero padding bits")
	}
	return out, nil
}
