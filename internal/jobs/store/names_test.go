package jobstore

import (
	"encoding/json"
	"testing"
)

func TestAListOfNamesIsAJSONArrayEvenWhenEmpty(t *testing.T) {
	for _, list := range [][]string{nil, {}, {"a"}, {"a", "b"}} {
		array := names(list)
		var decoded []string
		if err := json.Unmarshal([]byte(array), &decoded); err != nil || len(decoded) != len(list) {
			t.Fatalf("names(%v) = %s, which reads back as %v, err = %v", list, array, decoded, err)
		}
		if len(list) == 0 && array != "[]" {
			t.Fatalf("names(%v) = %s, want []", list, array)
		}
	}
}
