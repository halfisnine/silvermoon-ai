// Package diagnostic records bounded observations without changing relay decisions.
package common

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"

	"errors"
	"github.com/gin-gonic/gin"
	"io"
	"net/http"
	"net/http/httptrace"
	"os"
	"strings"
	"sync"
	"time"
)

const DiagnosticBodyLimit = 8 << 20
const MaxDiagnosticEvents = 64

var compressors = make(chan struct{}, 2)

type requestDiagnosticContextKey struct{}
type RequestDiagnosticRecorder struct {
	mu               sync.Mutex
	started          time.Time
	value            Diagnostic
	upstreamCanceled bool
}

func NewRequestDiagnostic(id, trace, caller string, attempt int) *RequestDiagnosticRecorder {
	now := time.Now()
	return &RequestDiagnosticRecorder{started: now, value: Diagnostic{RequestID: id, TraceID: DiagnosticID(trace), CallerRequestID: DiagnosticID(caller), Attempt: attempt, Layer: "silvermoon", StartedAt: now.UTC().Format(time.RFC3339Nano), Inbound: DiagnosticBody{State: "not_required"}, Outbound: DiagnosticBody{State: "not_required"}}}
}
func DiagnosticID(s string) string {
	if len(s) > 128 {
		return ""
	}
	for _, c := range s {
		if c != '-' && c != '_' && c != '.' && !(c >= 'a' && c <= 'z') && !(c >= 'A' && c <= 'Z') && !(c >= '0' && c <= '9') {
			return ""
		}
	}
	return s
}
func WithRequestDiagnostic(ctx context.Context, r *RequestDiagnosticRecorder) context.Context {
	return context.WithValue(ctx, requestDiagnosticContextKey{}, r)
}
func RequestDiagnosticFrom(ctx context.Context) *RequestDiagnosticRecorder {
	r, _ := ctx.Value(requestDiagnosticContextKey{}).(*RequestDiagnosticRecorder)
	return r
}
func (r *RequestDiagnosticRecorder) Event(name, detail string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.event(name, detail)
}

