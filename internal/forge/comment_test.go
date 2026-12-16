package forge

import "testing"

func TestMarkEndsABodyWithTheMarkerOnce(t *testing.T) {
	marked := Mark("Merged.\n")
	if want := "Merged.\n\n" + Marker; marked != want {
		t.Fatalf("Mark = %q, want %q", marked, want)
	}
	if again := Mark(marked); again != marked {
		t.Fatalf("Mark of a marked body = %q, want it unchanged", again)
	}
	if Marked("Merged.") || !Marked(marked) {
		t.Fatal("Marked does not tell Jidoka's comment from a person's")
	}
}
