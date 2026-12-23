package planetest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"connectrpc.com/connect"

	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
)

// Client calls the control plane as one caller.
type Client struct {
	Agents      jidokav1connect.AgentServiceClient
	Automations jidokav1connect.AutomationServiceClient
	Evals       jidokav1connect.EvalServiceClient
	Forge       jidokav1connect.ForgeServiceClient
	Identity    jidokav1connect.IdentityServiceClient
	Insights    jidokav1connect.InsightsServiceClient
	Jobs        jidokav1connect.JobServiceClient
	Pipelines   jidokav1connect.PipelineServiceClient
	Runners     jidokav1connect.RunnerServiceClient
	Runs        jidokav1connect.RunServiceClient
	Setup       jidokav1connect.SetupServiceClient
	Team        jidokav1connect.TeamServiceClient
	Tokens      jidokav1connect.TokenServiceClient

	// HTTP sends the caller's credentials with every request.
	HTTP *http.Client
	// Token is empty for a caller with a session.
	Token string
	url   string
}

type credentials struct {
	header, value string
	next          http.RoundTripper
}

func (c credentials) RoundTrip(request *http.Request) (*http.Response, error) {
	if c.value != "" {
		request = request.Clone(request.Context())
		request.Header.Set(c.header, c.value)
	}
	return c.next.RoundTrip(request)
}

// Anyone calls with no credentials.
func (p *Plane) Anyone() *Client { return p.WithToken("") }

func (p *Plane) WithToken(token string) *Client {
	value := ""
	if token != "" {
		value = "Bearer " + token
	}
	client := p.client("Authorization", value)
	client.Token = token
	return client
}

// WithSession calls as a browser that holds this cookie does.
func (p *Plane) WithSession(cookie *http.Cookie) *Client {
	return p.client("Cookie", (&http.Cookie{Name: cookie.Name, Value: cookie.Value}).String())
}

// Metrics calls the metrics listener as a scraper with this token does.
func (p *Plane) Metrics(token string) *Client {
	client := p.WithToken(token)
	client.url = p.MetricsURL
	return client
}

func (p *Plane) client(header, value string) *Client {
	caller := &http.Client{
		Transport:     credentials{header: header, value: value, next: http.DefaultTransport},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	api, get := p.URL+"/api", connect.WithHTTPGet()
	return &Client{
		Agents:      jidokav1connect.NewAgentServiceClient(caller, api, get),
		Automations: jidokav1connect.NewAutomationServiceClient(caller, api, get),
		Evals:       jidokav1connect.NewEvalServiceClient(caller, api, get),
		Forge:       jidokav1connect.NewForgeServiceClient(caller, api, get),
		Identity:    jidokav1connect.NewIdentityServiceClient(caller, api, get),
		Insights:    jidokav1connect.NewInsightsServiceClient(caller, api, get),
		Jobs:        jidokav1connect.NewJobServiceClient(caller, api, get),
		Pipelines:   jidokav1connect.NewPipelineServiceClient(caller, api, get),
		Runners:     jidokav1connect.NewRunnerServiceClient(caller, api, get),
		Runs:        jidokav1connect.NewRunServiceClient(caller, api, get),
		Setup:       jidokav1connect.NewSetupServiceClient(caller, api, get),
		Team:        jidokav1connect.NewTeamServiceClient(caller, api, get),
		Tokens:      jidokav1connect.NewTokenServiceClient(caller, api, get),
		HTTP:        caller, url: p.URL,
	}
}

// Call calls a method of a Client's service, such as client.Jobs.GetJob.
func Call[Q, A any](t testing.TB, method func(context.Context, *connect.Request[Q]) (*connect.Response[A], error), message *Q) (*A, error) {
	t.Helper()
	response, err := method(t.Context(), connect.NewRequest(message))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

// Must is Call for a call that has to succeed.
func Must[Q, A any](t testing.TB, method func(context.Context, *connect.Request[Q]) (*connect.Response[A], error), message *Q) *A {
	t.Helper()
	answer, err := Call(t, method, message)
	if err != nil {
		t.Fatalf("%T: %v", message, err)
	}
	return answer
}

// CodeOf is 0 for no error, which connect.CodeOf calls unknown.
func CodeOf(err error) connect.Code {
	if err == nil {
		return 0
	}
	return connect.CodeOf(err)
}

type Answer struct {
	Status int
	Header http.Header
	Body   string
}

// Field reads a string at the top level of a JSON answer, such as the code of
// a refusal.
func (a Answer) Field(name string) string {
	var fields map[string]any
	_ = json.Unmarshal([]byte(a.Body), &fields)
	value, _ := fields[name].(string)
	return value
}

func (c *Client) Get(t testing.TB, path string) Answer {
	t.Helper()
	return c.send(t, http.MethodGet, path, nil)
}

// Post sends body as JSON, or as it is when it is a []byte.
func (c *Client) Post(t testing.TB, path string, body any) Answer {
	t.Helper()
	return c.send(t, http.MethodPost, path, body)
}

func (c *Client) send(t testing.TB, method, path string, body any) Answer {
	t.Helper()
	encoded, ok := body.([]byte)
	if !ok && body != nil {
		var err error
		if encoded, err = json.Marshal(body); err != nil {
			t.Fatal(err)
		}
	}
	request, err := http.NewRequestWithContext(t.Context(), method, c.url+path, bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	return c.Do(t, request)
}

// Do sends a request that Get and Post cannot make.
func (c *Client) Do(t testing.TB, request *http.Request) Answer {
	t.Helper()
	response, err := c.HTTP.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	text, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return Answer{Status: response.StatusCode, Header: response.Header, Body: string(text)}
}
