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
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterAll, afterEach, beforeAll, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { sumCompensationAmounts } from '../amounts'
import { CompensationClaimFlow } from '../claim-flow'
import { CompensationPage } from '../index'
import { ManualCompensation } from '../manual'
import { CompensationReceipt } from '../receipt'
import { CompensationRecords } from '../records'
import { RecordTable, RequestTable } from '../request-table'
import { SourceDetails } from '../source-details'
import {
  candidate,
  record,
  renderCompensation,
  rule,
  summary,
  source,
} from './fixtures'

const clients: { clear: () => void }[] = []
const getAnimationsDescriptor = Object.getOwnPropertyDescriptor(
  Element.prototype,
  'getAnimations'
)
beforeAll(() => {
  Object.defineProperty(Element.prototype, 'getAnimations', {
    configurable: true,
    value: () => [],
  })
})
afterAll(() => {
  if (getAnimationsDescriptor) {
    Object.defineProperty(
      Element.prototype,
      'getAnimations',
      getAnimationsDescriptor
    )
  } else {
    Reflect.deleteProperty(Element.prototype, 'getAnimations')
  }
})
afterEach(() => {
  clients.forEach((client) => client.clear())
  clients.length = 0
  vi.restoreAllMocks()
  sessionStorage.clear()
  useAuthStore.getState().auth.reset()
})
function flow(admin = false) {
  useAuthStore
    .getState()
    .auth.setUser({ id: 2, username: 'test-user', role: admin ? 100 : 1 })
  const rendered = renderCompensation(
    <CompensationClaimFlow
      admin={admin}
      fundingIDs={[11]}
      onPreviewClosed={vi.fn()}
    />
  )
  clients.push(rendered.client)
  return rendered.view
}
const preview = {
  items: [candidate],
  fingerprint: 'original-fees-and-rule',
  rule,
  previewed_at: 1798333200,
}

