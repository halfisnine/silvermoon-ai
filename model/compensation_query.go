package model

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const compensationReadOnlyKey = "compensation:read-only"
const compensationFactsKey = "compensation:source-facts"
const compensationQueryBatchSize = 500

// WithCompensationReadTransaction gives each displayed result one consistent
// database snapshot. It never holds the issuance locks; claims and rule saves
// continue to use WithMarketingTransaction and revalidate every source there.
func WithCompensationReadTransaction(ctx context.Context, fn func(*gorm.DB) error) error {
	if DB == nil {
		return ErrMarketingTransaction
	}
	if ctx == nil || fn == nil {
		return ErrMarketingInput
	}
	options := &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		options.Isolation = sql.LevelDefault
	}
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(tx.Set(compensationReadOnlyKey, true).Session(&gorm.Session{}))
	}, options)
}

func compensationReadOnly(tx *gorm.DB) bool {
	value, _ := tx.Get(compensationReadOnlyKey)
	return value == true
}

func compensationQuery(tx *gorm.DB) *gorm.DB {
	if compensationReadOnly(tx) {
		return tx
	}
	return lockForUpdate(tx)
}

func authorizeCompensationActor(tx *gorm.DB, actorID int, admin bool) error {
	if !compensationReadOnly(tx) {
		return lockMarketingLotteryActor(tx, actorID, admin)
	}
	if actorID <= 0 {
		return ErrMarketingInput
	}
	var user User
	if err := tx.Select("id", "status", "role", "deleted_at").First(&user, actorID).Error; err != nil {
		return err
	}
	if user.Status != common.UserStatusEnabled || user.DeletedAt.Valid || (admin && user.Role < common.RoleAdminUser) {
		return ErrMarketingAccess
	}
	return nil
}

// AuthorizeCompensationRead checks the current actor within a read snapshot.
func AuthorizeCompensationRead(tx *gorm.DB, actorID int, admin bool) error {
	return authorizeCompensationActor(tx, actorID, admin)
}

func compensationFundingAvailable(funding MarketingFunding, now int64) bool {
	return funding.State == "settled" && funding.FinalObserved && funding.CostKnown && !funding.Realtime && funding.TokenID >= 0 && funding.SettledQuota > 0 && funding.SettledQuota <= common.MaxWalletQuota && funding.ActualQuota == funding.SettledQuota && funding.ReservedQuota == 0 && funding.QualifiedAt > 0 && funding.QualifiedAt <= now
}

// client_gone is an additional policy condition, independent of recorded output
// tokens and source accounting. Either persisted representation can mark it;
// absent historical confirmation/type markers are not eligibility conditions.
func compensationClientGone(funding MarketingFunding, log Log) bool {
	var metadata struct {
		StreamStatus struct {
			EndReason string `json:"end_reason"`
		} `json:"stream_status"`
	}
	if common.UnmarshalJsonStr(log.Other, &metadata) == nil && metadata.StreamStatus.EndReason == "client_gone" {
		return true
	}
	var evidence struct {
		StreamOutcome struct {
			EndReason      string `json:"EndReason"`
			SnakeEndReason string `json:"end_reason"`
		} `json:"stream_outcome"`
	}
	_, usage, exists := strings.Cut(funding.UsageEvidence, ":")
	return exists && common.UnmarshalJsonStr(usage, &evidence) == nil && (evidence.StreamOutcome.EndReason == "client_gone" || evidence.StreamOutcome.SnakeEndReason == "client_gone")
}

type compensationFacts struct {
	recorded    map[int64]bool
	users       map[int]User
	accounts    map[int]MarketingAccount
	projections map[int64]MarketingUsageProjection
	debits      map[int64][]MarketingDebit
	allocations map[int64][]MarketingAllocation
	ledger      map[int64][]MarketingLedgerEntry
	gifts       map[int64]MarketingGift
}

