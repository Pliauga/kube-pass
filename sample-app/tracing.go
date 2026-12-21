package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	traceparentHeader = "traceparent"
	traceVersion      = "00"
	defaultTraceFlags = "01"
	traceQueueSize    = 256
	exportTimeout     = 2 * time.Second
	spanKindServer    = 2
	statusCodeOK      = 1
	statusCodeError   = 2
	allZeroTraceID    = "00000000000000000000000000000000"
	allZeroSpanID     = "0000000000000000"
	otlpTracesPath    = "/v1/traces"
	maxExportRespBody = 4096
)

type traceContext struct {
	traceID string
	spanID  string
	flags   string
}

type otlpStringValue struct {
	StringValue string `json:"stringValue,omitempty"`
	IntValue    string `json:"intValue,omitempty"`
}

type otlpKeyValue struct {
	Key   string          `json:"key"`
	Value otlpStringValue `json:"value"`
}

type otlpStatus struct {
	Code int `json:"code"`
}

type otlpSpan struct {
	TraceID           string         `json:"traceId"`
	SpanID            string         `json:"spanId"`
	ParentSpanID      string         `json:"parentSpanId,omitempty"`
	Name              string         `json:"name"`
	Kind              int            `json:"kind"`
	StartTimeUnixNano string         `json:"startTimeUnixNano"`
	EndTimeUnixNano   string         `json:"endTimeUnixNano"`
	Attributes        []otlpKeyValue `json:"attributes,omitempty"`
	Status            otlpStatus     `json:"status"`
}

type otlpScope struct {
	Name string `json:"name"`
}

type otlpScopeSpans struct {
	Scope otlpScope  `json:"scope"`
	Spans []otlpSpan `json:"spans"`
}

type otlpResource struct {
	Attributes []otlpKeyValue `json:"attributes"`
}

type otlpResourceSpans struct {
	Resource   otlpResource     `json:"resource"`
	ScopeSpans []otlpScopeSpans `json:"scopeSpans"`
}

type otlpExportRequest struct {
	ResourceSpans []otlpResourceSpans `json:"resourceSpans"`
}

type tracer struct {
	endpoint   string
	resource   []otlpKeyValue
	client     *http.Client
	logger     *slog.Logger
	queue      chan otlpSpan
	dropped    atomic.Uint64
	mu         sync.RWMutex
	closed     bool
	workerDone chan struct{}
}

func newTracer(serviceName, rawResourceAttrs, httpEndpoint, genericEndpoint string, logger *slog.Logger) *tracer {
	endpoint := resolveOTLPTracesURL(httpEndpoint, genericEndpoint)
	attrs := make([]otlpKeyValue, 0, 4)
	attrs = append(attrs, otlpKeyValue{
		Key:   "service.name",
		Value: otlpStringValue{StringValue: serviceName},
	})
	attrs = append(attrs, parseResourceAttributes(rawResourceAttrs)...)

	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   exportTimeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          10,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   exportTimeout,
		ExpectContinueTimeout: 1 * time.Second,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
	}

	t := &tracer{
		endpoint: endpoint,
		resource: attrs,
		client: &http.Client{
			Timeout:   exportTimeout,
			Transport: transport,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		logger: logger,
	}
	if endpoint != "" {
		t.queue = make(chan otlpSpan, traceQueueSize)
		t.workerDone = make(chan struct{})
		go t.runWorker()
	}
	return t
}

func resolveOTLPTracesURL(httpEndpoint, genericEndpoint string) string {
	if raw := strings.TrimSpace(httpEndpoint); raw != "" {
		return normalizeOTLPURL(raw, false)
	}
	if raw := strings.TrimSpace(genericEndpoint); raw != "" {
		return normalizeOTLPURL(raw, true)
	}
	return ""
}

func normalizeOTLPURL(raw string, remapGRPCPort bool) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	if remapGRPCPort && u.Port() == "4317" {
		u.Host = net.JoinHostPort(u.Hostname(), "4318")
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = otlpTracesPath
	}
	return u.String()
}

func parseResourceAttributes(raw string) []otlpKeyValue {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	parts := strings.Split(trimmed, ",")
	attrs := make([]otlpKeyValue, 0, len(parts))
	for _, part := range parts {
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k == "" || k == "service.name" {
			continue
		}
		attrs = append(attrs, otlpKeyValue{
			Key:   k,
			Value: otlpStringValue{StringValue: v},
		})
	}
	return attrs
}

