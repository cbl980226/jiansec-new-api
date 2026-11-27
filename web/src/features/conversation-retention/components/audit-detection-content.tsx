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
import { useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { astrLinkGuardTypes, builtInTypes } from '../audit-policy'
import type { AuditSettings } from '../types'
import { AuditRuleFields } from './audit-rule-fields'
import { AuditRuleTypes } from './audit-rule-types'

export function AuditDetectionContent(props: {
  onChangeDetector: () => void
  onOpenAllowlist: () => void
  onTrial: () => void
  onStats: () => void
  onEditRule: (index: number) => void
}) {
  const { t, i18n } = useTranslation()
  const form = useFormContext<AuditSettings>()
  const policy = form.watch('policy')
  const model = policy.detector === 'local_model'
  const custom = !model && policy.regex_source === 'custom'
  const types = model ? astrLinkGuardTypes : builtInTypes
  const field = model ? 'policy.astrlink_guard.categories' : 'policy.categories'
  const selected = form.watch(field) ?? []
  const total = Object.keys(types).length
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  let description = t(
    'Choose which sensitive information the built-in rules should recognize.'
  )
  if (model) {
    description = t(
      'Choose which types of sensitive information the local model should recognize.'
    )
  }
  if (custom) {
    description = t(
      'Rules of the same type share a switch. Saved changes apply to new requests.'
    )
  }
  return (
    <div className='space-y-5'>
      <div className='flex flex-wrap items-start justify-between gap-3'>
        <div>
          <h3 className='text-base font-medium'>{t('Detection rules')}</h3>
          <p className='text-muted-foreground mt-1 text-sm'>{description}</p>
        </div>
        <Button
          type='button'
          size='sm'
          variant='outline'
          onClick={props.onChangeDetector}
        >
          {t('Change detection method')}
        </Button>
      </div>
      {custom ? (
        <div className='grid items-stretch gap-4 lg:min-h-[27rem] lg:grid-cols-[minmax(0,1.65fr)_minmax(0,1fr)]'>
          <AuditRuleFields onEdit={props.onEditRule} />
          <AuditRuleTypes onTrial={props.onTrial} onStats={props.onStats} />
        </div>
      ) : (
        <fieldset className='space-y-4 rounded-lg border p-4'>
          <legend className='sr-only'>
            {model
              ? t('Model detection categories')
              : t('Built-in detection types')}
          </legend>
          <div className='flex flex-wrap items-center justify-between gap-3'>
            <div>
              <h4 className='font-medium'>
                {model
                  ? t('Model detection categories')
                  : t('Built-in detection types')}
              </h4>
              <span className='text-muted-foreground text-xs'>
                {t('{{selected}} of {{total}} selected', {
                  selected: formatNumber(selected.length, locale),
                  total: formatNumber(total, locale),
                })}
              </span>
            </div>
            <div className='flex items-center gap-1'>
              <Button
                variant='ghost'
                size='sm'
                type='button'
                disabled={selected.length === total}
                onClick={() => form.setValue(field, Object.keys(types))}
              >
                {t('Select all')}
              </Button>
              <Button
                variant='ghost'
                size='sm'
                type='button'
                disabled={!selected.length}
                onClick={() => form.setValue(field, [])}
              >
                {t('Deselect all')}
              </Button>
            </div>
          </div>
          <div className='grid gap-2 sm:grid-cols-2 lg:grid-cols-3'>
            {Object.entries(types).map(([key, label]) => (
              <Label
                key={key}
                className='flex min-w-0 gap-2 rounded-md border px-3 py-2'
              >
                <Checkbox
                  checked={selected.includes(key)}
                  onCheckedChange={(next) =>
                    form.setValue(
                      field,
                      next
                        ? [...selected, key]
                        : selected.filter((c) => c !== key)
                    )
                  }
                />
                {t(label)}
              </Label>
            ))}
          </div>
        </fieldset>
      )}
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <p className='text-muted-foreground text-xs'>
          {t(
            'Keep specific email addresses, domains or IP ranges unchanged with the redaction allowlist.'
          )}
        </p>
        <Button
          type='button'
          variant='link'
          size='sm'
          onClick={props.onOpenAllowlist}
        >
          {t('Manage allowlist')}
        </Button>
      </div>
    </div>
  )
}
