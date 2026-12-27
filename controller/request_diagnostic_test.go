package controller

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestRequestDiagnosticDatabaseMatrix(t *testing.T) {
	for _, engine := range []string{"sqlite", "mysql", "postgres"} {
		for _, upgrade := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/upgrade=%t", engine, upgrade), func(t *testing.T) { verifyRequestDiagnosticDatabase(t, engine, upgrade) })
		}
	}
}
func verifyRequestDiagnosticDatabase(t *testing.T, engine string, upgrade bool) {
	t.Helper()

	var driver gorm.Dialector
	switch engine {
	case "sqlite":
		driver = sqlite.Open(t.TempDir() + "/diagnostics.sqlite")
	case "mysql":
		dsn := os.Getenv("TEST_MYSQL_DSN")
		if dsn == "" {
			t.Skip("explicit isolated MySQL test DSN required")
		}
		driver = mysql.Open(dsn)
	case "postgres":
		dsn := os.Getenv("TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("explicit isolated PostgreSQL test DSN required")
		}
		driver = postgres.Open(dsn)
	}
	var nonce [6]byte
	_, err := rand.Read(nonce[:])
	require.NoError(t, err)
	db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "diag_" + hex.EncodeToString(nonce[:]) + "_"}})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { assert.NoError(t, sqlDB.Close()) })
	// A released-model log is seeded before the additive diagnostic migration.
	legacy := model.Log{RequestId: "legacy-before-diagnostics", Content: "keep", Quota: 17}
	if upgrade {
		require.NoError(t, db.AutoMigrate(&model.Log{}))
		require.NoError(t, db.Create(&legacy).Error)
	}
	store, err := model.NewRequestDiagnosticStore(db, 4<<20, 16<<20)
	require.NoError(t, err)
	_, err = model.NewRequestDiagnosticStore(db, 4<<20, 16<<20)
	require.NoError(t, err)
	var kept model.Log
	if upgrade {
		require.NoError(t, db.First(&kept, legacy.Id).Error)
		assert.Equal(t, "keep", kept.Content)
		assert.Equal(t, 17, kept.Quota)
	}
	raw := make([]byte, 8<<20)
	_, err = rand.Read(raw)
	require.NoError(t, err) // Incompressible boundary evidence exercises SQL binary storage beyond small BLOB sizes.
	d := common.Diagnostic{RequestID: "request-full", TraceID: "entry-id", PeerRequestIDs: []string{"prism-id"}, Layer: "silvermoon", StartedAt: time.Now().UTC().Format(time.RFC3339Nano), Inbound: common.CompressDiagnosticBody(raw)}
	require.NoError(t, store.Save(context.Background(), d))
	require.NoError(t, store.Save(context.Background(), d))
	got, err := store.Body(context.Background(), d.RequestID)
	require.NoError(t, err)
	assert.Equal(t, raw, got)
	byPeer, err := store.Query(context.Background(), "prism-id")
	require.NoError(t, err)
	require.Len(t, byPeer, 1)
	assert.Equal(t, d.RequestID, byPeer[0].RequestID)
	// A new handle sees the same persisted evidence after startup/migration repeats.
	require.NoError(t, sqlDB.Close())
	db, err = gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "diag_" + hex.EncodeToString(nonce[:]) + "_"}})
	require.NoError(t, err)
	sqlDB, err = db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	reopened, err := model.NewRequestDiagnosticStore(db, 4<<20, 16<<20)
	require.NoError(t, err)
	store = reopened
	got, err = reopened.Body(context.Background(), d.RequestID)
	require.NoError(t, err)
	assert.Equal(t, raw, got)
	require.NoError(t, db.Model(&model.RequestDiagnosticBudget{}).Where("id = ?", 1).Update("body_limit", 1).Error)
	d.RequestID = "budget-denied"
	d.TraceID = "budget"
	d.Inbound = common.CompressDiagnosticBody([]byte("must not fit"))
	require.NoError(t, store.Save(context.Background(), d))
	records, err := store.Query(context.Background(), "budget")
	require.NoError(t, err)
	assert.Equal(t, "storage_budget", records[0].Inbound.State)

	if engine != "sqlite" {
		secondDB, e := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "diag_" + hex.EncodeToString(nonce[:]) + "_"}})
		require.NoError(t, e)
		secondSQL, e := secondDB.DB()
		require.NoError(t, e)
		secondSQL.SetMaxOpenConns(1)
		defer secondSQL.Close()
		secondStore, e := model.NewRequestDiagnosticStore(secondDB, 4<<20, 16<<20)
		require.NoError(t, e)
		var budget model.RequestDiagnosticBudget
		require.NoError(t, db.First(&budget, 1).Error)
		pending := common.CompressDiagnosticBody([]byte("one-race-body"))
		require.NoError(t, db.Model(&model.RequestDiagnosticBudget{}).Where("id = ?", 1).Update("body_limit", budget.BodyUsed+int64(len(pending.Data))).Error)
		results := make(chan error, 2)
		start := make(chan struct{})
		for n, sink := range []*model.RequestDiagnosticStore{store, secondStore} {
			go func(n int, sink *model.RequestDiagnosticStore) {
				<-start
				results <- sink.Save(context.Background(), common.Diagnostic{RequestID: fmt.Sprintf("race-%d", n), TraceID: "race", Layer: "silvermoon", StartedAt: time.Now().UTC().Format(time.RFC3339Nano), Inbound: pending})
			}(n, sink)
		}
		close(start)
		require.NoError(t, <-results)
		require.NoError(t, <-results)
		raceRows, e := store.Query(context.Background(), "race")
		require.NoError(t, e)
		require.Len(t, raceRows, 2)
		stored := 0
		for _, row := range raceRows {
			if row.Inbound.State == "stored" {
				stored++
			} else {
				assert.Equal(t, "storage_budget", row.Inbound.State)
			}
		}
		assert.Equal(t, 1, stored)
	}
	large := common.Diagnostic{RequestID: "large-summary", TraceID: "large-summary", Layer: "silvermoon", StartedAt: time.Now().UTC().Format(time.RFC3339Nano), Parameters: map[string]any{"bounded_parameter_fragments": strings.Repeat("x", 70<<10)}}
	require.NoError(t, store.Save(context.Background(), large))
	largeRows, e := store.Query(context.Background(), "large-summary")
	require.NoError(t, e)
	assert.Len(t, largeRows[0].Parameters["bounded_parameter_fragments"].(string), 70<<10)
	d.RequestID = "expired"
	d.TraceID = "expired"
	d.StartedAt = time.Now().Add(-8 * 24 * time.Hour).UTC().Format(time.RFC3339Nano)
	require.NoError(t, store.Save(context.Background(), d))
	_, err = store.Query(context.Background(), "expired")
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	n, err := store.Cleanup(context.Background(), time.Now())
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	// Diagnostic cleanup does not affect existing consume logs.
	if upgrade {
		require.NoError(t, db.First(&kept, legacy.Id).Error)
		assert.Equal(t, 17, kept.Quota)
	}
	tables := []any{&model.RequestDiagnosticBody{}, &model.RequestDiagnosticLink{}, &model.RequestDiagnosticRecord{}, &model.RequestDiagnosticBudget{}}
	if upgrade {
		tables = append(tables, &model.Log{})
	}
	for _, v := range tables {
		require.NoError(t, db.Migrator().DropTable(v))
	}
}

