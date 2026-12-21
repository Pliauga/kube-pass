package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(io.Discard, nil))
}

func TestRootEndpointAndTraceparent(t *testing.T) {
	srv := newServer("hello", testLogger())
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	const tp = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	req.Header.Set("traceparent", tp)
	rec := httptest.NewRecorder()

	srv.handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	var body map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body["service"] != "hello" || body["status"] != "ok" || body["traceparent"] != tp {
		t.Fatalf("unexpected body: %#v", body)
	}
}

func TestHealthAndReadiness(t *testing.T) {
	srv := newServer("hello", testLogger())
	h := srv.handler()

	for _, path := range []string{"/healthz", "/readyz"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s expected 200, got %d", path, rec.Code)
		}
	}

	srv.ready.Store(false)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when not ready, got %d", rec.Code)
	}
}

func TestSlowEndpoint(t *testing.T) {
	srv := newServer("hello", testLogger())
	h := srv.handler()

	okRec := httptest.NewRecorder()
	h.ServeHTTP(okRec, httptest.NewRequest(http.MethodGet, "/slow?ms=5", nil))
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /slow?ms=5, got %d", okRec.Code)
	}

	for _, bad := range []string{"/slow?ms=-1", "/slow?ms=9999", "/slow?ms=abc"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, bad, nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s expected 400, got %d", bad, rec.Code)
		}
	}
}

