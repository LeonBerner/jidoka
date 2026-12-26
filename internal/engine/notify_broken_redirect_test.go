package engine_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/runs"
)

func TestAWebhookThatRedirectsToABrokenAddress(t *testing.T) {
	for status, dropped := range map[int]bool{http.StatusFound: true, http.StatusTemporaryRedirect: false} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Location", "http://[private-broken/private-page")
				w.WriteHeader(status)
			}))
			t.Cleanup(hook.Close)
			var log bytes.Buffer
			e := newEngine(t)
			e.NotifyWebhook, e.Log = hook.URL+"/services/private-hook", &log
			job := newPrivateJob(t, e, "Webhook that redirects")
			complete(t, e, assignRun(t, e).RunID, runnerv1.Completion{State: string(runs.Failed), Error: "exit 1"})

			deliver(t, e)

			if row := webhookRow(t, e, job.ID); (row.DeliveredAt != nil) != dropped {
				t.Errorf("the message ended at %v with the error %q, want it dropped: %t", row.DeliveredAt, row.LastError, dropped)
			}
			if said := log.String(); !strings.Contains(said, "an address that is not valid") || strings.Contains(said, "private-") {
				t.Errorf("the log is %q, want it to say that the address is not valid, and not show it", said)
			}
		})
	}
}
