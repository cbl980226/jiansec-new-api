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

import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'

import type { AuditSettings } from '../types'

export function AuditReplacementSettings() {
  const { t } = useTranslation()
  const form = useFormContext<AuditSettings>()
  const error = form.formState.errors.policy?.replacement
  return (
    <section className='space-y-5'>
      <div>
        <h3 className='text-base font-medium'>{t('Replacement settings')}</h3>
        <p className='text-muted-foreground mt-1 text-sm'>
          {t(
            'Replace detected sensitive information with the text below before sending a request.'
          )}
        </p>
      </div>
      <div className='divide-y rounded-lg border px-4'>
        <div className='grid gap-3 py-4 sm:grid-cols-[1fr_minmax(12rem,35%)] sm:items-center'>
          <div>
            <Label htmlFor='audit-replacement'>
              {t('Default replacement text')}
            </Label>
            <p className='text-muted-foreground mt-1 text-xs'>
              {t('Enterprise rules can specify their own replacement text.')}
            </p>
          </div>
          <Input
            id='audit-replacement'
            maxLength={64}
            {...form.register('policy.replacement', {
              validate: (value) => !!value.length || t('Required'),
            })}
            aria-invalid={!!error}
          />
          {error && <p className='text-destructive text-xs'>{error.message}</p>}
        </div>
        <div className='grid gap-3 py-4 sm:grid-cols-[1fr_minmax(12rem,35%)] sm:items-center'>
          <div>
            <Label htmlFor='audit-final-check'>
              {t('If sensitive information remains after replacement')}
            </Label>
            <p className='text-muted-foreground mt-1 text-xs'>
              {t(
                'Applies if content cannot be replaced or sensitive information is still detected afterwards.'
              )}
            </p>
          </div>
          <NativeSelect
            id='audit-final-check'
            {...form.register('policy.final_check')}
          >
            <NativeSelectOption value='reject'>
              {t('Block before sending')}
            </NativeSelectOption>
            <NativeSelectOption value='off'>
              {t('Send anyway')}
            </NativeSelectOption>
          </NativeSelect>
          {form.watch('policy.final_check') === 'off' && (
            <p className='text-muted-foreground text-xs sm:col-span-2'>
              {t('Unreplaced sensitive information may be sent to the model.')}
            </p>
          )}
        </div>
      </div>
    </section>
  )
}
