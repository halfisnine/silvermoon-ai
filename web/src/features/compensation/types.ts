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
export type Money = { amount: string; currency: string }
export type Rule = {
  revision: number
  enabled: boolean
  pause_reason: string
  starts_at: number
  recent_days: number
  output_token_max: number
  compensate_client_gone: boolean
  unlimited_models: string[]
  remaining_unlimited: boolean
  remaining_limit: number
  gift_validity: 'restore_remaining' | 'preserve_expiry'
}
export type Source = {
  debit_id: number
  original_gift_id: number
  new_gift_id: number
  quota: number
  money: Money
  original_expires_at: number
  qualified_at: number
  remaining_seconds: number
  new_expires_at: number
  expired: boolean
}
export type Candidate = {
  funding_id: number
  request_id: string
  user_id: number
  username: string
  email: string
  model: string
  started_at: number
  input_tokens: number
  output_tokens: number
  original_money: Money
  returned_money: Money
  original_quota: number
  returned_quota: number
  total_quota: number
  paid_quota: number
  gift_quota: number
  category: 'unlimited' | 'limited'
  money: Money
  paid_money: Money
  gift_money: Money
  sources: Source[]
}
export type CompensationRecord = {
  id: number
  funding_id: number
  user_id: number
  request_id: string
  model: string
  method: 'self' | 'manual'
  actor_id: number
  reason: string
  recorded_at: number
  occurrence_day: string
  total_quota: number
  paid_quota: number
  gift_quota: number
  gift_validity: string
  sources: Source[]
  money: Money
  paid_money: Money
  gift_money: Money
}
export type Page<T> = {
  items: T[]
  total: number
  page: number
  page_size: number
}
export type RuleData = { rule: Rule; models: string[] }
export type CompensationSummary = {
  category: 'unlimited' | 'limited'
  count: number
  users: number
  money: Money
  paid_money: Money
  gift_money: Money
}
export type Candidates = RuleData & {
  items: Candidate[]
  omitted: number
  summary: CompensationSummary[]
}
export type Preview = {
  items: Candidate[]
  fingerprint: string
  rule: Rule
  previewed_at: number
}
export type ClaimInput = {
  operation_key: string
  funding_ids: number[]
  fingerprint: string
  reason?: string
}
export type ClaimResult = { items: CompensationRecord[]; operation_key: string }
