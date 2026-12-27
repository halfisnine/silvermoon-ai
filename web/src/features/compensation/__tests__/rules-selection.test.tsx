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
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { useState } from 'react'
import { I18nextProvider } from 'react-i18next'
import { afterEach, expect, it, vi } from 'vitest'

import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'

import { UnlimitedModelPicker, RequestModelPicker } from '../model-picker'
import { CompensationRules } from '../rules'
import { candidate, renderCompensation, rule, summary } from './fixtures'

afterEach(() => vi.restoreAllMocks())
function ModelSelection() {
  const [selected, setSelected] = useState(['claude-b'])
  return (
    <>
      <label htmlFor='compensation-models'>Unlimited models</label>
      <UnlimitedModelPicker
        models={['gemini-a', 'gemini-b', 'claude-b']}
        value={selected}
        onChange={setSelected}
      />
      <output aria-label='Selected models'>{selected.join(',')}</output>
    </>
  )
}
it('selecting and clearing search results preserves hidden model selections and clearing search restores all options', async () => {
  const user = userEvent.setup()
  render(<ModelSelection />)
  const input = screen.getByRole('combobox', {
    name: 'Models with unlimited compensation requests',
  })
  await user.type(input, 'gemini')
  await user.click(
    screen.getByRole('button', { name: 'Select search results' })
  )
  expect(screen.getByLabelText('Selected models')).toHaveTextContent(
    'claude-b,gemini-a,gemini-b'
  )
  await user.click(input)
  await user.clear(input)
  await user.type(input, 'gemini')
  await user.click(
    screen.getByRole('button', { name: 'Deselect search results' })
  )
  expect(screen.getByLabelText('Selected models')).toHaveTextContent(
    /^claude-b$/
  )
  await user.click(input)
  await user.clear(input)
  expect(screen.getByRole('option', { name: 'claude-b' })).toBeVisible()
  expect(screen.getByRole('button', { name: 'Select all' })).toBeEnabled()
})
it('a model search without matches explains the empty state and does not clear selected models', async () => {
  const user = userEvent.setup()
  render(<ModelSelection />)
  await user.type(screen.getByRole('combobox'), 'absent-model')
  expect(await screen.findByText('No matching items')).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Select search results' })
  ).toBeDisabled()
  expect(screen.getByLabelText('Selected models')).toHaveTextContent(
    /^claude-b$/
  )
})
it('the manual model selector supports searching and keyboard selection', async () => {
  const changed = vi.fn()
  const user = userEvent.setup()
  render(
    <>
      <label htmlFor='compensation-request-model'>Request model</label>
      <RequestModelPicker
        models={['gemini-a', 'claude-b']}
        value=''
        onChange={changed}
      />
    </>
  )
  await user.type(
    screen.getByRole('combobox', { name: 'Request model' }),
    'claude'
  )
  expect(await screen.findByRole('option', { name: 'claude-b' })).toBeVisible()
  expect(
    screen.queryByRole('option', { name: 'gemini-a' })
  ).not.toBeInTheDocument()
  await user.keyboard('{ArrowDown}{Enter}')
  expect(changed).toHaveBeenCalledWith('claude-b')
})
it('changing rules invalidates the preview even after restoring an old value, and saving requires a fresh read-only preview', async () => {
  const post = vi.spyOn(api, 'post').mockImplementation(async (_url, body) => ({
    data: {
      success: true,
      data: {
        rule: (body as { rule: typeof rule }).rule,
        models: ['gemini-a', 'claude-b'],
        items: [candidate],
        omitted: 0,
        summary,
      },
    },
  }))
  const put = vi.spyOn(api, 'put').mockResolvedValue({
    data: {
      success: true,
      data: { rule: { ...rule, revision: 2 }, models: [] },
    },
  })
  const user = userEvent.setup()
  const { client } = renderCompensation(
    <CompensationRules rule={rule} models={['gemini-a', 'claude-b']} />
  )
  expect(screen.getByLabelText('Returned gift validity')).toHaveValue(
    'restore_remaining'
  )
  expect(
    screen.getByRole('button', { name: 'Save compensation settings' })
  ).toBeDisabled()
  await user.click(
    screen.getByRole('button', { name: 'Preview current conditions' })
  )
  await screen.findByText('1 requests currently match these conditions.')
  expect(screen.getByText('1 users involved')).toBeVisible()
  expect(post).toHaveBeenCalledWith('/api/compensation/admin/rule/preview', {
    rule,
  })
  expect(put).not.toHaveBeenCalled()
  const threshold = screen.getByLabelText(
    'Maximum output tokens for compensation'
  )
  await user.clear(threshold)
  await user.type(threshold, '0')
  expect(
    screen.queryByText('1 requests currently match these conditions.')
  ).not.toBeInTheDocument()
  expect(
    screen.getByRole('button', { name: 'Save compensation settings' })
  ).toBeDisabled()
  await user.clear(threshold)
  await user.type(threshold, '1')
  expect(
    screen.getByRole('button', { name: 'Save compensation settings' })
  ).toBeDisabled()
  await user.click(
    screen.getByRole('button', { name: 'Preview current conditions' })
  )
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: 'Save compensation settings' })
    ).toBeEnabled()
  )
  await user.click(
    screen.getByRole('button', { name: 'Save compensation settings' })
  )
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith('/api/compensation/admin/rule', {
      rule,
      expected_revision: 1,
    })
  )
  expect(
    post.mock.calls.every(([url]) => String(url).endsWith('/rule/preview'))
  ).toBe(true)
  client.clear()
})

