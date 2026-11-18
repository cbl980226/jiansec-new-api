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
import { zodResolver } from '@hookform/resolvers/zod'
import {
  skipToken,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { z } from 'zod'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { DateTimePicker } from '@/components/datetime-picker'
import { ErrorState } from '@/components/error-state'
import { Main } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Alert, AlertDescription } from '@/components/ui/alert'
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from '@/components/ui/breadcrumb'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Progress } from '@/components/ui/progress'
import { SettingsForm } from '@/features/system-settings/components/settings-form-layout'
import { SettingsSection } from '@/features/system-settings/components/settings-section'
import { safeNumberFieldProps } from '@/features/system-settings/utils/numeric-field'
import { toIntlLocale } from '@/i18n/languages'
import dayjs from '@/lib/dayjs'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import {
  getCleanupTask,
  getRetentionSettings,
  saveRetentionSettings,
  startCleanup,
} from '../api'
import type { RetentionSettings as RetentionSettingsValues } from '../types'

function RetentionForm(props: { settings: RetentionSettingsValues }) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const message = t('Conversation retention must be between 1 and 3650 days')
  const form = useForm<RetentionSettingsValues>({
    resolver: zodResolver(
      z.object({
        retention_days: z
          .number()
          .int(message)
          .min(1, message)
          .max(3650, message),
      })
    ),
    defaultValues: props.settings,
  })
  const save = useMutation({
    mutationFn: saveRetentionSettings,
    onError: (error) => handleServerError(error),
    onSuccess: (_data, values) => {
      form.reset(values)
      void client.invalidateQueries({ queryKey: ['conversation-retention'] })
      toast.success(t('Saved successfully'))
    },
  })
  return (
    <SettingsSection
      title={t('Retention period')}
      titleProps={{ className: 'text-lg font-medium leading-7' }}
      className='bg-card gap-6 rounded-lg border p-6'
    >
      <p className='text-muted-foreground -mt-4 text-xs leading-[18px]'>
        {t('Expired conversation records are deleted automatically')}
      </p>
      <Form {...form}>
        <SettingsForm
          onSubmit={form.handleSubmit((values) => save.mutate(values))}
          className='gap-6 lg:grid-cols-1'
          noValidate
        >
          <FormField
            control={form.control}
            name='retention_days'
            render={({ field }) => (
              <FormItem className='gap-2 sm:grid sm:min-h-16 sm:grid-cols-[minmax(10rem,18.75rem)_minmax(0,1fr)] sm:items-center sm:gap-x-6'>
                <div className='space-y-1'>
                  <FormLabel className='text-[13px] leading-5'>
                    {t('Retention days')}
                  </FormLabel>
                  <FormDescription className='text-xs leading-[18px]'>
                    {t('Set between 1 and 3650 days')}
                  </FormDescription>
                </div>
                <div className='flex items-center gap-3'>
                  <FormControl>
                    <Input
                      className='h-9 w-36 rounded-md'
                      type='number'
                      min={1}
                      max={3650}
                      step={1}
                      {...safeNumberFieldProps(field)}
                    />
                  </FormControl>
                  <span className='text-muted-foreground text-sm'>
                    {t('days')}
                  </span>
                </div>
                <FormMessage className='sm:col-start-2' />
              </FormItem>
            )}
          />
          <div className='flex justify-end'>
            <Button
              type='submit'
              disabled={save.isPending}
              className='h-10 rounded-md px-4'
            >
              {t('Save settings')}
            </Button>
          </div>
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}