func TestRequestDiagnosticHTTPPersistenceAndReadOnlyAdminEndpoint(t *testing.T) {
	user, _ := setupAccessTokenAudit(t)
	db := model.DB
	_, adminJWT := createAccessTokenTestSession(t, user.Id, "diagnostic-session")
	scoped, _ := createScopedAccessToken(t, user.Id, time.Now().Unix()+3600, "log:read")
	sqlDB, err := db.DB()
	require.NoError(t, err)
	defer sqlDB.Close()
	sqlDB.SetMaxOpenConns(1)
	store, err := model.NewRequestDiagnosticStore(db, 1<<20, 1<<20)
	require.NoError(t, err)
	previous := model.DiagnosticSink
	sink := model.NewRequestDiagnosticSink(store)
	model.DiagnosticSink = sink
	t.Cleanup(func() { model.DiagnosticSink = previous })
	engine := gin.New()
	engine.Use(middleware.RequestId(), middleware.BodyStorageCleanup(), middleware.RequestDiagnostics())
	var requestID string
	engine.POST("/v1/chat/completions", func(c *gin.Context) {
		requestID = c.GetString(common.RequestIdKey)
		_, e := common.GetBodyStorage(c)
		require.NoError(t, e)
		common.RequestDiagnosticFrom(c.Request.Context()).Event("token_count_start", "")
		common.RequestDiagnosticFrom(c.Request.Context()).Event("token_count_done", "")
		other := model.NewLogOther()
		other.SetPublic("funding", map[string]any{"state": "settled", "gift_quota": 17, "paid_quota": 0})
		other.SetAdmin("local_count_tokens", true)
		_ = model.BuildConsumeLog(c, user.Id, model.RecordConsumeLogParams{PromptTokens: 253009, CompletionTokens: 1, Quota: 17, Other: other})
		c.Status(502)
	})
	raw := `{"model":"m","messages":[{"role":"system","content":"` + strings.Repeat("long ", 16000) + `"}],"reasoning_effort":"xhigh","stop":["tail-stop"]}`
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Diagnostic-Trace-ID", "entry-trace")
	engine.ServeHTTP(w, req)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, sink.Close(ctx))
	records, err := store.Query(context.Background(), "entry-trace")
	require.NoError(t, err)
	require.Len(t, records, 1)
	assert.Equal(t, "xhigh", records[0].Parameters["reasoning_effort"])
	assert.Equal(t, requestID, records[0].RequestID)
	assert.Equal(t, float64(17), records[0].Billing["quota"])
	assert.Equal(t, true, records[0].Billing["local_count_tokens"])
	got, err := store.Body(context.Background(), requestID)
	require.NoError(t, err)
	assert.Equal(t, raw, string(got))
	admin := gin.New()
	admin.GET("/api/log/diagnostics/:request_id", middleware.AdminAuth(), GetRequestDiagnostics)
	for _, authenticated := range []bool{false, true} {
		w = httptest.NewRecorder()
		req = httptest.NewRequest("GET", "/api/log/diagnostics/"+requestID+"?body=1", nil)
		if authenticated {
			req.Header.Set("Authorization", "Bearer "+adminJWT)
		}
		admin.ServeHTTP(w, req)
		if authenticated {
			assert.Equal(t, 200, w.Code)
			assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
			got, err = io.ReadAll(w.Body)
			require.NoError(t, err)
			assert.Equal(t, raw, string(got))
		} else {
			assert.Equal(t, http.StatusUnauthorized, w.Code)
			assert.NotContains(t, w.Body.String(), "tail-stop")
		}
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/api/log/diagnostics/"+requestID, nil)
	req.Header.Set("Authorization", "Bearer "+scoped)
	admin.ServeHTTP(w, req)
	assert.Equal(t, 200, w.Code)
	regular := &model.User{Username: "diagnostic-regular", Password: "placeholder", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, AffCode: "diag-regular"}
	require.NoError(t, model.DB.Create(regular).Error)
	_, regularJWT := createAccessTokenTestSession(t, regular.Id, "diagnostic-regular-session")
	w = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/api/log/diagnostics/"+requestID+"?body=1", nil)
	req.Header.Set("Authorization", "Bearer "+regularJWT)
	admin.ServeHTTP(w, req)
	assert.Equal(t, 403, w.Code)
	assert.NotContains(t, w.Body.String(), "tail-stop")

}

