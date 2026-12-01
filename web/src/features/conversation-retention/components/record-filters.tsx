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
import { useQuery } from '@tanstack/react-query'
import type { Table } from '@tanstack/react-table'
import type { KeyboardEvent } from 'react'
import { useTranslation } from 'react-i18next'

import { Combobox } from '@/components/ui/combobox'
import { CompactDateTimeRangePicker } from '@/features/usage-logs/components/compact-date-time-range-picker'
import {
  LogsFilterField,
  LogsFilterInput,
  LogsFilterToolbar,
} from '@/features/usage-logs/components/logs-filter-toolbar'
import { sensitiveDataCategories } from '@/lib/sensitive-data'
import { useAuthStore } from '@/stores/auth-store'

import { getModels } from '../api'
import { auditModeLabels } from '../audit-policy'
import { conversationQueryKeys } from '../query-keys'
import type { ConversationFilters, ConversationSummary } from '../types'

export function RecordFilters<T extends ConversationSummary>(props: {
  privacyHits: boolean
  table: Table<T>
  filters: Omit<ConversationFilters, 'p' | 'page_size'>
  onChange: (patch: Partial<ConversationFilters>) => void
  onReset: () => void
  onSearch: () => void
  isFetching: boolean
}) {
  const { t } = useTranslation()
  const userId = useAuthStore((state) => state.auth.user?.id)
  const models = useQuery({
    queryKey: [...conversationQueryKeys(userId).retained, 'models'],
    queryFn: getModels,
    enabled: !props.privacyHits,
    retry: false,
  })
  const modelOptions = (models.data ?? []).map((model) => ({
    value: model,
    label: model,
  }))
  const handleKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (
      event.key === 'Enter' &&
      !event.nativeEvent.isComposing &&
      !event.defaultPrevented
    ) {
      event.preventDefault()
      props.onSearch()
    }
  }
  const date = (
    <LogsFilterField wide>
      <CompactDateTimeRangePicker
        className='max-sm:h-auto max-sm:min-h-9 max-sm:py-1.5 max-sm:text-start'
        start={
          props.filters.start_timestamp === undefined
            ? undefined
            : new Date(props.filters.start_timestamp * 1000)
        }
        end={
          props.filters.end_timestamp === undefined
            ? undefined
            : new Date(props.filters.end_timestamp * 1000)
        }
        onChange={({ start, end }) =>
          props.onChange({
            start_timestamp: start
              ? Math.floor(start.getTime() / 1000)
              : undefined,
            end_timestamp: end ? Math.floor(end.getTime() / 1000) : undefined,
          })
        }
      />
    </LogsFilterField>
  )
  const fields = props.privacyHits ? (
    <>
      <LogsFilterField>
        <LogsFilterInput
          aria-label={t('Username')}
          placeholder={t('Username')}
          value={props.filters.username ?? ''}
          onKeyDown={handleKeyDown}
          onChange={(event) =>
            props.onChange({ username: event.target.value || undefined })
          }
        />
      </LogsFilterField>
      <LogsFilterField>
        <Combobox
          aria-label={t('Privacy category')}
          placeholder={t('Privacy category')}
          className='h-8 min-w-0 text-sm'
          options={Object.entries(sensitiveDataCategories)
            .filter(([key]) => key !== 'ipv4' && key !== 'ipv6')
            .map(([value, label]) => ({ value, label: t(label) }))}
          value={props.filters.category ?? ''}
          onValueChange={(value) =>
            props.onChange({ category: value || undefined })
          }
        />
      </LogsFilterField>
      <LogsFilterField>
        <Combobox
          aria-label={t('Policy mode')}
          placeholder={t('Policy mode')}
          className='h-8 min-w-0 text-sm'
          options={Object.entries(auditModeLabels).map(([value, label]) => ({
            value,
            label: t(label),
          }))}
          value={props.filters.mode ?? ''}
          onValueChange={(value) =>
            props.onChange({ mode: value || undefined })
          }
        />
      </LogsFilterField>
    </>
  ) : (
    <>
      <LogsFilterField>
        <LogsFilterInput
          onKeyDown={handleKeyDown}
          aria-label={t('User ID')}
          placeholder={t('User ID')}
          type='number'
          min={1}
          step={1}
          value={props.filters.user_id ?? ''}
          onChange={(event) =>
            props.onChange({
              user_id: event.target.value
                ? Number(event.target.value)
                : undefined,
            })
          }
        />
      </LogsFilterField>
      <LogsFilterField>
        <Combobox
          allowCustomValue
          options={modelOptions}
          aria-label={t('Model')}
          placeholder={t('Model')}
          className='h-8 min-w-0 text-sm leading-5'
          value={props.filters.model ?? ''}
          onValueChange={(model) =>
            props.onChange({ model: model || undefined })
          }
          onKeyDown={handleKeyDown}
        />
      </LogsFilterField>
      <LogsFilterField>
        <LogsFilterInput
          onKeyDown={handleKeyDown}
          aria-label={t('Tool')}
          placeholder={t('Tool')}
          value={props.filters.tool ?? ''}
          onChange={(event) =>
            props.onChange({ tool: event.target.value || undefined })
          }
        />
      </LogsFilterField>
    </>
  )
  const count = [
    props.filters.user_id,
    props.filters.model,
    props.filters.tool,
    props.filters.username,
    props.filters.category,
    props.filters.mode,
  ].filter(Boolean).length
  return (
    <LogsFilterToolbar
      inlineMobile
      showViewOptions={false}
      table={props.table}
      primaryFilters={
        <>
          {date}
          {fields}
        </>
      }
      mobilePinnedFilters={date}
      mobileFilters={fields}
      mobileFilterCount={count}
      hasActiveFilters={
        count > 0 ||
        props.filters.start_timestamp !== undefined ||
        props.filters.end_timestamp !== undefined
      }
      searchLoading={props.isFetching}
      onSearch={props.onSearch}
      onReset={props.onReset}
    />
  )
}
