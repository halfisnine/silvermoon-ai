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
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { MaskedValueDisplay } from '@/components/masked-value-display'
import { QuotaDetailsPopover } from '@/components/quota-details-popover'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  formatMarketingDate,
  formatMarketingMoney,
} from '@/features/marketing-admin/format'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import type { Candidate, CompensationRecord } from './types'

export function RequestIDCell(props: { requestID: string }) {
  const { t } = useTranslation()
  const shortID =
    props.requestID.length > 16
      ? `${props.requestID.slice(0, 8)}…${props.requestID.slice(-6)}`
      : props.requestID
  return (
    <div className='w-40 min-w-0'>
      <MaskedValueDisplay
        label={t('Request ID')}
        fullValue={props.requestID}
        maskedValue={shortID}
        copyTooltip={t('Copy request ID')}
        copyAriaLabel={t('Copy request ID')}
      />
    </div>
  )
}

export function RequestTable(props: {
  items: Candidate[]
  admin?: boolean
  selected?: number[]
  onSelection?: (ids: number[]) => void
  onPreview?: (ids: number[]) => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.language)
  const columns: StaticDataTableColumn<Candidate>[] = []
  if (props.onSelection) {
    columns.push({
      id: 'selection',
      header: t('Select'),
      cell: (item) => (
        <Checkbox
          aria-label={t('Select request {{id}}', { id: item.request_id })}
          checked={props.selected?.includes(item.funding_id) ?? false}
          onCheckedChange={(checked) =>
            props.onSelection?.(
              checked
                ? [...(props.selected ?? []), item.funding_id]
                : (props.selected ?? []).filter((id) => id !== item.funding_id)
            )
          }
        />
      ),
    })
  }
  if (props.admin) {
    columns.push({
      id: 'user',
      header: t('User'),
      cell: (item) => (
        <QuotaDetailsPopover
          title={t('User')}
          triggerLabel={item.username || `ID ${item.user_id}`}
          className='max-w-44'
          details={[
            { label: t('Username'), value: item.username || '—' },
            { label: t('User ID'), value: String(item.user_id) },
            { label: t('Email'), value: item.email || '—' },
          ]}
        >
          <span className='truncate'>
            {item.username || `ID ${item.user_id}`}
          </span>
        </QuotaDetailsPopover>
      ),
    })
  }
  if (props.admin) {
    columns.push(
      {
        id: 'original',
        header: t('Original charge'),
        cell: (item) =>
          formatMarketingMoney(
            item.original_money.amount,
            item.original_money.currency,
            i18n.language
          ),
      },
      {
        id: 'returned',
        header: t('Already returned'),
        cell: (item) =>
          formatMarketingMoney(
            item.returned_money.amount,
            item.returned_money.currency,
            i18n.language
          ),
      }
    )
  }
  columns.push(
    {
      id: 'request',
      header: t('Request'),
      cell: (item) => (
        <div>
          <RequestIDCell requestID={item.request_id} />
          <p className='text-muted-foreground text-xs'>
            {formatMarketingDate(item.started_at, i18n.language)}
          </p>
        </div>
      ),
    },
    { id: 'model', header: t('Model'), cell: (item) => item.model },
    {
      id: 'tokens',
      header: t('Output tokens'),
      cell: (item) => formatNumber(item.output_tokens, locale),
    },
    {
      id: 'amount',
      header: t('Compensation amount'),
      cell: (item) => (
        <div>
          {formatMarketingMoney(
            item.money.amount,
            item.money.currency,
            i18n.language
          )}
          <p className='text-muted-foreground text-xs'>
            {t('Paid')}:{' '}
            {formatMarketingMoney(
              item.paid_money.amount,
              item.paid_money.currency,
              i18n.language
            )}
          </p>
          <p className='text-muted-foreground text-xs'>
            {t('Gift credits')}:{' '}
            {formatMarketingMoney(
              item.gift_money.amount,
              item.gift_money.currency,
              i18n.language
            )}
          </p>
        </div>
      ),
    }
  )
  if (props.onPreview) {
    columns.push({
      id: 'action',
      header: t('Actions'),
      cell: (item) => (
        <Button
          size='sm'
          variant='outline'
          onClick={() => props.onPreview?.([item.funding_id])}
        >
          {t('Preview compensation')}
        </Button>
      ),
    })
  }
  return (
    <StaticDataTable
      columns={columns}
      data={props.items}
      getRowKey={(item) => item.funding_id}
      emptyContent={t('No compensable requests found')}
    />
  )
}
export function RecordTable(props: {
  admin?: boolean
  items: CompensationRecord[]
  onDetails: (record: CompensationRecord) => void
}) {
  const { t, i18n } = useTranslation()
  const columns: StaticDataTableColumn<CompensationRecord>[] = [
    {
      id: 'request',
      header: t('Request'),
      cell: (item) => (
        <div>
          <RequestIDCell requestID={item.request_id} />
          {props.admin && (
            <p className='text-muted-foreground text-xs'>
              {t('User ID')} {item.user_id}
            </p>
          )}
        </div>
      ),
    },
    { id: 'model', header: t('Model'), cell: (item) => item.model },
  ]
  if (props.admin) {
    columns.push({
      id: 'method',
      header: t('Method'),
      cell: (item) =>
        item.method === 'manual'
          ? t('Administrator compensation')
          : t('Self-service claim'),
    })
  }
  columns.push(
    {
      id: 'amount',
      header: t('Total compensation'),
      className: 'text-right',
      cellClassName: 'text-right tabular-nums',
      cell: (item) =>
        formatMarketingMoney(
          item.money.amount,
          item.money.currency,
          i18n.language
        ),
    },
    {
      id: 'paid',
      header: t('Paid compensation'),
      className: 'text-right',
      cellClassName: 'text-right tabular-nums',
      cell: (item) =>
        formatMarketingMoney(
          item.paid_money.amount,
          item.paid_money.currency,
          i18n.language
        ),
    },
    {
      id: 'gift',
      header: t('Gift compensation'),
      className: 'text-right',
      cellClassName: 'text-right tabular-nums',
      cell: (item) =>
        formatMarketingMoney(
          item.gift_money.amount,
          item.gift_money.currency,
          i18n.language
        ),
    },
    {
      id: 'time',
      header: t('Credited at'),
      cell: (item) => formatMarketingDate(item.recorded_at, i18n.language),
    },
    {
      id: 'action',
      header: t('Actions'),
      cell: (item) => (
        <Button
          size='sm'
          variant='outline'
          onClick={() => props.onDetails(item)}
        >
          {t('Details')}
        </Button>
      ),
    }
  )
  return (
    <StaticDataTable
      data={props.items}
      getRowKey={(item) => item.id}
      emptyContent={t('No compensation records found')}
      columns={columns}
    />
  )
}
