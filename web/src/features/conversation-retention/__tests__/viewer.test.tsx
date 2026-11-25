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
import { Toaster, toast } from 'sonner'
import { afterEach, expect, it, vi } from 'vitest'

import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'
import { getUserAvatarStyle } from '@/lib/avatar'
import { useAuthStore } from '@/stores/auth-store'

import { ConversationRetention } from '..'
import type { AuditPolicy, ConversationDetail } from '../types'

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

function mockRecordReads(record: ConversationDetail, title = '') {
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
            { ...record, title, request_count: 1, models: [record.model] },
          ],
          total: 1,
        },
      },
    }
  })
}

const retention = { retention_days: 90, body_retention_days: 7 }

const basePolicy: AuditPolicy = {
  version: 2,
  default_mode: 'off',
  categories: [
    'phone',
    'email',
    'id_card',
    'bank_card',
    'api_key',
    'password',
    'ip',
  ],
  rules: [],
  replacement: '[REDACTED]',
  final_check: 'reject',
  exceptions: [],
}

function mockAuditSettingsReads(overrides: Partial<AuditPolicy> = {}) {
  const policy = { ...basePolicy, ...overrides }
  return vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url.endsWith('/audit-settings')) {
      return { data: { success: true, data: { policy, retention } } }
    }
    if (url === '/api/group/' || url.endsWith('/models')) {
      return { data: { success: true, data: [] } }
    }
    return { data: { success: true, data: { items: [], total: 0 } } }
  })
}

afterEach(() => {
  toast.dismiss()
  cleanup()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

function renderViewer(
  role = 10,
  translations?: i18n,
  props: Parameters<typeof ConversationRetention>[0] = {},
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
) {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'viewer', role })
  const viewer = (
    <QueryClientProvider client={client}>
      <ConversationRetention {...props} />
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

it('lists only matching requests and opens the selected privacy hit', async () => {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url.endsWith('/records/18')) {
      return {
        data: {
          success: true,
          data: {
            ...basicRecord,
            id: 18,
            input: [
              { role: 'user', kind: 'text', text: 'Matched request body' },
            ],
          },
        },
      }
    }
    if (url.endsWith('/privacy-hits')) {
      return {
        data: {
          success: true,
          data: {
            items: [
              {
                ...basicRecord,
                id: 18,
                title: 'Shared session title',
                request_count: 8,
                models: [],
                conversation_key: 'shared',
                session_id: 'demo',
                mode: 'audit',
                action: 'observed',
                protocol: 'embeddings',
                rules: ['staff-reference'],
                categories: ['email', 'ip', 'phone'],
              },
            ],
            total: 1,
          },
        },
      }
    }
    return {
      data: {
        success: true,
        data: url.endsWith('/models') ? [] : { items: [], total: 0 },
      },
    }
  })
  renderViewer()
  await userEvent.click(screen.getByRole('tab', { name: 'Privacy hits' }))
  const row = await screen.findByRole('row', { name: /Shared session title/ })
  expect(within(row).getByText('8 calls')).toBeInTheDocument()
  expect(within(row).getByText('alice')).toBeInTheDocument()
  expect(within(row).getByText('embeddings')).toBeInTheDocument()
  expect(within(row).getByText('staff-reference')).toBeInTheDocument()
  expect(within(row).getByText('Recorded only')).toBeInTheDocument()
  await userEvent.click(
    within(row).getByRole('button', { name: 'Show all tags' })
  )
  expect(await screen.findByText('Phone number')).toBeInTheDocument()
  expect(get).not.toHaveBeenCalledWith('/api/conversation-retention/records/18')
  await userEvent.keyboard('{Escape}')
  fireEvent.click(row)
  expect(await screen.findByText('Matched request body')).toBeInTheDocument()
  expect(get).toHaveBeenCalledWith('/api/conversation-retention/records/18')
})

it('refuses ordinary users without requesting any conversation records', () => {
  const get = vi.spyOn(api, 'get')
  renderViewer(1)
  expect(screen.getByRole('alert')).toHaveTextContent(
    'Conversation audit is only available to administrators'
  )
  expect(screen.queryByRole('button', { name: 'Audit settings' })).toBeNull()
  expect(get).not.toHaveBeenCalled()
})