it('a lost response can be checked after reopening and retries the original input without issuing another operation', async () => {
  let releasePreview: () => void = () => undefined
  const previewReady = new Promise<void>((resolve) => {
    releasePreview = resolve
  })
  let releaseClaim: () => void = () => undefined
  const claimReady = new Promise<void>((resolve) => {
    releaseClaim = resolve
  })
  let interrupted = true
  const post = vi.spyOn(api, 'post').mockImplementation(async (url) => {
    if (String(url).endsWith('/preview')) {
      await previewReady
      return { data: { success: true, data: preview } }
    }
    if (interrupted) {
      interrupted = false
      await claimReady
      throw new Error('Connection interrupted')
    }
    return {
      data: {
        success: true,
        data: { items: [record], operation_key: 'saved' },
      },
    }
  })
  const user = userEvent.setup()
  const first = flow()
  await user.click(
    screen.getByRole('button', { name: 'Claim all compensation' })
  )
  expect(
    screen.getByRole('button', { name: 'Checking compensation amounts...' })
  ).toBeDisabled()
  releasePreview()
  const dialog = await screen.findByRole('alertdialog')
  await user.click(
    within(dialog).getByRole('button', { name: 'Confirm claim' })
  )
  expect(
    screen.getByText('Returning your compensation. Please wait...')
  ).toBeVisible()
  expect(
    screen.queryByText(
      'Your credit status is not confirmed yet. Check the result before trying again.'
    )
  ).not.toBeInTheDocument()
  releaseClaim()
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Retry claim' })).toBeEnabled()
  )
  expect(
    screen.getByText(
      'Your credit status is not confirmed yet. Check the result before trying again.'
    )
  ).toBeVisible()
  const original = post.mock.calls.find(([url]) =>
    String(url).endsWith('/claim')
  )?.[1]
  expect(original).toEqual({
    operation_key: expect.any(String),
    funding_ids: [11],
    fingerprint: preview.fingerprint,
  })
  first.unmount()
  let releaseLookup: () => void = () => undefined
  const lookupReady = new Promise<void>((resolve) => {
    releaseLookup = resolve
  })
  vi.spyOn(api, 'get').mockImplementation(async () => {
    await lookupReady
    return {
      data: {
        success: false,
        code: 'COMPENSATION_REJECTED',
        message: 'Operation not found',
      },
    }
  })
  flow()
  await user.click(screen.getByRole('button', { name: 'Check credit status' }))
  expect(screen.getByText('Checking your credit status...')).toBeVisible()
  releaseLookup()
  await waitFor(() => expect(api.get).toHaveBeenCalled())
  expect(
    screen.getByRole('button', { name: 'Claim all compensation' })
  ).toBeDisabled()
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Retry claim' })).toBeEnabled()
  )
  await user.click(screen.getByRole('button', { name: 'Retry claim' }))
  await screen.findByRole('dialog', { name: 'Compensation credited' })
  const calls = post.mock.calls.filter(([url]) =>
    String(url).endsWith('/claim')
  )
  expect(calls).toHaveLength(2)
  expect(calls[1][1]).toEqual(original)
  expect(sessionStorage.length).toBe(0)
  expect(
    screen.getByText('1 requests have been credited to your account.')
  ).toBeVisible()
  expect(screen.getByRole('link', { name: 'Go to wallet' })).toHaveAttribute(
    'href',
    '/wallet'
  )
})
it('manual confirmation supplies the fixed empty-response reason without requiring input and submits the previewed request IDs once', async () => {
  const post = vi.spyOn(api, 'post').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: String(url).endsWith('/preview')
        ? preview
        : {
            items: [{ ...record, method: 'manual' }],
            operation_key: 'saved',
          },
    },
  }))
  const user = userEvent.setup()
  flow(true)
  await user.click(screen.getByRole('button', { name: 'Preview compensation' }))
  const dialog = await screen.findByRole('alertdialog')
  const confirm = within(dialog).getByRole('button', {
    name: 'Confirm compensation',
  })
  expect(confirm).toBeEnabled()
  expect(within(dialog).queryByRole('textbox')).not.toBeInTheDocument()
  expect(
    within(dialog).getByText(/Manual empty-response compensation/)
  ).toBeVisible()
  expect(within(dialog).getAllByText(/Estimated expiry:/)).toHaveLength(2)
  expect(within(dialog).queryByText(/UTC\+08:00/)).not.toBeInTheDocument()
  await user.dblClick(confirm)
  await screen.findByRole('dialog', { name: 'Compensation credited' })
  const calls = post.mock.calls.filter(([url]) =>
    String(url).endsWith('/claim')
  )
  expect(calls).toHaveLength(1)
  expect(calls[0][1]).toEqual({
    operation_key: expect.any(String),
    funding_ids: [11],
    fingerprint: preview.fingerprint,
    reason: 'Manual empty-response compensation',
  })
  expect(calls[0][1]).not.toHaveProperty('amount')
})
it('a confirmed claim rejection returns to preview and never displays credited funds', async () => {
  vi.spyOn(api, 'post').mockImplementation(async (url) => ({
    data: String(url).endsWith('/preview')
      ? { success: true, data: preview }
      : {
          success: false,
          code: 'COMPENSATION_REJECTED',
          message: 'Fees changed, preview again',
        },
  }))
  const user = userEvent.setup()
  flow()
  await user.click(
    screen.getByRole('button', { name: 'Claim all compensation' })
  )
  await user.click(
    within(await screen.findByRole('alertdialog')).getByRole('button', {
      name: 'Confirm claim',
    })
  )
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: 'Claim all compensation' })
    ).toBeEnabled()
  )
  expect(
    screen.queryByRole('dialog', { name: 'Compensation credited' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Retry claim' })
  ).not.toBeInTheDocument()
  expect(sessionStorage.length).toBe(0)
})
it('manual request search defaults to no date bounds and accepts a registered-email keyword', async () => {
  const get = vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: { items: [candidate], total: 1, page: 1, page_size: 20 },
    },
  })
  const user = userEvent.setup()
  const { client } = renderCompensation(
    <ManualCompensation models={['gemini-a']} />
  )
  clients.push(client)
  await screen.findByText(candidate.request_id)
  expect(get).toHaveBeenCalledWith('/api/compensation/admin/requests', {
    params: {
      keyword: '',
      model: '',
      starts_at: 0,
      ends_at: 0,
      page: 1,
      page_size: 20,
    },
  })
  await user.type(screen.getByLabelText('Search requests'), 'test@example.com')
  await waitFor(() =>
    expect(get).toHaveBeenLastCalledWith(
      '/api/compensation/admin/requests',
      expect.objectContaining({
        params: expect.objectContaining({
          keyword: 'test@example.com',
          starts_at: 0,
          ends_at: 0,
        }),
      })
    )
  )
})
it('manual batch preview stays beside selection controls above the table and clearing selection disables it', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: { items: [candidate], total: 1, page: 1, page_size: 20 },
    },
  })
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true, data: preview } })
  const user = userEvent.setup()
  const { client } = renderCompensation(
    <ManualCompensation models={[candidate.model]} />
  )
  clients.push(client)
  const table = await screen.findByRole('table')
  const toolbar = screen.getByRole('group', { name: 'Manual compensation' })
  const button = within(toolbar).getByRole('button', {
    name: 'Preview compensation',
  })
  expect(button).toBeDisabled()
  expect(
    toolbar.compareDocumentPosition(table) & Node.DOCUMENT_POSITION_FOLLOWING
  ).toBeTruthy()
  await user.click(
    within(toolbar).getByRole('button', { name: 'Select this page' })
  )
  expect(within(toolbar).getByText('1 requests selected')).toBeVisible()
  expect(button).toBeEnabled()
  await user.click(button)
  await screen.findByRole('alertdialog', { name: 'Confirm compensation' })
  expect(post).toHaveBeenCalledWith('/api/compensation/admin/preview', {
    funding_ids: [11],
  })
  await user.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(button).toBeDisabled()
  expect(within(toolbar).getByText('0 requests selected')).toBeVisible()
})

