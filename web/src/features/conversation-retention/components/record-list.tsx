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
import { useQuery } from '@tanstack/react-query'
import type { ColumnDef } from '@tanstack/react-table'
import { type ReactNode, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  BadgeListCell,
  DataTablePage,
  TruncatedCell,
  useDataTable,
} from '@/components/data-table'
import { SectionPageLayout } from '@/components/layout'
import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'
import { toIntlLocale } from '@/i18n/languages'
import { getUserAvatarFallback, getUserAvatarStyle } from '@/lib/avatar'
import dayjs from '@/lib/dayjs'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import { getRecords } from '../api'
import type { ConversationFilters, ConversationSummary } from '../types'
import { useConversationCleanup } from '../use-conversation-cleanup'
import { CleanupActions } from './cleanup-actions'
import { RecordFilters } from './record-filters'
import { RecordSheet } from './record-sheet'

const emptyRecords: ConversationSummary[] = []

// The latest request ID of a session changes as new requests arrive.
function selectionKey(row: ConversationSummary) {
  return row.conversation_key && row.session_id
    ? JSON.stringify([
        row.user_id,
        row.tool,
        row.conversation_key,
        row.session_id,
      ])
    : String(row.id)
}

export function RecordList(props: { auditSettings: ReactNode }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const userId = useAuthStore((state) => state.auth.user?.id)
  const [page, setPage] = useState<ConversationFilters>({ p: 1, page_size: 20 })
  const [draft, setDraft] = useState<
    Omit<ConversationFilters, 'p' | 'page_size'>
  >({})
  const [selected, setSelected] = useState<ConversationSummary | null>(null)
  const [selection, setSelection] = useState<Map<string, number> | null>(null)
  const cleanup = useConversationCleanup()
  const invalidRange =
    draft.start_timestamp !== undefined &&
    draft.end_timestamp !== undefined &&
    draft.start_timestamp > draft.end_timestamp
  const invalidUser =
    draft.user_id !== undefined &&
    (!Number.isInteger(draft.user_id) || draft.user_id < 1)
  const invalid = invalidRange || invalidUser
  const query = useQuery({
    queryKey: ['conversation-retention', userId, 'records', page],
    queryFn: () => getRecords(page),
    retry: false,
  })
  const records = query.isError
    ? emptyRecords
    : (query.data?.items ?? emptyRecords)
  const pageChecked =
    records.length > 0 &&
    records.every((row) => selection?.has(selectionKey(row)))
  const pagePartiallyChecked =
    !pageChecked && records.some((row) => selection?.has(selectionKey(row)))

  function toggleRows(rows: ConversationSummary[], checked: boolean) {
    if (!selection) return
    const next = new Map(selection)
    for (const row of rows) {
      const key = selectionKey(row)
      if (checked) next.set(key, row.id)
      else next.delete(key)
    }
    if (next.size > 1000) {
      toast.error(
        t('Select up to 1000 conversations or standalone requests at a time.')
      )
      return
    }
    setSelection(next)
  }

  const columns: ColumnDef<ConversationSummary>[] = [
    {
      accessorKey: 'title',
      header: t('Conversation'),
      size: 400,
      cell: ({ row }) => {
        let calls = t('Independent request')
        if (row.original.conversation_key) {
          calls =
            row.original.request_count === 1
              ? t('1 call')
              : t('{{calls}} calls', {
                  calls: formatNumber(row.original.request_count, locale),
                })
        }
        const title = row.original.title || t('No text content')
        if (selection) {
          return (
            <Label className='max-w-[25rem] min-w-0 cursor-pointer gap-3'>
              <Checkbox
                checked={selection.has(selectionKey(row.original))}
                onCheckedChange={(checked) =>
                  toggleRows([row.original], checked)
                }
              />
              <span className='sr-only'>
                {t('Select {{name}}', {
                  name: row.original.title || row.original.request_id,
                })}
              </span>
              <span aria-hidden='true' className='min-w-0'>
                <span className='block truncate text-sm font-medium'>
                  {title}
                </span>
                <span className='text-muted-foreground block text-xs leading-[18px] font-normal'>
                  {calls}
                </span>
              </span>
            </Label>
          )
        }
        return (
          <div className='min-w-0'>
            <TruncatedCell
              className='max-w-[25rem] text-sm font-medium'
              tabIndex={0}
            >
              {title}
            </TruncatedCell>
            <div className='text-muted-foreground text-xs leading-[18px]'>
              {calls}
            </div>
          </div>
        )
      },
    },
    {
      accessorKey: 'created_at',
      header: t('Last activity'),
      size: 160,
      cell: ({ row }) => (
        <span className='font-mono text-xs whitespace-nowrap tabular-nums'>
          {dayjs.unix(row.original.created_at).format('YYYY-MM-DD HH:mm:ss')}
        </span>
      ),
    },
    {
      accessorKey: 'username',
      header: t('User'),
      size: 120,
      cell: ({ row }) => {
        const username = row.original.username
        return (
          <div className='flex min-w-0 items-center gap-1.5 text-[13px]!'>
            <Avatar className='ring-border/60 size-6 shrink-0 ring-1'>
              <AvatarFallback
                className='bg-muted/50 text-[11px] font-semibold'
                style={username ? getUserAvatarStyle(username) : undefined}
              >
                {getUserAvatarFallback(username)}
              </AvatarFallback>
            </Avatar>
            <TruncatedCell
              className='text-muted-foreground max-w-[100px]'
              tabIndex={0}
            >
              {username || '—'}
            </TruncatedCell>
          </div>
        )
      },
    },
    {
      accessorKey: 'models',
      header: t('Model'),
      size: 230,
      cell: ({ row }) => (
        <BadgeListCell
          expandable
          max={1}
          items={row.original.models.map((model) => (
            <StatusBadge
              key={model}
              label={model}
              copyable={false}
              variant='neutral'
              className='bg-muted/20 text-foreground h-6 max-w-[12rem] border px-2 text-[13px] font-normal'
            />
          ))}
        />
      ),
    },
    {
      accessorKey: 'tool',
      header: t('Tool'),
      size: 120,
      cell: ({ row }) => (
        <TruncatedCell className='max-w-[7.5rem]' tabIndex={0}>
          {row.original.tool || '—'}
        </TruncatedCell>
      ),
    },
    {
      id: 'actions',
      header: () => (
        <span className={selection ? 'invisible' : undefined}>
          {t('Actions')}
        </span>
      ),
      size: 76,
      cell: ({ row }) => (
        <Button
          variant='ghost'
          size='sm'
          className={selection ? 'invisible' : undefined}
          disabled={selection !== null}
          aria-hidden={selection !== null}
          onClick={() => setSelected(row.original)}
        >
          {t('Details')}
        </Button>
      ),
    },
  ]
  const { table } = useDataTable({
    columns,
    data: records,
    getRowId: (row) => String(row.id),
    totalCount: query.isError ? 0 : (query.data?.total ?? 0),
    pagination: { pageIndex: page.p - 1, pageSize: page.page_size },
    onPaginationChange: (updater) => {
      if (query.isFetching || query.isError) return
      setPage((current) => {
        const previous = {
          pageIndex: current.p - 1,
          pageSize: current.page_size,
        }
        const next = typeof updater === 'function' ? updater(previous) : updater
        return {
          ...current,
          p: next.pageSize === current.page_size ? next.pageIndex + 1 : 1,
          page_size: next.pageSize,
        }
      })
    },
    ensurePageInRange: (pageCount) => {
      if (
        query.isSuccess &&
        !query.isFetching &&
        page.p > Math.max(1, pageCount)
      ) {
        setPage((current) => ({ ...current, p: Math.max(1, pageCount) }))
      }
    },
    enableRowSelection: false,
    enableSorting: false,
    manualFiltering: true,
    manualPagination: true,
  })
  return (
    <SectionPageLayout stackActionsOnMobile={selection !== null}>
      <SectionPageLayout.Title>
        {t('Conversation audit')}
      </SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <CleanupActions
          cleanup={cleanup}
          selection={selection}
          pageChecked={pageChecked}
          pagePartiallyChecked={pagePartiallyChecked}
          pageAvailable={records.length > 0}
          onCheckPage={(checked) => toggleRows(records, checked)}
          onEnterSelection={() => setSelection(new Map())}
          onExitSelection={() => setSelection(null)}
        />
        {!selection && props.auditSettings}
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='space-y-4'>
          <RecordFilters
            table={table}
            filters={draft}
            onChange={(patch) =>
              setDraft((previous) => ({ ...previous, ...patch }))
            }
            onReset={() => {
              if (selection) setSelection(new Map())
              setDraft({})
              setPage({ p: 1, page_size: page.page_size })
            }}
            onSearch={() => {
              if (invalid) return
              const sameFilters = (
                [
                  'user_id',
                  'start_timestamp',
                  'end_timestamp',
                  'model',
                  'tool',
                ] as const
              ).every((key) => page[key] === draft[key])
              if (page.p === 1 && sameFilters) void query.refetch()
              else {
                if (selection && !sameFilters) setSelection(new Map())
                setPage({ ...draft, p: 1, page_size: page.page_size })
              }
            }}
            isFetching={query.isFetching}
          />
          {invalid && (
            <Alert variant='destructive'>
              <AlertDescription>
                {invalidRange
                  ? t('End time must be after start time')
                  : t('Invalid conversation filters')}
              </AlertDescription>
            </Alert>
          )}
          {query.isError && (
            <Alert variant='destructive'>
              <AlertDescription>
                {t('Failed to load conversation records')}
                <Button
                  variant='outline'
                  size='sm'
                  onClick={() => void query.refetch()}
                >
                  {t('Retry')}
                </Button>
              </AlertDescription>
            </Alert>
          )}
          <div className='conversation-records-table bg-card overflow-hidden rounded-2xl border [&>div:last-child]:border-t [&>div:last-child]:px-4 [&>div:last-child]:py-3'>
            <DataTablePage
              table={table}
              columns={columns}
              isLoading={query.isPending}
              isFetching={query.isFetching}
              fixedHeight={false}
              paginationInFooter={false}
              toolbarProps={null}
              applyHeaderSize
              className='space-y-0 sm:space-y-0'
              tableClassName='rounded-none border-0'
              tableHeaderClassName='bg-muted/50 [&_th]:h-11 [&_th]:px-4 [&_th]:text-[13px] [&_th]:font-medium [&_th]:text-foreground'
              getRowClassName={(row, context) =>
                cn(
                  !context.isMobile && 'h-16',
                  (row.original.id === selected?.id ||
                    selection?.has(selectionKey(row.original))) &&
                    'bg-primary/5'
                )
              }
              getColumnClassName={(columnId) =>
                cn(
                  'px-4 text-[13px]',
                  columnId === 'title' && '[&:has([role=checkbox])]:pr-4',
                  columnId === 'actions' && 'text-right'
                )
              }
              emptyTitle={
                query.isError
                  ? t('Failed to load conversation records')
                  : t('No records')
              }
            />
          </div>
          {selected !== null && (
            <RecordSheet record={selected} onClose={() => setSelected(null)} />
          )}
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
