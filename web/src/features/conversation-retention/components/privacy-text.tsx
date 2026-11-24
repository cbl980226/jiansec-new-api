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
import { useId, useMemo, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'

import {
  privacyCategoryKey,
  privacyCategoryLabel,
  privacyEvidenceKey,
} from '../audit-policy'
import type { ConversationRange } from '../types'

interface PrivacySegment {
  start: number
  end: number
  categories: Map<string, ConversationRange>
}

// Keep overlaps selectable at the exact place where the set of categories changes.
function privacySegments(
  ranges: ConversationRange[],
  length: number
): PrivacySegment[] {
  const valid = ranges.filter(
    ({ start, end }) =>
      Number.isInteger(start) &&
      Number.isInteger(end) &&
      start >= 0 &&
      end > start &&
      end <= length
  )
  const points = [
    ...new Set(valid.flatMap(({ start, end }) => [start, end])),
  ].sort((a, b) => a - b)
  const segments: PrivacySegment[] = []
  for (let i = 1; i < points.length; i++) {
    const start = points[i - 1]
    const end = points[i]
    const matches = valid.filter(
      (range) => range.start <= start && range.end >= end
    )
    if (!matches.length) continue
    const categories = new Map(
      matches.map((range) => [
        privacyCategoryKey(range.category, range.rule),
        range,
      ])
    )
    const previous = segments.at(-1)
    if (
      previous?.end === start &&
      matches.some((range) => range.start < start) &&
      previous.categories.size === categories.size &&
      [...categories.keys()].every((key) => previous.categories.has(key))
    ) {
      previous.end = end
    } else {
      segments.push({ start, end, categories })
    }
  }
  return segments
}

export function PrivacyText(props: {
  role: string
  text: string
  ranges: ConversationRange[]
  activeCategory?: string | null
}) {
  const { t } = useTranslation()
  const hintId = useId()
  const segments = useMemo(
    () => privacySegments(props.ranges, props.text.length),
    [props.ranges, props.text.length]
  )
  const content: ReactNode[] = []
  let cursor = 0

  for (const segment of segments) {
    content.push(props.text.slice(cursor, segment.start))
    const text = props.text.slice(segment.start, segment.end)
    const categories = [...segment.categories.values()]
    const labels = categories.map((range) =>
      privacyCategoryLabel(t, range.category, range.rule)
    )
    const selected = categories.some(
      (range) =>
        privacyEvidenceKey(props.role, range.category, range.rule) ===
        props.activeCategory
    )
    content.push(
      <TooltipTrigger
        key={segment.start}
        payload={labels.join(' · ')}
        delay={0}
        render={(triggerProps, state) => {
          const highlighted = state.open || selected
          return (
            <span
              {...triggerProps}
              tabIndex={0}
              aria-describedby={state.open ? hintId : undefined}
              className={cn(
                'cursor-help box-decoration-clone rounded-none border-dashed text-inherit',
                highlighted
                  ? 'border-2 border-blue-700 bg-blue-100 px-0.5 dark:border-blue-300 dark:bg-blue-900/60'
                  : 'border border-blue-500 bg-blue-50/40 px-[3px] py-px dark:border-blue-400 dark:bg-blue-950/30'
              )}
            >
              {highlighted ? (
                <mark className='bg-transparent text-inherit'>{text}</mark>
              ) : (
                text
              )}
            </span>
          )
        }}
      />
    )
    cursor = segment.end
  }
  content.push(props.text.slice(cursor))
  return (
    <TooltipProvider delay={0}>
      <Tooltip>
        {({ payload }) => (
          <>
            {content}
            {typeof payload === 'string' && (
              <TooltipContent role='tooltip' id={hintId}>
                <span>{t('Privacy category')}</span>
                <strong>{payload}</strong>
              </TooltipContent>
            )}
          </>
        )}
      </Tooltip>
    </TooltipProvider>
  )
}
