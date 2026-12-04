package pseud

import "testing"

func TestPGNorm(t *testing.T) {
	for exact, norm := range map[string]string{"orders": "ORDERS", "_tmp$1": "_TMP$1", "Orders": "q:Orders",
		"ORDERS": "q:ORDERS", "order lines": "q:order lines", "заказы": "q:заказы", "1st": "q:1st"} {
		if got := PGNorm(exact); got != norm {
			t.Errorf("PGNorm(%q) = %q, want %q", exact, got, norm)
		}
		if back := PGExact(norm); back != exact {
			t.Errorf("PGExact(%q) = %q, want %q", norm, back, exact)
		}
	}
}
