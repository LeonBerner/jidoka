package runnerv1

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var labelPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// NormalizeLabels gives labels one form, because a runner and a run compare them as text.
func NormalizeLabels(labels []string) ([]string, error) {
	if len(labels) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(labels))
	normalized := make([]string, 0, len(labels))
	for _, raw := range labels {
		label := strings.ToLower(strings.TrimSpace(raw))
		if !labelPattern.MatchString(label) {
			return nil, fmt.Errorf("invalid label %q: must start with a letter or digit and contain only letters, digits, dots, hyphens and underscores", raw)
		}
		if _, ok := seen[label]; ok {
			continue
		}
		seen[label] = struct{}{}
		normalized = append(normalized, label)
	}
	slices.Sort(normalized)
	return normalized, nil
}
