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

	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/platform/redirect"
)

const defaultNotifyTimeout = 10 * time.Second

// Notification never holds question text, prompts, gate details or agent
// output.
type Notification struct {
	Text      string `json:"text"`
	JobID     string `json:"job_id"`
	Title     string `json:"title"`
	Repo      string `json:"repo"`
	State     string `json:"state"`
	CreatedBy string `json:"created_by"`
	URL       string `json:"url,omitempty"`
}

// Text is Slack markup, so BuildNotification escapes what it quotes there.
func BuildNotification(notice record.Notice, publicURL string) Notification {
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

func notificationText(notice record.Notice, jobURL string) string {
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

// A Slack hook ignores the Idempotency-Key, so a crash between the post and its
// record posts the message twice at most.
func (e *Engine) sendWebhook(ctx context.Context, row record.Delivery) error {
	target := strings.TrimSpace(e.NotifyWebhook)
	if target == "" {
		return nil
	}
	var notice record.Notice
	if err := row.Decode(&notice); err != nil {
		return err
	}
	payload, err := json.Marshal(BuildNotification(notice, e.PublicURL))
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(payload))
	if err != nil {
		return redirect.Cause(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", row.Key)
	response, err := webhookClient().Do(request)
	if err != nil {
		return redirect.Cause(err)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("webhook replied %s", response.Status)
	}
	return nil
}

func webhookClient() *http.Client {
	return &http.Client{Timeout: defaultNotifyTimeout, Transport: onePost{}, CheckRedirect: redirect.WithinAddress}
}

// onePost ends a post whose receiver answers 301, 302 or 303. Such a receiver possibly took the message, so
// it gets no second post, and http.Client would go on with a GET.
type onePost struct{}

func (onePost) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := http.DefaultTransport.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	switch response.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther:
	default:
		return response, nil
	}
	_ = response.Body.Close()
	refused := &redirectedPost{status: response.StatusCode, to: "an address that is not valid"}
	if to, err := response.Location(); err == nil {
		refused.to = to.Scheme + "://" + to.Host
	} else if errors.Is(err, http.ErrNoLocation) {
		refused.to = "no address"
	}
	return nil, refused
}

type redirectedPost struct {
	status int
	to     string
}

func (r *redirectedPost) Error() string {
	return fmt.Sprintf("the receiver answered %d, a redirect to %s. It possibly took the message, so Tsune does not send it again. Set notify.webhook to the final address", r.status, r.to)
}
