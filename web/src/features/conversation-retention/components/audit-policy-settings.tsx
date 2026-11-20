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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { SlidersHorizontal } from 'lucide-react'
import { useCallback, useEffect, useId, useState } from 'react'
import { flushSync } from 'react-dom'
import { useForm, type FieldPath } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Combobox } from '@/components/ui/combobox'
import { Form } from '@/components/ui/form'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { SettingsForm } from '@/features/system-settings/components/settings-form-layout'
import { getGroups } from '@/features/users/api'
import { handleServerError } from '@/lib/handle-server-error'
import {
  getServerErrorSources,
  requireServerSuccess,
} from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { getAuditSettings, saveAuditSettings } from '../api'
import type { AuditSettings } from '../types'
import { AuditModeField } from './audit-mode-field'
import { AuditRuleFields } from './audit-rule-fields'
import { RetentionFields } from './retention-settings'

export function AuditSettingsDialog(props: {
  openRetentionSettings?: boolean
  onRetentionSettingsClose?: () => void
}) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const formId = useId()
  const userId = useAuthStore((state) => state.auth.user?.id)

  const client = useQueryClient()
  const query = useQuery({
    queryKey: ['conversation-retention', userId, 'audit-settings'],
    queryFn: getAuditSettings,
    enabled: open,
    retry: false,
  })
  const openDialog = useCallback(() => {
    void client.resetQueries({
      queryKey: ['conversation-retention', userId, 'audit-settings'],
      exact: true,
    })
    setOpen(true)
  }, [client, userId])
  useEffect(() => {
    if (props.openRetentionSettings) openDialog()
  }, [props.openRetentionSettings, openDialog])

  function closeDialog() {
    setOpen(false)
    if (props.openRetentionSettings) props.onRetentionSettingsClose?.()
  }

  const save = useMutation({
    mutationFn: saveAuditSettings,
    meta: { errorToast: false },
    onSuccess: (settings) => {
      client.setQueryData(
        ['conversation-retention', userId, 'audit-settings'],
        settings
      )
      closeDialog()
      toast.success(t('Saved successfully'))
    },
  })

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (save.isPending) return
        if (next) openDialog()
        else closeDialog()
      }}
      title={t('Audit settings')}
      description={t(
        'Manage sensitive data auditing and conversation retention.'
      )}
      trigger={
        <Button variant='outline' size='sm' className='self-start'>
          <SlidersHorizontal aria-hidden='true' />
          {t('Audit settings')}
        </Button>
      }
      contentHeight='min(20rem, 53dvh)'
      headerClassName='pr-7'
      bodyClassName='h-full'
      footerClassName='flex-row flex-wrap items-center justify-end sm:py-4'
      footer={
        <div className='ms-auto flex items-center gap-2'>
          <Button
            variant='outline'
            disabled={save.isPending}
            onClick={closeDialog}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            form={formId}
            disabled={!query.data || save.isPending}
          >
            {t('Save')}
          </Button>
        </div>
      }
    >
      {query.isPending && <LoadingState />}
      {query.isLoadingError && (
        <ErrorState
          title={t('Failed to load audit settings')}
          onRetry={() => void query.refetch()}
        />
      )}
      {open && query.data && (
        <AuditSettingsForm
          formId={formId}
          settings={query.data}
          initialTab={props.openRetentionSettings ? 'retention' : 'default'}
          onSave={save.mutateAsync}
          saving={save.isPending}
        />
      )}
    </Dialog>
  )
}

const panelClassName =
  'min-h-0 overflow-y-auto overscroll-contain px-1 pt-5 pb-1'

