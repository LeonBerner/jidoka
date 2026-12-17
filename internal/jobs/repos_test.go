package jobs

import (
	"slices"
	"testing"
)

func TestReposNarrowToOneAndNeverWiden(t *testing.T) {
	for _, test := range []struct {
		name  string
		repos Repos
		in    string
		every bool
		want  []string
	}{
		{name: "none"},
		{name: "one of none", in: "a/b"},
		{name: "every", repos: EveryRepo(), every: true},
		{name: "one of every", repos: EveryRepo(), in: "a/b", want: []string{"a/b"}},
		{name: "some", repos: OnlyRepos("a/b", "a/c"), want: []string{"a/b", "a/c"}},
		{name: "one of some", repos: OnlyRepos("a/b", "a/c"), in: "a/c", want: []string{"a/c"}},
		{name: "another than some", repos: OnlyRepos("a/b"), in: "a/c"},
	} {
		if got := test.repos.In(test.in); got.Every() != test.every || !slices.Equal(got.Names(), test.want) {
			t.Errorf("%s: In(%q) = %+v, want %q", test.name, test.in, got, test.want)
		}
	}
}
