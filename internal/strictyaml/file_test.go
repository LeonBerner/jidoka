package strictyaml

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDecodeFileRefusesAFileThatIsTooLarge(t *testing.T) {
	var target struct {
		Run string `yaml:"run"`
	}
	path := filepath.Join(t.TempDir(), "setup.yaml")
	for _, test := range []struct {
		size int
		want string
	}{
		{maxFileBytes, ""},
		{maxFileBytes + 1, `read config "` + path + `": file exceeds 1048576 bytes`},
	} {
		body := "run: make\n"
		if err := os.WriteFile(path, []byte(body+strings.Repeat("#", test.size-len(body))), 0o600); err != nil {
			t.Fatal(err)
		}
		err := DecodeFile(path, &target)
		if (err == nil) != (test.want == "") || (err != nil && err.Error() != test.want) || target.Run != "make" {
			t.Errorf("DecodeFile of %d bytes = %+v, %v, want %q", test.size, target, err, test.want)
		}
	}
}

func TestPathStartsAtTheFolderOfTheFileOrAtHome(t *testing.T) {
	t.Setenv("HOME", "/home/ada")
	for written, want := range map[string]string{
		"data":        "/etc/jidoka/data",
		"../data":     "/etc/data",
		"/srv/data":   "/srv/data",
		"~":           "/home/ada",
		"~/data":      "/home/ada/data",
		"~other/data": "/etc/jidoka/~other/data",
	} {
		if got, err := Path(written, "/etc/jidoka"); err != nil || got != want {
			t.Errorf("Path(%q) = %q, %v, want %q", written, got, err, want)
		}
	}
}
