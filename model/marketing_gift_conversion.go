package model

import "github.com/QuantumNous/new-api/common"

// Compensation gifts retain the original source conversion basis and the exact
// internal refunded quota; converting a tiny portion through rounded face money
// must never manufacture or lose quota.
type CompensationGiftEvidence struct {
	Kind           string
	OriginalGiftID int64
	DebitID        int64
	Quota          int64
	Money          MarketingMoneySnapshot
}

func MarketingGiftConversion(gift MarketingGift) (MarketingMoneySnapshot, error) {
	if gift.SourceKind == "response_compensation" {
		var evidence CompensationGiftEvidence
		if common.UnmarshalJsonStr(gift.Conversion, &evidence) != nil || evidence.Kind != "response_compensation" || evidence.OriginalGiftID <= 0 || evidence.DebitID <= 0 || evidence.Quota <= 0 || evidence.Quota != gift.GrantedQuota {
			return MarketingMoneySnapshot{}, ErrMarketingInput
		}
		if _, err := evidence.Money.Quota(); err != nil {
			return MarketingMoneySnapshot{}, err
		}
		return evidence.Money, nil
	}
	var amount MarketingRewardAmount
	if err := common.UnmarshalJsonStr(gift.Conversion, &amount); err != nil {
		return MarketingMoneySnapshot{}, err
	}
	if amount.Calculation != "" {
		conversion, err := common.Marshal(amount.Money)
		if err != nil {
			return MarketingMoneySnapshot{}, err
		}
		payment := &MarketingPayment{ID: amount.PaymentID, PaidCents: amount.PaidCents, CreditedQuota: amount.CreditedQuota, Conversion: string(conversion)}
		verified, err := CalculateMarketingRewardAmount(amount.Calculation, amount.Ratio, amount.Money, payment)
		if err != nil || verified != amount || amount.Quota != gift.GrantedQuota {
			return MarketingMoneySnapshot{}, ErrMarketingInput
		}
		return amount.Money, nil
	}
	var snapshot MarketingMoneySnapshot
	if err := common.UnmarshalJsonStr(gift.Conversion, &snapshot); err != nil {
		return snapshot, err
	}
	quota, err := snapshot.Quota()
	if err != nil || quota != gift.GrantedQuota {
		return snapshot, ErrMarketingInput
	}
	return snapshot, nil
}