it('manual recovery controls remain available above a loading request list and preserve the original pending operation', () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 2, username: 'test-admin', role: 100 })
  const pending = {
    operation_key: 'existing-manual-operation',
    funding_ids: [11],
    fingerprint: preview.fingerprint,
    reason: 'Manual empty-response compensation',
  }
  sessionStorage.setItem(
    'compensation-pending:2:admin',
    JSON.stringify(pending)
  )
  vi.spyOn(api, 'get').mockImplementation(() => new Promise(() => {}))
  const { client } = renderCompensation(<ManualCompensation models={[]} />)
  clients.push(client)
  const toolbar = screen.getByRole('group', { name: 'Manual compensation' })
  expect(
    within(toolbar).getByRole('button', { name: 'Check compensation result' })
  ).toBeEnabled()
  expect(
    within(toolbar).getByRole('button', { name: 'Retry same compensation' })
  ).toBeEnabled()
  expect(
    within(toolbar).getByRole('button', { name: 'Preview compensation' })
  ).toBeDisabled()
  expect(
    JSON.parse(sessionStorage.getItem('compensation-pending:2:admin') ?? 'null')
  ).toEqual(pending)
})

it.each([false, true])(
  'record list displays user ID and compensation method only for administrators (admin=%s)',
  async (admin) => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: {
          items: [
            record,
            {
              ...record,
              id: 6,
              funding_id: 12,
              request_id: 'manual-request',
              method: 'manual',
            },
          ],
          total: 2,
          page: 1,
          page_size: 20,
        },
      },
    })
    const { client } = renderCompensation(<CompensationRecords admin={admin} />)
    clients.push(client)
    const table = await screen.findByRole('table')
    if (admin) {
      expect(
        within(table).getByRole('columnheader', { name: 'Method' })
      ).toBeVisible()
      expect(within(table).getAllByText('User ID 2')).toHaveLength(2)
      expect(within(table).getByText('Self-service claim')).toBeVisible()
      expect(
        within(table).getByText('Administrator compensation')
      ).toBeVisible()
    } else {
      expect(
        within(table).queryByRole('columnheader', { name: 'Method' })
      ).not.toBeInTheDocument()
      expect(within(table).queryByText(/User ID/)).not.toBeInTheDocument()
      expect(
        within(table).queryByText('Self-service claim')
      ).not.toBeInTheDocument()
      expect(
        within(table).queryByText('Administrator compensation')
      ).not.toBeInTheDocument()
    }
    expect(within(table).getAllByRole('row')).toHaveLength(3)
    expect(
      within(table).getAllByRole('button', { name: 'Copy request ID' })
    ).toHaveLength(2)
    expect(
      within(table).getByRole('columnheader', { name: 'Total compensation' })
    ).toBeVisible()
    expect(
      within(table).getByRole('columnheader', { name: 'Paid compensation' })
    ).toBeVisible()
    expect(
      within(table).getByRole('columnheader', { name: 'Gift compensation' })
    ).toBeVisible()
  }
)

