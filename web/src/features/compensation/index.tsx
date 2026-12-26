import { useQuery } from '@tanstack/react-query'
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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'

import { getCandidates } from './api'
import { CompensationClaimFlow } from './claim-flow'
import { CompensationRecords } from './records'
import { RequestTable } from './request-table'
import { CompensationBalance } from './summary'

export function CompensationPage() {
  const { t } = useTranslation()
  const [tab, setTab] = useState('available')
  const query = useQuery({
    queryKey: ['compensation', 'candidates'],
    queryFn: getCandidates,
  })
  const items = query.data?.items ?? []
  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        {t('Empty-response compensation')}
      </SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <div className='space-y-5'>
          <p className='text-muted-foreground text-sm'>
            {t(
              'Find charged requests eligible for compensation, claim their fees, and check your credit history here.'
            )}
          </p>
          <Tabs value={tab} onValueChange={(value) => setTab(String(value))}>
            <TabsList>
              <TabsTrigger value='available'>
                {t('Available compensation')}
              </TabsTrigger>
              <TabsTrigger value='records'>
                {t('Compensation records')}
              </TabsTrigger>
            </TabsList>
          </Tabs>
          <div hidden={tab !== 'available'} className='space-y-5'>
            <Card>
              <CardHeader>
                <CardTitle>{t('Available compensation')}</CardTitle>
                <CardDescription>
                  {t(
                    'Review the amount before confirming. Credits return to paid balance and gift credits.'
                  )}
                </CardDescription>
              </CardHeader>
              <CardContent className='space-y-5'>
                {query.isPending && <LoadingState />}
                {query.isError && (
                  <ErrorState onRetry={() => void query.refetch()} />
                )}
                {query.data && !query.data.rule.enabled && (
                  <div
                    role='status'
                    className='bg-muted rounded-lg p-3 text-sm'
                  >
                    <p>
                      {t(
                        'Self-service compensation is paused. Your compensation records remain available.'
                      )}
                    </p>
                    {query.data.rule.pause_reason && (
                      <p className='text-muted-foreground mt-1'>
                        {query.data.rule.pause_reason}
                      </p>
                    )}
                  </div>
                )}
                {query.isSuccess && items.length > 0 && (
                  <>
                    <CompensationBalance items={items} />
                    <p className='text-muted-foreground text-sm'>
                      {t('{{count}} requests ready to claim', {
                        count: items.length,
                      })}
                    </p>
                  </>
                )}
                {query.isSuccess &&
                  items.length === 0 &&
                  query.data.rule.enabled && (
                    <EmptyState
                      className='min-h-40'
                      title={t('No compensation available right now')}
                      description={t(
                        'Already claimed requests are in compensation records. If a charged request is missing, check its request ID in usage logs.'
                      )}
                      action={
                        <Button
                          variant='outline'
                          role='link'
                          render={
                            <Link
                              to='/usage-logs/$section'
                              params={{ section: 'common' }}
                            />
                          }
                        >
                          {t('View usage logs')}
                        </Button>
                      }
                    />
                  )}
                {items.length > 200 && (
                  <p className='text-muted-foreground text-sm'>
                    {t(
                      'You have {{count}} eligible requests. Review and claim the next 200, then continue with the remaining requests.',
                      { count: items.length }
                    )}
                  </p>
                )}
                <CompensationClaimFlow
                  fundingIDs={items
                    .slice(0, 200)
                    .map((item) => item.funding_id)}
                  disabled={!query.data?.rule.enabled || !query.isSuccess}
                  hasMoreRequests={items.length > 200}
                  onPreviewClosed={() => undefined}
                  onShowRecords={() => setTab('records')}
                />
              </CardContent>
            </Card>
            {query.isSuccess && query.data.omitted > 0 && (
              <Collapsible className='bg-card rounded-lg border p-4'>
                <p className='text-sm'>
                  {t(
                    '{{count}} more requests are not included because of the allowance for their request date.',
                    { count: query.data.omitted }
                  )}
                </p>
                <CollapsibleTrigger
                  render={<Button variant='link' className='h-auto px-0' />}
                >
                  {t('Why are some requests not included?')}
                </CollapsibleTrigger>
                <CollapsibleContent className='text-muted-foreground space-y-2 text-sm'>
                  <p>
                    {t(
                      'Models without a separate unlimited allowance share up to {{count}} requests per user and original request day (Beijing). We select the highest remaining fees first.',
                      { count: query.data.rule.remaining_limit }
                    )}
                  </p>
                  <p>
                    {t(
                      'Claiming on another day does not reset the allowance for the original request date. Administrator compensation does not use this allowance.'
                    )}
                  </p>
                </CollapsibleContent>
              </Collapsible>
            )}
            {query.isSuccess && items.length > 0 && (
              <Collapsible className='bg-card rounded-lg border p-4'>
                <CollapsibleTrigger
                  render={<Button variant='outline' size='sm' />}
                >
                  {t('View claimable requests')}
                </CollapsibleTrigger>
                <CollapsibleContent className='mt-3'>
                  <RequestTable items={items} />
                </CollapsibleContent>
              </Collapsible>
            )}
            {query.isSuccess && items.length > 0 && (
              <Collapsible className='text-sm'>
                <CollapsibleTrigger
                  render={<Button variant='link' className='h-auto px-0' />}
                >
                  {t('Cannot find a request?')}
                </CollapsibleTrigger>
                <CollapsibleContent className='text-muted-foreground space-y-2'>
                  <p>
                    {t(
                      'Only finalized charges meeting the compensation conditions are listed. Check usage logs for the request ID if you need help with a missing request.'
                    )}
                  </p>
                  <Button
                    variant='outline'
                    size='sm'
                    role='link'
                    render={
                      <Link
                        to='/usage-logs/$section'
                        params={{ section: 'common' }}
                      />
                    }
                  >
                    {t('View usage logs')}
                  </Button>
                </CollapsibleContent>
              </Collapsible>
            )}
          </div>
          {tab === 'records' && <CompensationRecords />}
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