it('shows the matching input fields and actual upstream attempts for an audited request', async () => {
  mockRecordReads({
    ...basicRecord,
    audit: {
      group: 'engineering',
      policy_version: 2,
      mode: 'replace',
      findings: [
        {
          category: 'phone',
          rule: 'phone',
          path: 'messages[0].content',
          role: 'user',
          action: 'replaced',
          count: 1,
        },
        {
          category: 'custom',
          rule: 'Client report',
          path: 'messages[2].content',
          role: 'tool',
          action: 'replaced',
          count: 2,
        },
      ],
      attempts: [
        {
          destination: 'primary.example',
          policy_version: 2,
          matched_exceptions: [
            { scope: 'account_group', value: 'engineering', mode: 'audit' },
            { scope: 'channel', value: '17', mode: 'replace' },
          ],
          outcome: 'unknown',
          content_status: 'matched',
          findings: [
            {
              rule: 'Channel reference',
              category: 'custom',
              path: 'messages[3].content',
              count: 1,
              action: 'observed',
            },
            ...['ipv4', 'ipv6', 'password'].map((category) => ({
              category,
              rule: category,
              path: 'messages[3].content',
              count: 1,
            })),
          ],
          omitted_findings: 3,
        },
        {
          destination: 'backup.example',
          outcome: 'sent',
          content_status: 'clear',
        },
      ],
    },
  })
  renderViewer()
  await userEvent.click(await screen.findByRole('button', { name: 'Details' }))

  const summary = within(
    await screen.findByRole('region', { name: 'Sensitive data audit' })
  )
  const result = within(summary.getByRole('region', { name: 'Audit result' }))
  expect(result.getByText('Delivery could not be confirmed.')).toBeVisible()
  expect(
    result.getByText('The request was sent to the model provider.')
  ).toBeVisible()
  expect(summary.getByText('Matches in user messages (1)')).toBeVisible()
  expect(summary.getByText('Matches in tool results (2)')).toBeVisible()
  expect(screen.queryByText('primary.example')).not.toBeInTheDocument()
  await userEvent.click(
    screen.getByRole('button', { name: /Request information/ })
  )
  const evidence = within(
    await screen.findByRole('region', { name: 'Audit evidence' })
  )
  expect(
    evidence.getByText('No exception applies. The site default is used.')
  ).toBeVisible()
  expect(
    evidence.getByText(
      'The strictest matching action is Replace before sending.'
    )
  ).toBeVisible()
  expect(
    evidence.getByText('Channel · 17 · Replace before sending')
  ).toBeVisible()
  expect(evidence.getByText('engineering')).toBeVisible()
  expect(evidence.getByText('Replace before sending')).toBeVisible()
  expect(evidence.getAllByText('Phone number').length).toBeGreaterThan(0)
  expect(evidence.getAllByText('Value replaced')).toHaveLength(2)
  expect(evidence.getByText('User message')).toBeVisible()
  expect(evidence.getByText('messages[0].content')).toBeVisible()
  expect(evidence.getAllByText('Client report').length).toBeGreaterThan(0)
  expect(evidence.getByText('Tool result')).toBeVisible()
  expect(evidence.getByText('messages[2].content')).toBeVisible()
  expect(evidence.getByText('primary.example')).toBeVisible()
  expect(evidence.getByText('Delivery unknown')).toBeVisible()
  const attempt = within(
    evidence.getByRole('group', { name: 'Upstream attempt 1' })
  )
  expect(
    attempt.getByText('Outbound content contains sensitive data')
  ).toBeVisible()
  expect(attempt.getByText('Channel reference')).toBeVisible()
  expect(attempt.getAllByText('IP address')).toHaveLength(2)
  expect(attempt.getByText('Password')).toBeVisible()
  expect(attempt.getByText('Recorded only')).toBeVisible()
  expect(attempt.getByText('Omitted findings')).toBeVisible()
  expect(evidence.getByText('backup.example')).toBeVisible()
  expect(evidence.getByText('Sent to upstream')).toBeVisible()
  expect(
    evidence.getAllByText('No sensitive data detected in outbound content')[0]
  ).toBeVisible()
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

it('shows expired bodies distinctly while keeping request metadata available', async () => {
  mockRecordReads({ ...basicRecord, body_expired: true })
  renderViewer()
  await userEvent.click(await screen.findByRole('button', { name: 'Details' }))
  const dialog = within(await screen.findByRole('dialog'))
  expect(
    await dialog.findByText('The request and response bodies have expired.')
  ).toBeVisible()
  expect(dialog.queryByText('No retained content')).not.toBeInTheDocument()
  await userEvent.click(
    dialog.getByRole('button', { name: /Request information/ })
  )
  expect(dialog.getByText(basicRecord.request_id)).toBeVisible()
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
    screen.getByRole('heading', { name: 'Conversation audit' })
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
    within(dialog).queryByRole('region', { name: 'Sensitive data audit' })
  ).not.toBeInTheDocument()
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

it('selects conversation rows for cleanup and leaves records intact on cancel', async () => {
  mockRecordReads(basicRecord)
  const post = vi.spyOn(api, 'post')
  renderViewer()
  await screen.findByRole('button', { name: 'Details' })
  await userEvent.click(screen.getByRole('button', { name: 'Clean up' }))
  expect(screen.queryByRole('button', { name: 'Audit settings' })).toBeNull()
  const remove = screen.getByRole('button', { name: 'Delete' })
  expect(remove).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Cancel' })).toHaveFocus()
  await userEvent.click(
    screen.getByRole('checkbox', { name: 'Select this page' })
  )
  expect(remove).toBeEnabled()
  await userEvent.click(remove)
  const confirmation = await screen.findByRole('alertdialog', {
    name: 'Delete selected items?',
  })
  await userEvent.click(
    within(confirmation).getByRole('button', { name: 'Cancel' })
  )
  expect(remove).toBeEnabled()
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(screen.getByRole('button', { name: 'Audit settings' })).toBeVisible()
  expect(screen.getByRole('button', { name: 'Clean up' })).toHaveFocus()
  expect(post).not.toHaveBeenCalled()
})

it('keeps long conversation titles bounded when entering cleanup selection', async () => {
  const title = `Generate the session title from this JSON array of human messages: ${JSON.stringify(
    [
      {
        seq: 8,
        text: 'Please summarise the notes from the quarterly project review.',
      },
      { seq: 9, text: 'Include the decisions and their follow-up dates.' },
    ]
  )}`
  mockRecordReads(basicRecord, title)
  renderViewer()

  const browsingTitle = await screen.findByText(title)
  const widthLimit = '[class~="max-w-[25rem]"]'
  expect(browsingTitle.closest(widthLimit)).toBeInTheDocument()
  expect(browsingTitle.closest('.truncate')).toBeInTheDocument()
  const browsingColumns = screen
    .getAllByRole('columnheader', { hidden: true })
    .map((header) => header.style.width)
  expect(screen.getByRole('button', { name: 'Details' })).toBeVisible()

  await userEvent.click(screen.getByRole('button', { name: 'Clean up' }))
  const selectableTitle = screen.getByText(title)
  expect(selectableTitle.closest(widthLimit)).toBeInTheDocument()
  expect(selectableTitle.closest('.truncate')).toBeInTheDocument()
  expect(selectableTitle.closest('label')?.className).not.toMatch(
    /(?:^|\s)(?:[\w-]+:)*p[ytb]?-(?!0(?:\s|$))/
  )
  expect(selectableTitle.closest('td')).toHaveClass(
    '[&:has([role=checkbox])]:pr-4'
  )
  expect(
    screen
      .getAllByRole('columnheader', { hidden: true })
      .map((header) => header.style.width)
  ).toEqual(browsingColumns)
  expect(
    screen.queryByRole('button', { name: 'Details' })
  ).not.toBeInTheDocument()
  const checkboxName = { name: /^Select Generate the session title/ }
  expect(
    screen.getByRole('checkbox', checkboxName).closest(widthLimit)
  ).toBeInTheDocument()
  await userEvent.click(selectableTitle)
  expect(screen.getByRole('checkbox', checkboxName)).toBeChecked()
})

it('deletes only selected conversations across pages and returns to an available page', async () => {
  const session = {
    ...basicRecord,
    id: 8,
    title: 'Release review',
    session_id: 's1',
    conversation_key: 'session-key',
    request_count: 3,
    models: [],
  }
  const independent = {
    ...basicRecord,
    id: 31,
    title: 'Build question',
    request_count: 1,
    models: [],
  }
  const remaining = { ...independent, id: 42, title: 'Keep this record' }
  let finished = false
  vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    if (url.endsWith('/models')) return { data: { success: true, data: [] } }
    if (url.includes('/cleanup/')) {
      finished = true
      return {
        data: {
          success: true,
          data: { status: 'succeeded', result: { deleted_count: 4 } },
        },
      }
    }
    const secondPage = (config?.params as { p?: number } | undefined)?.p === 2
    let items = secondPage ? [independent] : [session, remaining]
    if (finished) items = secondPage ? [] : [remaining]
    return {
      data: { success: true, data: { items, total: finished ? 1 : 21 } },
    }
  })
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: { task_id: 'selected-task' } },
  })
  render(<Toaster />)
  renderViewer()
  await screen.findByText('Release review')
  await userEvent.click(screen.getByRole('button', { name: 'Clean up' }))
  await userEvent.click(screen.getByText('Release review'))
  expect(
    screen.getByRole('checkbox', { name: 'Select Release review' })
  ).toBeChecked()
  expect(
    screen.getByRole('checkbox', { name: 'Select this page' })
  ).toBePartiallyChecked()
  await userEvent.click(screen.getByRole('button', { name: 'Go to next page' }))
  await userEvent.click(
    await screen.findByRole('checkbox', { name: 'Select Build question' })
  )
  expect(screen.getByText('2 selected')).toBeVisible()
  await userEvent.click(screen.getByRole('button', { name: 'Delete' }))
  const confirm = await screen.findByRole('alertdialog', {
    name: 'Delete selected items?',
  })
  await userEvent.click(
    within(confirm).getByRole('button', { name: 'Confirm cleanup' })
  )
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith('/api/conversation-retention/cleanup', {
      scope: 'selected',
      record_ids: [8, 31],
    })
  )
  expect(await screen.findByText('4 records deleted')).toBeVisible()
  expect(await screen.findByText('Keep this record')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Audit settings' })).toBeVisible()
})

