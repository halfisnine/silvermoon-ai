package model

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

var (
	ErrAdminBalanceChanged           = common.NewMessage("The balance has changed. Refresh and confirm again.")
	ErrAdminBalanceOperationConflict = common.NewMessage("This adjustment ID was already used with different details.")
	ErrAdminBalanceCurrencyChanged   = common.NewMessage("Wallet currency settings have changed. Refresh and confirm again.")
)

// This request is stored separately from its trusted conversion. A retry is
// matched against the original request before consulting current site settings.
type AdminBalanceAdjustmentInput struct {
	ActorID          int
	UserID           int
	OperationID      string `json:"operation_id"`
	Mode             string `json:"mode"`
	Amount           string `json:"amount"`
	Currency         string `json:"currency"`
	ConversionKey    string `json:"conversion_key"`
	Reason           string `json:"reason"`
	ExpectedSnapshot string `json:"expected_snapshot"`
}

type AdminBalanceAdjustment struct {
	OperationID string
	UserID      int
	Username    string
	Mode        string
	Reason      string
	Before      int64
	After       int64
	Delta       int64
	Money       MarketingMoneySnapshot
	RecordedAt  int64
	Replayed    bool `json:"-"`
}

// AdjustmentQuota permits signed balances and explicit zero. Payment and gift
// credits continue using Quota(), which accepts positive amounts only.
func (m MarketingMoneySnapshot) AdjustmentQuota() (int64, error) {
	unsigned := strings.TrimPrefix(m.Amount, "-")
	if !marketingDecimal.MatchString(unsigned) {
		return 0, ErrInvalidUserQuotaAdjustment
	}
	amount, err := decimal.NewFromString(unsigned)
	if err != nil {
		return 0, ErrInvalidUserQuotaAdjustment
	}
	basis := m
	if amount.IsZero() {
		basis.Amount = "1"
		_, err := basis.Quota()
		return 0, err
	}
	basis.Amount = unsigned
	quota, err := basis.Quota()
	if err != nil {
		return 0, err
	}
	if strings.HasPrefix(m.Amount, "-") {
		quota = -quota
	}
	return quota, nil
}

func (m MarketingMoneySnapshot) ConversionKey() (string, error) {
	return marketingDigest([]string{m.Currency, m.QuotaPerUnit, m.CurrencyPerUnit})
}

// DisplayAmount uses the historical conversion, also for a delta larger than
// either individual wallet endpoint. It never reinterprets a saved adjustment.
func (m MarketingMoneySnapshot) DisplayAmount(quota int64) (string, error) {
	units, err := decimal.NewFromString(m.QuotaPerUnit)
	if err != nil || !units.IsPositive() {
		return "", ErrMarketingInput
	}
	rate, err := decimal.NewFromString(m.CurrencyPerUnit)
	if err != nil || !rate.IsPositive() {
		return "", ErrMarketingInput
	}
	return decimal.NewFromInt(quota).Mul(rate).DivRound(units, 12).String(), nil
}

func CalculateAdminBalanceAdjustment(before int64, mode string, money MarketingMoneySnapshot) (*AdminBalanceAdjustment, error) {
	value, err := money.AdjustmentQuota()
	if err != nil {
		return nil, ErrInvalidUserQuotaAdjustment
	}
	if before < -common.MaxWalletQuota || before > common.MaxWalletQuota {
		return nil, ErrWalletQuotaLimitExceeded
	}
	var after int64
	switch mode {
	case "add", "subtract":
		if value <= 0 {
			return nil, ErrInvalidUserQuotaAdjustment
		}
		if mode == "subtract" {
			value = -value
		}
		after = before + value // Both operands are bounded by MaxWalletQuota.
	case "override":
		after = value
	default:
		return nil, ErrInvalidUserQuotaAdjustment
	}
	if after < -common.MaxWalletQuota || after > common.MaxWalletQuota {
		return nil, ErrWalletQuotaLimitExceeded
	}
	return &AdminBalanceAdjustment{Before: before, After: after, Delta: after - before, Money: money, Mode: mode}, nil
}

