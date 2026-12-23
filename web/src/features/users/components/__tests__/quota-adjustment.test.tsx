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
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { UserQuotaDialog } from '../user-quota-dialog'

function renderAdjustment() {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'root', role: 100 })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        username: 'managed-user',
        before: '-0.002',
        after: '0',
        delta: '0.002',
        currency: 'USD',
        snapshot: '-1000:7',
        conversion_key: 'currency-version',
      },
    },
  })
  const close = vi.fn()
  const success = vi.fn()
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const view = render(
    <QueryClientProvider client={client}>
      <UserQuotaDialog
        open
        onOpenChange={close}
        userId={2}
        currentQuota={-1000}
        onSuccess={success}
      />
    </QueryClientProvider>
  )
  return { close, success, view }
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  sessionStorage.clear()
  useAuthStore.getState().auth.reset()
})

it.each(['Add', 'Subtract', 'Override'])(
  'a recorded %s adjustment submits decimal money, reason and a stable identity',
  async (mode) => {
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: true,
        data: {
          operation_id: 'saved',
          before: '-0.002',
          after: '0',
          delta: '0.002',
          currency: 'USD',
          cache_refresh_pending: false,
        },
      },
    })
    const { success, close } = renderAdjustment()
    await userEvent.click(screen.getByRole('button', { name: mode }))
    await userEvent.type(
      screen.getByLabelText('Amount (USD)'),
      mode === 'Override' ? '0' : '1'
    )
    expect(screen.getByRole('button', { name: 'Confirm' })).toBeDisabled()
    await userEvent.type(
      screen.getByLabelText('Adjustment reason'),
      'Correct account balance'
    )
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Confirm' })).toBeEnabled()
    )
    await userEvent.click(screen.getByRole('button', { name: 'Confirm' }))
    await waitFor(() => expect(success).toHaveBeenCalledOnce())
    expect(close).toHaveBeenCalledWith(false)
    expect(post).toHaveBeenCalledWith(
      '/api/user/manage',
      expect.objectContaining({
        id: 2,
        action: 'add_quota',
        mode:
          mode.toLowerCase() === 'override' ? 'override' : mode.toLowerCase(),
        amount: mode === 'Override' ? '0' : '1',
        reason: 'Correct account balance',
        currency: 'USD',
        operation_id: expect.any(String),
        expected_snapshot: '-1000:7',
        conversion_key: 'currency-version',
      })
    )
    expect(post.mock.calls[0][1]).not.toHaveProperty('value')
  }
)

it('blank override amount is not interpreted as zero', async () => {
  const post = vi.spyOn(api, 'post')
  renderAdjustment()
  await userEvent.click(screen.getByRole('button', { name: 'Override' }))
  await userEvent.type(
    screen.getByLabelText('Adjustment reason'),
    'Reset to zero'
  )
  expect(screen.getByRole('button', { name: 'Confirm' })).toBeDisabled()
  expect(post).not.toHaveBeenCalled()
})

