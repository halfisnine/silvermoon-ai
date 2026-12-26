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

import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { ScrollArea } from '@/components/ui/scroll-area'
import {
  formatMarketingDuration,
  formatMarketingMoney,
} from '@/features/marketing-admin/format'
import { toIntlLocale } from '@/i18n/languages'

import { sumCompensationAmounts, type CompensationAmountsItem } from './amounts'
import { CompensationBalance } from './summary'
import type { Source } from './types'

type ReceiptItem = CompensationAmountsItem & { request_id: string }

export function CompensationReceipt(props: {
  items: readonly ReceiptItem[]
  validity: string
  estimated?: boolean
}) {
  const { t, i18n } = useTranslation()
  const gifts = new Map<string, Source[]>()
  for (const item of props.items) {
    for (const source of item.sources) {
      if (!source.original_gift_id) continue
      const expiry =
        props.estimated && props.validity === 'restore_remaining'
          ? source.remaining_seconds
          : source.new_expires_at
      const key = `${source.money.currency}:${source.original_expires_at === 0}:${expiry}:${source.expired}`
      const group = gifts.get(key) ?? []
      group.push(source)
      gifts.set(key, group)
    }
  }
  return (
    <div className='space-y-5'>
      <CompensationBalance items={props.items} />
      {gifts.size > 0 && (
        <Collapsible className='bg-muted/60 rounded-lg p-3'>
          <CollapsibleTrigger
            render={
              <Button
                variant='ghost'
                size='sm'
                className='max-w-full whitespace-normal'
              />
            }
          >
            {t('Returned gift validity ({{count}})', {
              count: gifts.size,
            })}
          </CollapsibleTrigger>
          <CollapsibleContent>
            <ScrollArea
              role='region'
              aria-label={t('Returned gift validity')}
              className='mt-3 [&>[data-slot=scroll-area-viewport]]:max-h-40'
            >
              <ul className='space-y-2 pr-3 text-sm'>
                {[...gifts].map(([key, sources]) => {
                  const source = sources[0]
                  let expiry = t('Never expires')
                  if (source.original_expires_at !== 0) {
                    if (
                      props.estimated &&
                      props.validity === 'restore_remaining'
                    ) {
                      expiry = t('Valid for {{duration}} after credit', {
                        duration: formatMarketingDuration(
                          source.remaining_seconds,
                          i18n.language
                        ),
                      })
                    } else {
                      const time = new Intl.DateTimeFormat(
                        toIntlLocale(i18n.language),
                        {
                          dateStyle: 'medium',
                          timeStyle: 'medium',
                          hour12: false,
                          timeZone: 'Asia/Shanghai',
                        }
                      ).format(new Date(source.new_expires_at * 1000))
                      expiry = `${t('Expires at')}: ${time}`
                    }
                  }
                  return (
                    <li
                      key={key}
                      className={
                        source.expired ? 'text-destructive' : undefined
                      }
                    >
                      {formatMarketingMoney(
                        sumCompensationAmounts(
                          sources.map((item) => item.money.amount)
                        ),
                        source.money.currency,
                        i18n.language
                      )}{' '}
                      · {expiry}
                      {source.expired && <span> · {t('Already expired')}</span>}
                    </li>
                  )
                })}
              </ul>
            </ScrollArea>
          </CollapsibleContent>
        </Collapsible>
      )}
      <Collapsible>
        <CollapsibleTrigger render={<Button variant='outline' size='sm' />}>
          {t('View request details')}
        </CollapsibleTrigger>
        <CollapsibleContent>
          <div className='mt-3 space-y-3'>
            {props.items.map((item) => (
              <section
                key={item.request_id}
                className='space-y-2 rounded-lg border p-3'
              >
                <p className='text-sm break-all'>
                  {item.request_id} ·{' '}
                  {formatMarketingMoney(
                    item.money.amount,
                    item.money.currency,
                    i18n.language
                  )}
                </p>
              </section>
            ))}
          </div>
        </CollapsibleContent>
      </Collapsible>
    </div>
  )
}
