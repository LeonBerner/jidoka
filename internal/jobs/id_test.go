package jobs

import "testing"

const wholeID = "j_5be2d863b6ca1daf"

func TestAPersonNamesAJobByTheStartOfItsIDOrItsBranch(t *testing.T) {
	for name, want := range map[string]IDPrefix{
		wholeID: wholeID, wholeID[2:]: wholeID, "tsune/" + wholeID: wholeID,
		"j_5be2": "j_5be2", "5be2": "j_5be2", "tsune/j_5be2": "j_5be2",
		"": "", "j_": "", "5be": "", "j_j_5be2": "", "5BE2": "", "5be2_": "", "5be2%": "", "main": "", "run_5be2": "", "tsune/tsune/" + wholeID: "", " 5be2": "", "5be2\n": "",
	} {
		if got, err := IDPrefixOf(name); got != want || (err == nil) != (want != "") {
			t.Errorf("%q names %q (%v), want %q", name, got, err, want)
		}
	}
}

func TestTheStartOfAnIDOfTheAPIHasItsFirstTwoCharacters(t *testing.T) {
	for text, valid := range map[string]bool{wholeID: true, "j_5be2": true, "5be2": false, "tsune/" + wholeID: false, "j_5be": false, "j_5bEf": false} {
		if got, err := ParseIDPrefix(text); (err == nil) != valid || valid && string(got) != text {
			t.Errorf("%q gives %q (%v), want valid = %v", text, got, err, valid)
		}
	}
}

func TestOnlyAWholeIDNamesOneJob(t *testing.T) {
	if !IDPrefix(wholeID).IsWhole() || IDPrefix(wholeID[:17]).IsWhole() {
		t.Error("want only the ID with each of its characters to be whole")
	}
	if start := IDPrefix("j_5be2"); !start.Matches(wholeID) || start.Matches("j_c0ffee0123456789") || start.Matches("") {
		t.Error("want the start to match only an ID that starts with it")
	}
}

func TestAnIDAndItsBranchFollowTheRuleOfAName(t *testing.T) {
	if branch := BranchOf(wholeID); branch != "tsune/"+wholeID {
		t.Errorf("the branch is %q", branch)
	}
	if named, err := IDPrefixOf(BranchOf(wholeID)); err != nil || string(named) != wholeID || !named.IsWhole() {
		t.Errorf("the branch names %q (%v), want %s", named, err, wholeID)
	}
}