// ObserveUpstreamError retains the transport cause before public error masking
// discards error identity. The cause itself is not retained or serialized.
func (r *RequestDiagnosticRecorder) ObserveUpstreamError(err error) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.upstreamCanceled = errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func (r *RequestDiagnosticRecorder) UpstreamCanceled() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.upstreamCanceled
}
func (r *RequestDiagnosticRecorder) event(name, detail string) {
	if len(detail) > 512 {
		detail = detail[:512]
	}
	e := DiagnosticEvent{Name: name, At: time.Now().UTC().Format(time.RFC3339Nano), ElapsedUS: time.Since(r.started).Microseconds(), Detail: detail}
	if len(r.value.Events) == MaxDiagnosticEvents {
		copy(r.value.Events[32:], r.value.Events[33:])
		r.value.Events = r.value.Events[:MaxDiagnosticEvents-1]
		r.value.DroppedEvents++
	}
	r.value.Events = append(r.value.Events, e)
}
func (r *RequestDiagnosticRecorder) Inspect(raw []byte) {
	if r == nil {
		return
	}
	var obj map[string]RawMessage
	if len(raw) > DiagnosticBodyLimit || Unmarshal(raw, &obj) != nil {
		return
	}
	p := map[string]any{"body_bytes": len(raw)}
	for _, k := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens", "stop", "reasoning_effort", "reasoning", "thinking", "stream", "stream_options", "tool_choice", "response_format"} {
		if b, ok := obj[k]; ok {
			if len(b) <= 4096 {
				var v any
				if Unmarshal(b, &v) == nil {
					p[k] = v
				}
			} else {
				p[k] = map[string]any{"bytes": len(b), "truncated": true}
			}
		}
	}
	for _, k := range []string{"messages", "tools", "input"} {
		var a []RawMessage
		if Unmarshal(obj[k], &a) == nil {
			p[k+"_count"] = len(a)
		}
	}
	r.mu.Lock()
	r.value.Parameters = p
	r.mu.Unlock()
}
func (r *RequestDiagnosticRecorder) Timeouts(values map[string]int) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.value.Timeouts = values
}
func (r *RequestDiagnosticRecorder) Headers(h http.Header) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, k := range []string{"X-Request-ID", "Request-ID", "X-Oneapi-Request-Id"} {
		if v := DiagnosticID(h.Get(k)); v != "" {
			r.value.ProviderRequestID = v
			break
		}
	}
	if peer := DiagnosticID(h.Get("X-PrismGate-Request-ID")); peer != "" && len(r.value.PeerRequestIDs) < 16 {
		r.value.PeerRequestIDs = append(r.value.PeerRequestIDs, peer)
	}
	r.value.ResponseContentType = h.Get("Content-Type")
	if len(r.value.ResponseContentType) > 256 {
		r.value.ResponseContentType = r.value.ResponseContentType[:256]
	}
	r.event("response_headers", "")
}
func (r *RequestDiagnosticRecorder) Trace(req *http.Request) *http.Request {
	if r == nil {
		return req
	}
	trace := &httptrace.ClientTrace{ConnectStart: func(_, _ string) { r.Event("connect_start", "") }, ConnectDone: func(_, _ string, e error) { r.Event("connect_done", errorText(e)) }, TLSHandshakeStart: func() { r.Event("tls_start", "") }, TLSHandshakeDone: func(_ tls.ConnectionState, e error) { r.Event("tls_done", errorText(e)) }, GotConn: func(i httptrace.GotConnInfo) {
		detail := "new"
		if i.Reused {
			detail = "reused"
		}
		r.Event("connection_ready", detail)
	}, WroteRequest: func(i httptrace.WroteRequestInfo) { r.Event("request_sent", errorText(i.Err)) }, GotFirstResponseByte: func() { r.Event("first_response_byte", "") }}
	return req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
}
func errorText(e error) string {
	if e == nil {
		return ""
	}
	return e.Error()
}
func (r *RequestDiagnosticRecorder) Frame(raw, data []byte, heartbeat, terminal bool) {
	if r == nil {
		return
	}
	var obj map[string]any
	partial := len(data) > 64<<10
	if !partial && len(data) > 0 {
		_ = Unmarshal(data, &obj)
	}
	if kind, _ := obj["type"].(string); kind == "ping" {
		heartbeat = true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(raw) > 0 {
		sample := DiagnosticSample{At: time.Now().UTC().Format(time.RFC3339Nano), OriginalBytes: len(raw), CapturedBytes: min(len(raw), 2048), Base64: base64.StdEncoding.EncodeToString(raw[:min(len(raw), 2048)])}
		if len(r.value.Samples) == 8 {
			copy(r.value.Samples[4:], r.value.Samples[5:])
			r.value.Samples = r.value.Samples[:7]
		}
		r.value.Samples = append(r.value.Samples, sample)
	}
	r.value.ContentInspectionPartial = r.value.ContentInspectionPartial || partial
	if heartbeat {
		r.value.Heartbeats++
		return
	}
	r.value.ReceivedEvents++
	if r.value.ReceivedEvents == 1 {
		r.event("first_business_event", "")
	}
	r.value.TerminalSeen = r.value.TerminalSeen || terminal
	if obj != nil {
		r.value.ContentInspected = true
		if id, ok := obj["id"].(string); ok && DiagnosticID(id) != "" && r.value.ProviderRequestID == "" {
			r.value.ProviderRequestID = id
		}
		if diagnosticTerminal(obj) {
			r.value.TerminalSeen = true
		}
		if kind, ok := obj["type"].(string); ok {
			switch kind {
			case "response.completed", "response.failed", "response.incomplete", "message_stop":
				r.value.TerminalSeen = true
			}
		}
		if hasUsage(obj) {
			r.value.UsageSeen = true
		}
		if effective(obj) {
			r.value.EffectiveEvents++
			if r.value.EffectiveEvents == 1 {
				r.event("first_effective_content", "")
			}
		}
	}
	if terminal {
		r.event("protocol_terminal", "")
	}
}

// Only recognized output fields count; role, IDs, usage and whitespace do not.
func hasUsage(obj map[string]any) bool {
	if obj["usage"] != nil || obj["usageMetadata"] != nil {
		return true
	}
	for _, key := range []string{"response", "message"} {
		if child, ok := obj[key].(map[string]any); ok && hasUsage(child) {
			return true
		}
	}
	return false
}
func effective(v any) bool {
	switch x := v.(type) {
	case map[string]any:
		for k, v := range x {
			switch k {
			case "content", "text", "thinking", "reasoning_content", "reasoning", "partial_json", "audio", "image", "image_url", "inlineData", "functionCall", "tool_calls", "function_call":
				if meaningful(v) {
					return true
				}
			case "delta":
				if text, ok := v.(string); ok && strings.TrimSpace(text) != "" {
					return true
				}
				if effective(v) {
					return true
				}
			case "choices", "message", "response", "candidates", "parts", "output":
				if effective(v) {
					return true
				}
			}
		}
	case []any:
		for _, v := range x {
			if effective(v) {
				return true
			}
		}
	}
	return false
}
func meaningful(v any) bool {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x) != ""
	case []any:
		for _, v := range x {
			if meaningful(v) {
				return true
			}
		}
	case map[string]any:
		for k, v := range x {
			if k != "type" && k != "index" && k != "role" && meaningful(v) {
				return true
			}
		}
	}
	return false
}
func (r *RequestDiagnosticRecorder) Write(n int, err error) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if n > 0 {
		if r.value.WrittenBytes == 0 {
			r.event("first_write", "")
		}
		r.value.WrittenBytes += int64(n)
		r.value.LastWriteAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if err != nil {
		r.value.WriteError = errorText(err)
		r.event("caller_write_failed", r.value.WriteError)
	}
}
func (r *RequestDiagnosticRecorder) Finish(reason string, normalStream bool) Diagnostic {
	r.mu.Lock()
	defer r.mu.Unlock()
	if normalStream {
		reason = "missing_terminal"
		if r.value.TerminalSeen {
			reason = "success"
		}
	}
	if r.value.WriteError != "" {
		reason = "caller_write_failed"
	}
	r.value.EndReason = reason
	r.event("finished", reason)
	out := r.value
	out.Events = append([]DiagnosticEvent(nil), out.Events...)
	out.Samples = append([]DiagnosticSample(nil), out.Samples...)

	return out
}
func CompressDiagnosticBody(raw []byte) DiagnosticBody {
	b := DiagnosticBody{State: "not_available", OriginalBytes: len(raw)}
	if raw == nil {
		return b
	}
	if len(raw) > DiagnosticBodyLimit {
		b.State = "body_limit"
		return b
	}
	select {
	case compressors <- struct{}{}:
		defer func() { <-compressors }()
	default:
		b.State = "compression_busy"
		return b
	}
	h := sha256.Sum256(raw)
	b.SHA256 = hex.EncodeToString(h[:])
	var dst bytes.Buffer
	w, _ := gzip.NewWriterLevel(&dst, gzip.BestSpeed)
	if _, err := w.Write(raw); err != nil {
		b.State = "compression_failed"
		return b
	}
	if w.Close() != nil {
		b.State = "compression_failed"
		return b
	}
	b.Complete = true
	b.State = "pending"
	b.Encoding = "gzip"
	b.Data = dst.Bytes()
	b.CompressedBytes = len(b.Data)
	return b
}
func DecodeDiagnosticBody(b DiagnosticBody) ([]byte, error) {
	if b.Encoding != "gzip" || len(b.Data) > DiagnosticBodyLimit+(64<<10) || b.OriginalBytes < 0 || b.OriginalBytes > DiagnosticBodyLimit {
		return nil, errors.New("invalid diagnostic body metadata")
	}
	r, e := gzip.NewReader(bytes.NewReader(b.Data))
	if e != nil {
		return nil, e
	}
	defer r.Close()
	raw, e := io.ReadAll(io.LimitReader(r, DiagnosticBodyLimit+1))
	if e != nil || len(raw) != b.OriginalBytes {
		return nil, errors.New("diagnostic body size mismatch")
	}
	h := sha256.Sum256(raw)
	if hex.EncodeToString(h[:]) != b.SHA256 {
		return nil, errors.New("diagnostic body checksum mismatch")
	}
	return raw, nil
}

