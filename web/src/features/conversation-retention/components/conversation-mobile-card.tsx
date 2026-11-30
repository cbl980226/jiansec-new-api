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
import { flexRender, type Row } from '@tanstack/react-table'
import { ChevronRight, Wrench } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'
import dayjs from '@/lib/dayjs'

import type { ConversationSummary } from '../types'

export function ConversationMobileCard<T extends ConversationSummary>(props: {
  row: Row<T>
  calls: string
  checked?: boolean
  onCheckedChange: (checked: boolean) => void
  onOpen: () => void
}) {
  const { t } = useTranslation()
  const record = props.row.original
  const title = record.title || t('No text content')
  const activity = dayjs.unix(record.created_at)
  const cells = props.row.getVisibleCells()
  const result = cells.find((cell) => cell.column.id === 'action')
  const categories = cells.find((cell) => cell.column.id === 'categories')
  const headline = (
    <span
      aria-hidden={props.checked !== undefined}
      className='line-clamp-2 min-w-0 text-start text-[15px] leading-5 font-semibold [overflow-wrap:anywhere]'
    >
      {title}
    </span>
  )

  return (
    <article className='grid min-w-0 gap-2'>
      {props.checked === undefined ? (
        <Button
          variant='ghost'
          aria-haspopup='dialog'
          onClick={props.onOpen}
          className='h-auto min-h-8 w-full justify-between gap-3 rounded-md px-0 py-1 whitespace-normal'
        >
          {headline}
          <ChevronRight
            aria-hidden='true'
            className='text-muted-foreground size-4 shrink-0'
          />
        </Button>
      ) : (
        <Label className='min-h-8 min-w-0 cursor-pointer gap-2.5 py-1'>
          <Checkbox
            checked={props.checked}
            onCheckedChange={props.onCheckedChange}
          />
          <span className='sr-only'>
            {t('Select {{name}}', { name: title })}
          </span>
          {headline}
        </Label>
      )}
      <div className='text-muted-foreground flex flex-wrap items-center gap-x-2 gap-y-1 text-xs leading-4'>
        <span>{props.calls}</span>
        <time
          dateTime={activity.toISOString()}
          className='border-s ps-2 whitespace-nowrap tabular-nums'
        >
          <span className='sr-only'>
            {result ? t('Hit time') : t('Last activity')}{' '}
          </span>
          {activity.format('YYYY-MM-DD HH:mm:ss')}
        </time>
        {result && (
          <span className='ms-auto max-w-full min-w-0'>
            <span className='sr-only'>{t('Handling result')} </span>
            {flexRender(result.column.columnDef.cell, result.getContext())}
          </span>
        )}
      </div>
      <dl className='flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1.5'>
        {cells.map((cell) => {
          const { id, columnDef } = cell.column
          const showLabel = id === 'protocol' || id === 'mode'
          if (
            !showLabel &&
            id !== 'username' &&
            id !== 'models' &&
            id !== 'tool'
          ) {
            return null
          }
          if (
            (id === 'tool' && !record.tool) ||
            (id === 'models' && !record.models.length)
          ) {
            return null
          }
          return (
            <div
              key={id}
              className='flex max-w-full min-w-0 items-center gap-1 text-xs'
            >
              <dt className={showLabel ? 'text-muted-foreground' : 'sr-only'}>
                {typeof columnDef.header === 'string' && columnDef.header}
              </dt>
              <dd className='flex min-w-0 items-center gap-1 [&>div]:ml-0'>
                {id === 'tool' && (
                  <Wrench
                    aria-hidden='true'
                    className='text-muted-foreground size-3.5 shrink-0'
                  />
                )}
                {flexRender(columnDef.cell, cell.getContext())}
              </dd>
            </div>
          )
        })}
      </dl>
      {categories && (
        <dl className='border-border/60 flex min-w-0 items-center gap-2 border-t pt-2'>
          <dt className='text-muted-foreground max-w-[45%] text-xs leading-4'>
            {t('Privacy category')}
          </dt>
          <dd className='min-w-0 flex-1 text-sm'>
            {flexRender(
              categories.column.columnDef.cell,
              categories.getContext()
            )}
          </dd>
        </dl>
      )}
    </article>
  )
}
