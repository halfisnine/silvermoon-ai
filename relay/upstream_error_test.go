package relay

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relay/channel/claude"
	"github.com/QuantumNous/new-api/relay/channel/gemini"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExplicitUpstreamStreamFailure(t *testing.T) {
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 10
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })
	for _, protocol := range []struct {
		name    string
		handle  func(*gin.Context, *relaycommon.RelayInfo, *http.Response) (*dto.Usage, *types.NewAPIError)
		format  types.RelayFormat
		partial string
		failure string
	}{
		{"chat", openai.OaiStreamHandler, types.RelayFormatOpenAI, `{"choices":[{"index":0,"delta":{"content":"hello"}}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`, `{"error":{"code":"model_unavailable","type":"server_error","message":"fixture failure"}}`},
		{"chat-to-claude", openai.OaiStreamHandler, types.RelayFormatClaude, `{"choices":[{"index":0,"delta":{"content":"hello"}}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`, `{"error":{"code":"model_unavailable","type":"server_error","message":"fixture failure"}}`},
		{"chat-to-gemini", openai.OaiStreamHandler, types.RelayFormatGemini, `{"choices":[{"index":0,"delta":{"content":"hello"}}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`, `{"error":{"code":"model_unavailable","type":"server_error","message":"fixture failure"}}`},
		{"responses", openai.OaiResponsesStreamHandler, types.RelayFormatOpenAIResponses, `{"type":"response.output_text.delta","delta":"hello"}`, `{"type":"response.failed","response":{"status":"failed","error":{"code":"fixture_error","message":"fixture failure"}}}`},
		{"responses-bare-error", openai.OaiResponsesStreamHandler, types.RelayFormatOpenAIResponses, `{"type":"response.output_text.delta","delta":"hello"}`, `{"type":"error","code":"fixture_error","message":"fixture failure"}`},
		{"claude", func(c *gin.Context, i *relaycommon.RelayInfo, r *http.Response) (*dto.Usage, *types.NewAPIError) {
			return claude.ClaudeStreamHandler(c, r, i)
		}, types.RelayFormatClaude, `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello"}}`, `{"type":"error","error":{"type":"overloaded_error","message":"fixture failure"}}`},
		{"gemini", gemini.GeminiChatStreamHandler, types.RelayFormatOpenAI, `{"candidates":[{"content":{"role":"model","parts":[{"text":"hello"}]}}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":2,"totalTokenCount":7}}`, `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"fixture failure"}}`},
		{"responses-to-chat", openai.OaiResponsesToChatStreamHandler, types.RelayFormatOpenAI, `{"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"hello"}`, `{"type":"error","code":"fixture_error","message":"fixture failure"}`},
		{"chat-to-responses", openai.OaiChatToResponsesStreamHandler, types.RelayFormatOpenAIResponses, `{"choices":[{"index":0,"delta":{"role":"assistant","content":"hello"}}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`, `{"error":{"message":"fixture failure"}}`},
	} {
		for _, partial := range []bool{false, true} {
			name := "empty"
			if partial {
				name = "partial"
			}
			t.Run(protocol.name+"/"+name, func(t *testing.T) {
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
				info := &relaycommon.RelayInfo{StartTime: time.Now(), IsStream: true, DisablePing: true, RelayFormat: protocol.format, RelayMode: relayconstant.RelayModeChatCompletions, ShouldIncludeUsage: true, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"}}
				if protocol.name == "chat-to-claude" {
					info.RelayMode = relayconstant.RelayModeUnknown
				}
				if protocol.name == "chat-to-gemini" {
					info.RelayMode = relayconstant.RelayModeGemini
				}
				info.SetEstimatePromptTokens(5)
				raw := ": PING\n\n"
				if partial {
					raw += "data: " + protocol.partial + "\n\n"
				}
				raw += "data: " + protocol.failure + "\n\n"
				resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(raw))}
				usage, apiErr := protocol.handle(c, info, resp)
				require.NotNil(t, info.UpstreamResponseError)
				require.NotNil(t, info.StreamStatus)
				assert.True(t, info.StreamStatus.ResponseFailed())
				assert.NotContains(t, w.Body.String(), "[DONE]")
				assert.NotContains(t, w.Body.String(), "response.completed")
				if partial {
					require.Nil(t, apiErr, "actual output must retain billable usage")
					require.NotNil(t, usage)
					assert.Greater(t, usage.CompletionTokens, 0)
					assert.Equal(t, 5, usage.PromptTokens)
					assert.Contains(t, w.Body.String(), "hello")
				} else {
					require.NotNil(t, apiErr, "pure protocol failure must reach refund path")
					assert.GreaterOrEqual(t, apiErr.StatusCode, 400)
					assert.Nil(t, usage)
					if protocol.name != "chat-to-responses" {
						assert.NotContains(t, w.Body.String(), "\"usage\"")
					}
				}
			})
		}
	}
}

