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
import { useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'

import { getSessionRecords } from '../api'
import { conversationQueryKeys } from '../query-keys'
import { RecordContent } from './record-content'

export function SessionRecords(props: {
  conversationKey: string
  page: number
  onPageChange: (page: number) => void
  target?: { record_id: number; ordinal: number }
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const container = useRef<HTMLDivElement>(null)
  const page = props.page
  const userId = useAuthStore((state) => state.auth.user?.id)
  const query = useQuery({
    queryKey: [
      ...conversationQueryKeys(userId).retained,
      'session',
      props.conversationKey,
      page,
    ],
    queryFn: () => getSessionRecords(props.conversationKey, page),
    gcTime: 0,
    retry: false,
  })
  useEffect(() => {
    if (!props.target || !query.data) return
    const target = container.current?.querySelector<HTMLElement>(
      `article[data-record-id="${props.target.record_id}"]`
    )
    if (target) {
      target.focus({ preventScroll: true })
      target.scrollIntoView?.({ block: 'start' })
    }
  }, [props.target, query.data])
  return (
    <div ref={container} className='space-y-6'>
      {query.isPending && <LoadingState />}
      {query.isError && (
        <ErrorState
          title={t('Failed to load conversation session')}
          onRetry={() => void query.refetch()}
        />
      )}
      {query.data && !query.isError && (
        <>
          {query.data.items.length === 0 && (
            <EmptyState title={t('No records')} />
          )}
          {query.data.items.map((record, index) => (
            <article
              className='focus-visible:ring-ring scroll-mt-4 border-b pb-6 outline-none last:border-0 focus-visible:ring-2'
              key={record.id}
              data-record-id={record.id}
              tabIndex={-1}
              aria-label={t('Call {{number}}', {
                number: formatNumber(
                  (page - 1) * query.data.page_size + index + 1,
                  locale
                ),
              })}
            >
              <RecordContent
                record={record}
                previous={query.data.items[index - 1]}
                requestNumber={(page - 1) * query.data.page_size + index + 1}
              />
            </article>
          ))}
        </>
      )}
      {(page > 1 ||
        (query.data && query.data.total > query.data.page_size)) && (
        <div className='flex items-center justify-between gap-2'>
          <Button
            variant='outline'
            disabled={page === 1 || query.isFetching}
            onClick={() => props.onPageChange(page - 1)}
          >
            {t('Previous')}
          </Button>
          <span className='text-muted-foreground text-sm'>
            {t('Page {{page}}', { page })}
          </span>
          <Button
            variant='outline'
            disabled={
              query.isFetching ||
              query.isError ||
              !query.data ||
              page * query.data.page_size >= query.data.total
            }
            onClick={() => props.onPageChange(page + 1)}
          >
            {t('Next')}
          </Button>
        </div>
      )}
    </div>
  )
}
