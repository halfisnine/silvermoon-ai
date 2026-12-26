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

import {
  formatMarketingDuration,
  formatMarketingMoney,
} from '@/features/marketing-admin/format'
import { toIntlLocale } from '@/i18n/languages'

import type { Source } from './types'

export function SourceDetails(props: {
  sources: Source[]
  validity: string
  estimated?: boolean
}) {
  const { t, i18n } = useTranslation()
  return (
    <div className='space-y-2'>
      {props.sources.map((source) => (
        <div key={source.debit_id} className='rounded-md border p-3 text-sm'>
          <p>
            {source.original_gift_id
              ? t('Gift source #{{id}}', { id: source.original_gift_id })
              : t('Paid balance')}{' '}
            ·{' '}
            {formatMarketingMoney(
              source.money.amount,
              source.money.currency,
              i18n.language
            )}
          </p>
          {!!source.original_gift_id && (
            <>
              <p>
                {props.validity === 'preserve_expiry'
                  ? t('Preserve original expiry')
                  : t('Restore remaining validity at consumption')}
              </p>
              {source.original_expires_at === 0 ? (
                <p>{t('Never expires')}</p>
              ) : (
                <>
                  <p>
                    {t('Remaining validity at consumption')}:{' '}
                    {formatMarketingDuration(
                      source.remaining_seconds,
                      i18n.language
                    )}
                  </p>
                  <p>
                    {props.estimated
                      ? t('Estimated expiry')
                      : t('Actual expiry')}
                    :{' '}
                    {new Intl.DateTimeFormat(toIntlLocale(i18n.language), {
                      dateStyle: 'medium',
                      timeStyle: 'medium',
                      hour12: false,
                      timeZone: 'Asia/Shanghai',
                    }).format(new Date(source.new_expires_at * 1000))}
                  </p>
                </>
              )}
              {source.expired && (
                <p role='status' className='text-destructive'>
                  {t('This returned gift is expired and cannot be used.')}
                </p>
              )}
            </>
          )}
        </div>
      ))}
    </div>
  )
}
