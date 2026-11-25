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
import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'
import { Badge } from '@/components/ui/badge'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import {
  privacyCategoryKey,
  privacyCategoryLabel,
  privacyEvidenceKey,
  privacyEvidenceSource,
  privacyActionColors,
  privacyActionLabels,
} from '../audit-policy'
import type {
  AuditFinding,
  ConversationAudit,
  PrivacyHitAction,
} from '../types'

const actionBackground = {
  observed: 'bg-info/10',
  replaced: 'bg-success/10',
  blocked: 'bg-destructive/10',
  mixed: 'bg-warning/10',
  unknown: 'bg-muted',
} satisfies Record<PrivacyHitAction, string>

const outboundStatusLabel = {
  clear: 'No sensitive data detected in outbound content',
  matched: 'Outbound content contains sensitive data',
  unchecked: 'Outbound content not verified',
}

type FindingCategory = { category: string; rule?: string; role?: string }

type CategoryEvents = {
  available: ReadonlyMap<string, FindingCategory>
  onHover: (key: string | null) => void
  onFocus: (key: string | null) => void
}

function FindingCategories(props: {
  findings: FindingCategory[]
  title: string
  events?: CategoryEvents
}) {
  const { t } = useTranslation()
  const categories = new Map<string, FindingCategory>()
  for (const finding of props.findings) {
    categories.set(privacyCategoryKey(finding.category, finding.rule), finding)
  }
  return (
    <div role='group' aria-label={props.title} className='space-y-2'>
      <h4 className='text-sm font-medium'>{props.title}</h4>
      <div className='flex flex-wrap items-center gap-1.5'>
        {[...categories.entries()].map(([key, finding]) => {
          const label = privacyCategoryLabel(t, finding.category, finding.rule)
          const evidenceKey = privacyEvidenceKey(
            finding.role,
            finding.category,
            finding.rule
          )
          if (!props.events?.available.has(evidenceKey)) {
            return (
              <Badge key={key} variant='secondary'>
                {label}
              </Badge>
            )
          }
          return (
            <Badge
              key={key}
              render={<button type='button' />}
              variant='secondary'
              className='hover:bg-blue-100 focus-visible:bg-blue-100 dark:hover:bg-blue-900/60 dark:focus-visible:bg-blue-900/60'
              onMouseEnter={() => props.events?.onHover(evidenceKey)}
              onMouseLeave={() => props.events?.onHover(null)}
              onFocus={() => props.events?.onFocus(evidenceKey)}
              onBlur={() => props.events?.onFocus(null)}
            >
              {label}
            </Badge>
          )
        })}
      </div>
    </div>
  )
}

function OmittedFindings(props: {
  evidence: {
    omitted_findings?: number
    matched_categories?: string[]
    findings?: AuditFinding[]
  }
  events?: CategoryEvents
}) {
  const { t, i18n } = useTranslation()
  if (!props.evidence.omitted_findings) return null
  const findings = props.evidence.findings ?? []
  const detailed = new Set(
    findings.map((finding) =>
      privacyEvidenceKey(finding.role, finding.category, finding.rule)
    )
  )
  const represented = new Set(
    findings.map((finding) => privacyCategoryKey(finding.category))
  )
  const additional = new Map<
    ReturnType<typeof privacyEvidenceSource>,
    FindingCategory[]
  >()
  for (const [evidenceKey, finding] of props.events?.available ?? []) {
    represented.add(privacyCategoryKey(finding.category))
    if (detailed.has(evidenceKey)) continue
    const source = privacyEvidenceSource(finding.role)
    const entries = additional.get(source) ?? []
    entries.push(finding)
    additional.set(source, entries)
  }
  const stageOnly: FindingCategory[] = []
  for (const category of props.evidence.matched_categories ?? []) {
    const key = privacyCategoryKey(category)
    if (represented.has(key)) continue
    represented.add(key)
    stageOnly.push({ category })
  }
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const title = `${t('Omitted findings')} · ${formatNumber(props.evidence.omitted_findings, locale)}`
  const sourceLabels = {
    user: t('User message'),
    tool: t('Tool result'),
    input: t('Input'),
  }
  return (
    <div className='space-y-2'>
      <p className='text-muted-foreground text-xs'>{title}</p>
      {[...additional.entries()].map(([source, entries]) => (
        <FindingCategories
          key={source}
          title={sourceLabels[source]}
          findings={entries}
          events={props.events}
        />
      ))}
      {stageOnly.length > 0 && (
        <FindingCategories title={t('Privacy category')} findings={stageOnly} />
      )}
    </div>
  )
}

