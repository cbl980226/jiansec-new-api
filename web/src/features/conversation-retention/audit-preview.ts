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
import type {
  AuditAllowlistEntry,
  AuditMode,
  AuditPolicy,
  ScopeException,
} from './types'

export interface AuditPreviewRequest {
  policy: AuditPolicy
  text: string
  context: {
    account_group?: string
    routing_group?: string
    model?: string
    channel_id?: number
  }
}

export interface AuditPreviewResult {
  inspection_failed?: boolean
  matched_exceptions?: ScopeException[]
  mode: AuditMode
  disposition: 'pass' | 'audit' | 'replace' | 'reject'
  output?: string
  matches: {
    start: number
    end: number
    source: 'builtin' | 'custom' | 'local_model'
    category: string
    rule: string
    allowlist_type?: AuditAllowlistEntry['type']
  }[]
}
