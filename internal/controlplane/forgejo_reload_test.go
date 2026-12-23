package controlplane_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
)

func TestReloadAppliesForgejoIssueSettingsLive(t *testing.T) {
	t.Setenv("FORGEJO_TOKEN", "forgejo-token")
	forgejo := newForgejo(t)
	r := startReloadable(t, planetest.Options{})
	write := func(issues string) {
		r.configure(t, "forges:\n  - host: "+forgejoHost+"\n    kind: forgejo\n    handle: jidoka\n    repositories: [owner/app, owner/other]\n    api_url: "+forgejo.APIURL()+"\n    token_env: FORGEJO_TOKEN\n"+issues)
	}
	asked := func(repository string) (polls []string) {
		return slices.DeleteFunc(forgejo.Calls(), func(call string) bool { return !strings.Contains(call, "/repos/"+repository+"/issues?") })
	}
	pollsAfter := func(before int) []string {
		t.Helper()
		for deadline := time.Now().Add(soon); len(asked("owner/other")) <= before; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("no new poll of owner/other: %q", forgejo.Calls())
			}
		}
		return asked("owner/other")[before:]
	}
	quiet := func(what string, reload func()) {
		t.Helper()
		before := -1
		for count := len(asked("owner/other")); count != before; count = len(asked("owner/other")) {
			before = count
			time.Sleep(100 * time.Millisecond)
		}
		reload()
		time.Sleep(100 * time.Millisecond)
		if after := asked("owner/other"); len(after) != before {
			t.Fatalf("%s started a poller: %q", what, after[before:])
		}
	}

	quiet("a forge with no issues block", func() { write(""); r.reload(t) })

	write("    issues:\n      repositories: [owner/other]\n      poll_seconds: 15\n")
	r.reload(t)
	pollsAfter(0)
	if polled := asked("owner/app"); len(polled) != 0 {
		t.Fatalf("a repository that is not in the list was polled: %q", polled)
	}
	quiet("a reload with no change", func() { r.reload(t) })

	before := len(asked("owner/other"))
	write("    issues:\n      label: agent\n      repositories: [owner/other]\n      poll_seconds: 15\n")
	r.changes(t, "forges: changed "+forgejoHost+" (issues)")
	if polled := pollsAfter(before); !strings.Contains(polled[0], "labels=agent") {
		t.Fatalf("the new poller asked %q, want the label agent", polled)
	}

	quiet("a refused reload", func() {
		write("    issues:\n      pipeline: missing\n")
		r.refuses(t, `forges[0].issues.pipeline "missing" is not in the factory`)
	})
	quiet("a forge that lost its issues block", func() { write(""); r.reload(t) })
}
