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
import { useFieldArray, useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'

import type { AuditSettings } from '../types'

export function AuditRuleFields() {
  const { t } = useTranslation()
  const form = useFormContext<AuditSettings>()
  const rules = useFieldArray({ control: form.control, name: 'policy.rules' })
  return (
    <section className='space-y-3'>
      <div className='mt-4 flex items-center justify-between gap-2'>
        <h4 className='font-medium'>{t('Enterprise rules')}</h4>
        <Button
          type='button'
          variant='outline'
          size='sm'
          onClick={() =>
            rules.append({ name: '', pattern: '', category: 'custom' })
          }
        >
          {t('Add rule')}
        </Button>
      </div>
      {!rules.fields.length && (
        <p className='text-muted-foreground text-xs'>
          {t('No enterprise rules configured.')}
        </p>
      )}

      {rules.fields.map((rule, index) => (
        <div
          key={rule.id}
          className='grid gap-2 rounded-md border p-3 sm:grid-cols-2'
        >
          <FormField
            control={form.control}
            name={`policy.rules.${index}.name`}
            rules={{
              validate: (value, settings) => {
                const name = value.trim()
                if (!name) return t('Required')
                return (
                  !settings.policy.rules
                    .slice(0, index)
                    .some((item) => item.name.trim() === name) ||
                  t('Rule names must be unique')
                )
              },
            }}
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Name')}</FormLabel>
                <FormControl>
                  <Input required {...field} />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <Label className='grid gap-1'>
            {t('Category')}
            <NativeSelect {...form.register(`policy.rules.${index}.category`)}>
              <NativeSelectOption value='custom'>
                {t('Custom rule')}
              </NativeSelectOption>
              <NativeSelectOption value='api_key'>
                {t('API key')}
              </NativeSelectOption>
            </NativeSelect>
          </Label>
          <FormField
            control={form.control}
            name={`policy.rules.${index}.pattern`}
            rules={{ validate: (value) => !!value.trim() || t('Required') }}
            render={({ field }) => (
              <FormItem className='sm:col-span-2'>
                <FormLabel>{t('Regular expression')}</FormLabel>
                <FormControl>
                  <Input
                    required
                    className='font-mono'
                    spellCheck={false}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <Label className='grid gap-1 sm:col-span-2'>
            {t('Replacement text (optional)')}
            <Input
              maxLength={64}
              {...form.register(`policy.rules.${index}.replacement`, {
                setValueAs: (value) => value || undefined,
              })}
              placeholder={form.watch('policy.replacement')}
            />
          </Label>
          <Button
            type='button'
            size='sm'
            variant='ghost'
            className='justify-self-start'
            onClick={() => rules.remove(index)}
          >
            {t('Remove rule')}
          </Button>
        </div>
      ))}
    </section>
  )
}
