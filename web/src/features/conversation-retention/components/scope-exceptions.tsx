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
import { useQueries, useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table/static/static-data-table'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { ComboboxInput } from '@/components/ui/combobox-input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import {
  getAllModels,
  getChannel,
  getChannels,
  searchChannels,
} from '@/features/channels/api'
import { channelsQueryKeys } from '@/features/channels/lib/channel-actions'
import { getGroups } from '@/features/users/api'
import { useDebounce } from '@/hooks/use-debounce'
import { requireServerSuccess } from '@/lib/server-error-message'

import { privacyScopes } from '../audit-policy'
import type { AuditSettings, PrivacyScope, ScopeException } from '../types'
import { AuditModeField } from './audit-mode-field'

export function ScopeExceptions() {
  const { t } = useTranslation()
  const form = useFormContext<AuditSettings>()
  const exceptions = form.watch('policy.exceptions')
  const [editing, setEditing] = useState<number | null>(null)
  const [draft, setDraft] = useState<ScopeException>({
    scope: 'account_group',
    value: '',
    mode: 'audit',
  })
  const isGroup =
    draft.scope === 'account_group' || draft.scope === 'route_group'
  const groups = useQuery({
    queryKey: ['groups'],
    queryFn: async () => requireServerSuccess(await getGroups()),
    select: (response) => response.data ?? [],
    enabled: editing !== null && isGroup,
    staleTime: 300_000,
  })
  const models = useQuery({
    queryKey: ['privacy-filter', 'model-options'],
    queryFn: async () => requireServerSuccess(await getAllModels()).data ?? [],
    enabled: editing !== null && draft.scope === 'model',
    staleTime: 300_000,
  })
  const editingChannel = editing !== null && draft.scope === 'channel'
  const keyword = useDebounce(editingChannel ? draft.value.trim() : '', 250)
  const channels = useQuery({
    queryKey: ['privacy-filter', 'channel-options', keyword],
    queryFn: async () => {
      const page = { p: 1, page_size: 100 }
      const response = keyword
        ? await searchChannels({ ...page, keyword })
        : await getChannels(page)
      return requireServerSuccess(response).data?.items ?? []
    },
    enabled: editingChannel,
    staleTime: 300_000,
  })
  const savedChannels = useQueries({
    queries: exceptions
      .filter((item) => item.scope === 'channel')
      .map((item) => {
        const id = Number(item.value)
        return {
          queryKey: channelsQueryKeys.detail(id),
          queryFn: async () => requireServerSuccess(await getChannel(id)),
          staleTime: 300_000,
          retry: false,
          meta: { errorToast: false },
        }
      }),
  })
  let options: { value: string; label: string }[]
  if (isGroup) {
    options = (groups.data ?? []).map((value) => ({ value, label: value }))
  } else if (draft.scope === 'model') {
    options = (models.data ?? []).map(({ id }) => ({ value: id, label: id }))
  } else {
    options = (channels.data ?? []).map(({ id, name }) => ({
      value: String(id),
      label: `${name} (#${id})`,
    }))
  }
  const channelNames = new Map(
    (channels.data ?? []).map(({ id, name }) => [String(id), name])
  )
  for (const result of savedChannels) {
    const channel = result.data?.data
    if (channel?.name) channelNames.set(String(channel.id), channel.name)
  }
  const value = draft.value.trim()
  const invalidChannel =
    draft.scope === 'channel' &&
    (!/^[1-9][0-9]*$/.test(value) || !Number.isSafeInteger(Number(value)))
  const duplicate = exceptions.some(
    (item, index) =>
      index !== editing && item.scope === draft.scope && item.value === value
  )
  return (
    <div className='space-y-3'>
      <div className='flex flex-wrap items-start justify-between gap-3'>
        <p className='text-muted-foreground max-w-prose text-sm'>
          {t(
            'When several settings apply, blocking takes priority, followed by replacement, recording, and no processing.'
          )}
        </p>
        <Button
          type='button'
          size='sm'
          variant='outline'
          onClick={() => {
            setDraft({
              scope: 'account_group',
              value: '',
              mode: form.getValues('policy.default_mode'),
            })
            setEditing(exceptions.length)
          }}
        >
          {t('Add exception')}
        </Button>
      </div>
      <StaticDataTable
        data={exceptions}
        getRowKey={(item) => JSON.stringify([item.scope, item.value])}
        emptyContent={t(
          'No individual settings yet. All requests use the site default.'
        )}
        columns={[
          {
            id: 'scope',
            header: t('Applies to'),
            cell: (item) => t(privacyScopes[item.scope]),
          },
          {
            id: 'value',
            header: t('Selected item'),
            cell: (item) =>
              item.scope === 'channel'
                ? `${channelNames.get(item.value) ?? ''} #${item.value}`.trim()
                : item.value,
          },
          {
            id: 'mode',
            header: t('Handling action'),
            cell: (item, index) => (
              <AuditModeField
                label={`${t('Handling action')} · ${item.value}`}
                value={item.mode}
                onChange={(mode) =>
                  form.setValue(`policy.exceptions.${index}.mode`, mode, {
                    shouldDirty: true,
                  })
                }
              />
            ),
          },
          {
            id: 'actions',
            header: <span className='sr-only'>{t('Actions')}</span>,
            cell: (item, index) => (
              <div className='flex justify-end gap-2'>
                <Button
                  type='button'
                  size='sm'
                  variant='outline'
                  aria-label={t('Edit {{name}}', { name: item.value })}
                  onClick={() => {
                    setDraft(item)
                    setEditing(index)
                  }}
                >
                  {t('Edit')}
                </Button>
                <Button
                  type='button'
                  size='sm'
                  variant='outline'
                  aria-label={t('Remove {{name}}', { name: item.value })}
                  onClick={() =>
                    form.setValue(
                      'policy.exceptions',
                      exceptions.filter((_, i) => i !== index),
                      { shouldDirty: true }
                    )
                  }
                >
                  {t('Remove')}
                </Button>
              </div>
            ),
          },
        ]}
      />
      {editing !== null && (
        <Dialog
          open
          title={
            editing === exceptions.length
              ? t('Add exception')
              : t('Edit exception')
          }
          onOpenChange={(open) => {
            if (!open) setEditing(null)
          }}
          footer={
            <>
              <Button
                type='button'
                variant='outline'
                onClick={() => setEditing(null)}
              >
                {t('Cancel')}
              </Button>
              <Button
                type='button'
                disabled={!value || invalidChannel || duplicate}
                onClick={() => {
                  const next = [...exceptions]
                  next[editing] = { ...draft, value }
                  form.setValue('policy.exceptions', next, {
                    shouldDirty: true,
                  })
                  setEditing(null)
                }}
              >
                {t('Apply')}
              </Button>
            </>
          }
        >
          <div className='grid gap-4'>
            <Label className='grid gap-1.5'>
              {t('Applies to')}
              <NativeSelect
                value={draft.scope}
                onChange={(e) =>
                  setDraft({
                    ...draft,
                    scope: e.target.value as PrivacyScope,
                    value: '',
                  })
                }
              >
                {Object.entries(privacyScopes).map(([key, label]) => (
                  <NativeSelectOption key={key} value={key}>
                    {t(label)}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            </Label>
            <div className='grid gap-1.5'>
              <Label htmlFor='privacy-scope-value'>
                {t(privacyScopes[draft.scope])}
              </Label>
              <ComboboxInput
                id='privacy-scope-value'
                key={draft.scope}
                allowCustomValue
                options={options}
                value={draft.value}
                onValueChange={(value) => setDraft({ ...draft, value })}
                aria-invalid={!!value && (invalidChannel || duplicate)}
                placeholder={t('Select or type...')}
              />
              {invalidChannel && value && (
                <p className='text-destructive text-xs'>
                  {t('Enter a positive channel ID')}
                </p>
              )}
              {duplicate && (
                <p className='text-destructive text-xs'>
                  {t('An exception already exists for this scope.')}
                </p>
              )}
              {draft.scope === 'route_group' && (
                <p className='text-muted-foreground text-xs'>
                  {t('The routing group selected for this API request.')}
                </p>
              )}
            </div>
            <div className='grid gap-1.5'>
              <span className='text-sm font-medium'>
                {t('Handling action')}
              </span>
              <AuditModeField
                label={t('Handling action')}
                value={draft.mode}
                onChange={(mode) => setDraft({ ...draft, mode })}
              />
            </div>
          </div>
        </Dialog>
      )}
    </div>
  )
}
