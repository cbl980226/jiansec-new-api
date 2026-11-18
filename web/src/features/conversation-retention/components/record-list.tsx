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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  BadgeListCell,
  DataTablePage,
  TruncatedCell,
  useDataTable,
} from '@/components/data-table'
import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { getUserAvatarFallback, getUserAvatarStyle } from '@/lib/avatar'
import dayjs from '@/lib/dayjs'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import { getRecords } from '../api'
import type { ConversationFilters, ConversationSummary } from '../types'
import { RecordFilters } from './record-filters'
import { RecordSheet } from './record-sheet'

const emptyRecords: ConversationSummary[] = []

export function RecordList() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const userId = useAuthStore((state) => state.auth.user?.id)
  const [page, setPage] = useState<ConversationFilters>({ p: 1, page_size: 20 })
  const [draft, setDraft] = useState<
    Omit<ConversationFilters, 'p' | 'page_size'>
  >({})
  const [selected, setSelected] = useState<ConversationSummary | null>(null)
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
        return (
          <div className='min-w-0'>
            <TruncatedCell
              className='max-w-[25rem] text-sm font-medium'
              tabIndex={0}
            >
              {row.original.title || t('No text content')}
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
      header: t('Actions'),
      size: 76,
      cell: ({ row }) => (
        <Button
          variant='ghost'
          size='sm'
          onClick={() => setSelected(row.original)}
        >
          {t('Details')}
        </Button>
      ),
    },
  ]
  const { table } = useDataTable({
    columns,
    data: query.isError ? emptyRecords : (query.data?.items ?? emptyRecords),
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
    enableRowSelection: false,
    enableSorting: false,
    manualFiltering: true,
    manualPagination: true,
  })
  return (
    <div className='space-y-4'>
      <RecordFilters
        table={table}
        filters={draft}
        onChange={(patch) =>
          setDraft((previous) => ({ ...previous, ...patch }))
        }
        onReset={() => {
          setDraft({})
          setPage({ p: 1, page_size: page.page_size })
        }}
        onSearch={() => {
          if (invalid) return
          const unchanged =
            page.p === 1 &&
            (
              [
                'user_id',
                'start_timestamp',
                'end_timestamp',
                'model',
                'tool',
              ] as const
            ).every((key) => page[key] === draft[key])
          if (unchanged) void query.refetch()
          else setPage({ ...draft, p: 1, page_size: page.page_size })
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
              row.original.id === selected?.id && 'bg-primary/5'
            )
          }
          getColumnClassName={(columnId) =>
            columnId === 'actions'
              ? 'px-4 text-right text-[13px]'
              : 'px-4 text-[13px]'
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
  )
}
