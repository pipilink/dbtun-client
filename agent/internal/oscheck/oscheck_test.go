package oscheck

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for rel, want := range map[string]Version{
		"2.6.22.19-0.4-bigsmp":         {2, 6, 22}, // openSUSE 10.3
		"2.6.18-419.el5":               {2, 6, 18}, // RHEL 5
		"2.6.32-754.35.1.el6.x86_64":   {2, 6, 32}, // RHEL 6
		"3.0.101-108.13-default":       {3, 0, 101},
		"5.14.0-427.13.1.el9_4.x86_64": {5, 14, 0},
		"6.8":                          {6, 8, 0},
		"7.0.14-linuxkit":              {7, 0, 14},
	} {
		got, ok := Parse(rel)
		if !ok || got != want {
			t.Errorf("Parse(%q) = %v %v, want %v", rel, got, ok, want)
		}
	}
	for _, bad := range []string{"", "6", "x.y", "-generic"} {
		if _, ok := Parse(bad); ok {
			t.Errorf("Parse(%q): ok", bad)
		}
	}
}

func TestCheckRelease(t *testing.T) {
	for _, rel := range []string{"2.6.22.19-0.4-bigsmp", "2.6.18-419.el5", "2.6.31"} {
		err := checkRelease(rel)
		if err == nil || !strings.Contains(err.Error(), "too old") || !strings.Contains(err.Error(), rel) {
			t.Errorf("%s: %v", rel, err)
		}
	}
	for _, rel := range []string{"2.6.32-754.el6.x86_64", "3.0.101-default", "5.14.0", "unknown"} {
		if err := checkRelease(rel); err != nil {
			t.Errorf("%s: %v", rel, err)
		}
	}
	if !(Version{2, 6, 32}).Less(Official) || Min.Less(Version{2, 6, 32}) {
		t.Error("Min and Official order")
	}
}

func TestCheckHere(t *testing.T) {
	if err := Check(); err != nil {
		t.Fatal(err)
	}
}
