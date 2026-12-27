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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterContextProvider,
} from '@tanstack/react-router'
import { render } from '@testing-library/react'
import type { ReactNode } from 'react'

import type { Candidate, CompensationRecord, Rule, Source } from '../types'

export const rule: Rule = {
  revision: 1,
  enabled: true,
  pause_reason: '',
  starts_at: 1798160400,
  recent_days: 7,
  output_token_max: 1,
  compensate_client_gone: false,
  unlimited_models: ['gemini-a', 'claude-b'],
  remaining_unlimited: false,
  remaining_limit: 5,
  gift_validity: 'restore_remaining',
}
const money = (amount: string) => ({ amount, currency: 'USD' })
export const source: Source = {
  debit_id: 12,
  original_gift_id: 3,
  new_gift_id: 0,
  quota: 100,
  money: money('0.03'),
  original_expires_at: 1798167600,
  qualified_at: 1798160400,
  remaining_seconds: 7200,
  new_expires_at: 1798340400,
  expired: false,
}
export const candidate: Candidate = {
  funding_id: 11,
  request_id: 'req-user-11',
  user_id: 2,
  username: 'test-user',
  email: 'test@example.com',
  model: 'gemini-a',
  started_at: 1798160400,
  input_tokens: 20,
  output_tokens: 1,
  original_quota: 600,
  returned_quota: 0,
  total_quota: 600,
  paid_quota: 400,
  gift_quota: 200,
  category: 'unlimited',
  original_money: money('0.12'),
  returned_money: money('0'),
  money: money('0.12'),
  paid_money: money('0.08'),
  gift_money: money('0.04'),
  sources: [
    { ...source, debit_id: 10, original_gift_id: 0, money: money('0.08') },
    source,
    {
      ...source,
      debit_id: 13,
      original_gift_id: 4,
      money: money('0.01'),
      remaining_seconds: 259200,
      new_expires_at: 1798592400,
    },
  ],
}
export const record: CompensationRecord = {
  id: 5,
  funding_id: 11,
  user_id: 2,
  request_id: candidate.request_id,
  model: candidate.model,
  method: 'self',
  actor_id: 2,
  reason: '',
  recorded_at: 1798333200,
  occurrence_day: '2026-12-25',
  total_quota: 600,
  paid_quota: 400,
  gift_quota: 200,
  gift_validity: 'restore_remaining',
  sources: candidate.sources.map((item) => ({
    ...item,
    new_gift_id: item.original_gift_id ? item.debit_id + 100 : 0,
  })),
  money: candidate.money,
  paid_money: candidate.paid_money,
  gift_money: candidate.gift_money,
}
export const summary = [
  {
    category: 'unlimited' as const,
    count: 1,
    users: 1,
    money: candidate.money,
    paid_money: candidate.paid_money,
    gift_money: candidate.gift_money,
  },
]
export function renderCompensation(node: ReactNode) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  const rootRoute = createRootRoute()
  const router = createRouter({
    routeTree: rootRoute.addChildren([
      createRoute({ getParentRoute: () => rootRoute, path: '/wallet' }),
    ]),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  return {
    client,
    router,
    view: render(
      <QueryClientProvider client={client}>
        <RouterContextProvider router={router}>{node}</RouterContextProvider>
      </QueryClientProvider>
    ),
  }
}
