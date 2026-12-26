package revision_test

import (
	"testing"

	"github.com/LeonBerner/tsune/api/tsune/revision"
)

func TestCheckNamesTheSideToUpdate(t *testing.T) {
	client := revision.Side{Revision: 40, OldestAccepted: 30}
	for _, test := range []struct {
		name   string
		server revision.Side
		want   revision.Verdict
	}{
		{"the same revisions", client, revision.Compatible},
		{"an older server that the client still accepts", revision.Side{Revision: 35, OldestAccepted: 25}, revision.Compatible},
		{"the oldest server that the client accepts", revision.Side{Revision: 30, OldestAccepted: 20}, revision.Compatible},
		{"a server one revision too old", revision.Side{Revision: 29, OldestAccepted: 20}, revision.UpdateServer},
		{"a server that reports no revision", revision.Side{}, revision.UpdateServer},
		{"a newer server that still accepts the client", revision.Side{Revision: 45, OldestAccepted: 35}, revision.Compatible},
		{"a newer server for which the client is the oldest", revision.Side{Revision: 50, OldestAccepted: 40}, revision.Compatible},
		{"a newer server that needs a client one revision newer", revision.Side{Revision: 50, OldestAccepted: 41}, revision.UpdateClient},
	} {
		if got := revision.Check(client, test.server); got != test.want {
			t.Errorf("%s: Check(%+v, %+v) = %v, want %v", test.name, client, test.server, got, test.want)
		}
	}
}

func TestTheSideToUpdateIsAlwaysTheOlderOne(t *testing.T) {
	const newest = 6
	verdicts := map[revision.Verdict]int{}
	for clientRevision := int32(1); clientRevision <= newest; clientRevision++ {
		for serverRevision := int32(1); serverRevision <= newest; serverRevision++ {
			for oldestServer := int32(1); oldestServer <= clientRevision; oldestServer++ {
				for oldestClient := int32(1); oldestClient <= serverRevision; oldestClient++ {
					client := revision.Side{Revision: clientRevision, OldestAccepted: oldestServer}
					server := revision.Side{Revision: serverRevision, OldestAccepted: oldestClient}
					verdict := revision.Check(client, server)
					verdicts[verdict]++
					if verdict == revision.UpdateClient && clientRevision >= serverRevision || verdict == revision.UpdateServer && serverRevision >= clientRevision {
						t.Fatalf("Check(%+v, %+v) = %v, which updates the side that is not older", client, server, verdict)
					}
					accepted := clientRevision >= oldestClient && serverRevision >= oldestServer
					if accepted != (verdict == revision.Compatible) {
						t.Fatalf("Check(%+v, %+v) = %v, but accepted by both = %v", client, server, verdict, accepted)
					}
				}
			}
		}
	}
	for _, verdict := range []revision.Verdict{revision.Compatible, revision.UpdateClient, revision.UpdateServer} {
		if verdicts[verdict] == 0 {
			t.Errorf("no pair got the verdict %v", verdict)
		}
	}
}

func TestAClientAndAServerOfOneVersionWorkTogether(t *testing.T) {
	client, server := revision.Client(), revision.Server()
	if got := revision.Check(client, server); got != revision.Compatible {
		t.Fatalf("Check(%+v, %+v) = %v, want them to work together", client, server, got)
	}
	if client.Revision != server.Revision {
		t.Errorf("the client has revision %d and the server %d, want one revision in one version", client.Revision, server.Revision)
	}
	for name, side := range map[string]revision.Side{"client": client, "server": server} {
		if side.OldestAccepted < 1 || side.OldestAccepted > side.Revision {
			t.Errorf("the %s has %+v, want the oldest accepted revision from 1 up to its own, because 0 means that a server reported none", name, side)
		}
	}
}
