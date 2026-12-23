package controller

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupManageUserTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	require.NoError(t, i18n.Init())
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousRedisEnabled, previousSecret := common.RedisEnabled, common.SessionSecret
	previousMainDatabaseType, previousLogDatabaseType := common.MainDatabaseType(), common.LogDatabaseType()
	dialect := os.Getenv("TEST_MANAGE_USER_DIALECT")
	if dialect == "" {
		dialect = "sqlite"
	}
	databaseTypes := map[string]common.DatabaseType{
		"sqlite": common.DatabaseTypeSQLite, "mysql": common.DatabaseTypeMySQL, "postgres": common.DatabaseTypePostgreSQL,
	}
	require.Contains(t, databaseTypes, dialect)
	dsn := os.Getenv("TEST_" + strings.ToUpper(dialect) + "_DSN")
	db, _ := newAuditTestDatabase(t, dialect, dsn)
	logDB := db
	if os.Getenv("TEST_MANAGE_USER_SEPARATE_LOG_DB") == "1" {
		logDB, _ = newAuditTestDatabase(t, dialect, dsn)
	}
	model.DB, model.LOG_DB = db, logDB
	common.RedisEnabled = false
	common.SessionSecret = "manage-user-test-secret"
	common.SetDatabaseTypes(databaseTypes[dialect], databaseTypes[dialect])

	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.RedisEnabled, common.SessionSecret = previousRedisEnabled, previousSecret
		common.SetDatabaseTypes(previousMainDatabaseType, previousLogDatabaseType)
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
		if logDB != db {
			sqlLogDB, err := logDB.DB()
			if err == nil {
				_ = sqlLogDB.Close()
			}
		}
	})
	require.NoError(t, db.AutoMigrate(&model.ExternalIdentityClaim{}, &model.MarketingAccount{}, &model.User{}, &model.UserSession{}, &model.CasbinRule{}, &model.AuthzRole{}, &model.AuthFlow{}, &model.TwoFA{}, &model.PasskeyCredential{}, &model.UserAccessToken{}))
	require.NoError(t, logDB.AutoMigrate(&model.Log{}, &model.AuditLog{}))
	versionQuery := "SELECT version()"
	if dialect == "sqlite" {
		versionQuery = "SELECT sqlite_version()"
	}
	var version string
	require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
	t.Logf("database: %s %s, separate log database: %v", dialect, version, logDB != db)
	return db
}

func performManageUserRequest(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	return performVerifiedManageUserRequest(t, body, service.AuthIdentity{UserID: 9999}, "")
}

// performVerifiedManageUserRequest drives ManageUser as the root operator from
// a dashboard login session, carrying the step-up proof status or role changes need.
func performVerifiedManageUserRequest(t *testing.T, body string, identity service.AuthIdentity, proof string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/user/manage", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	if proof != "" {
		c.Request.Header.Set("X-Security-Proof", proof)
	}
	c.Set("id", identity.UserID)
	c.Set("role", common.RoleRootUser)
	c.Set("username", "root-operator")
	c.Set("session_id", identity.SessionID)
	c.Set("auth_version", identity.UserAuthVersion)
	c.Set("session_version", identity.SessionVersion)
	c.Set(common.RequestIdKey, "quota-test-request")
	ManageUser(c)
	return recorder
}

// manageUserProof signs the root operator in and issues a password-method proof
// bound to one ManageUser operation.
func manageUserProof(t *testing.T, db *gorm.DB, operation service.VerificationOperation) (service.AuthIdentity, string) {
	t.Helper()
	operator := createQuotaTestOperator(t, db, common.RoleRootUser)
	require.NoError(t, model.PublishUserAuthCache(operator.Id))
	bundle, err := service.CreateLoginSession(operator.Id, "password", "127.0.0.1", "manage-user-test")
	require.NoError(t, err)
	identity, err := service.ParseAccessToken(bundle.AccessToken)
	require.NoError(t, err)
	binding, err := service.BindVerificationOperation(operation)
	require.NoError(t, err)
	proof, _, err := service.IssueSecurityProof(identity, service.VerificationMethodPassword, binding)
	require.NoError(t, err)
	return identity, proof
}

func TestManageUserDisableAdvancesAuthVersionOnceAndRevokesSession(t *testing.T) {
	db := setupManageUserTestDB(t)
	now := time.Now().Unix()
	user := model.User{
		Username: "managed-disable-user", Password: "password", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1,
	}
	require.NoError(t, db.Create(&user).Error)
	require.NoError(t, db.Create(&model.UserSession{
		SID: "managed-disable-session", UserID: user.Id, Version: 1, UserAuthVersion: 1,
		Status: model.UserSessionStatusActive, RefreshHash: "refresh-hash", LoginMethod: "password",
		LastActiveAt: now, ExpiresAt: now + 3600,
	}).Error)

	identity, proof := manageUserProof(t, db, service.VerificationOperation{Scope: service.VerificationScopeAdminUserManage, Context: []byte(fmt.Sprintf(`{"user_id":%d,"action":"disable"}`, user.Id))})
	recorder := performVerifiedManageUserRequest(t, fmt.Sprintf(`{"id":%d,"action":"disable"}`, user.Id), identity, proof)
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Contains(t, recorder.Body.String(), `"success":true`)

	var updated model.User
	require.NoError(t, db.First(&updated, user.Id).Error)
	assert.Equal(t, common.UserStatusDisabled, updated.Status)
	assert.EqualValues(t, 2, updated.AuthVersion)
	var session model.UserSession
	require.NoError(t, db.First(&session, "sid = ?", "managed-disable-session").Error)
	assert.Equal(t, model.UserSessionStatusRevoked, session.Status)
}

