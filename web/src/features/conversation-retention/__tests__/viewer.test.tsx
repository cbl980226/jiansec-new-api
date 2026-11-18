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
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance, type i18n } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, expect, it, vi } from 'vitest'

import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'
import { getUserAvatarStyle } from '@/lib/avatar'
import { useAuthStore } from '@/stores/auth-store'

import { ConversationRetention } from '..'
import { RetentionSettings } from '../components/retention-settings'
import type { ConversationDetail } from '../types'

const basicRecord: ConversationDetail = {
  id: 1,
  request_id: 'request-1',
  user_id: 3,
  username: 'alice',
  token_id: 7,
  token_name: 'coding',
  created_at: 1788600600,
  model: 'gpt-test',
  tool: 'editor',
  session_id: '',
  conversation_key: '',
  protocol: 'chat',
  status_code: 200,
  stream: true,
  truncated: false,
  capture_error: '',
  input: [],
  output: [],
}

function mockRecordReads(record: ConversationDetail) {
  return vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url.endsWith('/models')) return { data: { success: true, data: [] } }
    if (url.endsWith(`/records/${record.id}`)) {
      return { data: { success: true, data: record } }
    }
    return {
      data: {
        success: true,
        data: {
          items: [
            { ...record, title: '', request_count: 1, models: [record.model] },
          ],
          total: 1,
        },
      },
    }
  })
}

afterEach(() => {
  cleanup()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

function renderViewer(role = 10, translations?: i18n, settings = false) {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'viewer', role })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const viewer = (
    <QueryClientProvider client={client}>
      {settings ? <RetentionSettings /> : <ConversationRetention />}
    </QueryClientProvider>
  )
  return render(
    translations ? (
      <I18nextProvider i18n={translations}>{viewer}</I18nextProvider>
    ) : (
      viewer
    )
  )
}

it('refuses ordinary users without requesting any conversation records', () => {
  const get = vi.spyOn(api, 'get')
  renderViewer(1)
  expect(screen.getByRole('alert')).toHaveTextContent(
    'Conversation retention is only available to administrators'
  )
  expect(get).not.toHaveBeenCalled()
})

it.each(['admin', 'alice'])(
  'shows the usage-log avatar color for conversations from %s',
  async (username) => {
    mockRecordReads({ ...basicRecord, username })
    renderViewer()

    const row = await screen.findByRole('row', { name: new RegExp(username) })
    expect(within(row).getByText('A')).toHaveStyle({
      backgroundColor: getUserAvatarStyle(username).backgroundColor,
      color: 'rgb(255, 255, 255)',
    })
  }
)

it('keeps a neutral placeholder when a conversation has no username', async () => {
  mockRecordReads({ ...basicRecord, username: '' })
  renderViewer()

  const cell = await screen.findByRole('cell', { name: '? —' })
  expect(within(cell).getByText('?')).not.toHaveStyle({
    backgroundColor: getUserAvatarStyle('').backgroundColor,
  })
})

it('truncates a long username and shows it in full on focus', async () => {
  const username = 'alice-with-a-long-username'
  mockRecordReads({ ...basicRecord, username })
  renderViewer()

  const label = await screen.findByText(username)
  const trigger = label.closest<HTMLElement>('[tabindex="0"]')
  expect(trigger).toHaveClass('truncate')
  act(() => trigger?.focus())
  expect(
    await screen.findByText(username, {
      selector: '[data-slot="tooltip-content"]',
    })
  ).toBeVisible()
})

