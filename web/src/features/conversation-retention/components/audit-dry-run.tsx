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
import { useMutation } from '@tanstack/react-query'
import { useId, useState } from 'react'
import { useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Textarea } from '@/components/ui/textarea'
import { handleServerError } from '@/lib/handle-server-error'

import { previewAuditPolicy } from '../api'
import {
  auditModeLabels,
  matchingScopeExceptions,
  privacyCategoryLabel,
  privacyScopes,
  strictestMode,
} from '../audit-policy'
import type { AuditPreviewResult } from '../audit-preview'
import type { AuditSettings, PrivacyScope } from '../types'

export function AuditDryRun(props: { onChangeDetector: () => void }) {
  const { t } = useTranslation()
  const { watch, getValues } = useFormContext<AuditSettings>()
  const policy = watch('policy')
  const id = useId()
  const ticket = t(
    'Please contact Zhang Wei.\nEmail: zhang@example.com\nOrder: SO-0472\nInternal reference: SRV-DEMO0001.'
  )
  const samples: Record<string, string> = { ticket }
  if (policy.detector === 'regex' && policy.regex_source === 'custom') {
    samples.employee = t(
      'Verify employee EMP-000123 and contractor EXT-000456.'
    )
    samples.project = t('Check the status of projects PRJ-NOVA and CO-0137.')
  }
  const [text, setText] = useState(ticket)
  const [scopes, setScopes] = useState<Partial<Record<PrivacyScope, string>>>(
    {}
  )
  const run = useMutation({
    mutationFn: previewAuditPolicy,
    retry: false,
    gcTime: 0,
    meta: { errorToast: false },
    onError: (error) => handleServerError(error),
  })
  const matches = matchingScopeExceptions(policy.exceptions, scopes)
  const mode = strictestMode(matches, policy.default_mode)
  let method = t('Regular expressions · Built-in rules')
  if (policy.detector === 'local_model') {
    method = t('Local model')
  } else if (policy.regex_source === 'custom') {
    method = t('Regular expressions · Custom rules')
  } else if (!policy.regex_source) {
    method = t('Built-in and custom rules')
  }
  const tooLong = new TextEncoder().encode(text).length > 256 * 1024

  function detect() {
    run.mutate({
      policy: getValues('policy'),
      text,
      context: {
        account_group: scopes.account_group,
        model: scopes.model,
        routing_group: scopes.route_group,
        channel_id: scopes.channel ? Number(scopes.channel) : undefined,
      },
    })
  }
  function editText(value: string) {
    setText(value)
    run.reset()
  }
  function chooseScope(value: Partial<Record<PrivacyScope, string>>) {
    setScopes(value)
    run.reset()
  }
  return (
    <section className='space-y-4' aria-labelledby={id}>
      <div className='space-y-1'>
        <h3 id={id} className='text-base font-medium'>
          {t('Dry run')}
        </h3>
        <p className='text-muted-foreground text-sm'>
          {t(
            'Test which information the current settings would keep, replace or block.'
          )}
        </p>
      </div>
      <div className='bg-muted/35 flex flex-wrap items-center gap-x-3 gap-y-2 rounded-lg p-3 text-sm'>
        <span>{t('Detection method')}</span>
        <StatusBadge variant='info' copyable={false}>
          {method}
        </StatusBadge>
        <Button
          size='sm'
          type='button'
          variant='outline'
          onClick={props.onChangeDetector}
        >
          {t('Change')}
        </Button>
        <div
          role='group'
          aria-label={t('Request scope')}
          className='flex flex-wrap items-center gap-1'
        >
          <Button
            size='sm'
            type='button'
            variant={!matches.length ? 'outline' : 'ghost'}
            aria-pressed={!matches.length}
            onClick={() => chooseScope({})}
          >
            {t('Site default')}
          </Button>
          {policy.exceptions.map((entry) => {
            const active = scopes[entry.scope] === entry.value
            return (
              <Button
                key={JSON.stringify([entry.scope, entry.value])}
                type='button'
                size='sm'
                variant={active ? 'outline' : 'ghost'}
                aria-pressed={active}
                onClick={() =>
                  chooseScope({
                    ...scopes,
                    [entry.scope]: active ? undefined : entry.value,
                  })
                }
              >
                {t(privacyScopes[entry.scope])} · {entry.value}
              </Button>
            )
          })}
        </div>
        <StatusBadge copyable={false} variant='neutral'>
          {t(auditModeLabels[mode])}
        </StatusBadge>
      </div>
      <div className='grid items-stretch gap-4 md:grid-cols-2'>
        <div className='flex min-w-0 flex-col gap-3 rounded-lg border p-4'>
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <Label htmlFor={`${id}-text`}>{t('Test text')}</Label>
            <NativeSelect
              aria-label={t('Sample text')}
              value={
                Object.keys(samples).find((key) => samples[key] === text) ??
                'custom'
              }
              onChange={(e) => editText(samples[e.target.value] ?? '')}
            >
              <NativeSelectOption value='ticket'>
                {t('Support ticket')}
              </NativeSelectOption>
              {samples.employee && (
                <NativeSelectOption value='employee'>
                  {t('Employee IDs')}
                </NativeSelectOption>
              )}
              {samples.project && (
                <NativeSelectOption value='project'>
                  {t('Project codes')}
                </NativeSelectOption>
              )}
              <NativeSelectOption value='custom'>
                {t('Custom text')}
              </NativeSelectOption>
            </NativeSelect>
          </div>
          <span className='text-muted-foreground text-xs'>
            Chat Completions
          </span>
          <Textarea
            id={`${id}-text`}
            value={text}
            onChange={(e) => editText(e.target.value)}
            aria-invalid={tooLong}
            className='min-h-48 flex-1 resize-y'
          />
          {tooLong && (
            <p className='text-destructive text-xs'>
              {t('Enter test text of up to 256 KiB')}
            </p>
          )}
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <span className='text-muted-foreground max-w-prose flex-1 text-xs'>
              {t(
                'Uses these settings locally. Test text is never sent to a model provider.'
              )}
            </span>
            <Button
              type='button'
              size='sm'
              onClick={detect}
              disabled={!text.trim() || tooLong || run.isPending}
            >
              {run.isPending ? t('Running dry run') : t('Run detection')}
            </Button>
          </div>
        </div>
        <DryRunResult result={run.data} text={run.variables?.text ?? ''} />
      </div>
    </section>
  )
}