func TestManageUserDemoteAdvancesAuthVersionAndRevokesSessionsOnce(t *testing.T) {
	db := setupManageUserTestDB(t)
	previousMaster := common.IsMasterNode
	common.IsMasterNode = false
	t.Cleanup(func() { common.IsMasterNode = previousMaster })
	require.NoError(t, authz.Init(db))

	now := time.Now().Unix()
	user := model.User{
		Username: "managed-demote-user", Password: "password", Role: common.RoleAdminUser,
		Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1,
	}
	require.NoError(t, db.Create(&user).Error)
	for _, sid := range []string{"managed-demote-session-one", "managed-demote-session-two"} {
		require.NoError(t, db.Create(&model.UserSession{
			SID: sid, UserID: user.Id, Version: 1, UserAuthVersion: 1,
			Status: model.UserSessionStatusActive, RefreshHash: "refresh-" + sid, LoginMethod: "password",
			LastActiveAt: now, ExpiresAt: now + 3600,
		}).Error)
	}

	sessionUpdateCount := 0
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register("test:count_demote_session_updates", func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "user_sessions" {
			sessionUpdateCount++
		}
	}))

	identity, proof := manageUserProof(t, db, service.VerificationOperation{Scope: service.VerificationScopeAdminUserManage, Context: []byte(fmt.Sprintf(`{"user_id":%d,"action":"demote"}`, user.Id))})
	recorder := performVerifiedManageUserRequest(t, fmt.Sprintf(`{"id":%d,"action":"demote"}`, user.Id), identity, proof)
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Contains(t, recorder.Body.String(), `"success":true`)

	var updated model.User
	require.NoError(t, db.First(&updated, user.Id).Error)
	assert.Equal(t, common.RoleCommonUser, updated.Role)
	assert.EqualValues(t, 2, updated.AuthVersion)
	var sessions []model.UserSession
	require.NoError(t, db.Where("user_id = ?", user.Id).Order("sid asc").Find(&sessions).Error)
	require.Len(t, sessions, 2)
	for _, session := range sessions {
		assert.Equal(t, model.UserSessionStatusRevoked, session.Status)
		assert.Equal(t, "admin_demote", session.RevokedReason)
	}
	assert.Equal(t, 1, sessionUpdateCount)
}

func TestManageUserDeleteReturnsImmediatelyAndUnknownActionFails(t *testing.T) {
	db := setupManageUserTestDB(t)
	deleted := model.User{
		Username: "managed-delete-user", Password: "password", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, AffCode: "delete-aff",
	}
	require.NoError(t, db.Create(&deleted).Error)

	identity, proof := manageUserProof(t, db, service.VerificationOperation{Scope: service.VerificationScopeAdminUserDelete, Context: []byte(fmt.Sprintf(`{"user_id":%d}`, deleted.Id))})
	recorder := performVerifiedManageUserRequest(t, fmt.Sprintf(`{"id":%d,"action":"delete"}`, deleted.Id), identity, proof)
	assert.Contains(t, recorder.Body.String(), `"success":true`)
	var deletedCount int64
	require.NoError(t, db.Unscoped().Model(&model.User{}).Where("id = ? AND deleted_at IS NOT NULL", deleted.Id).Count(&deletedCount).Error)
	assert.EqualValues(t, 1, deletedCount)

	unchanged := model.User{
		Username: "managed-unknown-user", Password: "password", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, AffCode: "unknown-aff",
	}
	require.NoError(t, db.Create(&unchanged).Error)
	recorder = performManageUserRequest(t, fmt.Sprintf(`{"id":%d,"action":"unknown"}`, unchanged.Id))
	assert.Contains(t, recorder.Body.String(), `"success":false`)
	require.NoError(t, db.First(&unchanged, unchanged.Id).Error)
	assert.EqualValues(t, 1, unchanged.AuthVersion)
	assert.Equal(t, common.UserStatusEnabled, unchanged.Status)
}

func createQuotaTestOperator(t *testing.T, db *gorm.DB, role int) model.User {
	t.Helper()
	if role == 0 {
		role = common.RoleRootUser
	}
	operator := model.User{Id: 9999, Username: "root-operator", Password: "root-operator-hash", Role: role, Status: common.UserStatusEnabled, AuthVersion: 1, AffCode: "root-operator-aff"}
	require.NoError(t, db.Create(&operator).Error)
	return operator
}

func TestManageUserQuotaRequiresRecordedFundingForEveryAccount(t *testing.T) {
	for _, managed := range []bool{false, true} {
		for _, mode := range []string{"add", "subtract", "override"} {
			t.Run(fmt.Sprintf("managed_%t_%s", managed, mode), func(t *testing.T) {
				db := setupManageUserTestDB(t)
				user := model.User{Username: "quota-owner", Role: common.RoleCommonUser, Quota: 1000, AffCode: "quota-owner-aff"}
				require.NoError(t, db.Create(&user).Error)
				createQuotaTestOperator(t, db, common.RoleRootUser)
				if managed {
					require.NoError(t, db.Create(&model.MarketingAccount{UserID: user.Id, OriginState: "verified"}).Error)
				}
				recorder := performManageUserRequest(t, fmt.Sprintf(`{"id":%d,"action":"add_quota","mode":%q,"value":500}`, user.Id, mode))
				require.Contains(t, recorder.Body.String(), `"success":false`)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, 1000, user.Quota)
				var logs int64
				require.NoError(t, model.LOG_DB.Model(&model.Log{}).Count(&logs).Error)
				assert.Zero(t, logs, "a rejected administrative edit is not a payment")
				var audits []model.AuditLog
				require.NoError(t, model.LOG_DB.Find(&audits).Error)
				require.Len(t, audits, 1)
				assert.False(t, audits[0].Success)
				var reason string
				encoded, err := common.Marshal(audits[0].Other.Op.Params["failure_reason"])
				require.NoError(t, err)
				require.NoError(t, common.Unmarshal(encoded, &reason))
				assert.Equal(t, "recorded_funding_required", reason)
			})
		}
	}
}

