// Package otlp sends a job's spans to an OTLP/HTTP collector. It is a package of its own so
// that the span model next to it stays pure.
package otlp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/LeonBerner/jidoka/internal/traces"
)

const tracesPath = "v1/traces"

// A collector that drops packets holds the outbox for this long for each row.
const exportTimeout = 10 * time.Second

const headersEnv = "OTEL_EXPORTER_OTLP_HEADERS"

// Exporter never retries or buffers: the outbox does (ADR 0010).
type Exporter struct {
	url      string
	headers  http.Header
	client   *http.Client
	resource *resourcepb.Resource
}

func New(endpoint, version string) (*Exporter, error) {
	base, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("an OTLP endpoint is a URL: %w", err)
	}
	if base.Scheme != "http" && base.Scheme != "https" || base.Host == "" {
		return nil, fmt.Errorf("an OTLP endpoint is an http or https URL with a host, such as http://localhost:4318, not %q", endpoint)
	}
	headers, err := parseHeaders(os.Getenv(headersEnv))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", headersEnv, err)
	}
	if cleaned := path.Join("/", base.Path); strings.HasSuffix(cleaned, "/"+tracesPath) {
		base.Path = cleaned
	} else {
		base.Path = path.Join(cleaned, tracesPath)
	}
	return &Exporter{
		url:     base.String(),
		headers: headers,
		client: &http.Client{
			Timeout: exportTimeout,
			// A redirect would send the API key headers to a host that nobody configured.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		resource: &resourcepb.Resource{Attributes: []*commonpb.KeyValue{
			attribute(traces.String("service.name", "jidoka")),
			attribute(traces.String("service.version", version)),
		}},
	}, nil
}

// A pair can hold a token, so an error names the pair's position and never its
// text.
func parseHeaders(text string) (http.Header, error) {
	headers := http.Header{}
	for position, pair := range slices.Collect(strings.SplitSeq(text, ",")) {
		if strings.TrimSpace(pair) == "" {
			continue
		}
		key, value, ok := strings.Cut(pair, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" {
			return nil, fmt.Errorf("header %d is not key=value", position+1)
		}
		decoded, err := url.PathUnescape(strings.TrimSpace(value))
		if err != nil {
			return nil, fmt.Errorf("the value of header %d is not URL-encoded", position+1)
		}
		headers.Set(key, decoded)
	}
	return headers, nil
}

func (e *Exporter) Export(ctx context.Context, spans []traces.Span) error {
	if len(spans) == 0 {
		return nil
	}
	protoSpans := make([]*tracepb.Span, len(spans))
	for i, span := range spans {
		protoSpans[i] = toProto(span)
	}
	body, err := proto.Marshal(&tracepb.TracesData{ResourceSpans: []*tracepb.ResourceSpans{{
		Resource:   e.resource,
		ScopeSpans: []*tracepb.ScopeSpans{{Scope: &commonpb.InstrumentationScope{Name: "jidoka"}, Spans: protoSpans}},
	}}})
	if err != nil {
		return fmt.Errorf("%w: encode spans: %w", traces.ErrPermanent, err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, e.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header = e.headers.Clone()
	request.Header.Set("Content-Type", "application/x-protobuf")
	response, err := e.client.Do(request)
	if err != nil {
		// Everyone who can see the job sees this error. The URL it names can
		// carry a key in its query, so only the cause is kept.
		var urlErr *url.Error
		if errors.As(err, &urlErr) && urlErr.Err != nil {
			err = urlErr.Err
		}
		return fmt.Errorf("send spans: %w", err)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	switch {
	case response.StatusCode/100 == 2:
		return nil
	case response.StatusCode/100 == 4 && response.StatusCode != http.StatusRequestTimeout && response.StatusCode != http.StatusTooManyRequests:
		return fmt.Errorf("%w: the collector answered %s", traces.ErrPermanent, response.Status)
	default:
		return fmt.Errorf("the collector answered %s", response.Status)
	}
}

func toProto(span traces.Span) *tracepb.Span {
	out := &tracepb.Span{
		TraceId:           span.Trace[:],
		SpanId:            span.ID[:],
		Name:              span.Name,
		Kind:              tracepb.Span_SPAN_KIND_INTERNAL,
		StartTimeUnixNano: uint64(span.Start.UnixNano()),
		EndTimeUnixNano:   uint64(span.End.UnixNano()),
	}
	if span.Parent != (traces.SpanID{}) {
		out.ParentSpanId = span.Parent[:]
	}
	if span.Kind == traces.Client {
		out.Kind = tracepb.Span_SPAN_KIND_CLIENT
	}
	for _, attr := range span.Attrs {
		out.Attributes = append(out.Attributes, attribute(attr))
	}
	if span.Status.Code == traces.Error {
		out.Status = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR, Message: span.Status.Description}
	}
	return out
}

func attribute(attr traces.Attr) *commonpb.KeyValue {
	value := &commonpb.AnyValue{}
	switch v := attr.Value().(type) {
	case string:
		value.Value = &commonpb.AnyValue_StringValue{StringValue: v}
	case int64:
		value.Value = &commonpb.AnyValue_IntValue{IntValue: v}
	case bool:
		value.Value = &commonpb.AnyValue_BoolValue{BoolValue: v}
	}
	return &commonpb.KeyValue{Key: attr.Key, Value: value}
}