it('client_gone compensation defaults off for old rules and changing it requires a new preview before saving', async () => {
  const legacyRule = { ...rule }
  Reflect.deleteProperty(legacyRule, 'compensate_client_gone')
  const post = vi.spyOn(api, 'post').mockImplementation(async (_url, body) => ({
    data: {
      success: true,
      data: {
        rule: (body as { rule: typeof rule }).rule,
        models: [],
        items: [candidate],
        omitted: 0,
        summary,
      },
    },
  }))
  const put = vi.spyOn(api, 'put').mockImplementation(async (_url, body) => ({
    data: {
      success: true,
      data: {
        rule: { ...(body as { rule: typeof rule }).rule, revision: 2 },
        models: [],
      },
    },
  }))
  const user = userEvent.setup()
  const { client } = renderCompensation(
    <CompensationRules rule={legacyRule} models={[]} />
  )
  const toggle = screen.getByRole('switch', {
    name: 'Allow compensation for interrupted requests',
  })
  expect(toggle).not.toBeChecked()
  await user.click(
    screen.getByRole('button', { name: 'Preview current conditions' })
  )
  await screen.findByText('1 requests currently match these conditions.')
  expect(post).toHaveBeenLastCalledWith(
    '/api/compensation/admin/rule/preview',
    {
      rule: expect.objectContaining({
        compensate_client_gone: false,
        output_token_max: 1,
      }),
    }
  )
  await user.click(toggle)
  expect(
    screen.getByRole('button', { name: 'Save compensation settings' })
  ).toBeDisabled()
  expect(
    screen.queryByText('1 requests currently match these conditions.')
  ).not.toBeInTheDocument()
  await user.click(
    screen.getByRole('button', { name: 'Preview current conditions' })
  )
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: 'Save compensation settings' })
    ).toBeEnabled()
  )
  await user.click(
    screen.getByRole('button', { name: 'Save compensation settings' })
  )
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith('/api/compensation/admin/rule', {
      rule: expect.objectContaining({
        compensate_client_gone: true,
        output_token_max: 1,
      }),
      expected_revision: 1,
    })
  )
  expect(
    post.mock.calls.every(([url]) => String(url).endsWith('/rule/preview'))
  ).toBe(true)
  client.clear()
})

it('the interrupted-request switch uses real Chinese translations and follows language changes', async () => {
  const instance = createInstance()
  await instance.init({
    lng: 'zhCN',
    fallbackLng: 'en',
    resources: { en, zhCN: zh },
  })
  const { client } = renderCompensation(
    <I18nextProvider i18n={instance}>
      <CompensationRules rule={rule} models={[]} />
    </I18nextProvider>
  )
  expect(
    screen.getByRole('switch', { name: '允许补偿连接中断的请求' })
  ).toBeVisible()
  expect(
    screen.getByText(
      '标记为 client_gone 的请求，开启后仍须满足输出 token、时间和笔数等补偿条件；关闭后不可自助领取。管理员手动补偿不受影响。'
    )
  ).toBeVisible()
  await act(async () => {
    await instance.changeLanguage('en')
  })
  expect(
    screen.getByRole('switch', {
      name: 'Allow compensation for interrupted requests',
    })
  ).toBeVisible()
  client.clear()
})
