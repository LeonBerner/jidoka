package sources

import (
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

	"github.com/LeonBerner/tsune/internal/platform/redirect"
)

const LinearTokenEndpoint = "https://api.linear.app/oauth/token"

// Without app:assignable and app:mentionable, Linear refuses to give the app an issue.
const linearScope = "read,write,app:assignable,app:mentionable"

// maxRenewMargin is how long before a token expires Tsune gets a new one.
// A short-lived token is renewed at half its life instead.
const maxRenewMargin = time.Hour

type LinearCredentials struct {
	ClientID     string
	ClientSecret string
	Endpoint     string
	Client       *http.Client

	now     func() time.Time
	mu      sync.Mutex
	token   string
	renewAt time.Time
}

func (c *LinearCredentials) Token(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && c.clock().Before(c.renewAt) {
		return c.token, nil
	}
	return c.fetch(ctx)
}

// If another caller has already replaced stale, Renew uses its token, so one rejection fetches one
// token.
func (c *LinearCredentials) Renew(ctx context.Context, stale string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && c.token != stale && c.clock().Before(c.renewAt) {
		return c.token, nil
	}
	return c.fetch(ctx)
}

// The caller of fetch holds mu.
func (c *LinearCredentials) fetch(ctx context.Context) (string, error) {
	form := url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {c.ClientID},
		"client_secret": {c.ClientSecret},
		"scope":         {linearScope},
	}
	endpoint := c.Endpoint
	if endpoint == "" {
		endpoint = LinearTokenEndpoint
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := http.Client{Timeout: 30 * time.Second}
	if c.Client != nil {
		client = *c.Client
	}
	client.CheckRedirect = redirect.WithinAddress
	response, err := client.Do(request)
	if err != nil {
		return "", fmt.Errorf("linear: get an access token: %w", redirect.Cause(err))
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("linear: get an access token: %w", err)
	}
	var answer struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	_ = json.Unmarshal(data, &answer)
	if response.StatusCode != http.StatusOK || answer.AccessToken == "" {
		reason := answer.Description
		if reason == "" {
			reason = answer.Error
		}
		if reason == "" {
			reason = fmt.Sprintf("status %d", response.StatusCode)
		}
		return "", fmt.Errorf("linear: get an access token from the client credentials: %s", reason)
	}
	if answer.ExpiresIn <= 0 {
		return "", errors.New("linear: the access token came without an expiry")
	}
	lifetime := time.Duration(answer.ExpiresIn) * time.Second
	c.token = answer.AccessToken
	c.renewAt = c.clock().Add(lifetime - min(maxRenewMargin, lifetime/2))
	return c.token, nil
}

func (c *LinearCredentials) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}
