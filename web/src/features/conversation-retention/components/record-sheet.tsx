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
import { useTranslation } from 'react-i18next'

import { TruncatedCell } from '@/components/data-table'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import {
  Sheet,
  SheetContent,
  SheetClose,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { toIntlLocale } from '@/i18n/languages'
import dayjs from '@/lib/dayjs'
import { formatNumber } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'

import { getRecord } from '../api'
import type { ConversationSummary } from '../types'
import { RecordContent } from './record-content'
import { SessionRecords } from './session-records'

export function RecordSheet(props: {
  record: ConversationSummary
  onClose: () => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const userId = useAuthStore((state) => state.auth.user?.id)
  const conversationKey = props.record.conversation_key
  const query = useQuery({
    queryKey: ['conversation-retention', userId, 'record', props.record.id],
    queryFn: () => getRecord(props.record.id),
    enabled: !conversationKey,
    gcTime: 0,
    retry: false,
  })
  let calls = t('Independent request')
  if (conversationKey) {
    calls =
      props.record.request_count === 1
        ? t('1 call')
        : t('{{calls}} calls', {
            calls: formatNumber(props.record.request_count, locale),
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
            <span className='text-foreground text-[13px] font-medium'>
              {props.record.username || '—'}
            </span>
            <span>{props.record.tool || '—'}</span>
            <TruncatedCell className='max-w-[20rem] text-[13px]' tabIndex={0}>
              {props.record.models.join(', ')}
            </TruncatedCell>
            <span className='whitespace-nowrap sm:ml-auto'>
              {t('Last activity')}{' '}
              {dayjs
                .unix(props.record.created_at)
                .format('YYYY-MM-DD HH:mm:ss')}
            </span>
          </div>
          <div className='flex items-center gap-2 text-[13px]'>
            <span>{calls}</span>
            <span className='text-muted-foreground ml-auto text-xs'>
              {t('Read only')}
            </span>
          </div>
        </SheetHeader>
        <div className='min-h-0 flex-1 overflow-y-auto p-4 sm:p-6'>
          {conversationKey ? (
            <SessionRecords
              key={conversationKey}
              conversationKey={conversationKey}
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
                <RecordContent record={query.data} requestNumber={1} />
              )}
            </>
          )}
        </div>
      </SheetContent>
    </Sheet>
  )
}
