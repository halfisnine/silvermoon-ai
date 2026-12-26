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
import { Link } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { formatMarketingMoney } from '@/features/marketing-admin/format'

import { CompensationReceipt } from './receipt'
import { SourceDetails } from './source-details'
import type { ClaimResult, Preview } from './types'

export function CompensationConfirmation(props: {
  preview?: Preview
  admin?: boolean
  pending: boolean
  onClose: () => void
  onConfirm: () => void
}) {
  const { t, i18n } = useTranslation()
  return (
    <ConfirmDialog
      open={!!props.preview && !props.pending}
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      title={props.admin ? t('Confirm compensation') : t('Confirm claim')}
      desc={
        props.admin
          ? t(
              'Each request is credited once. Paid funds return to paid balance and gift credits retain their source. Estimated expiry is fixed by the server when credited.'
            )
          : t(
              'Return fees for {{count}} requests to paid balance and gift credits. Review the amounts and gift validity before confirming.',
              { count: props.preview?.items.length ?? 0 }
            )
      }
      confirmText={props.admin ? t('Confirm compensation') : t('Confirm claim')}
      disabled={!props.preview?.items.length}
      className='grid-rows-[auto_minmax(0,1fr)_auto] overflow-hidden'
      isLoading={props.pending}
      handleConfirm={props.onConfirm}
    >
      <div className='max-h-[55dvh] min-h-0 space-y-4 overflow-y-auto overscroll-contain'>
        {props.preview && !props.admin && (
          <CompensationReceipt
            items={props.preview.items}
            validity={props.preview.rule.gift_validity}
            estimated
          />
        )}
        {props.admin &&
          props.preview?.items.map((item) => (
            <section
              key={item.funding_id}
              className='space-y-2 rounded-md border p-3'
            >
              <p className='text-sm break-all'>
                {item.username || `ID ${item.user_id}`} · {item.request_id}
              </p>
              <p>
                {formatMarketingMoney(
                  item.money.amount,
                  item.money.currency,
                  i18n.language
                )}
              </p>
              <p className='text-muted-foreground text-sm'>
                {t('Original charge')}:{' '}
                {formatMarketingMoney(
                  item.original_money.amount,
                  item.original_money.currency,
                  i18n.language
                )}{' '}
                · {t('Already returned')}:{' '}
                {formatMarketingMoney(
                  item.returned_money.amount,
                  item.returned_money.currency,
                  i18n.language
                )}
              </p>
              <SourceDetails
                estimated
                sources={item.sources}
                validity={props.preview?.rule.gift_validity ?? ''}
              />
            </section>
          ))}
        {props.admin && (
          <p className='text-muted-foreground text-sm'>
            {t('Compensation reason')}:{' '}
            {t('Manual empty-response compensation')}
          </p>
        )}
      </div>
    </ConfirmDialog>
  )
}

export function CompensationClaimResult(props: {
  result: ClaimResult
  admin?: boolean
  onClose: () => void
  onShowRecords?: () => void
}) {
  const { t, i18n } = useTranslation()
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      title={t('Compensation credited')}
      description={
        props.admin
          ? t(
              '{{count}} requests credited. Each request has one compensation record.',
              { count: props.result.items.length }
            )
          : t('{{count}} requests have been credited to your account.', {
              count: props.result.items.length,
            })
      }
      footer={
        !props.admin && (
          <>
            {props.onShowRecords && (
              <Button
                variant='outline'
                onClick={() => {
                  props.onClose()
                  props.onShowRecords?.()
                }}
              >
                {t('View compensation records')}
              </Button>
            )}
            <Button
              role='link'
              render={<Link to='/wallet' />}
              onClick={props.onClose}
            >
              {t('Go to wallet')}
            </Button>
          </>
        )
      }
    >
      {!props.admin && (
        <CompensationReceipt
          items={props.result.items}
          validity={props.result.items[0]?.gift_validity ?? ''}
        />
      )}
      {props.admin && (
        <div className='space-y-4'>
          {props.result.items.map((item) => (
            <section key={item.id}>
              <p className='mb-2 break-all'>
                {item.request_id} ·{' '}
                {formatMarketingMoney(
                  item.money.amount,
                  item.money.currency,
                  i18n.language
                )}
              </p>
              <SourceDetails
                sources={item.sources}
                validity={item.gift_validity}
              />
            </section>
          ))}
        </div>
      )}
    </Dialog>
  )
}