it.each([
  candidate.email,
  '',
  'very-long-registration-address-for-compensation-testing@example.invalid',
])(
  'the user cell hides account fields until the username is opened and does not select or preview the request (email=%s)',
  async (email) => {
    const selection = vi.fn()
    const previewRequest = vi.fn()
    const { client } = renderCompensation(
      <RequestTable
        admin
        items={[{ ...candidate, email }]}
        selected={[]}
        onSelection={selection}
        onPreview={previewRequest}
      />
    )
    clients.push(client)
    const user = userEvent.setup()
    if (email) expect(screen.queryByText(email)).not.toBeInTheDocument()
    expect(
      screen.queryByText(`ID ${candidate.user_id}`)
    ).not.toBeInTheDocument()
    const trigger = screen.getByRole('button', {
      name: candidate.username,
    })
    trigger.focus()
    await user.keyboard('{Enter}')
    const popup = await screen.findByRole('dialog', { name: 'User' })
    expect(within(popup).getByText('Username')).toBeVisible()
    expect(within(popup).getByText(candidate.username)).toBeVisible()
    expect(within(popup).getByText('User ID')).toBeVisible()
    expect(within(popup).getByText(String(candidate.user_id))).toBeVisible()
    expect(within(popup).getByText('Email')).toBeVisible()
    expect(within(popup).getByText(email || '—')).toBeVisible()
    expect(selection).not.toHaveBeenCalled()
    expect(previewRequest).not.toHaveBeenCalled()
    await user.keyboard('{Escape}')
    await waitFor(() => expect(trigger).toHaveFocus())
  }
)