it('opens a quiet record reader with collapsed metadata and expands saved content without truncation notices', async () => {
  const text = `${'retained '.repeat(400)}saved-tail`
  const record = {
    id: 1,
    request_id: 'request-1',
    user_id: 3,
    username: 'alice',
    token_id: 7,
    token_name: 'coding',
    created_at: 1788600600,
    model: 'gpt-test',
    tool: 'editor',
    session_id: '',
    conversation_key: '',
    protocol: 'chat',
    status_code: 200,
    stream: true,
    truncated: true,
    capture_error: '',
  }
  const get = mockRecordReads({
    ...record,
    purpose: 'title',
    input: [{ role: 'user', kind: 'text', text, truncated: true }],
    output: [],
  })
  renderViewer()
  const details = await screen.findByRole('button', { name: 'Details' })
  expect(screen.queryByText('chat')).not.toBeInTheDocument()
  expect(
    screen.getByRole('heading', { name: 'Conversation records' })
  ).toBeVisible()
  expect(
    screen.queryByRole('navigation', { name: 'breadcrumb' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByText(
      'Review requests and replies through the company API by user'
    )
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Retention settings' })
  ).not.toBeInTheDocument()
  expect(screen.queryByText('Retention status')).not.toBeInTheDocument()
  expect(screen.queryByText('Truncated')).not.toBeInTheDocument()
  expect(get).not.toHaveBeenCalledWith('/api/conversation-retention/records/1')
  await userEvent.click(details)
  const dialog = await screen.findByRole('dialog', {
    name: 'No text content',
  })
  expect(dialog).toHaveClass('w-full', 'sm:max-w-[920px]')
  expect(
    await within(dialog).findByText('saved-tail', { exact: false })
  ).toBeInTheDocument()
  expect(
    within(dialog).queryByText('Part of this request was not retained')
  ).not.toBeInTheDocument()
  expect(
    within(dialog).queryByText('Content truncated by the retention limit')
  ).not.toBeInTheDocument()
  expect(
    within(dialog).queryByText(
      'Only retained content is shown; omitted text cannot be restored'
    )
  ).not.toBeInTheDocument()
  const metadata = within(dialog).getByRole('button', {
    name: /Request information/,
  })
  expect(metadata).toHaveAttribute('aria-expanded', 'false')
  expect(within(dialog).queryByText('coding (ID: 7)')).not.toBeInTheDocument()
  await userEvent.click(metadata)
  expect(metadata).toHaveAttribute('aria-expanded', 'true')
  expect(within(dialog).getByText('coding (ID: 7)')).toBeVisible()
  expect(within(dialog).getByText('Ungrouped request')).toBeVisible()
  expect(within(dialog).getByText('Title generation')).toBeVisible()
  const expand = within(dialog).getByRole('button', { name: 'Show all' })
  expect(expand).toHaveAttribute('aria-expanded', 'false')
  const retainedText = within(dialog).getByText(/saved-tail/)
  expect(expand).toHaveAttribute('aria-controls', retainedText.id)
  expect(retainedText.parentElement).toHaveStyle({ maxHeight: '176px' })
  expect(retainedText.parentElement).toHaveClass('overflow-hidden')
  await userEvent.click(expand)
  expect(retainedText.parentElement?.style.maxHeight).toBe('')
  expect(
    within(dialog).getByRole('button', { name: 'Show less' })
  ).toHaveAttribute('aria-expanded', 'true')
  expect(
    within(dialog).queryByText('Content truncated by the retention limit')
  ).not.toBeInTheDocument()
  expect(
    within(dialog).queryByRole('button', { name: 'View session' })
  ).not.toBeInTheDocument()
  await userEvent.keyboard('{Escape}')
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
})

it('applies account, model, tool and time only when searching and resets pagination', async () => {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: url.endsWith('/models') ? ['gpt-test'] : { items: [], total: 50 },
    },
  }))
  renderViewer()
  expect(screen.queryByRole('button', { name: 'View' })).not.toBeInTheDocument()
  expect(
    screen
      .getByRole('button', { name: 'Reset' })
      .compareDocumentPosition(screen.getByRole('button', { name: 'Search' })) &
      Node.DOCUMENT_POSITION_FOLLOWING
  ).toBeTruthy()
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: 'Go to next page' })
    ).toBeEnabled()
  )
  await userEvent.click(screen.getByRole('button', { name: 'Go to next page' }))
  await waitFor(() =>
    expect(get).toHaveBeenCalledWith('/api/conversation-retention/records', {
      params: { p: 2, page_size: 20 },
    })
  )
  get.mockClear()
  fireEvent.change(screen.getByLabelText('User ID'), { target: { value: '3' } })
  fireEvent.change(screen.getByLabelText('Model'), {
    target: { value: 'gpt-test' },
  })
  fireEvent.change(screen.getByLabelText('Tool'), {
    target: { value: 'editor' },
  })
  await userEvent.click(screen.getByRole('button', { name: 'Date Range' }))
  fireEvent.change(screen.getByLabelText('Start Time'), {
    target: { value: '2026-09-01T12:00' },
  })
  await userEvent.click(screen.getByRole('button', { name: 'Confirm' }))
  expect(get).not.toHaveBeenCalledWith(
    '/api/conversation-retention/records',
    expect.anything()
  )
  await userEvent.click(screen.getByRole('button', { name: 'Search' }))
  await waitFor(() =>
    expect(get).toHaveBeenLastCalledWith(
      '/api/conversation-retention/records',
      {
        params: expect.objectContaining({
          p: 1,
          user_id: 3,
          model: 'gpt-test',
          tool: 'editor',
          start_timestamp: expect.any(Number),
        }),
      }
    )
  )
  await userEvent.click(screen.getByRole('button', { name: 'Reset' }))
  await waitFor(() =>
    expect(get).toHaveBeenLastCalledWith(
      '/api/conversation-retention/records',
      { params: { p: 1, page_size: 20 } }
    )
  )
})

