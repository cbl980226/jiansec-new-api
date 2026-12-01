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
import type { TFunction } from 'i18next'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  BadgeListCell,
  DataTableCardGrid,
  DataTablePage,
  DataTableRow,
  TruncatedCell,
  useDataTable,
} from '@/components/data-table'
import { SectionPageLayout } from '@/components/layout'
import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { toIntlLocale } from '@/i18n/languages'
import { getUserAvatarFallback, getUserAvatarStyle } from '@/lib/avatar'
import dayjs from '@/lib/dayjs'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import { getPrivacyHits, getRecords } from '../api'
import {
  auditModeLabels,
  privacyActionColors,
  privacyActionLabels,
  privacyCategoryLabel,
} from '../audit-policy'
import { conversationQueryKeys } from '../query-keys'
import type {
  AuditSettings,
  ConversationFilters,
  ConversationPage,
  ConversationSummary,
  PrivacyHit,
} from '../types'
import { useConversationCleanup } from '../use-conversation-cleanup'
import { AuditSettingsDialog } from './audit-policy-settings'
import { CleanupActions } from './cleanup-actions'
import { ConversationMobileCard } from './conversation-mobile-card'
import { HitStatistics } from './hit-statistics'
import { RecordFilters } from './record-filters'
import { RecordSheet } from './record-sheet'

type ListedRecord = ConversationSummary | PrivacyHit
const emptyRecords: ListedRecord[] = []
const sessionColumnWidths: Record<string, string> = {
  created_at: 'w-40',
  username: 'w-[7.5rem]',
  models: 'w-48',
  tool: 'w-24',
  actions: 'w-24',
}
const hitColumnWidths: Record<string, string> = {
  created_at: 'w-40',
  username: 'w-24',
  protocol: 'w-24 min-[1400px]:w-[7.5rem]',
  categories: 'w-32 min-[1400px]:w-40',
  mode: 'w-[5.5rem] min-[1400px]:w-[6.5rem]',
  action: 'w-28 min-[1400px]:w-[8.5rem]',
  actions: 'w-[6.5rem]',
}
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

function conversationCallLabel(
  row: ConversationSummary,
  t: TFunction,
  locale: string | undefined
) {
  if (!row.conversation_key) return t('Independent request')
  if (row.request_count === 1) return t('1 call')
  return t('{{calls}} calls', {
    calls: formatNumber(row.request_count, locale),
  })
}

