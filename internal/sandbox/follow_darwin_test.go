package sandbox

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestFollowGivesTheUsualNameOfAPathOnTheDataVolume(t *testing.T) {
	const volume = "/System/Volumes/Data"
	base := canonical(t, t.TempDir())
	linkTo(t, volume+base, filepath.Join(base, "link"))
	for path, want := range map[string]string{
		volume + base:                          base,
		volume + base + "/later/file":          base + "/later/file",
		filepath.Join(base, "link", "later"):   base + "/later",
		volume + "/tsune-test-only-there/file": volume + "/tsune-test-only-there/file",
		volume:                                 volume,
		base + volume:                          base + volume,
	} {
		if resolved, _, err := Follow(path); err != nil || resolved != want {
			t.Errorf("%s gives %s, %v; want %s", path, resolved, err, want)
		}
	}
}

func TestFollowGivesTheUsualNameOfALinkOnTheDataVolume(t *testing.T) {
	base := canonical(t, t.TempDir())
	link := filepath.Join(base, "link")
	linkTo(t, base, link)
	if _, links, err := Follow(dataVolume + link + "/file"); err != nil || !slices.Equal(links, []string{link}) {
		t.Errorf("links = %q, %v; want %q", links, err, link)
	}
}

func TestAPathThatIsNotOnTheDataVolumeKeepsItsLongName(t *testing.T) {
	for _, path := range []string{dataVolume + "/home/me", dataVolume + "/bin/sh"} {
		if got := usual(path); got != path {
			t.Errorf("%s gives %s", path, got)
		}
	}
}