it('formats saved assistant replies and switches back and forth to their exact source', async () => {
  const source = [
    '**Overview**',
    '',
    '1. First point',
    '   - Nested point',
    '',
    '```js',
    '  const value = 1',
    '  return value',
    '```',
    '',
  ].join('\n')
  // The formatted list and code block exceed the preview height, while the source fits.
  vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockImplementation(
    function (this: Element) {
      if (this.textContent === source) return 150
      if (this.querySelector('strong')?.textContent === 'Overview') return 220
      return 0
    }
  )
  mockRecordReads({
    ...basicRecord,
    input: [
      { role: 'user', kind: 'text', text: '**My question**', truncated: false },
    ],
    output: [
      { role: 'assistant', kind: 'text', text: source, truncated: false },
    ],
  })
  renderViewer()
  await userEvent.click(await screen.findByRole('button', { name: 'Details' }))

  const input = within(await screen.findByRole('region', { name: 'Input' }))
  const output = within(screen.getByRole('region', { name: 'Output' }))
  expect(input.getByText('**My question**')).toBeVisible()
  expect(output.getByRole('strong')).toHaveTextContent('Overview')
  const [ordered, nested] = output.getAllByRole('list')
  expect(ordered.tagName).toBe('OL')
  expect(ordered).toContainElement(nested)
  expect(within(nested).getByRole('listitem')).toHaveTextContent('Nested point')
  expect(output.getByRole('code').closest('pre')).toHaveTextContent(
    'const value = 1'
  )

  await userEvent.click(output.getByRole('button', { name: 'Show all' }))
  const toggle = output.getByRole('button', { name: 'View original text' })
  await userEvent.click(toggle)
  const original = output.getByText(/\*\*Overview\*\*/)
  expect(original.textContent).toBe(source)
  expect(toggle).toHaveAttribute('aria-controls', original.id)
  expect(output.queryByRole('list')).not.toBeInTheDocument()
  expect(
    output.getByRole('button', { name: 'View formatted text' })
  ).toHaveFocus()
  expect(output.queryByRole('button', { name: 'Show less' })).toBeNull()
  await userEvent.keyboard('{Enter}')
  expect(output.getByRole('strong')).toHaveTextContent('Overview')
  expect(output.getByRole('button', { name: 'Show less' })).toHaveAttribute(
    'aria-expanded',
    'true'
  )
})

