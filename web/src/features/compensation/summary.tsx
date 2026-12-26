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

import { formatMarketingMoney } from '@/features/marketing-admin/format'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import {
  compensationBalanceGroups,
  type CompensationAmountsItem,
} from './amounts'
import type { CompensationSummary } from './types'

export function CompensationTotals(props: { groups: CompensationSummary[] }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.language)
  return (
    <div className='grid gap-3 sm:grid-cols-2'>
      {props.groups.map((group) => (
        <section
          key={`${group.category}:${group.money.currency}`}
          className='space-y-1 rounded-lg border p-4'
        >
          <h3 className='font-medium'>
            {group.category === 'unlimited'
              ? t('Unlimited models')
              : t('Other models')}{' '}
          </h3>
          <p>
            {t('Claimable requests')}: {formatNumber(group.count, locale)}
          </p>
          <p className='text-lg font-semibold'>
            {formatMarketingMoney(
              group.money.amount,
              group.money.currency,
              i18n.language
            )}
          </p>
          <p className='text-muted-foreground text-sm'>
            {t('Paid')}:{' '}
            {formatMarketingMoney(
              group.paid_money.amount,
              group.paid_money.currency,
              i18n.language
            )}
          </p>
          <p className='text-muted-foreground text-sm'>
            {t('Gift credits')}:{' '}
            {formatMarketingMoney(
              group.gift_money.amount,
              group.gift_money.currency,
              i18n.language
            )}
          </p>
        </section>
      ))}
    </div>
  )
}

// The administrator retains its category totals. Customers get a single
// currency summary across every currently claimable category.
export function CompensationBalance(props: {
  items: readonly CompensationAmountsItem[]
}) {
  const { t, i18n } = useTranslation()
  return (
    <div className='grid gap-4 sm:grid-cols-2'>
      {compensationBalanceGroups(props.items).map((group) => (
        <section key={group.currency} className='space-y-2'>
          <p className='text-muted-foreground text-sm'>
            {t('Usable compensation')}
          </p>
          <p className='text-3xl font-semibold tracking-tight break-all tabular-nums'>
            {formatMarketingMoney(
              group.available,
              group.currency,
              i18n.language
            )}
          </p>
          <dl className='space-y-1 text-sm'>
            <div className='flex flex-wrap justify-between gap-x-5'>
              <dt>{t('Paid balance')}</dt>
              <dd className='tabular-nums'>
                {formatMarketingMoney(
                  group.paid,
                  group.currency,
                  i18n.language
                )}
              </dd>
            </div>
            <div className='flex flex-wrap justify-between gap-x-5'>
              <dt>{t('Usable gift credits')}</dt>
              <dd className='tabular-nums'>
                {formatMarketingMoney(
                  group.gift,
                  group.currency,
                  i18n.language
                )}
              </dd>
            </div>
          </dl>
          {group.expired !== '0' && (
            <p role='status' className='text-destructive text-sm'>
              {t(
                'Expired gift credits: {{amount}}. This portion remains expired and cannot be used.',
                {
                  amount: formatMarketingMoney(
                    group.expired,
                    group.currency,
                    i18n.language
                  ),
                }
              )}
            </p>
          )}
        </section>
      ))}
    </div>
  )
}
