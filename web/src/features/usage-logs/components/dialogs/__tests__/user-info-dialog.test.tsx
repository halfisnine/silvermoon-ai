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
import { cleanup, render, screen, within } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, expect, it, vi } from 'vitest'

import en from '@/i18n/locales/en.json'
import { api } from '@/lib/api'

import { UserInfoDialog } from '../user-info-dialog'

const i18n = createInstance()
await i18n.init({
  lng: 'en',
  resources: { en: { translation: en.translation } },
  initAsync: false,
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

it('shows paid and gift balances for a verified user', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        id: 2,
        username: 'paid-user',
        quota: 500000,
        used_quota: 0,
        request_count: 0,
        balance_breakdown: { gift_quota: 250000, origin_verified: true },
      },
    },
  })
  render(
    <I18nextProvider i18n={i18n}>
      <UserInfoDialog userId={2} open onOpenChange={() => {}} />
    </I18nextProvider>
  )
  const dialog = await screen.findByRole('dialog', { name: 'User Information' })
  expect(within(dialog).getByText('Remaining paid amount')).toBeInTheDocument()
  expect(within(dialog).getByText('Remaining gift amount')).toBeInTheDocument()
  expect(within(dialog).getByText('$0.5')).toBeInTheDocument()
})

it('does not claim an unverified legacy balance is paid', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        id: 1,
        username: 'root',
        quota: 100000000,
        used_quota: 0,
        request_count: 0,
        balance_breakdown: { gift_quota: 0, origin_verified: false },
      },
    },
  })
  render(
    <I18nextProvider i18n={i18n}>
      <UserInfoDialog userId={1} open onOpenChange={() => {}} />
    </I18nextProvider>
  )
  const dialog = await screen.findByRole('dialog', { name: 'User Information' })
  expect(within(dialog).getByText('Unverified balance')).toBeInTheDocument()
  expect(within(dialog).queryByText('Remaining paid amount')).not.toBeInTheDocument()
})