it('shows neutral tool labels, expands multiline fragments, and never loads media originals', async () => {
  const record: ConversationDetail = {
    ...basicRecord,
    input: [
      {
        role: 'tool',
        kind: 'tool_result',
        name: 'shell',
        call_id: 'call-1',
        text: `${'saved line\n'.repeat(20)}tool-tail`,
        truncated: true,
      },
      {
        role: 'user',
        kind: 'media',
        text: 'https://example.com/private.png',
        truncated: false,
      },
    ],
    output: [
      {
        role: 'assistant',
        kind: 'tool_call',
        name: 'shell',
        call_id: 'call-2',
        text: '{"command":"ls"}',
        truncated: false,
      },
      {
        role: 'assistant',
        kind: 'text',
        text: '![Saved chart](https://example.com/chart.png)\n\n<img alt="Inline chart" src="https://example.com/inline.png">\n\n[Source document](https://example.com/report)',
        truncated: false,
      },
    ],
  }
  mockRecordReads(record)
  renderViewer()
  await userEvent.click(await screen.findByRole('button', { name: 'Details' }))
  const dialog = await screen.findByRole('dialog', {
    name: 'No text content',
  })
  await userEvent.click(
    await within(dialog).findByRole('button', { name: 'Show all' })
  )
  expect(within(dialog).getByText(/tool-tail/)).toBeVisible()
  expect(
    within(dialog).queryByText('Content truncated by the retention limit')
  ).not.toBeInTheDocument()
  expect(within(dialog).getByText('Tool call')).toBeVisible()
  expect(within(dialog).getByText('Tool result')).toBeVisible()
  expect(
    within(dialog).queryByText(/Running|Completed/)
  ).not.toBeInTheDocument()
  expect(
    within(dialog).getByText('Media originals are not stored or loaded')
  ).toBeVisible()
  expect(dialog.querySelector('img, video, audio, iframe')).toBeNull()
  expect(within(dialog).getByText('Saved chart')).toBeVisible()
  expect(within(dialog).getByText('Source document')).toBeVisible()
  expect(
    within(dialog).queryByRole('link', { name: 'Source document' })
  ).toBeNull()
})

it('keeps historical attribution and shows the current model only on current assistant output without inventing message times', async () => {
  const record: ConversationDetail = {
    ...basicRecord,
    input: [
      {
        role: 'user',
        kind: 'text',
        text: 'Original question',
        truncated: false,
      },
      {
        role: 'assistant',
        kind: 'text',
        name: 'earlier-model',
        text: 'Earlier answer',
        truncated: false,
      },
    ],
    output: [
      {
        role: 'assistant',
        kind: 'text',
        text: 'Current answer',
        truncated: false,
      },
    ],
  }
  mockRecordReads(record)
  renderViewer()
  await userEvent.click(await screen.findByRole('button', { name: 'Details' }))
  const dialog = await screen.findByRole('dialog', {
    name: 'No text content',
  })
  const input = await within(dialog).findByRole('region', { name: 'Input' })
  const output = within(dialog).getByRole('region', { name: 'Output' })
  expect(within(input).queryByText('gpt-test')).not.toBeInTheDocument()
  expect(within(input).getByText('earlier-model')).toBeVisible()
  expect(within(input).queryByText('alice')).not.toBeInTheDocument()
  expect(
    within(input).queryByText(/^\d{2}:\d{2}:\d{2}$/)
  ).not.toBeInTheDocument()
  expect(within(output).getByText('gpt-test')).toBeVisible()
  expect(
    within(output).queryByText(/^\d{2}:\d{2}:\d{2}$/)
  ).not.toBeInTheDocument()
})