export function RecordList(props: {
  openRetentionSettings?: boolean
  onRetentionSettingsClose?: () => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const userId = useAuthStore((state) => state.auth.user?.id)
  const [view, setView] = useState<'all' | 'hits' | 'stats'>('all')
  const [settingsDraft, setSettingsDraft] = useState<AuditSettings | null>(null)
  const [returnFromStats, setReturnFromStats] = useState<typeof view | null>(
    null
  )
  const privacyHits = view === 'hits'
  const [page, setPage] = useState<ConversationFilters>({ p: 1, page_size: 20 })
  const [draft, setDraft] = useState<
    Omit<ConversationFilters, 'p' | 'page_size'>
  >({})
  const [selected, setSelected] = useState<ListedRecord | null>(null)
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
  const query = useQuery<ConversationPage<ListedRecord>>({
    queryKey: [
      ...conversationQueryKeys(userId).retained,
      privacyHits ? 'privacy-hits' : 'records',
      page,
    ],
    queryFn: () => (privacyHits ? getPrivacyHits(page) : getRecords(page)),
    enabled: view !== 'stats',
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

  const hitColumns: ColumnDef<ListedRecord>[] = [
    {
      accessorKey: 'protocol',
      header: t('Request type'),
      cell: ({ row }) => (
        <TruncatedCell tabIndex={0}>
          {row.original.protocol || '—'}
        </TruncatedCell>
      ),
    },
    {
      id: 'categories',
      header: t('Privacy category'),
      cell: ({ row }) =>
        'categories' in row.original && (
          <div className='min-w-0'>
            <BadgeListCell
              fitWidth
              expandable
              expandLabel={t('Privacy category')}
              items={row.original.categories.map((category) => (
                <Badge
                  key={category}
                  variant='secondary'
                  className='bg-info/10 text-info h-auto min-h-5 max-w-full [overflow-wrap:anywhere] whitespace-normal'
                >
                  {privacyCategoryLabel(t, category)}
                </Badge>
              ))}
            />
          </div>
        ),
    },
    {
      id: 'mode',
      header: t('Policy mode'),
      cell: ({ row }) =>
        'mode' in row.original && (
          <span className='text-muted-foreground text-xs leading-tight [overflow-wrap:anywhere] whitespace-normal'>
            {t(auditModeLabels[row.original.mode])}
          </span>
        ),
    },
    {
      id: 'action',
      header: t('Handling result'),
      cell: ({ row }) =>
        'action' in row.original && (
          <StatusBadge
            variant={privacyActionColors[row.original.action]}
            type='badge'
            copyable={false}
            className='bg-muted data-[action=replaced]:bg-success/10 data-[action=blocked]:bg-destructive/10 h-auto min-h-5 py-0.5 [&>span]:leading-tight [&>span]:[overflow-wrap:anywhere] [&>span]:whitespace-normal'
            data-action={row.original.action}
            label={t(privacyActionLabels[row.original.action])}
          />
        ),
    },
  ]
  const sessionColumns: ColumnDef<ListedRecord>[] = [
    {
      accessorKey: 'models',
      header: t('Model'),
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
      cell: ({ row }) => (
        <TruncatedCell tabIndex={0}>{row.original.tool || '—'}</TruncatedCell>
      ),
    },
  ]
  const columns: ColumnDef<ListedRecord>[] = [
    {
      accessorKey: 'title',
      header: t('Conversation'),
      cell: ({ row }) => {
        const calls = conversationCallLabel(row.original, t, locale)
        const title = row.original.title || t('No text content')
        if (selection) {
          return (
            <Label className='w-full min-w-0 cursor-pointer gap-3'>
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
              className='text-sm font-medium'
              contentClassName={
                privacyHits
                  ? 'line-clamp-2 [overflow-wrap:anywhere] whitespace-normal'
                  : undefined
              }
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
      header: privacyHits ? t('Hit time') : t('Last activity'),
      cell: ({ row }) => {
        const timestamp = dayjs.unix(row.original.created_at)
        return (
          <time
            dateTime={timestamp.toISOString()}
            className='font-mono text-xs whitespace-nowrap tabular-nums'
          >
            {timestamp.format('YYYY-MM-DD HH:mm:ss')}
          </time>
        )
      },
    },
    {
      accessorKey: 'username',
      header: t('User'),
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
    ...(privacyHits ? hitColumns : sessionColumns),
    {
      id: 'actions',
      header: () => (
        <span className={selection ? 'invisible' : undefined}>
          {t('Actions')}
        </span>
      ),
      cell: ({ row }) => (
        <Button
          variant='ghost'
          size='sm'
          className={selection ? 'invisible' : undefined}
          disabled={selection !== null}
          aria-hidden={selection !== null}
          onClick={() => setSelected(row.original)}
        >
          {privacyHits ? t('View request') : t('Details')}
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
  const emptyTitle = query.isError
    ? t('Failed to load conversation records')
    : t('No records')
  return (
    <SectionPageLayout stackActionsOnMobile={selection !== null}>
      <SectionPageLayout.Title>
        {t('Conversation audit')}
      </SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        {view === 'all' && (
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
        )}
        {!selection && (
          <AuditSettingsDialog
            {...props}
            resumeDraft={returnFromStats ? null : settingsDraft}
            onDiscardDraft={() => {
              setSettingsDraft(null)
              setReturnFromStats(null)
            }}
            onViewStats={(draft) => {
              setSettingsDraft(draft)
              setReturnFromStats(view)
              setView('stats')
            }}
          />
        )}
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <Tabs
          value={view}
          onValueChange={(value) => {
            if (value !== 'all' && value !== 'hits' && value !== 'stats') return
            setSettingsDraft(null)
            setReturnFromStats(null)
            setView(value)
            setSelected(null)
            setSelection(null)
            setDraft({})
            setPage({ p: 1, page_size: page.page_size })
          }}
          className='gap-3 sm:gap-4'
        >
          <TabsList
            aria-label={t('Conversation audit')}
            className='max-sm:grid max-sm:min-h-8 max-sm:w-full max-sm:grid-cols-3 max-sm:items-stretch max-sm:group-data-horizontal/tabs:h-auto max-sm:[&>[role=tab]]:h-auto max-sm:[&>[role=tab]]:[overflow-wrap:anywhere] max-sm:[&>[role=tab]]:whitespace-normal'
          >
            <TabsTrigger value='all'>{t('All conversations')}</TabsTrigger>
            <TabsTrigger value='hits'>{t('Privacy hits')}</TabsTrigger>
            <TabsTrigger value='stats'>{t('Hit statistics')}</TabsTrigger>
          </TabsList>
          {view === 'stats' ? (
            <TabsContent value='stats'>
              <HitStatistics
                onBackToRules={
                  returnFromStats
                    ? () => {
                        setView(returnFromStats)
                        setReturnFromStats(null)
                      }
                    : undefined
                }
              />
            </TabsContent>
          ) : (
            <TabsContent value={view} className='space-y-3 sm:space-y-4'>
              <RecordFilters
                privacyHits={privacyHits}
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
                      'username',
                      'category',
                      'mode',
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
              <div
                className={cn(
                  'conversation-records-table bg-card overflow-hidden rounded-2xl border [&_table]:table-fixed [&>div:last-child]:border-t [&>div:last-child]:px-4 [&>div:last-child]:py-3',
                  privacyHits
                    ? '[&_table]:min-w-[58rem]'
                    : '[&_table]:min-w-[72rem]'
                )}
              >
                <DataTablePage
                  table={table}
                  columns={columns}
                  isLoading={query.isPending}
                  isFetching={query.isFetching}
                  fixedHeight={false}
                  mobile={
                    <DataTableCardGrid
                      table={table}
                      isLoading={query.isPending}
                      emptyTitle={emptyTitle}
                      gridClassName='grid grid-cols-1'
                      getRowClassName={(row) =>
                        cn(
                          'border-border/70 rounded-none border-0 border-b px-3.5 py-3 last:border-b-0',
                          selection?.has(selectionKey(row.original)) &&
                            'bg-primary/5'
                        )
                      }
                      renderCard={(row) => (
                        <ConversationMobileCard
                          row={row}
                          calls={conversationCallLabel(row.original, t, locale)}
                          checked={selection?.has(selectionKey(row.original))}
                          onCheckedChange={(checked) =>
                            toggleRows([row.original], checked)
                          }
                          onOpen={() => setSelected(row.original)}
                        />
                      )}
                    />
                  }
                  paginationInFooter={false}
                  toolbarProps={null}
                  className='space-y-0 sm:space-y-0'
                  tableClassName='rounded-none border-0'
                  tableHeaderClassName='bg-muted/50 [&_th]:h-11 [&_th]:text-[13px] [&_th]:font-medium [&_th]:text-foreground'
                  renderRow={
                    privacyHits
                      ? (row, helpers) => (
                          <DataTableRow
                            key={row.id}
                            row={row}
                            className='h-16 cursor-pointer'
                            getColumnClassName={(id) =>
                              helpers.getCellClassName(id)
                            }
                            onClick={(event) => {
                              if (
                                !event.currentTarget.contains(
                                  event.target as Node
                                ) ||
                                (event.target as Element).closest(
                                  'button, a, [role="button"]'
                                )
                              ) {
                                return
                              }
                              setSelected(row.original)
                            }}
                          />
                        )
                      : undefined
                  }
                  getRowClassName={(row, context) =>
                    cn(
                      !context.isMobile && 'h-16',
                      (row.original.id === selected?.id ||
                        selection?.has(selectionKey(row.original))) &&
                        'bg-primary/5'
                    )
                  }
                  getColumnClassName={(columnId, kind) =>
                    cn(
                      'text-[13px]',
                      privacyHits ? 'px-2.5' : 'px-4',
                      kind === 'header' &&
                        (privacyHits ? hitColumnWidths : sessionColumnWidths)[
                          columnId
                        ],
                      privacyHits &&
                        kind === 'header' &&
                        'leading-tight [overflow-wrap:anywhere] whitespace-normal',
                      privacyHits &&
                        columnId === 'actions' &&
                        '[&_button]:h-auto [&_button]:min-h-7 [&_button]:max-w-full [&_button]:py-1 [&_button]:whitespace-normal',
                      columnId === 'title' && '[&:has([role=checkbox])]:pr-4',
                      columnId === 'actions' && 'text-right'
                    )
                  }
                  emptyTitle={emptyTitle}
                />
              </div>
              {selected !== null && (
                <RecordSheet
                  privacyHit={privacyHits}
                  record={selected}
                  onClose={() => setSelected(null)}
                />
              )}
            </TabsContent>
          )}
        </Tabs>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
