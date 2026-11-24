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
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import {
  DetailRow,
  DetailSection,
} from '@/features/usage-logs/components/dialogs/log-detail-layout'
import { toIntlLocale } from '@/i18n/languages'
import dayjs from '@/lib/dayjs'
import { formatNumber } from '@/lib/format'

import { privacyEvidenceKey } from '../audit-policy'
import type { ConversationDetail } from '../types'
import { AuditEvidence } from './audit-evidence'
import { AuditResult } from './audit-result'
import { RetainedPart } from './retained-part'

export function RecordContent(props: {
  record: ConversationDetail
  previous?: ConversationDetail
  requestNumber?: number
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [showHistory, setShowHistory] = useState(false)
  const [showMetadata, setShowMetadata] = useState(false)
  const [hoveredCategory, setHoveredCategory] = useState<string | null>(null)
  const [focusedCategory, setFocusedCategory] = useState<string | null>(null)
  const category = hoveredCategory ?? focusedCategory
  const availableCategories = new Map(
    (props.record.input ?? []).flatMap((part) =>
      (part.ranges ?? []).map(
        (range) =>
          [
            privacyEvidenceKey(part.role, range.category, range.rule),
            { category: range.category, rule: range.rule, role: part.role },
          ] as const
      )
    )
  )
  const historyId = useId()
  const previous = props.previous
  // Saved requests are immutable; a part is identified by its request, direction and ordinal.
  const inputParts = props.record.input.map((part, ordinal) => ({
    part,
    key: `${props.record.id}:input:${ordinal}`,
  }))
  const outputParts = props.record.output.map((part, ordinal) => ({
    part,
    key: `${props.record.id}:output:${ordinal}`,
  }))
  let repeatedCount = 0
  if (
    previous &&
    !previous.truncated &&
    !previous.capture_error &&
    !props.record.truncated &&
    !props.record.capture_error &&
    previous.user_id === props.record.user_id &&
    previous.tool === props.record.tool &&
    previous.conversation_key &&
    previous.conversation_key === props.record.conversation_key
  ) {
    const history = [...previous.input, ...previous.output]
    // A complete previous exchange must match the prefix, and a new input must remain.
    const completeMatch =
      history.length > 0 &&
      history.length < props.record.input.length &&
      history.every((part, index) => {
        const current = props.record.input[index]
        return (
          !part.truncated &&
          !current.truncated &&
          part.role === current.role &&
          part.kind === current.kind &&
          part.name === current.name &&
          part.call_id === current.call_id &&
          part.text === current.text
        )
      })
    if (completeMatch) repeatedCount = history.length
  }
  const revealHistory =
    showHistory ||
    Boolean(
      category &&
      inputParts
        .slice(0, repeatedCount)
        .some(({ part }) =>
          part.ranges?.some(
            (range) =>
              privacyEvidenceKey(part.role, range.category, range.rule) ===
              category
          )
        )
    )
  let purposeLabel: string | undefined
  switch (props.record.purpose) {
    case 'chat':
      purposeLabel = t('Chat')
      break
    case 'title':
      purposeLabel = t('Title generation')
      break
    case 'compact':
      purposeLabel = t('Context compaction')
      break
  }
  let responseStatus = t('Unknown')
  if (props.record.response_status === 'complete') {
    responseStatus = t('Response complete')
  }
  if (props.record.response_status === 'interrupted') {
    responseStatus = t('Response interrupted')
  }
  if (props.record.response_status === 'error') {
    responseStatus = t('Response error')
  }
  let captureError = props.record.capture_error
  if (captureError === 'parse') {
    captureError = t('Failed to parse conversation content')
  }
  if (captureError === 'capture') {
    captureError = t('Failed to capture conversation content')
  }
  const auditEvidence =
    props.record.audit && props.record.audit.mode !== 'off' ? (
      <AuditResult
        audit={props.record.audit}
        available={availableCategories}
        onHover={setHoveredCategory}
        onFocus={setFocusedCategory}
      />
    ) : (
      <p className='text-muted-foreground text-xs'>
        {t('No audit inspection was recorded.')}
      </p>
    )
  const requestInformation = (
    <Collapsible open={showMetadata} onOpenChange={setShowMetadata}>
      <CollapsibleTrigger
        render={
          <Button
            variant='ghost'
            className={
              props.requestNumber === undefined
                ? 'text-muted-foreground h-7 px-0 text-xs'
                : 'bg-muted/50 h-auto min-h-10 w-full justify-start gap-3 rounded-lg px-3 py-2 text-[13px]'
            }
          />
        }
      >
        {props.requestNumber !== undefined && (
          <span className='shrink-0 font-medium'>
            {t('Call {{number}}', {
              number: formatNumber(props.requestNumber, locale),
            })}
          </span>
        )}
        {props.requestNumber !== undefined && (
          <span className='text-muted-foreground min-w-0 truncate font-normal'>
            {dayjs.unix(props.record.created_at).format('YYYY-MM-DD HH:mm:ss')}
          </span>
        )}
        <span className='text-primary ml-auto shrink-0 text-xs font-normal'>
          {showMetadata ? t('Collapse') : t('Request information')}
        </span>
      </CollapsibleTrigger>
      <CollapsibleContent className='pt-3'>
        <DetailSection label={t('Request')}>
          <DetailRow
            label={t('Request ID')}
            value={props.record.request_id}
            mono
          />
          <DetailRow
            label={t('User')}
            value={`${props.record.username || '—'} (ID: ${props.record.user_id})`}
          />
          <DetailRow
            label={t('Token Name')}
            value={`${props.record.token_name || '—'} (ID: ${props.record.token_id})`}
          />
          <DetailRow
            label={t('Time')}
            value={dayjs
              .unix(props.record.created_at)
              .format('YYYY-MM-DD HH:mm:ss')}
          />
          <DetailRow label={t('Model')} value={props.record.model} />
          <DetailRow label={t('Tool')} value={props.record.tool || '—'} />
          {purposeLabel && (
            <DetailRow label={t('Request purpose')} value={purposeLabel} />
          )}
          <DetailRow label={t('Protocol')} value={props.record.protocol} />
          <DetailRow
            label={t('Status Code')}
            value={props.record.status_code}
          />
          <DetailRow label={t('Response status')} value={responseStatus} />
          <DetailRow
            label={t('Stream')}
            value={props.record.stream ? t('Yes') : t('No')}
          />
          <DetailRow
            label={t('Session ID')}
            value={props.record.session_id || t('Ungrouped request')}
            mono
          />
        </DetailSection>
        {props.record.audit && <AuditEvidence audit={props.record.audit} />}
      </CollapsibleContent>
    </Collapsible>
  )
  return (
    <div className='space-y-4'>
      {props.requestNumber !== undefined && requestInformation}
      {auditEvidence}
      {props.record.audit && props.record.audit.mode !== 'off' && (
        <h4 className='text-sm font-medium'>{t('Original request')}</h4>
      )}
      {props.record.capture_error && (
        <Alert variant='destructive'>
          <AlertDescription>
            {t('Retention error')}: {captureError}
          </AlertDescription>
        </Alert>
      )}
      {props.record.body_expired ? (
        <p className='text-muted-foreground text-sm'>
          {t('The request and response bodies have expired.')}
        </p>
      ) : (
        <>
          <section className='space-y-3' aria-label={t('Input')}>
            {repeatedCount > 0 && (
              <>
                <Button
                  variant='outline'
                  size='sm'
                  aria-controls={historyId}
                  aria-expanded={revealHistory}
                  onClick={() => setShowHistory(!showHistory)}
                >
                  {revealHistory
                    ? t('Hide repeated history')
                    : t('Show repeated history')}
                </Button>
                <div
                  id={historyId}
                  hidden={!revealHistory}
                  className='space-y-3'
                >
                  {revealHistory &&
                    inputParts
                      .slice(0, repeatedCount)
                      .map((item) => (
                        <RetainedPart
                          key={item.key}
                          part={item.part}
                          record={props.record}
                          direction='input'
                          category={category}
                        />
                      ))}
                </div>
              </>
            )}
            {inputParts.slice(repeatedCount).map((item) => (
              <RetainedPart
                key={item.key}
                part={item.part}
                record={props.record}
                direction='input'
                category={category}
              />
            ))}
            {props.record.input.length === 0 && (
              <p className='text-muted-foreground text-sm'>
                {t('No retained content')}
              </p>
            )}
          </section>
          <section className='space-y-3' aria-label={t('Output')}>
            {outputParts.map((item) => (
              <RetainedPart
                key={item.key}
                part={item.part}
                record={props.record}
                direction='output'
              />
            ))}
            {props.record.output.length === 0 && (
              <p className='text-muted-foreground text-sm'>
                {t('No retained content')}
              </p>
            )}
          </section>
        </>
      )}
      {props.requestNumber === undefined && requestInformation}
    </div>
  )
}
