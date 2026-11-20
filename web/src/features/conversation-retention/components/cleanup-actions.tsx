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
import { ChevronDown, Eraser } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { DateTimePicker } from '@/components/datetime-picker'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { ButtonGroup } from '@/components/ui/button-group'
import { Checkbox } from '@/components/ui/checkbox'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Label } from '@/components/ui/label'
import { toIntlLocale } from '@/i18n/languages'
import dayjs from '@/lib/dayjs'
import { formatNumber } from '@/lib/format'

import type { ConversationCleanupScope } from '../types'
import type { useConversationCleanup } from '../use-conversation-cleanup'

export function CleanupActions(props: {
  cleanup: ReturnType<typeof useConversationCleanup>
  selection: ReadonlyMap<string, number> | null
  pageChecked: boolean
  pagePartiallyChecked: boolean
  pageAvailable: boolean
  onCheckPage: (checked: boolean) => void
  onEnterSelection: () => void
  onExitSelection: () => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [choosingDate, setChoosingDate] = useState(false)
  const [cutoff, setCutoff] = useState<Date>()
  const [confirmation, setConfirmation] =
    useState<ConversationCleanupScope | null>(null)
  const { start, active } = props.cleanup
  const busy = start.isPending || active
  const selecting = props.selection !== null
  const previousMode = useRef(selecting)
  const primaryButton = useRef<HTMLButtonElement>(null)
  const cancelButton = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    if (previousMode.current === selecting) return
    previousMode.current = selecting
    const button = selecting ? cancelButton.current : primaryButton.current
    button?.focus()
  }, [selecting])
  const validCutoff =
    cutoff !== undefined &&
    cutoff.getTime() > 0 &&
    cutoff.getTime() <= Date.now()
  let title = ''
  let description = ''
  if (confirmation?.scope === 'selected') {
    title = t('Delete selected items?')
    description =
      confirmation.record_ids.length === 1
        ? t(
            'Delete this item and all its requests, bodies and audit evidence? This cannot be undone.'
          )
        : t(
            'Delete all requests, bodies and audit evidence in the {{count}} selected items? This cannot be undone.',
            {
              replace: {
                count: formatNumber(confirmation.record_ids.length, locale),
              },
            }
          )
  } else if (confirmation?.scope === 'before') {
    title = t('Confirm conversation cleanup')
    description = t(
      'Delete all conversation records, bodies and audit evidence for requests before {{date}}? This cannot be undone.',
      {
        date: dayjs
          .unix(confirmation.before_timestamp)
          .format('YYYY-MM-DD HH:mm:ss'),
      }
    )
  } else if (confirmation?.scope === 'all') {
    title = t('Clear all conversation records?')
    description = t(
      'Delete all conversation records, bodies and audit evidence, including records outside the current filters? This cannot be undone.'
    )
  }

  return (
    <>
      {props.selection ? (
        <div className='flex flex-wrap items-center justify-end gap-2'>
          <span aria-live='polite' className='text-muted-foreground text-sm'>
            {t('{{count}} selected', {
              replace: { count: formatNumber(props.selection.size, locale) },
            })}
          </span>
          <Label className='gap-1.5 px-1'>
            <Checkbox
              checked={props.pageChecked}
              indeterminate={props.pagePartiallyChecked}
              disabled={!props.pageAvailable || busy}
              onCheckedChange={props.onCheckPage}
            />
            {t('Select this page')}
          </Label>
          <Button
            ref={cancelButton}
            variant='outline'
            size='sm'
            disabled={busy}
            onClick={props.onExitSelection}
          >
            {t('Cancel')}
          </Button>
          <Button
            variant='destructive'
            size='sm'
            disabled={!props.selection.size || busy}
            onClick={() => {
              if (props.selection?.size) {
                setConfirmation({
                  scope: 'selected',
                  record_ids: [...props.selection.values()],
                })
              }
            }}
          >
            {t('Delete')}
          </Button>
        </div>
      ) : (
        <ButtonGroup aria-label={t('Clean up')}>
          <Button
            ref={primaryButton}
            variant='outline'
            size='sm'
            disabled={busy}
            onClick={props.onEnterSelection}
          >
            <Eraser aria-hidden />
            {t('Clean up')}
          </Button>
          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <Button
                  variant='outline'
                  size='icon-sm'
                  disabled={busy}
                  aria-label={t('Cleanup options')}
                />
              }
            >
              <ChevronDown aria-hidden />
            </DropdownMenuTrigger>
            <DropdownMenuContent
              align='end'
              className='w-max max-w-[calc(100vw-2rem)]'
            >
              <DropdownMenuItem
                onClick={() => {
                  setCutoff(undefined)
                  setChoosingDate(true)
                }}
              >
                {t('Clear records before a time')}
              </DropdownMenuItem>
              <DropdownMenuSeparator />
              <DropdownMenuItem
                variant='destructive'
                onClick={() => setConfirmation({ scope: 'all' })}
              >
                {t('Clear all records')}
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </ButtonGroup>
      )}
      <Dialog
        open={choosingDate}
        onOpenChange={setChoosingDate}
        title={t('Clear records before a time')}
        description={t(
          'Delete conversation records created before the selected timestamp'
        )}
        contentClassName='sm:max-w-md'
        footer={
          <>
            <Button variant='outline' onClick={() => setChoosingDate(false)}>
              {t('Cancel')}
            </Button>
            <Button
              disabled={!validCutoff || busy}
              onClick={() => {
                if (!validCutoff) return
                setChoosingDate(false)
                setConfirmation({
                  scope: 'before',
                  before_timestamp: Math.floor(cutoff.getTime() / 1000),
                })
              }}
            >
              {t('Run cleanup')}
            </Button>
          </>
        }
      >
        <div role='group' aria-label={t('Cutoff time')} className='space-y-2'>
          <p className='text-sm font-medium'>{t('Cutoff time')}</p>
          <DateTimePicker
            value={cutoff}
            onChange={setCutoff}
            className='max-w-full flex-wrap'
          />
        </div>
      </Dialog>
      <ConfirmDialog
        open={confirmation !== null}
        onOpenChange={(next) => {
          if (!next && !start.isPending) setConfirmation(null)
        }}
        title={title}
        desc={description}
        confirmText={t('Confirm cleanup')}
        destructive
        isLoading={start.isPending}
        handleConfirm={() => {
          if (!confirmation || busy) return
          start.mutate(confirmation, {
            onSuccess: () => {
              if (confirmation.scope === 'selected') props.onExitSelection()
              setConfirmation(null)
            },
          })
        }}
      />
    </>
  )
}
