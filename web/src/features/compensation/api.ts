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
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import type {
  Candidates,
  Candidate,
  ClaimInput,
  ClaimResult,
  CompensationRecord,
  Page,
  Preview,
  Rule,
  RuleData,
} from './types'

type Envelope<T> = { success: boolean; message: string; data: T }
const base = '/api/compensation'
export const compensationKey = ['compensation'] as const
export async function compensationGet<T>(
  path: string,
  params: Record<string, string | number> = {}
): Promise<T> {
  const response = await api.get<Envelope<T>>(`${base}${path}`, { params })
  return requireServerSuccess(response.data).data
}
export async function compensationPost<T>(
  path: string,
  body: unknown
): Promise<T> {
  const response = await api.post<Envelope<T>>(`${base}${path}`, body)
  return requireServerSuccess(response.data).data
}
export const getCandidates = () =>
  compensationGet<Candidates>('/self/candidates')
export const getRule = () => compensationGet<RuleData>('/admin/rule')
export const previewRule = (rule: Rule) =>
  compensationPost<Candidates>('/admin/rule/preview', { rule })
export async function saveRule(rule: Rule): Promise<RuleData> {
  const response = await api.put<Envelope<RuleData>>(`${base}/admin/rule`, {
    rule,
    expected_revision: rule.revision,
  })
  return requireServerSuccess(response.data).data
}
export const getRequests = (params: Record<string, string | number>) =>
  compensationGet<Page<Candidate>>('/admin/requests', params)
export const getRecords = (
  admin: boolean,
  params: Record<string, string | number>
) =>
  compensationGet<Page<CompensationRecord>>(
    `/${admin ? 'admin' : 'self'}/records`,
    params
  )
export const previewClaim = (admin: boolean, fundingIDs: number[]) =>
  compensationPost<Preview>(`/${admin ? 'admin' : 'self'}/preview`, {
    funding_ids: fundingIDs,
  })
export const claim = (admin: boolean, input: ClaimInput) =>
  compensationPost<ClaimResult>(`/${admin ? 'admin' : 'self'}/claim`, input)
export const getOperation = (admin: boolean, key: string) =>
  compensationGet<ClaimResult>(
    `/${admin ? 'admin' : 'self'}/operations/${encodeURIComponent(key)}`
  )
