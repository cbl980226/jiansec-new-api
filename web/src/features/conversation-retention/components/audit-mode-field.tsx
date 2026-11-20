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
import { useTranslation } from 'react-i18next'

import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'

import { auditModeLabels } from '../audit-policy'
import type { AuditMode } from '../types'

export function AuditModeField(props: {
  label: string
  value: AuditMode
  onChange: (mode: AuditMode) => void
}) {
  const { t } = useTranslation()
  const id = useId()
  const actionId = useId()
  const protect = props.value === 'replace' || props.value === 'block'
  return (
    <fieldset className='min-w-0 space-y-2'>
      <legend className='text-sm font-medium break-all'>{props.label}</legend>
      <div className='flex flex-wrap items-center gap-2'>
        <Label htmlFor={id}>{t('Mode')}</Label>
        <NativeSelect
          id={id}
          value={protect ? 'protect' : props.value}
          onChange={(e) =>
            props.onChange(
              e.target.value === 'protect'
                ? 'block'
                : (e.target.value as 'audit' | 'off')
            )
          }
        >
          <NativeSelectOption value='off'>
            {t(auditModeLabels.off)}
          </NativeSelectOption>
          <NativeSelectOption value='audit'>
            {t(auditModeLabels.audit)}
          </NativeSelectOption>
          <NativeSelectOption value='protect'>
            {t('Protection')}
          </NativeSelectOption>
        </NativeSelect>
        {protect && (
          <>
            <Label htmlFor={actionId}>{t('Action')}</Label>
            <NativeSelect
              id={actionId}
              value={props.value}
              onChange={(e) =>
                props.onChange(e.target.value as 'block' | 'replace')
              }
            >
              <NativeSelectOption value='block'>
                {t(auditModeLabels.block)}
              </NativeSelectOption>
              <NativeSelectOption value='replace'>
                {t(auditModeLabels.replace)}
              </NativeSelectOption>
            </NativeSelect>
          </>
        )}
      </div>
    </fieldset>
  )
}
