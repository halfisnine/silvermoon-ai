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
import { z } from 'zod'

export const adjustmentAmountPattern = /^-?\d{1,16}(\.\d{1,12})?$/
export const quotaAdjustmentSchema = z
  .object({
    mode: z.enum(['add', 'subtract', 'override']),
    amount: z
      .string()
      .regex(adjustmentAmountPattern, 'Please enter a valid amount'),
    reason: z
      .string()
      .trim()
      .min(1, 'Enter a reason for this adjustment.')
      .max(1000),
  })
  .refine((data) => data.mode === 'override' || Number(data.amount) > 0, {
    path: ['amount'],
    message: 'Please enter a valid amount',
  })

export const pendingQuotaAdjustmentSchema = z.object({
  id: z.number().int().positive(),
  action: z.literal('add_quota'),
  mode: z.enum(['add', 'subtract', 'override']),
  amount: z.string().regex(adjustmentAmountPattern),
  currency: z.string().min(1).max(16),
  reason: z.string().min(1).max(1000),
  operation_id: z.string().min(1).max(128),
  expected_snapshot: z.string(),
  conversion_key: z.string().min(1),
})
