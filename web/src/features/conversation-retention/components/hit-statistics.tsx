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
import type { PaginationState } from '@tanstack/react-table'
import { ChevronLeft } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { toIntlLocale } from '@/i18n/languages'
import dayjs from '@/lib/dayjs'
import { formatNumber } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'

import { getRuleTypeStats } from '../api'
import { hitSourceLabels, privacyCategoryLabel } from '../audit-policy'
import { conversationQueryKeys } from '../query-keys'
import type { HitSourceFilter, RuleTypeStat } from '../types'
import { HitRequestTable } from './hit-request-table'

const firstPage: PaginationState = { pageIndex: 0, pageSize: 20 }

export function HitStatistics(props: { onBackToRules?: () => void }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const number = (n: number) => formatNumber(n, locale)
  const userId = useAuthStore((state) => state.auth.user?.id)
  const [period, setPeriod] = useState<'today' | 'week' | 'all'>('week')
  const [source, setSource] = useState<HitSourceFilter>('all')
  const [category, setCategory] = useState<string>()
  const [page, setPage] = useState(firstPage)
  const today = dayjs().startOf('day')
  const range =
    period === 'all'
      ? { period: 'all' as const }
      : {
          start_timestamp: today
            .subtract(period === 'week' ? 6 : 0, 'day')
            .unix(),
          end_timestamp: today.add(1, 'day').startOf('day').unix() - 1,
        }
  const query = useQuery({
    queryKey: [
      ...conversationQueryKeys(userId).ruleStats,
      source,
      range,
      category,
      page,
    ],
    queryFn: () =>
      getRuleTypeStats({
        source,
        ...range,
        category,
        p: page.pageIndex + 1,
        page_size: page.pageSize,
      }),
    retry: false,
  })
  function openCategory(next?: string) {
    setCategory(next)
    setPage((previous) => ({ ...previous, pageIndex: 0 }))
  }
  const current = query.data?.types.find((row) => row.category === category)
  const allSources = source === 'all'
  const showRules =
    source === 'custom' || (allSources && (current?.rule_count ?? 0) > 0)
  const categoryLabel = category ? privacyCategoryLabel(t, category) : ''
  const categoryTitle =
    source === 'all'
      ? categoryLabel
      : `${t(hitSourceLabels[source])} · ${categoryLabel}`
  return (
    <section className='space-y-5'>
      {props.onBackToRules && (
        <Button
          variant='link'
          size='sm'
          className='px-0 text-sky-700 dark:text-sky-300'
          onClick={props.onBackToRules}
        >
          <ChevronLeft aria-hidden='true' />
          {t('Back to detection rules')}
        </Button>
      )}
      <div className='flex flex-wrap items-start justify-between gap-4'>
        <div className='space-y-1.5'>
          {category && (
            <Button
              variant='link'
              size='sm'
              className='px-0 text-sky-700 dark:text-sky-300'
              onClick={() => openCategory()}
            >
              <ChevronLeft aria-hidden='true' className='rtl:rotate-180' />
              {t('Hit statistics')}
            </Button>
          )}
          <h2 className='text-lg font-semibold'>
            {category ? categoryTitle : t('Hits by privacy category')}
          </h2>
          {!category && query.data && (
            <p className='text-muted-foreground text-sm'>
              {t('Matched requests')}{' '}
              <strong className='text-foreground font-semibold tabular-nums'>
                {number(query.data.request_count)}
              </strong>
            </p>
          )}
        </div>
        <div className='space-y-1.5 sm:text-end'>
          <div className='flex flex-wrap items-center gap-2 sm:justify-end'>
            {!category && (
              <NativeSelect
                aria-label={t('Detection source')}
                value={source}
                onChange={(e) => {
                  setSource(e.currentTarget.value as HitSourceFilter)
                  openCategory()
                }}
              >
                <NativeSelectOption value='all'>
                  {t('All detection sources')}
                </NativeSelectOption>
                {Object.entries(hitSourceLabels).map(([value, label]) => (
                  <NativeSelectOption key={value} value={value}>
                    {t(label)}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            )}
            <Tabs
              value={period}
              onValueChange={(value) => {
                if (value === 'today' || value === 'week' || value === 'all') {
                  setPeriod(value)
                  openCategory(category)
                }
              }}
            >
              <TabsList aria-label={t('Time range')}>
                <TabsTrigger value='today'>{t('Today')}</TabsTrigger>
                <TabsTrigger value='week'>{t('Last 7 days')}</TabsTrigger>
                <TabsTrigger value='all'>{t('All')}</TabsTrigger>
              </TabsList>
            </Tabs>
          </div>
          {period === 'all' && (
            <p className='text-muted-foreground text-xs'>
              {t('Includes verifiable hits from retained requests.')}
            </p>
          )}
        </div>
      </div>
      {query.isPending && <LoadingState />}
      {query.isError && (
        <ErrorState
          title={t('Failed to load hit statistics')}
          onRetry={() => void query.refetch()}
        />
      )}
      {query.data &&
        !query.isError &&
        (!category ? (
          <StaticDataTable
            data={query.data.types}
            getRowKey={(r) => r.category}
            emptyContent={t('No matching requests')}
            columns={[
              {
                id: 'category',
                header: t('Privacy category'),
                cell: (r) => privacyCategoryLabel(t, r.category),
              },
              {
                id: 'requests',
                header: t('Matched requests'),
                cell: (r) => number(r.request_count),
              },
              {
                id: 'locations',
                header: allSources ? t('Detection hits') : t('Match locations'),
                cell: (r) => number(r.hit_count),
              },
              ...(source === 'custom'
                ? [
                    {
                      id: 'rules',
                      header: t('Number of matching rules'),
                      cell: (r: RuleTypeStat) => number(r.rule_count),
                    },
                  ]
                : []),
              {
                id: 'actions',
                header: t('Actions'),
                cell: (r) =>
                  r.request_count ? (
                    <Button
                      variant='link'
                      size='sm'
                      className='px-0 text-sky-700 dark:text-sky-300'
                      onClick={() => openCategory(r.category)}
                    >
                      {t('View details')}
                    </Button>
                  ) : (
                    '—'
                  ),
              },
            ]}
          />
        ) : (
          <>
            <dl className='bg-muted/30 inline-flex flex-wrap items-center gap-y-2 divide-x rounded-lg border px-1.5 py-2'>
              {[
                {
                  label: t('Matched requests'),
                  value: current?.request_count ?? 0,
                },
                {
                  label: allSources
                    ? t('Detection hits')
                    : t('Match locations'),
                  value: current?.hit_count ?? 0,
                },
                ...(showRules
                  ? [
                      {
                        label: t('Number of matching rules'),
                        value: current?.rule_count ?? 0,
                      },
                    ]
                  : []),
              ].map((m) => (
                <div key={m.label} className='flex items-baseline gap-1.5 px-3'>
                  <dt className='text-muted-foreground text-xs'>{m.label}</dt>
                  <dd className='text-2xl leading-none font-semibold tabular-nums'>
                    {number(m.value)}
                  </dd>
                </div>
              ))}
            </dl>
            {showRules && (
              <div className='space-y-2'>
                <h3 className='font-medium'>{t('Matched rules')}</h3>
                <StaticDataTable
                  data={query.data.rules}
                  getRowKey={(r) => r.name}
                  emptyContent={t('No matching requests')}
                  columns={[
                    { id: 'rule', header: t('Rule name'), cell: (r) => r.name },
                    {
                      id: 'requests',
                      header: t('Matched requests'),
                      cell: (r) => number(r.request_count),
                    },
                    {
                      id: 'locations',
                      header: t('Match locations'),
                      cell: (r) => number(r.hit_count),
                    },
                  ]}
                />
              </div>
            )}
            <HitRequestTable
              allSources={allSources}
              category={categoryLabel}
              rows={query.data.requests}
              total={query.data.total}
              page={page}
              onPageChange={setPage}
            />
          </>
        ))}
    </section>
  )
}