func TestManageUserQuotaFailuresDoNotRecordTopup(t *testing.T) {
	for _, tc := range []struct {
		name, mode string
		value      int
	}{
		{"zero_add", "add", 0},
		{"negative_subtract", "subtract", -1},
		{"invalid_mode", "invalid", 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupManageUserTestDB(t)
			createQuotaTestOperator(t, db, common.RoleRootUser)
			user := model.User{Username: "quota-owner", Role: common.RoleCommonUser, Quota: 1000}
			require.NoError(t, db.Create(&user).Error)

			recorder := performManageUserRequest(t, fmt.Sprintf(`{"id":%d,"action":"add_quota","mode":%q,"value":%d}`, user.Id, tc.mode, tc.value))
			assert.Contains(t, recorder.Body.String(), `"success":false`)
			require.NoError(t, db.First(&user, user.Id).Error)
			assert.Equal(t, 1000, user.Quota)
			var logCount, auditCount int64
			require.NoError(t, model.LOG_DB.Model(&model.Log{}).Count(&logCount).Error)
			require.NoError(t, model.LOG_DB.Model(&model.AuditLog{}).Count(&auditCount).Error)
			assert.Zero(t, logCount)
			assert.EqualValues(t, 1, auditCount)
			var audit model.AuditLog
			require.NoError(t, model.LOG_DB.First(&audit).Error)
			assert.False(t, audit.Success)
			params, err := common.Marshal(audit.Other.Op.Params)
			require.NoError(t, err)
			assert.NotContains(t, string(params), `"from"`)
			assert.NotContains(t, string(params), `"to"`)
			assert.NotContains(t, string(params), `"target_username"`)
			assert.NotContains(t, string(params), "quota update unavailable")
			reason := "invalid_parameters"
			assert.Contains(t, string(params), `"failure_reason":"`+reason+`"`)
			assert.Contains(t, string(params), fmt.Sprintf(`"requested_quota":%d`, tc.value))
		})
	}
}

func TestManageUserQuotaAuditFailureDoesNotPermitBalanceEdit(t *testing.T) {
	db := setupManageUserTestDB(t)
	createQuotaTestOperator(t, db, common.RoleRootUser)
	user := model.User{Username: "quota-owner", Role: common.RoleCommonUser, Quota: 1000}
	require.NoError(t, db.Create(&user).Error)
	require.NoError(t, model.LOG_DB.Callback().Create().Before("gorm:create").Register("test:fail_quota_log", func(tx *gorm.DB) {
		if tx.Statement.Table == "audit_logs" {
			tx.AddError(errors.New("audit unavailable"))
		}
	}))
	recorder := performManageUserRequest(t, fmt.Sprintf(`{"id":%d,"action":"add_quota","mode":"add","value":500}`, user.Id))
	assert.Contains(t, recorder.Body.String(), `"success":false`)
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, 1000, user.Quota)
	var count int64
	require.NoError(t, model.LOG_DB.Model(&model.Log{}).Count(&count).Error)
	assert.Zero(t, count)
}

func TestManageUserQuotaTargetsAndWalletBounds(t *testing.T) {
	for _, tc := range []struct {
		name, mode, reason                                string
		before, value, targetID, targetRole, operatorRole int
		deleted, failRead                                 bool
	}{
		{name: "zero_id", mode: "add", value: 1, reason: "invalid_parameters"},
		{name: "negative_id", mode: "subtract", value: 1, targetID: -1, reason: "invalid_parameters"},
		{name: "missing", mode: "override", value: 1, targetID: 12345, reason: "target_not_found"},
		{name: "deleted", mode: "add", value: 1, targetID: 1, deleted: true, reason: "target_not_found"},
		{name: "peer_admin", mode: "add", value: 1, targetID: 1, targetRole: common.RoleAdminUser, operatorRole: common.RoleAdminUser, reason: "permission_denied"},
		{name: "higher_role", mode: "override", value: 1, targetID: 1, targetRole: common.RoleRootUser, operatorRole: common.RoleAdminUser, reason: "permission_denied"},
		{name: "read_error", mode: "add", value: 1, targetID: 1, failRead: true, reason: "database_error"},
		{name: "add_overflow", mode: "add", before: common.MaxWalletQuota, value: 1, targetID: 1, reason: "recorded_funding_required"},
		{name: "subtract_underflow", mode: "subtract", before: -common.MaxWalletQuota, value: 1, targetID: 1, reason: "recorded_funding_required"},
		{name: "oversized_add", mode: "add", value: common.MaxWalletQuota + 1, targetID: 1, reason: "quota_limit_exceeded"},
		{name: "oversized_subtract", mode: "subtract", value: common.MaxWalletQuota + 1, targetID: 1, reason: "quota_limit_exceeded"},
		{name: "oversized_override", mode: "override", value: -common.MaxWalletQuota - 1, targetID: 1, reason: "quota_limit_exceeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupManageUserTestDB(t)
			createQuotaTestOperator(t, db, tc.operatorRole)
			user := model.User{Id: 1, Username: "private-target-name", Role: tc.targetRole, Quota: tc.before}
			require.NoError(t, db.Create(&user).Error)
			if tc.deleted {
				require.NoError(t, db.Delete(&user).Error)
			}
			if tc.failRead {
				require.NoError(t, db.Callback().Query().Before("gorm:query").Register("test:quota_read_error", func(tx *gorm.DB) {
					if tx.Statement.Table == "users" && len(tx.Statement.Selects) == 0 {
						tx.AddError(errors.New("private database error"))
					}
				}))
			}
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/user/manage", strings.NewReader(fmt.Sprintf(`{"id":%d,"action":"add_quota","mode":%q,"value":%d}`, tc.targetID, tc.mode, tc.value)))
			role := tc.operatorRole
			if role == 0 {
				role = common.RoleRootUser
			}
			c.Set("id", 9999)
			c.Set("role", role)
			ManageUser(c)
			require.Contains(t, recorder.Body.String(), `"success":false`)
			if tc.failRead {
				require.NoError(t, db.Callback().Query().Remove("test:quota_read_error"))
			}
			require.NoError(t, db.Unscoped().First(&user, user.Id).Error)
			assert.Equal(t, tc.before, user.Quota)
			var audits []model.AuditLog
			require.NoError(t, model.LOG_DB.Find(&audits).Error)
			require.Len(t, audits, 1)
			assert.False(t, audits[0].Success)
			params, err := common.Marshal(audits[0].Other.Op.Params)
			require.NoError(t, err)
			expected, err := common.Marshal(model.AuditFields{"target_user_id": tc.targetID, "mode": tc.mode, "requested_quota": tc.value, "failure_reason": tc.reason})
			require.NoError(t, err)
			assert.JSONEq(t, string(expected), string(params))
			assert.NotContains(t, audits[0].Content, user.Username)
			var count int64
			require.NoError(t, model.LOG_DB.Model(&model.Log{}).Count(&count).Error)
			assert.Zero(t, count)
		})
	}
}

