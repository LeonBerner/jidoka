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
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

const defaultNotifyTimeout = 10 * time.Second

// Notification is the JSON message posted to notify.webhook when a job needs a
// person. Only job metadata (and the static gate message from the pipeline) is
// included; question text, prompts, gate details and agent output are never
// sent.
type Notification struct {
	Text      string `json:"text"`
	JobID     string `json:"job_id"`
	Title     string `json:"title"`
	Repo      string `json:"repo"`
	State     string `json:"state"`
	CreatedBy string `json:"created_by"`
	URL       string `json:"url,omitempty"`
}

// BuildNotification turns what a job's webhook row holds into the JSON payload sent to
// a webhook. Without publicURL, the link is omitted from both the url field and text.
// Text is Slack markup, so what it quotes is escaped there; the other fields stay as the
// job has them.
func BuildNotification(notice jobstore.Notice, publicURL string) Notification {
	jobURL := ""
	if base := strings.TrimRight(strings.TrimSpace(publicURL), "/"); base != "" {
		jobURL = base + "/#/jobs/" + url.PathEscape(notice.JobID)
	}
	return Notification{
		Text:      notificationText(notice, jobURL),
		JobID:     notice.JobID,
		Title:     notice.Title,
		Repo:      notice.Repo,
		State:     string(notice.State),
		CreatedBy: notice.CreatedBy,
		URL:       jobURL,
	}
}

func notificationText(notice jobstore.Notice, jobURL string) string {
	action := string(notice.State)
	switch notice.State {
	case jobs.PRReady:
		action = "PR ready"
	case jobs.Waiting:
		action = "waiting for approval"
	case jobs.Failed:
		action = "failed"
	}
	var b strings.Builder
	if notice.Repo != "" {
		b.WriteByte('[')
		b.WriteString(notice.Repo)
		b.WriteString("] ")
	}
	b.WriteString(action)
	if title := strings.TrimSpace(notice.Title); title != "" {
		b.WriteString(": ")
		b.WriteString(title)
	}
	if notice.State == jobs.Waiting {
		if message := strings.TrimSpace(notice.GateMessage); message != "" {
			b.WriteString(" — ")
			b.WriteString(message)
		}
	}
	meta := []string{notice.JobID}
	if by := strings.TrimSpace(notice.CreatedBy); by != "" {
		meta = append(meta, "assigned by "+by)
	}
	b.WriteString(" (")
	b.WriteString(strings.Join(meta, ", "))
	b.WriteByte(')')
	if jobURL != "" {
		b.WriteByte(' ')
		b.WriteString(jobURL)
	}
	return slackEscaper.Replace(b.String())
}

// slackEscaper escapes the characters Slack reads as markup, so a title such as
// <!channel> shows as text instead of pinging a channel or making a link.
var slackEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// sendWebhook posts a job that needs a person to notify.webhook, with the row's key as
// its Idempotency-Key. A Slack hook ignores the key, so a crash between the post and its
// record posts the message twice at most. Without a webhook the row is delivered as a no-op.
func (e *Engine) sendWebhook(ctx context.Context, row jobstore.Delivery) error {
	target := strings.TrimSpace(e.NotifyWebhook)
	if target == "" {
		return nil
	}
	var notice jobstore.Notice
	if err := row.Decode(&notice); err != nil {
		return err
	}
	payload, err := json.Marshal(BuildNotification(notice, e.PublicURL))
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(payload))
	if err != nil {
		return redactURLError(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", row.Key)
	response, err := e.webhookClient().Do(request)
	if err != nil {
		return redactURLError(err)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("webhook replied %s", response.Status)
	}
	return nil
}

func (e *Engine) webhookClient() *http.Client {
	if e.WebhookClient != nil {
		return e.WebhookClient
	}
	return &http.Client{Timeout: defaultNotifyTimeout}
}

// redactURLError strips the webhook URL from *url.Error so secret webhook paths
// are never written to logs, or kept in the outbox.
func redactURLError(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		return fmt.Errorf("%s: %w", urlErr.Op, urlErr.Err)
	}
	return err
}