it.each([
  ['mixed', '0.08', '0.04'],
  ['paid-only', '0.12', '0'],
  ['gift-only', '0', '0.12'],
])(
  'a %s compensation record shows separate total, paid and gift columns without splitting the original request',
  (_case, paid, gift) => {
    const { client } = renderCompensation(
      <RecordTable
        items={[
          {
            ...record,
            paid_money: { ...record.paid_money, amount: paid },
            gift_money: { ...record.gift_money, amount: gift },
          },
        ]}
        onDetails={vi.fn()}
      />
    )
    clients.push(client)
    expect(screen.getAllByRole('row')).toHaveLength(2)
    expect(screen.getAllByText(candidate.request_id)).toHaveLength(1)
    const headers = screen
      .getAllByRole('columnheader')
      .map((header) => header.textContent)
    const cells = within(screen.getAllByRole('row')[1]).getAllByRole('cell')
    expect(cells[headers.indexOf('Total compensation')]).toHaveTextContent(
      '$0.12'
    )
    expect(cells[headers.indexOf('Paid compensation')]).toHaveTextContent(
      `$${paid}`
    )
    expect(cells[headers.indexOf('Gift compensation')]).toHaveTextContent(
      `$${gift}`
    )
  }
)
it.each(['records', 'requests'])(
  'the %s table shortens a long request ID, copies its complete value and reveals it by keyboard',
  async (table) => {
    const requestID = '202612260732280001-request-identifier-abcdef'
    const user = userEvent.setup()
    const copy = vi.spyOn(navigator.clipboard, 'writeText')
    const rendered = renderCompensation(
      table === 'records' ? (
        <RecordTable
          items={[{ ...record, request_id: requestID }]}
          onDetails={vi.fn()}
        />
      ) : (
        <RequestTable items={[{ ...candidate, request_id: requestID }]} />
      )
    )
    clients.push(rendered.client)
    expect(screen.queryByText(requestID)).not.toBeInTheDocument()
    const trigger = screen.getByRole('button', { name: '20261226…abcdef' })
    expect(trigger).toHaveAttribute('aria-expanded', 'false')
    await user.click(screen.getByRole('button', { name: 'Copy request ID' }))
    expect(copy).toHaveBeenCalledWith(requestID)
    expect(screen.getByRole('button', { name: 'Copied' })).toBeVisible()
    trigger.focus()
    await user.keyboard('{Enter}')
    expect(trigger).toHaveAttribute('aria-expanded', 'true')
    expect(await screen.findByText(requestID)).toBeVisible()
    await user.keyboard('{Escape}')
    await waitFor(() =>
      expect(trigger).toHaveAttribute('aria-expanded', 'false')
    )
    expect(trigger).toHaveFocus()
  }
)
it('the combined available tab shows limited-only requests immediately and keeps currencies separate', async () => {
  const limited = { ...candidate, category: 'limited' as const }
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        items: [
          limited,
          {
            ...limited,
            funding_id: 13,
            request_id: 'req-cny-13',
            paid_quota: limited.total_quota,
            gift_quota: 0,
            original_money: { amount: '2', currency: 'CNY' },
            returned_money: { amount: '0', currency: 'CNY' },
            sources: [
              {
                ...source,
                original_gift_id: 0,
                quota: limited.total_quota,
                money: { amount: '2', currency: 'CNY' },
              },
            ],
            money: { amount: '2', currency: 'CNY' },
            paid_money: { amount: '2', currency: 'CNY' },
            gift_money: { amount: '0', currency: 'CNY' },
          },
        ],
        models: [limited.model],
        rule,
        omitted: 0,
        summary: [
          { ...summary[0], category: 'limited' },
          {
            ...summary[0],
            category: 'limited',
            money: { amount: '2', currency: 'CNY' },
            paid_money: { amount: '2', currency: 'CNY' },
            gift_money: { amount: '0', currency: 'CNY' },
          },
        ],
      },
    },
  })
  const { client } = renderCompensation(<CompensationPage />)
  clients.push(client)
  const user = userEvent.setup()
  await user.click(
    await screen.findByRole('button', { name: 'View claimable requests' })
  )
  expect(await screen.findByText(candidate.request_id)).toBeVisible()
  expect(
    screen.getByRole('tab', { name: 'Available compensation' })
  ).toHaveAttribute('aria-selected', 'true')
  expect(
    screen.queryByRole('tab', { name: 'Other models' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('tab', { name: 'Unlimited models' })
  ).not.toBeInTheDocument()
  expect(
    screen.getByRole('button', { name: 'Claim all compensation' })
  ).toBeEnabled()
  expect(screen.getAllByText('$0.12')[0]).toBeVisible()
  expect(screen.getAllByText('¥2')[0]).toBeVisible()
})
it('one claim-all action previews both model categories together and preserves tiny amounts in the combined total', async () => {
  const limited = {
    ...candidate,
    funding_id: 12,
    request_id: 'req-limited-12',
    category: 'limited' as const,
    money: { amount: '0.000000000001', currency: 'USD' },
    paid_money: { amount: '0.000000000001', currency: 'USD' },
    gift_money: { amount: '0', currency: 'USD' },
    sources: [
      {
        ...source,
        original_gift_id: 0,
        money: { amount: '0.000000000001', currency: 'USD' },
      },
    ],
  }
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        items: [candidate, limited],
        models: [candidate.model],
        rule,
        omitted: 0,
        summary: [
          ...summary,
          {
            ...summary[0],
            category: 'limited',
            money: limited.money,
            paid_money: limited.paid_money,
            gift_money: limited.gift_money,
          },
        ],
      },
    },
  })
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: true,
      data: { ...preview, items: [candidate, limited] },
    },
  })
  const user = userEvent.setup()
  const { client } = renderCompensation(<CompensationPage />)
  clients.push(client)
  await screen.findByText('2 requests ready to claim')
  await user.click(
    screen.getByRole('button', { name: 'Claim all compensation' })
  )
  const dialog = await screen.findByRole('alertdialog')
  expect(post).toHaveBeenCalledWith('/api/compensation/self/preview', {
    funding_ids: [11, 12],
  })
  expect(within(dialog).getByText('$0.120000000001')).toBeVisible()
  const details = within(dialog).getByRole('button', {
    name: 'View request details',
  })
  expect(details).toHaveAttribute('aria-expanded', 'false')
  await user.click(details)
  expect(details).toHaveAttribute('aria-expanded', 'true')
  expect(within(dialog).getByText(new RegExp(limited.request_id))).toBeVisible()
})
it('an expired gift warning remains visible before expanding request details and a successful claim offers wallet and record destinations', async () => {
  const expiredCandidate = {
    ...candidate,
    sources: candidate.sources.map((item) => ({
      ...item,
      expired: item.original_gift_id > 0,
    })),
  }
  const expiredRecord = {
    ...record,
    gift_validity: 'preserve_expiry',
    sources: record.sources.map((item) => ({
      ...item,
      expired: item.original_gift_id > 0,
    })),
  }
  vi.spyOn(api, 'post').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: String(url).endsWith('/preview')
        ? {
            ...preview,
            items: [expiredCandidate],
            rule: { ...rule, gift_validity: 'preserve_expiry' },
          }
        : { items: [expiredRecord], operation_key: 'saved' },
    },
  }))
  const user = userEvent.setup()
  const { client, router } = renderCompensation(
    <CompensationClaimFlow
      fundingIDs={[11]}
      onPreviewClosed={vi.fn()}
      onShowRecords={vi.fn()}
    />
  )
  clients.push(client)
  await user.click(
    screen.getByRole('button', { name: 'Claim all compensation' })
  )
  const dialog = await screen.findByRole('alertdialog')
  expect(
    within(dialog).getByText(
      'Expired gift credits: $0.04. This portion remains expired and cannot be used.'
    )
  ).toBeVisible()
  expect(within(dialog).getAllByText('$0.08')).toHaveLength(2)
  expect(within(dialog).getByText('$0')).toBeVisible()
  expect(
    within(dialog).getByRole('button', { name: 'View request details' })
  ).toHaveAttribute('aria-expanded', 'false')
  await user.click(
    within(dialog).getByRole('button', { name: 'Confirm claim' })
  )
  const result = await screen.findByRole('dialog', {
    name: 'Compensation credited',
  })
  const wallet = within(result).getByRole('link', { name: 'Go to wallet' })
  expect(wallet).toHaveAttribute('href', '/wallet')
  expect(
    within(result).getByRole('button', { name: 'View compensation records' })
  ).toBeVisible()
  await user.click(wallet)
  await waitFor(() => expect(router.history.location.pathname).toBe('/wallet'))
})