func TestRequestDiagnosticActualStreamSuccessAndCancellation(t *testing.T) {
	for _, cancelStream := range []bool{false, true} {
		name := "completed"
		if cancelStream {
			name = "canceled"
		}
		t.Run(name, func(t *testing.T) {
			db, e := gorm.Open(sqlite.Open(t.TempDir()+"/stream.sqlite"), &gorm.Config{})
			require.NoError(t, e)
			sqlDB, e := db.DB()
			require.NoError(t, e)
			sqlDB.SetMaxOpenConns(1)
			defer sqlDB.Close()
			store, e := model.NewRequestDiagnosticStore(db, 1<<20, 1<<20)
			require.NoError(t, e)
			sink := model.NewRequestDiagnosticSink(store)
			previous := model.DiagnosticSink
			model.DiagnosticSink = sink
			defer func() { model.DiagnosticSink = previous }()
			settings := operation_setting.GetGeneralSetting()
			oldPing := settings.PingIntervalEnabled
			settings.PingIntervalEnabled = false
			defer func() { settings.PingIntervalEnabled = oldPing }()
			oldTimeout := constant.StreamingTimeout
			constant.StreamingTimeout = 30
			defer func() { constant.StreamingTimeout = oldTimeout }()
			service.InitHttpClient()
			providerClosed := make(chan struct{})
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.NotEmpty(t, r.Header.Get("X-Silvermoon-Request-ID"))
				assert.Equal(t, "entry-stream", r.Header.Get("X-Diagnostic-Trace-ID"))
				w.Header().Set("X-PrismGate-Request-ID", "prism-fake-id")
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, ": keepalive\n\ndata:\n\n")
				_, _ = io.WriteString(w, "data: {\"id\":\"provider-response\",\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\" \"}}]}\n\n")
				w.(http.Flusher).Flush()
				if cancelStream {
					<-r.Context().Done()
					close(providerClosed)
					return
				}
				_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"answer\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":1}}\n\ndata: [DONE]\n\n")
			}))
			defer provider.Close()
			t.Setenv("REQUEST_DIAGNOSTIC_PEER_ORIGINS", provider.URL)
			engine := gin.New()
			engine.Use(middleware.RequestId(), middleware.BodyStorageCleanup(), middleware.RequestDiagnostics())
			engine.POST("/v1/chat/completions", func(c *gin.Context) {
				storage, e := common.GetBodyStorage(c)
				require.NoError(t, e)
				raw, e := storage.Bytes()
				require.NoError(t, e)
				req, e := http.NewRequestWithContext(c.Request.Context(), "POST", provider.URL, bytes.NewReader(raw))
				require.NoError(t, e)
				info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-test"}, StartTime: time.Now(), IsStream: true, RelayFormat: types.RelayFormatOpenAI}
				info.SetEstimatePromptTokens(3)
				resp, e := channel.DoRequest(c, req, info)
				require.NoError(t, e)
				_, relayErr := openai.OaiStreamHandler(c, info, resp)
				assert.Nil(t, relayErr)
			})
			proxy := httptest.NewServer(engine)
			raw := `{"model":"m","stream":true,"messages":[{"role":"system","content":"` + strings.Repeat("long ", 10000) + `"}],"reasoning_effort":"xhigh","stop":["tail-stop"]}`
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			req, e := http.NewRequestWithContext(ctx, "POST", proxy.URL+"/v1/chat/completions", strings.NewReader(raw))
			require.NoError(t, e)
			req.Header.Set("X-Diagnostic-Trace-ID", "entry-stream")
			req.Header.Set("Content-Type", "application/json")
			resp, e := http.DefaultClient.Do(req)
			require.NoError(t, e)
			if cancelStream {
				_, e = bufio.NewReader(resp.Body).ReadString('\n')
				require.NoError(t, e)
				cancel()
			} else {
				body, e := io.ReadAll(resp.Body)
				require.NoError(t, e)
				assert.Contains(t, string(body), "answer")
			}
			resp.Body.Close()
			proxy.Close()
			if cancelStream {
				select {
				case <-providerClosed:
				case <-time.After(3 * time.Second):
					t.Fatal("provider connection not closed")
				}
			}
			flushCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			require.NoError(t, sink.Close(flushCtx))
			records, e := store.Query(context.Background(), "entry-stream")
			require.NoError(t, e)
			require.Len(t, records, 1)
			d := records[0]
			assert.Greater(t, d.ReceivedBytes, int64(0))
			assert.Greater(t, d.WrittenBytes, int64(0))
			assert.Contains(t, d.PeerRequestIDs, "prism-fake-id")
			assert.GreaterOrEqual(t, d.Heartbeats, int64(2))
			if cancelStream {
				assert.NotEqual(t, "success", d.EndReason)
				assert.Equal(t, int64(0), d.EffectiveEvents)
				saved, e := store.Body(context.Background(), d.RequestID)
				require.NoError(t, e)
				assert.Equal(t, raw, string(saved))
			} else {
				assert.Equal(t, "success", d.EndReason)
				assert.True(t, d.TerminalSeen)
				assert.True(t, d.UsageSeen)
				assert.Greater(t, d.EffectiveEvents, int64(0))
				assert.Equal(t, "not_required", d.Inbound.State)
			}
		})
	}
}