func TestManageUserQuotaMiddlewareKeepsOneOperationPerRequest(t *testing.T) {
	db := setupManageUserTestDB(t)
	pat := model.AccessTokenPrefix + common.GetUUID()
	operator := model.User{Id: 9999, Username: "root-operator", Role: common.RoleRootUser, Status: common.UserStatusEnabled, AuthVersion: 1, Quota: 1000}
	require.NoError(t, db.Create(&operator).Error)
	grant := &model.UserAccessToken{Name: "quota middleware fixture", TokenHash: model.AccessTokenFingerprint(pat), TokenHint: model.AccessTokenHint(pat), ExpiresAt: time.Now().Add(time.Hour).Unix()}
	require.NoError(t, grant.SetScopes([]string{"user:write"}))
	require.NoError(t, model.CreateUserAccessToken(operator.Id, grant, 1))
	router := gin.New()
	router.Use(middleware.RequestId(), middleware.AccessTokenAudit())
	router.POST("/api/user/manage", middleware.AdminAuth(), ManageUser)
	for _, tc := range []struct {
		body, action string
		success      bool
	}{
		{`{"id":9999,"action":"add_quota","mode":"add","value":100}`, "user.quota_add", false},
		{`{"id":9999,"action":"add_quota","mode":"subtract","value":0}`, "user.quota_subtract", false},
		{`{"id":9999,"action":"add_quota","mode":"invalid","value":1}`, "generic", false},
		{`{"id":`, "generic", false},
	} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/api/user/manage", strings.NewReader(tc.body))
		request.Header.Set("Authorization", "Bearer "+pat)
		request.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(recorder, request)
		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.Contains(t, recorder.Body.String(), fmt.Sprintf(`"success":%t`, tc.success))
		requestID := recorder.Header().Get(common.RequestIdKey)
		require.NotEmpty(t, requestID)
		var audits []model.AuditLog
		require.NoError(t, model.LOG_DB.Where("request_id = ?", requestID).Find(&audits).Error)
		require.Len(t, audits, 2, "one operation audit and one PAT request audit")
		for _, audit := range audits {
			assert.Equal(t, tc.success, audit.Success)
			if audit.Category != model.AuditCategoryOperation {
				continue
			}
			assert.Equal(t, tc.action, audit.Action)
			assert.Equal(t, operator.Id, audit.UserId)
			assert.Equal(t, "/api/user/manage", audit.Route)
			if tc.success {
				params, err := common.Marshal(audit.Other.Op.Params)
				require.NoError(t, err)
				assert.Contains(t, string(params), `"target_user_id":9999`)
				assert.Contains(t, string(params), `"target_username":"root-operator"`)
			}
		}
		var count int64
		require.NoError(t, model.LOG_DB.Model(&model.Log{}).Where("request_id = ?", requestID).Count(&count).Error)
		if tc.success {
			assert.EqualValues(t, 1, count)
		} else {
			assert.Zero(t, count)
		}
	}
	require.NoError(t, db.First(&operator, operator.Id).Error)
	assert.Equal(t, 1000, operator.Quota)
}

func TestManageUserQuotaConcurrentEditsRemainRejected(t *testing.T) {
	db := setupManageUserTestDB(t)
	user := model.User{Username: "concurrent-quota", Quota: 1000}
	require.NoError(t, db.Create(&user).Error)
	var ready sync.WaitGroup
	ready.Add(2)
	release := make(chan struct{})
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register("test:concurrent_quota_start", func(tx *gorm.DB) {
		if tx.Statement.Table == "users" {
			ready.Done()
			<-release
		}
	}))
	type result struct {
		adjustment *model.UserQuotaAdjustment
		err        error
		value      int
	}
	results := make(chan result, 2)
	for _, value := range []int{10, 20} {
		go func(value int) {
			adjustment, err := model.AdjustUserQuota(user.Id, common.RoleRootUser, "add", value)
			results <- result{adjustment, err, value}
		}(value)
	}
	ready.Wait()
	close(release)
	for range 2 {
		result := <-results
		require.ErrorIs(t, result.err, model.ErrMarketingBalanceEdit)
		assert.Nil(t, result.adjustment)
	}
	require.NoError(t, db.Callback().Query().Remove("test:concurrent_quota_start"))
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, 1000, user.Quota)
}

func TestManageUserQuotaRejectionPreservesCachedBalance(t *testing.T) {
	for _, tc := range []struct {
		name, mode                          string
		before, cached, value               int
		failUpdate, failCache, missingCache bool
	}{
		{name: "add_preserves_reservations", mode: "add", before: 1000, cached: 900, value: 500},
		{name: "subtract_preserves_reservations", mode: "subtract", before: 1000, cached: 900, value: 500},
		{name: "override_preserves_reservations", mode: "override", before: 1000, cached: 900, value: 2000},
		{name: "large_override_rejected", mode: "override", before: common.MaxWalletQuota - 1, cached: common.MaxWalletQuota - 1, value: -common.MaxWalletQuota},
		{name: "rejection_does_not_reach_update", mode: "subtract", before: 1000, cached: 900, value: 500, failUpdate: true},
		{name: "cache_error_does_not_enable_edit", mode: "add", before: 1000, value: 500, failCache: true},
		{name: "missing_cache_is_not_partially_created", mode: "add", before: 1000, value: 500, missingCache: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupManageUserTestDB(t)
			operator := createQuotaTestOperator(t, db, common.RoleRootUser)
			server := miniredis.RunT(t)
			oldRDB := common.RDB
			common.RDB = redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1})
			common.RedisEnabled = true
			t.Cleanup(func() { _ = common.RDB.Close(); common.RDB = oldRDB })
			user := model.User{Username: "cached-quota", Quota: tc.before, AuthVersion: 1}
			require.NoError(t, db.Create(&user).Error)
			cache, err := model.GetUserCache(user.Id)
			require.NoError(t, err)
			assert.Equal(t, tc.before, cache.Quota)
			_, err = model.GetUserCache(operator.Id)
			require.NoError(t, err)
			keys := server.Keys()
			var quotaKey string
			for _, key := range keys {
				if server.HGet(key, "Id") == strconv.Itoa(user.Id) && server.HGet(key, "Quota") != "" {
					quotaKey = key
					break
				}
			}
			require.NotEmpty(t, quotaKey)
			server.HSet(quotaKey, "Quota", strconv.Itoa(tc.cached))
			if tc.missingCache {
				server.Del(quotaKey)
			}
			if tc.failCache {
				server.SetError("ERR quota cache unavailable")
			}
			if tc.failUpdate {
				require.NoError(t, db.Callback().Update().After("gorm:update").Register("test:cache_quota_rollback", func(tx *gorm.DB) {
					if tx.Statement.Table == "users" {
						tx.AddError(errors.New("quota rollback"))
					}
				}))
			}
			recorder := performManageUserRequest(t, fmt.Sprintf(`{"id":%d,"action":"add_quota","mode":%q,"value":%d}`, user.Id, tc.mode, tc.value))
			assert.Contains(t, recorder.Body.String(), `"success":false`)
			require.NoError(t, db.First(&user, user.Id).Error)
			assert.Equal(t, tc.before, user.Quota)
			if tc.missingCache {
				// Log username lookup may hydrate the whole user after commit.
				if server.Exists(quotaKey) {
					assert.Equal(t, strconv.Itoa(user.Id), server.HGet(quotaKey, "Id"))
					assert.NotEmpty(t, server.HGet(quotaKey, "CacheSchema"))
					assert.Equal(t, strconv.Itoa(tc.before), server.HGet(quotaKey, "Quota"))
				}
			} else if !tc.failCache {
				assert.Equal(t, strconv.Itoa(tc.cached), server.HGet(quotaKey, "Quota"))
			}
		})
	}
}

