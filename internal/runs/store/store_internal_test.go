package runstore

import (
	"encoding/json"
	"testing"
)

func TestBoolToInt(t *testing.T) {
	if boolToInt(false) != 0 || boolToInt(true) != 1 {
		t.Fatalf("boolToInt unexpected results")
	}
}

func TestAListOfNamesIsAJSONArrayEvenWhenEmpty(t *testing.T) {
	for _, list := range [][]string{nil, {}, {"a"}, {"a", "b"}} {
		array, err := names(list)
		if err != nil {
			t.Fatal(err)
		}
		var decoded []string
		if err := json.Unmarshal([]byte(array), &decoded); err != nil || len(decoded) != len(list) {
			t.Fatalf("names(%v) = %s, which reads back as %v, err = %v", list, array, decoded, err)
		}
		if len(list) == 0 && array != "[]" {
			t.Fatalf("names(%v) = %s, want []", list, array)
		}
	}
}