func TestUpstreamErrorEnvelopeSemantics(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		failed    bool
	}{
		{"message-only", `{"error":{"message":"failure"}}`, true},
		{"type-only", `{"error":{"type":"overloaded_error"}}`, true},
		{"code-only", `{"error":{"code":429}}`, true},
		{"responses-error", `{"type":"error","message":"failure"}`, true},
		{"response-failed", `{"type":"response.failed","response":{"status":"failed"}}`, true},
		{"null", `{"error":null,"choices":[{"delta":{"content":"error"}}]}`, false},
		{"empty-object", `{"error":{},"choices":[{"delta":{"content":"hello"}}]}`, false},
		{"text", `{"choices":[{"delta":{"content":"{\"error\":\"example\"}"}}]}`, false},
		{"tool", `{"choices":[{"delta":{"tool_calls":[{"id":"c1","function":{"name":"error","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`, false},
		{"explicit-zero-usage", `{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":0}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.failed, helper.UpstreamResponseError(nil, []byte(tc.raw)) != nil)
		})
	}
}

func TestHTTP200JSONErrorEnvelopes(t *testing.T) {
	for _, handle := range []struct {
		name string
		fn   func(*gin.Context, *relaycommon.RelayInfo, *http.Response) (*dto.Usage, *types.NewAPIError)
	}{
		{"chat", openai.OpenaiHandler}, {"responses", openai.OaiResponsesHandler}, {"responses-to-chat", openai.OaiResponsesToChatHandler}, {"chat-to-responses", openai.OaiChatToResponsesHandler}, {"gemini", gemini.GeminiChatHandler},
	} {
		t.Run(handle.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("POST", "/", nil)
			info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"}}
			resp := &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"fixture failure"}}`))}
			usage, apiErr := handle.fn(c, info, resp)
			require.NotNil(t, apiErr)
			assert.Nil(t, usage)
			assert.Equal(t, 502, apiErr.StatusCode)
			assert.Empty(t, w.Body.String())
		})
	}
}

func TestResponsesFailuresRetainReportedUsage(t *testing.T) {
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 10
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })
	failure := `{"status":"failed","usage":{"input_tokens":5,"output_tokens":2,"total_tokens":7},"error":{"code":"server_error","message":"fixture failure"}}`
	for _, tc := range []struct {
		name   string
		stream bool
		handle func(*gin.Context, *relaycommon.RelayInfo, *http.Response) (*dto.Usage, *types.NewAPIError)
	}{
		{"native-stream", true, openai.OaiResponsesStreamHandler},
		{"converted-stream", true, openai.OaiResponsesToChatStreamHandler},
		{"buffered-stream", true, openai.OaiResponsesToChatBufferedStreamHandler},
		{"converted-json", false, openai.OaiResponsesToChatHandler},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writer := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(writer)
			c.Request = httptest.NewRequest("POST", "/", nil)
			info := &relaycommon.RelayInfo{StartTime: time.Now(), DisablePing: true, IsStream: tc.stream, RelayFormat: types.RelayFormatOpenAI, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"}}
			info.SetEstimatePromptTokens(5)
			body := failure
			if tc.stream {
				body = "data: {\"type\":\"response.failed\",\"response\":" + failure + "}\n\n"
			}
			response := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}
			usage, apiErr := tc.handle(c, info, response)
			require.Nil(t, apiErr)
			require.NotNil(t, usage)
			require.NotNil(t, info.UpstreamResponseError)
			assert.Equal(t, 5, usage.PromptTokens)
			assert.Equal(t, 2, usage.CompletionTokens)
			assert.Equal(t, 7, usage.TotalTokens)
			assert.True(t, info.StreamStatus.ResponseFailed())
			assert.NotContains(t, writer.Body.String(), "[DONE]")
		})
	}
}

func TestUpstreamErrorFallbackLanguage(t *testing.T) {
	for _, tc := range []struct{ lang, want string }{
		{"en", "Upstream reported a failed response"},
		{"zh-CN", "上游返回了失败响应"},
		{"zh-TW", "上游回傳了失敗回應"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/", nil)
			c.Request.Header.Set("Accept-Language", tc.lang)
			apiErr := helper.UpstreamResponseError(c, []byte(`{"type":"error"}`))
			require.NotNil(t, apiErr)
			assert.Equal(t, tc.want, apiErr.Error())
		})
	}
}