// Saving notification settings starts from what the user stored: fields the
// form does not manage stay, and switches an older client leaves out keep
// their stored values. Only administrators change the channel and upstream
// switches, and a threshold of 0 means the site default.
func TestUpdateUserSettingKeepsWhatTheRequestLeavesOut(t *testing.T) {
	on, off := true, false
	stored := dto.UserSetting{
		NotifyType:                       dto.NotifyTypeBark,
		BarkUrl:                          "https://api.day.app/key/{{title}}/{{content}}",
		QuotaWarningThreshold:            500000,
		QuotaWarningEnabled:              &off,
		ChannelNotifyEnabled:             &on,
		UpstreamModelUpdateNotifyEnabled: true,
		Language:                         "zhCN",
		SidebarModules:                   `{"chat":{"enabled":true}}`,
		BillingPreference:                "wallet_only",
	}
	kept := func(setting dto.UserSetting) dto.UserSetting {
		setting.Language, setting.SidebarModules, setting.BillingPreference = stored.Language, stored.SidebarModules, stored.BillingPreference
		return setting
	}
	switchesChanged := `{"notify_type":"email","quota_warning_threshold":0,"quota_warning_enabled":true,"channel_notify_enabled":false,"upstream_model_update_notify_enabled":false}`
	for _, tc := range []struct {
		name        string
		role        int
		body        string
		wantSuccess bool
		want        dto.UserSetting
	}{
		{
			name:        "older client without the new switches",
			role:        common.RoleAdminUser,
			body:        `{"notify_type":"webhook","quota_warning_threshold":2000,"webhook_url":"https://example.com/hook","webhook_secret":"hook-secret","accept_unset_model_ratio_model":true,"record_ip_log":true}`,
			wantSuccess: true,
			want: kept(dto.UserSetting{
				NotifyType: dto.NotifyTypeWebhook, WebhookUrl: "https://example.com/hook", WebhookSecret: "hook-secret",
				QuotaWarningThreshold: 2000, QuotaWarningEnabled: &off, ChannelNotifyEnabled: &on, UpstreamModelUpdateNotifyEnabled: true,
				AcceptUnsetRatioModel: true, RecordIpLog: true,
			}),
		},
		{
			name:        "administrator changes the switches and uses the site default threshold",
			role:        common.RoleAdminUser,
			body:        switchesChanged,
			wantSuccess: true,
			want:        kept(dto.UserSetting{NotifyType: dto.NotifyTypeEmail, QuotaWarningEnabled: &on, ChannelNotifyEnabled: &off}),
		},
		{
			name:        "user cannot change the administrator switches",
			role:        common.RoleCommonUser,
			body:        switchesChanged,
			wantSuccess: true,
			want:        kept(dto.UserSetting{NotifyType: dto.NotifyTypeEmail, QuotaWarningEnabled: &on, ChannelNotifyEnabled: &on, UpstreamModelUpdateNotifyEnabled: true}),
		},
		{
			name: "negative threshold",
			role: common.RoleCommonUser,
			body: `{"notify_type":"email","quota_warning_threshold":-1}`,
			want: stored,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupManageUserTestDB(t)
			setting, err := common.Marshal(stored)
			require.NoError(t, err)
			user := model.User{Username: "setting-owner", Role: tc.role, Status: common.UserStatusEnabled, AffCode: "setting-owner-aff", Setting: string(setting)}
			require.NoError(t, db.Create(&user).Error)

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPut, "/api/user/setting", strings.NewReader(tc.body))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set("id", user.Id)
			UpdateUserSetting(c)

			assert.Contains(t, recorder.Body.String(), fmt.Sprintf(`"success":%t`, tc.wantSuccess))
			require.NoError(t, db.First(&user, user.Id).Error)
			assert.Equal(t, tc.want, user.GetSetting())
		})
	}
}

func setupRecordedAdminBalanceTest(t *testing.T) *gorm.DB {
	t.Helper()
	previousSettings := *operation_setting.GetGeneralSetting()
	previousQuota := common.QuotaPerUnit
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { *operation_setting.GetGeneralSetting() = previousSettings; common.QuotaPerUnit = previousQuota })
	db := setupManageUserTestDB(t)
	require.NoError(t, db.AutoMigrate(append(marketingRegistrationFixtureModels(), &model.MarketingMaintenanceOperation{}, &model.MarketingFunding{}, &model.MarketingAllocation{}, &model.MarketingFundingOperation{}, &model.MarketingDebit{}, &model.MarketingTokenHold{}, &model.Token{})...))
	return db
}

