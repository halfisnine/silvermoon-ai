package controller

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSetupInitialGift(t *testing.T) {
	for _, tc := range []struct {
		name        string
		units, rate float64
		want        string
	}{
		{"default_conversion", 500000, 1, "200"},
		{"configured_conversion", 50000, 1, "2000"},
		{"configured_exchange_rate", 500000, 7.3, "1460"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupInitialGiftFixture(t)
			common.QuotaPerUnit, operation_setting.USDExchangeRate = tc.units, tc.rate
			response := postInitialGiftSetup(t, "installroot", "installer-password-123", "installer-password-123")
			require.True(t, response.Success, response.Message)
			var root model.User
			require.NoError(t, db.Where("role = ?", common.RoleRootUser).First(&root).Error)
			assert.Zero(t, root.Quota, "installation gift is not refundable paid cash")
			assert.True(t, common.ValidatePasswordAndHash("installer-password-123", root.Password))
			var account model.MarketingAccount
			require.NoError(t, db.First(&account, "user_id = ?", root.Id).Error)
			assert.Equal(t, "verified", account.OriginState)
			assert.Equal(t, model.MarketingPaymentHistoryNone, account.PaymentHistory)
			assert.Zero(t, account.PaymentSequence)
			assert.Zero(t, account.OpeningQuota)
			var gift model.MarketingGift
			require.NoError(t, db.Where("user_id = ?", root.Id).First(&gift).Error)
			assert.Equal(t, "system_initialization", gift.SourceKind)
			assert.Equal(t, "system-initialization:root", gift.SourceReference)
			assert.EqualValues(t, 100000000, gift.GrantedQuota)
			assert.Equal(t, gift.GrantedQuota, gift.RemainingQuota)
			assert.Zero(t, gift.ExpiresAt)
			for _, record := range []any{&model.MarketingPayment{}, &model.MarketingActivityFact{}} {
				var count int64
				require.NoError(t, db.Model(record).Count(&count).Error)
				assert.Zero(t, count, "initialization is neither payment nor marketing participation")
			}
			var ledger model.MarketingLedgerEntry
			require.NoError(t, db.Where("user_id = ?", root.Id).First(&ledger).Error)
			assert.Equal(t, "gift_credit", ledger.Kind)
			assert.Equal(t, gift.ID, ledger.GiftID)
			assert.Equal(t, gift.GrantedQuota, ledger.AmountQuota)
			view, err := service.ReadMarketingUserGifts(context.Background(), root.Id, gift.ID, service.MarketingUserFilter{Page: 1, PageSize: 20})
			require.NoError(t, err)
			detail, ok := view.(service.MarketingUserGift)
			require.True(t, ok)
			assert.Equal(t, "System initialization gift", detail.SourceNameKey)
			assert.Equal(t, tc.want, detail.GrantedAmount)
			assert.Equal(t, "CNY", detail.Currency)

			// A real reservation and settlement must work immediately with no
			// recharge or manual origin review, and consume only the gift.
			token := model.Token{UserId: root.Id, Key: "install-token", Name: "install", Status: common.TokenStatusEnabled, RemainQuota: 1000, ExpiredTime: -1}
			require.NoError(t, db.Create(&token).Error)
			now := time.Now().Unix()
			var funding *model.MarketingFunding
			require.NoError(t, model.WithMarketingTransaction(context.Background(), func(tx *gorm.DB) error {
				var err error
				funding, err = model.ReserveMarketingFunding(tx, model.MarketingReservationInput{UserID: root.Id, TokenID: token.Id, RequestReference: "install-call", QualifiedAt: now, Quota: 100, PricingEvidence: "initialization regression"})
				return err
			}))
			require.NoError(t, model.WithMarketingTransaction(context.Background(), func(tx *gorm.DB) error {
				cost := int64(100)
				_, err := model.SettleMarketingFunding(tx, model.MarketingSettlementInput{UserID: root.Id, FundingID: funding.ID, Version: 1, ActualQuota: &cost, Final: true, EvidenceKind: "upstream_terminal", Evidence: "initialization regression"})
				return err
			}))
			require.NoError(t, db.First(&gift, gift.ID).Error)
			assert.EqualValues(t, 100, gift.ConsumedQuota)
			assert.EqualValues(t, 99999900, gift.RemainingQuota)
			require.NoError(t, db.First(&root, root.Id).Error)
			assert.Zero(t, root.Quota)
			assert.NotZero(t, funding.ID)

			// Both a normal replay and another instance without local Setup
			// knowledge must leave the original grant and credentials intact.
			assert.False(t, postInitialGiftSetup(t, "otherroot", "other-password-123", "other-password-123").Success)
			constant.Setup = false
			require.True(t, postInitialGiftSetup(t, "otherroot", "other-password-123", "other-password-123").Success)
			for _, record := range []any{&model.User{}, &model.MarketingAccount{}, &model.MarketingGift{}} {
				var count int64
				require.NoError(t, db.Model(record).Count(&count).Error)
				assert.EqualValues(t, 1, count)
			}
			require.NoError(t, db.First(&root, root.Id).Error)
			assert.Equal(t, "installroot", root.Username)

			// No synthetic first payment: the first real recharge stays first.
			require.NoError(t, model.WithMarketingTransaction(context.Background(), func(tx *gorm.DB) error {
				payment, err := model.CreditMarketingPayment(tx, model.MarketingPaymentInput{UserID: root.Id, Kind: "paid_code", Reference: "install-first-payment", PaidCents: 100, PostedAt: now + 1, Money: model.MarketingMoneySnapshot{Amount: "1", QuotaPerUnit: "50000", CurrencyPerUnit: "1", Currency: "CNY"}})
				if err == nil {
					assert.Equal(t, model.MarketingFirstPaymentConfirmed, payment.FirstStatus)
				}
				return err
			}))
		})
	}
	t.Run("validation_and_atomic_rollback", func(t *testing.T) {
		db := setupInitialGiftFixture(t)
		assert.False(t, postInitialGiftSetup(t, "installroot", "installer-password-123", "wrong-password").Success)
		assert.False(t, postInitialGiftSetup(t, "installroot", "short", "short").Success)
		failure := errors.New("injected installation ledger failure")
		require.NoError(t, db.Callback().Create().Before("gorm:create").Register("test:initial-gift-failure", func(tx *gorm.DB) {
			if _, ok := tx.Statement.Dest.(*model.MarketingLedgerEntry); ok {
				tx.AddError(failure)
			}
		}))
		t.Cleanup(func() { _ = db.Callback().Create().Remove("test:initial-gift-failure") })
		assert.False(t, postInitialGiftSetup(t, "installroot", "installer-password-123", "installer-password-123").Success)
		for _, record := range []any{&model.User{}, &model.MarketingAccount{}, &model.MarketingGift{}, &model.MarketingLedgerEntry{}, &model.Setup{}} {
			var count int64
			require.NoError(t, db.Model(record).Count(&count).Error)
			assert.Zero(t, count, "failed installation must not leave partial financial records")
		}
		assert.False(t, constant.Setup)
		require.NoError(t, db.Callback().Create().Remove("test:initial-gift-failure"))
		require.True(t, postInitialGiftSetup(t, "installroot", "installer-password-123", "installer-password-123").Success)
	})
	t.Run("existing_root_is_not_reclassified", func(t *testing.T) {
		db := setupInitialGiftFixture(t)
		root := model.User{Username: "oldroot", Role: common.RoleRootUser, Status: common.UserStatusEnabled, Quota: 123}
		require.NoError(t, db.Create(&root).Error)
		require.True(t, postInitialGiftSetup(t, "installroot", "installer-password-123", "installer-password-123").Success)
		require.NoError(t, db.First(&root, root.Id).Error)
		assert.Equal(t, 123, root.Quota)
		for _, record := range []any{&model.MarketingAccount{}, &model.MarketingGift{}} {
			var count int64
			require.NoError(t, db.Model(record).Count(&count).Error)
			assert.Zero(t, count)
		}
		ordinary := model.User{Username: "olduser", AffCode: "olduser", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 123}
		require.NoError(t, db.Create(&ordinary).Error)
		for _, legacy := range []model.User{root, ordinary} {
			token := model.Token{UserId: legacy.Id, Key: "legacy-" + legacy.Username, Status: common.TokenStatusEnabled, RemainQuota: 1000, ExpiredTime: -1}
			require.NoError(t, db.Create(&token).Error)
			err := model.WithMarketingTransaction(context.Background(), func(tx *gorm.DB) error {
				_, err := model.ReserveMarketingFunding(tx, model.MarketingReservationInput{UserID: legacy.Id, TokenID: token.Id, RequestReference: "legacy-" + legacy.Username, QualifiedAt: time.Now().Unix(), Quota: 1, PricingEvidence: "legacy origin regression"})
				return err
			})
			require.ErrorIs(t, err, model.ErrMarketingOrigin, "only trusted new initialization establishes a verified source")
		}
	})
	t.Run("competing_installers", func(t *testing.T) {
		db := setupInitialGiftFixture(t)
		other := db
		if common.MainDatabaseType() != common.DatabaseTypeSQLite {
			var err error
			other, err = gorm.Open(db.Dialector, &gorm.Config{NamingStrategy: db.NamingStrategy})
			require.NoError(t, err)
			pool, err := other.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = pool.Close() })
		}
		money := model.MarketingMoneySnapshot{Amount: "200", QuotaPerUnit: "500000", CurrencyPerUnit: "1", Currency: "CNY"}
		start := make(chan struct{})
		results := make(chan error, 2)
		var workers sync.WaitGroup
		for i, conn := range []*gorm.DB{db, other} {
			workers.Go(func() {
				<-start
				root := model.User{Username: []string{"installer-a", "installer-b"}[i], Role: common.RoleRootUser, Status: common.UserStatusEnabled, Quota: 100000000}
				results <- conn.Transaction(func(tx *gorm.DB) error {
					return model.CreateInitialRootUser(tx, &root, money, time.Now().Unix())
				})
			})
		}
		close(start)
		workers.Wait()
		close(results)
		var succeeded int
		for err := range results {
			if err == nil {
				succeeded++
			} else {
				assert.ErrorIs(t, err, model.ErrMarketingConflict)
			}
		}
		assert.Equal(t, 1, succeeded)
		for _, record := range []any{&model.User{}, &model.MarketingAccount{}, &model.MarketingGift{}, &model.MarketingLedgerEntry{}} {
			var count int64
			require.NoError(t, db.Model(record).Count(&count).Error)
			assert.EqualValues(t, 1, count)
		}
	})
}