type diagnosticFailedGinWriter struct{ gin.ResponseWriter }

func (w diagnosticFailedGinWriter) Write([]byte) (int, error)       { return 0, io.ErrClosedPipe }
func (w diagnosticFailedGinWriter) WriteString(string) (int, error) { return 0, io.ErrClosedPipe }
func TestRequestDiagnosticNonStreamWriteFailureAndDisabledHeaderFiltering(t *testing.T) {
	db, e := gorm.Open(sqlite.Open(t.TempDir()+"/write.sqlite"), &gorm.Config{})
	require.NoError(t, e)
	sqlDB, e := db.DB()
	require.NoError(t, e)
	defer sqlDB.Close()
	sqlDB.SetMaxOpenConns(1)
	store, e := model.NewRequestDiagnosticStore(db, 1<<20, 1<<20)
	require.NoError(t, e)
	sink := model.NewRequestDiagnosticSink(store)
	previous := model.DiagnosticSink
	model.DiagnosticSink = sink
	defer func() { model.DiagnosticSink = previous }()
	service.InitHttpClient()
	headers := make(chan http.Header, 2)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers <- r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"json-provider","choices":[{"message":{"content":"answer"}}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`)
	}))
	defer provider.Close()
	t.Setenv("REQUEST_DIAGNOSTIC_PEER_ORIGINS", provider.URL)
	engine := gin.New()
	engine.Use(middleware.RequestId(), middleware.BodyStorageCleanup(), func(c *gin.Context) { c.Writer = diagnosticFailedGinWriter{c.Writer}; c.Next() }, middleware.RequestDiagnostics())
	engine.POST("/v1/chat/completions", func(c *gin.Context) {
		body, e := common.GetBodyStorage(c)
		require.NoError(t, e)
		raw, e := body.Bytes()
		require.NoError(t, e)
		req, e := http.NewRequestWithContext(c.Request.Context(), "POST", provider.URL, bytes.NewReader(raw))
		require.NoError(t, e)
		resp, e := channel.DoRequest(c, req, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}})
		require.NoError(t, e)
		defer resp.Body.Close()
		data, e := io.ReadAll(resp.Body)
		require.NoError(t, e)
		c.Data(200, "application/json", data)
	})
	raw := `{"model":"m","messages":[{"role":"user","content":"original-request"}]}`
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(raw))
	req.Header.Set("X-Diagnostic-Trace-ID", "write-failed")
	engine.ServeHTTP(w, req)
	assert.NotEmpty(t, (<-headers).Get("X-Silvermoon-Request-ID"))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, sink.Close(ctx))
	records, e := store.Query(context.Background(), "write-failed")
	require.NoError(t, e)
	require.Len(t, records, 1)
	d := records[0]
	assert.Equal(t, "caller_write_failed", d.EndReason)
	assert.True(t, d.ContentInspected)
	assert.True(t, d.UsageSeen)
	assert.Equal(t, int64(1), d.EffectiveEvents)
	assert.Equal(t, "json-provider", d.ProviderRequestID)
	assert.NotEmpty(t, d.LastReadAt)
	assert.NotEmpty(t, d.WriteError)
	saved, e := store.Body(context.Background(), d.RequestID)
	require.NoError(t, e)
	assert.Equal(t, raw, string(saved))
	// An uninstrumented request still cannot forward caller-supplied internal identifiers.
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/outside", nil)
	upstream, e := http.NewRequestWithContext(c.Request.Context(), "POST", provider.URL, strings.NewReader("{}"))
	require.NoError(t, e)
	upstream.Header.Set("X-Silvermoon-Request-ID", "spoof")
	upstream.Header.Set("X-Diagnostic-Trace-ID", "spoof")
	resp, e := channel.DoRequest(c, upstream, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}})
	require.NoError(t, e)
	resp.Body.Close()
	seen := <-headers
	assert.Empty(t, seen.Get("X-Silvermoon-Request-ID"))
	assert.Empty(t, seen.Get("X-Diagnostic-Trace-ID"))
}

// The completion result is independent of a connection that closes while the
// relay is finishing its accounting. Exercise real response parsers and writers,
// including HTTP-200 failures that must never be promoted by usage or byte counts.
func TestRequestDiagnosticCompletionBoundary(t *testing.T) {
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	defer func() { constant.StreamingTimeout = oldTimeout }()
	settings := operation_setting.GetGeneralSetting()
	oldPing := settings.PingIntervalEnabled
	settings.PingIntervalEnabled = false
	defer func() { settings.PingIntervalEnabled = oldPing }()
	chat := `{"id":"complete","choices":[{"message":{"content":"answer"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`
	for _, tc := range []struct {
		name, body, want, writer                                                                               string
		cancelBefore, cancelAfter, responses, stream, readError, readCanceled, dispatchCanceled, businessError bool
	}{
		{name: "complete_then_close", body: chat, cancelAfter: true, want: "success"},
		{name: "complete_keepalive", body: chat, want: "success"},
		{name: "cancel_before_delivery", body: chat, cancelBefore: true, want: "inbound_context_done"},
		{name: "read_failure", body: chat, readError: true, cancelAfter: true, want: "relay_error"},
		{name: "read_canceled", body: chat, readCanceled: true, cancelAfter: true, want: "inbound_context_done"},
		{name: "masked_dispatch_canceled", dispatchCanceled: true, cancelAfter: true, want: "inbound_context_done"},
		{name: "malformed_json", body: chat[:len(chat)-1], cancelAfter: true, want: "relay_error"},
		{name: "chat_missing_finish_reason", body: strings.ReplaceAll(chat, `,"finish_reason":"stop"`, ""), cancelAfter: true, want: "missing_terminal"},
		{name: "chat_missing_choices_with_usage", body: `{"usage":{"prompt_tokens":5,"completion_tokens":2}}`, cancelAfter: true, want: "missing_terminal"},
		{name: "supplier_error_with_usage", body: `{"error":{"type":"supplier_error","message":"failed"},"usage":{"prompt_tokens":5,"completion_tokens":2}}`, want: "response_failed"},
		{name: "write_failure", body: chat, writer: "failed", cancelAfter: true, want: "caller_write_failed"},
		{name: "short_write", body: chat, writer: "short", cancelAfter: true, want: "caller_write_failed"},
		{name: "flush_failure_after_body", body: chat, writer: "flush", cancelAfter: true, want: "caller_write_failed"},
		{name: "business_failure_after_body", body: chat, businessError: true, cancelAfter: true, want: "relay_error"},
		{name: "responses_complete_then_close", body: `{"status":"completed","output":[],"usage":{"input_tokens":5,"output_tokens":2}}`, responses: true, cancelAfter: true, want: "success"},
		{name: "responses_failed_with_usage", body: `{"status":"failed","output":[],"usage":{"input_tokens":5,"output_tokens":2}}`, responses: true, cancelAfter: true, want: "response_failed"},
		{name: "responses_incomplete_with_usage", body: `{"status":"incomplete","output":[],"usage":{"input_tokens":5,"output_tokens":2}}`, responses: true, cancelAfter: true, want: "response_incomplete"},
		{name: "responses_missing_terminal_with_usage", body: `{"output":[],"usage":{"input_tokens":5,"output_tokens":2}}`, responses: true, cancelAfter: true, want: "missing_terminal"},
		{name: "stream_incomplete_with_terminal", body: "data: {\"type\":\"response.incomplete\",\"response\":{\"status\":\"incomplete\",\"usage\":{\"input_tokens\":5,\"output_tokens\":2}}}\n\ndata: [DONE]\n\n", responses: true, stream: true, cancelAfter: true, want: "response_incomplete"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(t.TempDir()+"/boundary.sqlite"), &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			defer sqlDB.Close()
			store, err := model.NewRequestDiagnosticStore(db, 1<<20, 1<<20)
			require.NoError(t, err)
			sink := model.NewRequestDiagnosticSink(store)
			previous := model.DiagnosticSink
			model.DiagnosticSink = sink
			defer func() { model.DiagnosticSink = previous }()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			engine := gin.New()
			engine.Use(middleware.RequestId(), func(c *gin.Context) {
				switch tc.writer {
				case "failed":
					c.Writer = diagnosticFailedGinWriter{c.Writer}
				case "short":
					c.Writer = diagnosticShortGinWriter{c.Writer}
				case "flush":
					c.Writer = diagnosticFlushFailedGinWriter{c.Writer}
				}
				c.Next()
			}, middleware.RequestDiagnostics())
			engine.POST("/v1/chat/completions", func(c *gin.Context) {
				info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-test"}, StartTime: time.Now(), IsStream: tc.stream, RelayFormat: types.RelayFormatOpenAI, RelayMode: relayconstant.RelayModeChatCompletions}
				info.SetEstimatePromptTokens(5)
				reader := io.Reader(strings.NewReader(tc.body))
				if tc.readError {
					reader = io.MultiReader(reader, diagnosticReadFailure{io.ErrUnexpectedEOF})
				}
				if tc.readCanceled {
					reader = io.MultiReader(reader, diagnosticReadFailure{context.Canceled})
				}
				recorder := common.RequestDiagnostic(c)
				header := http.Header{"Content-Type": {"application/json"}}
				if tc.stream {
					header.Set("Content-Type", "text/event-stream")
				}
				recorder.Headers(header)
				resp := &http.Response{StatusCode: 200, Header: header, Body: recorder.Body(io.NopCloser(reader))}
				if tc.cancelBefore {
					cancel()
				}
				var apiErr *types.NewAPIError
				switch {
				case tc.dispatchCanceled:
					recorder.ObserveUpstreamError(context.Canceled)
					apiErr = types.NewError(context.Canceled, types.ErrorCodeDoRequestFailed, types.ErrOptionWithHideErrMsg("upstream error: do request failed"))
				case tc.stream:
					_, apiErr = openai.OaiResponsesStreamHandler(c, info, resp)
				case tc.responses:
					_, apiErr = openai.OaiResponsesHandler(c, info, resp)
				default:
					_, apiErr = openai.OpenaiHandler(c, info, resp)
				}
				if tc.businessError {
					apiErr = types.NewError(io.ErrUnexpectedEOF, types.ErrorCodeBadResponse)
				}
				// Simulate the error envelope even when status mapping keeps HTTP 200.
				if apiErr != nil {
					c.JSON(200, gin.H{"error": "response failed"})
				}
				if tc.cancelAfter {
					cancel()
				}
				service.RecordRelayDiagnosticResult(c, info, apiErr)
			})
			request := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{}`)).WithContext(ctx)
			request.Header.Set("X-Diagnostic-Trace-ID", tc.name)
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, request)
			flushCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			require.NoError(t, sink.Close(flushCtx))
			records, err := store.Query(context.Background(), tc.name)
			require.NoError(t, err)
			require.Len(t, records, 1)
			d := records[0]
			assert.Equal(t, tc.want, d.EndReason)
			require.NotEmpty(t, d.Events)
			assert.Equal(t, "finished", d.Events[len(d.Events)-1].Name)
			assert.Equal(t, tc.want, d.Events[len(d.Events)-1].Detail)
			if tc.want == "success" {
				assert.Contains(t, w.Body.String(), `"usage"`)
				assert.Equal(t, "not_required", d.Inbound.State)
			}
		})
	}
}

type diagnosticShortGinWriter struct{ gin.ResponseWriter }

func (w diagnosticShortGinWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

type diagnosticFlushFailedGinWriter struct{ gin.ResponseWriter }

func (w diagnosticFlushFailedGinWriter) FlushError() error { return io.ErrClosedPipe }

type diagnosticReadFailure struct{ err error }

func (r diagnosticReadFailure) Read([]byte) (int, error) { return 0, r.err }
