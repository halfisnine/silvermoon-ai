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
import { formatMarketingMoney } from '@/features/marketing-admin/format'

import type { CompensationAmountsItem } from './amounts'
import { RequestIDCell } from './request-table'
import { CompensationBalance } from './summary'

type ReceiptItem = CompensationAmountsItem & {
  request_id: string
  model: string
}

export function CompensationReceipt(props: { items: readonly ReceiptItem[] }) {
  const { t, i18n } = useTranslation()
  return (
    <div className='space-y-5'>
      <CompensationBalance items={props.items} />
      <Collapsible>
        <CollapsibleTrigger render={<Button variant='outline' size='sm' />}>
          {t('View request details')}
        </CollapsibleTrigger>
        <CollapsibleContent>
          <ScrollArea
            role='region'
            aria-label={t('Request details')}
            className='mt-3 [&>[data-slot=scroll-area-viewport]]:max-h-64'
          >
            <div className='space-y-3 pr-3'>
              {props.items.map((item) => (
                <section
                  key={item.request_id}
                  className='space-y-2 rounded-lg border p-3'
                >
                  <div className='flex flex-wrap items-start justify-between gap-x-3 gap-y-1 text-sm'>
                    <p
                      className='min-w-0 flex-1 truncate font-medium'
                      title={item.model}
                    >
                      {item.model}
                    </p>
                    <p className='shrink-0 tabular-nums'>
                      {formatMarketingMoney(
                        item.money.amount,
                        item.money.currency,
                        i18n.language
                      )}
                    </p>
                  </div>
                  <RequestIDCell requestID={item.request_id} />
                </section>
              ))}
            </div>
          </ScrollArea>
        </CollapsibleContent>
      </Collapsible>
    </div>
  )
}
