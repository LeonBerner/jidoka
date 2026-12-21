package factory

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// A nil list in PushGuard takes the default from Policy. An empty one does not.
type PushGuard struct {
	Protect, Allow []string
	MaxFiles       *int
	MaxBytes       *int64
	Scanner        *string
}

func (g PushGuard) over(base PushGuard) PushGuard {
	if g.Protect == nil {
		g.Protect = base.Protect
	}
	if g.Allow == nil {
		g.Allow = base.Allow
	}
	if g.MaxFiles == nil {
		g.MaxFiles = base.MaxFiles
	}
	if g.MaxBytes == nil {
		g.MaxBytes = base.MaxBytes
	}
	if g.Scanner == nil {
		g.Scanner = base.Scanner
	}
	return g
}

func (g PushGuard) Policy() runnerv1.PushGuard {
	policy := ship.DefaultPushGuard()
	if g.Protect != nil {
		policy.Protect = slices.Clone(g.Protect)
	}
	policy.Allow = slices.Clone(g.Allow)
	if g.MaxFiles != nil {
		policy.MaxFiles = *g.MaxFiles
	}
	if g.MaxBytes != nil {
		policy.MaxBytes = *g.MaxBytes
	}
	if g.Scanner != nil {
		policy.Scanner = *g.Scanner
	}
	return policy
}

type pushGuardYAML struct {
	Protect  []string `yaml:"protect"`
	Allow    []string `yaml:"allow"`
	MaxFiles *int     `yaml:"max_files"`
	MaxBytes *int64   `yaml:"max_bytes"`
	Scanner  *string  `yaml:"scanner"`
}

func parsePushGuard(written pushGuardYAML) (PushGuard, error) {
	for _, list := range []struct {
		name     string
		patterns []string
	}{{"protect", written.Protect}, {"allow", written.Allow}} {
		for _, pattern := range list.patterns {
			if err := checkPathPattern(pattern); err != nil {
				return PushGuard{}, fmt.Errorf("push_guard.%s: %q %w", list.name, pattern, err)
			}
		}
	}
	if written.MaxFiles != nil && *written.MaxFiles < 1 {
		return PushGuard{}, fmt.Errorf("push_guard.max_files must be at least 1, not %d", *written.MaxFiles)
	}
	if written.MaxBytes != nil && *written.MaxBytes < 1 {
		return PushGuard{}, fmt.Errorf("push_guard.max_bytes must be at least 1, not %d", *written.MaxBytes)
	}
	guard := PushGuard{Protect: written.Protect, Allow: written.Allow, MaxFiles: written.MaxFiles, MaxBytes: written.MaxBytes}
	if written.Scanner != nil {
		scanner := strings.TrimSpace(*written.Scanner)
		if strings.ContainsRune(scanner, '\x00') {
			return PushGuard{}, errors.New("push_guard.scanner must not hold a NUL byte")
		}
		guard.Scanner = &scanner
	}
	return guard, nil
}

func checkPathPattern(pattern string) error {
	if strings.TrimSpace(pattern) == "" || strings.ContainsRune(pattern, '\x00') {
		return errors.New("is not a path pattern")
	}
	if strings.HasPrefix(pattern, "/") || slices.Contains(strings.Split(pattern, "/"), "..") {
		return errors.New("must be a path inside the repository, from its root, such as **/package.json")
	}
	if _, err := path.Match(pattern, ""); err != nil {
		return errors.New("is not a pattern git can read: close each [ and end no pattern with a backslash")
	}
	return nil
}
