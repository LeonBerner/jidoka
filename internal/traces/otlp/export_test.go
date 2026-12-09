package otlp

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	collectorpb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/LeonBerner/jidoka/internal/traces"
)

// receiver is a collector that records what it is sent.
type receiver struct {
	*httptest.Server
	mu       sync.Mutex
	requests []*collectorpb.ExportTraceServiceRequest
	paths    []string
	headers  []http.Header
	status   int
}

func newReceiver(t *testing.T) *receiver {
	t.Helper()
	r := &receiver{status: http.StatusOK}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		var message collectorpb.ExportTraceServiceRequest
		if err := proto.Unmarshal(body, &message); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		r.requests, r.paths, r.headers = append(r.requests, &message), append(r.paths, req.URL.Path), append(r.headers, req.Header)
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(r.status)
	}))
	t.Cleanup(r.Close)
	return r
}

func spansToSend() []traces.Span {
	trace := traces.TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	start := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	return []traces.Span{
		{Trace: trace, ID: trace.SpanID("job"), Name: "job", Start: start, End: start.Add(time.Hour),
			Attrs: []traces.Attr{traces.String("jidoka.job.id", "j_1")}, Status: traces.Status{Code: traces.Error, Description: "failed"}},
		{Trace: trace, ID: trace.SpanID("run", "r_1"), Parent: trace.SpanID("job"), Name: "invoke_agent a", Kind: traces.Client,
			Start: start, End: start.Add(time.Minute),
			Attrs: []traces.Attr{traces.Int("gen_ai.usage.input_tokens", 7), traces.Bool("ok", true)}},
	}
}

func TestExportSendsOTLPProtobufToTheEndpointsTracesPath(t *testing.T) {
	collector := newReceiver(t)
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "x-api-key=secret")
	exporter, err := New(collector.URL+"/otlp", "v1.2.3")
	if err != nil {
		t.Fatal(err)
	}

	spans := spansToSend()
	if err := exporter.Export(t.Context(), spans); err != nil {
		t.Fatal(err)
	}

	if len(collector.requests) != 1 || collector.paths[0] != "/otlp/v1/traces" {
		t.Fatalf("collector got %d requests on %v, want one on /otlp/v1/traces", len(collector.requests), collector.paths)
	}
	if got := collector.headers[0].Get("x-api-key"); got != "secret" {
		t.Errorf("x-api-key = %q, want what OTEL_EXPORTER_OTLP_HEADERS says", got)
	}
	resource := collector.requests[0].ResourceSpans[0]
	resourceAttrs := map[string]string{}
	for _, kv := range resource.Resource.Attributes {
		resourceAttrs[kv.Key] = kv.Value.GetStringValue()
	}
	if resourceAttrs["service.name"] != "jidoka" || resourceAttrs["service.version"] != "v1.2.3" {
		t.Errorf("resource = %v", resourceAttrs)
	}
	got := resource.ScopeSpans[0].Spans
	if len(got) != 2 {
		t.Fatalf("got %d spans, want 2", len(got))
	}
	job, agent := got[0], got[1]
	if string(job.TraceId) != string(spans[0].Trace[:]) || string(job.SpanId) != string(spans[0].ID[:]) || len(job.ParentSpanId) != 0 {
		t.Errorf("job span IDs = %x %x parent %x", job.TraceId, job.SpanId, job.ParentSpanId)
	}
	if job.Status.GetCode() != tracepb.Status_STATUS_CODE_ERROR || job.Status.GetMessage() != "failed" {
		t.Errorf("job status = %v", job.Status)
	}
	if job.StartTimeUnixNano != uint64(spans[0].Start.UnixNano()) || job.EndTimeUnixNano != uint64(spans[0].End.UnixNano()) {
		t.Errorf("job times = %d %d", job.StartTimeUnixNano, job.EndTimeUnixNano)
	}
	if string(agent.ParentSpanId) != string(spans[0].ID[:]) {
		t.Errorf("agent parent = %x", agent.ParentSpanId)
	}
	if agent.Kind != tracepb.Span_SPAN_KIND_CLIENT || job.Kind != tracepb.Span_SPAN_KIND_INTERNAL {
		t.Errorf("kinds = %v, %v", job.Kind, agent.Kind)
	}
	want := map[string]*commonpb.AnyValue{
		"gen_ai.usage.input_tokens": {Value: &commonpb.AnyValue_IntValue{IntValue: 7}},
		"ok":                        {Value: &commonpb.AnyValue_BoolValue{BoolValue: true}},
	}
	for _, kv := range agent.Attributes {
		if !proto.Equal(want[kv.Key], kv.Value) {
			t.Errorf("attribute %s = %v, want %v", kv.Key, kv.Value, want[kv.Key])
		}
		delete(want, kv.Key)
	}
	if len(want) != 0 {
		t.Errorf("attributes missing: %v", want)
	}
}

func TestAFailedExportReturnsAnErrorAndSendsOnce(t *testing.T) {
	collector := newReceiver(t)
	collector.status = http.StatusServiceUnavailable
	exporter, err := New(collector.URL, "dev")
	if err != nil {
		t.Fatal(err)
	}

	if err := exporter.Export(t.Context(), spansToSend()); err == nil {
		t.Fatal("a 503 from the collector was not an error")
	}
	if len(collector.requests) != 1 {
		t.Errorf("the exporter sent %d requests, want 1, because the outbox retries", len(collector.requests))
	}
}

