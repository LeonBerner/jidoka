// Package strictyaml decodes one YAML document and refuses a key that the target does not have.
package strictyaml

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

var (
	unknownField = regexp.MustCompile(`^line (\d+): field (\S+) not found in type`)
	goTypeName   = regexp.MustCompile(`(?s)^(line \d+: cannot unmarshal .*) into ((?:\*|\[\d*\]|map\[[\w.]+\])*)\w+\.\w+$`)
)

func Decode(path string, body []byte, target any) error {
	decoder := yaml.NewDecoder(bytes.NewReader(body))
	decoder.KnownFields(true)
	err := decoder.Decode(target)
	if errors.Is(err, io.EOF) {
		return nil
	}
	var typeError *yaml.TypeError
	if errors.As(err, &typeError) {
		problems := make([]string, 0, len(typeError.Errors))
		for _, problem := range typeError.Errors {
			if match := unknownField.FindStringSubmatch(problem); match != nil {
				problem = fmt.Sprintf("unknown key %s on line %s", match[2], match[1])
			}
			if match := goTypeName.FindStringSubmatch(problem); match != nil {
				problem = match[1]
				if strings.HasPrefix(match[2], "[") {
					problem += " into a list"
				} else if strings.HasPrefix(match[2], "map[") {
					problem += " into a mapping"
				}
			}
			problems = append(problems, problem)
		}
		return fmt.Errorf("parse config %q: %s", path, strings.Join(problems, "; "))
	}
	if err != nil {
		return fmt.Errorf("parse config %q: %w", path, err)
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return fmt.Errorf("parse config %q: only one YAML document is allowed", path)
	}
	return nil
}