function ConversationCleanup(props: {
  taskId: string | null
  onTaskStarted: (id: string) => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const userId = useAuthStore((state) => state.auth.user?.id)
  const client = useQueryClient()
  const [cutoff, setCutoff] = useState<Date | undefined>(() =>
    dayjs().subtract(90, 'day').toDate()
  )
  const [confirm, setConfirm] = useState(false)
  const taskId = props.taskId
  const task = useQuery({
    queryKey: ['conversation-retention', userId, 'cleanup', taskId],
    queryFn: taskId ? () => getCleanupTask(taskId) : skipToken,
    enabled: taskId !== null,
    retry: false,
    refetchInterval: (query) => {
      const status = query.state.data?.status
      return status === 'pending' || status === 'running' ? 1000 : false
    },
  })
  const start = useMutation({
    mutationFn: startCleanup,
    onError: (error) => handleServerError(error),
    onSuccess: (id) => {
      props.onTaskStarted(id)
      setConfirm(false)
    },
  })
  useEffect(() => {
    if (task.data?.status === 'succeeded') {
      void client.invalidateQueries({
        queryKey: ['conversation-retention', userId, 'records'],
      })
    }
  }, [task.data?.status, client, userId])
  const active =
    taskId !== null &&
    (task.isPending ||
      task.data?.status === 'pending' ||
      task.data?.status === 'running')
  let status = t('Pending')
  if (task.data?.status === 'running') status = t('Cleaning...')
  if (task.data?.status === 'succeeded') {
    status = t('Conversation cleanup finished')
  }
  if (task.data?.status === 'failed') {
    status = t('Failed to clean conversation records')
  }
  let cleanupError = task.data?.error
  if (!cleanupError || cleanupError === 'conversation_cleanup_failed') {
    cleanupError = t('Failed to clean conversation records')
  }
  return (
    <SettingsSection
      title={t('Manual cleanup')}
      titleProps={{ className: 'text-lg font-medium leading-7' }}
      className='bg-card gap-6 rounded-lg border p-6'
    >
      <p className='text-muted-foreground -mt-4 text-xs leading-[18px]'>
        {t('Delete conversation records created before the selected timestamp')}
      </p>
      <div
        role='group'
        aria-label={t('Cutoff time')}
        className='grid gap-3 sm:min-h-16 sm:grid-cols-[minmax(10rem,18.75rem)_minmax(0,1fr)] sm:items-center sm:gap-6'
      >
        <span className='text-[13px] leading-5 font-medium'>
          {t('Cutoff time')}
        </span>
        <div className='flex min-w-0 flex-wrap items-center gap-3'>
          <DateTimePicker
            value={cutoff}
            onChange={setCutoff}
            className='max-w-full flex-wrap'
          />
          <span className='text-muted-foreground text-xs'>{t('Before')}</span>
        </div>
      </div>
      <div className='flex justify-end'>
        <Button
          variant='destructive'
          className='h-10 rounded-md px-4'
          disabled={!cutoff || start.isPending || active}
          onClick={() => setConfirm(true)}
        >
          {t('Clean records')}
        </Button>
      </div>
      {task.isError && (
        <ErrorState
          title={t('Failed to load conversation cleanup task')}
          onRetry={() => void task.refetch()}
        />
      )}
      {task.data && (
        <div role='status' className='space-y-2 rounded-md border p-3 text-sm'>
          <p>{status}</p>
          <Progress
            value={Math.min(100, Math.max(0, task.data.state?.progress ?? 0))}
          />
          {task.data.status === 'succeeded' && (
            <p>
              {t('{{count}} records deleted', {
                count: task.data.result?.deleted_count ?? 0,
              })}
            </p>
          )}
          {active && (
            <p>
              {t('{{processed}} of {{total}} records processed', {
                processed: formatNumber(
                  task.data.state?.processed ?? 0,
                  locale
                ),
                total: formatNumber(task.data.state?.total ?? 0, locale),
              })}
            </p>
          )}
          {task.data.status === 'failed' && (
            <Alert variant='destructive'>
              <AlertDescription>{cleanupError}</AlertDescription>
            </Alert>
          )}
        </div>
      )}
      <ConfirmDialog
        open={confirm}
        onOpenChange={setConfirm}
        title={t('Confirm conversation cleanup')}
        desc={t(
          'Permanently delete conversation records created before {{date}}? This action cannot be undone.',
          { date: cutoff ? dayjs(cutoff).format('YYYY-MM-DD HH:mm:ss') : '' }
        )}
        confirmText={t('Delete')}
        destructive
        isLoading={start.isPending}
        handleConfirm={() => {
          if (cutoff) start.mutate(Math.floor(cutoff.getTime() / 1000))
        }}
      />
    </SettingsSection>
  )
}

export function RetentionSettings() {
  const { t } = useTranslation()
  const [taskId, setTaskId] = useState<string | null>(null)
  const userId = useAuthStore((state) => state.auth.user?.id)
  const query = useQuery({
    queryKey: ['conversation-retention', userId, 'settings'],
    queryFn: getRetentionSettings,
    retry: false,
  })
  return (
    <Main className='bg-background overflow-auto p-4 sm:p-8'>
      <Breadcrumb className='mb-5'>
        <BreadcrumbList className='text-xs'>
          <BreadcrumbItem>{t('System Settings')}</BreadcrumbItem>
          <BreadcrumbSeparator />
          <BreadcrumbItem>{t('Operations')}</BreadcrumbItem>
          <BreadcrumbSeparator />
          <BreadcrumbItem>
            <BreadcrumbPage>{t('Conversation retention')}</BreadcrumbPage>
          </BreadcrumbItem>
        </BreadcrumbList>
      </Breadcrumb>
      <header className='mb-5 shrink-0 space-y-2 sm:min-h-[72px]'>
        <h1 className='text-2xl leading-[34px] font-medium'>
          {t('Conversation retention')}
        </h1>
        <p className='text-muted-foreground text-xs leading-[18px]'>
          {t('Manage conversation retention and clean up historical records')}
        </p>
      </header>
      <div className='space-y-5'>
        {query.isPending && <LoadingState />}
        {query.isError && (
          <ErrorState
            title={t('Failed to load retention settings')}
            onRetry={() => void query.refetch()}
          />
        )}
        {query.data && !query.isError && (
          <RetentionForm
            key={query.data.retention_days}
            settings={query.data}
          />
        )}
        <ConversationCleanup taskId={taskId} onTaskStarted={setTaskId} />
      </div>
    </Main>
  )
}
