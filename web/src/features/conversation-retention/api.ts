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
import type { ApiResponse } from '@/features/profile/types'
import type {
  LogCleanupTaskResult,
  LogCleanupTaskState,
  SystemTask,
} from '@/features/system-settings/types'
import { api } from '@/lib/api'
import {
  createServerError,
  requireServerSuccess,
} from '@/lib/server-error-message'

import type { AuditPreviewRequest, AuditPreviewResult } from './audit-preview'
import type {
  AuditSettings,
  ConversationCleanupScope,
  ConversationDetail,
  ConversationFilters,
  ConversationPage,
  PrivacyHit,
  HitSourceFilter,
  RuleTypeStats,
} from './types'

const base = '/api/conversation-retention'

async function read<T>(path: string, params?: object): Promise<T> {
  const response = params
    ? await api.get<ApiResponse<T>>(base + path, { params })
    : await api.get<ApiResponse<T>>(base + path)
  const body = requireServerSuccess(response.data)
  if (!body.data) throw createServerError(body)
  return body.data
}

export const getRecords = (filters: ConversationFilters) =>
  read<ConversationPage>('/records', filters)
export const getModels = () => read<string[]>('/models')
export const getRecord = (id: number) =>
  read<ConversationDetail>(`/records/${id}`)
export const getPrivacyHits = (filters: ConversationFilters) =>
  read<ConversationPage<PrivacyHit>>('/privacy-hits', filters)
export const getRuleTypeStats = (params: {
  source: HitSourceFilter
  period?: 'all'
  start_timestamp?: number
  end_timestamp?: number
  category?: string
  p: number
  page_size: number
}) => read<RuleTypeStats>('/rule-type-stats', params)
export const getSessionPrivacyHits = (key: string) =>
  read<{ record_id: number; ordinal: number }[]>(
    `/sessions/${encodeURIComponent(key)}/privacy-hits`
  )
export const conversationSessionPageSize = 20

export const getSessionRecords = (key: string, page: number) =>
  read<ConversationPage<ConversationDetail>>(
    `/sessions/${encodeURIComponent(key)}/records`,
    { p: page, page_size: conversationSessionPageSize }
  )
export const getAuditSettings = () => read<AuditSettings>('/audit-settings')

export async function saveAuditSettings(
  values: AuditSettings
): Promise<AuditSettings> {
  const response = await api.put<ApiResponse<AuditSettings>>(
    `${base}/audit-settings`,
    values
  )
  const body = requireServerSuccess(response.data)
  if (!body.data) throw createServerError(body)
  return body.data
}
export const getCleanupTask = (id: string) =>
  read<
    SystemTask<
      { before_timestamp: number },
      LogCleanupTaskState,
      LogCleanupTaskResult
    >
  >(`/cleanup/${encodeURIComponent(id)}`)

export async function startCleanup(
  scope: ConversationCleanupScope
): Promise<string> {
  const response = requireServerSuccess(
    (await api.post<ApiResponse<{ task_id: string }>>(`${base}/cleanup`, scope))
      .data
  )
  if (!response.data?.task_id) throw createServerError(response)
  return response.data.task_id
}

export async function previewAuditPolicy(
  draft: AuditPreviewRequest
): Promise<AuditPreviewResult> {
  const response = await api.post<ApiResponse<AuditPreviewResult>>(
    `${base}/audit-policy/preview`,
    draft
  )
  const body = requireServerSuccess(response.data)
  if (!body.data) throw createServerError(body)
  return body.data
}
