package runner

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

type Credential struct {
	// Name is the variable a step sees, which holds a placeholder. Without
	// File, the value is in the runner's own variable of the same name.
	Name  string   `yaml:"name"`
	Hosts []string `yaml:"hosts"`
	// File holds the value. On Kubernetes the value is the key Name of the
	// Secret instead. It is read at each use, so a new value applies
	// without a restart.
	File string `yaml:"file"`
}

func (c Credential) Value() (string, error) {
	value, source := os.Getenv(c.Name), "the variable "+c.Name
	if c.File != "" {
		body, err := os.ReadFile(c.File)
		if err != nil {
			return "", err
		}
		value, source = string(body), c.File
	}
	value = strings.TrimSpace(value)
	switch {
	case value == "" && c.File == "":
		return "", fmt.Errorf("%s is not set; export it or name a file that holds it with file, remove it from credentials in runner.yaml, or set login: true there to use the logins on this machine", c.Name)
	case value == "":
		return "", fmt.Errorf("%s is empty", source)
	case strings.ContainsAny(value, "\r\n\x00"):
		return "", fmt.Errorf("%s holds more than one line", source)
	}
	return value, nil
}

var environmentName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func ValidEnvironmentName(name string) bool { return environmentName.MatchString(name) }