function DryRunResult(props: { result?: AuditPreviewResult; text: string }) {
  const { t } = useTranslation()
  const result = props.result
  const labels = {
    pass: t('Send unchanged'),
    audit: t('Recorded only'),
    replace: t('Replace before sending'),
    reject: t('Block before sending'),
  }
  const sources = {
    builtin: t('Built-in rules'),
    custom: t('Custom rules'),
    local_model: t('Local model'),
  }
  const allowlistKinds = {
    exact: t('Exact match'),
    domain_suffix: t('Domain and subdomains'),
    ip_cidr: t('IP range'),
  }
  return (
    <section
      aria-label={t('Detection result')}
      className='min-w-0 rounded-lg border p-4'
      aria-live='polite'
    >
      <div className='flex flex-wrap items-center justify-between gap-2 border-b pb-3'>
        <h4 className='text-sm font-medium'>{t('Detection result')}</h4>
        {result && (
          <StatusBadge
            copyable={false}
            variant={result.disposition === 'reject' ? 'danger' : 'info'}
          >
            {result.inspection_failed && result.disposition === 'reject'
              ? t('Not sent')
              : labels[result.disposition]}
          </StatusBadge>
        )}
      </div>
      {!result ? (
        <p className='text-muted-foreground py-9 text-center text-sm'>
          {t('Run detection to preview the result.')}
        </p>
      ) : (
        <>
          <p className='text-muted-foreground pt-3 text-sm'>
            {result.matched_exceptions?.length
              ? result.matched_exceptions
                  .map((entry) =>
                    t('{{scope}} · {{value}} · {{action}}', {
                      scope: t(privacyScopes[entry.scope]),
                      value: entry.value,
                      action: t(auditModeLabels[entry.mode]),
                    })
                  )
                  .join(' / ')
              : t('No exception applies. The site default is used.')}
          </p>
          {result.inspection_failed && (
            <p className='py-3 text-sm'>
              {t('The selected detector could not inspect this test text')}
            </p>
          )}
          {!result.inspection_failed &&
            result.mode === 'replace' &&
            result.disposition === 'reject' && (
              <p className='text-sm'>
                {t('Outbound content contains sensitive data')}
              </p>
            )}
          {result.matches.length > 0 ? (
            <ul className='divide-y'>
              {result.matches.map((match) => (
                <li
                  key={JSON.stringify([
                    match.start,
                    match.end,
                    match.source,
                    match.category,
                    match.rule,
                  ])}
                  className='flex flex-wrap items-center justify-between gap-2 py-3'
                >
                  <div className='min-w-0'>
                    <p className='font-mono text-sm wrap-anywhere'>
                      {props.text.slice(match.start, match.end)}
                    </p>
                    <p className='text-muted-foreground mt-1 text-xs'>
                      {privacyCategoryLabel(t, match.category)}
                      {match.source === 'custom' && <> · {match.rule}</>} ·{' '}
                      {sources[match.source]}
                    </p>
                  </div>
                  <StatusBadge
                    variant={match.allowlist_type ? 'neutral' : 'info'}
                    copyable={false}
                  >
                    {match.allowlist_type ? (
                      <>
                        <span>{t('Kept by allowlist')}</span> ·{' '}
                        {allowlistKinds[match.allowlist_type]}
                      </>
                    ) : (
                      t('Matched')
                    )}
                  </StatusBadge>
                </li>
              ))}
            </ul>
          ) : (
            !result.inspection_failed && (
              <p className='text-muted-foreground py-4 text-sm'>
                {result.mode === 'off'
                  ? t('Detection is off for this request.')
                  : t('No sensitive information detected.')}
              </p>
            )
          )}
          <h5 className='border-t pt-3 text-sm font-medium'>
            {t('Expected content sent to the model')}
          </h5>
          <p className='bg-muted/40 mt-2 max-h-72 overflow-y-auto rounded-md p-3 text-sm wrap-anywhere whitespace-pre-wrap'>
            {result.disposition === 'reject' ? t('Not sent') : result.output}
          </p>
        </>
      )}
    </section>
  )
}