export function AuditResult(
  props: CategoryEvents & { audit: ConversationAudit }
) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const findings = props.audit.findings ?? []
  const attempts = props.audit.attempts ?? []
  const findingSources = new Map<string, AuditFinding[]>()
  for (const finding of findings) {
    let source: string = privacyEvidenceSource(finding.role)
    if (finding.path === 'reply') source = 'reply'
    if (finding.path === 'egress' || finding.path.startsWith('egress/'))
      {source = 'egress'}
    const entries = findingSources.get(source) ?? []
    entries.push(finding)
    findingSources.set(source, entries)
  }
  const inputCategories = new Set(
    findings.map((finding) =>
      privacyCategoryKey(finding.category, finding.rule)
    )
  )
  const allFindings = [
    ...findings,
    ...attempts.flatMap((attempt) => attempt.findings ?? []),
  ]
  const actions = new Set(allFindings.map((finding) => finding.action))
  let action: PrivacyHitAction = 'unknown'
  if (actions.size === 1) {
    action = [...actions][0] ?? 'unknown'
  } else if (actions.size > 1 && !actions.has(undefined)) {
    action = 'mixed'
  }
  const hasMatches = Boolean(
    allFindings.length ||
    props.audit.omitted_findings ||
    props.audit.matched_categories?.length ||
    attempts.some(
      (attempt) =>
        attempt.omitted_findings ||
        attempt.matched_categories?.length ||
        attempt.content_status === 'matched'
    )
  )
  if (props.audit.mode === 'off' && !hasMatches) {
    return (
      <p className='text-muted-foreground text-xs'>
        {t('No audit inspection was recorded.')}
      </p>
    )
  }
  const unchecked = attempts.some(
    (attempt) =>
      attempt.content_status === 'unchecked' ||
      (!attempt.content_status &&
        (attempt.outcome === 'sent' || attempt.outcome === 'unknown'))
  )
  return (
    <section
      aria-label={t('Sensitive data audit')}
      className='bg-muted/20 space-y-3 rounded-lg border p-4'
    >
      <section
        aria-label={t('Audit result')}
        className='flex flex-wrap items-center gap-x-2 gap-y-1'
      >
        <div className='flex flex-wrap items-center gap-2'>
          {hasMatches && (
            <StatusBadge
              copyable={false}
              type='badge'
              label={t(privacyActionLabels[action])}
              variant={privacyActionColors[action]}
              className={actionBackground[action]}
            />
          )}
        </div>
        {props.audit.inspection_failed && (
          <p className='text-destructive text-sm' role='alert'>
            {t('Inspection incomplete')}
          </p>
        )}
        {!hasMatches && !props.audit.inspection_failed && !unchecked && (
          <p className='text-muted-foreground text-sm'>
            {t('No sensitive data matched')}
          </p>
        )}
        {attempts.map((attempt, index) => {
          let delivery = t('Delivery could not be confirmed.')
          if (attempt.outcome === 'sent') {
            delivery =
              action === 'replaced' && attempt.content_status === 'clear'
                ? t('The replaced content was sent to the model provider.')
                : t('The request was sent to the model provider.')
          } else if (attempt.outcome === 'blocked') {
            delivery = t(
              'The request was blocked before it reached the model provider.'
            )
          } else if (attempt.outcome === 'not_sent') {
            delivery = t('The request was not sent to the model provider.')
          }
          return (
            <div
              key={`delivery-${index + 1}`}
              className={
                attempts.length === 1 ? 'text-sm' : 'w-full space-y-1 text-sm'
              }
            >
              <p>
                {attempts.length > 1 && (
                  <strong className='mr-2 font-medium'>
                    {t('Upstream attempt {{number}}', {
                      number: formatNumber(index + 1, locale),
                    })}
                  </strong>
                )}
                <span>{delivery}</span>
                {attempt.content_status && (
                  <span className='text-muted-foreground ml-1'>
                    {attempt.content_status === 'clear'
                      ? t('The final check found no sensitive data.')
                      : t(outboundStatusLabel[attempt.content_status])}
                  </span>
                )}
              </p>
              {!attempt.content_status &&
                (attempt.outcome === 'sent' ||
                  attempt.outcome === 'unknown') && (
                  <p className='text-xs'>{t(outboundStatusLabel.unchecked)}</p>
                )}
              {attempt.findings?.some(
                (finding) =>
                  !inputCategories.has(
                    privacyCategoryKey(finding.category, finding.rule)
                  )
              ) && (
                <FindingCategories
                  findings={attempt.findings}
                  title={t('Matches in outbound content ({{number}})', {
                    number: formatNumber(
                      attempt.findings.reduce(
                        (sum, finding) => sum + finding.count,
                        0
                      ),
                      locale
                    ),
                  })}
                />
              )}
              <OmittedFindings evidence={attempt} />
            </div>
          )
        })}
        {attempts.length === 0 && hasMatches && (
          <p className='text-muted-foreground text-sm'>
            {t('Delivery could not be confirmed.')}
          </p>
        )}
      </section>
      {(findingSources.size > 0 || Boolean(props.audit.omitted_findings)) && (
        <div className='space-y-3 border-t pt-3'>
          {[...findingSources.entries()].map(([source, entries]) => {
            const number = formatNumber(
              entries.reduce((sum, finding) => sum + finding.count, 0),
              locale
            )
            let title = t('Matches in request input ({{number}})', { number })
            if (source === 'user') {
              title = t('Matches in user messages ({{number}})', { number })
            }
            if (source === 'reply') {
              title = t('Matches in model replies ({{number}})', { number })
            }
            if (source === 'egress') {
              title = t('Matches in outbound content ({{number}})', { number })
            }
            if (source === 'tool') {
              title = t('Matches in tool results ({{number}})', { number })
            }
            return (
              <FindingCategories
                key={source}
                findings={entries}
                title={title}
                events={
                  source === 'reply' || source === 'egress' ? undefined : props
                }
              />
            )
          })}
          <OmittedFindings evidence={props.audit} events={props} />
        </div>
      )}
    </section>
  )
}