// A delivery's error is shown to everyone who can see the job, so it never
// names the collector's address, which can carry a key.
func TestAnUnreachableCollectorsErrorHidesItsAddress(t *testing.T) {
	down := httptest.NewServer(http.NotFoundHandler())
	address := down.URL + "/?api_key=secret-in-the-query"
	down.Close()
	exporter, err := New(address, "dev")
	if err != nil {
		t.Fatal(err)
	}
	err = exporter.Export(t.Context(), spansToSend())
	if err == nil || strings.Contains(err.Error(), "secret-in-the-query") || strings.Contains(err.Error(), down.URL) {
		t.Fatalf("err = %v", err)
	}
}

// A collector that refuses spans for good is not asked again, but one that is busy, slow or
// down is.
func TestACollectorsRefusalIsPermanentOnlyWhenAnotherTryCannotHelp(t *testing.T) {
	for status, permanent := range map[int]bool{
		http.StatusBadRequest: true, http.StatusUnauthorized: true, http.StatusRequestEntityTooLarge: true,
		http.StatusRequestTimeout: false, http.StatusTooManyRequests: false,
		http.StatusInternalServerError: false, http.StatusServiceUnavailable: false,
	} {
		collector := newReceiver(t)
		collector.status = status
		exporter, err := New(collector.URL, "dev")
		if err != nil {
			t.Fatal(err)
		}
		err = exporter.Export(t.Context(), spansToSend())
		if err == nil || errors.Is(err, traces.ErrPermanent) != permanent {
			t.Errorf("status %d: err = %v, want an error that is permanent: %v", status, err, permanent)
		}
	}
}

// Spans that cannot be encoded never will be, whatever the collector says.
func TestSpansThatCannotBeEncodedArePermanent(t *testing.T) {
	collector := newReceiver(t)
	exporter, err := New(collector.URL, "dev")
	if err != nil {
		t.Fatal(err)
	}
	spans := spansToSend()
	spans[0].Name = "broken \xff text"
	if err := exporter.Export(t.Context(), spans); !errors.Is(err, traces.ErrPermanent) || len(collector.requests) != 0 {
		t.Fatalf("err = %v with %d requests, want a permanent error and no request", err, len(collector.requests))
	}
}

// A collector's redirect is an answer, not a place to send the API key to.
func TestARedirectIsNotFollowed(t *testing.T) {
	elsewhere := newReceiver(t)
	collector := httptest.NewServer(http.RedirectHandler(elsewhere.URL, http.StatusTemporaryRedirect))
	t.Cleanup(collector.Close)
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "x-api-key=secret")
	exporter, err := New(collector.URL, "dev")
	if err != nil {
		t.Fatal(err)
	}
	err = exporter.Export(t.Context(), spansToSend())
	if err == nil || errors.Is(err, traces.ErrPermanent) {
		t.Fatalf("err = %v, want one that is tried again", err)
	}
	if len(elsewhere.requests) != 0 {
		t.Fatalf("the exporter followed a redirect and sent %d requests with its headers", len(elsewhere.requests))
	}
}

// A header that is not key=value is named by where it is, never by what it says, which can
// be a token.
func TestAMalformedHeaderIsNamedByPositionOnly(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "x-api-key=fine,sekrit-token-with-no-equals-sign")
	_, err := New("http://localhost:4318", "dev")
	if err == nil || !strings.Contains(err.Error(), "header 2") || strings.Contains(err.Error(), "sekrit") {
		t.Fatalf("err = %v, want one that names header 2 and not its text", err)
	}
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "x-api-key=%zzsekrit")
	_, err = New("http://localhost:4318", "dev")
	if err == nil || !strings.Contains(err.Error(), "header 1") || strings.Contains(err.Error(), "sekrit") {
		t.Fatalf("err = %v, want one that names header 1 and not its value", err)
	}
}

// An endpoint may be the full traces URL, as the OpenTelemetry docs write it.
func TestAnEndpointThatEndsInTheTracesPathIsNotGivenItTwice(t *testing.T) {
	for _, suffix := range []string{"/v1/traces", "/v1/traces/", "/otlp/v1/traces"} {
		collector := newReceiver(t)
		exporter, err := New(collector.URL+suffix, "dev")
		if err != nil {
			t.Fatal(err)
		}
		if err := exporter.Export(t.Context(), spansToSend()); err != nil {
			t.Fatal(err)
		}
		if want := strings.TrimSuffix(suffix, "/"); len(collector.paths) != 1 || collector.paths[0] != want {
			t.Errorf("%s: sent to %v, want %s", suffix, collector.paths, want)
		}
	}
}

func TestNewRefusesAnEndpointThatIsNotAnHTTPURL(t *testing.T) {
	for _, endpoint := range []string{"", "localhost:4318", "ftp://host", "http://"} {
		if _, err := New(endpoint, "dev"); err == nil {
			t.Errorf("New(%q) succeeded", endpoint)
		}
	}
}