it('removes records before the chosen time only after confirmation and refreshes model suggestions', async () => {
  let models = ['retiring-model', 'remaining-model']
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url.endsWith('/models')) {
      return { data: { success: true, data: models } }
    }
    if (url.endsWith('/audit-settings')) {
      return {
        data: {
          success: true,
          data: {
            policy: basePolicy,
            retention,
          },
        },
      }
    }
    if (url.includes('/cleanup/')) {
      models = ['remaining-model']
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
  renderViewer()
  const modelFilter = screen.getByRole('combobox', { name: 'Model' })
  render(<Toaster />)
  await userEvent.click(modelFilter)
  expect(
    await screen.findByRole('option', { name: 'retiring-model' })
  ).toBeVisible()
  await userEvent.keyboard('{Escape}')
  await userEvent.click(screen.getByRole('button', { name: 'Cleanup options' }))
  await userEvent.click(
    await screen.findByRole('menuitem', { name: 'Clear records before a time' })
  )
  const dateDialog = await screen.findByRole('dialog', {
    name: 'Clear records before a time',
  })
  const run = within(dateDialog).getByRole('button', { name: 'Run cleanup' })
  expect(run).toBeDisabled()
  await userEvent.click(
    within(dateDialog).getByRole('button', { name: 'Select date' })
  )
  const calendar = await screen.findByRole('grid')
  await userEvent.click(within(calendar).getAllByRole('button')[0])
  await userEvent.click(run)
  const confirm = await screen.findByRole('alertdialog', {
    name: 'Confirm conversation cleanup',
  })
  expect(post).not.toHaveBeenCalled()
  await userEvent.click(
    within(confirm).getByRole('button', { name: 'Confirm cleanup' })
  )
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith('/api/conversation-retention/cleanup', {
      scope: 'before',
      before_timestamp: expect.any(Number),
    })
  )
  const notification = within(
    screen.getByRole('region', { name: /Notifications/ })
  )
  expect(
    await notification.findByText('Conversation cleanup finished')
  ).toBeVisible()
  expect(notification.getByText('2 records deleted')).toBeVisible()
  expect(screen.getAllByText('Conversation cleanup finished')).toHaveLength(1)
  expect(put).not.toHaveBeenCalled()
  await userEvent.click(screen.getByRole('combobox', { name: 'Model' }))
  expect(
    await screen.findByRole('option', { name: 'remaining-model' })
  ).toBeVisible()
  await waitFor(() =>
    expect(screen.queryByRole('option', { name: 'retiring-model' })).toBeNull()
  )
})

it('keeps audit settings actions reachable on narrow and short viewports', async () => {
  mockAuditSettingsReads(basePolicy)
  renderViewer()
  await userEvent.click(screen.getByRole('button', { name: 'Audit settings' }))
  const dialog = await screen.findByRole('dialog', { name: 'Audit settings' })
  const panel = await within(dialog).findByRole('tabpanel', {
    name: 'Privacy filtering',
  })
  expect(panel).toHaveClass('min-h-0', 'overflow-y-auto')
  const footer = dialog.querySelector<HTMLElement>('[data-slot=dialog-footer]')
  expect(footer).toHaveClass('flex-wrap', 'flex-shrink-0')
  expect(footer).toContainElement(
    within(dialog).getByRole('button', { name: 'Save' })
  )
  expect(footer).toContainElement(
    within(dialog).getByRole('button', { name: 'Cancel' })
  )
  expect(panel).not.toContainElement(footer)
  expect(dialog).toHaveClass('overflow-y-auto', 'overscroll-contain')
  expect(within(dialog).getAllByRole('tab')).toHaveLength(2)
  const action = within(panel).getByRole('combobox', {
    name: 'Sensitive data handling',
  })
  expect(
    within(action)
      .getAllByRole('option')
      .map((option) => option.getAttribute('value'))
  ).toEqual(['off', 'audit', 'replace', 'block'])
  await userEvent.click(
    within(dialog).getByRole('tab', { name: 'Retention period' })
  )
  const records = within(dialog).getByRole('spinbutton', {
    name: 'Audit record retention',
  })
  const bodies = within(dialog).getByRole('spinbutton', {
    name: 'Conversation body retention',
  })
  const periods = records.closest('[data-slot=form-item]')?.parentElement
  expect(periods).toContainElement(records)
  expect(periods).toContainElement(bodies)
  expect(records).toHaveAccessibleDescription('days')
  expect(bodies).toHaveAccessibleDescription('days')
})

