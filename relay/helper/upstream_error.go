package helper

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

// UpstreamResponseError recognizes protocol error envelopes, not occurrences of
// the word "error" inside generated content. HTTP 200 is not an error status.
func UpstreamResponseError(c *gin.Context, raw []byte) *types.NewAPIError {
	var envelope struct {
		Type     string          `json:"type"`
		Status   json.RawMessage `json:"status"`
		Error    json.RawMessage `json:"error"`
		Code     any             `json:"code"`
		Message  string          `json:"message"`
		Response *struct {
			Status string          `json:"status"`
			Error  json.RawMessage `json:"error"`
		} `json:"response"`
	}
	if common.Unmarshal(raw, &envelope) != nil {
		return nil
	}
	failure := envelope.Type == "error" || envelope.Type == "response.failed" || envelope.Type == "response.error" || string(envelope.Status) == `"failed"`
	errorRaw := bytes.TrimSpace(envelope.Error)
	if envelope.Response != nil && envelope.Response.Status == "failed" || envelope.Type == "response.failed" || envelope.Type == "response.error" {
		failure = true
		if envelope.Response != nil {
			errorRaw = bytes.TrimSpace(envelope.Response.Error)
		}
	}
	var upstream types.OpenAIError
	if len(errorRaw) > 0 && errorRaw[0] == '{' && common.Unmarshal(errorRaw, &upstream) == nil {
		failure = failure || upstream.Message != "" || upstream.Type != "" || upstream.Code != nil
	}
	if !failure {
		return nil
	}
	if upstream.Message == "" {
		upstream.Message = envelope.Message
	}
	if upstream.Code == nil {
		upstream.Code = envelope.Code
	}
	if upstream.Type == "" {
		upstream.Type = "upstream_error"
	}
	if upstream.Message == "" {
		// Startup initializes the bundle; standalone protocol tests can also
		// decode errors before application startup.
		_ = i18n.Init()
		upstream.Message = i18n.T(c, i18n.MsgRelayUpstreamResponseFailed)
	}
	status := http.StatusBadGateway
	if code, ok := upstream.Code.(float64); ok && code >= 400 && code <= 599 && code == float64(int(code)) {
		status = int(code)
	}
	return types.WithOpenAIError(upstream, status)
}

// RecordStreamResponseError separates an explicit provider failure from a
// transport EOF. The controller emits the error once, after any real partial
// usage is settled; handlers must not synthesize a successful terminal.
func RecordStreamResponseError(info *relaycommon.RelayInfo, apiErr *types.NewAPIError) {
	types.ErrOptionWithSkipRetry()(apiErr)
	info.UpstreamResponseError = apiErr
	info.StreamStatus.MarkFailed(fmt.Sprint(apiErr.GetErrorCode()), apiErr.ToOpenAIError().Type, apiErr.StatusCode)
}
