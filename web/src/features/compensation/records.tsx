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

import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { useDebounce } from '@/hooks/use-debounce'

import { getRecords } from './api'
import { RecordTable } from './request-table'
import { SourceDetails } from './source-details'
import { CompensationBalance } from './summary'
import type { CompensationRecord } from './types'

export function CompensationRecords(props: { admin?: boolean }) {
  const { t } = useTranslation()
  const [page, setPage] = useState(1)
  const [search, setSearch] = useState('')
  const keyword = useDebounce(search, 300)
  const [method, setMethod] = useState('')
  const [detail, setDetail] = useState<CompensationRecord>()
  const params = { page, page_size: 20, keyword, method }
  const query = useQuery({
    queryKey: ['compensation', 'records', !!props.admin, params],
    queryFn: () => getRecords(!!props.admin, params),
  })
  return (
    <div className='space-y-4'>
      {props.admin && (
        <div className='flex flex-wrap gap-3'>
          <Input
            aria-label={t('Search compensation records')}
            placeholder={t('Request ID, username, email or user ID')}
            value={search}
            onChange={(e) => {
              setSearch(e.target.value)
              setPage(1)
            }}
            className='sm:max-w-sm'
          />
          <NativeSelect
            aria-label={t('Method')}
            value={method}
            onChange={(e) => {
              setMethod(e.target.value)
              setPage(1)
            }}
          >
            <NativeSelectOption value=''>{t('All')}</NativeSelectOption>
            <NativeSelectOption value='self'>
              {t('Self-service claim')}
            </NativeSelectOption>
            <NativeSelectOption value='manual'>
              {t('Administrator compensation')}
            </NativeSelectOption>
          </NativeSelect>
        </div>
      )}
      {query.isPending && <LoadingState />}
      {query.isError && <ErrorState onRetry={() => void query.refetch()} />}
      {query.isSuccess && (
        <>
          <RecordTable
            admin={props.admin}
            items={query.data.items}
            onDetails={setDetail}
          />
          <div className='flex items-center justify-end gap-3'>
            <Button
              variant='outline'
              disabled={page <= 1}
              onClick={() => setPage(page - 1)}
            >
              {t('Previous')}
            </Button>
            <span>{page}</span>
            <Button
              variant='outline'
              disabled={page * 20 >= query.data.total}
              onClick={() => setPage(page + 1)}
            >
              {t('Next')}
            </Button>
          </div>
        </>
      )}
      {detail && (
        <Dialog
          open
          onOpenChange={(open) => {
            if (!open) setDetail(undefined)
          }}
          title={t('Compensation details')}
          description={detail.request_id}
        >
          {props.admin ? (
            <>
              {detail.reason && (
                <p className='mb-3 text-sm'>{t(detail.reason)}</p>
              )}
              <SourceDetails
                sources={detail.sources}
                validity={detail.gift_validity}
              />
            </>
          ) : (
            <CompensationBalance items={[detail]} />
          )}
        </Dialog>
      )}
    </div>
  )
}