func setupInitialGiftFixture(t *testing.T) *gorm.DB {
	t.Helper()
	models := append(marketingRegistrationFixtureModels(), &model.User{}, &model.Option{}, &model.Setup{}, &model.Token{}, &model.MarketingFunding{}, &model.MarketingAllocation{}, &model.MarketingTokenHold{}, &model.MarketingFundingOperation{}, &model.MarketingDebit{}, &model.MarketingDispatch{}, &model.MarketingUsageProjection{}, &model.MarketingRealtimeRound{}, &model.MarketingRealtimeEvent{}, &model.QuotaData{})
	db, dialect := openTaskDialectDatabase(t, models...)
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	previousSetup, previousRedis := constant.Setup, common.RedisEnabled
	previousUnits, previousRate := common.QuotaPerUnit, operation_setting.USDExchangeRate
	previousSettings := *operation_setting.GetGeneralSetting()
	previousOptions := common.OptionMap
	previousSelf, previousDemo := operation_setting.SelfUseModeEnabled, operation_setting.DemoSiteEnabled
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(dialect, dialect)
	constant.Setup, common.RedisEnabled = false, false
	common.OptionMap = map[string]string{}
	common.QuotaPerUnit, operation_setting.USDExchangeRate = 500000, 1
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeCNY
	gin.SetMode(gin.TestMode)
	require.NoError(t, i18n.Init())
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMain, previousLog)
		constant.Setup, common.RedisEnabled = previousSetup, previousRedis
		common.QuotaPerUnit, operation_setting.USDExchangeRate = previousUnits, previousRate
		*operation_setting.GetGeneralSetting() = previousSettings
		common.OptionMap = previousOptions
		operation_setting.SelfUseModeEnabled, operation_setting.DemoSiteEnabled = previousSelf, previousDemo
	})
	return db
}

func postInitialGiftSetup(t *testing.T, username, password, confirm string) struct {
	Success bool
	Message string
} {
	t.Helper()
	body, err := common.Marshal(SetupRequest{Username: username, Password: password, ConfirmPassword: confirm})
	require.NoError(t, err)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/setup", strings.NewReader(string(body)))
	c.Request.Header.Set("Content-Type", "application/json")
	PostSetup(c)
	var result struct {
		Success bool
		Message string
	}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &result))
	assert.NotContains(t, w.Body.String(), password)
	return result
}
