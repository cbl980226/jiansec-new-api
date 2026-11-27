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
import { ChevronLeft, SlidersHorizontal } from 'lucide-react'
import { useCallback, useEffect, useId, useRef, useState } from 'react'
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
import { auditPolicyDraft } from '../audit-policy'
import type { AuditSettings } from '../types'
import { AuditRuleEditor } from './audit-rule-fields'
import {
  PrivacyFilterSettings,
  type AuditPrivacyPage,
} from './privacy-filter-settings'
import { RetentionFields } from './retention-settings'

type RuleEditor = { index: number; isNew: boolean; patternError?: string }

export function AuditSettingsDialog(props: {
  openRetentionSettings?: boolean
  onRetentionSettingsClose?: () => void
  resumeDraft?: AuditSettings | null
  onDiscardDraft?: () => void
  onViewStats: (draft: AuditSettings) => void
}) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const formId = useId()
  const [editor, setEditor] = useState<RuleEditor | null>(null)
  const [page, setPage] = useState<AuditPrivacyPage>('overview')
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
    setEditor(null)
    setPage('overview')
    setOpen(true)
  }, [client, userId])
  useEffect(() => {
    if (props.openRetentionSettings) openDialog()
  }, [props.openRetentionSettings, openDialog])

  useEffect(() => {
    if (props.resumeDraft) {
      setPage('rules')
      setOpen(true)
    }
  }, [props.resumeDraft])

  function closeDialog() {
    setEditor(null)
    props.onDiscardDraft?.()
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
      void client.invalidateQueries({
        queryKey: ['conversation-retention', userId, 'rule-type-stats'],
      })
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
        else if (editor) setEditor(null)
        else closeDialog()
      }}
      title={
        editor ? (
          <>
            <span aria-hidden='true'>{t('Audit settings')}</span>
            <span className='sr-only'>
              {editor.isNew ? t('Add rule') : t('Edit rule')}
            </span>
          </>
        ) : (
          t('Audit settings')
        )
      }
      description={t(
        'Choose how to handle sensitive data and how long to retain conversations.'
      )}
      trigger={
        <Button variant='outline' size='sm' className='self-start'>
          <SlidersHorizontal aria-hidden='true' />
          {t('Audit settings')}
        </Button>
      }
      contentHeight='min(41rem, calc(90dvh - 12rem))'
      contentClassName='sm:max-w-[min(66rem,calc(100%-2rem))]'
      headerClassName='pr-7'
      titleClassName='text-xl sm:text-2xl'
      bodyClassName='h-full'
      footerClassName='flex-row flex-wrap items-center justify-end sm:py-4'
      footer={
        <>
          {!editor && page !== 'overview' && (
            <Button
              type='button'
              size='sm'
              variant='link'
              className='me-auto px-0'
              disabled={save.isPending}
              onClick={() => setPage('overview')}
            >
              <ChevronLeft aria-hidden='true' className='rtl:rotate-180' />
              {t('Back to privacy filter')}
            </Button>
          )}
          <div className='ms-auto flex items-center gap-2'>
            <Button
              variant='outline'
              disabled={save.isPending}
              onClick={() => {
                if (editor) setEditor(null)
                else closeDialog()
              }}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='submit'
              form={editor ? `${formId}-rule` : formId}
              disabled={!query.data || save.isPending}
            >
              {editor ? t('Apply') : t('Save')}
            </Button>
          </div>
        </>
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
          editor={editor}
          onEdit={setEditor}
          page={page}
          onNavigate={setPage}
          settings={props.resumeDraft ?? query.data}
          onViewStats={(draft) => {
            setOpen(false)
            props.onViewStats(draft)
          }}
          initialTab={
            props.openRetentionSettings && !props.resumeDraft
              ? 'retention'
              : 'default'
          }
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
  editor: RuleEditor | null
  onEdit: (editor: RuleEditor | null) => void
  page: AuditPrivacyPage
  onNavigate: (page: AuditPrivacyPage) => void
  initialTab: 'default' | 'retention'
  onViewStats: (draft: AuditSettings) => void
  onSave: (value: AuditSettings) => Promise<AuditSettings>
  saving: boolean
}) {
  const { t } = useTranslation()
  const form = useForm<AuditSettings>({
    defaultValues: {
      ...props.settings,
      policy: auditPolicyDraft(props.settings.policy),
    },
  })
  const [tab, setTab] = useState<string>(props.initialTab)
  const editingRule = props.editor?.index ?? null
  const panel = useRef<HTMLDivElement>(null)
  const previousPage = useRef(props.page)
  useEffect(() => {
    if (previousPage.current === props.page) return
    const previous = previousPage.current
    previousPage.current = props.page
    if (!panel.current || tab !== 'default' || editingRule !== null) return
    panel.current.scrollTop = 0
    const target =
      props.page === 'overview'
        ? panel.current.querySelector<HTMLElement>(
            `[data-audit-page="${previous}"]`
          )
        : panel.current
    target?.focus({ preventScroll: true })
  }, [props.page, tab, editingRule])
  function focusField(
    section: 'replacement' | 'retention',
    path: FieldPath<AuditSettings>
  ) {
    flushSync(() => {
      setTab(section === 'retention' ? 'retention' : 'default')
      props.onNavigate(section === 'retention' ? 'overview' : section)
    })
    form.setFocus(path)
  }

  async function submit(values: AuditSettings) {
    if (values.policy.version === 2 && !values.policy.replacement.length) {
      form.setError('policy.replacement', {
        type: 'required',
        message: t('Required'),
      })
      focusField('replacement', 'policy.replacement')
      return
    }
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
          flushSync(() => {
            setTab('default')
            props.onNavigate('rules')
            props.onEdit({
              index,
              isNew: false,
              patternError: t(
                'Invalid pattern for sensitive data rule {{name}}',
                { name: values.policy.rules[index].name }
              ),
            })
          })
          return
        }
      }
      handleServerError(error)
    }
  }

  const fields = (
    <fieldset disabled={props.saving} className='h-full min-w-0'>
      <Tabs
        value={tab}
        onValueChange={(value) => {
          props.onEdit(null)
          setTab(String(value))
          props.onNavigate('overview')
        }}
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
        <TabsContent
          value='default'
          keepMounted
          ref={panel}
          tabIndex={-1}
          className={panelClassName}
        >
          {props.editor ? (
            <AuditRuleEditor
              key={props.editor.index}
              formId={`${props.formId}-rule`}
              index={props.editor.index}
              initialPatternError={props.editor.patternError}
              onClose={() => props.onEdit(null)}
            />
          ) : (
            <PrivacyFilterSettings
              page={props.page}
              onNavigate={props.onNavigate}
              onStats={() => props.onViewStats(form.getValues())}
              onEditRule={(index) =>
                props.onEdit({
                  index,
                  isNew: index === form.getValues('policy.rules').length,
                })
              }
            />
          )}
        </TabsContent>
        <TabsContent value='retention' keepMounted className={panelClassName}>
          <RetentionFields />
        </TabsContent>
      </Tabs>
    </fieldset>
  )
  return (
    <Form {...form}>
      {props.editor ? (
        fields
      ) : (
        <SettingsForm
          id={props.formId}
          noValidate
          className='block h-full'
          onSubmit={form.handleSubmit(submit, (errors) => {
            if (errors.policy?.replacement) {
              focusField('replacement', 'policy.replacement')
            } else if (errors.retention?.retention_days) {
              focusField('retention', 'retention.retention_days')
            } else if (errors.retention?.body_retention_days) {
              focusField('retention', 'retention.body_retention_days')
            }
          })}
        >
          {fields}
        </SettingsForm>
      )}
    </Form>
  )
}