function AuditSettingsForm(props: {
  formId: string
  settings: AuditSettings
  initialTab: 'default' | 'retention'
  onSave: (value: AuditSettings) => Promise<AuditSettings>
  saving: boolean
}) {
  const { t } = useTranslation()
  const form = useForm<AuditSettings>({ defaultValues: props.settings })
  const [tab, setTab] = useState<string>(props.initialTab)
  const defaultMode = form.watch('policy.default_mode')
  const overrides = form.watch('policy.groups')
  const [selectedGroup, setSelectedGroup] = useState<string | null>(null)
  const groups = useQuery({
    queryKey: ['groups'],
    queryFn: async () => requireServerSuccess(await getGroups()),
    staleTime: 5 * 60 * 1000,
    enabled: tab === 'groups',
  })
  const options = (groups.data?.data ?? [])
    .filter((group) => !Object.hasOwn(overrides, group))
    .map((group) => ({ value: group, label: group }))
  function focusField(
    section: 'rules' | 'retention',
    path: FieldPath<AuditSettings>
  ) {
    flushSync(() => setTab(section))
    form.setFocus(path)
  }

  async function submit(values: AuditSettings) {
    try {
      await props.onSave(values)
    } catch (error) {
      for (const source of getServerErrorSources(error)) {
        if (
          source.message_key !==
          'Invalid pattern for sensitive data rule {{name}}'
        ) {
          continue
        }
        const params = source.message_params
        if (!params || typeof params !== 'object' || !('name' in params)) {
          continue
        }
        const index = values.policy.rules.findIndex(
          (rule) => rule.name.trim() === params.name
        )
        if (index >= 0) {
          form.setError(`policy.rules.${index}.pattern`, {
            type: 'server',
            message: t('Invalid pattern for sensitive data rule {{name}}', {
              name: values.policy.rules[index].name,
            }),
          })
          focusField('rules', `policy.rules.${index}.pattern`)
          return
        }
      }
      handleServerError(error)
    }
  }

  return (
    <Form {...form}>
      <SettingsForm
        id={props.formId}
        noValidate
        className='block h-full'
        onSubmit={form.handleSubmit(submit, (errors) => {
          const index = form
            .getValues('policy.rules')
            .findIndex(
              (_, i) =>
                errors.policy?.rules?.[i]?.name ||
                errors.policy?.rules?.[i]?.pattern
            )
          if (index >= 0) {
            focusField(
              'rules',
              `policy.rules.${index}.${errors.policy?.rules?.[index]?.name ? 'name' : 'pattern'}`
            )
          } else if (errors.retention?.retention_days) {
            focusField('retention', 'retention.retention_days')
          } else if (errors.retention?.body_retention_days) {
            focusField('retention', 'retention.body_retention_days')
          }
        })}
      >
        <fieldset disabled={props.saving} className='h-full min-w-0'>
          <Tabs
            value={tab}
            onValueChange={(value) => setTab(String(value))}
            className='h-full min-h-0 gap-0'
          >
            <TabsList
              aria-label={t('Audit settings')}
              className='grid w-full shrink-0 grid-cols-2 group-data-horizontal/tabs:h-auto sm:grid-cols-4'
            >
              <TabsTrigger
                className='min-h-9 text-balance whitespace-normal max-sm:px-0.5 max-sm:text-xs'
                value='default'
              >
                {t('Site default')}
              </TabsTrigger>
              <TabsTrigger
                className='min-h-9 text-balance whitespace-normal max-sm:px-0.5 max-sm:text-xs'
                value='groups'
              >
                {t('Group overrides')}
              </TabsTrigger>
              <TabsTrigger
                className='min-h-9 text-balance whitespace-normal max-sm:px-0.5 max-sm:text-xs'
                value='rules'
              >
                {t('Enterprise rules')}
              </TabsTrigger>
              <TabsTrigger
                className='min-h-9 text-balance whitespace-normal max-sm:px-0.5 max-sm:text-xs'
                value='retention'
              >
                {t('Retention period')}
              </TabsTrigger>
            </TabsList>
            <TabsContent value='default' className={panelClassName}>
              <p className='text-muted-foreground mb-3 text-sm'>
                {t(
                  'Inspect user messages and tool results sent through Chat Completions.'
                )}
              </p>
              <AuditModeField
                label={t('Sensitive data audit')}
                value={defaultMode}
                onChange={(mode) => form.setValue('policy.default_mode', mode)}
              />
              <p className='text-muted-foreground mt-2 text-sm'>
                {
                  {
                    off: t(
                      'Skip sensitive data detection and continue retaining conversations.'
                    ),
                    audit: t('Record matches and let the request continue.'),
                    replace: t(
                      'Replace matched values before forwarding the request.'
                    ),
                    block: t(
                      'Block requests that contain a match before they reach the model.'
                    ),
                  }[defaultMode]
                }
              </p>
              <section className='mt-5 space-y-2 border-t pt-4'>
                <h3 className='text-sm font-medium'>{t('Built-in types')}</h3>
                <ul className='flex flex-wrap gap-1.5'>
                  {[
                    t('Labeled passwords'),
                    t('API key'),
                    'IPv4 / IPv6',
                    t('Email address'),
                    t('Phone number'),
                    t('ID card number'),
                    t('Bank card number'),
                  ].map((label) => (
                    <li key={label}>
                      <Badge variant='secondary'>{label}</Badge>
                    </li>
                  ))}
                </ul>
              </section>
            </TabsContent>
            <TabsContent value='groups' className={panelClassName}>
              <p className='text-muted-foreground text-xs'>
                {t('Groups without an override use the site default.')}
              </p>
              <div className='mt-3 space-y-3'>
                {Object.entries(overrides).map(([group, mode]) => (
                  <div
                    key={group}
                    className='flex flex-wrap items-end justify-between gap-2 rounded-md border p-3'
                  >
                    <AuditModeField
                      label={group}
                      value={mode}
                      onChange={(next) =>
                        form.setValue('policy.groups', {
                          ...overrides,
                          [group]: next,
                        })
                      }
                    />
                    <Button
                      type='button'
                      size='sm'
                      variant='ghost'
                      aria-label={t('Remove {{name}}', { name: group })}
                      onClick={() => {
                        const next = { ...overrides }
                        delete next[group]
                        form.setValue('policy.groups', next)
                      }}
                    >
                      {t('Remove')}
                    </Button>
                  </div>
                ))}
                {groups.isError ? (
                  <ErrorState
                    title={t('Failed to load groups')}
                    onRetry={() => void groups.refetch()}
                  />
                ) : (
                  <div className='flex flex-wrap items-center gap-2'>
                    <Combobox
                      options={options}
                      value={selectedGroup}
                      onValueChange={setSelectedGroup}
                      placeholder={t('Select a group')}
                      aria-label={t('User group')}
                      className='min-w-36'
                      disabled={groups.isPending || options.length === 0}
                    />
                    <Button
                      type='button'
                      variant='outline'
                      size='sm'
                      disabled={!selectedGroup}
                      onClick={() => {
                        if (!selectedGroup) return
                        form.setValue('policy.groups', {
                          ...overrides,
                          [selectedGroup]: defaultMode,
                        })
                        setSelectedGroup(null)
                      }}
                    >
                      {t('Add group')}
                    </Button>
                  </div>
                )}
              </div>
            </TabsContent>
            <TabsContent value='rules' keepMounted className={panelClassName}>
              <AuditRuleFields />
            </TabsContent>
            <TabsContent
              value='retention'
              keepMounted
              className={panelClassName}
            >
              <RetentionFields />
            </TabsContent>
          </Tabs>
        </fieldset>
      </SettingsForm>
    </Form>
  )
}
