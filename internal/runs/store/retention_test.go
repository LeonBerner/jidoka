package runstore

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
)

func TestRetentionQueriesRebindForPostgres(t *testing.T) {
	blobs, blobArgs := expired(time.Time{}, []string{"job-a", "job-b"}, nil)
	checkpoints, checkpointArgs := expired(time.Time{}, []string{"job-a", "job-b"}, []string{"run-a"})
	for _, test := range []struct {
		query string
		args  []any
	}{
		{`DELETE FROM run_activity_events WHERE run IN (` + blobs + `)`, blobArgs},
		{`DELETE FROM run_checkpoints WHERE run IN (` + checkpoints + `)`, checkpointArgs},
	} {
		rebound := database.Postgres.Rebind(test.query)
		if strings.Contains(rebound, "?") {
			t.Fatalf("rebound query still contains '?': %s", rebound)
		}
		for n := 1; n <= len(test.args); n++ {
			if !strings.Contains(rebound, fmt.Sprintf("$%d", n)) {
				t.Fatalf("rebound query is missing postgres placeholder $%d of %d: %s", n, len(test.args), rebound)
			}
		}
		if strings.Contains(rebound, fmt.Sprintf("$%d", len(test.args)+1)) {
			t.Fatalf("rebound query has more placeholders than its %d arguments: %s", len(test.args), rebound)
		}
	}
}

func TestBoolToInt(t *testing.T) {
	if boolToInt(false) != 0 || boolToInt(true) != 1 {
		t.Fatalf("boolToInt unexpected results")
	}
}