it('a lost response is retried with the original operation after closing and reopening', async () => {
  const post = vi
    .spyOn(api, 'post')
    .mockRejectedValueOnce(new Error('Connection interrupted'))
    .mockResolvedValue({
      data: {
        success: true,
        data: {
          operation_id: 'saved',
          before: '-0.002',
          after: '0',
          delta: '0.002',
          currency: 'USD',
          cache_refresh_pending: true,
        },
      },
    })
  const first = renderAdjustment()
  await userEvent.click(screen.getByRole('button', { name: 'Override' }))
  await userEvent.type(screen.getByLabelText('Amount (USD)'), '0')
  await userEvent.type(
    screen.getByLabelText('Adjustment reason'),
    'Reset the wallet'
  )
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Confirm' })).toBeEnabled()
  )
  await userEvent.click(screen.getByRole('button', { name: 'Confirm' }))
  await screen.findByRole('button', { name: 'Retry adjustment' })
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: 'Retry adjustment' })
    ).toBeEnabled()
  )
  expect(screen.getByLabelText('Amount (USD)')).toBeDisabled()
  expect(first.success).not.toHaveBeenCalled()
  const original = post.mock.calls[0][1]
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  first.view.unmount()
  const reopened = renderAdjustment()
  await screen.findByRole('button', { name: 'Retry adjustment' })
  expect(screen.getByLabelText('Adjustment reason')).toHaveValue(
    'Reset the wallet'
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Retry adjustment' })
  )
  await waitFor(() => expect(reopened.success).toHaveBeenCalledOnce())
  expect(post.mock.calls[1][1]).toEqual(original)
  expect(sessionStorage.length).toBe(1)
  expect(
    await screen.findByText(
      'Balance adjustment saved. Cache refresh is pending.'
    )
  ).toBeInTheDocument()
  post.mockResolvedValueOnce({
    data: {
      success: true,
      data: {
        operation_id: 'saved',
        before: '-0.002',
        after: '0',
        delta: '0.002',
        currency: 'USD',
        cache_refresh_pending: false,
      },
    },
  })
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: 'Retry adjustment' })
    ).toBeEnabled()
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Retry adjustment' })
  )
  await waitFor(() => expect(reopened.success).toHaveBeenCalledTimes(2))
  expect(post.mock.calls[2][1]).toEqual(original)
  expect(sessionStorage.length).toBe(0)
})

it('a confirmed rejection retains editable inputs and does not report success', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: false,
      code: 'ADMIN_BALANCE_REJECTED',
      message: 'The balance has changed. Refresh and confirm again.',
    },
  })
  const { success } = renderAdjustment()
  await userEvent.click(screen.getByRole('button', { name: 'Override' }))
  await userEvent.type(screen.getByLabelText('Amount (USD)'), '0')
  await userEvent.type(
    screen.getByLabelText('Adjustment reason'),
    'Reset the wallet'
  )
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Confirm' })).toBeEnabled()
  )
  await userEvent.click(screen.getByRole('button', { name: 'Confirm' }))
  await waitFor(() => expect(post).toHaveBeenCalledOnce())
  await waitFor(() =>
    expect(screen.getByLabelText('Amount (USD)')).toBeEnabled()
  )
  expect(screen.getByLabelText('Adjustment reason')).toHaveValue(
    'Reset the wallet'
  )
  expect(success).not.toHaveBeenCalled()
  expect(sessionStorage.length).toBe(0)
})

it('an unavailable balance preview disables confirmation and offers retry', async () => {
  renderAdjustment()
  vi.mocked(api.get).mockRejectedValue(new Error('Preview unavailable'))
  await userEvent.type(await screen.findByLabelText('Amount (USD)'), '1')
  await userEvent.type(screen.getByLabelText('Adjustment reason'), 'Correction')
  await screen.findByText('Failed to load')
  expect(screen.getByRole('button', { name: 'Confirm' })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled()
})

it('double clicking confirmation sends one adjustment while the first request is pending', async () => {
  let releaseRequest: () => void = () => undefined
  const pendingRequest = new Promise<void>((resolve) => {
    releaseRequest = resolve
  })
  const post = vi.spyOn(api, 'post').mockImplementation(async () => {
    await pendingRequest
    return {
      data: {
        success: true,
        data: {
          operation_id: 'saved',
          before: '-0.002',
          after: '0',
          delta: '0.002',
          currency: 'USD',
          cache_refresh_pending: false,
        },
      },
    }
  })
  const { success } = renderAdjustment()
  await userEvent.click(screen.getByRole('button', { name: 'Override' }))
  await userEvent.type(screen.getByLabelText('Amount (USD)'), '0')
  await userEvent.type(
    screen.getByLabelText('Adjustment reason'),
    'Reset the wallet'
  )
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Confirm' })).toBeEnabled()
  )
  await userEvent.dblClick(screen.getByRole('button', { name: 'Confirm' }))
  expect(post).toHaveBeenCalledOnce()
  expect(
    screen.getByRole('button', { name: 'Retry adjustment' })
  ).toBeDisabled()
  releaseRequest()
  await waitFor(() => expect(success).toHaveBeenCalledOnce())
})
