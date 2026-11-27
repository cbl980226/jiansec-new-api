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
import { useId } from 'react'
import { useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'

import type { AuditDetector, AuditRegexSource, AuditSettings } from '../types'

export function AuditDetectionMethod({
  onOpenRules,
}: {
  onOpenRules: () => void
}) {
  const { t } = useTranslation()
  const form = useFormContext<AuditSettings>()
  const policy = form.watch('policy')
  const model = policy.detector === 'local_model'
  const custom = !model && policy.regex_source === 'custom'
  const combined = !model && !policy.regex_source
  const choices = [
    {
      value: 'regex',
      label: t('Regular expressions'),
      description: t(
        'Recognize fixed formats such as phone numbers, keys or internal IDs.'
      ),
    },
    {
      value: 'local_model',
      label: t('Local model'),
      description: t(
        'Use surrounding text to identify names, addresses and other sensitive information.'
      ),
    },
  ]
  const sources = [
    {
      value: 'builtin',
      label: t('Built-in rules'),
      description: t(
        'Use the gateway rules and choose which categories to recognize.'
      ),
    },
    {
      value: 'custom',
      label: t('Custom rules'),
      description: t(
        'Use only the enterprise rules configured by an administrator.'
      ),
    },
  ]
  let detail = {
    title: t('Built-in categories'),
    description: t(
      'Check seven categories, including phone numbers, email addresses and ID card numbers.'
    ),
    action: t('Select built-in categories'),
  }
  if (model) {
    detail = {
      title: t('Current model'),
      description: t(
        'AstrLink Guard runs on this gateway and can identify names, addresses, email addresses and more.'
      ),
      action: t('Select model categories'),
    }
  }
  if (custom) {
    detail = {
      title: t('Enterprise rules'),
      description: t(
        'Define rules for employee IDs, internal tokens and other formats.'
      ),
      action: t('Manage enterprise rules'),
    }
  }
  return (
    <div className='space-y-7'>
      <DetectionChoice
        title={t('Detection method')}
        description={t(
          'Choose one method to identify sensitive information in each request.'
        )}
        value={policy.detector ?? 'regex'}
        choices={choices}
        onChange={(value) => {
          form.setValue('policy.detector', value as AuditDetector)
          if (value === 'local_model' && !policy.regex_source) {
            form.setValue('policy.regex_source', 'builtin')
          }
          form.setValue(
            'policy.astrlink_guard.enabled',
            value === 'local_model'
          )
        }}
      />
      {!model && (
        <DetectionChoice
          title={t('Regex rule source')}
          description={
            combined
              ? t(
                  'Both rule sources are active. Choosing and saving one will replace this setting.'
                )
              : t('Choose which rules to use.')
          }
          value={policy.regex_source ?? ''}
          choices={sources}
          onChange={(value) =>
            form.setValue('policy.regex_source', value as AuditRegexSource)
          }
        />
      )}
      {!combined && (
        <div className='flex flex-wrap items-center justify-between gap-4 rounded-lg border p-4'>
          <div>
            <h4 className='font-medium'>{detail.title}</h4>
            <p className='text-muted-foreground mt-2 text-sm'>
              {detail.description}
            </p>
          </div>
          <Button type='button' variant='link' onClick={onOpenRules}>
            {detail.action}
            <ChevronRight aria-hidden='true' />
          </Button>
        </div>
      )}
    </div>
  )
}

function DetectionChoice(props: {
  title: string
  description: string
  value: string
  choices: { value: string; label: string; description: string }[]
  onChange: (value: string) => void
}) {
  const id = useId()
  return (
    <fieldset className='space-y-3'>
      <legend className='text-base font-medium'>{props.title}</legend>
      <p className='text-muted-foreground text-sm'>{props.description}</p>
      <RadioGroup
        aria-label={props.title}
        value={props.value}
        onValueChange={props.onChange}
        className='grid-cols-1 sm:grid-cols-2'
      >
        {props.choices.map((choice) => (
          <Label
            key={choice.value}
            className='has-data-checked:border-primary has-data-checked:bg-primary/5 flex cursor-pointer items-start gap-3 rounded-lg border p-4'
          >
            <RadioGroupItem
              value={choice.value}
              aria-labelledby={`${id + choice.value}-label`}
              aria-describedby={`${id + choice.value}-desc`}
              className='mt-0.5'
            />
            <span>
              <span id={`${id + choice.value}-label`} className='font-medium'>
                {choice.label}
              </span>
              <span
                id={`${id + choice.value}-desc`}
                className='text-muted-foreground mt-2 block text-xs leading-relaxed'
              >
                {choice.description}
              </span>
            </span>
          </Label>
        ))}
      </RadioGroup>
    </fieldset>
  )
}
