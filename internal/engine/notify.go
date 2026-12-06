package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

const (
	defaultNotifyTimeout = 10 * time.Second
	maxNotifyInFlight    = 16
)

// Notifier tells someone when a job needs a person: when it pauses at an
// approval gate, its pull request waits for a person, or the job fails.
// Implementations must not block the caller or fail the job.
type Notifier interface {
	Notify(job jobstore.Job)
}

// Notification is the JSON message posted to notify.webhook when a job needs a
// person. Only job metadata (and the static gate message from the pipeline) is
// included; question text, prompts, gate details and agent output are never
// sent.
type Notification struct {
	Text      string `json:"text"`
	JobID     string `json:"ticket_id"`
	Title     string `json:"title"`
	Repo      string `json:"repo"`
	State     string `json:"state"`
	CreatedBy string `json:"created_by"`
	URL       string `json:"url,omitempty"`
}

// BuildNotification turns a job into the JSON payload sent to a webhook.
// Without publicURL, the link is omitted from both the url field and text.
func BuildNotification(job jobstore.Job, publicURL string) Notification {
	jobURL := ""
	if base := strings.TrimRight(strings.TrimSpace(publicURL), "/"); base != "" {
		jobURL = base + "/#/jobs/" + url.PathEscape(job.ID)
	}
	return Notification{
		Text:      notificationText(job, jobURL),
		JobID:     job.ID,
		Title:     job.Title,
		Repo:      job.Repo,
		State:     string(job.State),
		CreatedBy: job.CreatedBy,
		URL:       jobURL,
	}
}

func notificationText(job jobstore.Job, jobURL string) string {
	action := string(job.State)
	switch job.State {
	case jobs.PRReady:
		action = "PR ready"
	case jobs.Waiting:
		action = "waiting for approval"
	case jobs.Failed:
		action = "failed"
	}
	var b strings.Builder
	if job.Repo != "" {
		b.WriteByte('[')
		b.WriteString(job.Repo)
		b.WriteString("] ")
	}
	b.WriteString(action)
	if title := strings.TrimSpace(job.Title); title != "" {
		b.WriteString(": ")
		b.WriteString(title)
	}
	if job.State == jobs.Waiting && job.Gate != nil {
		if message := strings.TrimSpace(job.Gate.Message); message != "" {
			b.WriteString(" — ")
			b.WriteString(message)
		}
	}
	meta := []string{job.ID}
	if by := strings.TrimSpace(job.CreatedBy); by != "" {
		meta = append(meta, "assigned by "+by)
	}
	b.WriteString(" (")
	b.WriteString(strings.Join(meta, ", "))
	b.WriteByte(')')
	if jobURL != "" {
		b.WriteByte(' ')
		b.WriteString(jobURL)
	}
	return b.String()
}

// needsPerson reports whether job is now waiting on a person: paused at an
// approval gate, failed, or pr_ready with no control-plane auto-merge / check
// watch still running.
func needsPerson(job jobstore.Job) bool {
	return job.State == jobs.Waiting ||
		job.State == jobs.Failed ||
		(job.State == jobs.PRReady && job.Shipping == "")
}

// WebhookNotifier posts one JSON message per qualifying transition to a webhook
// URL, asynchronously and without retries. Failed posts are logged.
type WebhookNotifier struct {
	URL       string
	PublicURL string
	Client    *http.Client
	Log       io.Writer

	initOnce sync.Once
	sem      chan struct{}
	wg       sync.WaitGroup
	logMu    sync.Mutex
}

// NewWebhookNotifier returns a WebhookNotifier for webhookURL, or nil when
// webhookURL is empty.
func NewWebhookNotifier(webhookURL, publicURL string, log io.Writer) *WebhookNotifier {
	webhookURL = strings.TrimSpace(webhookURL)
	if webhookURL == "" {
		return nil
	}
	if log == nil {
		log = io.Discard
	}
	return &WebhookNotifier{
		URL:       webhookURL,
		PublicURL: strings.TrimRight(strings.TrimSpace(publicURL), "/"),
		Client:    &http.Client{Timeout: defaultNotifyTimeout},
		Log:       log,
	}
}

func (n *WebhookNotifier) init() {
	n.initOnce.Do(func() {
		n.sem = make(chan struct{}, maxNotifyInFlight)
	})
}

// Notify queues an asynchronous POST to the webhook. It never blocks the caller
// and never retries on failure.
func (n *WebhookNotifier) Notify(job jobstore.Job) {
	if n == nil || strings.TrimSpace(n.URL) == "" {
		return
	}
	n.init()
	select {
	case n.sem <- struct{}{}:
	default:
		n.logf("jidoka: notify %s: too many notifications in flight, dropping\n", job.ID)
		return
	}
	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		defer func() { <-n.sem }()
		ctx, cancel := context.WithTimeout(context.Background(), n.timeout())
		defer cancel()
		if err := n.post(ctx, job); err != nil {
			n.logf("jidoka: notify %s: %v\n", job.ID, redactURLError(err))
		}
	}()
}

// Wait blocks until all in-flight webhook posts have finished.
func (n *WebhookNotifier) Wait() {
	if n == nil {
		return
	}
	n.wg.Wait()
}

// WaitContext blocks until all in-flight webhook posts have finished or ctx ends.
func (n *WebhookNotifier) WaitContext(ctx context.Context) error {
	if n == nil {
		return nil
	}
	done := make(chan struct{})
	go func() {
		n.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// WaitNotifications waits for in-flight notifications to finish until ctx ends.
func (e *Engine) WaitNotifications(ctx context.Context) error {
	if e == nil || e.Notify == nil {
		return nil
	}
	if waiter, ok := e.Notify.(interface{ WaitContext(context.Context) error }); ok {
		return waiter.WaitContext(ctx)
	}
	return nil
}

func (n *WebhookNotifier) timeout() time.Duration {
	if n.Client != nil && n.Client.Timeout > 0 {
		return n.Client.Timeout
	}
	return defaultNotifyTimeout
}

func (n *WebhookNotifier) httpClient() *http.Client {
	if n.Client != nil {
		return n.Client
	}
	return &http.Client{Timeout: defaultNotifyTimeout}
}

func (n *WebhookNotifier) post(ctx context.Context, job jobstore.Job) error {
	payload, err := json.Marshal(BuildNotification(job, n.PublicURL))
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, n.URL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := n.httpClient().Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("webhook replied %s", response.Status)
	}
	return nil
}

func (n *WebhookNotifier) logf(format string, args ...any) {
	if n.Log == nil {
		return
	}
	n.logMu.Lock()
	defer n.logMu.Unlock()
	fmt.Fprintf(n.Log, format, args...)
}

// redactURLError strips the webhook URL from *url.Error so secret webhook paths
// are never written to logs.
func redactURLError(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		return fmt.Errorf("%s: %w", urlErr.Op, urlErr.Err)
	}
	return err
}