it('folds only an exact complete history and keeps repeated new messages and truncated prefixes visible', async () => {
  const question = {
    role: 'user',
    kind: 'text' as const,
    text: 'Repeat this question',
    truncated: false,
  }
  const answer = {
    role: 'assistant',
    kind: 'text' as const,
    text: 'Prior answer',
    truncated: false,
  }
  const first: ConversationDetail = {
    ...basicRecord,
    session_id: 'session-1',
    conversation_key: 'key-1',
    input: [question],
    output: [answer],
  }
  const second = {
    ...first,
    id: 2,
    request_id: 'request-2',
    input: [question, answer, question],
    output: [],
  }
  const third = {
    ...first,
    id: 3,
    request_id: 'request-3',
    truncated: true,
    input: [{ ...question, truncated: true }, answer, question],
    output: [],
  }
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url.endsWith('/models')) return { data: { success: true, data: [] } }
    if (url.includes('/sessions/')) {
      return {
        data: {
          success: true,
          data: {
            items: [first, second, third],
            total: 3,
            p: 1,
            page_size: 20,
          },
        },
      }
    }
    if (url.endsWith('/records/1')) {
      return { data: { success: true, data: first } }
    }
    return {
      data: {
        success: true,
        data: {
          items: [
            { ...first, title: '', request_count: 3, models: [first.model] },
          ],
          total: 1,
        },
      },
    }
  })
  renderViewer()
  await userEvent.click(await screen.findByRole('button', { name: 'Details' }))
  const dialog = await screen.findByRole('dialog', {
    name: 'No text content',
  })
  await waitFor(() =>
    expect(get).toHaveBeenCalledWith(
      '/api/conversation-retention/sessions/key-1/records',
      { params: { p: 1, page_size: 20 } }
    )
  )
  const history = await within(dialog).findByRole('button', {
    name: 'Show repeated history',
  })
  expect(within(dialog).getAllByText('Repeat this question')).toHaveLength(4)
  expect(
    within(dialog).queryByText('Content truncated by the retention limit')
  ).not.toBeInTheDocument()
  await userEvent.click(history)
  expect(within(dialog).getAllByText('Repeat this question')).toHaveLength(5)
  expect(
    within(dialog).queryByRole('button', { name: 'View session' })
  ).not.toBeInTheDocument()
})

it('lets an administrator change the 90-day policy and confirm a cutoff cleanup with visible results', async () => {
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url.endsWith('/models')) return { data: { success: true, data: [] } }
    if (url.endsWith('/settings')) {
      return { data: { success: true, data: { retention_days: 90 } } }
    }
    if (url.includes('/cleanup/')) {
      return {
        data: {
          success: true,
          data: {
            task_id: 'cleanup-1',
            status: 'succeeded',
            state: { total: 2, processed: 2, progress: 100 },
            result: { deleted_count: 2 },
          },
        },
      }
    }
    return { data: { success: true, data: { items: [], total: 0 } } }
  })
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: { task_id: 'cleanup-1' } },
  })
  const { container: dialog } = renderViewer(10, undefined, true)
  const days = await within(dialog).findByRole('spinbutton', {
    name: 'Retention days',
  })
  expect(days).toHaveValue(90)
  fireEvent.change(days, { target: { value: '30' } })
  await userEvent.click(
    within(dialog).getByRole('button', { name: 'Save settings' })
  )
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith('/api/conversation-retention/settings', {
      retention_days: 30,
    })
  )
  await userEvent.click(
    within(dialog).getByRole('button', { name: 'Clean records' })
  )
  const confirm = await screen.findByRole('alertdialog', {
    name: 'Confirm conversation cleanup',
  })
  expect(post).not.toHaveBeenCalled()
  await userEvent.click(within(confirm).getByRole('button', { name: 'Delete' }))
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith('/api/conversation-retention/cleanup', {
      before_timestamp: expect.any(Number),
    })
  )
  expect(
    await within(dialog).findByText('Conversation cleanup finished')
  ).toBeVisible()
  expect(within(dialog).getByText('2 records deleted')).toBeVisible()
})

it('shows retry on failed record loading instead of claiming no records', async () => {
  let failed = false
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url.endsWith('/models')) return { data: { success: true, data: [] } }
    if (!failed) {
      failed = true
      throw new Error('offline')
    }
    return { data: { success: true, data: { items: [], total: 0 } } }
  })
  renderViewer()
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'Failed to load conversation records'
  )
  expect(screen.queryByText('No records')).not.toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
  expect(await screen.findByText('No records')).toBeVisible()
})

