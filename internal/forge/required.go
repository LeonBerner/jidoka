package forge

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// RequiredCheck is a check that the rules of a base branch want. Forgejo's
// rules accept globs, and GitHub's rules name each check exactly.
type RequiredCheck struct {
	Name string
	Glob bool
}

func (r RequiredCheck) matches(name string) bool {
	if !r.Glob {
		return r.Name == name
	}
	pattern, err := globPattern(r.Name)
	return err == nil && pattern.MatchString(name)
}

// NotRun names each required check that matches no check of checks, in the
// order of required. A glob that does not compile matches nothing.
func NotRun(required []RequiredCheck, checks []Check) []string {
	var missing []string
	for _, want := range required {
		ran := slices.ContainsFunc(checks, func(check Check) bool { return want.matches(check.Name) })
		if !ran && !slices.Contains(missing, want.Name) {
			missing = append(missing, want.Name)
		}
	}
	return missing
}

// NotRunRule is how UnmetRules names a required check with no run.
func NotRunRule(name string) string {
	return fmt.Sprintf("the required check %q has not run", name)
}

// globPattern reads a glob as Forgejo does, where * and ? also match a slash.
// It knows *, ?, [...] with ! or ^ to negate, {a,b} and \ to escape.
func globPattern(glob string) (*regexp.Regexp, error) {
	var out strings.Builder
	out.WriteString("^")
	depth := 0
	for i := 0; i < len(glob); i++ {
		switch c := glob[i]; c {
		case '*':
			out.WriteString(".*")
		case '?':
			out.WriteString(".")
		case '\\':
			if i+1 < len(glob) {
				i++
				out.WriteString(regexp.QuoteMeta(glob[i : i+1]))
			} else {
				out.WriteString(`\\`)
			}
		case '[':
			end := strings.IndexByte(glob[i+1:], ']')
			if end < 0 {
				out.WriteString(`\[`)
				continue
			}
			class := glob[i+1 : i+1+end]
			i += end + 1
			out.WriteString("[")
			if strings.HasPrefix(class, "!") || strings.HasPrefix(class, "^") {
				out.WriteString("^")
				class = class[1:]
			}
			out.WriteString(strings.ReplaceAll(class, `\`, `\\`))
			out.WriteString("]")
		case '{':
			depth++
			out.WriteString("(?:")
		case '}':
			if depth == 0 {
				out.WriteString(`\}`)
				continue
			}
			depth--
			out.WriteString(")")
		case ',':
			if depth == 0 {
				out.WriteString(",")
				continue
			}
			out.WriteString("|")
		default:
			out.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	out.WriteString("$")
	return regexp.Compile(out.String())
}
