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
import type { TFunction } from 'i18next'

import { sensitiveDataCategories } from '@/lib/sensitive-data'

import type { AuditMode, PrivacyHitAction } from './types'

export const auditModeLabels = {
  off: 'Audit off',
  audit: 'Audit only',
  replace: 'Replace before sending',
  block: 'Block before sending',
} satisfies Record<AuditMode, string>

export function privacyCategoryKey(category: string, rule?: string): string {
  if (category === 'ipv4' || category === 'ipv6') return 'ip'
  if (category === 'custom' && rule) return `custom:${rule}`
  return category
}

export function privacyCategoryLabel(
  t: TFunction,
  category: string,
  rule?: string
): string {
  const label = t(sensitiveDataCategories[category] ?? category)
  return category === 'custom' && rule && rule !== category
    ? `${label} · ${rule}`
    : label
}

export const privacyActionLabels = {
  observed: 'Recorded only',
  replaced: 'Value replaced',
  blocked: 'Blocked before sending',
  mixed: 'Mixed actions',
  unknown: 'Unknown',
} satisfies Record<PrivacyHitAction, string>
export const privacyActionColors = {
  observed: 'neutral',
  replaced: 'success',
  blocked: 'danger',
  mixed: 'warning',
  unknown: 'neutral',
} as const

export function privacyEvidenceSource(role?: string) {
  if (role === 'user') return 'user'
  if (role === 'tool' || role === 'function') return 'tool'
  return 'input'
}

export function privacyEvidenceKey(
  role: string | undefined,
  category: string,
  rule?: string
): string {
  return `${privacyEvidenceSource(role)}:${privacyCategoryKey(category, rule)}`
}