func (r *RequestDiagnosticRecorder) Watch(ctx context.Context, name string) func() {
	if r == nil {
		return func() {}
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { r.Event(name, errorText(context.Cause(ctx))); close(done) })
	return func() {
		if !stop() {
			<-done
		}
	}
}

// Body observes the transport's raw reads, including non-SSE responses, without changing them.
func (r *RequestDiagnosticRecorder) Body(body io.ReadCloser) io.ReadCloser {
	if r == nil {
		return body
	}
	return &observedBody{ReadCloser: body, r: r}
}

type observedBody struct {
	io.ReadCloser
	r         *RequestDiagnosticRecorder
	prefix    []byte
	bytes     int64
	inspected bool
}

func (b *observedBody) Read(p []byte) (int, error) {
	n, e := b.ReadCloser.Read(p)
	if e != nil {
		b.r.ObserveUpstreamError(e)
	}
	b.bytes += int64(n)
	if len(b.prefix) < 64<<10 {
		take := min(n, (64<<10)-len(b.prefix))
		b.prefix = append(b.prefix, p[:take]...)
	}
	b.r.mu.Lock()
	if n > 0 {
		b.r.value.ReceivedBytes += int64(n)
		b.r.value.LastReadAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if e != nil {
		b.r.event("provider_read_end", errorText(e))
	}
	streaming := strings.Contains(b.r.value.ResponseContentType, "text/event-stream")
	if !streaming && b.bytes > 64<<10 {
		b.r.value.ContentInspectionPartial = true
	}
	b.r.mu.Unlock()
	if e == io.EOF && !b.inspected && !streaming {
		b.inspected = true
		if b.bytes <= 64<<10 {
			b.r.ObserveJSON(b.prefix)
		}
	}
	return n, e
}
func (b *observedBody) Close() error {
	e := b.ReadCloser.Close()
	b.r.Event("provider_body_closed", errorText(e))
	return e
}

// ObserveJSON is a non-stream response fact, separate from raw transport byte counts.
func (r *RequestDiagnosticRecorder) ObserveJSON(raw []byte) {
	if r == nil {
		return
	}
	r.Frame(nil, raw, false, true)
}

func (r *RequestDiagnosticRecorder) BillingFacts(facts map[string]any) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.value.Billing = facts
}