it('saves retention periods and audit policy edits together from the audit viewer', async () => {
  const get = mockAuditSettingsReads({
    default_mode: 'off',
    exceptions: [
      { scope: 'account_group', value: 'engineering', mode: 'replace' },
    ],
    rules: [],
  })
  const put = vi.spyOn(api, 'put').mockImplementation(async (_url, data) => ({
    data: { success: true, data },
  }))
  renderViewer()
  const settings = screen.getByRole('button', { name: 'Audit settings' })
  expect(get).not.toHaveBeenCalledWith(
    '/api/conversation-retention/audit-settings'
  )
  await userEvent.click(settings)
  const dialog = within(
    await screen.findByRole('dialog', { name: 'Audit settings' })
  )
  await dialog.findByRole('tabpanel', { name: 'Privacy filtering' })
  expect(dialog.queryByRole('link', { name: 'Retention settings' })).toBeNull()
  await userEvent.click(dialog.getByRole('tab', { name: 'Retention period' }))
  expect(
    dialog.getByRole('spinbutton', { name: 'Audit record retention' })
  ).toHaveValue(90)
  expect(
    dialog.getByRole('spinbutton', { name: 'Conversation body retention' })
  ).toHaveValue(7)
  fireEvent.change(
    dialog.getByRole('spinbutton', { name: 'Audit record retention' }),
    { target: { value: '45' } }
  )
  fireEvent.change(
    dialog.getByRole('spinbutton', { name: 'Conversation body retention' }),
    { target: { value: '12' } }
  )
  await userEvent.click(dialog.getByRole('tab', { name: 'Privacy filtering' }))
  await userEvent.selectOptions(
    dialog.getByRole('combobox', { name: 'Sensitive data handling' }),
    'audit'
  )
  await userEvent.click(
    dialog.getByRole('button', { name: /Scope exceptions/ })
  )
  await userEvent.click(
    dialog.getByRole('button', { name: 'Edit engineering' })
  )
  const editor = within(
    await screen.findByRole('dialog', { name: 'Edit exception' })
  )
  await userEvent.selectOptions(
    editor.getByRole('combobox', { name: 'Action' }),
    'block'
  )
  await userEvent.click(editor.getByRole('button', { name: 'Apply' }))
  await userEvent.click(dialog.getByRole('button', { name: /Detection rules/ }))
  await userEvent.click(dialog.getByRole('button', { name: 'Add rule' }))
  await userEvent.type(
    dialog.getByRole('textbox', { name: 'Name' }),
    'Client report'
  )
  fireEvent.change(
    dialog.getByRole('textbox', { name: 'Regular expression' }),
    {
      target: { value: 'RPT-[0-9]+' },
    }
  )
  await userEvent.click(dialog.getByRole('button', { name: 'Save' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(
      '/api/conversation-retention/audit-settings',
      {
        policy: {
          ...basePolicy,
          default_mode: 'audit',
          exceptions: [
            { scope: 'account_group', value: 'engineering', mode: 'block' },
          ],
          rules: [
            {
              name: 'Client report',
              pattern: 'RPT-[0-9]+',
              category: 'custom',
            },
          ],
        },
        retention: { retention_days: 45, body_retention_days: 12 },
      }
    )
  )
})

it('returns to enterprise rules and marks invalid fields when saving on another tab', async () => {
  mockAuditSettingsReads({
    default_mode: 'off',
    rules: [{ name: 'Client report', pattern: 'RPT', category: 'custom' }],
  })
  const put = vi.spyOn(api, 'put')
  renderViewer()
  await userEvent.click(
    await screen.findByRole('button', { name: 'Audit settings' })
  )
  const dialog = within(
    await screen.findByRole('dialog', { name: 'Audit settings' })
  )
  await userEvent.click(
    await dialog.findByRole('button', { name: /Detection rules/ })
  )
  await userEvent.click(await dialog.findByRole('button', { name: 'Add rule' }))
  await userEvent.type(
    dialog.getAllByRole('textbox', { name: 'Name' })[1],
    ' Client report '
  )
  await userEvent.type(
    dialog.getAllByRole('textbox', { name: 'Regular expression' })[1],
    '   '
  )
  await userEvent.click(dialog.getByRole('tab', { name: 'Retention period' }))
  await userEvent.click(dialog.getByRole('button', { name: 'Save' }))
  await dialog.findByRole('tabpanel', { name: 'Privacy filtering' })
  const name = dialog.getAllByRole('textbox', { name: 'Name' })[1]
  const pattern = dialog.getAllByRole('textbox', {
    name: 'Regular expression',
  })[1]
  await waitFor(() => expect(name).toHaveAttribute('aria-invalid', 'true'))
  expect(name).toHaveFocus()
  expect(name).toHaveAccessibleDescription('Rule names must be unique')
  expect(pattern).toHaveAttribute('aria-invalid', 'true')
  expect(pattern).toHaveAccessibleDescription('Required')
  expect(put).not.toHaveBeenCalled()
})

it('focuses the rule pattern rejected by the server after saving from another tab', async () => {
  mockAuditSettingsReads({
    default_mode: 'audit',
    rules: [{ name: 'Client report', pattern: 'RPT', category: 'custom' }],
  })
  vi.spyOn(api, 'put').mockResolvedValue({
    data: {
      success: false,
      message_key: 'Invalid pattern for sensitive data rule {{name}}',
      message_params: { name: 'Client report' },
    },
  })
  renderViewer()
  await userEvent.click(screen.getByRole('button', { name: 'Audit settings' }))
  const dialog = within(
    await screen.findByRole('dialog', { name: 'Audit settings' })
  )
  await userEvent.click(
    await dialog.findByRole('button', { name: /Detection rules/ })
  )
  fireEvent.change(
    dialog.getByRole('textbox', { name: 'Regular expression' }),
    { target: { value: 'RPT(' } }
  )
  await userEvent.click(dialog.getByRole('tab', { name: 'Retention period' }))
  await userEvent.click(dialog.getByRole('button', { name: 'Save' }))
  const rules = within(
    await dialog.findByRole('tabpanel', { name: 'Privacy filtering' })
  )
  const pattern = rules.getByRole('textbox', { name: 'Regular expression' })
  await waitFor(() => expect(pattern).toHaveFocus())
  expect(pattern).toHaveAttribute('aria-invalid', 'true')
  expect(pattern).toHaveValue('RPT(')
})

it('discards the audit policy draft when the administrator cancels and reopens settings', async () => {
  mockAuditSettingsReads(basePolicy)
  const put = vi.spyOn(api, 'put')
  renderViewer()
  const trigger = screen.getByRole('button', { name: 'Audit settings' })
  await userEvent.click(trigger)
  const dialog = within(
    await screen.findByRole('dialog', { name: 'Audit settings' })
  )
  await userEvent.selectOptions(
    await dialog.findByRole('combobox', { name: 'Sensitive data handling' }),
    'block'
  )
  await userEvent.click(dialog.getByRole('button', { name: 'Cancel' }))
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  await userEvent.click(trigger)
  const reopened = within(
    await screen.findByRole('dialog', { name: 'Audit settings' })
  )
  expect(
    await reopened.findByRole('combobox', { name: 'Sensitive data handling' })
  ).toHaveValue('off')
  expect(put).not.toHaveBeenCalled()
})

it('loads a policy changed in another tab before editing it on reopen', async () => {
  const get = mockAuditSettingsReads({
    default_mode: 'off',
    rules: [],
  })
  renderViewer()
  const trigger = screen.getByRole('button', { name: 'Audit settings' })
  await userEvent.click(trigger)
  const original = within(
    await screen.findByRole('dialog', { name: 'Audit settings' })
  )
  expect(
    await original.findByRole('combobox', { name: 'Sensitive data handling' })
  ).toHaveValue('off')
  await userEvent.click(original.getByRole('button', { name: 'Cancel' }))
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )

  let returnPolicy!: (policy: AuditPolicy) => void
  const latestPolicy = new Promise<AuditPolicy>((resolve) => {
    returnPolicy = resolve
  })
  get.mockImplementationOnce(async (url) => {
    expect(url).toBe('/api/conversation-retention/audit-settings')
    return {
      data: { success: true, data: { policy: await latestPolicy, retention } },
    }
  })
  await userEvent.click(trigger)
  const reopened = within(
    await screen.findByRole('dialog', { name: 'Audit settings' })
  )
  expect(reopened.getByRole('button', { name: 'Save' })).toBeDisabled()
  await act(async () => {
    returnPolicy({ ...basePolicy, default_mode: 'block' })
  })
  await waitFor(() =>
    expect(
      reopened.getByRole('combobox', { name: 'Sensitive data handling' })
    ).toHaveValue('block')
  )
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

it('focuses invalid retention periods from another tab and keeps a failed save available for retry', async () => {
  mockAuditSettingsReads(basePolicy)
  const put = vi.spyOn(api, 'put').mockResolvedValue({
    data: { success: false, message: 'settings unavailable' },
  })
  renderViewer()
  await userEvent.click(screen.getByRole('button', { name: 'Audit settings' }))
  const dialog = within(
    await screen.findByRole('dialog', { name: 'Audit settings' })
  )
  await userEvent.click(
    await dialog.findByRole('tab', { name: 'Retention period' })
  )
  const days = dialog.getByRole('spinbutton', {
    name: 'Audit record retention',
  })
  const bodyDays = dialog.getByRole('spinbutton', {
    name: 'Conversation body retention',
  })
  fireEvent.change(days, { target: { value: '0' } })
  await userEvent.click(dialog.getByRole('tab', { name: 'Privacy filtering' }))
  await userEvent.click(dialog.getByRole('button', { name: 'Save' }))
  expect(
    await dialog.findByRole('tab', { name: 'Retention period', selected: true })
  ).toBeVisible()
  expect(days).toHaveAccessibleDescription(
    /Conversation retention must be between 1 and 3650 days/
  )
  expect(days).toHaveFocus()
  expect(put).not.toHaveBeenCalled()
  fireEvent.change(days, { target: { value: '30' } })
  fireEvent.change(bodyDays, { target: { value: '31' } })
  await userEvent.click(dialog.getByRole('button', { name: 'Save' }))
  expect(bodyDays).toHaveAccessibleDescription(
    /Body retention cannot exceed record retention/
  )
  expect(put).not.toHaveBeenCalled()
  fireEvent.change(bodyDays, { target: { value: '30' } })
  await userEvent.click(dialog.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
  expect(days).toHaveValue(30)
  expect(dialog.getByRole('button', { name: 'Save' })).toBeEnabled()
})

it('opens retention from the previous settings route and dismisses its deep link on cancel', async () => {
  mockAuditSettingsReads(basePolicy)
  const close = vi.fn()
  renderViewer(10, undefined, {
    openRetentionSettings: true,
    onRetentionSettingsClose: close,
  })
  const dialog = within(
    await screen.findByRole('dialog', { name: 'Audit settings' })
  )
  expect(
    await dialog.findByRole('tab', { name: 'Retention period', selected: true })
  ).toBeVisible()
  fireEvent.change(
    dialog.getByRole('spinbutton', { name: 'Conversation body retention' }),
    { target: { value: '1' } }
  )
  await userEvent.click(dialog.getByRole('button', { name: 'Cancel' }))
  expect(close).toHaveBeenCalledOnce()
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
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

it('updates one floating notification from queued through progress to the deletion result', async () => {
  let status: 'pending' | 'running' | 'succeeded' = 'pending'
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url.includes('/cleanup/')) {
      return {
        data: {
          success: true,
          data: {
            task_id: 'progress-task',
            status,
            state:
              status === 'pending'
                ? undefined
                : { processed: 2, total: 8, progress: 25 },
            result: status === 'succeeded' ? { deleted_count: 8 } : undefined,
          },
        },
      }
    }
    return {
      data: {
        success: true,
        data: url.endsWith('/models') ? [] : { items: [], total: 0 },
      },
    }
  })
  vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: { task_id: 'progress-task' } },
  })
  render(<Toaster />)
  const page = within(renderViewer().container)
  await userEvent.click(page.getByRole('button', { name: 'Cleanup options' }))
  await userEvent.click(
    await screen.findByRole('menuitem', { name: 'Clear all records' })
  )
  const confirm = await screen.findByRole('alertdialog')
  await userEvent.click(
    within(confirm).getByRole('button', { name: 'Confirm cleanup' })
  )

  const notifications = within(
    screen.getByRole('region', { name: /Notifications/ })
  )
  expect(await notifications.findByText('Pending')).toBeVisible()
  const message = notifications.getByRole('listitem')
  expect(page.queryByText('Pending')).not.toBeInTheDocument()

  status = 'running'
  expect(
    await within(message).findByText(
      '2 of 8 records processed',
      {},
      { timeout: 4000 }
    )
  ).toBeVisible()
  expect(within(message).getByRole('progressbar')).toHaveAttribute(
    'aria-valuenow',
    '25'
  )
  expect(page.queryByText('2 of 8 records processed')).not.toBeInTheDocument()

  status = 'succeeded'
  expect(
    await within(message).findByText('8 records deleted', {}, { timeout: 4000 })
  ).toBeVisible()
  expect(notifications.getAllByRole('listitem')).toEqual([message])
  expect(page.queryByText('8 records deleted')).not.toBeInTheDocument()
})

