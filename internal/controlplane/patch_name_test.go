package controlplane

import "testing"

func TestPatchNameKeepsOnlySafeCharacters(t *testing.T) {
	if got := patchName(`j_1"; x=y`); got != "j_1xy.patch" {
		t.Fatalf("name = %q", got)
	}
	if got := patchName(`"`); got != "change.patch" {
		t.Fatalf("name = %q", got)
	}
}
