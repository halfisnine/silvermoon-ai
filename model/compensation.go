package model

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const CompensationRestoreRemaining = "restore_remaining"
const CompensationPreserveExpiry = "preserve_expiry"

var ErrCompensationOperationConflict = fmt.Errorf("compensation operation has different content: %w", ErrMarketingConflict)

var ErrCompensationChanged = errors.New("compensation conditions changed; refresh and confirm again")
var ErrCompensationUnavailable = errors.New("this request is not available for compensation")
var ErrCompensationPaused = errors.New("self-service compensation is paused")

// The singleton is locked before any compensation write. It serializes rule
// transitions and payouts across processes, including the first daily slot.
// Other wallet writers retain their existing owner/account lock ordering.
type CompensationSettings struct {
	ID        int    `gorm:"primaryKey;autoIncrement:false"`
	Revision  int64  `gorm:"not null"`
	Payload   string `gorm:"type:text;not null"`
	UpdatedBy int    `gorm:"not null"`
	UpdatedAt int64  `gorm:"not null"`
}

func (CompensationSettings) TableName() string { return "compensation_settings" }

type CompensationRule struct {
	Revision             int64    `json:"revision"`
	Enabled              bool     `json:"enabled"`
	PauseReason          string   `json:"pause_reason"`
	StartsAt             int64    `json:"starts_at"`
	RecentDays           int      `json:"recent_days"`
	OutputTokenMax       int      `json:"output_token_max"`
	CompensateClientGone bool     `json:"compensate_client_gone"`
	UnlimitedModels      []string `json:"unlimited_models"`
	RemainingUnlimited   bool     `json:"remaining_unlimited"`
	RemainingLimit       int      `json:"remaining_limit"`
	GiftValidity         string   `json:"gift_validity"`
}

type CompensationRecord struct {
	ID            int64  `gorm:"primaryKey"`
	FundingID     int64  `gorm:"not null;uniqueIndex"`
	UserID        int    `gorm:"not null;index:idx_compensation_owner_day,priority:1"`
	OccurrenceDay string `gorm:"size:10;not null;index:idx_compensation_owner_day,priority:2"`
	Limited       bool   `gorm:"not null"`
	Method        string `gorm:"size:8;not null"`
	ActorID       int    `gorm:"not null"`
	Reason        string `gorm:"type:text;not null"`
	RecordedAt    int64  `gorm:"not null;index"`
	GiftValidity  string `gorm:"size:24;not null"`
	RuleSnapshot  string `gorm:"type:text;not null"`
	Snapshot      string `gorm:"type:text;not null"`
	OperationKey  string `gorm:"size:64;not null;index"`
}

func (CompensationRecord) TableName() string { return "compensation_records" }

type CompensationOperation struct {
	ID           int64  `gorm:"primaryKey"`
	OperationKey string `gorm:"size:64;not null;uniqueIndex"`
	ActorID      int    `gorm:"not null"`
	Manual       bool   `gorm:"not null"`
	PayloadHash  string `gorm:"size:64;not null"`
	Result       string `gorm:"type:text;not null"`
	RecordedAt   int64  `gorm:"not null"`
}

func (CompensationOperation) TableName() string { return "compensation_operations" }

type CompensationRuleChange struct {
	ID         int64  `gorm:"primaryKey"`
	Revision   int64  `gorm:"not null;uniqueIndex"`
	ActorID    int    `gorm:"not null"`
	RecordedAt int64  `gorm:"not null"`
	Payload    string `gorm:"type:text;not null"`
}

func (CompensationRuleChange) TableName() string { return "compensation_rule_changes" }

type CompensationMoney struct {
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
}
type CompensationSource struct {
	DebitID           int64             `json:"debit_id"`
	OriginalGiftID    int64             `json:"original_gift_id"`
	NewGiftID         int64             `json:"new_gift_id"`
	Quota             int64             `json:"quota"`
	Money             CompensationMoney `json:"money"`
	OriginalExpiresAt int64             `json:"original_expires_at"`
	QualifiedAt       int64             `json:"qualified_at"`
	RemainingSeconds  int64             `json:"remaining_seconds"`
	NewExpiresAt      int64             `json:"new_expires_at"`
	Expired           bool              `json:"expired"`
}
type CompensationCandidate struct {
	FundingID     int64                `json:"funding_id"`
	RequestID     string               `json:"request_id"`
	UserID        int                  `json:"user_id"`
	Username      string               `json:"username"`
	Email         string               `json:"email"`
	Model         string               `json:"model"`
	StartedAt     int64                `json:"started_at"`
	InputTokens   int                  `json:"input_tokens"`
	OutputTokens  int                  `json:"output_tokens"`
	OriginalQuota int64                `json:"original_quota"`
	ReturnedQuota int64                `json:"returned_quota"`
	TotalQuota    int64                `json:"total_quota"`
	PaidQuota     int64                `json:"paid_quota"`
	GiftQuota     int64                `json:"gift_quota"`
	Category      string               `json:"category"`
	Money         CompensationMoney    `json:"money"`
	OriginalMoney CompensationMoney    `json:"original_money"`
	ReturnedMoney CompensationMoney    `json:"returned_money"`
	PaidMoney     CompensationMoney    `json:"paid_money"`
	GiftMoney     CompensationMoney    `json:"gift_money"`
	Sources       []CompensationSource `json:"sources"`
}
type CompensationRecordView struct {
	CompensationCandidate
	ID            int64  `json:"id"`
	Method        string `json:"method"`
	ActorID       int    `json:"actor_id"`
	Reason        string `json:"reason"`
	RecordedAt    int64  `json:"recorded_at"`
	OccurrenceDay string `json:"occurrence_day"`
	GiftValidity  string `json:"gift_validity"`
}
type CompensationPreviewResult struct {
	Items       []CompensationCandidate `json:"items"`
	Fingerprint string                  `json:"fingerprint"`
	Rule        CompensationRule        `json:"rule"`
	PreviewedAt int64                   `json:"previewed_at"`
}
type CompensationClaimInput struct {
	OperationKey string  `json:"operation_key"`
	FundingIDs   []int64 `json:"funding_ids"`
	Fingerprint  string  `json:"fingerprint"`
	Reason       string  `json:"reason"`
}
type CompensationOperationResult struct {
	Items        []CompensationRecordView `json:"items"`
	OperationKey string                   `json:"operation_key"`
}

