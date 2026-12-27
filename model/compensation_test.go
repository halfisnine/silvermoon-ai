package model

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const compensationTestNow int64 = 1798160400

type compensationFixture struct {
	db      *gorm.DB
	admin   User
	dialect string
	rule    CompensationRule
}

func newCompensationFixture(t *testing.T, dialect string) *compensationFixture {
	t.Helper()
	dsn := "local"
	if dialect != "sqlite" {
		dsn = os.Getenv("MV2_" + strings.ToUpper(dialect) + "_DSN")
		if dsn == "" {
			if os.Getenv("MV2_REQUIRE_DATABASES") == "1" {
				t.Fatal("required compensation database missing: " + dialect)
			}
			t.Skip("matrix database not configured")
		}
		require.Contains(t, dsn, "/marketing_v2_behavior_compensation_", "refuse non-compensation fixture database")
	}
	oldDB, oldType, oldPath := DB, common.MainDatabaseType(), common.SQLitePath
	common.SQLitePath = filepath.Join(t.TempDir(), "compensation.sqlite")
	t.Setenv("MV2_TEST_DSN", dsn)
	db, dbType, err := chooseDB("MV2_TEST_DSN", false)
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(4)
	db = db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})
	DB = db
	common.SetMainDatabaseType(dbType)
	initCol()
	t.Cleanup(func() {
		_ = pool.Close()
		DB = oldDB
		common.SetMainDatabaseType(oldType)
		common.SQLitePath = oldPath
		initCol()
	})
	require.NoError(t, db.AutoMigrate(&User{}, &Token{}, &QuotaData{}, &Channel{}, &Ability{}))
	require.NoError(t, migrateMarketingV2(db))
	recorder := &migrationSQLRecorder{}
	require.NoError(t, migrateMarketingV2(db.Session(&gorm.Session{Logger: recorder})))
	assert.Empty(t, recorder.schemaMutations(), "second migration must preserve the schema")
	// Existing financial model definitions are unchanged from the pre-feature
	// workspace baseline 0f8c91c744a9be1194e7899ead8ecd020e7e55f7.
	// Recreate that table boundary, seed real source/debit facts, then upgrade.
	require.NoError(t, db.Migrator().DropTable(&CompensationOperation{}, &CompensationRecord{}, &CompensationRuleChange{}, &CompensationSettings{}))
	legacyUser, legacyToken, legacyGifts := marketingFundingFixture(t, db, "comp_upgrade_"+dialect, 100, 1000, []marketingGiftFixture{{20, 200}})
	legacyFunding := reserveMarketingTest(t, db, legacyUser, legacyToken, "comp-upgrade-"+dialect, 100, 50)
	amount := int64(50)
	legacyFunding = settleMarketingTest(t, db, legacyFunding, &amount, true, "upstream_terminal")
	require.NoError(t, db.First(&legacyUser, legacyUser.Id).Error)
	require.NoError(t, db.First(&legacyToken, legacyToken.Id).Error)
	require.NoError(t, db.Where("user_id = ?", legacyUser.Id).Order("id").Find(&legacyGifts).Error)
	require.NoError(t, MigrateCompensation(db))
	upgradeRecorder := &migrationSQLRecorder{}
	require.NoError(t, MigrateCompensation(db.Session(&gorm.Session{Logger: upgradeRecorder})))
	assert.Empty(t, upgradeRecorder.schemaMutations(), "second upgrade must not mutate schema")
	var preservedUser User
	var preservedToken Token
	var preservedFunding MarketingFunding
	var preservedGifts []MarketingGift
	require.NoError(t, db.First(&preservedUser, legacyUser.Id).Error)
	require.NoError(t, db.First(&preservedToken, legacyToken.Id).Error)
	require.NoError(t, db.First(&preservedFunding, legacyFunding.ID).Error)
	require.NoError(t, db.Where("user_id = ?", legacyUser.Id).Order("id").Find(&preservedGifts).Error)
	assert.Equal(t, legacyUser, preservedUser)
	assert.Equal(t, legacyToken, preservedToken)
	assert.Equal(t, *legacyFunding, preservedFunding)
	assert.Equal(t, legacyGifts, preservedGifts)
	duplicate := *legacyFunding
	duplicate.ID = 0
	require.Error(t, db.Create(&duplicate).Error, "original request uniqueness survives upgrade")
	initialRule, err := ReadCompensationRule(db)
	require.NoError(t, err)
	assert.False(t, initialRule.Enabled, "migration cannot enable historical payouts")
	t.Log("fresh and representative pre-feature upgrade migrated twice; baseline=0f8c91c744a9be1194e7899ead8ecd020e7e55f7")
	var version string
	query := "SELECT version()"
	if dialect == "sqlite" {
		query = "SELECT sqlite_version()"
	}
	require.NoError(t, db.Raw(query).Scan(&version).Error)
	t.Logf("compensation database engine=%s version=%s", dialect, version)
	admin := User{Username: "comp_admin_" + dialect, AffCode: "comp_admin_" + dialect, Role: common.RoleRootUser, Status: common.UserStatusEnabled, Group: "default"}
	require.NoError(t, db.Create(&admin).Error)
	rule := CompensationRule{Enabled: true, StartsAt: compensationTestNow - 7*86400, RecentDays: 30, OutputTokenMax: 1, RemainingUnlimited: true, RemainingLimit: 5, GiftValidity: "restore_remaining"}
	f := &compensationFixture{db: db, admin: admin, dialect: dialect, rule: rule}
	f.setRule(t, rule)
	return f
}

func (f *compensationFixture) setRule(t *testing.T, rule CompensationRule) {
	t.Helper()
	current, err := ReadCompensationRule(f.db)
	require.NoError(t, err)
	require.NoError(t, WithMarketingTransaction(context.Background(), func(tx *gorm.DB) error {
		updated, err := SaveCompensationRule(tx, f.admin.Id, rule, current.Revision, compensationTestNow)
		if err == nil {
			f.rule = *updated
		}
		return err
	}))
}

func (f *compensationFixture) user(t *testing.T, name string, paid int64, gifts []marketingGiftFixture) (User, Token, []MarketingGift) {
	t.Helper()
	fixtureKey, err := marketingDigest(name)
	require.NoError(t, err)
	user, token, sources := marketingFundingFixture(t, f.db, "comp_"+f.dialect+"_"+fixtureKey[:10], paid, 1000000, gifts)
	require.NoError(t, f.db.Model(&User{}).Where("id = ?", user.Id).Updates(map[string]any{"status": common.UserStatusEnabled, "role": common.RoleCommonUser, "group": "default"}).Error)
	return user, token, sources
}