func parseTraceparent(header string) (traceContext, bool) {
	s := strings.ToLower(strings.TrimSpace(header))
	if len(s) != 55 {
		return traceContext{}, false
	}
	parts := strings.Split(s, "-")
	if len(parts) != 4 {
		return traceContext{}, false
	}
	ver, traceID, spanID, flags := parts[0], parts[1], parts[2], parts[3]
	if ver != traceVersion || len(traceID) != 32 || len(spanID) != 16 || len(flags) != 2 {
		return traceContext{}, false
	}
	if !isHex(traceID) || !isHex(spanID) || !isHex(flags) {
		return traceContext{}, false
	}
	if traceID == allZeroTraceID || spanID == allZeroSpanID {
		return traceContext{}, false
	}
	return traceContext{traceID: traceID, spanID: spanID, flags: flags}, true
}

func isHex(s string) bool {
	_, err := hex.DecodeString(s)
	return err == nil
}

func randomHex(numBytes int) string {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		slog.Error("crypto/rand read failed", "error", err)
		return ""
	}
	return hex.EncodeToString(buf)
}

func formatTraceparent(traceID, spanID, flags string) string {
	return traceVersion + "-" + traceID + "-" + spanID + "-" + flags
}

type spanBuilder struct {
	traceID      string
	parentSpanID string
	spanID       string
	flags        string
	name         string
	start        time.Time
}

func (t *tracer) startSpan(r *http.Request, route string) (*spanBuilder, string) {
	incoming, ok := parseTraceparent(r.Header.Get(traceparentHeader))
	sb := &spanBuilder{
		spanID: randomHex(8),
		name:   r.Method + " " + route,
		start:  time.Now(),
	}
	if ok {
		sb.traceID = incoming.traceID
		sb.parentSpanID = incoming.spanID
		sb.flags = incoming.flags
	} else {
		sb.traceID = randomHex(16)
		sb.flags = defaultTraceFlags
	}
	return sb, formatTraceparent(sb.traceID, sb.spanID, sb.flags)
}

func (t *tracer) finishSpan(sb *spanBuilder, method, route string, status int) {
	if t == nil || t.endpoint == "" {
		return
	}
	end := time.Now()
	code := statusCodeOK
	if status >= http.StatusInternalServerError {
		code = statusCodeError
	}
	span := otlpSpan{
		TraceID:           sb.traceID,
		SpanID:            sb.spanID,
		ParentSpanID:      sb.parentSpanID,
		Name:              sb.name,
		Kind:              spanKindServer,
		StartTimeUnixNano: strconv.FormatInt(sb.start.UnixNano(), 10),
		EndTimeUnixNano:   strconv.FormatInt(end.UnixNano(), 10),
		Attributes: []otlpKeyValue{
			{Key: "http.method", Value: otlpStringValue{StringValue: method}},
			{Key: "http.route", Value: otlpStringValue{StringValue: route}},
			{Key: "http.status_code", Value: otlpStringValue{IntValue: strconv.Itoa(status)}},
		},
		Status: otlpStatus{Code: code},
	}
	t.mu.RLock()
	if t.closed || t.queue == nil {
		t.mu.RUnlock()
		return
	}
	select {
	case t.queue <- span:
	default:
		t.dropped.Add(1)
	}
	t.mu.RUnlock()
}

func (t *tracer) runWorker() {
	defer close(t.workerDone)
	for span := range t.queue {
		t.exportSpan(span)
	}
}

func (t *tracer) exportSpan(span otlpSpan) {
	payload := otlpExportRequest{
		ResourceSpans: []otlpResourceSpans{
			{
				Resource: otlpResource{Attributes: t.resource},
				ScopeSpans: []otlpScopeSpans{
					{
						Scope: otlpScope{Name: "kube-paas/sample-app"},
						Spans: []otlpSpan{span},
					},
				},
			},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		t.logger.Warn("marshal otlp span failed", "error", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), exportTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.endpoint, bytes.NewReader(body))
	if err != nil {
		t.logger.Warn("build otlp request failed", "error", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := t.client.Do(req)
	if err != nil {
		t.logger.Debug("export otlp span failed", "error", err, "endpoint", t.endpoint)
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxExportRespBody))
	_ = resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		t.logger.Warn("export otlp span returned non-2xx status", "status", resp.StatusCode, "endpoint", t.endpoint)
	}
}

func (t *tracer) Close(ctx context.Context) {
	if t == nil || t.queue == nil {
		return
	}
	t.mu.Lock()
	if !t.closed {
		t.closed = true
		close(t.queue)
	}
	t.mu.Unlock()
	select {
	case <-t.workerDone:
	case <-ctx.Done():
	}
}