func TestRecordedAdminBalanceOverrideNegativeToZero(t *testing.T) {
	db := setupRecordedAdminBalanceTest(t)
	createQuotaTestOperator(t, db, common.RoleRootUser)
	user := model.User{Username: "recorded-wallet", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: -1000, AffCode: "recorded-wallet-aff", AuthVersion: 1}
	require.NoError(t, db.Create(&user).Error)
	require.NoError(t, db.Create(&model.MarketingAccount{UserID: user.Id, OriginState: "unverified", PaymentHistory: model.MarketingPaymentHistoryUnknown, PaidReserved: 123, Revision: 7}).Error)
	money, err := service.AdminBalanceMoney("0")
	require.NoError(t, err)
	conversionKey, err := money.ConversionKey()
	require.NoError(t, err)
	body := fmt.Sprintf(`{"id":%d,"action":"add_quota","mode":"override","amount":"0","currency":"USD","reason":"Correct the wallet balance","operation_id":"recorded-zero-0001","expected_snapshot":"-1000:7","conversion_key":%q}`, user.Id, conversionKey)
	response := performManageUserRequest(t, body)
	var result struct {
		Success bool
		Data    struct{ Before, After, Delta, Currency, OperationID string }
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	require.True(t, result.Success, response.Body.String())
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Zero(t, user.Quota)
	var account model.MarketingAccount
	require.NoError(t, db.First(&account, "user_id = ?", user.Id).Error)
	assert.EqualValues(t, 123, account.PaidReserved)
	assert.Equal(t, "unverified", account.OriginState)
	assert.Equal(t, model.MarketingPaymentHistoryUnknown, account.PaymentHistory)
	assert.EqualValues(t, 8, account.Revision)
	var entry model.MarketingLedgerEntry
	require.NoError(t, db.Where("user_id = ?", user.Id).First(&entry).Error)
	assert.Equal(t, "admin_balance_adjustment", entry.Kind)
	assert.EqualValues(t, 1000, entry.AmountQuota)
	assert.Zero(t, entry.PaymentID)
	assert.Zero(t, entry.GiftID)
	var logCount int64
	require.NoError(t, model.LOG_DB.Model(&model.Log{}).Count(&logCount).Error)
	assert.Zero(t, logCount, "an administrator adjustment must not become a top-up log")
	response = performManageUserRequest(t, body)
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	require.True(t, result.Success, response.Body.String())
	require.NoError(t, db.Model(&model.MarketingLedgerEntry{}).Where("user_id = ?", user.Id).Count(&logCount).Error)
	assert.EqualValues(t, 1, logCount)
}

func recordedBalanceBody(t *testing.T, userID int, mode, amount, operationID, snapshot string) string {
	t.Helper()
	money, err := service.AdminBalanceMoney(amount)
	require.NoError(t, err)
	key, err := money.ConversionKey()
	require.NoError(t, err)
	body, err := common.Marshal(map[string]any{"id": userID, "action": "add_quota", "mode": mode, "amount": amount, "currency": money.Currency, "reason": "Correct account balance", "operation_id": operationID, "expected_snapshot": snapshot, "conversion_key": key})
	require.NoError(t, err)
	return string(body)
}

func TestRecordedAdminBalanceTransactionsAndRetries(t *testing.T) {
	db := setupRecordedAdminBalanceTest(t)
	operator := createQuotaTestOperator(t, db, common.RoleRootUser)
	user := model.User{Username: "balance-retry", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 1000, AffCode: "balance-retry-aff", AuthVersion: 1}
	require.NoError(t, db.Create(&user).Error)
	body := recordedBalanceBody(t, user.Id, "add", "0.002", "retry-add-0001", "")
	require.Contains(t, performManageUserRequest(t, body).Body.String(), `"success":true`)
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, 2000, user.Quota)
	// A configuration change cannot reinterpret a committed operation.
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeCNY
	response := performManageUserRequest(t, body)
	require.Contains(t, response.Body.String(), `"success":true`)
	assert.Contains(t, response.Body.String(), `"replayed":true`)
	assert.Contains(t, response.Body.String(), `"currency":"USD"`)
	conflict := strings.Replace(body, "Correct account balance", "Different reason", 1)
	response = performManageUserRequest(t, conflict)
	assert.Equal(t, http.StatusConflict, response.Code)
	assert.Contains(t, response.Body.String(), `"ADMIN_BALANCE_REJECTED"`)
	// A new operation cannot silently use the old currency conversion.
	response = performManageUserRequest(t, strings.Replace(body, "retry-add-0001", "new-add-0002", 1))
	assert.Equal(t, http.StatusConflict, response.Code)
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	subtract := recordedBalanceBody(t, user.Id, "subtract", "0.001", "subtract-0001", "")
	require.Contains(t, performManageUserRequest(t, subtract).Body.String(), `"success":true`)
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, 1500, user.Quota)
	// Stale overwrites fail even when the requested target is explicitly zero.
	stale := recordedBalanceBody(t, user.Id, "override", "0", "stale-zero-0001", "1000:0")
	response = performManageUserRequest(t, stale)
	assert.Equal(t, http.StatusConflict, response.Code)
	// Replays recheck the administrator's current database role.
	require.NoError(t, db.Model(&operator).Update("role", common.RoleCommonUser).Error)
	response = performManageUserRequest(t, body)
	assert.Equal(t, http.StatusForbidden, response.Code)
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, 1500, user.Quota)
	assert.EqualValues(t, 1, user.AuthVersion)
	// An ordinary administrator retains the existing ability to manage common
	// users, while a peer administrator remains outside their authority.
	require.NoError(t, db.Model(&operator).Update("role", common.RoleAdminUser).Error)
	adminBody := recordedBalanceBody(t, user.Id, "add", "0.001", "ordinary-admin-0001", "")
	response = adminUserRequest(http.MethodPost, "/api/user/manage", adminBody, "", service.AuthIdentity{UserID: operator.Id}, common.RoleAdminUser, nil, ManageUser)
	require.Contains(t, response.Body.String(), `"success":true`)
	require.NoError(t, db.Model(&user).Update("role", common.RoleAdminUser).Error)
	peerBody := recordedBalanceBody(t, user.Id, "add", "0.001", "peer-admin-0001", "")
	response = adminUserRequest(http.MethodPost, "/api/user/manage", peerBody, "", service.AuthIdentity{UserID: operator.Id}, common.RoleAdminUser, nil, ManageUser)
	assert.Equal(t, http.StatusForbidden, response.Code)
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, 2000, user.Quota)
	var count int64
	require.NoError(t, db.Model(&model.MarketingPayment{}).Count(&count).Error)
	assert.Zero(t, count)
	require.NoError(t, db.Model(&model.MarketingGift{}).Count(&count).Error)
	assert.Zero(t, count)
	require.NoError(t, db.Model(&model.MarketingActivityFact{}).Count(&count).Error)
	assert.Zero(t, count)
}