func (f *compensationFixture) consume(t *testing.T, user User, token Token, reference, modelName string, at, amount int64, output int, other string) *MarketingFunding {
	t.Helper()
	reference = "comp-" + f.dialect + "-" + reference
	pricing, err := common.Marshal(map[string]any{"model": modelName, "display_money": MarketingMoneySnapshot{Amount: "1", QuotaPerUnit: "1", CurrencyPerUnit: "1", Currency: "CNY"}})
	require.NoError(t, err)
	var evidence map[string]any
	require.NoError(t, common.UnmarshalJsonStr(other, &evidence))
	if _, exists := evidence["usage_confirmed"]; !exists {
		evidence["usage_confirmed"] = evidence["usage_quantity_unknown"] != true
	}
	if _, exists := evidence["compensation_output_known"]; !exists {
		evidence["compensation_output_known"] = evidence["usage_quantity_unknown"] != true
	}
	usage, err := common.Marshal(evidence)
	require.NoError(t, err)
	var funding *MarketingFunding
	require.NoError(t, WithMarketingTransaction(context.Background(), func(tx *gorm.DB) error {
		var err error
		funding, err = ReserveMarketingFunding(tx, MarketingReservationInput{UserID: user.Id, TokenID: token.Id, RequestReference: reference, QualifiedAt: at, Quota: amount, PricingEvidence: string(pricing)})
		return err
	}))
	require.NoError(t, WithMarketingTransaction(context.Background(), func(tx *gorm.DB) error {
		var err error
		funding, err = SettleMarketingConsumption(tx, MarketingSettlementInput{UserID: user.Id, FundingID: funding.ID, Version: funding.Revision + 1, ActualQuota: &amount, Final: true, EvidenceKind: "upstream_terminal", Evidence: string(usage)}, Log{UserId: user.Id, Username: user.Username, TokenId: token.Id, RequestId: reference, ModelName: modelName, PromptTokens: 10, CompletionTokens: output, Other: other})
		return err
	}))
	return funding
}

type compensationPreviewSnapshot struct {
	Fingerprint string `json:"fingerprint"`
	Items       []struct {
		FundingID int64 `json:"funding_id"`
	} `json:"items"`
}

func (f *compensationFixture) preview(t *testing.T, actor int, manual bool, ids []int64, now int64) compensationPreviewSnapshot {
	t.Helper()
	var view compensationPreviewSnapshot
	require.NoError(t, WithCompensationReadTransaction(context.Background(), func(tx *gorm.DB) error {
		if len(ids) == 0 {
			rule, err := ReadCompensationRule(tx)
			if err != nil {
				return err
			}
			list, err := ListCompensationCandidates(tx, actor, manual, *rule, CompensationFilter{}, now)
			if err != nil {
				return err
			}
			fingerprint, err := CompensationFingerprint(*rule, list.Items)
			if err != nil {
				return err
			}
			data, err := common.Marshal(map[string]any{"items": list.Items, "fingerprint": fingerprint})
			if err != nil {
				return err
			}
			return common.Unmarshal(data, &view)
		}
		preview, err := CompensationPreview(tx, actor, manual, ids, now)
		if err != nil {
			return err
		}
		data, err := common.Marshal(preview)
		if err != nil {
			return err
		}
		return common.Unmarshal(data, &view)
	}))
	return view
}

func (f *compensationFixture) claim(actor int, manual bool, input CompensationClaimInput, now int64) (*CompensationOperationResult, error) {
	var result *CompensationOperationResult
	err := WithMarketingTransaction(context.Background(), func(tx *gorm.DB) error {
		var err error
		result, err = IssueCompensation(tx, actor, manual, input, now)
		return err
	})
	return result, err
}

