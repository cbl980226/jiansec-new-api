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
import type {
  ColumnDef,
  OnChangeFn,
  PaginationState,
} from '@tanstack/react-table'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { DataTablePage, useDataTable } from '@/components/data-table'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import dayjs from '@/lib/dayjs'
import { formatNumber } from '@/lib/format'

import {
  hitSourceLabels,
  privacyActionColors,
  privacyActionLabels,
  privacyActionBackgrounds,
} from '../audit-policy'
import type { HitRequest } from '../types'
import { RecordSheet } from './record-sheet'

export function HitRequestTable(props: {
  allSources: boolean
  category: string
  rows: HitRequest[]
  total: number
  page: PaginationState
  onPageChange: OnChangeFn<PaginationState>
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [open, setOpen] = useState<{
    row: HitRequest
    title: string
    trigger: HTMLElement
  } | null>(null)
  const columns = useMemo<ColumnDef<HitRequest>[]>(
    () => [
      {
        accessorKey: 'title',
        header: t('Request summary'),
        cell: ({ row }) => {
          const r = row.original
          const title =
            r.title ||
            t('{{category}} hit record', { category: props.category })
          return (
            <div className='flex max-w-md min-w-40 flex-col items-start gap-0.5'>
              <Button
                variant='link'
                size='sm'
                className='h-auto max-w-full justify-start p-0 text-start text-sky-700 dark:text-sky-300'
                onClick={(e) =>
                  setOpen({ row: r, title, trigger: e.currentTarget })
                }
              >
                <span className='truncate'>{title}</span>
              </Button>
              <span className='text-muted-foreground text-xs'>
                {[r.username, r.group].filter(Boolean).join(' · ') || '—'}
              </span>
            </div>
          )
        },
      },
      {
        accessorKey: 'model',
        header: t('Called model'),
        cell: ({ row }) => row.original.model || '—',
      },
      ...(props.allSources
        ? [
            {
              id: 'sources',
              header: t('Detection source'),
              cell: ({ row }) => (
                <div className='flex flex-wrap gap-x-2 gap-y-1'>
                  {row.original.sources.map((source) => (
                    <span key={source} className='whitespace-nowrap'>
                      {t(hitSourceLabels[source])}
                    </span>
                  ))}
                </div>
              ),
            } satisfies ColumnDef<HitRequest>,
          ]
        : []),
      {
        accessorKey: 'created_at',
        header: t('Request time'),
        cell: ({ row }) => (
          <span className='whitespace-nowrap tabular-nums'>
            {dayjs.unix(row.original.created_at).format('YYYY-MM-DD HH:mm')}
          </span>
        ),
      },
      {
        accessorKey: 'action',
        header: t('Handling result'),
        cell: ({ row }) => (
          <StatusBadge
            copyable={false}
            variant={privacyActionColors[row.original.action]}
            className={privacyActionBackgrounds[row.original.action]}
            label={t(privacyActionLabels[row.original.action])}
          />
        ),
      },
      {
        accessorKey: 'hit_count',
        header: props.allSources ? t('Detection hits') : t('Match locations'),
        cell: ({ row }) => formatNumber(row.original.hit_count, locale),
      },
    ],
    [props.allSources, props.category, t, locale]
  )
  const { table } = useDataTable({
    columns,
    data: props.rows,
    totalCount: props.total,
    getRowId: (r) => String(r.record_id),
    pagination: props.page,
    onPaginationChange: props.onPageChange,
    ensurePageInRange: (pages) => {
      const pageIndex = Math.max(0, pages - 1)
      if (props.page.pageIndex > pageIndex) {
        props.onPageChange({ ...props.page, pageIndex })
      }
    },
    manualPagination: true,
    enableSorting: false,
    enableRowSelection: false,
  })
  return (
    <div className='space-y-3'>
      <h3 className='font-medium'>{t('Matching requests')}</h3>
      <DataTablePage
        table={table}
        columns={columns}
        toolbarProps={null}
        fixedHeight={false}
        emptyTitle={t('No matching requests')}
      />
      {open && (
        <RecordSheet
          privacyHit
          onClose={() => setOpen(null)}
          record={{
            id: open.row.record_id,
            title: open.title,
            username: open.row.username,
            created_at: open.row.created_at,
          }}
          hit={{
            model: open.row.model,
            group: open.row.group,
            trigger: open.trigger,
            summary: (
              <div className='bg-muted/30 space-y-3 rounded-xl border p-4'>
                <StatusBadge
                  copyable={false}
                  variant={privacyActionColors[open.row.action]}
                  className={privacyActionBackgrounds[open.row.action]}
                  label={t(privacyActionLabels[open.row.action])}
                />
                <p className='border-t pt-3 text-sm'>
                  {open.row.sources
                    .map((source) => t(hitSourceLabels[source]))
                    .join(' · ')}{' '}
                  · {props.category} ·{' '}
                  {props.allSources
                    ? t('Detection hits')
                    : t('Match locations')}{' '}
                  <span className='tabular-nums'>
                    {formatNumber(open.row.hit_count, locale)}
                  </span>
                </p>
                {open.row.rules.length > 0 && (
                  <p className='text-muted-foreground text-xs'>
                    {t('Matched rules')} · {open.row.rules.join(', ')}
                  </p>
                )}
              </div>
            ),
          }}
        />
      )}
    </div>
  )
}