it('keeps cleanup disabled when polling a running task fails and retries from the notification', async () => {
  const translations = createInstance()
  await translations.init({ lng: 'zh', fallbackLng: false, resources: { zh } })
  let pollResult: 'running' | 'offline' | 'failed' = 'running'
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url.endsWith('/models')) return { data: { success: true, data: [] } }
    if (url.includes('/cleanup/')) {
      if (pollResult === 'offline') {
        throw new Error('Cleanup status temporarily unavailable')
      }
      return {
        data: {
          success: true,
          data: {
            task_id: 'cleanup-1',
            status: pollResult,
            error:
              pollResult === 'failed'
                ? 'conversation_cleanup_failed'
                : undefined,
          },
        },
      }
    }
    return { data: { success: true, data: { items: [], total: 0 } } }
  })
  vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: { task_id: 'cleanup-1' } },
  })
  render(<Toaster />)
  renderViewer(10, translations)
  await userEvent.click(
    screen.getByRole('button', { name: translations.t('Cleanup options') })
  )
  await userEvent.click(
    await screen.findByRole('menuitem', {
      name: translations.t('Clear all records'),
    })
  )
  const confirm = await screen.findByRole('alertdialog', {
    name: translations.t('Clear all conversation records?'),
  })
  expect(api.post).not.toHaveBeenCalled()
  await userEvent.click(
    within(confirm).getByRole('button', {
      name: translations.t('Confirm cleanup'),
    })
  )
  const notifications = within(
    screen.getByRole('region', { name: /Notifications/ })
  )
  expect(await notifications.findByRole('progressbar')).toBeVisible()
  pollResult = 'offline'
  expect(
    await notifications.findByText(
      translations.t('Failed to load conversation cleanup task'),
      {},
      { timeout: 4000 }
    )
  ).toBeVisible()
  const cleanUp = screen.getByRole('button', {
    name: translations.t('Clean up'),
  })
  expect(cleanUp).toBeDisabled()
  expect(
    notifications.getByText('Cleanup status temporarily unavailable')
  ).toBeVisible()
  pollResult = 'failed'
  notifications.getByRole('button', { name: translations.t('Retry') }).focus()
  await userEvent.keyboard('{Enter}')
  expect(await notifications.findByText('清理对话记录失败')).toBeVisible()
  expect(cleanUp).toBeEnabled()
  expect(api.post).toHaveBeenCalledTimes(1)
  expect(
    screen.queryByText('conversation_cleanup_failed')
  ).not.toBeInTheDocument()
  expect(api.post).toHaveBeenCalledWith('/api/conversation-retention/cleanup', {
    scope: 'all',
  })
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
              ? [
                  record,
                  {
                    ...record,
                    id: 2,
                    request_id: 'request-2',
                    audit: {
                      mode: 'audit',
                      group: 'research',
                      inspection_failed: true,
                      findings: [],
                      attempts: [],
                    },
                  },
                ]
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
  const audit = within(
    await within(dialog).findByRole('region', { name: 'Sensitive data audit' })
  )
  expect(audit.getByRole('alert')).toHaveTextContent('Inspection incomplete')
  expect(audit.queryByText('No sensitive data matched')).not.toBeInTheDocument()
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

it('highlights only the recorded ranges in the current call while its category is hovered or focused', async () => {
  const record = {
    ...basicRecord,
    input: [
      {
        role: 'user',
        kind: 'text' as const,
        text: '🌱 alice@example.org and alice@example.org',
        truncated: false,
        ranges: [
          { start: 8, end: 20, category: 'email', rule: 'domain' },
          { start: 3, end: 11, category: 'email', rule: 'account' },
          { start: 3, end: 8, category: 'custom', rule: 'Account ID' },
        ],
      },
    ],
    audit: {
      mode: 'audit' as const,
      group: 'staff',
      findings: [
        {
          category: 'email',
          rule: 'domain',
          path: '/messages/0/content',
          role: 'user' as const,
          count: 1,
        },
        {
          category: 'email',
          rule: 'account',
          path: '/messages/0/content',
          role: 'user' as const,
          count: 1,
        },
        {
          category: 'custom',
          rule: 'Account ID',
          path: '/messages/0/content',
          role: 'user' as const,
          count: 1,
        },
      ],
      attempts: [],
    },
  }
  mockRecordReads(record)
  renderViewer()
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'Details' }))
  const dialog = await screen.findByRole('dialog')
  const email = await within(dialog).findByRole('button', {
    name: 'Email address',
  })
  const body = within(dialog).getByText(/🌱/)
  const highlighted = () =>
    [...body.querySelectorAll('mark')].map((mark) => mark.textContent).join('')
  expect(highlighted()).toBe('')
  await user.hover(email)
  expect(highlighted()).toBe('alice@example.org')
  expect(body).toHaveTextContent('🌱 alice@example.org and alice@example.org')
  await user.unhover(email)
  expect(body.querySelector('mark')).toBeNull()
  act(() => email.focus())
  expect(highlighted()).toBe('alice@example.org')
  await user.tab()
  expect(
    within(dialog).getByRole('button', { name: /Account ID/ })
  ).toHaveFocus()
  expect(highlighted()).toBe('alice')
  act(() => within(dialog).getByRole('button', { name: 'Close' }).focus())
  expect(highlighted()).toBe('')
})