func MigrateCompensation(db *gorm.DB) error {
	if err := db.AutoMigrate(&CompensationSettings{}, &CompensationRecord{}, &CompensationOperation{}, &CompensationRuleChange{}); err != nil {
		return err
	}
	// These are editable draft values, never an enabled historical payout policy.
	rule := CompensationRule{Revision: 1, StartsAt: common.GetTimestamp(), RecentDays: 7, OutputTokenMax: 0, UnlimitedModels: []string{}, RemainingUnlimited: true, RemainingLimit: 5, GiftValidity: CompensationRestoreRemaining}
	data, err := common.Marshal(rule)
	if err != nil {
		return err
	}
	return db.Clauses(clause.OnConflict{DoNothing: true}).Create(&CompensationSettings{ID: 1, Revision: 1, Payload: string(data)}).Error
}

func ReadCompensationRule(tx *gorm.DB) (*CompensationRule, error) {
	var row CompensationSettings
	if err := compensationQuery(tx).First(&row, 1).Error; err != nil {
		return nil, err
	}
	var rule CompensationRule
	if err := common.UnmarshalJsonStr(row.Payload, &rule); err != nil {
		return nil, err
	}
	rule.Revision = row.Revision
	return &rule, nil
}
func (rule *CompensationRule) Validate() error {
	if rule.StartsAt <= 0 || rule.StartsAt > 253402271999 || rule.RecentDays < 1 || rule.RecentDays > 366 || rule.OutputTokenMax < 0 || rule.OutputTokenMax > 1000000 || rule.RemainingLimit < 1 || rule.RemainingLimit > 1000000 || len(rule.PauseReason) > 1000 || len(rule.UnlimitedModels) > 10000 || (rule.GiftValidity != CompensationRestoreRemaining && rule.GiftValidity != CompensationPreserveExpiry) {
		return ErrMarketingInput
	}
	for _, name := range rule.UnlimitedModels {
		if strings.TrimSpace(name) == "" || len(name) > 512 {
			return ErrMarketingInput
		}
	}
	rule.UnlimitedModels = slices.Clone(rule.UnlimitedModels)
	slices.Sort(rule.UnlimitedModels)
	rule.UnlimitedModels = slices.Compact(rule.UnlimitedModels)
	return nil
}
func SaveCompensationRule(tx *gorm.DB, actorID int, rule CompensationRule, expectedRevision, now int64) (*CompensationRule, error) {
	if compensationReadOnly(tx) {
		return nil, ErrMarketingTransaction
	}
	current, err := ReadCompensationRule(tx)
	if err != nil {
		return nil, err
	}
	if err = authorizeCompensationActor(tx, actorID, true); err != nil {
		return nil, err
	}
	if err = rule.Validate(); err != nil {
		return nil, err
	}
	if current.Enabled && !rule.Enabled && strings.TrimSpace(rule.PauseReason) == "" {
		return nil, ErrMarketingInput
	}
	if now <= 0 || current.Revision != expectedRevision || current.Revision == math.MaxInt64 {
		return nil, ErrCompensationChanged
	}
	rule.Revision = current.Revision + 1
	data, err := common.Marshal(rule)
	if err != nil {
		return nil, err
	}
	changed := tx.Model(&CompensationSettings{}).Where("id = ? AND revision = ?", 1, current.Revision).Updates(map[string]any{"revision": rule.Revision, "payload": string(data), "updated_by": actorID, "updated_at": now})
	if changed.Error != nil {
		return nil, changed.Error
	}
	if changed.RowsAffected != 1 {
		return nil, ErrCompensationChanged
	}
	if err = tx.Create(&CompensationRuleChange{Revision: rule.Revision, ActorID: actorID, RecordedAt: now, Payload: string(data)}).Error; err != nil {
		return nil, err
	}
	return &rule, nil
}

// CompensationFingerprint excludes projected arrival timestamps: only a first
// successful transaction chooses those. All source facts and rules are bound.
func CompensationFingerprint(rule CompensationRule, items []CompensationCandidate) (string, error) {
	copyItems := slices.Clone(items)
	slices.SortFunc(copyItems, func(a, b CompensationCandidate) int {
		if a.FundingID < b.FundingID {
			return -1
		}
		if a.FundingID > b.FundingID {
			return 1
		}
		return 0
	})
	for i := range copyItems {
		copyItems[i].Sources = slices.Clone(copyItems[i].Sources)
		for j := range copyItems[i].Sources {
			copyItems[i].Sources[j].NewExpiresAt = 0
		}
	}
	return marketingDigest(struct {
		Rule  CompensationRule
		Items []CompensationCandidate
	}{rule, copyItems})
}

