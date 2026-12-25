package contract

import "testing"

func TestBaseRef(t *testing.T) {
	if got := BaseRef(""); got != "origin/HEAD" {
		t.Fatalf("BaseRef(\"\") = %q, want origin/HEAD", got)
	}
	if got := BaseRef("develop"); got != "origin/develop" {
		t.Fatalf("BaseRef(\"develop\") = %q, want origin/develop", got)
	}
	if got := BaseRef("release/1.2"); got != "origin/release/1.2" {
		t.Fatalf("BaseRef(\"release/1.2\") = %q, want origin/release/1.2", got)
	}
}