it('a manual start-only filter is accepted, while an end before it prevents requests and selection', async () => {
  const get = vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: { items: [candidate], total: 1, page: 1, page_size: 20 },
    },
  })
  const user = userEvent.setup()
  const { client } = renderCompensation(
    <ManualCompensation models={['gemini-a']} />
  )
  clients.push(client)
  await screen.findByText(candidate.request_id)
  await user.click(screen.getByRole('button', { name: 'From' }))
  await user.click(screen.getByText('20', { selector: 'button' }))
  await user.click(screen.getByRole('button', { name: 'Done' }))
  await waitFor(() =>
    expect(get).toHaveBeenLastCalledWith(
      '/api/compensation/admin/requests',
      expect.objectContaining({
        params: expect.objectContaining({
          starts_at: expect.any(Number),
          ends_at: 0,
        }),
      })
    )
  )
  expect(
    (get.mock.calls.at(-1)?.[1]?.params as { starts_at: number } | undefined)
      ?.starts_at
  ).toBeGreaterThan(0)
  const calls = get.mock.calls.length
  await user.click(screen.getByRole('button', { name: 'Until (exclusive)' }))
  await user.click(screen.getByText('19', { selector: 'button' }))
  await user.click(screen.getByRole('button', { name: 'Done' }))
  expect(screen.getByRole('alert')).toHaveTextContent(
    'End date must be after start date'
  )
  expect(
    screen.getByRole('button', { name: 'Until (exclusive)' })
  ).toHaveAttribute('aria-invalid', 'true')
  expect(screen.queryByText(candidate.request_id)).not.toBeInTheDocument()
  expect(
    screen.getByRole('button', { name: 'Preview compensation' })
  ).toBeDisabled()
  expect(get).toHaveBeenCalledTimes(calls)
})
it('gift details preserve exact seconds, distinguish expired returned funds and keep permanent gifts permanent', () => {
  const { client, view } = renderCompensation(
    <SourceDetails
      validity='preserve_expiry'
      sources={[
        {
          ...source,
          expired: true,
          remaining_seconds: 6,
          new_expires_at: 1798340406,
        },
      ]}
    />
  )
  clients.push(client)
  expect(screen.getByText('Preserve original expiry')).toBeVisible()
  expect(
    screen.getByText('This returned gift is expired and cannot be used.')
  ).toBeVisible()
  expect(
    screen.getByText(/Remaining validity at consumption: 6 seconds/)
  ).toBeVisible()
  expect(screen.getByText(/Actual expiry:.*:06/)).toBeVisible()
  expect(screen.queryByText(/UTC\+08:00/)).not.toBeInTheDocument()
  view.unmount()
  const permanent = renderCompensation(
    <SourceDetails
      validity='restore_remaining'
      sources={[{ ...source, original_expires_at: 0, new_expires_at: 0 }]}
    />
  )
  clients.push(permanent.client)
  expect(screen.getByText('Never expires')).toBeVisible()
  expect(screen.queryByText(/^Actual expiry:/)).not.toBeInTheDocument()
})

