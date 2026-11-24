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
import { useCallback, useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CodeBlockFrame } from '@/components/ai-elements/code-block'
import { Message, MessageContent } from '@/components/ai-elements/message'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Markdown } from '@/components/ui/markdown'
import { cn } from '@/lib/utils'

import { privacyEvidenceKey } from '../audit-policy'
import type { ConversationPart, ConversationRecord } from '../types'
import { PrivacyText } from './privacy-text'

const collapsedHeight = 176

export function RetainedPart(props: {
  category?: string | null
  part: ConversationPart
  record: ConversationRecord
  direction: 'input' | 'output'
}) {
  const { t } = useTranslation()
  const id = useId()
  const [expanded, setExpanded] = useState(false)
  const [showOriginal, setShowOriginal] = useState(
    Boolean(props.part.ranges?.length)
  )
  const [overflows, setOverflows] = useState(
    () =>
      props.part.text.length > 1000 || props.part.text.split('\n').length > 8
  )
  const measureContent = useCallback((element: HTMLElement | null) => {
    if (!element) return
    const measure = () => {
      // The text itself keeps its natural height inside the clipped frame.
      if (element.scrollHeight > 0) {
        setOverflows(element.scrollHeight > collapsedHeight)
      }
    }
    measure()
    const observer = new ResizeObserver(measure)
    observer.observe(element)
    return () => observer.disconnect()
  }, [])

  let title = t('Assistant')
  if (props.part.role === 'user') title = t('User')
  if (
    props.part.kind === 'context' ||
    props.part.role === 'system' ||
    props.part.role === 'developer'
  ) {
    title = t('Context')
  }
  if (props.part.kind === 'tool_call') title = t('Tool call')
  if (props.part.kind === 'tool_result') title = t('Tool result')
  if (props.part.kind === 'media') title = t('Media metadata')
  if (props.part.kind === 'reasoning') title = t('Reasoning')
  const name =
    props.part.role === 'system' &&
    props.part.kind === 'context' &&
    props.part.name === 'Tool definition'
      ? t('Tool definition')
      : props.part.name
  const plainMessage = props.part.kind === 'text'
  const assistantReply = plainMessage && props.part.role === 'assistant'
  const canViewOriginal = assistantReply && Boolean(props.part.text)
  const ranges = props.part.ranges
  const highlighted = Boolean(
    props.category &&
    ranges?.some(
      (range) =>
        privacyEvidenceKey(props.part.role, range.category, range.rule) ===
        props.category
    )
  )
  const formatted = canViewOriginal && !showOriginal && !highlighted
  const showEntirePart = expanded || highlighted
  const ContentTag = formatted ? 'div' : 'pre'
  const text =
    props.part.text ||
    (props.part.kind === 'media'
      ? t('Metadata unavailable')
      : t('No retained content'))
  const plainText = ranges?.length ? (
    <PrivacyText
      role={props.part.role}
      text={text}
      ranges={ranges}
      activeCategory={props.category}
    />
  ) : (
    text
  )
  let attribution = name
  if (assistantReply && props.direction === 'output') {
    attribution = props.record.model
  }

  return (
    <Message from={props.part.role === 'user' ? 'user' : 'assistant'}>
      <MessageContent
        variant='flat'
        className='bg-card group-[.is-user]:bg-card w-full min-w-0 gap-3 rounded-lg border p-4 group-[.is-user]:max-w-full group-[.is-user]:p-4'
      >
        <div className='text-muted-foreground flex flex-wrap items-center gap-x-3 gap-y-1 text-xs'>
          <Badge
            variant='secondary'
            className={cn(
              'h-6 rounded px-2 font-normal',
              plainMessage &&
                props.part.role === 'user' &&
                'bg-primary/10 text-primary',
              plainMessage &&
                props.part.role === 'assistant' &&
                'bg-success/10 text-success'
            )}
          >
            {title}
          </Badge>
          {attribution && <span className='break-all'>{attribution}</span>}
          {props.part.call_id && (
            <span className='break-all'>{props.part.call_id}</span>
          )}
          {canViewOriginal && (
            <Button
              type='button'
              size='xs'
              variant='ghost'
              className='ml-auto text-xs font-normal'
              aria-controls={id}
              onClick={() => setShowOriginal(!showOriginal)}
            >
              {showOriginal
                ? t('View formatted text')
                : t('View original text')}
            </Button>
          )}
        </div>
        {props.part.kind === 'media' && (
          <p className='text-muted-foreground text-xs'>
            {t('Media originals are not stored or loaded')}
          </p>
        )}
        {props.part.ranges_truncated && (
          <p className='text-muted-foreground text-xs'>
            {t('Some privacy matches in this message are unmarked.')}
          </p>
        )}
        <CodeBlockFrame
          className='my-0 rounded-none border-0 bg-transparent shadow-none'
          bodyMaxHeight={showEntirePart ? undefined : `${collapsedHeight}px`}
          bodyClassName={showEntirePart ? undefined : 'overflow-hidden'}
        >
          <ContentTag
            id={id}
            ref={measureContent}
            onFocus={(event) => {
              if (showEntirePart || formatted || !ranges?.length) return
              const target = event.target
              const textTop = event.currentTarget.getBoundingClientRect().top
              if (
                target.getBoundingClientRect().bottom >
                textTop + collapsedHeight
              ) {
                setExpanded(true)
                // Expansion moves the focused match into the full-length document.
                requestAnimationFrame(() => {
                  if (document.activeElement === target) {
                    target.scrollIntoView?.({
                      block: 'nearest',
                      inline: 'nearest',
                    })
                  }
                })
              }
            }}
            className={cn(
              'm-0 min-w-0 text-sm [overflow-wrap:anywhere]',
              !formatted && 'leading-[23px] whitespace-pre-wrap',
              props.part.kind === 'tool_call' || props.part.kind === 'context'
                ? 'font-mono text-xs leading-5'
                : 'font-sans'
            )}
          >
            {formatted ? (
              <Markdown breaks formattingOnly>
                {text}
              </Markdown>
            ) : (
              plainText
            )}
          </ContentTag>
        </CodeBlockFrame>
        {overflows && (
          <Button
            type='button'
            size='sm'
            variant='ghost'
            className='text-primary h-auto self-start rounded px-0 py-1 text-xs font-normal hover:bg-transparent'
            aria-controls={id}
            aria-expanded={showEntirePart}
            onClick={() => setExpanded(!expanded)}
          >
            {showEntirePart ? t('Show less') : t('Show all')}
          </Button>
        )}
      </MessageContent>
    </Message>
  )
}
