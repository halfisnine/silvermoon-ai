package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
)

func CloseResponseBodyGracefully(httpResponse *http.Response) {
	if httpResponse == nil || httpResponse.Body == nil {
		return
	}
	err := httpResponse.Body.Close()
	if err != nil {
		common.SysError(common.LogText("failed to close response body: %s", err.Error()))
	}
}

// ShouldCopyUpstreamHeader checks whether a given upstream response header
// should be copied to the client response. It returns false for Content-Length
// (managed separately) and X-Oneapi-Request-Id (to preserve the local instance
// ID). When the upstream header is X-Oneapi-Request-Id, the value is captured
// into the Gin context for later logging.
func ShouldCopyUpstreamHeader(c *gin.Context, k string, v []string) bool {
	if strings.EqualFold(k, "Content-Length") {
		return false
	}
	if strings.EqualFold(k, common.RequestIdKey) {
		if c != nil && len(v) > 0 {
			c.Set(common.UpstreamRequestIdKey, v[0])
		}
		return false
	}
	return true
}

func IOCopyBytesGracefully(c *gin.Context, src *http.Response, data []byte) {
	if c.Writer == nil {
		return
	}

	body := io.NopCloser(bytes.NewBuffer(data))

	// We shouldn't set the header before we parse the response body, because the parse part may fail.
	// And then we will have to send an error response, but in this case, the header has already been set.
	// So the httpClient will be confused by the response.
	// For example, Postman will report error, and we cannot check the response at all.
	if src != nil {
		for k, v := range src.Header {
			if !ShouldCopyUpstreamHeader(c, k, v) {
				continue
			}
			c.Writer.Header().Set(k, v[0])
		}
	}

	// set Content-Length header manually BEFORE calling WriteHeader
	c.Writer.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))

	// Write header with status code (this sends the headers)
	if src != nil {
		c.Writer.WriteHeader(src.StatusCode)
	} else {
		c.Writer.WriteHeader(http.StatusOK)
	}

	n, err := io.Copy(c.Writer, body)
	if err != nil {
		logger.LogError(c, common.LogText("failed to copy response body: %s", err.Error()))
		// io.Copy also detects short writes whose writer returned no error.
		common.RequestDiagnostic(c).Write(0, err)
	}
	// Capture delivery before Flush can expose the completed response to a caller
	// that immediately closes its connection. This is a transport fact only;
	// the relay result and protocol outcome must also succeed at finalization.
	if diagnostic := common.RequestDiagnostic(c); diagnostic != nil && err == nil && n == int64(len(data)) && c.Request.Context().Err() == nil {
		c.Set("request_diagnostic_body_written", true)
		diagnostic.Event("response_body_written", "")
	}
	c.Writer.Flush()
}

// RecordRelayDiagnosticResult records the business result separately from socket
// lifetime. A nil error alone never proves that a response was fully delivered.
func RecordRelayDiagnosticResult(c *gin.Context, info *relaycommon.RelayInfo, resultErr *types.NewAPIError) {
	diagnostic := common.RequestDiagnostic(c)
	if diagnostic == nil {
		return
	}
	c.Set("request_diagnostic_relay_success", resultErr == nil)
	// A later context cancellation must not hide an unrelated supplier/read
	// failure. Only an error caused by the cancelled call retains cancellation.
	if resultErr != nil {
		transportFailure := resultErr.GetErrorCode() == types.ErrorCodeDoRequestFailed || resultErr.GetErrorCode() == types.ErrorCodeReadResponseBodyFailed
		canceledCall := errors.Is(resultErr, context.Canceled) || errors.Is(resultErr, context.DeadlineExceeded) || (transportFailure && diagnostic.UpstreamCanceled())
		if c.Request.Context().Err() == nil || !canceledCall {
			c.Set("request_diagnostic_end_reason", "relay_error")
		}
	}
	if !info.IsStream && info.StreamStatus != nil {
		outcome := info.StreamStatus.OutcomeSnapshot()
		if outcome.Response != "" && outcome.Response != relaycommon.ResponseOutcomeCompleted {
			c.Set("request_diagnostic_end_reason", "response_"+string(outcome.Response))
		} else if outcome.ExpectsTerminal && outcome.Response == "" {
			c.Set("request_diagnostic_end_reason", "missing_terminal")
		}
	}
}
