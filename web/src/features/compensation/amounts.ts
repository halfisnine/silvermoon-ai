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
import type { Candidate } from './types'

export type CompensationAmountsItem = Pick<
  Candidate,
  'money' | 'paid_money' | 'gift_money' | 'sources'
>

// Display-only sums retain the server's decimal precision. The confirmed
// request IDs and fingerprint still determine every credit on the server.
export function sumCompensationAmounts(values: readonly string[]): string {
  const parts = values.map((value) => {
    if (!/^-?\d+(?:\.\d+)?$/.test(value) || value.length > 128) {
      throw new Error('Invalid compensation amount')
    }
    const negative = value.startsWith('-')
    const [whole, fraction = ''] = (negative ? value.slice(1) : value).split(
      '.'
    )
    return { negative, whole, fraction }
  })
  const precision = parts.reduce(
    (longest, part) => Math.max(longest, part.fraction.length),
    0
  )
  const total = parts.reduce((sum, part) => {
    const digits = BigInt(part.whole + part.fraction.padEnd(precision, '0'))
    return sum + (part.negative ? -digits : digits)
  }, 0n)
  const negative = total < 0n
  const digits = (negative ? -total : total)
    .toString()
    .padStart(precision + 1, '0')
  if (!precision) return `${negative ? '-' : ''}${digits}`
  const fraction = digits.slice(-precision).replace(/0+$/, '')
  const decimalPart = fraction ? `.${fraction}` : ''
  return `${negative ? '-' : ''}${digits.slice(0, -precision)}${decimalPart}`
}

export function compensationBalanceGroups(
  items: readonly CompensationAmountsItem[]
) {
  const groups = new Map<string, CompensationAmountsItem[]>()
  for (const item of items) {
    const group = groups.get(item.money.currency) ?? []
    group.push(item)
    groups.set(item.money.currency, group)
  }
  return [...groups].map(([currency, group]) => {
    const expired = sumCompensationAmounts(
      group.flatMap((item) =>
        item.sources
          .filter((source) => source.original_gift_id && source.expired)
          .map((source) => source.money.amount)
      )
    )
    const total = sumCompensationAmounts(group.map((item) => item.money.amount))
    const gift = sumCompensationAmounts(
      group.map((item) => item.gift_money.amount)
    )
    return {
      currency,
      available: sumCompensationAmounts([total, `-${expired}`]),
      paid: sumCompensationAmounts(group.map((item) => item.paid_money.amount)),
      gift: sumCompensationAmounts([gift, `-${expired}`]),
      expired,
    }
  })
}
