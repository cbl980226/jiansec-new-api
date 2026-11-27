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
import { toast } from 'sonner'

import {
  BadgeListCell,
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
  privacyActionColors,
  privacyActionLabels,
  privacyCategoryLabel,
} from '../audit-policy'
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
import { HitStatistics } from './hit-statistics'
import { RecordFilters } from './record-filters'
import { RecordSheet } from './record-sheet'

type ListedRecord = ConversationSummary | PrivacyHit
const emptyRecords: ListedRecord[] = []
// Keep the shared columns aligned as the remaining columns change between views.
const columnWidths: Record<string, string> = {
  title: 'w-[25rem]',
  created_at: 'w-40',
  username: 'w-[7.5rem]',
  categories: 'w-[10.75rem]',
  protocol: 'w-32',
  rules: 'w-40',
  mode: 'w-[5.5rem]',
  tool: 'w-[7.5rem]',
  actions: 'w-24',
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
  const query = useQuery<ConversationPage<ListedRecord>>({
    queryKey: [
      'conversation-retention',
      userId,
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
      id: 'rules',
      header: t('Matched rules'),
      cell: ({ row }) => {
        const rules = 'rules' in row.original ? row.original.rules : undefined
        if (!rules?.length) return '—'
        return (
          <BadgeListCell
            expandable
            max={1}
            items={rules.map((rule) => (
              <Badge key={rule} variant='outline'>
                {rule}
              </Badge>
            ))}
          />
        )
      },
    },
    {
      id: 'categories',
      header: t('Privacy category'),
      cell: ({ row }) =>
        'categories' in row.original && (
          <div className='w-[8.75rem] max-w-full'>
            <BadgeListCell
              fitWidth
              expandable
              items={row.original.categories.map((category) => (
                <Badge
                  key={category}
                  variant='secondary'
                  className='bg-info/10 text-info'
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
          <span className='text-muted-foreground font-mono text-xs'>
            {row.original.mode}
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
            className='bg-muted data-[action=replaced]:bg-success/10 data-[action=blocked]:bg-destructive/10'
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
        <TruncatedCell className='max-w-[7.5rem]' tabIndex={0}>
          {row.original.tool || '—'}
        </TruncatedCell>
      ),
    },
  ]
  const columns: ColumnDef<ListedRecord>[] = [
    {
      accessorKey: 'title',
      header: t('Conversation'),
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
      header: privacyHits ? t('Hit time') : t('Last activity'),
      cell: ({ row }) => (
        <span className='font-mono text-xs whitespace-nowrap tabular-nums'>
          {dayjs.unix(row.original.created_at).format('YYYY-MM-DD HH:mm:ss')}
        </span>
      ),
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
          className='gap-4'
        >
          <TabsList aria-label={t('Conversation audit')}>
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
            <TabsContent value={view} className='space-y-4'>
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
                    ? '[&_table]:min-w-[92rem]'
                    : '[&_table]:min-w-[72rem]'
                )}
              >
                <DataTablePage
                  table={table}
                  columns={columns}
                  isLoading={query.isPending}
                  isFetching={query.isFetching}
                  fixedHeight={false}
                  paginationInFooter={false}
                  toolbarProps={null}
                  className='space-y-0 sm:space-y-0'
                  tableClassName='rounded-none border-0'
                  tableHeaderClassName='bg-muted/50 [&_th]:h-11 [&_th]:px-4 [&_th]:text-[13px] [&_th]:font-medium [&_th]:text-foreground'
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
                      'px-4 text-[13px]',
                      kind === 'header' && columnWidths[columnId],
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
