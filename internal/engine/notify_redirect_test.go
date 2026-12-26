package engine_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/runs"
)

func TestTheAddressOfTheWebhookStaysASecret(t *testing.T) {
	for where, host := range map[string]string{"another port": "127.0.0.1", "another host": "localhost"} {
		for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
			t.Run(where+" with "+http.StatusText(status), func(t *testing.T) {
				spy := newWebhookSpy(t, http.StatusOK)
				other := strings.Replace(spy.server.URL, "127.0.0.1", host, 1)
				hook := httptest.NewServer(http.RedirectHandler(other+"/private-page?state=private-state", status))
				t.Cleanup(hook.Close)
				var log bytes.Buffer
				e := newEngine(t)
				e.NotifyWebhook, e.Log = hook.URL+"/services/private-hook", &log
				job := newPrivateJob(t, e, "Webhook that redirects")
				complete(t, e, assignRun(t, e).RunID, runnerv1.Completion{State: string(runs.Failed), Error: "exit 1"})

				deliver(t, e)

				if posts := spy.snapshot(); len(posts) != 0 {
					t.Errorf("%s got %d calls, want none", other, len(posts))
				}
				row := webhookRow(t, e, job.ID)
				if row.DeliveredAt != nil || !strings.Contains(row.LastError, "it redirects to "+other) {
					t.Errorf("the message is delivered at %v with the error %q, want it kept with an error that names %s", row.DeliveredAt, row.LastError, other)
				}
				if said := log.String() + row.LastError; strings.Contains(said, "private-") {
					t.Errorf("the log and the error are %q, which shows more than the host", said)
				}
			})
		}
	}
}

func TestAReceiverThatTakesThePostAndRedirectsGetsItOnce(t *testing.T) {
	for where, host := range map[string]string{"the same address": "", "another port": "127.0.0.1", "another host": "localhost", "no address": "none"} {
		for _, status := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther} {
			t.Run(where+" with "+http.StatusText(status), func(t *testing.T) {
				spy := newWebhookSpy(t, http.StatusOK)
				var target string
				var calls atomic.Int64
				hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					if target == "" {
						w.WriteHeader(status)
						return
					}
					http.Redirect(w, r, target+"/private-page?state=private-state", status)
				}))
				t.Cleanup(hook.Close)
				names := "no address"
				switch host {
				case "none":
				case "":
					target = hook.URL
				default:
					target = strings.Replace(spy.server.URL, "127.0.0.1", host, 1)
				}
				if target != "" {
					names = strings.TrimPrefix(target, "http://")
				}
				var log bytes.Buffer
				e := newEngine(t)
				e.NotifyWebhook, e.Log = hook.URL+"/services/private-hook", &log
				job := newPrivateJob(t, e, "Webhook that takes the post")
				complete(t, e, assignRun(t, e).RunID, runnerv1.Completion{State: string(runs.Failed), Error: "exit 1"})

				for round := range 4 {
					later(e, time.Duration(round)*2*time.Hour)
					deliver(t, e)
				}

				if calls.Load() != 1 || len(spy.snapshot()) != 0 {
					t.Errorf("the receiver got %d calls and the other address %d, want one post and no more", calls.Load(), len(spy.snapshot()))
				}
				if row := webhookRow(t, e, job.ID); row.DeliveredAt == nil {
					t.Errorf("the message waits for another try with the error %q, want it dropped", row.LastError)
				}
				if said := log.String(); !strings.Contains(said, "redirect") || !strings.Contains(said, names) || strings.Contains(said, "private-") {
					t.Errorf("the log is %q, want it to say that the receiver redirects to %s, with no path and no query", said, names)
				}
			})
		}
	}
}
