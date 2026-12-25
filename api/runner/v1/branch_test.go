package runnerv1

import (
	"strings"
	"testing"
)

func TestValidateBaseSHA(t *testing.T) {
	for _, sha := range []string{"", strings.Repeat("a", 40), strings.Repeat("0", 64)} {
		if err := ValidateBaseSHA(sha); err != nil {
			t.Errorf("ValidateBaseSHA(%q) = %v, want nil", sha, err)
		}
	}
	for _, sha := range []string{"abc1234", strings.Repeat("A", 40), strings.Repeat("g", 40), "-" + strings.Repeat("a", 39), strings.Repeat("a", 41)} {
		if err := ValidateBaseSHA(sha); err == nil {
			t.Errorf("ValidateBaseSHA(%q) = nil, want an error", sha)
		}
	}
}

func TestValidateBaseBranch(t *testing.T) {
	valid := []string{
		"",
		"main",
		"develop",
		"staging",
		"release/1.2",
		"feature/my_branch-1.0",
		"team/sub/topic",
		"v2.0+rc1",
	}
	for _, branch := range valid {
		if err := ValidateBaseBranch(branch); err != nil {
			t.Errorf("ValidateBaseBranch(%q) = %v, want nil", branch, err)
		}
	}

	invalid := []string{
		"-bad",
		"--orphan",
		"..",
		"a..b",
		"foo/../bar",
		" ",
		" main",
		"main ",
		"my branch",
		"dev\tbranch",
		"dev\nbranch",
		"dev\rbranch",
		"dev\x00branch",
		"dev\x1fbranch",
		"dev\x7fbranch",
		".hidden",
		"foo/.hidden",
		"foo.",
		"foo./bar",
		"foo.lock",
		"foo/bar.lock",
		"/leading",
		"trailing/",
		"a//b",
		"a~1",
		"a^2",
		"a:b",
		"a?b",
		"a*b",
		"a[0]",
		`a\b`,
		"a@{0}",
		"@",
		"HEAD",
		"\xff\xfe",
		strings.Repeat("a", maxBaseBranchBytes+1),
	}
	for _, branch := range invalid {
		if err := ValidateBaseBranch(branch); err == nil {
			t.Errorf("ValidateBaseBranch(%q) = nil, want error", branch)
		}
	}
}