func compensationCandidate(tx *gorm.DB, funding MarketingFunding, rule CompensationRule, now int64, automatic bool) (*CompensationCandidate, error) {
	if !compensationFundingAvailable(funding, now) {
		return nil, ErrCompensationUnavailable
	}
	var facts *compensationFacts
	if value, ok := tx.Get(compensationFactsKey); ok {
		facts, _ = value.(*compensationFacts)
	}
	var err error
	if facts != nil {
		if facts.recorded[funding.ID] {
			return nil, ErrCompensationUnavailable
		}
	} else {
		var existing CompensationRecord
		err = compensationQuery(tx).Where("funding_id = ?", funding.ID).First(&existing).Error
		if err == nil {
			return nil, ErrCompensationUnavailable
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	}
	var user User
	if facts != nil {
		var exists bool
		user, exists = facts.users[funding.UserID]
		if !exists {
			return nil, gorm.ErrRecordNotFound
		}
	} else if err = compensationQuery(tx).First(&user, funding.UserID).Error; err != nil {
		return nil, err
	}
	if user.Status != common.UserStatusEnabled {
		return nil, ErrCompensationUnavailable
	}
	var account MarketingAccount
	if facts != nil {
		var exists bool
		account, exists = facts.accounts[funding.UserID]
		if !exists {
			return nil, gorm.ErrRecordNotFound
		}
	} else if err = compensationQuery(tx).First(&account, "user_id = ?", funding.UserID).Error; err != nil {
		return nil, err
	}
	if account.OriginState != "verified" || account.ClearFactSequence != 0 {
		return nil, ErrCompensationUnavailable
	}
	var projection MarketingUsageProjection
	if facts != nil {
		var exists bool
		projection, exists = facts.projections[funding.ID]
		if !exists {
			return nil, ErrCompensationUnavailable
		}
	} else if err = compensationQuery(tx).Where("funding_id = ? AND version = ?", funding.ID, funding.Revision).First(&projection).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCompensationUnavailable
		}
		return nil, err
	}
	var log Log
	if err = common.UnmarshalJsonStr(projection.Payload, &log); err != nil {
		return nil, ErrMarketingReview
	}
	key, err := MarketingRequestKey(log.RequestId)
	if err != nil || key != funding.RequestKey || log.UserId != funding.UserID || log.ModelName == "" || log.Quota != int(funding.SettledQuota) {
		return nil, ErrMarketingReview
	}
	if automatic && (log.CompletionTokens < 0 || log.CompletionTokens > rule.OutputTokenMax || (!rule.CompensateClientGone && compensationClientGone(funding, log))) {
		return nil, ErrCompensationUnavailable
	}

	var pricing struct {
		Money MarketingMoneySnapshot `json:"display_money"`
		Model string                 `json:"model"`
	}
	if common.UnmarshalJsonStr(funding.PricingEvidence, &pricing) != nil || pricing.Model == "" {
		return nil, ErrCompensationUnavailable
	}
	if _, err = pricing.Money.Quota(); err != nil {
		return nil, ErrCompensationUnavailable
	}
	units, _ := decimal.NewFromString(pricing.Money.QuotaPerUnit)
	rate, _ := decimal.NewFromString(pricing.Money.CurrencyPerUnit)
	money := func(quota int64) CompensationMoney {
		return CompensationMoney{Amount: decimal.NewFromInt(quota).Mul(rate).DivRound(units, 32).String(), Currency: pricing.Money.Currency}
	}
	candidate := CompensationCandidate{FundingID: funding.ID, RequestID: log.RequestId, UserID: user.Id, Username: user.Username, Email: user.Email, Model: pricing.Model, StartedAt: funding.QualifiedAt, InputTokens: log.PromptTokens, OutputTokens: log.CompletionTokens, OriginalQuota: funding.ActualQuota, Category: "unlimited", Sources: []CompensationSource{}}
	if !rule.RemainingUnlimited && !slices.Contains(rule.UnlimitedModels, candidate.Model) {
		candidate.Category = "limited"
	}
	var debits []MarketingDebit
	if facts != nil {
		debits = facts.debits[funding.ID]
	} else if err = compensationQuery(tx).Where("funding_id = ?", funding.ID).Order("id").Find(&debits).Error; err != nil {
		return nil, err
	}
	var allocations []MarketingAllocation
	if facts != nil {
		allocations = facts.allocations[funding.ID]
	} else if err = compensationQuery(tx).Where("funding_id = ?", funding.ID).Find(&allocations).Error; err != nil {
		return nil, err
	}
	allocated := map[int64]int64{}
	for _, allocation := range allocations {
		if allocation.ReservedQuota != 0 || allocation.ConsumedQuota < 0 || allocation.ConsumedQuota > common.MaxWalletQuota-allocated[allocation.GiftID] {
			return nil, ErrMarketingReview
		}
		allocated[allocation.GiftID] += allocation.ConsumedQuota
	}
	var ledger []MarketingLedgerEntry
	if facts != nil {
		ledger = facts.ledger[funding.ID]
	} else if err = compensationQuery(tx).Where("funding_id = ?", funding.ID).Find(&ledger).Error; err != nil {
		return nil, err
	}
	charged, reversed := map[int64]int64{}, map[int64]int64{}
	debitSources := map[int64]int64{}
	for _, debit := range debits {
		debitSources[debit.ID] = debit.GiftID
	}
	for _, entry := range ledger {
		source, exists := debitSources[entry.DebitID]
		if !exists || source != entry.GiftID || entry.UserID != funding.UserID || entry.AmountQuota < 0 || entry.AmountQuota > common.MaxWalletQuota {
			return nil, ErrMarketingReview
		}
		switch entry.Kind {
		case "consume":
			if entry.AmountQuota > common.MaxWalletQuota-charged[entry.DebitID] {
				return nil, ErrMarketingReview
			}
			charged[entry.DebitID] += entry.AmountQuota
		case "consume_reversal":
			if entry.AmountQuota > common.MaxWalletQuota-reversed[entry.DebitID] {
				return nil, ErrMarketingReview
			}
			reversed[entry.DebitID] += entry.AmountQuota
		default:
			return nil, ErrMarketingReview
		}
	}
	var total, originalCharges int64
	for _, debit := range debits {
		if debit.Quota < 0 || debit.Quota > common.MaxWalletQuota || debit.ReversedQuota < 0 || debit.ReversedQuota > debit.Quota || charged[debit.ID] != debit.Quota || reversed[debit.ID] != debit.ReversedQuota || (funding.TokenID == 0 && debit.TokenQuotaCharged) {
			return nil, ErrMarketingReview
		}
		if debit.Quota > common.MaxWalletQuota-originalCharges {
			return nil, ErrMarketingReview
		}
		originalCharges += debit.Quota
		quota := debit.Quota - debit.ReversedQuota
		if quota > allocated[debit.GiftID] {
			return nil, ErrMarketingReview
		}
		allocated[debit.GiftID] -= quota
		if quota == 0 {
			continue
		}
		if quota > common.MaxWalletQuota-total {
			return nil, ErrMarketingReview
		}
		total += quota
		source := CompensationSource{DebitID: debit.ID, OriginalGiftID: debit.GiftID, Quota: quota, Money: money(quota), QualifiedAt: funding.QualifiedAt}
		if debit.GiftID == 0 {
			candidate.PaidQuota += quota
		} else {
			var gift MarketingGift
			if facts != nil {
				var exists bool
				gift, exists = facts.gifts[debit.GiftID]
				if !exists {
					return nil, ErrCompensationUnavailable
				}
			} else if err = compensationQuery(tx).First(&gift, debit.GiftID).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return nil, ErrCompensationUnavailable
				}
				return nil, err
			}
			if gift.UserID != funding.UserID || gift.GrantedAt <= 0 || gift.GrantedAt > funding.QualifiedAt || gift.ExpiresAt < 0 || gift.ExpiresAt > 253402271999 || gift.ClearedQuota != 0 || gift.ConsumedQuota < quota {
				return nil, ErrCompensationUnavailable
			}
			source.OriginalExpiresAt = gift.ExpiresAt
			if gift.ExpiresAt != 0 {
				if gift.ExpiresAt <= funding.QualifiedAt {
					return nil, ErrCompensationUnavailable
				}
				source.RemainingSeconds = gift.ExpiresAt - funding.QualifiedAt
				source.NewExpiresAt = gift.ExpiresAt
				if rule.GiftValidity == CompensationRestoreRemaining {
					if source.RemainingSeconds > 253402271999-now {
						return nil, ErrCompensationUnavailable
					}
					source.NewExpiresAt = now + source.RemainingSeconds
				}
				source.Expired = source.NewExpiresAt <= now
			}
			candidate.GiftQuota += quota
		}
		candidate.Sources = append(candidate.Sources, source)
	}
	if total <= 0 || total != funding.SettledQuota {
		return nil, ErrMarketingReview
	}
	for _, remaining := range allocated {
		if remaining != 0 {
			return nil, ErrMarketingReview
		}
	}
	candidate.TotalQuota = total
	candidate.OriginalQuota = originalCharges
	candidate.ReturnedQuota = candidate.OriginalQuota - total
	candidate.Money = money(total)
	candidate.OriginalMoney = money(candidate.OriginalQuota)
	candidate.ReturnedMoney = money(candidate.ReturnedQuota)
	candidate.PaidMoney = money(candidate.PaidQuota)
	candidate.GiftMoney = money(candidate.GiftQuota)
	return &candidate, nil
}

