package strictyaml

import (
	"strings"
	"testing"
)

func TestDecodeNamesWhatItRefuses(t *testing.T) {
	for _, test := range []struct{ name, body, want string }{
		{"an unknown key", "run: make\nkeys: [go.sum]\n", "unknown key keys on line 2"},
		{"a second document", "run: make\n---\nrun: test\n", "only one YAML document is allowed"},
		{"a value of another type", "run: [make]\n", "line 1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var target struct {
				Run string `yaml:"run"`
			}
			err := Decode("setup.yaml", []byte(test.body), &target)
			if err == nil || !strings.Contains(err.Error(), test.want) || !strings.Contains(err.Error(), "setup.yaml") {
				t.Fatalf("Decode = %v, want an error with %q and the file", err, test.want)
			}
		})
	}
}

func TestDecodeLeavesTheTargetOfAnEmptyFileAsItIs(t *testing.T) {
	target := struct{ Run string }{"make"}
	if err := Decode("setup.yaml", nil, &target); err != nil || target.Run != "make" {
		t.Fatalf("Decode = %+v, %v, want the target unchanged", target, err)
	}
}
