/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { useTranslation } from 'react-i18next'

import { QuotaDetailsPopover } from '@/components/quota-details-popover'
import { StatusBadge } from '@/components/status-badge'
import { formatQuotaWithCurrency, getCurrencyDisplay } from '@/lib/currency'
import { cn } from '@/lib/utils'
import { useSystemConfigStore } from '@/stores/system-config-store'

type UserQuotaCellProps = {
  remaining: number
  used: number
  balance?: { gift_quota: number; origin_verified: boolean }
}

export function UserQuotaCell(props: UserQuotaCellProps) {
  const { t } = useTranslation()
  useSystemConfigStore((state) => state.config.currency)

  const { meta: currency } = getCurrencyDisplay()
  const quotaUnit = currency.kind === 'tokens' ? t('Tokens') : currency.symbol
  const hasQuota =
    props.remaining !== 0 ||
    props.used !== 0 ||
    (props.balance?.gift_quota ?? 0) !== 0
  const formattedRemaining = formatQuotaWithCurrency(props.remaining, {
    showSymbol: false,
  })
  const formattedUsed = formatQuotaWithCurrency(props.used, {
    showSymbol: false,
  })
  const formattedGift = props.balance
    ? formatQuotaWithCurrency(props.balance.gift_quota, { showSymbol: false })
    : null
  let balanceLabel = t('Available Balance')
  if (props.balance) {
    balanceLabel = props.balance.origin_verified
      ? t('Paid')
      : t('Unverified balance')
  }
  const details = [
    {
      label: props.balance?.origin_verified
        ? t('Remaining paid amount')
        : balanceLabel,
      value: formattedRemaining,
    },
    ...(formattedGift === null
      ? []
      : [{ label: t('Remaining gift amount'), value: formattedGift }]),
    { label: t('Total Used'), value: formattedUsed },
  ]
  let triggerLabel = t('No Quota')
  if (hasQuota) {
    const giftPart =
      formattedGift === null ? '' : `${t('Gift credit')} ${formattedGift}; `
    triggerLabel = `${balanceLabel} ${formattedRemaining}; ${giftPart}${t('Used amount')} ${formattedUsed}`
  }

  return (
    <QuotaDetailsPopover
      title={`${t('Quota')} (${quotaUnit})`}
      triggerLabel={triggerLabel}
      details={details}
    >
      {hasQuota ? (
        <span className='grid min-w-0 grid-cols-1 gap-y-1 text-sm tabular-nums'>
          <span
            className={cn(
              props.remaining < 0 && 'text-destructive',
              props.remaining === 0 && 'text-muted-foreground'
            )}
          >
            {props.balance && (
              <span className='text-muted-foreground mr-1 text-xs font-normal'>
                {balanceLabel}
              </span>
            )}
            {formattedRemaining}
          </span>
          {formattedGift !== null && (
            <span
              data-table-text='secondary'
              className='text-muted-foreground flex items-baseline gap-1 text-xs font-normal'
            >
              <span>{t('Gift credit')}</span>
              <span>{formattedGift}</span>
            </span>
          )}
          <span
            data-table-text='secondary'
            className='text-muted-foreground flex items-baseline gap-1 text-xs font-normal'
          >
            <span>{t('Used amount')}</span>
            <span>{formattedUsed}</span>
          </span>
        </span>
      ) : (
        <StatusBadge
          label={t('No Quota')}
          variant='neutral'
          copyable={false}
          className='-ml-1.5 font-normal'
        />
      )}
    </QuotaDetailsPopover>
  )
}
