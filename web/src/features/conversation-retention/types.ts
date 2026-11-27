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
export interface ConversationRange {
  start: number
  end: number
  category: string
  rule?: string
}

export interface ConversationPart {
  ranges?: ConversationRange[]
  ranges_truncated?: boolean
  role: string
  kind: 'text' | 'context' | 'tool_call' | 'tool_result' | 'media' | 'reasoning'
  name?: string
  call_id?: string
  text: string
  truncated: boolean
}

export interface ConversationRecord {
  id: number
  request_id: string
  user_id: number
  username: string
  token_id: number
  token_name: string
  created_at: number
  model: string
  tool: string
  session_id: string
  conversation_key: string
  protocol: string
  status_code: number
  response_status?: string
  stream: boolean
  truncated: boolean
  capture_error: string
}

export interface ConversationSummary extends ConversationRecord {
  title: string
  request_count: number
  models: string[]
}

export type PrivacyHitAction =
  | 'observed'
  | 'replaced'
  | 'blocked'
  | 'mixed'
  | 'unknown'

export interface PrivacyHit extends ConversationSummary {
  mode: AuditMode
  categories: string[]
  rules?: string[]
  action: PrivacyHitAction
}

export interface ConversationDetail extends ConversationRecord {
  body_expired?: boolean
  purpose?: 'chat' | 'title' | 'compact'
  audit?: ConversationAudit
  input: ConversationPart[]
  output: ConversationPart[]
}

export type AuditMode = 'off' | 'audit' | 'replace' | 'block'

export interface AuditFinding {
  source?: 'astrlink_guard' | 'builtin' | 'custom'
  category: string
  rule: string
  path: string
  role?: 'user' | 'assistant' | 'tool' | 'function' | 'system' | 'developer'
  action?: 'observed' | 'replaced' | 'blocked'
  count: number
}

export interface ConversationAudit {
  policy_version?: number
  matched_exceptions?: ScopeException[]
  mode: AuditMode
  group: string
  inspection_failed?: boolean
  matched_categories?: string[]
  omitted_findings?: number
  findings: AuditFinding[]
  attempts: {
    policy_version?: number
    matched_exceptions?: ScopeException[]
    destination?: string
    channel_id?: number
    reason?: string
    outcome: 'blocked' | 'sent' | 'unknown' | 'not_sent'
    content_status?: 'clear' | 'matched' | 'unchecked'
    findings?: AuditFinding[]
    matched_categories?: string[]
    omitted_findings?: number
  }[]
}

export type PrivacyScope = 'account_group' | 'route_group' | 'model' | 'channel'
export interface ScopeException {
  scope: PrivacyScope
  value: string
  mode: AuditMode
}

export type AuditDetector = 'regex' | 'local_model'
export type AuditRegexSource = 'builtin' | 'custom'

export interface AuditAllowlistEntry {
  type: 'exact' | 'domain_suffix' | 'ip_cidr'
  value: string
}

export interface AuditPolicy {
  detector?: AuditDetector
  regex_source?: AuditRegexSource
  rule_types?: Record<string, boolean>
  allowlist?: AuditAllowlistEntry[]
  astrlink_guard?: { enabled: boolean; categories: string[] }
  version: 1 | 2
  default_mode: AuditMode
  categories: string[]
  rules: {
    name: string
    pattern: string
    category: string
    replacement?: string
  }[]
  replacement: string
  final_check: 'reject' | 'off'
  exceptions: ScopeException[]
}

export type HitSource = 'builtin' | 'custom' | 'local_model'
export type HitSourceFilter = HitSource | 'all'
export interface HitRequest {
  record_id: number
  request_id: string
  created_at: number
  username: string
  group: string
  model: string
  title: string
  action: PrivacyHitAction
  body_expired: boolean
  hit_count: number
  sources: HitSource[]
  rules: string[]
}

export interface RuleTypeStat {
  category: string
  request_count: number
  hit_count: number
  rule_count: number
}
export interface RuleTypeStats {
  request_count: number
  types: RuleTypeStat[]
  rules: { name: string; request_count: number; hit_count: number }[]
  requests: HitRequest[]
  total: number
}

export interface ConversationFilters {
  p: number
  page_size: number
  username?: string
  category?: string
  mode?: string
  user_id?: number
  start_timestamp?: number
  end_timestamp?: number
  model?: string
  tool?: string
}

export interface ConversationPage<T = ConversationSummary> {
  items: T[]
  total: number
  p: number
  page_size: number
}

export interface RetentionSettings {
  retention_days: number
  body_retention_days: number
}

export interface AuditSettings {
  policy: AuditPolicy
  retention: RetentionSettings
}

export type ConversationCleanupScope =
  | { scope: 'selected'; record_ids: number[] }
  | { scope: 'before'; before_timestamp: number }
  | { scope: 'all' }
