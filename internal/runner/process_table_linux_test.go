package runner

import "testing"

func TestParseProcStat(t *testing.T) {
	for _, test := range []struct {
		stat          string
		parent, group int
		ok            bool
	}{
		{stat: "42 (sh) S 7 42 42 0 -1", parent: 7, group: 42, ok: true},
		{stat: "42 (a) b) (c) R 9 13 13 0", parent: 9, group: 13, ok: true},
		{stat: "42 (sh S 7 42", ok: false},
		{stat: "42 (sh) S 7", ok: false},
		{stat: "42 (sh) S x 42", ok: false},
	} {
		parent, group, ok := parseProcStat([]byte(test.stat))
		if parent != test.parent || group != test.group || ok != test.ok {
			t.Errorf("parseProcStat(%q) = %d, %d, %t", test.stat, parent, group, ok)
		}
	}
}
