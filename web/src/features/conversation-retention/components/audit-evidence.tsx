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

import {
  DetailRow,
  DetailSection,
} from '@/features/usage-logs/components/dialogs/log-detail-layout'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { sensitiveDataCategories } from '@/lib/sensitive-data'

import { auditModeLabels } from '../audit-policy'
import type { AuditFinding, ConversationAudit } from '../types'

const deliveryLabels = {
  sent: 'Sent to upstream',
  unknown: 'Delivery unknown',
  blocked: 'Blocked before sending',
  not_sent: 'Not sent',
}

const contentStatusLabels = {
  clear: 'No sensitive data detected in outbound content',
  matched: 'Outbound content contains sensitive data',
  unchecked: 'Outbound content not verified',
}

const sourceLabels = {
  user: 'User message',
  tool: 'Tool result',
  function: 'Tool result',
  assistant: 'Assistant',
  system: 'System',
  developer: 'Developer message',
}

const findingActions = {
  observed: 'Recorded only',
  replaced: 'Value replaced',
  blocked: 'Blocked before sending',
}

function AuditFindings(props: { findings?: AuditFinding[]; omitted?: number }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  return (
    <>
      {props.findings?.map((finding) => (
        <DetailRow
          key={JSON.stringify([finding.category, finding.rule, finding.path])}
          label={t(
            sensitiveDataCategories[finding.category] ?? finding.category
          )}
          value={
            <span className='flex flex-wrap items-baseline gap-x-2'>
              {finding.role && <span>{t(sourceLabels[finding.role])}</span>}
              {finding.rule && finding.rule !== finding.category && (
                <span>{finding.rule}</span>
              )}
              <code className='break-all'>{finding.path}</code>
              <span>× {formatNumber(finding.count, locale)}</span>
              {finding.action && (
                <strong className='font-medium'>
                  {t(findingActions[finding.action])}
                </strong>
              )}
            </span>
          }
        />
      ))}
      {!!props.omitted && (
        <DetailRow
          label={t('Omitted findings')}
          value={formatNumber(props.omitted, locale)}
        />
      )}
    </>
  )
}

export function AuditEvidence(props: { audit: ConversationAudit }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const { mode, group, findings, attempts } = props.audit
  return (
    <section aria-label={t('Sensitive data audit')}>
      <DetailSection label={t('Sensitive data audit')}>
        <DetailRow label={t('User group')} value={group || '—'} />
        <DetailRow label={t('Mode')} value={t(auditModeLabels[mode])} />
        <fieldset className='min-w-0 space-y-1 border-t pt-1'>
          <legend className='text-xs font-medium'>{t('Input')}</legend>
          {props.audit.inspection_failed && (
            <p className='text-destructive text-xs' role='alert'>
              {t('Inspection incomplete')}
            </p>
          )}
          {!props.audit.inspection_failed &&
            !findings?.length &&
            !props.audit.omitted_findings && (
              <p className='text-muted-foreground text-xs'>
                {t('No sensitive data matched')}
              </p>
            )}
          <AuditFindings
            findings={findings}
            omitted={props.audit.omitted_findings}
          />
        </fieldset>
        {(attempts ?? []).map((attempt, index) => (
          <fieldset
            // Attempt numbers are stable within a retained request.
            key={`attempt-${index + 1}`}
            className='min-w-0 space-y-1 border-t pt-1'
          >
            <legend className='text-xs font-medium'>
              {t('Upstream attempt {{number}}', {
                number: formatNumber(index + 1, locale),
              })}
            </legend>
            <div className='flex flex-wrap items-baseline gap-x-2 text-xs'>
              <span>
                {t(deliveryLabels[attempt.outcome] ?? 'Delivery unknown')}
              </span>
              {attempt.destination && (
                <code className='break-all'>{attempt.destination}</code>
              )}
              {attempt.channel_id != null && (
                <span>
                  {t('Channel ID')} {attempt.channel_id}
                </span>
              )}
              {attempt.content_status && (
                <span>{t(contentStatusLabels[attempt.content_status])}</span>
              )}
            </div>
            <AuditFindings
              findings={attempt.findings}
              omitted={attempt.omitted_findings}
            />
          </fieldset>
        ))}
      </DetailSection>
    </section>
  )
}
