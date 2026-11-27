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
import { ChevronRight } from 'lucide-react'
import { useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Alert, AlertTitle, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import {
  auditPolicyDraft,
  astrLinkGuardTypes,
  builtInTypes,
} from '../audit-policy'
import type { AuditSettings } from '../types'
import { AuditAllowlist } from './audit-allowlist'
import { AuditDetectionContent } from './audit-detection-content'
import { AuditDetectionMethod } from './audit-detection-method'
import { AuditDryRun } from './audit-dry-run'
import { AuditModeField } from './audit-mode-field'
import { AuditReplacementSettings } from './audit-replacement-settings'
import { HandlingExample } from './handling-example'
import { ScopeExceptions } from './scope-exceptions'

export type AuditPrivacyPage =
  | 'overview'
  | 'method'
  | 'rules'
  | 'replacement'
  | 'exceptions'
  | 'example'
  | 'allowlist'
  | 'trial'

export function PrivacyFilterSettings(props: {
  page: AuditPrivacyPage
  onNavigate: (page: AuditPrivacyPage) => void
  onStats: () => void
  onEditRule: (index: number) => void
}) {
  const { t, i18n } = useTranslation()
  const form = useFormContext<AuditSettings>()
  const policy = form.watch('policy')
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const model = policy.detector === 'local_model'
  const custom = !model && policy.regex_source === 'custom'
  const combined = !model && !policy.regex_source
  const legacy = policy.version === 1

  switch (props.page) {
    case 'method':
      return (
        <AuditDetectionMethod onOpenRules={() => props.onNavigate('rules')} />
      )
    case 'rules':
      return (
        <AuditDetectionContent
          onChangeDetector={() => props.onNavigate('method')}
          onOpenAllowlist={() => props.onNavigate('allowlist')}
          onTrial={() => props.onNavigate('trial')}
          onStats={props.onStats}
          onEditRule={props.onEditRule}
        />
      )
    case 'replacement':
      return <AuditReplacementSettings />
    case 'exceptions':
      return (
        <section className='space-y-4'>
          <h3 className='text-base font-medium'>{t('Scope exceptions')}</h3>
          <ScopeExceptions />
        </section>
      )
    case 'example':
      return (
        <section className='space-y-4'>
          <h3 className='text-base font-medium'>
            {t('View handling example')}
          </h3>
          <HandlingExample policy={policy} />
        </section>
      )
    case 'allowlist':
      return <AuditAllowlist />
    case 'trial':
      return <AuditDryRun onChangeDetector={() => props.onNavigate('method')} />
  }

  let method = t('Regular expressions · Built-in rules')
  if (combined) method = t('Built-in and custom rules')
  if (custom) method = t('Regular expressions · Custom rules')
  if (model) method = t('Local model')
  const rules = custom
    ? t('{{number}} enterprise rules', {
        number: formatNumber(policy.rules.length, locale),
      })
    : t('{{selected}} of {{total}} selected', {
        selected: formatNumber(
          model
            ? (policy.astrlink_guard?.categories.length ?? 0)
            : policy.categories.length,
          locale
        ),
        total: formatNumber(
          Object.keys(model ? astrLinkGuardTypes : builtInTypes).length,
          locale
        ),
      })
  const pages: { key: AuditPrivacyPage; title: string; summary: string }[] = [
    { key: 'method', title: t('Detection method'), summary: method },
    {
      key: 'rules',
      title: t('Detection rules'),
      summary: combined ? method : rules,
    },
    {
      key: 'replacement',
      title: t('Replacement settings'),
      summary: `${policy.replacement} · ${policy.final_check === 'reject' ? t('Block if replacement fails') : t('Allow if replacement fails')}`,
    },
    {
      key: 'exceptions',
      title: t('Scope exceptions'),
      summary: policy.exceptions.length
        ? t('{{number}} configured', {
            number: formatNumber(policy.exceptions.length, locale),
          })
        : t('Using default settings'),
    },
    {
      key: 'example',
      title: t('View handling example'),
      summary: t('Compare handling settings using a phone number.'),
    },
    {
      key: 'allowlist',
      title: t('Redaction allowlist'),
      summary: t(
        'Keep specific email addresses, domains or IP ranges unchanged.'
      ),
    },
    {
      key: 'trial',
      title: t('Dry run'),
      summary: t('Preview how these settings handle a sample text.'),
    },
  ]
  return (
    <>
      {legacy && (
        <Alert className='mb-3'>
          <AlertTitle>{t('Existing scoped settings are active')}</AlertTitle>
          <AlertDescription>
            {t(
              'Switching and saving will replace the existing scope-specific rules with the settings shown below. You can change retention separately.'
            )}
          </AlertDescription>
          <Button
            type='button'
            variant='outline'
            size='sm'
            className='mt-2 w-fit'
            onClick={() => {
              const {
                default_mode,
                categories,
                rules,
                replacement,
                final_check,
                exceptions,
              } = policy
              form.setValue(
                'policy',
                auditPolicyDraft({
                  version: 2,
                  default_mode,
                  categories,
                  rules,
                  replacement,
                  final_check,
                  exceptions,
                })
              )
            }}
          >
            {t('Switch to unified rules')}
          </Button>
        </Alert>
      )}
      <fieldset disabled={legacy} className='min-w-0'>
        <div className='mb-4 flex flex-wrap items-start justify-between gap-3'>
          <div className='min-w-44 flex-1'>
            <h3 className='text-base font-medium'>
              {t('Sensitive data handling')}
            </h3>
            <p className='text-muted-foreground mt-1 text-xs leading-relaxed'>
              {
                {
                  off: t(
                    'Without a matching exception, send requests without checking for sensitive data.'
                  ),
                  audit: t(
                    'Without a matching exception, record matches and send the original request.'
                  ),
                  replace: t(
                    'Without a matching exception, replace matches before sending to the model.'
                  ),
                  block: t(
                    'Without a matching exception, block requests containing sensitive data.'
                  ),
                }[policy.default_mode]
              }
            </p>
          </div>
          <AuditModeField
            label={t('Sensitive data handling')}
            value={policy.default_mode}
            onChange={(mode) => form.setValue('policy.default_mode', mode)}
          />
        </div>
        <div className='divide-y'>
          {pages.map((item) => (
            <Button
              type='button'
              key={item.key}
              data-audit-page={item.key}
              variant='ghost'
              className='h-auto min-h-12 w-full justify-start gap-3 rounded-none px-3 py-2.5 text-start whitespace-normal'
              onClick={() =>
                props.onNavigate(
                  item.key === 'rules' && combined ? 'method' : item.key
                )
              }
            >
              <span className='shrink-0 font-medium'>{item.title}</span>
              <span className='text-muted-foreground ms-auto min-w-0 text-end text-xs break-words'>
                {item.summary}
              </span>
              <ChevronRight
                aria-hidden='true'
                className='text-muted-foreground size-4 shrink-0 rtl:rotate-180'
              />
            </Button>
          ))}
        </div>
      </fieldset>
    </>
  )
}