// One bounded page of source facts replaces the per-request lookup chain.
// Values stay transaction-local; nothing is cached across requests or payouts.
func loadCompensationFacts(tx *gorm.DB, funds []MarketingFunding) (*compensationFacts, error) {
	facts := &compensationFacts{
		recorded: map[int64]bool{}, users: map[int]User{}, accounts: map[int]MarketingAccount{},
		projections: map[int64]MarketingUsageProjection{}, debits: map[int64][]MarketingDebit{},
		allocations: map[int64][]MarketingAllocation{}, ledger: map[int64][]MarketingLedgerEntry{}, gifts: map[int64]MarketingGift{},
	}
	if len(funds) == 0 {
		return facts, nil
	}
	ids := make([]int64, 0, len(funds))
	owners := make([]int, 0, len(funds))
	versions := map[int64]int64{}
	for _, fund := range funds {
		ids = append(ids, fund.ID)
		owners = append(owners, fund.UserID)
		versions[fund.ID] = fund.Revision
	}
	slices.Sort(owners)
	owners = slices.Compact(owners)
	var records []CompensationRecord
	if err := compensationQuery(tx).Select("funding_id").Where("funding_id IN ?", ids).Find(&records).Error; err != nil {
		return nil, err
	}
	for _, record := range records {
		facts.recorded[record.FundingID] = true
	}
	var users []User
	if err := compensationQuery(tx).Select("id", "username", "email", "status", "role", "deleted_at").Where("id IN ?", owners).Order("id").Find(&users).Error; err != nil {
		return nil, err
	}
	for _, user := range users {
		facts.users[user.Id] = user
	}
	var accounts []MarketingAccount
	if err := compensationQuery(tx).Where("user_id IN ?", owners).Order("user_id").Find(&accounts).Error; err != nil {
		return nil, err
	}
	for _, account := range accounts {
		facts.accounts[account.UserID] = account
	}
	var projections []MarketingUsageProjection
	if err := compensationQuery(tx).Where("funding_id IN ?", ids).Order("id").Find(&projections).Error; err != nil {
		return nil, err
	}
	for _, projection := range projections {
		if projection.Version == versions[projection.FundingID] {
			facts.projections[projection.FundingID] = projection
		}
	}
	var debits []MarketingDebit
	if err := compensationQuery(tx).Where("funding_id IN ?", ids).Order("id").Find(&debits).Error; err != nil {
		return nil, err
	}
	for _, debit := range debits {
		facts.debits[debit.FundingID] = append(facts.debits[debit.FundingID], debit)
	}
	var allocations []MarketingAllocation
	if err := compensationQuery(tx).Where("funding_id IN ?", ids).Find(&allocations).Error; err != nil {
		return nil, err
	}
	for _, allocation := range allocations {
		facts.allocations[allocation.FundingID] = append(facts.allocations[allocation.FundingID], allocation)
	}
	var ledger []MarketingLedgerEntry
	if err := compensationQuery(tx).Where("funding_id IN ?", ids).Find(&ledger).Error; err != nil {
		return nil, err
	}
	for _, entry := range ledger {
		facts.ledger[entry.FundingID] = append(facts.ledger[entry.FundingID], entry)
	}
	giftIDs := []int64{}
	for _, debit := range debits {
		if debit.GiftID > 0 {
			giftIDs = append(giftIDs, debit.GiftID)
		}
	}
	if len(giftIDs) != 0 {
		slices.Sort(giftIDs)
		giftIDs = slices.Compact(giftIDs)
		for start := 0; start < len(giftIDs); start += 200 {
			var gifts []MarketingGift
			if err := compensationQuery(tx).Where("id IN ?", giftIDs[start:min(start+200, len(giftIDs))]).Order("id").Find(&gifts).Error; err != nil {
				return nil, err
			}
			for _, gift := range gifts {
				facts.gifts[gift.ID] = gift
			}
		}
	}
	return facts, nil
}