func TestCompensationPersistence(t *testing.T) {
	dialects := []string{"sqlite", "mysql", "postgres"}
	if selected := os.Getenv("COMPENSATION_DIALECT"); selected != "" {
		dialects = []string{selected}
	}
	for _, dialect := range dialects {
		t.Run(dialect, func(t *testing.T) {
			f := newCompensationFixture(t, dialect)
			t.Run("candidate_list_batches_source_queries", func(t *testing.T) {
				user, token, _ := f.user(t, "batch-read", 100, nil)
				for i, amount := range []int64{10, 15, 20} {
					f.consume(t, user, token, fmt.Sprintf("batch-read-%d", i), "text-model", compensationTestNow-100, amount, 0, `{"compensation_text":true}`)
				}
				recorder := &migrationSQLRecorder{}
				var result *CompensationCandidatesResult
				err := f.db.Session(&gorm.Session{Logger: recorder}).Transaction(func(tx *gorm.DB) error {
					var err error
					result, err = ListCompensationCandidates(tx, user.Id, false, f.rule, CompensationFilter{}, compensationTestNow)
					return err
				})
				require.NoError(t, err)
				require.Len(t, result.Items, 3)
				assert.EqualValues(t, 20, result.Items[0].TotalQuota)
				assert.Equal(t, "45", result.Summary[0].Money.Amount)
				assert.LessOrEqual(t, len(recorder.statements), 18, "listing three requests must batch their source reads rather than query every source separately")
			})
			t.Run("read_views_do_not_wait_for_issuance_rule_lock_or_allow_payouts", func(t *testing.T) {
				user, token, _ := f.user(t, "read-snapshot", 100, nil)
				funding := f.consume(t, user, token, "read-snapshot", "text-model", compensationTestNow-10, 15, 0, `{"compensation_text":true}`)
				preview := f.preview(t, user.Id, false, []int64{funding.ID}, compensationTestNow)
				held := f.db.Begin()
				require.NoError(t, held.Error)
				defer held.Rollback()
				_, err := ReadCompensationRule(held)
				require.NoError(t, err)
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				require.NoError(t, WithCompensationReadTransaction(ctx, func(tx *gorm.DB) error {
					rule, err := ReadCompensationRule(tx)
					if err != nil {
						return err
					}
					list, err := ListCompensationCandidates(tx, user.Id, false, *rule, CompensationFilter{}, compensationTestNow)
					if err != nil {
						return err
					}
					require.Len(t, list.Items, 1)
					assert.Equal(t, funding.ID, list.Items[0].FundingID)
					manual, err := CompensationPreview(tx, f.admin.Id, true, []int64{funding.ID}, compensationTestNow)
					if err != nil {
						return err
					}
					assert.Equal(t, "15", manual.Items[0].Money.Amount)
					trial, err := PreviewCompensationRule(tx, f.admin.Id, *rule, compensationTestNow)
					if err != nil {
						return err
					}
					assert.GreaterOrEqual(t, trial.Total, len(list.Items))
					_, err = IssueCompensation(tx, user.Id, false, CompensationClaimInput{OperationKey: "read-only-reject", FundingIDs: []int64{funding.ID}, Fingerprint: preview.Fingerprint}, compensationTestNow)
					assert.ErrorIs(t, err, ErrMarketingTransaction)
					_, err = SaveCompensationRule(tx, f.admin.Id, *rule, rule.Revision, compensationTestNow)
					assert.ErrorIs(t, err, ErrMarketingTransaction)
					return nil
				}))
				require.NoError(t, held.Rollback().Error)
				var records int64
				require.NoError(t, f.db.Model(&CompensationRecord{}).Where("funding_id = ?", funding.ID).Count(&records).Error)
				assert.Zero(t, records)
				var unchanged MarketingFunding
				require.NoError(t, f.db.First(&unchanged, funding.ID).Error)
				assert.Equal(t, *funding, unchanged)
			})
			t.Run("read_snapshots_preserve_owner_and_admin_role_boundaries", func(t *testing.T) {
				owner, token, _ := f.user(t, "read-permission-owner", 100, nil)
				manager, _, _ := f.user(t, "read-permission-manager", 100, nil)
				peer, peerToken, _ := f.user(t, "read-permission-peer", 100, nil)
				require.NoError(t, f.db.Model(&User{}).Where("id IN ?", []int{manager.Id, peer.Id}).Update("role", common.RoleAdminUser).Error)
				fund := f.consume(t, owner, token, "read-permission-owner", "text-model", compensationTestNow-10, 10, 0, `{"compensation_text":true}`)
				peerFund := f.consume(t, peer, peerToken, "read-permission-peer", "text-model", compensationTestNow-10, 10, 0, `{"compensation_text":true}`)
				require.NoError(t, WithCompensationReadTransaction(context.Background(), func(tx *gorm.DB) error {
					_, err := ListCompensationCandidates(tx, owner.Id, true, f.rule, CompensationFilter{}, compensationTestNow)
					assert.ErrorIs(t, err, ErrMarketingAccess)
					list, err := ListCompensationCandidates(tx, manager.Id, true, f.rule, CompensationFilter{}, compensationTestNow)
					if err != nil {
						return err
					}
					var ids []int64
					for _, item := range list.Items {
						ids = append(ids, item.FundingID)
					}
					assert.Contains(t, ids, fund.ID)
					assert.NotContains(t, ids, peerFund.ID)
					_, err = CompensationPreview(tx, manager.Id, true, []int64{peerFund.ID}, compensationTestNow)
					assert.ErrorIs(t, err, ErrMarketingAccess)
					preview, err := CompensationPreview(tx, f.admin.Id, true, []int64{peerFund.ID}, compensationTestNow)
					if err != nil {
						return err
					}
					assert.Equal(t, peerFund.ID, preview.Items[0].FundingID)
					_, err = CompensationPreview(tx, owner.Id, false, []int64{peerFund.ID}, compensationTestNow)
					assert.ErrorIs(t, err, ErrCompensationChanged)
					return nil
				}))
				require.NoError(t, f.db.Model(&User{}).Where("id = ?", owner.Id).Update("status", common.UserStatusDisabled).Error)
				err := WithCompensationReadTransaction(context.Background(), func(tx *gorm.DB) error {
					_, err := ListCompensationCandidates(tx, owner.Id, false, f.rule, CompensationFilter{}, compensationTestNow)
					return err
				})
				assert.ErrorIs(t, err, ErrMarketingAccess)
			})
			t.Run("mixed_sources_restore_exact_remaining_validity_and_replay", func(t *testing.T) {
				user, token, originals := f.user(t, "mixed", 1000, []marketingGiftFixture{{30, compensationTestNow + 7200}, {10, compensationTestNow + 3*86400}})
				funding := f.consume(t, user, token, "mixed", "text-model", compensationTestNow, 120, 0, `{"compensation_text":true}`)
				var originalDebits []MarketingDebit
				require.NoError(t, f.db.Where("funding_id = ?", funding.ID).Order("id").Find(&originalDebits).Error)
				var before User
				require.NoError(t, f.db.First(&before, user.Id).Error)
				paidBefore := before.Quota
				preview := f.preview(t, user.Id, false, []int64{funding.ID}, compensationTestNow+4*86400)
				require.Len(t, preview.Items, 1)
				input := CompensationClaimInput{OperationKey: "mixed-first", FundingIDs: []int64{funding.ID}, Fingerprint: preview.Fingerprint}
				result, err := f.claim(user.Id, false, input, compensationTestNow+4*86400)
				require.NoError(t, err)
				require.Len(t, result.Items, 1)
				var after User
				require.NoError(t, f.db.First(&after, user.Id).Error)
				assert.Equal(t, paidBefore+80, after.Quota)
				assert.Equal(t, before.UsedQuota, after.UsedQuota, "original gross consumption remains an original call fact")
				var replacement []MarketingGift
				require.NoError(t, f.db.Where("user_id = ? AND source_kind = ?", user.Id, "response_compensation").Order("id").Find(&replacement).Error)
				require.Len(t, replacement, 2)
				assert.EqualValues(t, 30, replacement[0].GrantedQuota)
				assert.EqualValues(t, 7200, replacement[0].ExpiresAt-replacement[0].GrantedAt)
				assert.EqualValues(t, 10, replacement[1].GrantedQuota)
				assert.EqualValues(t, 3*86400, replacement[1].ExpiresAt-replacement[1].GrantedAt)
				var remainingOriginals []MarketingGift
				require.NoError(t, f.db.Where("id IN ?", []int64{originals[0].ID, originals[1].ID}).Order("id").Find(&remainingOriginals).Error)
				for i := range originals {
					originals[i].RemainingQuota = 0
					originals[i].ConsumedQuota = originals[i].GrantedQuota
				}
				assert.Equal(t, originals, remainingOriginals, "compensation must not rewrite original gifts")
				var afterFunding MarketingFunding
				require.NoError(t, f.db.First(&afterFunding, funding.ID).Error)
				assert.Equal(t, *funding, afterFunding)
				var afterDebits []MarketingDebit
				require.NoError(t, f.db.Where("funding_id = ?", funding.ID).Order("id").Find(&afterDebits).Error)
				assert.Equal(t, originalDebits, afterDebits)
				var freshToken Token
				require.NoError(t, f.db.First(&freshToken, token.Id).Error)
				assert.Zero(t, freshToken.UsedQuota)
				assert.Equal(t, token.RemainQuota, freshToken.RemainQuota)
				var paidConsumption, paidReversal int64
				require.NoError(t, f.db.Model(&MarketingLedgerEntry{}).Where("funding_id = ? AND gift_id = 0 AND kind = ?", funding.ID, "consume").Select("COALESCE(SUM(amount_quota),0)").Scan(&paidConsumption).Error)
				require.NoError(t, f.db.Model(&MarketingLedgerEntry{}).Where("funding_id = ? AND gift_id = 0 AND kind = ?", funding.ID, "compensation_reversal").Select("COALESCE(SUM(amount_quota),0)").Scan(&paidReversal).Error)
				assert.EqualValues(t, 80, paidConsumption)
				assert.Equal(t, paidConsumption, paidReversal, "net paid consumption reverses the paid source only")
				var payments int64
				require.NoError(t, f.db.Model(&MarketingPayment{}).Where("user_id = ?", user.Id).Count(&payments).Error)
				assert.EqualValues(t, 1, payments, "compensation creates no new payment qualification")
				rule := f.rule
				rule.GiftValidity = "preserve_expiry"
				f.setRule(t, rule)
				again, err := f.claim(user.Id, false, input, compensationTestNow+6*86400)
				require.NoError(t, err)
				assert.Equal(t, result, again, "committed replay freezes original gift expiry despite later rules")
				var replayGifts []MarketingGift
				require.NoError(t, f.db.Where("user_id = ? AND source_kind = ?", user.Id, "response_compensation").Order("id").Find(&replayGifts).Error)
				assert.Equal(t, replacement, replayGifts)
				input.FundingIDs = append(input.FundingIDs, funding.ID+1)
				_, err = f.claim(user.Id, false, input, compensationTestNow+6*86400)
				require.Error(t, err, "same operation key must not change the original request set")
				rule.GiftValidity = "restore_remaining"
				f.setRule(t, rule)
			})

			t.Run("preserve_expiry_and_permanent_sources_keep_their_attributes", func(t *testing.T) {
				for _, tc := range []struct {
					name       string
					expires    int64
					claimAt    int64
					validity   string
					remaining  int64
					wantExpiry int64
				}{
					{"preserve_expired", compensationTestNow + 1, compensationTestNow + 2, CompensationPreserveExpiry, 0, compensationTestNow + 1},
					{"restore_near_expiry", compensationTestNow + 1, compensationTestNow, CompensationRestoreRemaining, 10, compensationTestNow + 1},
					{"restore_permanent", 0, compensationTestNow + 2, CompensationRestoreRemaining, 10, 0},
				} {
					t.Run(tc.name, func(t *testing.T) {
						rule := f.rule
						rule.GiftValidity = tc.validity
						f.setRule(t, rule)
						user, token, originals := f.user(t, tc.name, 100, []marketingGiftFixture{{20, tc.expires}})
						funding := f.consume(t, user, token, tc.name, "gift-model", compensationTestNow, 10, 0, `{"compensation_text":true}`)
						view := f.preview(t, user.Id, false, []int64{funding.ID}, tc.claimAt)
						result, err := f.claim(user.Id, false, CompensationClaimInput{OperationKey: tc.name, FundingIDs: []int64{funding.ID}, Fingerprint: view.Fingerprint}, tc.claimAt)
						require.NoError(t, err)
						require.Len(t, result.Items, 1)
						require.Len(t, result.Items[0].Sources, 1)
						assert.Equal(t, originals[0].ID, result.Items[0].Sources[0].OriginalGiftID)
						var replacement MarketingGift
						require.NoError(t, f.db.First(&replacement, result.Items[0].Sources[0].NewGiftID).Error)
						assert.Equal(t, tc.remaining, replacement.RemainingQuota)
						assert.Equal(t, tc.wantExpiry, replacement.ExpiresAt)
						assert.Equal(t, tc.remaining == 0, result.Items[0].Sources[0].Expired)
						var original MarketingGift
						require.NoError(t, f.db.First(&original, originals[0].ID).Error)
						assert.EqualValues(t, 10, original.RemainingQuota)
						assert.Equal(t, tc.expires, original.ExpiresAt, "unconsumed original balance keeps original deadline")
					})
				}
				rule := f.rule
				rule.GiftValidity = CompensationRestoreRemaining
				f.setRule(t, rule)
			})

			t.Run("unlimited_token_restores_used_without_creating_a_limit", func(t *testing.T) {
				user, token, _ := f.user(t, "unlimited_token", 1000, nil)
				token.UnlimitedQuota = true
				require.NoError(t, f.db.Model(&Token{}).Where("id = ?", token.Id).Update("unlimited_quota", true).Error)
				funding := f.consume(t, user, token, "unlimited-token", "text-model", compensationTestNow, 10, 0, `{"compensation_text":true}`)
				view := f.preview(t, user.Id, false, []int64{funding.ID}, compensationTestNow+1)
				_, err := f.claim(user.Id, false, CompensationClaimInput{OperationKey: "unlimited-token", FundingIDs: []int64{funding.ID}, Fingerprint: view.Fingerprint}, compensationTestNow+1)
				require.NoError(t, err)
				var after Token
				require.NoError(t, f.db.First(&after, token.Id).Error)
				assert.Zero(t, after.UsedQuota)
				assert.Equal(t, token.RemainQuota, after.RemainQuota)
				assert.True(t, after.UnlimitedQuota)
			})

			t.Run("preserved_gift_expiring_after_preview_requires_reconfirmation", func(t *testing.T) {
				originalRule := f.rule
				defer f.setRule(t, originalRule)
				rule := f.rule
				rule.GiftValidity = CompensationPreserveExpiry
				f.setRule(t, rule)
				user, token, gifts := f.user(t, "expiry_crosses_confirmation", 100, []marketingGiftFixture{{20, compensationTestNow + 2}})
				funding := f.consume(t, user, token, "expiry-crosses-confirmation", "text-model", compensationTestNow, 50, 0, `{"compensation_text":true}`)
				view := f.preview(t, user.Id, false, []int64{funding.ID}, compensationTestNow+1)
				var before User
				var beforeToken Token
				var beforeGift MarketingGift
				require.NoError(t, f.db.First(&before, user.Id).Error)
				require.NoError(t, f.db.First(&beforeToken, token.Id).Error)
				require.NoError(t, f.db.First(&beforeGift, gifts[0].ID).Error)
				input := CompensationClaimInput{OperationKey: "expiry-crosses-confirmation", FundingIDs: []int64{funding.ID}, Fingerprint: view.Fingerprint}
				_, err := f.claim(user.Id, false, input, compensationTestNow+2)
				require.ErrorIs(t, err, ErrCompensationChanged, "crossing the original expiry changes whether the displayed gift is usable")
				var unchanged User
				var unchangedToken Token
				var unchangedGift MarketingGift
				require.NoError(t, f.db.First(&unchanged, user.Id).Error)
				require.NoError(t, f.db.First(&unchangedToken, token.Id).Error)
				require.NoError(t, f.db.First(&unchangedGift, gifts[0].ID).Error)
				assert.Equal(t, before, unchanged, "paid portion cannot post before reconfirmation")
				assert.Equal(t, beforeToken, unchangedToken)
				assert.Equal(t, beforeGift, unchangedGift)
				var records, reversals, replacements int64
				require.NoError(t, f.db.Model(&CompensationRecord{}).Where("funding_id = ?", funding.ID).Count(&records).Error)
				require.NoError(t, f.db.Model(&MarketingLedgerEntry{}).Where("funding_id = ? AND kind = ?", funding.ID, "compensation_reversal").Count(&reversals).Error)
				require.NoError(t, f.db.Model(&MarketingGift{}).Where("user_id = ? AND source_kind = ?", user.Id, "response_compensation").Count(&replacements).Error)
				assert.Zero(t, records)
				assert.Zero(t, reversals)
				assert.Zero(t, replacements)
				var renewed *CompensationPreviewResult
				require.NoError(t, WithMarketingTransaction(context.Background(), func(tx *gorm.DB) error {
					var err error
					renewed, err = CompensationPreview(tx, user.Id, false, []int64{funding.ID}, compensationTestNow+2)
					return err
				}))
				assert.NotEqual(t, view.Fingerprint, renewed.Fingerprint)
				require.Len(t, renewed.Items, 1)
				assert.EqualValues(t, 30, renewed.Items[0].PaidQuota)
				assert.EqualValues(t, 20, renewed.Items[0].GiftQuota)
				for _, source := range renewed.Items[0].Sources {
					if source.OriginalGiftID != 0 {
						assert.True(t, source.Expired, "renewed confirmation must disclose unusable preserved gift")
					}
				}
				input.OperationKey, input.Fingerprint = "expiry-reconfirmed", renewed.Fingerprint
				result, err := f.claim(user.Id, false, input, compensationTestNow+2)
				require.NoError(t, err)
				require.Len(t, result.Items, 1)
				var replacement MarketingGift
				require.NoError(t, f.db.Where("user_id = ? AND source_kind = ?", user.Id, "response_compensation").First(&replacement).Error)
				assert.Zero(t, replacement.RemainingQuota)
				assert.EqualValues(t, 20, replacement.ExpiredQuota)
				assert.EqualValues(t, compensationTestNow+2, replacement.ExpiresAt)
				require.NoError(t, f.db.First(&unchanged, user.Id).Error)
				assert.Equal(t, 100, unchanged.Quota, "reconfirmed paid portion posts exactly once")
			})

			t.Run("recorded_output_threshold_and_manual_independence", func(t *testing.T) {
				user, token, _ := f.user(t, "eligibility", 1000, nil)
				eligible := f.consume(t, user, token, "known-low", "eligible-model", compensationTestNow, 10, 1, `{"compensation_text":true}`)
				unknown := f.consume(t, user, token, "unknown-zero", "unknown-model", compensationTestNow, 20, 0, `{"compensation_text":true,"usage_quantity_unknown":true}`)
				missingOutput := f.consume(t, user, token, "missing-output", "unknown-output-model", compensationTestNow, 15, 0, `{"compensation_text":true,"compensation_output_known":false}`)
				historical := f.consume(t, user, token, "historical-zero", "historical-model", compensationTestNow, 30, 0, `{}`)
				high := f.consume(t, user, token, "high-output", "high-model", compensationTestNow, 40, 2, `{"compensation_text":true}`)
				view := f.preview(t, user.Id, false, nil, compensationTestNow+1)
				require.Len(t, view.Items, 4)
				assert.ElementsMatch(t, []int64{eligible.ID, unknown.ID, missingOutput.ID, historical.ID}, []int64{view.Items[0].FundingID, view.Items[1].FundingID, view.Items[2].FundingID, view.Items[3].FundingID}, "recorded low output remains eligible without confirmation or new markers")
				for _, funding := range []*MarketingFunding{unknown, missingOutput, historical, high} {
					manual := f.preview(t, f.admin.Id, true, []int64{funding.ID}, compensationTestNow+1)
					require.Len(t, manual.Items, 1, "known settled source can be manually compensated without automatic token/protocol conditions")
					_, err := f.claim(f.admin.Id, true, CompensationClaimInput{OperationKey: "manual-" + strconv.FormatInt(funding.ID, 10), FundingIDs: []int64{funding.ID}, Fingerprint: manual.Fingerprint, Reason: "verified original request charge"}, compensationTestNow+1)
					require.NoError(t, err)
				}
			})
			t.Run("client_gone_switch_is_additional_and_rechecked_before_credit", func(t *testing.T) {
				previous := f.rule
				defer f.setRule(t, previous)
				var legacy CompensationRule
				data, err := common.Marshal(f.rule)
				require.NoError(t, err)
				var payload map[string]any
				require.NoError(t, common.Unmarshal(data, &payload))
				delete(payload, "compensate_client_gone")
				data, err = common.Marshal(payload)
				require.NoError(t, err)
				require.NoError(t, common.Unmarshal(data, &legacy))
				assert.False(t, legacy.CompensateClientGone, "old saved rules default to excluding client_gone")
				f.setRule(t, legacy)
				user, token, _ := f.user(t, "gone-switch", 1000, []marketingGiftFixture{{20, compensationTestNow + 7200}})
				normal := f.consume(t, user, token, "gone-normal", "text-model", compensationTestNow, 10, 1, `{"usage_confirmed":false,"usage_estimated":true,"usage_quantity_unknown":true}`)
				goneLog := f.consume(t, user, token, "gone-log", "text-model", compensationTestNow, 20, 0, `{"stream_status":{"end_reason":"client_gone"}}`)
				goneEvidence := f.consume(t, user, token, "gone-evidence", "text-model", compensationTestNow, 30, 1, `{"stream_outcome":{"EndReason":"client_gone"}}`)
				high := f.consume(t, user, token, "gone-high", "text-model", compensationTestNow, 40, 2, `{"stream_status":{"end_reason":"client_gone"}}`)
				view := f.preview(t, user.Id, false, nil, compensationTestNow+1)
				require.Len(t, view.Items, 1)
				assert.Equal(t, normal.ID, view.Items[0].FundingID, "non-client_gone requests still use recorded output even when estimated")
				rule := f.rule
				rule.CompensateClientGone = true
				f.setRule(t, rule)
				stored, err := ReadCompensationRule(f.db)
				require.NoError(t, err)
				assert.True(t, stored.CompensateClientGone)
				view = f.preview(t, user.Id, false, nil, compensationTestNow+1)
				require.Len(t, view.Items, 3)
				var ids []int64
				for _, item := range view.Items {
					ids = append(ids, item.FundingID)
				}
				assert.ElementsMatch(t, []int64{normal.ID, goneLog.ID, goneEvidence.ID}, ids)
				assert.NotContains(t, ids, high.ID, "enabling client_gone does not bypass the output threshold")
				preview := f.preview(t, user.Id, false, []int64{goneEvidence.ID}, compensationTestNow+1)
				rule = f.rule
				rule.CompensateClientGone = false
				f.setRule(t, rule)
				_, err = f.claim(user.Id, false, CompensationClaimInput{OperationKey: "gone-stale-rule", FundingIDs: []int64{goneEvidence.ID}, Fingerprint: preview.Fingerprint}, compensationTestNow+1)
				require.ErrorIs(t, err, ErrCompensationChanged)
				manual := f.preview(t, f.admin.Id, true, []int64{goneLog.ID}, compensationTestNow+1)
				result, err := f.claim(f.admin.Id, true, CompensationClaimInput{OperationKey: "gone-manual", FundingIDs: []int64{goneLog.ID}, Fingerprint: manual.Fingerprint, Reason: "Manual empty-response compensation"}, compensationTestNow+1)
				require.NoError(t, err)
				require.Len(t, result.Items, 1)
				assert.EqualValues(t, 20, result.Items[0].TotalQuota)
				assert.EqualValues(t, 10, result.Items[0].PaidQuota)
				assert.EqualValues(t, 10, result.Items[0].GiftQuota)
				rule = f.rule
				rule.CompensateClientGone = true
				f.setRule(t, rule)
				preview = f.preview(t, user.Id, false, []int64{goneEvidence.ID}, compensationTestNow+1)
				input := CompensationClaimInput{OperationKey: "gone-self", FundingIDs: []int64{goneEvidence.ID}, Fingerprint: preview.Fingerprint}
				first, err := f.claim(user.Id, false, input, compensationTestNow+1)
				require.NoError(t, err)
				replayed, err := f.claim(user.Id, false, input, compensationTestNow+1)
				require.NoError(t, err)
				assert.Equal(t, first, replayed)
				view = f.preview(t, user.Id, false, nil, compensationTestNow+1)
				require.Len(t, view.Items, 1)
				assert.Equal(t, normal.ID, view.Items[0].FundingID, "already compensated client_gone requests cannot be claimed again")
			})

			t.Run("previous_settlement_reversal_limits_compensation_to_net_charge", func(t *testing.T) {
				user, token, _ := f.user(t, "prior_return", 1000, nil)
				pricing, err := common.Marshal(map[string]any{"model": "text-model", "display_money": MarketingMoneySnapshot{Amount: "1", QuotaPerUnit: "1", CurrencyPerUnit: "1", Currency: "CNY"}})
				require.NoError(t, err)
				var funding *MarketingFunding
				reference := "prior-return-" + dialect
				require.NoError(t, WithMarketingTransaction(context.Background(), func(tx *gorm.DB) error {
					var err error
					funding, err = ReserveMarketingFunding(tx, MarketingReservationInput{UserID: user.Id, TokenID: token.Id, RequestReference: reference, QualifiedAt: compensationTestNow, Quota: 120, PricingEvidence: string(pricing)})
					return err
				}))
				for i, amount := range []int64{120, 90} {
					kind := "upstream_progress"
					if i == 1 {
						kind = "upstream_terminal"
					}
					require.NoError(t, WithMarketingTransaction(context.Background(), func(tx *gorm.DB) error {
						var err error
						funding, err = SettleMarketingConsumption(tx, MarketingSettlementInput{UserID: user.Id, FundingID: funding.ID, Version: funding.Revision + 1, ActualQuota: &amount, Final: i == 1, EvidenceKind: kind, Evidence: `{"compensation_text":true,"usage_confirmed":true,"compensation_output_known":true}`}, Log{UserId: user.Id, Username: user.Username, TokenId: token.Id, RequestId: reference, ModelName: "text-model", PromptTokens: 10, Other: `{"compensation_text":true}`})
						return err
					}))
				}
				view := f.preview(t, user.Id, false, []int64{funding.ID}, compensationTestNow+1)
				result, err := f.claim(user.Id, false, CompensationClaimInput{OperationKey: "prior-return", FundingIDs: []int64{funding.ID}, Fingerprint: view.Fingerprint}, compensationTestNow+1)
				require.NoError(t, err)
				require.Len(t, result.Items, 1)
				assert.EqualValues(t, 90, result.Items[0].TotalQuota, "previous 30 reversal cannot be credited twice")
				assert.EqualValues(t, 120, result.Items[0].OriginalQuota)
				assert.EqualValues(t, 30, result.Items[0].ReturnedQuota)
				var fresh User
				require.NoError(t, f.db.First(&fresh, user.Id).Error)
				assert.Equal(t, 1000, fresh.Quota)
			})

			t.Run("aggregate_day_slots_rank_amount_and_manual_does_not_consume", func(t *testing.T) {
				rule := f.rule
				rule.RemainingUnlimited, rule.RemainingLimit, rule.UnlimitedModels = false, 2, []string{"unlimited"}
				f.setRule(t, rule)
				user, token, _ := f.user(t, "slots", 1000, nil)
				low := f.consume(t, user, token, "slots-low", "limited-a", compensationTestNow, 10, 0, `{"compensation_text":true}`)
				middle := f.consume(t, user, token, "slots-middle", "limited-b", compensationTestNow, 20, 0, `{"compensation_text":true}`)
				high := f.consume(t, user, token, "slots-high", "limited-a", compensationTestNow, 30, 0, `{"compensation_text":true}`)
				free := f.consume(t, user, token, "slots-free", "unlimited", compensationTestNow, 5, 0, `{"compensation_text":true}`)
				initial := f.preview(t, user.Id, false, nil, compensationTestNow+1)
				initialIDs := []int64{}
				for _, item := range initial.Items {
					initialIDs = append(initialIDs, item.FundingID)
				}
				assert.ElementsMatch(t, []int64{middle.ID, high.ID, free.ID}, initialIDs, "highest fees across all limited models share two slots")
				manual := f.preview(t, f.admin.Id, true, []int64{low.ID}, compensationTestNow+1)
				_, err := f.claim(f.admin.Id, true, CompensationClaimInput{OperationKey: "slot-manual", FundingIDs: []int64{low.ID}, Fingerprint: manual.Fingerprint, Reason: "customer verified request"}, compensationTestNow+1)
				require.NoError(t, err)
				view := f.preview(t, user.Id, false, nil, compensationTestNow+86400)
				require.Len(t, view.Items, 3)
				ids := []int64{}
				for _, item := range view.Items {
					ids = append(ids, item.FundingID)
				}
				assert.ElementsMatch(t, []int64{middle.ID, high.ID, free.ID}, ids)
				_, err = f.claim(user.Id, false, CompensationClaimInput{OperationKey: "slot-self", FundingIDs: ids, Fingerprint: view.Fingerprint}, compensationTestNow+86400)
				require.NoError(t, err)
				f.consume(t, user, token, "slots-next-low", "limited-c", compensationTestNow, 25, 0, `{"compensation_text":true}`)
				assert.Empty(t, f.preview(t, user.Id, false, nil, compensationTestNow+2*86400).Items, "next-day claim cannot reset original occurrence-day slots")
				rule.RemainingUnlimited = true
				f.setRule(t, rule)
			})

			t.Run("stale_rule_pause_and_transaction_failure_leave_no_partial_credit", func(t *testing.T) {
				user, token, _ := f.user(t, "atomic", 1000, []marketingGiftFixture{{20, compensationTestNow + 3600}})
				funding := f.consume(t, user, token, "atomic", "text-model", compensationTestNow, 50, 0, `{"compensation_text":true}`)
				view := f.preview(t, user.Id, false, []int64{funding.ID}, compensationTestNow+1)
				input := CompensationClaimInput{OperationKey: "atomic-rollback", FundingIDs: []int64{funding.ID}, Fingerprint: view.Fingerprint}
				injected := errors.New("fixture replacement gift write failure")
				callback := "compensation_test_fail_gift"
				require.NoError(t, f.db.Callback().Create().Before("gorm:create").Register(callback, func(tx *gorm.DB) {
					if gift, ok := tx.Statement.Dest.(*MarketingGift); ok && gift.SourceKind == "response_compensation" {
						tx.AddError(injected)
					}
				}))
				var before User
				require.NoError(t, f.db.First(&before, user.Id).Error)
				_, err := f.claim(user.Id, false, input, compensationTestNow+1)
				require.Error(t, err)
				require.NoError(t, f.db.Callback().Create().Remove(callback))
				var after User
				require.NoError(t, f.db.First(&after, user.Id).Error)
				assert.Equal(t, before.Quota, after.Quota, "gift failure must roll back paid credit")
				var count int64
				require.NoError(t, f.db.Model(&MarketingGift{}).Where("user_id = ? AND source_kind = ?", user.Id, "response_compensation").Count(&count).Error)
				assert.Zero(t, count)
				rule := f.rule
				rule.Enabled, rule.PauseReason = false, "maintenance"
				f.setRule(t, rule)
				_, err = f.claim(user.Id, false, input, compensationTestNow+1)
				require.Error(t, err, "current shared pause must override earlier preview")
				manual := f.preview(t, f.admin.Id, true, []int64{funding.ID}, compensationTestNow+1)
				require.Len(t, manual.Items, 1, "pause only applies to self service")
				rule.Enabled, rule.PauseReason = true, ""
				f.setRule(t, rule)
				_, err = f.claim(user.Id, false, input, compensationTestNow+1)
				require.Error(t, err, "changed rule requires new confirmation")
			})

			t.Run("inclusive_start_and_beijing_recent_day_boundaries", func(t *testing.T) {
				original := f.rule
				defer f.setRule(t, original)
				location, err := time.LoadLocation("Asia/Shanghai")
				require.NoError(t, err)
				date := time.Unix(compensationTestNow, 0).In(location)
				midnight := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, location).Unix()
				for _, tc := range []struct {
					name                string
					startsAt, requestAt int64
					recentDays          int
					eligible            bool
				}{
					{"start_exact", midnight + 10, midnight + 10, 2, true},
					{"start_previous_second", midnight + 10, midnight + 9, 2, false},
					{"recent_one_midnight", midnight - 10*86400, midnight, 1, true},
					{"recent_one_previous_second", midnight - 10*86400, midnight - 1, 1, false},
					{"recent_two_prior_midnight", midnight - 10*86400, midnight - 86400, 2, true},
					{"recent_two_before_prior_midnight", midnight - 10*86400, midnight - 86401, 2, false},
				} {
					t.Run(tc.name, func(t *testing.T) {
						rule := f.rule
						rule.StartsAt, rule.RecentDays, rule.RemainingUnlimited = tc.startsAt, tc.recentDays, true
						f.setRule(t, rule)
						user, token, _ := f.user(t, tc.name, 100, nil)
						f.consume(t, user, token, tc.name, "text-model", tc.requestAt, 10, 0, `{"compensation_text":true}`)
						view := f.preview(t, user.Id, false, nil, midnight+3600)
						if tc.eligible {
							assert.Len(t, view.Items, 1)
						} else {
							assert.Empty(t, view.Items)
						}
					})
				}
			})

			t.Run("rule_transitions_preserve_previously_limited_day_slots", func(t *testing.T) {
				original := f.rule
				defer f.setRule(t, original)
				rule := f.rule
				rule.RemainingUnlimited, rule.RemainingLimit, rule.UnlimitedModels = false, 1, nil
				f.setRule(t, rule)
				user, token, _ := f.user(t, "rule_transition", 1000, nil)
				first := f.consume(t, user, token, "transition-first", "model-a", compensationTestNow, 30, 0, `{"compensation_text":true}`)
				second := f.consume(t, user, token, "transition-second", "model-b", compensationTestNow, 20, 0, `{"compensation_text":true}`)
				view := f.preview(t, user.Id, false, []int64{first.ID}, compensationTestNow+1)
				_, err := f.claim(user.Id, false, CompensationClaimInput{OperationKey: "transition-first", FundingIDs: []int64{first.ID}, Fingerprint: view.Fingerprint}, compensationTestNow+1)
				require.NoError(t, err)
				rule.RemainingUnlimited = true
				f.setRule(t, rule)
				view = f.preview(t, user.Id, false, []int64{second.ID}, compensationTestNow+2)
				_, err = f.claim(user.Id, false, CompensationClaimInput{OperationKey: "transition-unlimited", FundingIDs: []int64{second.ID}, Fingerprint: view.Fingerprint}, compensationTestNow+2)
				require.NoError(t, err)
				third := f.consume(t, user, token, "transition-third", "model-c", compensationTestNow, 10, 0, `{"compensation_text":true}`)
				rule.RemainingUnlimited = false
				f.setRule(t, rule)
				assert.Empty(t, f.preview(t, user.Id, false, nil, compensationTestNow+86400).Items, "a different rule revision must not erase the already used original-day slot")
				rule.RemainingLimit = 2
				f.setRule(t, rule)
				view = f.preview(t, user.Id, false, nil, compensationTestNow+86400)
				require.Len(t, view.Items, 1, "earlier unlimited claim must not consume a limited slot")
				assert.Equal(t, third.ID, view.Items[0].FundingID)
			})

			t.Run("missing_or_mismatched_original_sources_never_credit", func(t *testing.T) {
				original := f.rule
				defer f.setRule(t, original)
				rule := f.rule
				rule.GiftValidity = CompensationPreserveExpiry
				f.setRule(t, rule)
				for _, tc := range []struct {
					name   string
					mutate func(*gorm.DB, *MarketingFunding) error
				}{
					{"missing_allocation", func(db *gorm.DB, funding *MarketingFunding) error {
						return db.Where("funding_id = ?", funding.ID).Delete(&MarketingAllocation{}).Error
					}},
					{"missing_ledger", func(db *gorm.DB, funding *MarketingFunding) error {
						return db.Where("funding_id = ? AND kind = ?", funding.ID, "consume").Delete(&MarketingLedgerEntry{}).Error
					}},
					{"wrong_gift_reference", func(db *gorm.DB, funding *MarketingFunding) error {
						return db.Model(&MarketingDebit{}).Where("funding_id = ? AND gift_id > ?", funding.ID, 0).Update("gift_id", 9223372036854775806).Error
					}},
					{"invalid_expiry_preserve_mode", func(db *gorm.DB, funding *MarketingFunding) error {
						giftIDs := db.Model(&MarketingDebit{}).Select("gift_id").Where("funding_id = ? AND gift_id > ?", funding.ID, 0)
						return db.Model(&MarketingGift{}).Where("id IN (?)", giftIDs).Update("expires_at", int64(9223372036854775807)).Error
					}},
				} {
					t.Run(tc.name, func(t *testing.T) {
						user, token, _ := f.user(t, tc.name, 100, []marketingGiftFixture{{10, compensationTestNow + 3600}})
						funding := f.consume(t, user, token, tc.name, "text-model", compensationTestNow, 20, 0, `{"compensation_text":true}`)
						preview := f.preview(t, user.Id, false, []int64{funding.ID}, compensationTestNow+1)
						require.NoError(t, tc.mutate(f.db, funding))
						var before User
						require.NoError(t, f.db.First(&before, user.Id).Error)
						_, err := f.claim(user.Id, false, CompensationClaimInput{OperationKey: tc.name, FundingIDs: []int64{funding.ID}, Fingerprint: preview.Fingerprint}, compensationTestNow+1)
						require.Error(t, err)
						var after User
						require.NoError(t, f.db.First(&after, user.Id).Error)
						assert.Equal(t, before.Quota, after.Quota)
						var records int64
						require.NoError(t, f.db.Model(&CompensationRecord{}).Where("funding_id = ?", funding.ID).Count(&records).Error)
						assert.Zero(t, records)
					})
				}
			})

			t.Run("independent_process_replay_and_last_occurrence_day_slot", func(t *testing.T) {
				user, token, _ := f.user(t, "process_same", 1000, nil)
				funding := f.consume(t, user, token, "process-same", "text-model", compensationTestNow, 25, 0, `{"compensation_text":true}`)
				view := f.preview(t, user.Id, false, []int64{funding.ID}, compensationTestNow+1)
				input := CompensationClaimInput{OperationKey: "process-same", FundingIDs: []int64{funding.ID}, Fingerprint: view.Fingerprint}
				results := compensationProcesses(t, []int{user.Id, user.Id}, []CompensationClaimInput{input, input}, false, compensationTestNow+1)
				assert.Equal(t, []bool{true, true}, results, "second instance obtains the first committed operation result")
				var count int64
				require.NoError(t, f.db.Model(&CompensationRecord{}).Where("funding_id = ?", funding.ID).Count(&count).Error)
				assert.EqualValues(t, 1, count)
				var fresh User
				require.NoError(t, f.db.First(&fresh, user.Id).Error)
				assert.Equal(t, 1000, fresh.Quota, "same request credits the original charge once")
				replayed, err := f.claim(user.Id, false, input, compensationTestNow+2)
				require.NoError(t, err, "parent discards child response then queries durable committed result")
				require.Len(t, replayed.Items, 1)

				rule := f.rule
				rule.RemainingUnlimited, rule.RemainingLimit, rule.UnlimitedModels = false, 1, nil
				f.setRule(t, rule)
				limited, limitedToken, _ := f.user(t, "process_cap", 1000, nil)
				first := f.consume(t, limited, limitedToken, "process-cap-a", "model-a", compensationTestNow, 20, 0, `{"compensation_text":true}`)
				second := f.consume(t, limited, limitedToken, "process-cap-b", "model-b", compensationTestNow, 20, 0, `{"compensation_text":true}`)
				inputs := make([]CompensationClaimInput, 2)
				for i, candidate := range []*MarketingFunding{first, second} {
					// A manual preview supplies frozen original financial facts. The
					// self-service transaction must still apply its own current global
					// candidate ranking and shared day cap to both competing requests.
					preview := f.preview(t, f.admin.Id, true, []int64{candidate.ID}, compensationTestNow+1)
					inputs[i] = CompensationClaimInput{OperationKey: "process-cap-" + strconv.Itoa(i), FundingIDs: []int64{candidate.ID}, Fingerprint: preview.Fingerprint}
				}
				results = compensationProcesses(t, []int{limited.Id, limited.Id}, inputs, false, compensationTestNow+1)
				assert.NotEqual(t, results[0], results[1], "exactly one independent request may claim the initial last slot")
				require.NoError(t, f.db.Model(&CompensationRecord{}).Where("user_id = ? AND method = ?", limited.Id, "self").Count(&count).Error)
				assert.EqualValues(t, 1, count)
				rule.RemainingUnlimited = true
				f.setRule(t, rule)
			})
		})
	}
}

