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
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { DateTimePicker } from '@/components/datetime-picker'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Field, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { useDebounce } from '@/hooks/use-debounce'

import { getRequests } from './api'
import { CompensationClaimFlow } from './claim-flow'
import { RequestModelPicker } from './model-picker'
import { RequestTable } from './request-table'

export function ManualCompensation(props: { models: string[] }) {
  const { t } = useTranslation()
  const [search, setSearch] = useState('')
  const keyword = useDebounce(search, 300)
  const [model, setModel] = useState('')
  const [startsAt, setStartsAt] = useState<Date>()
  const [endsAt, setEndsAt] = useState<Date>()
  const [page, setPage] = useState(1)
  const [selected, setSelected] = useState<number[]>([])
  const [previewToken, setPreviewToken] = useState(0)
  const validRange = !startsAt || !endsAt || endsAt > startsAt
  const params = {
    keyword,
    model,
    starts_at: startsAt ? Math.floor(startsAt.getTime() / 1000) : 0,
    ends_at: endsAt ? Math.floor(endsAt.getTime() / 1000) : 0,
    page,
    page_size: 20,
  }
  const query = useQuery({
    queryKey: ['compensation', 'manual', params],
    queryFn: () => getRequests(params),
    enabled: validRange,
  })
  const resetSelection = () => {
    setPage(1)
    setSelected([])
  }
  return (
    <div className='space-y-4'>
      <p className='text-muted-foreground text-sm'>
        {t(
          'Manual compensation bypasses self-service conditions and does not use the daily allowance. Only remaining charged fees can be returned.'
        )}
      </p>
      <div className='grid gap-3 sm:grid-cols-2 xl:grid-cols-4'>
        <Field>
          <FieldLabel htmlFor='compensation-search'>
            {t('Search requests')}
          </FieldLabel>
          <Input
            id='compensation-search'
            value={search}
            maxLength={160}
            placeholder={t('Request ID, username, email or user ID')}
            onChange={(e) => {
              setSearch(e.target.value)
              resetSelection()
            }}
          />
        </Field>
        <Field>
          <FieldLabel htmlFor='compensation-request-model'>
            {t('Model')}
          </FieldLabel>
          <RequestModelPicker
            models={props.models}
            value={model}
            onChange={(value) => {
              setModel(value)
              resetSelection()
            }}
          />
        </Field>
        <Field>
          <FieldLabel htmlFor='compensation-from'>{t('From')}</FieldLabel>
          <DateTimePicker
            id='compensation-from'
            compact
            timeZone='Asia/Shanghai'
            value={startsAt}
            onChange={(date) => {
              setStartsAt(date)
              resetSelection()
            }}
          />
        </Field>
        <Field>
          <FieldLabel htmlFor='compensation-until'>
            {t('Until (exclusive)')}
          </FieldLabel>
          <DateTimePicker
            id='compensation-until'
            compact
            timeZone='Asia/Shanghai'
            value={endsAt}
            aria-invalid={!validRange}
            onChange={(date) => {
              setEndsAt(date)
              resetSelection()
            }}
          />
        </Field>
      </div>
      {!validRange && (
        <p role='alert' className='text-destructive'>
          {t('End date must be after start date')}
        </p>
      )}
      <div
        role='group'
        aria-label={t('Manual compensation')}
        className='flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between'
      >
        <div className='flex flex-wrap items-center gap-3'>
          <Button
            variant='outline'
            disabled={
              !validRange || !query.isSuccess || !query.data.items.length
            }
            onClick={() =>
              setSelected(
                query.data?.items.map((item) => item.funding_id) ?? []
              )
            }
          >
            {t('Select this page')}
          </Button>
          <Button
            variant='outline'
            disabled={!selected.length}
            onClick={() => setSelected([])}
          >
            {t('Clear selection')}
          </Button>
          <p aria-live='polite'>
            {t('{{count}} requests selected', { count: selected.length })}
          </p>
        </div>
        <div className='space-y-3 [&>button]:w-full sm:[&>button]:w-auto'>
          <CompensationClaimFlow
            admin
            previewToken={previewToken}
            fundingIDs={validRange ? selected : []}
            onPreviewClosed={() => setSelected([])}
          />
        </div>
      </div>
      {validRange && query.isPending && <LoadingState />}
      {validRange && query.isError && (
        <ErrorState onRetry={() => void query.refetch()} />
      )}
      {validRange && query.isSuccess && (
        <>
          <RequestTable
            admin
            items={query.data.items}
            selected={selected}
            onSelection={setSelected}
            onPreview={(ids) => {
              setSelected(ids)
              setPreviewToken((value) => value + 1)
            }}
          />
          <div className='flex items-center justify-end gap-3'>
            <Button
              variant='outline'
              disabled={page <= 1}
              onClick={() => {
                setPage(page - 1)
                setSelected([])
              }}
            >
              {t('Previous')}
            </Button>
            <span>{page}</span>
            <Button
              variant='outline'
              disabled={page * 20 >= query.data.total}
              onClick={() => {
                setPage(page + 1)
                setSelected([])
              }}
            >
              {t('Next')}
            </Button>
          </div>
        </>
      )}
    </div>
  )
}