// Main-store projections are scanned in bounded pages, without a total scan
// limit. No delayed log database or DB-specific JSON operator decides money.
// An index can be added later without changing the financial authority.
type CompensationFilter struct {
	Keyword  string
	Model    string
	StartsAt int64
	EndsAt   int64
	Page     int
	PageSize int
	Method   string
}
type CompensationCandidatesResult struct {
	Summary  []CompensationSummary   `json:"summary"`
	Items    []CompensationCandidate `json:"items"`
	Omitted  int                     `json:"omitted"`
	Rule     CompensationRule        `json:"rule"`
	Models   []string                `json:"models"`
	Total    int                     `json:"total"`
	Page     int                     `json:"page"`
	PageSize int                     `json:"page_size"`
}

func ListCompensationCandidates(tx *gorm.DB, actorID int, admin bool, rule CompensationRule, filter CompensationFilter, now int64) (*CompensationCandidatesResult, error) {
	return listCompensationCandidates(tx, actorID, admin, !admin, rule, filter, now)
}

func listCompensationCandidates(tx *gorm.DB, actorID int, allOwners, automatic bool, rule CompensationRule, filter CompensationFilter, now int64) (*CompensationCandidatesResult, error) {
	if rule.Validate() != nil || now <= 0 || filter.StartsAt < 0 || filter.EndsAt < 0 || (filter.StartsAt > 0 && filter.EndsAt > 0 && filter.StartsAt > filter.EndsAt) || len(filter.Keyword) > 512 {
		return nil, ErrMarketingInput
	}
	if !automatic && filter.PageSize > 0 && (filter.Page < 1 || filter.PageSize > 200) {
		return nil, ErrMarketingInput
	}
	if err := authorizeCompensationActor(tx, actorID, allOwners); err != nil {
		return nil, err
	}
	result := &CompensationCandidatesResult{Items: []CompensationCandidate{}, Summary: []CompensationSummary{}, Rule: rule, Models: []string{}, Page: filter.Page, PageSize: filter.PageSize}
	if err := tx.Model(&Ability{}).Where("enabled = ?", true).Distinct("model").Order("model").Pluck("model", &result.Models).Error; err != nil {
		return nil, err
	}
	if automatic && !rule.Enabled {
		return result, nil
	}
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return nil, err
	}
	lower := filter.StartsAt
	if automatic {
		today := time.Unix(now, 0).In(location)
		midnight := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, location)
		lower = max(rule.StartsAt, midnight.AddDate(0, 0, 1-rule.RecentDays).Unix())
	}
	var actor User
	if allOwners {
		if err = tx.Select("id", "role").First(&actor, actorID).Error; err != nil {
			return nil, err
		}
	}
	keyword := strings.ToLower(strings.TrimSpace(filter.Keyword))
	var after int64
	for {
		var funds []MarketingFunding
		query := tx.Where("id > ? AND state = ? AND settled_quota > ? AND settled_quota <= ? AND qualified_at >= ? AND qualified_at <= ? AND final_observed = ? AND cost_known = ? AND realtime = ? AND reserved_quota = ? AND actual_quota = settled_quota AND token_id >= ?", after, "settled", 0, common.MaxWalletQuota, lower, now, true, true, false, 0, 0)
		if !allOwners {
			query = query.Where("user_id = ?", actorID)
		} else {
			owners := tx.Session(&gorm.Session{NewDB: true}).Model(&User{}).Select("id").Where("status = ?", common.UserStatusEnabled)
			if actor.Role != common.RoleRootUser {
				owners = owners.Where("role < ?", actor.Role)
			}
			query = query.Where("user_id IN (?)", owners)
		}
		existing := tx.Session(&gorm.Session{NewDB: true}).Model(&CompensationRecord{}).Select("1").Where("compensation_records.funding_id = marketing_v2_funding.id")
		query = query.Where("NOT EXISTS (?)", existing)
		if filter.EndsAt > 0 {
			query = query.Where("qualified_at <= ?", filter.EndsAt)
		}
		if err = query.Order("id").Limit(compensationQueryBatchSize).Find(&funds).Error; err != nil {
			return nil, err
		}
		if len(funds) == 0 {
			break
		}
		after = funds[len(funds)-1].ID
		selected := funds
		if len(selected) > 0 {
			facts, err := loadCompensationFacts(tx, selected)
			if err != nil {
				return nil, err
			}
			pageTx := tx.Session(&gorm.Session{}).Set(compensationFactsKey, facts).Session(&gorm.Session{})
			for _, fund := range selected {
				candidate, candidateErr := compensationCandidate(pageTx, fund, rule, now, automatic)
				if errors.Is(candidateErr, ErrCompensationUnavailable) || errors.Is(candidateErr, gorm.ErrRecordNotFound) {
					continue
				}
				if candidateErr != nil {
					return nil, candidateErr
				}
				if filter.Model != "" && candidate.Model != filter.Model {
					continue
				}
				if keyword != "" && !strings.Contains(strings.ToLower(candidate.RequestID), keyword) && !strings.Contains(strings.ToLower(candidate.Username), keyword) && !strings.Contains(strings.ToLower(candidate.Email), keyword) && !strings.Contains(strconv.Itoa(candidate.UserID), keyword) {
					continue
				}
				result.Items = append(result.Items, *candidate)
			}
		}
		if len(funds) < compensationQueryBatchSize {
			break
		}
	}
	if automatic {
		slices.SortFunc(result.Items, func(a, b CompensationCandidate) int {
			if a.UserID < b.UserID {
				return -1
			}
			if a.UserID > b.UserID {
				return 1
			}
			if a.TotalQuota > b.TotalQuota {
				return -1
			}
			if a.TotalQuota < b.TotalQuota {
				return 1
			}
			if a.FundingID < b.FundingID {
				return -1
			}
			if a.FundingID > b.FundingID {
				return 1
			}
			return 0
		})
		type allowanceDay struct {
			owner int
			day   string
		}
		used := map[allowanceDay]int{}
		owners := []int{}
		for _, item := range result.Items {
			owners = append(owners, item.UserID)
		}
		slices.Sort(owners)
		owners = slices.Compact(owners)
		for start := 0; start < len(owners); start += 200 {
			var records []CompensationRecord
			if err = compensationQuery(tx).Select("user_id", "occurrence_day").Where("user_id IN ? AND limited = ?", owners[start:min(start+200, len(owners))], true).Find(&records).Error; err != nil {
				return nil, err
			}
			for _, record := range records {
				used[allowanceDay{record.UserID, record.OccurrenceDay}]++
			}
		}
		accepted := []CompensationCandidate{}
		for _, item := range result.Items {
			key := allowanceDay{item.UserID, time.Unix(item.StartedAt, 0).In(location).Format("2006-01-02")}
			if item.Category == "limited" {
				if used[key] >= rule.RemainingLimit {
					result.Omitted++
					continue
				}
				used[key]++
			}
			accepted = append(accepted, item)
		}
		result.Items = accepted
	} else {
		slices.SortFunc(result.Items, func(a, b CompensationCandidate) int {
			if a.StartedAt > b.StartedAt {
				return -1
			}
			if a.StartedAt < b.StartedAt {
				return 1
			}
			if a.FundingID > b.FundingID {
				return -1
			}
			if a.FundingID < b.FundingID {
				return 1
			}
			return 0
		})
	}
	result.Total = len(result.Items)
	result.Summary = CompensationSummaries(result.Items)
	if !automatic && filter.PageSize > 0 {
		if filter.Page < 1 || filter.PageSize > 200 {
			return nil, ErrMarketingInput
		}
		start := min((filter.Page-1)*filter.PageSize, len(result.Items))
		end := min(start+filter.PageSize, len(result.Items))
		result.Items = result.Items[start:end]
	}
	return result, nil
}

