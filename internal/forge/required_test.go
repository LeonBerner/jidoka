package forge

import (
	"slices"
	"testing"
)

func TestNotRunNamesEachRequiredCheckThatMatchesNoCheck(t *testing.T) {
	checks := []Check{{Name: "lint/unit", State: CheckPass}, {Name: "ci / test", State: CheckFail}, {Name: "a*b"}}
	for _, test := range []struct {
		name     string
		required []RequiredCheck
		want     []string
	}{
		{"nothing required", nil, nil},
		{"exact names", []RequiredCheck{{Name: "ci / test"}, {Name: "build"}}, []string{"build"}},
		{"an exact name is no glob", []RequiredCheck{{Name: "lint/*"}, {Name: "a*b"}}, []string{"lint/*"}},
		{"a star crosses a slash", []RequiredCheck{{Name: "lint/*", Glob: true}, {Name: "*test", Glob: true}}, nil},
		{"a glob that matches nothing", []RequiredCheck{{Name: "build*", Glob: true}}, []string{"build*"}},
		{"a question mark, a class and braces", []RequiredCheck{{Name: "lint/u?it", Glob: true}, {Name: "[!x]i / test", Glob: true}, {Name: "{ci,cd} / {test,build}", Glob: true}}, nil},
		{"a class that excludes the check", []RequiredCheck{{Name: "[!c]i / test", Glob: true}}, []string{"[!c]i / test"}},
		{"an escaped star", []RequiredCheck{{Name: `a\*b`, Glob: true}, {Name: `lint\*`, Glob: true}}, []string{`lint\*`}},
		{"each name once", []RequiredCheck{{Name: "build"}, {Name: "build"}}, []string{"build"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := NotRun(test.required, checks); !slices.Equal(got, test.want) {
				t.Fatalf("NotRun = %q, want %q", got, test.want)
			}
		})
	}
}
