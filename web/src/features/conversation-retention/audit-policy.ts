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

import type {
  AuditMode,
  AuditPolicy,
  HitSource,
  PrivacyHitAction,
  PrivacyScope,
  ScopeException,
} from './types'

export const hitSourceLabels = {
  builtin: 'Built-in regex',
  custom: 'Custom regex',
  local_model: 'Local model',
} satisfies Record<HitSource, string>

export const auditModeLabels = {
  off: 'Do not process',
  audit: 'Record only',
  replace: 'Replace before sending',
  block: 'Block before sending',
} satisfies Record<AuditMode, string>

export function privacyCategoryKey(category: string, rule?: string): string {
  if (category === 'ipv4' || category === 'ipv6') return 'ip'
  if (category.startsWith('custom:')) return `type:${category}`
  if (category === 'custom' && rule) return `custom:${rule}`
  return category
}

export function privacyCategoryLabel(
  t: TFunction,
  category: string,
  rule?: string
): string {
  if (category.startsWith('custom:')) return category.slice('custom:'.length)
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
export const privacyActionBackgrounds = {
  observed: 'bg-info/10',
  replaced: 'bg-success/10',
  blocked: 'bg-destructive/10',
  mixed: 'bg-warning/10',
  unknown: 'bg-muted',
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

export const privacyScopes = {
  account_group: 'Account group',
  model: 'Model',
  channel: 'Channel',
  route_group: 'Routing group',
} satisfies Record<PrivacyScope, string>

export const builtInTypes = {
  phone: 'Phone number',
  email: 'Email address',
  id_card: 'ID card number',
  bank_card: 'Bank card number',
  api_key: 'API key',
  password: 'Passwords marked as passwords',
  ip: 'IP address',
}

// The settings API uses the model's native labels. Evidence uses the shared
// audit category for cards and IP addresses, regardless of which detector matched.
export const astrLinkGuardTypes = {
  private_person: sensitiveDataCategories.private_person,
  private_address: sensitiveDataCategories.private_address,
  private_date: 'Personal dates (such as birthdays)',
  account: 'Account IDs (such as usernames)',
  phone: sensitiveDataCategories.phone,
  email: sensitiveDataCategories.email,
  payment_card: sensitiveDataCategories.bank_card,
  ip_address: sensitiveDataCategories.ip,
  url: 'Website addresses (URLs)',
  common_secret: 'Passwords, keys and other credentials',
}

export function auditPolicyDraft(policy: AuditPolicy): AuditPolicy {
  const detector =
    policy.detector ??
    (policy.astrlink_guard?.enabled ? 'local_model' : 'regex')
  let regexSource = policy.regex_source
  if (!regexSource) {
    if (policy.rules.length > 0 && policy.categories.length === 0) {
      regexSource = 'custom'
    } else if (policy.rules.length === 0 || detector === 'local_model') {
      regexSource = 'builtin'
    }
    // Older policies with both lists keep running both until a source is chosen.
  }
  let ruleTypes = policy.rule_types
  if (!ruleTypes) {
    for (const rule of policy.rules) {
      if (rule.category === 'custom' || rule.category === 'api_key') {
        ruleTypes ??= {}
        ruleTypes[rule.category] = true
      }
    }
  }
  return {
    ...policy,
    ...(ruleTypes ? { rule_types: ruleTypes } : {}),
    detector,
    regex_source: regexSource,
    astrlink_guard: {
      enabled: detector === 'local_model',
      categories: policy.astrlink_guard?.categories ?? [
        'private_person',
        'private_address',
      ],
    },
    allowlist: policy.allowlist ?? [],
  }
}

export function matchingScopeExceptions(
  exceptions: ScopeException[],
  scopes: Partial<Record<PrivacyScope, string>>
): ScopeException[] {
  // Match the gateway's trailing @key:value modifiers; other @ characters
  // belong to the model name.
  const model = scopes.model ?? ''
  const baseModel =
    model.replace(/(?:@[A-Za-z][A-Za-z0-9_-]*:[^@]*)+$/, '') || model
  return exceptions.filter(
    (item) =>
      scopes[item.scope] === item.value ||
      (item.scope === 'model' && item.value === baseModel)
  )
}

export function strictestMode(
  exceptions: ScopeException[],
  fallback: AuditMode
): AuditMode {
  for (const mode of ['block', 'replace', 'audit', 'off'] as const) {
    if (exceptions.some((item) => item.mode === mode)) return mode
  }
  return fallback
}