func CompensationPreview(tx *gorm.DB, actorID int, manual bool, ids []int64, now int64) (*CompensationPreviewResult, error) {
	rule, err := ReadCompensationRule(tx)
	if err != nil {
		return nil, err
	}
	if !manual && !rule.Enabled {
		return nil, ErrCompensationPaused
	}
	if len(ids) == 0 || len(ids) > 200 {
		return nil, ErrMarketingInput
	}
	selected := slices.Clone(ids)
	slices.Sort(selected)
	selected = slices.Compact(selected)
	if len(selected) != len(ids) || selected[0] <= 0 {
		return nil, ErrMarketingInput
	}
	if manual {
		if err = authorizeCompensationActor(tx, actorID, true); err != nil {
			return nil, err
		}
	} else {
		if err = authorizeCompensationActor(tx, actorID, false); err != nil {
			return nil, err
		}
	}
	result := &CompensationPreviewResult{Rule: *rule, Items: []CompensationCandidate{}, PreviewedAt: now}
	if !manual {
		list, err := ListCompensationCandidates(tx, actorID, false, *rule, CompensationFilter{}, now)
		if err != nil {
			return nil, err
		}
		for _, candidate := range list.Items {
			if slices.Contains(selected, candidate.FundingID) {
				result.Items = append(result.Items, candidate)
			}
		}
	} else {
		// Lock all owners in deterministic order before checking their funding.
		var funds []MarketingFunding
		if err = tx.Where("id IN ?", selected).Order("id").Find(&funds).Error; err != nil {
			return nil, err
		}
		owners := []int{actorID}
		for _, fund := range funds {
			owners = append(owners, fund.UserID)
		}
		candidateTx := tx
		var readFacts *compensationFacts
		var readActor User
		if compensationReadOnly(tx) {
			facts, loadErr := loadCompensationFacts(tx, funds)
			if loadErr != nil {
				return nil, loadErr
			}
			readFacts = facts
			if err = tx.Select("id", "role").First(&readActor, actorID).Error; err != nil {
				return nil, err
			}
			candidateTx = tx.Session(&gorm.Session{}).Set(compensationFactsKey, facts).Session(&gorm.Session{})
		} else if err = LockMarketingAccountingUsers(tx, owners); err != nil {
			return nil, err
		}
		for _, fund := range funds {
			if compensationReadOnly(tx) {
				target, exists := readFacts.users[fund.UserID]
				if !exists {
					return nil, gorm.ErrRecordNotFound
				}
				if readActor.Role != common.RoleRootUser && readActor.Role <= target.Role {
					return nil, ErrMarketingAccess
				}
			} else if _, err = lockMarketingMaintenanceUsers(tx, actorID, fund.UserID); err != nil {
				return nil, err
			}
			item, err := compensationCandidate(candidateTx, fund, *rule, now, false)
			if err != nil {
				return nil, err
			}
			result.Items = append(result.Items, *item)
		}
	}
	if len(result.Items) != len(selected) {
		return nil, ErrCompensationChanged
	}
	result.Fingerprint, err = CompensationFingerprint(*rule, result.Items)
	return result, err
}