// The helper executes the production transaction in an independent OS process.
// Shared fixture credentials remain only in inherited process environment.
func TestCompensationProcess(t *testing.T) {
	if os.Getenv("COMPENSATION_PROCESS_HELPER") != "1" {
		return
	}
	var input struct {
		ActorID int                    `json:"actor_id"`
		Manual  bool                   `json:"manual"`
		Claim   CompensationClaimInput `json:"claim"`
		Now     int64                  `json:"now"`
	}
	require.NoError(t, common.DecodeJson(os.Stdin, &input))
	common.SQLitePath = os.Getenv("COMPENSATION_PROCESS_SQLITE")
	db, dbType, err := chooseDB("MV2_TEST_DSN", false)
	require.NoError(t, err)
	DB = db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})
	common.SetMainDatabaseType(dbType)
	initCol()
	gate := os.Getenv("COMPENSATION_PROCESS_GATE")
	require.NoError(t, os.WriteFile(gate+"."+strconv.Itoa(os.Getpid()), []byte("ready"), 0o600))
	deadline := time.Now().Add(15 * time.Second)
	for {
		if _, err := os.Stat(gate); err == nil {
			break
		}
		require.True(t, time.Now().Before(deadline), "process coordination timed out")
		time.Sleep(10 * time.Millisecond)
	}
	f := &compensationFixture{db: DB}
	result, err := f.claim(input.ActorID, input.Manual, input.Claim, input.Now)
	data, marshalErr := common.Marshal(map[string]any{"pid": os.Getpid(), "success": err == nil, "result": result})
	require.NoError(t, marshalErr)
	fmt.Println("COMPENSATION_PROCESS_RESULT " + string(data))
}