it('opens the second matching call across pages and retains the neighboring nonmatching calls', async () => {
  const key = 'audit-session'
  const records = Array.from({ length: 23 }, (_, index) => ({
    ...basicRecord,
    id: 300 + index,
    request_id: `request-${index + 1}`,
    conversation_key: key,
    session_id: 'real-session',
  }))
  const hits = [3, 22].map((ordinal) => ({
    ordinal,
    record_id: records[ordinal - 1].id,
  }))
  vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    let data: unknown
    if (url.endsWith('/models')) data = []
    else if (url.endsWith('/privacy-hits')) data = hits
    else if (url.includes('/sessions/')) {
      const p = Number((config?.params as { p?: number } | undefined)?.p ?? 1)
      data = {
        items: records.slice((p - 1) * 20, p * 20),
        total: records.length,
        p,
        page_size: 20,
      }
    } else {
      data = {
        items: [
          {
            ...records[22],
            title: 'Status report',
            models: [],
            request_count: records.length,
          },
        ],
        total: 1,
        p: 1,
        page_size: 20,
      }
    }
    return { data: { success: true, data } }
  })
  renderViewer()
  await userEvent.click(await screen.findByRole('button', { name: 'Details' }))
  const dialog = within(
    await screen.findByRole('dialog', { name: 'Status report' })
  )
  const hitsNav = within(
    await dialog.findByRole('navigation', { name: 'Privacy hits' })
  )
  expect(await dialog.findByText('Call 1')).toBeVisible()
  expect(hitsNav.getByRole('button', { name: 'Call 3' })).toBeVisible()
  await userEvent.click(hitsNav.getByRole('button', { name: 'Call 22' }))
  const target = await dialog.findByRole('article', { name: 'Call 22' })
  await waitFor(() => expect(target).toHaveFocus())
  expect(dialog.getByText('Call 21')).toBeVisible()
  expect(dialog.getByText('Call 23')).toBeVisible()
  await userEvent.click(hitsNav.getByRole('button', { name: 'Call 3' }))
  await waitFor(() =>
    expect(dialog.getByRole('article', { name: 'Call 3' })).toHaveFocus()
  )
})

it('restricts category highlighting to retained evidence from the same source and call', async () => {
  const record = {
    ...basicRecord,
    input: [
      {
        role: 'user',
        kind: 'text' as const,
        text: 'u@site.test',
        truncated: false,
        ranges: [{ start: 0, end: 11, category: 'email' }],
      },
      {
        role: 'assistant',
        kind: 'text' as const,
        text: 'a@site.test',
        truncated: false,
        ranges: [{ start: 0, end: 11, category: 'email' }],
      },
    ],
    audit: {
      mode: 'audit' as const,
      group: 'staff',
      findings: (['user', 'assistant', 'tool'] as const).map((role, index) => ({
        role,
        category: 'email',
        rule: 'email',
        path: `/messages/${index}/content`,
        count: 1,
      })),
      attempts: [],
    },
  }
  mockRecordReads(record)
  renderViewer()
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'Details' }))
  const dialog = within(await screen.findByRole('dialog'))
  const summary = within(
    await dialog.findByRole('region', { name: 'Sensitive data audit' })
  )
  const emails = summary.getAllByRole('button', { name: 'Email address' })
  expect(emails).toHaveLength(2)
  const input = dialog.getByRole('region', { name: 'Input' })
  expect(within(input).getByText('a@site.test')).toBeVisible()
  await user.hover(emails[0])
  expect(
    [...input.querySelectorAll('mark')].map((mark) => mark.textContent)
  ).toEqual(['u@site.test'])
  await user.unhover(emails[0])
  act(() => emails[1].focus())
  expect(
    [...input.querySelectorAll('mark')].map((mark) => mark.textContent)
  ).toEqual(['a@site.test'])
})

it('keeps categories from omitted findings visible at the stage that matched them', async () => {
  mockRecordReads({
    ...basicRecord,
    input: [
      {
        role: 'user',
        kind: 'text',
        truncated: false,
        text: '198.51.100.27',
        ranges: [{ start: 0, end: 13, category: 'ipv4', rule: 'ipv4' }],
      },
    ],
    audit: {
      mode: 'audit',
      group: 'staff',
      matched_categories: ['email', 'ipv4'],
      omitted_findings: 1,
      findings: [
        {
          category: 'email',
          rule: 'email',
          role: 'user',
          path: '/messages/0/content',
          count: 1,
          action: 'observed',
        },
      ],
      attempts: [
        {
          outcome: 'sent',
          content_status: 'matched',
          omitted_findings: 1,
          matched_categories: ['password'],
        },
      ],
    },
  })
  renderViewer()
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'Details' }))
  const summary = within(
    await screen.findByRole('region', { name: 'Sensitive data audit' })
  )
  const input = await screen.findByRole('region', { name: 'Input' })
  await user.hover(summary.getByRole('button', { name: 'IP address' }))
  expect(input.querySelector('mark')).toHaveTextContent('198.51.100.27')
  expect(
    within(summary.getByRole('region', { name: 'Audit result' })).getByText(
      'Password'
    )
  ).toBeVisible()
  expect(
    summary.queryByRole('button', { name: 'Password' })
  ).not.toBeInTheDocument()
})

it('links each omitted rule and source to its retained original match', async () => {
  mockRecordReads({
    ...basicRecord,
    input: [
      {
        role: 'user',
        kind: 'text',
        truncated: false,
        text: 'RPT USR',
        ranges: [
          { start: 0, end: 3, category: 'custom', rule: 'Report' },
          { start: 4, end: 7, category: 'custom', rule: 'Ticket' },
        ],
      },
      {
        role: 'assistant',
        kind: 'text',
        truncated: false,
        text: 'BOT',
        ranges: [{ start: 0, end: 3, category: 'custom', rule: 'Ticket' }],
      },
    ],
    audit: {
      mode: 'audit',
      group: 'staff',
      matched_categories: ['custom'],
      omitted_findings: 2,
      findings: [
        {
          category: 'custom',
          rule: 'Report',
          role: 'user',
          path: '/messages/0/content',
          count: 1,
          action: 'observed',
        },
      ],
      attempts: [],
    },
  })
  renderViewer()
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'Details' }))
  const summary = within(
    await screen.findByRole('region', { name: 'Sensitive data audit' })
  )
  const input = await screen.findByRole('region', { name: 'Input' })
  const userMatches = within(
    summary.getByRole('group', { name: 'User message' })
  )
  const requestMatches = within(summary.getByRole('group', { name: 'Input' }))
  await user.hover(userMatches.getByRole('button', { name: /Ticket/ }))
  expect(
    [...input.querySelectorAll('mark')].map((mark) => mark.textContent)
  ).toEqual(['USR'])
  await user.unhover(userMatches.getByRole('button', { name: /Ticket/ }))
  act(() => requestMatches.getByRole('button', { name: /Ticket/ }).focus())
  expect(
    [...input.querySelectorAll('mark')].map((mark) => mark.textContent)
  ).toEqual(['BOT'])
})

it('identifies the message whose privacy highlights are incomplete', async () => {
  mockRecordReads({
    ...basicRecord,
    input: [
      {
        role: 'user',
        kind: 'text',
        text: 'Contact a@example.test or b@example.test',
        truncated: false,
        ranges: [{ start: 8, end: 22, category: 'email', rule: 'email' }],
        ranges_truncated: true,
      },
      { role: 'user', kind: 'text', text: 'All clear', truncated: false },
    ],
  })
  renderViewer()
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'Details' }))
  const input = within(await screen.findByRole('region', { name: 'Input' }))
  expect(
    input.getAllByText('Some privacy matches in this message are unmarked.')
  ).toHaveLength(1)
  expect(input.getByText('a@example.test')).toBeVisible()
  expect(input.getByText('All clear')).toBeVisible()
})

