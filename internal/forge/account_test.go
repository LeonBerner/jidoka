package forge

import "testing"

// A login or ID that could change the path an adapter asks for names no
// account, so an adapter answers ErrNoAccount without asking the forge.
func TestOnlyALoginOrIDThatNamesAnAccountIsValid(t *testing.T) {
	for login, want := range map[string]bool{
		"octocat": true, "Octo-Cat": true, "ana_b.c": true, "dependabot[bot]": true,
		"": false, ".": false, "..": false, "a/b": false, `a\b`: false, "a b": false,
		"a?b": false, "a#b": false, "a%2Fb": false, "a\nb": false, "a\x7fb": false,
	} {
		if got := ValidLogin(login); got != want {
			t.Errorf("ValidLogin(%q) = %v, want %v", login, got, want)
		}
	}
	for id, want := range map[string]bool{
		"1": true, "583231": true, "9223372036854775807": true,
		"": false, "0": false, "-1": false, "012": false, "+1": false, "1.0": false, "x": false, "9223372036854775808": false,
	} {
		if got := ValidAccountID(id); got != want {
			t.Errorf("ValidAccountID(%q) = %v, want %v", id, got, want)
		}
	}
}