func compensationProcesses(t *testing.T, actors []int, inputs []CompensationClaimInput, manual bool, now int64) []bool {
	t.Helper()
	require.Len(t, actors, 2)
	require.Len(t, inputs, 2)
	gate := filepath.Join(t.TempDir(), "release")
	commands := make([]*exec.Cmd, 2)
	outputs := make([]bytes.Buffer, 2)
	for i := range 2 {
		data, err := common.Marshal(map[string]any{"actor_id": actors[i], "manual": manual, "claim": inputs[i], "now": now})
		require.NoError(t, err)
		command := exec.Command(os.Args[0], "-test.run=^TestCompensationProcess$", "-test.v", "-test.count=1")
		command.Env = append(os.Environ(), "COMPENSATION_PROCESS_HELPER=1", "COMPENSATION_PROCESS_GATE="+gate, "COMPENSATION_PROCESS_SQLITE="+common.SQLitePath)
		command.Stdin = bytes.NewReader(data)
		command.Stdout, command.Stderr = &outputs[i], &outputs[i]
		require.NoError(t, command.Start())
		commands[i] = command
		t.Cleanup(func() { _ = command.Process.Kill() })
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		ready, err := filepath.Glob(gate + ".*")
		require.NoError(t, err)
		if len(ready) == 2 {
			break
		}
		require.True(t, time.Now().Before(deadline), "both independent processes must be ready")
		time.Sleep(10 * time.Millisecond)
	}
	require.NoError(t, os.WriteFile(gate, []byte("release"), 0o600))
	results := make([]bool, 2)
	for i, command := range commands {
		require.NoError(t, command.Wait(), outputs[i].String())
		for line := range strings.SplitSeq(outputs[i].String(), "\n") {
			if payload, ok := strings.CutPrefix(line, "COMPENSATION_PROCESS_RESULT "); ok {
				var result struct {
					PID     int  `json:"pid"`
					Success bool `json:"success"`
				}
				require.NoError(t, common.UnmarshalJsonStr(payload, &result))
				assert.Equal(t, command.Process.Pid, result.PID)
				results[i] = result.Success
				t.Logf("independent compensation process pid=%d success=%t", result.PID, result.Success)
			}
		}
	}
	return results
}