it('shows only the matching categories when an original value is hovered or focused', async () => {
  const ranges = [
    { start: 0, end: 5, category: 'api_key', rule: 'api_key' },
    { start: 3, end: 5, category: 'custom', rule: 'Ticket code' },
    { start: 7, end: 21, category: 'email', rule: 'email' },
    { start: 23, end: 28, category: 'api_key', rule: 'api_key' },
  ]
  mockRecordReads({
    ...basicRecord,
    input: [
      {
        role: 'user',
        kind: 'text',
        text: 'QA-42; a@example.test; QB-17',
        truncated: false,
        ranges,
      },
    ],
    audit: {
      mode: 'audit',
      group: 'staff',
      findings: [
        { category: 'api_key', rule: 'api_key', count: 2 },
        { category: 'custom', rule: 'Ticket code', count: 1 },
        { category: 'email', rule: 'email', count: 1 },
      ].map((finding) => ({
        ...finding,
        path: '/messages/0/content',
        role: 'user',
      })),
      attempts: [],
    },
  })
  renderViewer()
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'Details' }))
  const dialog = within(await screen.findByRole('dialog'))
  const input = await dialog.findByRole('region', { name: 'Input' })
  const shared = within(input).getByText('42', { exact: true })
  expect(shared).toHaveClass('rounded-none', 'border', 'border-dashed')
  const highlighted = () =>
    [...input.querySelectorAll('mark')].map((mark) => mark.textContent).join('')

  await user.hover(shared)
  const overlap = await screen.findByRole('tooltip')
  expect(overlap).toHaveTextContent('API key')
  expect(overlap).toHaveTextContent('Ticket code')
  expect(overlap).not.toHaveTextContent('Email address')
  expect(highlighted()).toBe('42')
  await user.unhover(shared)
  await waitFor(() =>
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument()
  )
  expect(highlighted()).toBe('')

  const email = within(input)
    .getByText('a@example.test')
    .closest<HTMLElement>('button, [tabindex="0"]')
  expect(email).toBeInTheDocument()
  act(() => email?.focus())
  const single = await screen.findByRole('tooltip')
  expect(single).toHaveTextContent('Email address')
  expect(single).not.toHaveTextContent(/Ticket code|API key/)
  expect(highlighted()).toBe('a@example.test')
  act(() => dialog.getByRole('button', { name: 'Close' }).focus())
  await waitFor(() =>
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument()
  )

  const summary = dialog.getByRole('region', { name: 'Sensitive data audit' })
  await user.hover(within(summary).getByRole('button', { name: 'API key' }))
  expect(highlighted()).toBe('QA-42QB-17')
})

it('reveals a focused original match below the folded preview and shows its rule', async () => {
  const first = 'qa@example.test'
  const last = 'CASE-77'
  const text = [first, ...Array(9).fill('Retained line.'), last].join('\n')
  mockRecordReads({
    ...basicRecord,
    input: [
      {
        role: 'user',
        kind: 'text',
        text,
        truncated: false,
        ranges: [
          { start: 0, end: first.length, category: 'email' },
          {
            start: text.indexOf(last),
            end: text.length,
            category: 'custom',
            rule: 'Incident code',
          },
        ],
      },
    ],
    audit: {
      mode: 'audit',
      group: 'staff',
      findings: [
        { category: 'email', rule: 'email' },
        { category: 'custom', rule: 'Incident code' },
      ].map((finding) => ({
        ...finding,
        path: '/messages/0/content',
        role: 'user',
        count: 1,
      })),
      attempts: [],
    },
  })
  renderViewer()
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'Details' }))
  const dialog = within(await screen.findByRole('dialog'))
  const input = within(await dialog.findByRole('region', { name: 'Input' }))
  const preview = input.getByText(/Retained line\./)
  const visible = input.getByText(first)
  const clipped = input.getByText(last)
  const scrollIntoView = vi.fn()
  Object.defineProperty(clipped, 'scrollIntoView', { value: scrollIntoView })
  const expand = input.getByRole('button', { name: 'Show all' })
  vi.spyOn(preview, 'getBoundingClientRect').mockReturnValue(
    new DOMRect(0, 0, 600, 310)
  )
  vi.spyOn(visible, 'getBoundingClientRect').mockReturnValue(
    new DOMRect(0, 0, 100, 20)
  )
  vi.spyOn(clipped, 'getBoundingClientRect').mockReturnValue(
    new DOMRect(0, 290, 80, 20)
  )

  act(() => visible.focus())
  expect(expand).toHaveAttribute('aria-expanded', 'false')
  await user.tab()
  expect(clipped).toHaveFocus()
  expect(expand).toHaveAttribute('aria-expanded', 'true')
  expect(await screen.findByRole('tooltip')).toHaveTextContent('Incident code')
  await waitFor(() =>
    expect(scrollIntoView).toHaveBeenCalledWith({
      block: 'nearest',
      inline: 'nearest',
    })
  )
})

it('previews overlapping request exceptions without reply masking controls', async () => {
  const savedReplySetting = { mask_replies: true }
  mockAuditSettingsReads({
    ...savedReplySetting,
    default_mode: 'block',
    exceptions: [
      { scope: 'account_group', value: 'engineering', mode: 'audit' },
      { scope: 'channel', value: '17', mode: 'replace' },
    ],
  })
  renderViewer()
  await userEvent.click(screen.getByRole('button', { name: 'Audit settings' }))
  const dialog = within(
    await screen.findByRole('dialog', { name: 'Audit settings' })
  )
  await userEvent.click(
    await dialog.findByRole('button', { name: /View handling example/ })
  )
  await userEvent.click(dialog.getByRole('button', { name: 'engineering' }))
  expect(dialog.getByLabelText('Sent to the model')).toHaveTextContent(
    '13800000000'
  )
  await userEvent.click(dialog.getByRole('button', { name: '#17' }))
  expect(dialog.getByLabelText('Sent to the model')).toHaveTextContent(
    '[REDACTED]'
  )
  expect(dialog.getByText(/The strictest matching action/)).toBeVisible()
  expect(
    dialog.queryByRole('switch', {
      name: 'Mask sensitive data in model replies',
    })
  ).not.toBeInTheDocument()
  expect(
    dialog.queryByLabelText('Returned to the user')
  ).not.toBeInTheDocument()
  await userEvent.click(dialog.getByRole('button', { name: /Detection rules/ }))
  await userEvent.click(
    dialog.getByRole('button', { name: /Replacement settings/ })
  )
  fireEvent.change(
    dialog.getByRole('textbox', { name: 'Default replacement text' }),
    { target: { value: 'tel:13900000000' } }
  )
  expect(dialog.getByLabelText('Sent to the model')).toHaveTextContent(
    'Not sent'
  )
  expect(
    dialog.getByText('Outbound content contains sensitive data')
  ).toBeVisible()
  await userEvent.click(dialog.getByRole('checkbox', { name: 'Phone number' }))
  expect(dialog.getByLabelText('Sent to the model')).toHaveTextContent(
    '13800000000'
  )
})

