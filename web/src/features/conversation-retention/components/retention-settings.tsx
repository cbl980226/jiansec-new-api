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

import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from '@/components/ui/input-group'
import { safeNumberFieldProps } from '@/features/system-settings/utils/numeric-field'

import type { AuditSettings } from '../types'

export function RetentionFields() {
  const { t } = useTranslation()
  const form = useFormContext<AuditSettings>()
  const rangeMessage = t(
    'Conversation retention must be between 1 and 3650 days'
  )
  return (
    <>
      <div className='divide-y rounded-lg border px-5 py-3'>
        {(['retention_days', 'body_retention_days'] as const).map((name) => (
          <FormField
            key={name}
            control={form.control}
            name={`retention.${name}`}
            rules={{
              validate: (value, settings) => {
                if (!Number.isInteger(value) || value < 1 || value > 3650) {
                  return rangeMessage
                }
                if (
                  name === 'body_retention_days' &&
                  value > settings.retention.retention_days
                ) {
                  return t('Body retention cannot exceed record retention.')
                }
                return true
              },
            }}
            render={({ field }) => (
              <FormItem className='grid min-w-0 gap-2 py-3 first:pt-0 sm:grid-cols-[minmax(0,1fr)_9rem] sm:items-center'>
                <div className='min-w-0'>
                  <FormLabel>
                    {name === 'retention_days'
                      ? t('Audit record retention')
                      : t('Conversation body retention')}
                  </FormLabel>
                  <p className='text-muted-foreground mt-1 text-xs'>
                    {name === 'retention_days'
                      ? t(
                          'Request time, model, matched rules and handling results.'
                        )
                      : t('User input and model replies.')}
                  </p>
                </div>
                <InputGroup>
                  <FormControl>
                    <InputGroupInput
                      type='number'
                      min={1}
                      max={3650}
                      step={1}
                      {...safeNumberFieldProps(field)}
                    />
                  </FormControl>
                  <InputGroupAddon align='inline-end'>
                    <FormDescription>{t('days')}</FormDescription>
                  </InputGroupAddon>
                </InputGroup>
                <FormMessage className='sm:col-span-2' />
              </FormItem>
            )}
          />
        ))}
      </div>
      <p className='text-muted-foreground mt-1 text-xs'>
        {t(
          'Choose 1–3650 days. Body retention cannot exceed record retention.'
        )}
      </p>
      <section className='bg-muted/40 mt-6 space-y-2 rounded-lg border p-5 text-sm'>
        <h3 className='font-medium'>
          {t('What remains after conversation bodies expire?')}
        </h3>
        <p>
          {t(
            'For example, if records are kept for 30 days and bodies for 7, days 8–30 show the request time, model and handling result, without the original text.'
          )}
        </p>
        <p className='text-muted-foreground text-xs'>
          {t(
            'Original content replaced before sending follows the same body retention period.'
          )}
        </p>
      </section>
    </>
  )
}
