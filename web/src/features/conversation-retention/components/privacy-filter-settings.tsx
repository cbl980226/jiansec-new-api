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
import { useId } from 'react'
import { useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Accordion } from '@/components/ui/accordion'
import { Alert, AlertTitle, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'
import { SettingsAccordion } from '@/features/system-settings/components/settings-accordion'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { builtInTypes } from '../audit-policy'
import type { AuditSettings } from '../types'
import { AuditModeField } from './audit-mode-field'
import { AuditRuleFields } from './audit-rule-fields'
import { HandlingExample } from './handling-example'
import { ScopeExceptions } from './scope-exceptions'

export function PrivacyFilterSettings(props: {
  sections: string[]
  onSectionsChange: (sections: string[]) => void
}) {
  const { t, i18n } = useTranslation()
  const id = useId()
  const form = useFormContext<AuditSettings>()
  const policy = form.watch('policy')
  const allBuiltins = Object.keys(builtInTypes)
  const allSelected = policy.categories.length === allBuiltins.length
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const replacementApplies =
    policy.default_mode === 'replace' ||
    policy.exceptions.some((item) => item.mode === 'replace') ||
    !policy.replacement
  const legacy = policy.version === 1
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
                mask_replies,
                exceptions,
              } = policy
              form.setValue('policy', {
                version: 2,
                default_mode,
                categories,
                rules,
                replacement,
                final_check,
                mask_replies,
                exceptions,
              })
            }}
          >
            {t('Switch to unified rules')}
          </Button>
        </Alert>
      )}
      <fieldset disabled={legacy} className='min-w-0'>
        <div className='flex flex-wrap items-start justify-between gap-x-3 gap-y-2 pb-4'>
          <div className='min-w-44 flex-1'>
            <h3 className='text-sm font-medium'>{t('Sensitive data handling')}</h3>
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
        <div className='flex items-center justify-between gap-3 border-b py-3'>
          <div>
            <Label htmlFor={id}>
              {t('Mask sensitive data in model replies')}
            </Label>
            <p className='text-muted-foreground mt-1 text-xs leading-relaxed'>
              {t('Use the same detection rules for text returned to users.')}
            </p>
          </div>
          <Switch
            id={id}
            checked={policy.mask_replies}
            onCheckedChange={(enabled) =>
              form.setValue('policy.mask_replies', enabled)
            }
          />
        </div>
        <Accordion
          multiple
          value={props.sections}
          onValueChange={(sections) => props.onSectionsChange(sections)}
        >
          <SettingsAccordion
            value='rules'
            title={t('Detection rules')}
            summary={t('{{builtins}} built-in · {{rules}} enterprise', {
              builtins: formatNumber(policy.categories.length, locale),
              rules: formatNumber(policy.rules.length, locale),
            })}
            keepMounted
          >
            <section className='space-y-3'>
              <div className='flex flex-wrap items-center justify-between gap-2'>
                <h4 className='font-medium'>{t('Built-in types')}</h4>
                <Button
                  type='button'
                  size='sm'
                  variant='outline'
                  onClick={() =>
                    form.setValue(
                      'policy.categories',
                      allSelected ? [] : allBuiltins
                    )
                  }
                >
                  {allSelected ? t('Clear all') : t('Select all')}
                </Button>
              </div>
              <div className='grid grid-cols-2 gap-2 sm:grid-cols-3'>
                {Object.entries(builtInTypes).map(([key, label]) => (
                  <Label key={key} className='min-w-0 gap-2 py-1.5'>
                    <Checkbox
                      checked={policy.categories.includes(key)}
                      onCheckedChange={(checked) =>
                        form.setValue(
                          'policy.categories',
                          checked
                            ? [...policy.categories, key]
                            : policy.categories.filter((c) => c !== key)
                        )
                      }
                    />
                    {t(label)}
                  </Label>
                ))}
              </div>
              {!policy.categories.length && !policy.rules.length && (
                <p className='text-muted-foreground text-xs'>
                  {t(
                    'Enable a built-in type or add an enterprise rule to detect sensitive data.'
                  )}
                </p>
              )}
              <AuditRuleFields />
            </section>
          </SettingsAccordion>
          {replacementApplies && (
            <SettingsAccordion
              value='replacement'
              title={t('Replacement settings')}
              summary={`${policy.replacement} · ${policy.final_check === 'reject' ? t('Block if replacement fails') : t('Allow if replacement fails')}`}
              keepMounted
            >
              <div className='grid gap-3'>
                <Label className='grid gap-1.5'>
                  {t('Default replacement text')}
                  <Input
                    maxLength={64}
                    {...form.register('policy.replacement', {
                      validate: (value) => !!value.length || t('Required'),
                    })}
                    aria-invalid={!!form.formState.errors.policy?.replacement}
                  />
                </Label>
                {form.formState.errors.policy?.replacement && (
                  <p className='text-destructive text-xs'>
                    {form.formState.errors.policy.replacement.message}
                  </p>
                )}
                <Label className='grid gap-1.5'>
                  {t('When sensitive data remains')}
                  <NativeSelect {...form.register('policy.final_check')}>
                    <NativeSelectOption value='reject'>
                      {t('Block before sending')}
                    </NativeSelectOption>
                    <NativeSelectOption value='off'>
                      {t('Allow sending')}
                    </NativeSelectOption>
                  </NativeSelect>
                </Label>
                <p className='text-muted-foreground text-xs'>
                  {t(
                    'Applies when the outgoing request still contains sensitive data, including content that cannot be rewritten.'
                  )}
                </p>
              </div>
            </SettingsAccordion>
          )}
          <SettingsAccordion
            value='exceptions'
            title={t('Scope exceptions')}
            summary={
              policy.exceptions.length
                ? t('{{number}} configured', {
                    number: formatNumber(policy.exceptions.length, locale),
                  })
                : t('Using default settings')
            }
          >
            <ScopeExceptions />
          </SettingsAccordion>
          <SettingsAccordion
            value='example'
            title={t('View handling example')}
            summary={t('Built-in phone number example')}
          >
            <HandlingExample policy={policy} />
          </SettingsAccordion>
        </Accordion>
      </fieldset>
    </>
  )
}