// ReadAdminBalanceSnapshot uses the same account locks as financial writes but
// does not create an account, change origin classification or touch reservations.
func ReadAdminBalanceSnapshot(actorID, userID int) (*User, int64, error) {
	var user *User
	var revision int64
	err := DB.Transaction(func(tx *gorm.DB) error {
		var err error
		user, err = lockMarketingMaintenanceUsers(tx, actorID, userID)
		if err != nil {
			return err
		}
		var account MarketingAccount
		err = lockForUpdate(tx).First(&account, "user_id = ?", userID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		revision = account.Revision
		return nil
	})
	return user, revision, err
}

// RecordAdminBalanceAdjustment is a web administrator operation, never a fake
// CLI maintenance authorization or payment. It reuses durable operation/ledger
// storage with a separate namespace and kind; no historical source is rewritten.
func RecordAdminBalanceAdjustment(tx *gorm.DB, input AdminBalanceAdjustmentInput, money *MarketingMoneySnapshot, now int64) (*AdminBalanceAdjustment, error) {
	if input.OperationID == "" || len(input.OperationID) > 128 || input.Amount == "" || len(input.Amount) > 30 || input.Currency == "" || len(input.Currency) > 16 || input.Reason == "" || strings.TrimSpace(input.Reason) != input.Reason || len(input.Reason) > 4000 || utf8.RuneCountInString(input.Reason) > 1000 || now <= 0 {
		return nil, ErrInvalidUserQuotaAdjustment
	}
	key, err := marketingSourceKey("admin_balance_adjustment", input.OperationID)
	if err != nil {
		return nil, ErrInvalidUserQuotaAdjustment
	}
	user, err := lockMarketingMaintenanceUsers(tx, input.ActorID, input.UserID)
	if err != nil {
		return nil, err
	}
	hash, err := marketingDigest(input)
	if err != nil {
		return nil, err
	}
	var prior MarketingMaintenanceOperation
	err = lockForUpdate(tx).Where("operation_key = ?", key).First(&prior).Error
	if err == nil {
		if prior.Kind != "admin_balance_adjustment" || prior.ActorID != input.ActorID || prior.UserID != input.UserID || prior.PayloadHash != hash {
			return nil, ErrAdminBalanceOperationConflict
		}
		var result AdminBalanceAdjustment
		if err := common.UnmarshalJsonStr(prior.Result, &result); err != nil {
			return nil, err
		}
		result.Replayed = true
		return &result, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if money == nil || money.Amount != input.Amount {
		return nil, ErrInvalidUserQuotaAdjustment
	}
	conversionKey, err := money.ConversionKey()
	if err != nil {
		return nil, err
	}
	if money.Currency != input.Currency || input.ConversionKey != conversionKey {
		return nil, ErrAdminBalanceCurrencyChanged
	}
	user, account, err := lockMarketingAccount(tx, input.UserID)
	if err != nil {
		return nil, err
	}
	if input.Mode == "override" && input.ExpectedSnapshot != fmt.Sprintf("%d:%d", user.Quota, account.Revision) {
		return nil, ErrAdminBalanceChanged
	}
	result, err := CalculateAdminBalanceAdjustment(int64(user.Quota), input.Mode, *money)
	if err != nil {
		return nil, err
	}
	result.OperationID, result.UserID, result.Username, result.Reason, result.RecordedAt = input.OperationID, user.Id, user.Username, input.Reason, now
	details, err := common.Marshal(struct {
		Input AdminBalanceAdjustmentInput
		Money MarketingMoneySnapshot
	}{input, *money})
	if err != nil {
		return nil, err
	}
	encoded, err := common.Marshal(result)
	if err != nil {
		return nil, err
	}
	if err := tx.Create(&MarketingMaintenanceOperation{OperationKey: key, ActorID: input.ActorID, UserID: input.UserID, Kind: "admin_balance_adjustment", PayloadHash: hash, Details: string(details), Result: string(encoded), RecordedAt: now}).Error; err != nil {
		return nil, err
	}
	if result.Delta == 0 {
		return result, nil
	}
	if account.Revision == math.MaxInt64 {
		return nil, ErrMarketingInput
	}
	after, err := common.WalletQuotaFromDecimalStrict(decimal.NewFromInt(result.After))
	if err != nil {
		return nil, ErrWalletQuotaLimitExceeded
	}
	update := tx.Model(&User{}).Where("id = ? AND quota = ?", user.Id, user.Quota).Update("quota", after)
	if update.Error != nil {
		return nil, update.Error
	}
	if update.RowsAffected != 1 {
		return nil, ErrAdminBalanceChanged
	}
	update = tx.Model(&MarketingAccount{}).Where("user_id = ? AND revision = ?", user.Id, account.Revision).Update("revision", account.Revision+1)
	if update.Error != nil {
		return nil, update.Error
	}
	if update.RowsAffected != 1 {
		return nil, ErrAdminBalanceChanged
	}
	if err := tx.Create(&MarketingLedgerEntry{OperationKey: key, UserID: user.Id, Kind: "admin_balance_adjustment", AmountQuota: result.Delta, RecordedAt: now}).Error; err != nil {
		return nil, err
	}
	return result, nil
}
