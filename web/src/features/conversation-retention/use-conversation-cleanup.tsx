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
import {
  skipToken,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Progress } from '@/components/ui/progress'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import {
  getServerErrorMessage,
  translateServerText,
} from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { getCleanupTask, startCleanup } from './api'

export function useConversationCleanup() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const userId = useAuthStore((state) => state.auth.user?.id)
  const client = useQueryClient()
  const [taskId, setTaskId] = useState<string | null>(null)
  const {
    data: task,
    error,
    isPending,
    refetch,
  } = useQuery({
    queryKey: ['conversation-retention', userId, 'cleanup', taskId],
    queryFn: taskId ? () => getCleanupTask(taskId) : skipToken,
    enabled: taskId !== null,
    retry: false,
    meta: { errorToast: false },
    refetchInterval: (query) => {
      const status = query.state.data?.status
      return status === 'pending' || status === 'running' ? 1000 : false
    },
  })
  const start = useMutation({
    mutationFn: startCleanup,
    onError: (error) => handleServerError(error),
    onSuccess: (id) => {
      if (id === taskId) void refetch()
      else setTaskId(id)
    },
  })
  const toastId = taskId ? `conversation-cleanup-${taskId}` : null
  const readErrorTitle = t('Failed to load conversation cleanup task')
  const readError = error && getServerErrorMessage(error, readErrorTitle)
  useEffect(() => {
    if (!toastId) return
    return () => {
      toast.dismiss(toastId)
    }
  }, [toastId])

  useEffect(() => {
    if (!toastId) return
    // Sonner merges updates by id. Clear the retry action and its persistent
    // duration when this notification moves back to progress or a result.
    const options = { id: toastId, action: undefined, duration: undefined }
    if (readError) {
      toast.error(readErrorTitle, {
        ...options,
        description: readError === readErrorTitle ? undefined : readError,
        duration: Infinity,
        action: {
          label: t('Retry'),
          onClick: (event) => {
            event.preventDefault()
            void refetch()
          },
        },
      })
      return
    }
    if (task?.status === 'succeeded') {
      const count = task.result?.deleted_count ?? 0
      toast.success(t('Conversation cleanup finished'), {
        ...options,
        description:
          count === 1
            ? t('1 record deleted')
            : t('{{count}} records deleted', {
                replace: { count: formatNumber(count, locale) },
              }),
      })
      return
    }
    if (task?.status === 'failed') {
      toast.error(t('Failed to clean conversation records'), {
        ...options,
        description:
          task.error && task.error !== 'conversation_cleanup_failed'
            ? translateServerText(t, task.error)
            : undefined,
      })
      return
    }
    toast.loading(t('Cleaning...'), {
      ...options,
      description:
        task?.status === 'running' ? (
          <div className='grid gap-1.5'>
            <span>
              {t('{{processed}} of {{total}} records processed', {
                processed: formatNumber(task.state?.processed ?? 0, locale),
                total: formatNumber(task.state?.total ?? 0, locale),
              })}
            </span>
            <Progress
              aria-label={t('Cleaning...')}
              value={Math.min(100, Math.max(0, task.state?.progress ?? 0))}
            />
          </div>
        ) : (
          t('Pending')
        ),
    })
  }, [toastId, task, readError, readErrorTitle, refetch, t, locale])

  useEffect(() => {
    if (task?.status === 'succeeded') {
      for (const resource of [
        'records',
        'models',
        'record',
        'session',
        'privacy-hits',
        'session-privacy-hits',
      ]) {
        void client.resetQueries({
          queryKey: ['conversation-retention', userId, resource],
        })
      }
    }
  }, [task?.status, client, userId])
  const active =
    taskId !== null &&
    (isPending || task?.status === 'pending' || task?.status === 'running')
  return { start, active }
}