func TestChatFailureUsageSnapshots(t *testing.T) {
	old := constant.StreamingTimeout
	constant.StreamingTimeout = 10
	t.Cleanup(func() { constant.StreamingTimeout = old })
	for _, tc := range []struct {
		name, previous, latest string
		output                 int
	}{
		{"later cumulative usage", `{"prompt_tokens":5,"completion_tokens":1,"total_tokens":6}`, `{"prompt_tokens":5,"completion_tokens":7,"total_tokens":12}`, 7},
		{"later downward correction", `{"prompt_tokens":5,"completion_tokens":7,"total_tokens":12}`, `{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}`, 2},
		{"partial usage preserves prompt", `{"prompt_tokens":5,"completion_tokens":1,"total_tokens":6}`, `{"completion_tokens":7}`, 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("POST", "/", nil)
			info := &relaycommon.RelayInfo{DisablePing: true, RelayMode: relayconstant.RelayModeChatCompletions, RelayFormat: types.RelayFormatOpenAI, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"}}
			raw := `data: {"choices":[{"index":0,"delta":{"content":"hello"}}],"usage":` + tc.previous + "}\n\n" + `data: {"error":{"message":"failure"},"usage":` + tc.latest + "}\n\n"
			usage, apiErr := openai.OaiStreamHandler(c, info, &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(raw))})
			require.Nil(t, apiErr)
			require.NotNil(t, usage)
			require.NotNil(t, info.UpstreamResponseError)
			assert.Equal(t, 5, usage.PromptTokens)
			assert.Equal(t, tc.output, usage.CompletionTokens)
			assert.Equal(t, 1, strings.Count(w.Body.String(), "hello"))
			assert.NotContains(t, w.Body.String(), "[DONE]")
		})
	}
}

func TestChatJSONFailureRetainsUsageAndType(t *testing.T) {
	for _, handler := range []struct {
		name   string
		handle func(*gin.Context, *relaycommon.RelayInfo, *http.Response) (*dto.Usage, *types.NewAPIError)
	}{
		{"native", openai.OpenaiHandler}, {"converted-responses", openai.OaiChatToResponsesHandler},
	} {
		for _, errorObject := range []string{`{"message":"failure"}`, `{"type":"server_error","message":"failure"}`} {
			t.Run(handler.name+errorObject, func(t *testing.T) {
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest("POST", "/", nil)
				info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"}}
				raw := `{"error":` + errorObject + `,"usage":{"prompt_tokens":5,"completion_tokens":7,"total_tokens":12}}`
				usage, apiErr := handler.handle(c, info, &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(raw))})
				require.Nil(t, apiErr)
				require.NotNil(t, usage)
				require.NotNil(t, info.UpstreamResponseError)
				assert.Equal(t, 5, usage.PromptTokens)
				assert.Equal(t, 7, usage.CompletionTokens)
				assert.True(t, info.StreamStatus.ResponseFailed())
			})
		}
	}
	t.Run("native Claude type", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/", nil)
		info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "claude"}}
		apiErr := claude.HandleClaudeResponseData(c, info, &claude.ClaudeResponseInfo{}, &http.Response{StatusCode: 200}, []byte(`{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`))
		require.NotNil(t, apiErr)
		assert.Equal(t, "overloaded_error", apiErr.ToClaudeError().Type)
	})
}

func TestChatFailureKeepsExplicitFeePath(t *testing.T) {
	old := constant.StreamingTimeout
	constant.StreamingTimeout = 10
	t.Cleanup(func() { constant.StreamingTimeout = old })
	failure := `{"error":{"code":"violation_fee.grok.csam","type":"policy_error","message":"fixture fee"},"usage":{"prompt_tokens":5,"completion_tokens":7,"total_tokens":12}}`
	for _, tc := range []struct {
		name   string
		stream bool
		handle func(*gin.Context, *relaycommon.RelayInfo, *http.Response) (*dto.Usage, *types.NewAPIError)
	}{
		{"json", false, openai.OpenaiHandler}, {"converted-json", false, openai.OaiChatToResponsesHandler}, {"stream", true, openai.OaiStreamHandler},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/", nil)
			info := &relaycommon.RelayInfo{DisablePing: true, RelayFormat: types.RelayFormatOpenAI, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "fixture"}}
			raw := failure
			if tc.stream {
				raw = "data: " + raw + "\n\n"
			}
			usage, apiErr := tc.handle(c, info, &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(raw))})
			require.NotNil(t, apiErr)
			assert.Nil(t, usage)
			assert.Equal(t, types.ErrorCodeViolationFeeGrokCSAM, apiErr.GetErrorCode(), "explicit policy fee must reach existing fee settlement rather than ordinary token billing")
		})
	}
}