it('a user receipt with many gift sources shows amounts without validity groups or durations', () => {
  const manyGifts = {
    ...candidate,
    sources: Array.from({ length: 115 }, (_, index) => ({
      ...source,
      debit_id: index + 100,
      remaining_seconds: 597940 + index,
    })),
  }
  const { client } = renderCompensation(
    <CompensationReceipt items={[manyGifts]} />
  )
  clients.push(client)
  expect(screen.getByText('Usable gift credits')).toBeVisible()
  expect(
    screen.queryByRole('button', { name: /Returned gift validity/ })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByText(/seconds|Expires at|after credit/)
  ).not.toBeInTheDocument()
  expect(screen.queryByRole('list')).not.toBeInTheDocument()
})

it('user receipt request details keep long IDs compact and allow viewing and copying the complete ID', async () => {
  const requestID = '202612260000000000000000000000000000abcdef'
  const user = userEvent.setup()
  const copy = vi.spyOn(navigator.clipboard, 'writeText').mockResolvedValue()
  const { client } = renderCompensation(
    <CompensationReceipt items={[{ ...candidate, request_id: requestID }]} />
  )
  clients.push(client)
  const details = screen.getByRole('button', { name: 'View request details' })
  expect(details).toHaveAttribute('aria-expanded', 'false')
  await user.click(details)
  const region = screen.getByRole('region', { name: 'Request details' })
  expect(within(region).getByText(candidate.model)).toBeVisible()
  expect(within(region).queryByText(requestID)).not.toBeInTheDocument()
  await user.click(
    within(region).getByRole('button', { name: 'Copy request ID' })
  )
  expect(copy).toHaveBeenCalledWith(requestID)
  const trigger = within(region).getByRole('button', {
    name: '20261226…abcdef',
  })
  trigger.focus()
  await user.keyboard('{Enter}')
  expect(await screen.findByText(requestID)).toBeVisible()
  await user.keyboard('{Escape}')
  await waitFor(() => expect(trigger).toHaveFocus())
})

it('paid-only receipts omit gift validity and user request details show amounts without source policy or expiry', async () => {
  const { client, view } = renderCompensation(
    <CompensationReceipt items={[candidate]} />
  )
  clients.push(client)
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'View request details' }))
  expect(screen.getByText(new RegExp(candidate.request_id))).toBeVisible()
  expect(
    screen.queryByText(
      /Gift source #|Remaining validity at consumption|Estimated expiry|Restore remaining validity/
    )
  ).not.toBeInTheDocument()
  view.unmount()
  const paidOnly = renderCompensation(
    <CompensationReceipt
      items={[
        {
          ...candidate,
          sources: candidate.sources.filter((item) => !item.original_gift_id),
        },
      ]}
    />
  )
  clients.push(paidOnly.client)
  expect(
    screen.queryByRole('button', { name: /Returned gift validity/ })
  ).not.toBeInTheDocument()
})