// Internal correlation is sent only to explicitly configured Prism Gate origins.
func IsDiagnosticPeerOrigin(origin string) bool {
	if origin == "http://prism-gate:8080" {
		return true
	}
	for value := range strings.SplitSeq(os.Getenv("REQUEST_DIAGNOSTIC_PEER_ORIGINS"), ",") {
		if strings.TrimSpace(value) == origin && value != "" {
			return true
		}
	}
	return false
}

func diagnosticTerminal(obj map[string]any) bool {
	for _, key := range []string{"choices", "candidates"} {
		if items, ok := obj[key].([]any); ok {
			for _, v := range items {
				if item, ok := v.(map[string]any); ok {
					for _, reason := range []string{"finish_reason", "finishReason"} {
						if value, ok := item[reason].(string); ok && value != "" {
							return true
						}
					}
				}
			}
		}
	}
	return false
}

func (r *RequestDiagnosticRecorder) RequestInfo(req *http.Request) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.value.Method = req.Method
	r.value.Path = req.URL.Path
	if len(r.value.Path) > 2048 {
		r.value.Path = r.value.Path[:2048]
	}
	r.value.UserAgent = req.UserAgent()
	if len(r.value.UserAgent) > 512 {
		r.value.UserAgent = r.value.UserAgent[:512]
	}
	r.value.HTTPProtocol = req.Proto
	r.value.DeclaredRequestBytes = req.ContentLength
}

func RequestDiagnostic(c *gin.Context) *RequestDiagnosticRecorder {
	if c == nil || c.Request == nil {
		return nil
	}
	return RequestDiagnosticFrom(c.Request.Context())
}
