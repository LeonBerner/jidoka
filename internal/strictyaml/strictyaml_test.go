package strictyaml

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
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

func TestDecodeNamesNoGoTypeOfAPackage(t *testing.T) {
	type server struct{}
	for _, test := range []struct{ name, body, want string }{
		{"a struct", "server: yes\n", "line 1: cannot unmarshal !!str `yes`"},
		{"a pointer", "pointer: yes\n", "line 1: cannot unmarshal !!str `yes`"},
		{"a list", "list: yes\n", "line 1: cannot unmarshal !!str `yes` into a list"},
		{"a map", "map: [yes]\n", "line 1: cannot unmarshal !!seq into a mapping"},
		{"two problems", "server: yes\ncount: many\n", "line 1: cannot unmarshal !!str `yes`; line 2: cannot unmarshal !!str `many` into int"},
		{"a number", "count: many\n", "line 1: cannot unmarshal !!str `many` into int"},
		{"a list of text", "names: one\n", "line 1: cannot unmarshal !!str `one` into []string"},
		{"a map of text", "labels: one\n", "line 1: cannot unmarshal !!str `one` into map[string]string"},
		{"a short value that names a type", "count: ' into a.b'\n", "line 1: cannot unmarshal !!str ` into a.b` into int"},
		{"a short value for a struct", "server: ' into a.b'\n", "line 1: cannot unmarshal !!str ` into a.b`"},
		{"a long value that names a type", "count: x into config.Docker\n", "line 1: cannot unmarshal !!str `x into ...` into int"},
		{"a value of the reader's own message", "own: x into config.Docker\n", "line 1: cannot take x into config.Docker"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var target struct {
				Server  server            `yaml:"server"`
				Pointer *server           `yaml:"pointer"`
				List    []server          `yaml:"list"`
				Map     map[string]server `yaml:"map"`
				Count   int               `yaml:"count"`
				Names   []string          `yaml:"names"`
				Labels  map[string]string `yaml:"labels"`
				Own     ownMessage        `yaml:"own"`
			}
			err := Decode("setup.yaml", []byte(test.body), &target)
			if want := `parse config "setup.yaml": ` + test.want; err == nil || err.Error() != want {
				t.Fatalf("Decode = %v, want %q", err, want)
			}
		})
	}
}

type ownMessage string

func (*ownMessage) UnmarshalYAML(node *yaml.Node) error {
	return &yaml.TypeError{Errors: []string{"line 1: cannot take " + node.Value}}
}