it('preserves legacy policy when saving retention and removes legacy fields only after opting in', async () => {
  const legacy = {
    ...basePolicy,
    version: 1 as const,
    profiles: [{ id: 'old', config: { replies: true } }],
    channel_profile_order: { '17': ['old'] },
  }
  mockAuditSettingsReads(legacy)
  const put = vi.spyOn(api, 'put').mockImplementation(async (_url, data) => ({
    data: { success: true, data },
  }))
  renderViewer()
  const trigger = screen.getByRole('button', { name: 'Audit settings' })
  await userEvent.click(trigger)
  const first = within(
    await screen.findByRole('dialog', { name: 'Audit settings' })
  )
  expect(
    await first.findByRole('combobox', { name: 'Sensitive data handling' })
  ).toBeDisabled()
  await userEvent.click(first.getByRole('tab', { name: 'Retention period' }))
  fireEvent.change(
    first.getByRole('spinbutton', { name: 'Conversation body retention' }),
    { target: { value: '5' } }
  )
  await userEvent.click(first.getByRole('button', { name: 'Save' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(
      '/api/conversation-retention/audit-settings',
      { policy: legacy, retention: { ...retention, body_retention_days: 5 } }
    )
  )
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  await userEvent.click(trigger)
  const next = within(
    await screen.findByRole('dialog', { name: 'Audit settings' })
  )
  await userEvent.click(
    await next.findByRole('button', { name: 'Switch to unified rules' })
  )
  await userEvent.selectOptions(
    next.getByRole('combobox', { name: 'Sensitive data handling' }),
    'replace'
  )
  await userEvent.click(next.getByRole('button', { name: 'Save' }))
  await waitFor(() =>
    expect(put).toHaveBeenLastCalledWith(
      '/api/conversation-retention/audit-settings',
      { policy: { ...basePolicy, default_mode: 'replace' }, retention }
    )
  )
})

it('selects an exception from the user list group cache and accepts an unlisted channel ID', async () => {
  const get = mockAuditSettingsReads()
  const client = new QueryClient()
  client.setQueryData(['groups'], { success: true, data: ['engineering'] })
  renderViewer(10, undefined, {}, client)
  await userEvent.click(screen.getByRole('button', { name: 'Audit settings' }))
  const settings = within(
    await screen.findByRole('dialog', { name: 'Audit settings' })
  )
  await userEvent.click(
    await settings.findByRole('button', { name: /Scope exceptions/ })
  )
  await userEvent.click(settings.getByRole('button', { name: 'Add exception' }))
  const editor = within(
    await screen.findByRole('dialog', { name: 'Add exception' })
  )
  await userEvent.click(editor.getByRole('combobox', { name: 'Account group' }))
  await userEvent.click(
    await editor.findByRole('option', { name: 'engineering' })
  )
  await userEvent.click(editor.getByRole('button', { name: 'Apply' }))
  expect(
    settings.getByRole('button', { name: 'Edit engineering' })
  ).toBeVisible()
  expect(get).not.toHaveBeenCalledWith('/api/group/')
  await userEvent.click(settings.getByRole('button', { name: 'Add exception' }))
  const channelEditor = within(
    await screen.findByRole('dialog', { name: 'Add exception' })
  )
  await userEvent.selectOptions(
    channelEditor.getByRole('combobox', { name: 'Scope' }),
    'channel'
  )
  await userEvent.type(
    channelEditor.getByRole('combobox', { name: 'Channel' }),
    '101'
  )
  await userEvent.click(channelEditor.getByRole('button', { name: 'Apply' }))
  expect(settings.getByRole('button', { name: 'Edit 101' })).toHaveTextContent(
    '#101'
  )
})

it('previews both the full model name and its base model policy', async () => {
  mockAuditSettingsReads({
    default_mode: 'off',
    exceptions: [
      { scope: 'model', value: 'a@private', mode: 'block' },
      {
        scope: 'model',
        value: 'a@private@thinking:on@custom_2:x',
        mode: 'audit',
      },
    ],
  })
  renderViewer()
  await userEvent.click(screen.getByRole('button', { name: 'Audit settings' }))
  const dlg = within(
    await screen.findByRole('dialog', { name: 'Audit settings' })
  )
  await userEvent.click(
    await dlg.findByRole('button', { name: /View handling example/ })
  )
  await userEvent.click(
    dlg.getByRole('button', { name: 'a@private@thinking:on@custom_2:x' })
  )
  expect(dlg.getByLabelText('Sent to the model')).toHaveTextContent('Not sent')
  expect(dlg.getByText(/The strictest matching action/)).toBeVisible()
})

it('finds channels outside the first page by name and resolves saved channel IDs', async () => {
  const policy = {
    ...basePolicy,
    exceptions: [{ scope: 'channel', value: '171', mode: 'audit' }],
  }
  vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    if (url.endsWith('/audit-settings')) {
      return { data: { success: true, data: { policy, retention } } }
    }
    if (url.endsWith('/models') || url === '/api/group/') {
      return { data: { success: true, data: [] } }
    }
    if (url === '/api/channel/171') {
      return {
        data: { success: true, data: { id: 171, name: 'Saved endpoint' } },
      }
    }
    const params = config?.params as { keyword?: string } | undefined
    const items =
      url === '/api/channel/search' && params?.keyword === 'archive'
        ? [{ id: 243, name: 'Archive endpoint' }]
        : []
    return { data: { success: true, data: { items, total: items.length } } }
  })
  renderViewer()
  await userEvent.click(screen.getByRole('button', { name: 'Audit settings' }))
  const dlg = within(
    await screen.findByRole('dialog', { name: 'Audit settings' })
  )
  await userEvent.click(
    await dlg.findByRole('button', { name: /Scope exceptions/ })
  )
  await userEvent.click(dlg.getByRole('button', { name: 'Add exception' }))
  const editor = within(
    await screen.findByRole('dialog', { name: 'Add exception' })
  )
  await userEvent.selectOptions(
    editor.getByRole('combobox', { name: 'Scope' }),
    'channel'
  )
  await userEvent.type(
    editor.getByRole('combobox', { name: 'Channel' }),
    'archive'
  )
  await userEvent.click(
    await editor.findByRole('option', { name: 'Archive endpoint (#243)' })
  )
  await userEvent.click(editor.getByRole('button', { name: 'Apply' }))
  expect(dlg.getByRole('button', { name: 'Edit 243' })).toBeVisible()
  expect(dlg.getByRole('button', { name: 'Edit 171' })).toHaveTextContent(
    'Saved endpoint'
  )
})

it('shows actual reply evidence when request filtering is off', async () => {
  mockRecordReads({
    ...basicRecord,
    audit: {
      mode: 'off',
      group: 'default',
      findings: [
        {
          rule: 'email',
          category: 'email',
          path: 'reply',
          action: 'replaced',
          count: 1,
        },
      ],
      attempts: [],
    },
  })
  renderViewer()
  await userEvent.click(await screen.findByRole('button', { name: 'Details' }))
  const summary = within(
    await screen.findByRole('region', { name: 'Sensitive data audit' })
  )
  expect(summary.getByText('Matches in model replies (1)')).toBeVisible()
})

it('labels the phone-only result when other enabled rules can block the replacement', async () => {
  mockAuditSettingsReads({
    categories: ['email', 'phone'],
    default_mode: 'replace',
    final_check: 'reject',
    replacement: 'help@example.org',
  })
  renderViewer()
  await userEvent.click(screen.getByRole('button', { name: 'Audit settings' }))
  const dlg = within(
    await screen.findByRole('dialog', { name: 'Audit settings' })
  )
  await userEvent.click(
    await dlg.findByRole('button', { name: /View handling example/ })
  )
  expect(dlg.queryByLabelText('Sent to the model')).toBeNull()
  expect(dlg.getByLabelText('Phone rule result')).toHaveTextContent(
    'help@example.org'
  )
})
