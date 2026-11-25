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
import { Button } from '@/components/ui/button'
import { Form } from '@/components/ui/form'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { SettingsForm } from '@/features/system-settings/components/settings-form-layout'
import { handleServerError } from '@/lib/handle-server-error'
import { getServerErrorSources } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { getAuditSettings, saveAuditSettings } from '../api'
import type { AuditSettings } from '../types'
import { PrivacyFilterSettings } from './privacy-filter-settings'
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
        'Choose how to handle sensitive data and how long to retain conversations.'
      )}
      trigger={
        <Button variant='outline' size='sm' className='self-start'>
          <SlidersHorizontal aria-hidden='true' />
          {t('Audit settings')}
        </Button>
      }
      contentHeight='auto'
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
  'max-h-[max(8rem,calc(90dvh-13rem))] min-h-0 overflow-x-hidden overflow-y-auto overscroll-contain px-1 pt-5 pb-1'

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
  const [sections, setSections] = useState<string[]>([])
  function focusField(
    section: 'rules' | 'replacement' | 'retention',
    path: FieldPath<AuditSettings>
  ) {
    flushSync(() => {
      setTab(section === 'retention' ? 'retention' : 'default')
      if (section !== 'retention') {
        setSections((current) =>
          current.includes(section) ? current : [...current, section]
        )
      }
    })
    form.setFocus(path)
  }

  async function submit(values: AuditSettings) {
    try {
      await props.onSave(
        values.policy.version === 1
          ? { ...values, policy: props.settings.policy }
          : values
      )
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
          } else if (errors.policy?.replacement) {
            focusField('replacement', 'policy.replacement')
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
              className='grid w-full shrink-0 grid-cols-2 group-data-horizontal/tabs:h-auto'
            >
              <TabsTrigger className='min-h-9' value='default'>
                {t('Privacy filtering')}
              </TabsTrigger>
              <TabsTrigger className='min-h-9' value='retention'>
                {t('Retention period')}
              </TabsTrigger>
            </TabsList>
            <TabsContent value='default' keepMounted className={panelClassName}>
              <PrivacyFilterSettings
                sections={sections}
                onSectionsChange={setSections}
              />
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
