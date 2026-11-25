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

import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'

import { auditModeLabels } from '../audit-policy'
import type { AuditMode } from '../types'

export function AuditModeField(props: {
  label: string
  value: AuditMode
  onChange: (mode: AuditMode) => void
}) {
  const { t } = useTranslation()
  return (
    <NativeSelect
      aria-label={props.label}
      value={props.value}
      className='max-w-full shrink-0 [&_select]:h-9'
      onChange={(event) => props.onChange(event.target.value as AuditMode)}
    >
      {Object.entries(auditModeLabels).map(([value, label]) => (
        <NativeSelectOption key={value} value={value}>
          {t(label)}
        </NativeSelectOption>
      ))}
    </NativeSelect>
  )
}
