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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { TruncatedCell } from '@/components/data-table'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Sheet,
  SheetContent,
  SheetClose,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { toIntlLocale } from '@/i18n/languages'
import { getUserAvatarStyle, getUserAvatarFallback } from '@/lib/avatar'
import dayjs from '@/lib/dayjs'
import { formatNumber } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'

import {
  conversationSessionPageSize,
  getRecord,
  getSessionPrivacyHits,
} from '../api'
import { conversationQueryKeys } from '../query-keys'
import type { ConversationSummary, PrivacyHit } from '../types'
import { RecordContent } from './record-content'
import { SessionRecords } from './session-records'

export function RecordSheet(props: {
  record: Pick<
    ConversationSummary,
    'id' | 'title' | 'created_at' | 'username'
  > &
    Partial<
      Pick<
        PrivacyHit,
        'request_count' | 'tool' | 'models' | 'conversation_key' | 'rules'
      >
    >
  hit?: {
    model: string
    group: string
    summary: React.ReactNode
    trigger: HTMLElement
  }
  onClose: () => void
  privacyHit?: boolean
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const userId = useAuthStore((state) => state.auth.user?.id)
  const conversationKey = props.record.conversation_key ?? ''
  const grouped = Boolean(conversationKey) && !props.privacyHit
  const [position, setPosition] = useState<{
    page: number
    target?: { record_id: number; ordinal: number }
  }>({ page: 1 })
  const hits = useQuery({
    queryKey: [
      ...conversationQueryKeys(userId).retained,
      'session-privacy-hits',
      conversationKey,
    ],
    queryFn: () => getSessionPrivacyHits(conversationKey),
    enabled: grouped,
    gcTime: 0,
    retry: false,
  })
  const query = useQuery({
    queryKey: [
      ...conversationQueryKeys(userId).retained,
      'record',
      props.record.id,
    ],
    queryFn: () => getRecord(props.record.id),
    enabled: !grouped,
    gcTime: 0,
    retry: false,
  })
  const recordTimeLabel = grouped ? t('Last activity') : t('Time')
  let calls = t('Independent request')
  if (grouped) {
    calls =
      props.record.request_count === 1
        ? t('1 call')
        : t('{{calls}} calls', {
            calls: formatNumber(props.record.request_count ?? 1, locale),
          })
  }
  return (
    <Sheet
      open
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
    >
      <SheetContent
        className='bg-card w-full gap-0 sm:max-w-[920px]'
        showCloseButton={false}
        finalFocus={props.hit ? () => props.hit?.trigger : undefined}
      >
        <SheetHeader className='shrink-0 gap-2 border-b p-4 sm:p-6'>
          <div className='flex items-start justify-between gap-4'>
            <SheetTitle className='min-w-0 text-lg leading-7 break-words'>
              {props.record.title || t('No text content')}
            </SheetTitle>
            <SheetClose render={<Button variant='ghost' size='sm' />}>
              {t('Close')}
            </SheetClose>
          </div>
          <div className='text-muted-foreground flex flex-wrap items-center gap-x-4 gap-y-1 text-xs'>
            <span className='text-foreground flex items-center gap-1.5 text-[13px] font-medium'>
              <Avatar className='ring-border/60 size-6 shrink-0 ring-1'>
                <AvatarFallback
                  className='bg-muted/50 text-[11px] font-semibold'
                  style={
                    props.record.username
                      ? getUserAvatarStyle(props.record.username)
                      : undefined
                  }
                >
                  {getUserAvatarFallback(props.record.username)}
                </AvatarFallback>
              </Avatar>
              {props.record.username || '—'}
            </span>
            {(query.data?.audit?.group || props.hit?.group) && (
              <span>{query.data?.audit?.group || props.hit?.group}</span>
            )}
            {props.hit?.model && <span>{props.hit.model}</span>}
            {!props.privacyHit && (
              <>
                <span>{props.record.tool || '—'}</span>
                <TruncatedCell
                  className='max-w-[20rem] text-[13px]'
                  tabIndex={0}
                >
                  {props.record.models?.join(', ')}
                </TruncatedCell>
              </>
            )}
            <span
              className={
                grouped ? 'whitespace-nowrap sm:ml-auto' : 'whitespace-nowrap'
              }
            >
              {props.hit ? t('Request time') : recordTimeLabel}{' '}
              {dayjs
                .unix(props.record.created_at)
                .format('YYYY-MM-DD HH:mm:ss')}
            </span>
          </div>
          {!props.privacyHit && (
            <div className='flex flex-wrap items-center gap-2 text-[13px]'>
              <span>{calls}</span>
              {grouped && !!hits.data?.length && (
                <nav
                  aria-label={t('Privacy hits')}
                  className='flex max-h-24 min-w-0 flex-wrap items-center gap-1 overflow-auto border-l pl-2'
                >
                  <span className='text-muted-foreground'>
                    {t('Privacy hits')}
                  </span>
                  {hits.data.map((hit) => (
                    <Button
                      key={hit.record_id}
                      type='button'
                      size='xs'
                      variant='outline'
                      onClick={() =>
                        setPosition({
                          page: Math.ceil(
                            hit.ordinal / conversationSessionPageSize
                          ),
                          target: { ...hit },
                        })
                      }
                    >
                      {t('Call {{number}}', {
                        number: formatNumber(hit.ordinal, locale),
                      })}
                    </Button>
                  ))}
                </nav>
              )}
              {grouped && hits.isError && (
                <Button
                  size='xs'
                  variant='outline'
                  onClick={() => void hits.refetch()}
                >
                  {t('Retry loading privacy hits')}
                </Button>
              )}
              <span className='text-muted-foreground ml-auto text-xs'>
                {t('Read only')}
              </span>
            </div>
          )}
        </SheetHeader>
        <div className='min-h-0 flex-1 overflow-y-auto p-4 sm:p-6'>
          {props.privacyHit && !!props.record.rules?.length && (
            <section aria-label={t('Matched rules')} className='mb-4 space-y-2'>
              <h3 className='text-sm font-medium'>{t('Matched rules')}</h3>
              <ul className='flex min-w-0 flex-wrap gap-1.5'>
                {props.record.rules.map((rule) => (
                  <li key={rule} className='max-w-full min-w-0'>
                    <Badge
                      variant='outline'
                      className='h-auto max-w-full [overflow-wrap:anywhere] whitespace-normal'
                    >
                      {rule}
                    </Badge>
                  </li>
                ))}
              </ul>
            </section>
          )}
          {grouped ? (
            <SessionRecords
              key={conversationKey}
              conversationKey={conversationKey}
              page={position.page}
              target={position.target}
              onPageChange={(page) => setPosition({ page })}
            />
          ) : (
            <>
              {query.isPending && <LoadingState />}
              {query.isError && (
                <ErrorState
                  title={t('Failed to load conversation record')}
                  onRetry={() => void query.refetch()}
                />
              )}
              {query.data && !query.isError && (
                <RecordContent
                  record={query.data}
                  hitSummary={props.hit?.summary}
                  requestNumber={props.privacyHit ? undefined : 1}
                />
              )}
            </>
          )}
        </div>
      </SheetContent>
    </Sheet>
  )
}