it('validates retention limits and keeps a failed save available for retry', async () => {
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: url.endsWith('/settings')
        ? { retention_days: 90 }
        : { items: [], total: 0 },
    },
  }))
  const put = vi.spyOn(api, 'put').mockResolvedValue({
    data: { success: false, message: 'settings unavailable' },
  })
  const { container: dialog } = renderViewer(10, undefined, true)
  const days = await within(dialog).findByRole('spinbutton', {
    name: 'Retention days',
  })
  fireEvent.change(days, { target: { value: '0' } })
  await userEvent.click(
    within(dialog).getByRole('button', { name: 'Save settings' })
  )
  expect(
    await within(dialog).findByText(
      'Conversation retention must be between 1 and 3650 days'
    )
  ).toBeVisible()
  expect(put).not.toHaveBeenCalled()
  fireEvent.change(days, { target: { value: '30' } })
  await userEvent.click(
    within(dialog).getByRole('button', { name: 'Save settings' })
  )
  await waitFor(() => expect(put).toHaveBeenCalled())
  expect(days).toHaveValue(30)
  expect(
    within(dialog).getByRole('button', { name: 'Save settings' })
  ).toBeEnabled()
})

it.each([
  ['parse', '解析对话内容失败'],
  ['capture', '采集对话内容失败'],
  ['custom_capture_error', 'custom_capture_error'],
])(
  'localizes known capture error %s and preserves unknown errors',
  async (code, message) => {
    const translations = createInstance()
    await translations.init({
      lng: 'zh',
      fallbackLng: false,
      resources: { zh },
    })
    const record = { ...basicRecord, capture_error: code }
    mockRecordReads(record)
    renderViewer(10, translations)
    await userEvent.click(
      await screen.findByRole('button', { name: translations.t('Details') })
    )
    const dialog = await screen.findByRole('dialog', {
      name: translations.t('No text content'),
    })
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(message)
  }
)

it('localizes the system tool-definition label without translating a real tool with the same name', async () => {
  const translations = createInstance()
  await translations.init({ lng: 'zh', fallbackLng: false, resources: { zh } })
  const record: ConversationDetail = {
    ...basicRecord,
    input: [
      {
        role: 'system',
        kind: 'context',
        name: 'Tool definition',
        text: '{"name":"shell"}',
        truncated: false,
      },
    ],
    output: [
      {
        role: 'assistant',
        kind: 'tool_call',
        name: 'Tool definition',
        call_id: 'tool-1',
        text: '{}',
        truncated: false,
      },
    ],
  }
  mockRecordReads(record)
  renderViewer(10, translations)
  await userEvent.click(
    await screen.findByRole('button', { name: translations.t('Details') })
  )
  const dialog = await screen.findByRole('dialog', {
    name: translations.t('No text content'),
  })
  expect(await within(dialog).findByText('工具定义')).toBeVisible()
  expect(within(dialog).getByText('Tool definition')).toBeVisible()
})

it('shows a localized failure instead of the cleanup machine code', async () => {
  const translations = createInstance()
  await translations.init({ lng: 'zh', fallbackLng: false, resources: { zh } })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url.endsWith('/models')) return { data: { success: true, data: [] } }
    if (url.endsWith('/settings')) {
      return { data: { success: true, data: { retention_days: 90 } } }
    }
    if (url.includes('/cleanup/')) {
      return {
        data: {
          success: true,
          data: {
            task_id: 'cleanup-1',
            status: 'failed',
            error: 'conversation_cleanup_failed',
          },
        },
      }
    }
    return { data: { success: true, data: { items: [], total: 0 } } }
  })
  vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: { task_id: 'cleanup-1' } },
  })
  const { container: dialog } = renderViewer(10, translations, true)
  await userEvent.click(
    within(dialog).getByRole('button', {
      name: translations.t('Clean records'),
    })
  )
  const confirm = await screen.findByRole('alertdialog', {
    name: translations.t('Confirm conversation cleanup'),
  })
  await userEvent.click(
    within(confirm).getByRole('button', { name: translations.t('Delete') })
  )
  expect(await within(dialog).findByRole('alert')).toHaveTextContent(
    '清理对话记录失败'
  )
  expect(
    within(dialog).queryByText('conversation_cleanup_failed')
  ).not.toBeInTheDocument()
})

