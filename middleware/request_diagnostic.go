package middleware

import (
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

type diagnosticResponseWriter struct {
	gin.ResponseWriter
	recorder *common.RequestDiagnosticRecorder
}

func (w *diagnosticResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *diagnosticResponseWriter) Write(p []byte) (int, error) {
	n, e := w.ResponseWriter.Write(p)
	w.recorder.Write(n, e)
	return n, e
}
func (w *diagnosticResponseWriter) WriteString(s string) (int, error) {
	n, e := w.ResponseWriter.WriteString(s)
	w.recorder.Write(n, e)
	return n, e
}
func (w *diagnosticResponseWriter) Flush() {
	if e := http.NewResponseController(w.ResponseWriter).Flush(); e != nil {
		w.recorder.Write(0, e)
	}
}
func RequestDiagnostics() gin.HandlerFunc {
	return func(c *gin.Context) {
		if model.DiagnosticSink == nil || c.Request.Method != "POST" || (!strings.HasPrefix(c.Request.URL.Path, "/v1/") && !strings.HasPrefix(c.Request.URL.Path, "/v1beta/")) || strings.HasPrefix(c.ContentType(), "multipart/") {
			c.Next()
			return
		}
		id := c.GetString(common.RequestIdKey)
		if id == "" {
			id = common.NewRequestId()
		}
		trace := common.DiagnosticID(c.GetHeader("X-Diagnostic-Trace-ID"))
		if trace == "" {
			trace = id
		}
		recorder := common.NewRequestDiagnostic(id, trace, "", 0)
		recorder.RequestInfo(c.Request)
		recorder.Event("request_arrived", "")
		recorder.Timeouts(map[string]int{"relay": common.RelayTimeout, "stream_idle": constant.StreamingTimeout})
		c.Request = c.Request.WithContext(common.WithRequestDiagnostic(c.Request.Context(), recorder))
		c.Writer = &diagnosticResponseWriter{ResponseWriter: c.Writer, recorder: recorder}
		stop := recorder.Watch(c.Request.Context(), "inbound_context_done")
		defer func() {
			stop()
			reason := "success"
			if c.Writer.Status() >= 400 {
				reason = "http_error"
			}
			// A complete body accepted by the relay is not undone by a later
			// connection close during accounting/cleanup. Neither fact alone is
			// sufficient, and explicit failures below still take precedence.
			if c.Request.Context().Err() != nil && !(c.GetBool("request_diagnostic_body_written") && c.GetBool("request_diagnostic_relay_success")) {
				reason = "inbound_context_done"
			}
			if v, ok := c.Get("request_diagnostic_end_reason"); ok {
				if s, ok := v.(string); ok && s != "" {
					reason = s
				}
			}
			normalStream := false
			if value, exists := c.Get("request_diagnostic_stream_status"); exists {
				if status, ok := value.(interface {
					IsNormalEnd() bool
					HasErrors() bool
					ResponseFailed() bool
					ResponseOutcome() string
				}); ok {
					outcome := status.ResponseOutcome()
					if outcome != "" && outcome != "completed" {
						reason = "response_" + outcome
					} else if status.IsNormalEnd() && !status.HasErrors() && !status.ResponseFailed() && reason != "relay_error" && c.Writer.Status() < 400 {
						normalStream = true
					}
				}
			}
			record := recorder.Finish(reason, normalStream)
			if record.EndReason == "success" {
				record.Samples = nil
			} else {
				record.Inbound.State = "not_available"
				if value, exists := c.Get(common.KeyBodyStorage); exists {
					if body, ok := value.(common.BodyStorage); ok {
						if body.Size() > common.DiagnosticBodyLimit {
							record.Inbound = common.DiagnosticBody{State: "body_limit", OriginalBytes: int(body.Size())}
						} else if raw, e := body.Bytes(); e == nil {
							record.Inbound = common.CompressDiagnosticBody(raw)
						}
					}
				}
			}
			model.DiagnosticSink.Submit(record)
		}()
		c.Next()
	}
}
