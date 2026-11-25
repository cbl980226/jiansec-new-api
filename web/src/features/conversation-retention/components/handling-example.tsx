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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import { auditModeLabels, privacyScopes, strictestMode } from '../audit-policy'
import type { AuditPolicy, PrivacyScope } from '../types'

// Same phone boundaries and number formats as pkg/conversationprivacy/privacy.js.
const phonePattern =
  /(?<![A-Za-z0-9_+])\+[1-9]\d{7,14}\b|\b1[3-9]\d(?:[ -]?\d{4}){2}\b/

export function HandlingExample({ policy }: { policy: AuditPolicy }) {
  const { t } = useTranslation()
  const [scopes, setScopes] = useState<Partial<Record<PrivacyScope, string>>>(
    {}
  )
  // Match the gateway's trailing @key:value modifiers; other @ characters
  // belong to the model name.
  const model = scopes.model ?? ''
  const baseModel =
    model.replace(/(?:@[A-Za-z][A-Za-z0-9_-]*:[^@]*)+$/, '') || model
  const matches = policy.exceptions.filter(
    (item) =>
      scopes[item.scope] === item.value ||
      (item.scope === 'model' && item.value === baseModel)
  )
  const mode = strictestMode(matches, policy.default_mode)
  const detected = policy.categories.includes('phone')
  const phone = '13800000000'
  const failedCheck =
    detected &&
    mode === 'replace' &&
    policy.final_check === 'reject' &&
    phonePattern.test(policy.replacement)
  const blocked = detected && (mode === 'block' || failedCheck)
  // This local example exercises the built-in phone rule. Other enabled
  // rules can also match a replacement or change a reply.
  const partialExample =
    policy.rules.length > 0 ||
    (detected &&
      mode === 'replace' &&
      !failedCheck &&
      policy.final_check === 'reject' &&
      policy.replacement !== '[REDACTED]' &&
      policy.categories.some((category) => category !== 'phone'))
  const resultLabel = partialExample
    ? t('Phone rule result')
    : t('Sent to the model')
  const input = t('Please contact {{value}}', { value: phone })
  const forwarded = blocked
    ? t('Not sent')
    : t('Please contact {{value}}', {
        value: detected && mode === 'replace' ? policy.replacement : phone,
      })
  return (
    <div className='space-y-3'>
      {partialExample && (
        <p className='text-muted-foreground text-xs'>
          {t('This example illustrates only the built-in phone number rule.')}
        </p>
      )}
      <div className='bg-muted flex flex-wrap gap-1 rounded-lg p-1'>
        <Button
          type='button'
          size='sm'
          variant={!matches.length ? 'outline' : 'ghost'}
          aria-pressed={!matches.length}
          onClick={() => setScopes({})}
        >
          {t('Ordinary request')}
        </Button>
        {policy.exceptions.map((item) => {
          const selected = scopes[item.scope] === item.value
          return (
            <Button
              type='button'
              size='sm'
              variant={selected ? 'outline' : 'ghost'}
              aria-pressed={selected}
              title={t(privacyScopes[item.scope])}
              key={JSON.stringify([item.scope, item.value])}
              onClick={() =>
                setScopes({
                  ...scopes,
                  [item.scope]: selected ? undefined : item.value,
                })
              }
            >
              {item.scope === 'channel' ? '#' : ''}
              {item.value}
            </Button>
          )
        })}
      </div>
      <dl className='bg-muted/30 space-y-2 rounded-lg border p-3 text-sm'>
        <div>
          <dt className='text-muted-foreground text-xs'>{t('User input')}</dt>
          <dd>{input}</dd>
        </div>
        <div>
          <dt className='text-muted-foreground text-xs'>{resultLabel}</dt>
          <dd
            aria-label={resultLabel}
            className='text-primary font-medium break-words'
          >
            {forwarded}
          </dd>
        </div>
        {policy.mask_replies && !blocked && !partialExample && (
          <div>
            <dt className='text-muted-foreground text-xs'>
              {t('Returned to the user')}
            </dt>
            <dd aria-label={t('Returned to the user')}>
              {t('Please contact {{value}}', {
                value: detected ? '***' : phone,
              })}
            </dd>
          </div>
        )}
      </dl>
      {failedCheck && <p>{t('Outbound content contains sensitive data')}</p>}
      {!detected ? (
        <p>{t('Phone number detection is off for this example.')}</p>
      ) : (
        <div className='space-y-1'>
          <p>
            {matches.length
              ? matches
                  .map((item) =>
                    t('{{scope}} · {{value}} · {{action}}', {
                      scope: t(privacyScopes[item.scope]),
                      value: item.value,
                      action: t(auditModeLabels[item.mode]),
                    })
                  )
                  .join(' / ')
              : t('No exception applies. The site default is used.')}
          </p>
          {matches.length > 1 && (
            <p className='font-medium'>
              {t('The strictest matching action is {{action}}.', {
                action: t(auditModeLabels[mode]),
              })}
            </p>
          )}
        </div>
      )}
    </div>
  )
}