func TestRecordedAdminBalanceLedgerFailureRollsBackWallet(t *testing.T) {
	db := setupRecordedAdminBalanceTest(t)
	createQuotaTestOperator(t, db, common.RoleRootUser)
	user := model.User{Username: "balance-atomic", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 1000, AffCode: "balance-atomic-aff"}
	require.NoError(t, db.Create(&user).Error)
	body := recordedBalanceBody(t, user.Id, "add", "0.002", "atomic-add-0001", "")
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register("test:adjustment_ledger_failure", func(tx *gorm.DB) {
		if tx.Statement.Table == "marketing_v2_ledger" {
			tx.AddError(errors.New("ledger unavailable"))
		}
	}))
	response := performManageUserRequest(t, body)
	assert.Equal(t, http.StatusServiceUnavailable, response.Code)
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, 1000, user.Quota)
	var count int64
	require.NoError(t, db.Model(&model.MarketingMaintenanceOperation{}).Count(&count).Error)
	assert.Zero(t, count)
	require.NoError(t, db.Callback().Create().Remove("test:adjustment_ledger_failure"))
	require.Contains(t, performManageUserRequest(t, body).Body.String(), `"success":true`)
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, 2000, user.Quota)
}

func TestRecordedAdminBalanceConcurrentOperationsAndDuplicate(t *testing.T) {
	db := setupRecordedAdminBalanceTest(t)
	createQuotaTestOperator(t, db, common.RoleRootUser)
	user := model.User{Username: "balance-concurrent", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 1000, AffCode: "balance-concurrent-aff"}
	require.NoError(t, db.Create(&user).Error)
	bodies := []string{recordedBalanceBody(t, user.Id, "add", "0.002", "concurrent-add-1", ""), recordedBalanceBody(t, user.Id, "add", "0.002", "concurrent-add-2", "")}
	// The third request repeats the first operation identity.
	bodies = append(bodies, bodies[0])
	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, len(bodies))
	for _, body := range bodies {
		go func() { <-start; results <- performManageUserRequest(t, body) }()
	}
	close(start)
	for range len(bodies) {
		response := <-results
		assert.Contains(t, response.Body.String(), `"success":true`)
	}
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, 3000, user.Quota)
	var count int64
	require.NoError(t, db.Model(&model.MarketingLedgerEntry{}).Where("kind = ?", "admin_balance_adjustment").Count(&count).Error)
	assert.EqualValues(t, 2, count)
}

func TestRecordedAdminBalanceCacheFailureReturnsCommittedResult(t *testing.T) {
	db := setupRecordedAdminBalanceTest(t)
	createQuotaTestOperator(t, db, common.RoleRootUser)
	server := miniredis.RunT(t)
	previous := common.RDB
	common.RDB = redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1})
	common.RedisEnabled = true
	t.Cleanup(func() { _ = common.RDB.Close(); common.RDB = previous })
	user := model.User{Username: "balance-cache", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 1000, AffCode: "balance-cache-aff"}
	require.NoError(t, db.Create(&user).Error)
	body := recordedBalanceBody(t, user.Id, "add", "0.002", "cache-add-0001", "")
	server.SetError("ERR cache unavailable")
	response := performManageUserRequest(t, body)
	require.Contains(t, response.Body.String(), `"success":true`)
	assert.Contains(t, response.Body.String(), `"cache_refresh_pending":true`)
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, 2000, user.Quota)
	server.SetError("")
	response = performManageUserRequest(t, body)
	require.Contains(t, response.Body.String(), `"success":true`)
	assert.Contains(t, response.Body.String(), `"replayed":true`)
	assert.Contains(t, response.Body.String(), `"cache_refresh_pending":false`)
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, 2000, user.Quota)
}

func TestRecordedAdminBalancePreservesLateSettlementAndRefund(t *testing.T) {
	for _, reversal := range []bool{false, true} {
		t.Run(fmt.Sprint(reversal), func(t *testing.T) {
			db := setupRecordedAdminBalanceTest(t)
			createQuotaTestOperator(t, db, common.RoleRootUser)
			user := model.User{Username: "balance-inflight", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 1000, AffCode: "balance-inflight-aff"}
			require.NoError(t, db.Create(&user).Error)
			require.NoError(t, db.Create(&model.MarketingAccount{UserID: user.Id, OpeningQuota: 1000, OriginState: "verified", PaymentHistory: model.MarketingPaymentHistoryUnknown}).Error)
			var funding *model.MarketingFunding
			require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
				_, err := model.GrantMarketingGift(tx, model.MarketingGiftInput{UserID: user.Id, Kind: "admin_gift", Reference: "original-gift", GrantedAt: 100, Money: model.MarketingMoneySnapshot{Amount: "200", QuotaPerUnit: "1", CurrencyPerUnit: "1", Currency: "USD"}})
				if err != nil {
					return err
				}
				funding, err = model.ReserveMarketingFunding(tx, model.MarketingReservationInput{UserID: user.Id, Playground: true, RequestReference: "inflight-request", QualifiedAt: 200, Quota: 1000, PricingEvidence: "original-price"})
				return err
			}))
			actual := int64(500)
			if reversal {
				require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
					_, err := model.SettleMarketingFunding(tx, model.MarketingSettlementInput{UserID: user.Id, FundingID: funding.ID, Version: 1, ActualQuota: &actual, EvidenceKind: "upstream_progress", Evidence: "observed progress"})
					return err
				}))
			} else {
				require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
					_, err := model.SettleMarketingFunding(tx, model.MarketingSettlementInput{UserID: user.Id, FundingID: funding.ID, Version: 1, EvidenceKind: "unknown", Evidence: "awaiting actual usage"})
					return err
				}))
			}
			require.NoError(t, db.First(&user, user.Id).Error)
			var beforeAccount model.MarketingAccount
			var beforeFunding model.MarketingFunding
			var beforeGift model.MarketingGift
			require.NoError(t, db.First(&beforeAccount, "user_id = ?", user.Id).Error)
			require.NoError(t, db.First(&beforeFunding, funding.ID).Error)
			require.NoError(t, db.First(&beforeGift, "user_id = ?", user.Id).Error)
			body := recordedBalanceBody(t, user.Id, "override", "0", "inflight-zero-0001", fmt.Sprintf("%d:%d", user.Quota, beforeAccount.Revision))
			require.Contains(t, performManageUserRequest(t, body).Body.String(), `"success":true`)
			var afterAccount model.MarketingAccount
			var afterFunding model.MarketingFunding
			var afterGift model.MarketingGift
			require.NoError(t, db.First(&afterAccount, "user_id = ?", user.Id).Error)
			require.NoError(t, db.First(&afterFunding, funding.ID).Error)
			require.NoError(t, db.First(&afterGift, "user_id = ?", user.Id).Error)
			assert.Equal(t, beforeAccount.PaidReserved, afterAccount.PaidReserved)
			assert.Equal(t, beforeAccount.OpeningQuota, afterAccount.OpeningQuota)
			assert.Equal(t, beforeAccount.OpeningAdjustmentQuota, afterAccount.OpeningAdjustmentQuota)
			assert.Equal(t, beforeFunding, afterFunding)
			assert.Equal(t, beforeGift, afterGift)
			want := -300
			if reversal {
				actual = 100
				want = 300
			}
			require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
				_, err := model.SettleMarketingFunding(tx, model.MarketingSettlementInput{UserID: user.Id, FundingID: funding.ID, Version: 2, ActualQuota: &actual, Final: true, EvidenceKind: "upstream_terminal", Evidence: "confirmed final usage"})
				return err
			}))
			require.NoError(t, db.First(&user, user.Id).Error)
			assert.Equal(t, want, user.Quota)
		})
	}
}

