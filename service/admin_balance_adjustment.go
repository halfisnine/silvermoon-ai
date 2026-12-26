package service

import "github.com/QuantumNous/new-api/model"

// The only caller-supplied part of this snapshot is the decimal amount. Rates
// and currency always come from the same site configuration as wallet display.
func AdminBalanceMoney(amount string) (*model.MarketingMoneySnapshot, error) {
	money, err := MarketingDisplayMoney("1")
	if err != nil {
		return nil, err
	}
	money.Amount = amount
	if _, err := money.AdjustmentQuota(); err != nil {
		return nil, err
	}
	return &money, nil
}
