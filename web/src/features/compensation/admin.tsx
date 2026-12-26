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

import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'

import { getRule } from './api'
import { ManualCompensation } from './manual'
import { CompensationRecords } from './records'
import { CompensationRules } from './rules'

export function CompensationAdminPage() {
  const { t } = useTranslation()
  const [tab, setTab] = useState('rules')
  const query = useQuery({
    queryKey: ['compensation', 'rule'],
    queryFn: getRule,
  })
  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        {t('Compensation management')}
      </SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <div className='space-y-5'>
          <Tabs value={tab} onValueChange={(value) => setTab(String(value))}>
            <TabsList className='flex h-auto flex-wrap'>
              <TabsTrigger value='rules'>{t('Rules and preview')}</TabsTrigger>
              <TabsTrigger value='manual'>
                {t('Manual compensation')}
              </TabsTrigger>
              <TabsTrigger value='records'>
                {t('Compensation records')}
              </TabsTrigger>
            </TabsList>
          </Tabs>
          {query.isPending && <LoadingState />}
          {query.isError && <ErrorState onRetry={() => void query.refetch()} />}
          {query.isSuccess && (
            <>
              {tab === 'rules' && (
                <CompensationRules
                  key={query.data.rule.revision}
                  rule={query.data.rule}
                  models={query.data.models}
                />
              )}
              {tab === 'manual' && (
                <ManualCompensation models={query.data.models} />
              )}
              {tab === 'records' && <CompensationRecords admin />}
            </>
          )}
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
