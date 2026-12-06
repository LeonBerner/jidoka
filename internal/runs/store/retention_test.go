package runstore

import "testing"

func TestBoolToInt(t *testing.T) {
	if boolToInt(false) != 0 || boolToInt(true) != 1 {
		t.Fatalf("boolToInt unexpected results")
	}
}