func TestMetricsExposition(t *testing.T) {
	srv := newServer("hello", testLogger())
	h := srv.handler()

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 from /metrics, got %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`http_requests_total{method="GET",path="/",status="200"} 1`,
		`http_request_duration_seconds_bucket{path="/",le="0.3"}`,
		`http_request_duration_seconds_count{path="/"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics output missing %q:\n%s", want, body)
		}
	}
}

func TestParseLogLevel(t *testing.T) {
	cases := map[string]slog.Level{
		"debug":   slog.LevelDebug,
		"WARN":    slog.LevelWarn,
		"error":   slog.LevelError,
		"info":    slog.LevelInfo,
		"unknown": slog.LevelInfo,
	}
	for in, want := range cases {
		if got := parseLogLevel(in); got != want {
			t.Fatalf("parseLogLevel(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestResolveOTLPTracesURL(t *testing.T) {
	cases := []struct {
		name     string
		httpEP   string
		generic  string
		expected string
	}{
		{
			name:     "http endpoint takes precedence",
			httpEP:   "http://collector:4318",
			generic:  "http://collector:4317",
			expected: "http://collector:4318/v1/traces",
		},
		{
			name:     "http endpoint keeps explicit path",
			httpEP:   "http://collector:4318/custom/traces",
			expected: "http://collector:4318/custom/traces",
		},
		{
			name:     "generic 4317 maps to 4318 v1 traces",
			generic:  "http://otel-collector.observability.svc:4317",
			expected: "http://otel-collector.observability.svc:4318/v1/traces",
		},
		{
			name:     "ipv6 generic 4317 maps to 4318",
			generic:  "http://[::1]:4317",
			expected: "http://[::1]:4318/v1/traces",
		},
		{
			name:     "empty returns empty",
			expected: "",
		},
		{
			name:     "invalid scheme ignored",
			generic:  "ftp://collector:4317",
			expected: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveOTLPTracesURL(tc.httpEP, tc.generic); got != tc.expected {
				t.Fatalf("resolveOTLPTracesURL(%q, %q) = %q, want %q", tc.httpEP, tc.generic, got, tc.expected)
			}
		})
	}
}

func TestParseTraceparent(t *testing.T) {
	const valid = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	tc, ok := parseTraceparent(valid)
	if !ok {
		t.Fatalf("expected valid traceparent to parse")
	}
	if tc.traceID != "4bf92f3577b34da6a3ce929d0e0e4736" || tc.spanID != "00f067aa0ba902b7" || tc.flags != "01" {
		t.Fatalf("unexpected parsed trace context: %+v", tc)
	}
	for _, bad := range []string{
		"",
		"01-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
		"00-00000000000000000000000000000000-00f067aa0ba902b7-01",
		"00-4bf92f3577b34da6a3ce929d0e0e4736-0000000000000000-01",
		"00-zzzz2f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
	} {
		if _, parsed := parseTraceparent(bad); parsed {
			t.Fatalf("expected invalid traceparent %q to fail parsing", bad)
		}
	}
}

func TestTracingPropagationAndOTLPExport(t *testing.T) {
	received := make(chan otlpExportRequest, 1)
	pathCh := make(chan string, 1)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pathCh <- r.URL.Path
		var payload otlpExportRequest
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode otlp payload: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		received <- payload
		w.WriteHeader(http.StatusOK)
	}))
	defer collector.Close()

	tr := newTracer("sample-app", "service.namespace=dev,owner=platform", "", collector.URL, testLogger())
	srv := newServerWithTracer("sample-app", testLogger(), tr)

	const incoming = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("traceparent", incoming)
	rec := httptest.NewRecorder()
	srv.handler().ServeHTTP(rec, req)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	tr.Close(ctx)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	outTP := rec.Header().Get("traceparent")
	outCtx, ok := parseTraceparent(outTP)
	if !ok {
		t.Fatalf("expected valid outgoing traceparent header, got %q", outTP)
	}
	if outCtx.traceID != "4bf92f3577b34da6a3ce929d0e0e4736" || outCtx.spanID == "00f067aa0ba902b7" {
		t.Fatalf("unexpected outgoing traceparent: %q", outTP)
	}

	if gotPath := <-pathCh; gotPath != "/v1/traces" {
		t.Fatalf("expected POST /v1/traces, got %q", gotPath)
	}
	payload := <-received
	if len(payload.ResourceSpans) != 1 || len(payload.ResourceSpans[0].ScopeSpans) != 1 {
		t.Fatalf("unexpected OTLP structure: %+v", payload)
	}
	resAttrs := map[string]string{}
	for _, kv := range payload.ResourceSpans[0].Resource.Attributes {
		resAttrs[kv.Key] = kv.Value.StringValue
	}
	if resAttrs["service.name"] != "sample-app" || resAttrs["service.namespace"] != "dev" || resAttrs["owner"] != "platform" {
		t.Fatalf("unexpected resource attributes: %#v", resAttrs)
	}
	spans := payload.ResourceSpans[0].ScopeSpans[0].Spans
	if len(spans) != 1 {
		t.Fatalf("expected 1 span, got %d", len(spans))
	}
	sp := spans[0]
	if sp.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" ||
		sp.ParentSpanID != "00f067aa0ba902b7" ||
		sp.SpanID != outCtx.spanID ||
		sp.Name != "GET /" ||
		sp.StartTimeUnixNano == "" ||
		sp.EndTimeUnixNano == "" {
		t.Fatalf("unexpected span fields: %+v", sp)
	}
	spanAttrs := map[string]string{}
	for _, kv := range sp.Attributes {
		if kv.Value.StringValue != "" {
			spanAttrs[kv.Key] = kv.Value.StringValue
		} else {
			spanAttrs[kv.Key] = kv.Value.IntValue
		}
	}
	if spanAttrs["http.method"] != "GET" || spanAttrs["http.route"] != "/" || spanAttrs["http.status_code"] != "200" {
		t.Fatalf("unexpected span attributes: %#v", spanAttrs)
	}
}

func TestTracingGeneratesTraceparentWhenMissing(t *testing.T) {
	received := make(chan otlpExportRequest, 1)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload otlpExportRequest
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode otlp payload: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		received <- payload
		w.WriteHeader(http.StatusOK)
	}))
	defer collector.Close()

	tr := newTracer("sample-app", "", collector.URL, "", testLogger())
	srv := newServerWithTracer("sample-app", testLogger(), tr)

	rec := httptest.NewRecorder()
	srv.handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/slow?ms=5", nil))

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	tr.Close(ctx)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	outCtx, ok := parseTraceparent(rec.Header().Get("traceparent"))
	if !ok {
		t.Fatalf("expected generated W3C traceparent, got %q", rec.Header().Get("traceparent"))
	}
	sp := (<-received).ResourceSpans[0].ScopeSpans[0].Spans[0]
	if sp.TraceID != outCtx.traceID || sp.ParentSpanID != "" || sp.Name != "GET /slow" {
		t.Fatalf("unexpected root span: %+v", sp)
	}
}

func TestTracingUnreachableCollectorNonBlocking(t *testing.T) {
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	closedURL := collector.URL
	collector.Close()

	tr := newTracer("sample-app", "", closedURL, "", testLogger())
	srv := newServerWithTracer("sample-app", testLogger(), tr)

	rec := httptest.NewRecorder()
	srv.handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	tr.Close(ctx)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 even when collector unreachable, got %d", rec.Code)
	}
}
