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
      <p className='text-muted-foreground mb-4 text-sm'>
        {t(
          'Expired records and bodies are cleaned up hourly according to their retention periods.'
        )}
      </p>
      <div className='grid min-w-0 gap-4 sm:grid-cols-2'>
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
              <FormItem className='min-w-0'>
                <FormLabel>
                  {name === 'retention_days'
                    ? t('Request records and metadata')
                    : t('Request and response bodies')}
                </FormLabel>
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
                <FormMessage />
              </FormItem>
            )}
          />
        ))}
      </div>
    </>
  )
}