it.each([false, true])(
  'record details show gift expiry only in the administrator view (admin=%s)',
  async (admin) => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: { items: [record], total: 1, page: 1, page_size: 20 },
      },
    })
    const { client } = renderCompensation(<CompensationRecords admin={admin} />)
    clients.push(client)
    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: 'Details' }))
    const dialog = await screen.findByRole('dialog', {
      name: 'Compensation details',
    })
    if (admin) {
      expect(within(dialog).getAllByText(/Actual expiry:/)).toHaveLength(2)
      expect(within(dialog).queryByText(/UTC\+08:00/)).not.toBeInTheDocument()
    } else {
      expect(within(dialog).getByText('$0.12')).toBeVisible()
      expect(within(dialog).getByText('$0.08')).toBeVisible()
      expect(within(dialog).getByText('$0.04')).toBeVisible()
      expect(
        within(dialog).queryByText(
          /Gift source #|Remaining validity at consumption|Actual expiry|Restore remaining validity/
        )
      ).not.toBeInTheDocument()
    }
  }
)

it('CNY receipts show the currency symbol without a redundant code', () => {
  const cny = (amount: string) => ({ amount, currency: 'CNY' })
  const { client } = renderCompensation(
    <CompensationReceipt
      items={[
        {
          ...candidate,
          money: cny('2.8'),
          paid_money: cny('2.76'),
          gift_money: cny('0.04'),
          sources: [],
        },
      ]}
    />
  )
  clients.push(client)
  expect(screen.getByText('¥2.8')).toBeVisible()
  expect(screen.queryByText(/CNY/)).not.toBeInTheDocument()
})

it('opening records from a successful claim selects the records tab and shows the credited request', async () => {
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: String(url).endsWith('/records')
        ? { items: [record], total: 1, page: 1, page_size: 20 }
        : {
            items: [candidate],
            models: [candidate.model],
            rule,
            omitted: 0,
            summary,
          },
    },
  }))
  vi.spyOn(api, 'post').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: String(url).endsWith('/preview')
        ? preview
        : { items: [record], operation_key: 'saved' },
    },
  }))
  const user = userEvent.setup()
  const { client } = renderCompensation(<CompensationPage />)
  clients.push(client)
  const claimButton = await screen.findByRole('button', {
    name: 'Claim all compensation',
  })
  await waitFor(() => expect(claimButton).toBeEnabled())
  await user.click(claimButton)
  await user.click(
    within(await screen.findByRole('alertdialog')).getByRole('button', {
      name: 'Confirm claim',
    })
  )
  const result = await screen.findByRole('dialog', {
    name: 'Compensation credited',
  })
  await user.click(
    within(result).getByRole('button', { name: 'View compensation records' })
  )
  expect(
    screen.getByRole('tab', { name: 'Compensation records' })
  ).toHaveAttribute('aria-selected', 'true')
  expect(await screen.findByText(candidate.request_id)).toBeVisible()
  expect(screen.queryByText('Self-service claim')).not.toBeInTheDocument()
})

it.each([
  [['0.1', '0.2'], '0.3'],
  [
    ['9007199254740991.123456789012', '0.000000000001'],
    '9007199254740991.123456789013',
  ],
  [['1.01', '-1.01'], '0'],
])(
  'display sums preserve exact decimal amounts for %j',
  (amounts, expected) => {
    expect(sumCompensationAmounts(amounts)).toBe(expected)
  }
)

it('more than 200 eligible requests show an explicit batch action and preview only the next 200', async () => {
  const items = Array.from({ length: 201 }, (_, index) => ({
    ...candidate,
    funding_id: 1000 + index,
    request_id: `req-batch-${index}`,
  }))
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: { items, models: [candidate.model], rule, omitted: 0, summary: [] },
    },
  })
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: { ...preview, items: items.slice(0, 200) } },
  })
  const user = userEvent.setup()
  const { client } = renderCompensation(<CompensationPage />)
  clients.push(client)
  const button = await screen.findByRole('button', {
    name: 'Claim next 200 requests',
  })
  expect(
    screen.getByText(
      'You have 201 eligible requests. Review and claim the next 200, then continue with the remaining requests.'
    )
  ).toBeVisible()
  await user.click(button)
  await screen.findByRole('alertdialog', { name: 'Confirm claim' })
  expect(post).toHaveBeenCalledWith('/api/compensation/self/preview', {
    funding_ids: Array.from({ length: 200 }, (_, index) => 1000 + index),
  })
})
