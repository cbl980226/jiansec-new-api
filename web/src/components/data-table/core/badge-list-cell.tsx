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
import * as React from 'react'
import { useTranslation } from 'react-i18next'

import { StatusBadgeList } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'

interface BadgeListCellProps {
  items: React.ReactNode[]
  max?: number
  tooltipClassName?: string
  /** Measure the leading badges and reserve room for the overflow trigger. */
  fitWidth?: boolean
  expandable?: boolean
  expandLabel?: string
}

/**
 * Table cell renderer for a list of badges with overflow tooltip.
 * Displays up to `max` badges inline; remaining items appear in a tooltip.
 * Applies -ml-1.5 to compensate for badge px-1.5 and align with column header.
 */
export function BadgeListCell({
  items,
  max = 2,
  tooltipClassName,
  expandable = false,
  fitWidth = false,
  expandLabel,
}: BadgeListCellProps) {
  const { t } = useTranslation()
  if (fitWidth && expandable && items.length > 0) {
    return <FittedBadgeList items={items} max={max} expandLabel={expandLabel} />
  }
  if (items.length === 0) {
    return <span className='text-muted-foreground text-xs'>-</span>
  }

  const showTooltip = items.length > max

  if (expandable && showTooltip) {
    return (
      <div className='flex min-w-0 items-center gap-1'>
        {max > 0 && (
          <StatusBadgeList
            items={items.slice(0, max)}
            max={max}
            renderItem={(item) => item}
          />
        )}
        <Popover>
          <PopoverTrigger
            render={
              <Button
                variant='ghost'
                size='sm'
                className='h-6 shrink-0 px-1'
                aria-label={expandLabel ?? t('Show all tags')}
              />
            }
          >
            +{items.length - max}
          </PopoverTrigger>
          <PopoverContent className='max-h-64 overflow-auto'>
            <div className='flex flex-wrap gap-2'>{items}</div>
          </PopoverContent>
        </Popover>
      </div>
    )
  }

  return (
    <TooltipProvider>
      <Tooltip>
        <TooltipTrigger render={<div className='-ml-1.5 max-w-full' />}>
          <StatusBadgeList
            items={items}
            max={max}
            renderItem={(item) => item}
          />
        </TooltipTrigger>
        {showTooltip && (
          <TooltipContent
            side='top'
            className={
              tooltipClassName ??
              'border-border bg-popover max-h-48 max-w-[320px] overflow-y-auto p-2'
            }
          >
            <div className='flex flex-wrap gap-1'>{items}</div>
          </TooltipContent>
        )}
      </Tooltip>
    </TooltipProvider>
  )
}

function FittedBadgeList(props: {
  items: React.ReactNode[]
  max: number
  expandLabel?: string
}) {
  const host = React.useRef<HTMLDivElement>(null)
  const measure = React.useRef<HTMLDivElement>(null)
  const [visible, setVisible] = React.useState(props.max)
  React.useLayoutEffect(() => {
    const container = host.current
    const sample = measure.current
    if (!container || !sample) return
    const update = () => {
      const available = container.clientWidth
      if (!available) return
      const widths = Array.from(
        sample.children,
        (child) => child.getBoundingClientRect().width
      )
      const triggerWidth = widths.pop() ?? 0
      const gap = Number.parseFloat(getComputedStyle(sample).columnGap) || 0
      let width = widths.reduce((total, current) => total + current, 0)
      let count = widths.length
      while (count > 0) {
        const extra = count < props.items.length ? triggerWidth + gap : 0
        if (width + gap * (count - 1) + extra <= available) break
        width -= widths[--count]
      }
      setVisible(count)
    }
    update()
    const observer = new ResizeObserver(update)
    observer.observe(container)
    for (const item of sample.children) observer.observe(item)
    return () => observer.disconnect()
  }, [props.items, props.max])
  return (
    <div ref={host} className='relative min-w-0'>
      <div
        inert
        aria-hidden='true'
        className='pointer-events-none invisible absolute inset-0 overflow-hidden'
      >
        <div ref={measure} className='flex w-max items-center gap-1'>
          {React.Children.map(props.items.slice(0, props.max), (item) => (
            <span className='inline-flex'>{item}</span>
          ))}
          <Button variant='ghost' size='sm' className='h-6 px-1 tabular-nums'>
            +{props.items.length}
          </Button>
        </div>
      </div>
      <BadgeListCell
        expandable
        items={props.items}
        max={Math.min(props.max, visible)}
        expandLabel={props.expandLabel}
      />
    </div>
  )
}