func TestRecordedAdminBalanceNoOpAndInvalidAmounts(t *testing.T) {
	db := setupRecordedAdminBalanceTest(t)
	createQuotaTestOperator(t, db, common.RoleRootUser)
	user := model.User{Username: "balance-noop", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 1000, AffCode: "balance-noop-aff"}
	require.NoError(t, db.Create(&user).Error)
	require.NoError(t, db.Create(&model.MarketingAccount{UserID: user.Id, OpeningQuota: 1000, OriginState: "unverified", PaymentHistory: model.MarketingPaymentHistoryUnknown, PaidReserved: 17, Revision: 5}).Error)
	body := recordedBalanceBody(t, user.Id, "override", "0.002", "noop-zero-0001", "1000:5")
	require.Contains(t, performManageUserRequest(t, body).Body.String(), `"success":true`)
	var count int64
	require.NoError(t, db.Model(&model.MarketingLedgerEntry{}).Count(&count).Error)
	assert.Zero(t, count)
	var account model.MarketingAccount
	require.NoError(t, db.First(&account, "user_id = ?", user.Id).Error)
	assert.EqualValues(t, 5, account.Revision)
	for i, amount := range []string{"", "0", "-1", "NaN", "1e20", "0.000000000001", "10000000000000000", "1.0000000000001"} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			invalid := strings.Replace(body, `"mode":"override"`, `"mode":"add"`, 1)
			invalid = strings.Replace(invalid, `"amount":"0.002"`, fmt.Sprintf(`"amount":%q`, amount), 1)
			invalid = strings.Replace(invalid, "noop-zero-0001", fmt.Sprintf("invalid-amount-%d", i), 1)
			response := performManageUserRequest(t, invalid)
			assert.Contains(t, response.Body.String(), `"success":false`)
			require.NoError(t, db.First(&user, user.Id).Error)
			assert.Equal(t, 1000, user.Quota)
		})
	}
}

func TestRecordedAdminBalancePreviewUsesServerCurrency(t *testing.T) {
	db := setupRecordedAdminBalanceTest(t)
	operator := createQuotaTestOperator(t, db, common.RoleRootUser)
	user := model.User{Username: "balance-preview", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: -1000, AffCode: "balance-preview-aff"}
	require.NoError(t, db.Create(&user).Error)
	previousRate := operation_setting.USDExchangeRate
	operation_setting.USDExchangeRate = 7
	t.Cleanup(func() { operation_setting.USDExchangeRate = previousRate })
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeCNY
	response := adminUserRequest(http.MethodGet, "/api/user/balance_adjustment?mode=override&amount=0", "", "", service.AuthIdentity{UserID: operator.Id}, common.RoleRootUser, gin.Params{{Key: "id", Value: fmt.Sprint(user.Id)}}, GetAdminBalanceAdjustmentPreview)
	var result struct {
		Success bool
		Data    struct{ Before, After, Currency, Snapshot string }
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	require.True(t, result.Success, response.Body.String())
	assert.Equal(t, "-0.014", result.Data.Before)
	assert.Equal(t, "0", result.Data.After)
	assert.Equal(t, "CNY", result.Data.Currency)
	assert.Equal(t, "-1000:0", result.Data.Snapshot)
	// A preview creates no financial or origin record.
	var count int64
	require.NoError(t, db.Model(&model.MarketingMaintenanceOperation{}).Count(&count).Error)
	assert.Zero(t, count)
	require.NoError(t, db.Model(&model.MarketingAccount{}).Count(&count).Error)
	assert.Zero(t, count)
}

func TestRecordedAdminBalanceWalletBoundsUseExactSignedDelta(t *testing.T) {
	db := setupRecordedAdminBalanceTest(t)
	createQuotaTestOperator(t, db, common.RoleRootUser)
	user := model.User{Username: "balance-limits", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: -common.MaxWalletQuota, AffCode: "balance-limits-aff"}
	require.NoError(t, db.Create(&user).Error)
	amount, _, err := service.MarketingWalletDisplayAmount(common.MaxWalletQuota)
	require.NoError(t, err)
	body := recordedBalanceBody(t, user.Id, "override", amount, "limit-override-0001", fmt.Sprintf("%d:0", user.Quota))
	require.Contains(t, performManageUserRequest(t, body).Body.String(), `"success":true`)
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, common.MaxWalletQuota, user.Quota)
	var entry model.MarketingLedgerEntry
	require.NoError(t, db.Where("kind = ?", "admin_balance_adjustment").First(&entry).Error)
	assert.EqualValues(t, 2*common.MaxWalletQuota, entry.AmountQuota)
	body = recordedBalanceBody(t, user.Id, "add", "0.000002", "limit-add-0001", "")
	response := performManageUserRequest(t, body)
	assert.Contains(t, response.Body.String(), `"success":false`)
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, common.MaxWalletQuota, user.Quota)
}