it('shows a conversation title, call count and models and opens the grouped conversation directly', async () => {
  const record = {
    ...basicRecord,
    session_id: 'session-1',
    conversation_key: 'key-1',
  }
  const summary = {
    ...record,
    title: 'Check the release plan',
    request_count: 2,
    models: ['gpt-test', 'second-model'],
  }
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: url.endsWith('/models')
        ? ['gpt-test']
        : {
            items: url.includes('/sessions/')
              ? [record, { ...record, id: 2, request_id: 'request-2' }]
              : [summary],
            total: url.includes('/sessions/') ? 2 : 1,
            p: 1,
            page_size: 20,
          },
    },
  }))
  renderViewer()
  expect(await screen.findByText('Check the release plan')).toBeVisible()
  expect(screen.getByText('2 calls')).toBeVisible()
  expect(screen.getByText('+1')).toBeVisible()
  expect(screen.queryByText('ID: 3')).not.toBeInTheDocument()
  expect(screen.queryByText('chat')).not.toBeInTheDocument()
  const timestamp = screen.getByText(/^2026-09-05 \d{2}:\d{2}:\d{2}$/)
  expect(timestamp).toHaveClass('whitespace-nowrap')
  await userEvent.click(screen.getByRole('button', { name: 'Details' }))
  const dialog = await screen.findByRole('dialog', {
    name: 'Check the release plan',
  })
  expect(await within(dialog).findByText('Call 2')).toBeVisible()
  expect(
    within(dialog).queryByRole('button', { name: 'View session' })
  ).not.toBeInTheDocument()
  expect(get).not.toHaveBeenCalledWith('/api/conversation-retention/records/1')
})

it('opens all conversation models with the keyboard and restores focus when closing', async () => {
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: url.endsWith('/models')
        ? []
        : {
            items: [
              {
                ...basicRecord,
                title: 'Review model responses',
                request_count: 2,
                models: ['gpt-test', 'second-model'],
              },
            ],
            total: 1,
          },
    },
  }))
  renderViewer()
  const expand = await screen.findByRole('button', { name: 'Show all tags' })
  expect(screen.queryByText('second-model')).not.toBeInTheDocument()
  expand.focus()
  await userEvent.tab({ shift: true })
  expect(expand).not.toHaveFocus()
  await userEvent.tab()
  expect(expand).toHaveFocus()
  await userEvent.keyboard('{Enter}')
  const models = await screen.findByRole('dialog')
  expect(within(models).getByText('gpt-test')).toBeVisible()
  expect(within(models).getByText('second-model')).toBeVisible()
  await userEvent.keyboard('{Escape}')
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  expect(expand).toHaveFocus()
})

it('selects a model with Enter without searching and accepts a manually entered model', async () => {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: url.endsWith('/models') ? ['gpt-test'] : { items: [], total: 0 },
    },
  }))
  renderViewer()
  const model = await screen.findByRole('combobox', { name: 'Model' })
  await userEvent.click(model)
  await screen.findByRole('option', { name: 'gpt-test' })
  get.mockClear()
  await userEvent.keyboard('{ArrowDown}{Enter}')
  expect(model).toHaveValue('gpt-test')
  expect(get).not.toHaveBeenCalled()
  await userEvent.clear(model)
  await userEvent.type(model, 'retired-model')
  await userEvent.keyboard('{Enter}')
  expect(get).not.toHaveBeenCalled()
  await userEvent.keyboard('{Enter}')
  await waitFor(() =>
    expect(get).toHaveBeenCalledWith('/api/conversation-retention/records', {
      params: { p: 1, page_size: 20, model: 'retired-model' },
    })
  )
})