func ReadCompensationOperation(tx *gorm.DB, actorID int, manual bool, key string) (*CompensationOperationResult, error) {
	if !marketingAdminOperationKey.MatchString(key) {
		return nil, ErrMarketingInput
	}
	if manual {
		if err := authorizeCompensationActor(tx, actorID, true); err != nil {
			return nil, err
		}
	} else {
		if err := authorizeCompensationActor(tx, actorID, false); err != nil {
			return nil, err
		}
	}
	var op CompensationOperation
	if err := compensationQuery(tx).Where("operation_key = ? AND actor_id = ? AND manual = ?", key, actorID, manual).First(&op).Error; err != nil {
		return nil, err
	}
	var result CompensationOperationResult
	if err := common.UnmarshalJsonStr(op.Result, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func IssueCompensation(tx *gorm.DB, actorID int, manual bool, input CompensationClaimInput, now int64) (*CompensationOperationResult, error) {
	if tx == nil || tx.Statement == nil {
		return nil, ErrMarketingTransaction
	}
	if compensationReadOnly(tx) {
		return nil, ErrMarketingTransaction
	}
	if _, ok := tx.Statement.ConnPool.(gorm.TxCommitter); !ok {
		return nil, ErrMarketingTransaction
	}
	if !marketingAdminOperationKey.MatchString(input.OperationKey) || now <= 0 || len(input.FundingIDs) == 0 || len(input.FundingIDs) > 200 || len(input.Fingerprint) != 64 || len(input.Reason) > 2000 || (manual && strings.TrimSpace(input.Reason) == "") || (!manual && input.Reason != "") {
		return nil, ErrMarketingInput
	}
	// Always acquire the shared rule before owner locks, including idempotent replay.
	if _, err := ReadCompensationRule(tx); err != nil {
		return nil, err
	}
	if manual {
		if err := authorizeCompensationActor(tx, actorID, true); err != nil {
			return nil, err
		}
	} else {
		if err := authorizeCompensationActor(tx, actorID, false); err != nil {
			return nil, err
		}
	}
	ids := slices.Clone(input.FundingIDs)
	slices.Sort(ids)
	payloadHash, err := marketingDigest(struct {
		Actor               int
		Manual              bool
		IDs                 []int64
		Fingerprint, Reason string
	}{actorID, manual, ids, input.Fingerprint, input.Reason})
	if err != nil {
		return nil, err
	}
	var prior CompensationOperation
	err = compensationQuery(tx).Where("operation_key = ?", input.OperationKey).First(&prior).Error
	if err == nil {
		if prior.ActorID != actorID || prior.Manual != manual || prior.PayloadHash != payloadHash {
			return nil, ErrCompensationOperationConflict
		}
		var result CompensationOperationResult
		err = common.UnmarshalJsonStr(prior.Result, &result)
		return &result, err
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	preview, err := CompensationPreview(tx, actorID, manual, ids, now)
	if err != nil {
		return nil, err
	}
	if preview.Fingerprint != input.Fingerprint {
		return nil, ErrCompensationChanged
	}
	result := &CompensationOperationResult{Items: []CompensationRecordView{}, OperationKey: input.OperationKey}
	ruleData, err := common.Marshal(preview.Rule)
	if err != nil {
		return nil, err
	}
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return nil, err
	}
	for _, candidate := range preview.Items {
		user, account, err := lockMarketingAccount(tx, candidate.UserID)
		if err != nil {
			return nil, err
		}
		if account.Revision == math.MaxInt64 || int64(user.Quota) < -common.MaxWalletQuota || int64(user.Quota) > common.MaxWalletQuota-candidate.PaidQuota {
			return nil, ErrMarketingReview
		}
		var funding MarketingFunding
		if err = compensationQuery(tx).First(&funding, candidate.FundingID).Error; err != nil {
			return nil, err
		}
		var gifts []MarketingGift
		if err = compensationQuery(tx).Where("user_id = ?", candidate.UserID).Find(&gifts).Error; err != nil {
			return nil, err
		}
		var remaining int64
		for _, gift := range gifts {
			if gift.RemainingQuota < 0 || gift.RemainingQuota > common.MaxWalletQuota-remaining {
				return nil, ErrMarketingReview
			}
			remaining += gift.RemainingQuota
		}
		if candidate.GiftQuota > common.MaxWalletQuota-remaining {
			return nil, ErrMarketingReview
		}
		var tokenCredit int64
		for i := range candidate.Sources {
			source := &candidate.Sources[i]
			var debit MarketingDebit
			if err = compensationQuery(tx).First(&debit, source.DebitID).Error; err != nil {
				return nil, err
			}
			if debit.FundingID != candidate.FundingID || debit.Quota-debit.ReversedQuota != source.Quota {
				return nil, ErrCompensationChanged
			}
			if debit.TokenQuotaCharged {
				tokenCredit += source.Quota
			}
			reference := fmt.Sprintf("compensation:%d:%d", candidate.FundingID, source.DebitID)
			key, err := marketingSourceKey("response_compensation", reference)
			if err != nil {
				return nil, err
			}
			if source.OriginalGiftID != 0 {
				var original MarketingGift
				if err = compensationQuery(tx).First(&original, source.OriginalGiftID).Error; err != nil {
					return nil, err
				}
				originalMoney, err := MarketingGiftConversion(original)
				if err != nil {
					return nil, err
				}
				conversion, err := common.Marshal(CompensationGiftEvidence{Kind: "response_compensation", OriginalGiftID: original.ID, DebitID: source.DebitID, Quota: source.Quota, Money: originalMoney})
				if err != nil {
					return nil, err
				}
				gift := MarketingGift{AwardKey: key, UserID: candidate.UserID, SourceKind: "response_compensation", SourceReference: reference, GrantedQuota: source.Quota, RemainingQuota: source.Quota, GrantedAt: now, ExpiresAt: source.NewExpiresAt, PayloadHash: input.Fingerprint, Conversion: string(conversion)}
				if source.Expired {
					gift.RemainingQuota = 0
					gift.ExpiredQuota = source.Quota
				}
				if err = tx.Create(&gift).Error; err != nil {
					return nil, err
				}
				source.NewGiftID = gift.ID
			}
			if err = tx.Create(&MarketingLedgerEntry{OperationKey: key, UserID: candidate.UserID, Kind: "compensation_reversal", GiftID: source.OriginalGiftID, FundingID: candidate.FundingID, DebitID: source.DebitID, AmountQuota: source.Quota, RecordedAt: now}).Error; err != nil {
				return nil, err
			}
		}
		if funding.TokenID > 0 {
			var token Token
			if err = lockForUpdate(tx.Unscoped()).First(&token, funding.TokenID).Error; err != nil {
				return nil, err
			}
			if token.UserId != candidate.UserID || int64(token.UsedQuota) < candidate.TotalQuota || int64(token.RemainQuota) < -common.MaxWalletQuota || int64(token.RemainQuota) > common.MaxWalletQuota-tokenCredit {
				return nil, ErrMarketingReview
			}
			updates := map[string]any{"used_quota": gorm.Expr("used_quota - ?", candidate.TotalQuota)}
			if tokenCredit > 0 {
				updates["remain_quota"] = gorm.Expr("remain_quota + ?", tokenCredit)
			}
			if err = tx.Unscoped().Model(&Token{}).Where("id = ?", token.Id).Updates(updates).Error; err != nil {
				return nil, err
			}
		}
		if err = tx.Model(&User{}).Where("id = ?", candidate.UserID).Update("quota", gorm.Expr("quota + ?", candidate.PaidQuota)).Error; err != nil {
			return nil, err
		}
		changed := tx.Model(&MarketingAccount{}).Where("user_id = ? AND revision = ?", candidate.UserID, account.Revision).Update("revision", account.Revision+1)
		if changed.Error != nil {
			return nil, changed.Error
		}
		if changed.RowsAffected != 1 {
			return nil, ErrMarketingConflict
		}
		snapshot, err := common.Marshal(candidate)
		if err != nil {
			return nil, err
		}
		method := "self"
		if manual {
			method = "manual"
		}
		record := CompensationRecord{FundingID: candidate.FundingID, UserID: candidate.UserID, OccurrenceDay: time.Unix(candidate.StartedAt, 0).In(location).Format("2006-01-02"), Limited: !manual && candidate.Category == "limited", Method: method, ActorID: actorID, Reason: input.Reason, RecordedAt: now, GiftValidity: preview.Rule.GiftValidity, RuleSnapshot: string(ruleData), Snapshot: string(snapshot), OperationKey: input.OperationKey}
		if err = tx.Create(&record).Error; err != nil {
			return nil, err
		}
		result.Items = append(result.Items, CompensationRecordView{CompensationCandidate: candidate, ID: record.ID, Method: method, ActorID: actorID, Reason: input.Reason, RecordedAt: now, OccurrenceDay: record.OccurrenceDay, GiftValidity: record.GiftValidity})
	}
	data, err := common.Marshal(result)
	if err != nil {
		return nil, err
	}
	if err = tx.Create(&CompensationOperation{OperationKey: input.OperationKey, ActorID: actorID, Manual: manual, PayloadHash: payloadHash, Result: string(data), RecordedAt: now}).Error; err != nil {
		return nil, err
	}
	return result, nil
}

func ListCompensationRecords(tx *gorm.DB, actorID int, admin bool, filter CompensationFilter) (any, error) {
	if filter.Page < 1 || filter.PageSize < 1 || filter.PageSize > 200 || len(filter.Keyword) > 512 || (filter.Method != "" && filter.Method != "self" && filter.Method != "manual") {
		return nil, ErrMarketingInput
	}
	if admin {
		if err := authorizeCompensationActor(tx, actorID, true); err != nil {
			return nil, err
		}
	} else {
		if err := authorizeCompensationActor(tx, actorID, false); err != nil {
			return nil, err
		}
	}
	query := tx.Model(&CompensationRecord{})
	if !admin {
		query = query.Where("user_id = ?", actorID)
	}
	if filter.Method != "" {
		query = query.Where("method = ?", filter.Method)
	}
	// Decode immutable snapshots for portable substring search; no SQL JSON dialect.
	var records []CompensationRecord
	if err := query.Order("id DESC").Find(&records).Error; err != nil {
		return nil, err
	}
	var err error
	items := []CompensationRecordView{}
	total := 0
	keyword := strings.ToLower(strings.TrimSpace(filter.Keyword))
	for _, record := range records {
		var candidate CompensationCandidate
		if err = common.UnmarshalJsonStr(record.Snapshot, &candidate); err != nil {
			return nil, err
		}
		if admin {
			var actor User
			var user User
			if err = tx.First(&actor, actorID).Error; err != nil {
				return nil, err
			}
			if err = tx.Unscoped().First(&user, candidate.UserID).Error; err != nil {
				return nil, err
			}
			if actor.Role != common.RoleRootUser && actor.Role <= user.Role {
				continue
			}
		}
		if keyword != "" && !strings.Contains(strings.ToLower(candidate.RequestID), keyword) && !strings.Contains(strings.ToLower(candidate.Username), keyword) && !strings.Contains(strings.ToLower(candidate.Email), keyword) && !strings.Contains(strconv.Itoa(candidate.UserID), keyword) {
			continue
		}
		total++
		if total > (filter.Page-1)*filter.PageSize && len(items) < filter.PageSize {
			items = append(items, CompensationRecordView{CompensationCandidate: candidate, ID: record.ID, Method: record.Method, ActorID: record.ActorID, Reason: record.Reason, RecordedAt: record.RecordedAt, OccurrenceDay: record.OccurrenceDay, GiftValidity: record.GiftValidity})
		}
	}
	return map[string]any{"items": items, "total": total, "page": filter.Page, "page_size": filter.PageSize}, nil
}

// Rule previews apply the exact user/day selection without issuing money.
func PreviewCompensationRule(tx *gorm.DB, actorID int, rule CompensationRule, now int64) (*CompensationCandidatesResult, error) {
	if _, err := ReadCompensationRule(tx); err != nil {
		return nil, err
	}
	return listCompensationCandidates(tx, actorID, true, true, rule, CompensationFilter{}, now)
}

// CompensationSummary never adds amounts across currencies. Exact decimals are
// derived from historical conversion evidence before formatting in the browser.
type CompensationSummary struct {
	Category  string            `json:"category"`
	Count     int               `json:"count"`
	Users     int               `json:"users"`
	Money     CompensationMoney `json:"money"`
	PaidMoney CompensationMoney `json:"paid_money"`
	GiftMoney CompensationMoney `json:"gift_money"`
}

func CompensationSummaries(items []CompensationCandidate) []CompensationSummary {
	type bucket struct {
		category, currency string
		count              int
		users              map[int]bool
		total, paid, gift  decimal.Decimal
	}
	groups := map[string]*bucket{}
	for _, item := range items {
		key := item.Category + "\x00" + item.Money.Currency
		group := groups[key]
		if group == nil {
			group = &bucket{category: item.Category, currency: item.Money.Currency, users: map[int]bool{}}
			groups[key] = group
		}
		total, _ := decimal.NewFromString(item.Money.Amount)
		paid, _ := decimal.NewFromString(item.PaidMoney.Amount)
		gift, _ := decimal.NewFromString(item.GiftMoney.Amount)
		group.count++
		group.users[item.UserID] = true
		group.total = group.total.Add(total)
		group.paid = group.paid.Add(paid)
		group.gift = group.gift.Add(gift)
	}
	keys := []string{}
	for key := range groups {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	summaries := []CompensationSummary{}
	for _, key := range keys {
		group := groups[key]
		summaries = append(summaries, CompensationSummary{Category: group.category, Count: group.count, Users: len(group.users), Money: CompensationMoney{group.total.String(), group.currency}, PaidMoney: CompensationMoney{group.paid.String(), group.currency}, GiftMoney: CompensationMoney{group.gift.String(), group.currency}})
	}
	return summaries
}
