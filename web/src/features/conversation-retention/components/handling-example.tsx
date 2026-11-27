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

import {
  auditModeLabels,
  matchingScopeExceptions,
  privacyScopes,
  strictestMode,
} from '../audit-policy'
import type { AuditPolicy, PrivacyScope } from '../types'

// Same phone boundaries and number formats as pkg/conversationprivacy/privacy.js.
const phonePattern =
  /(?<![A-Za-z0-9_+])\+[1-9]\d{7,14}\b|\b1[3-9]\d(?:[ -]?\d{4}){2}\b/

export function HandlingExample({ policy }: { policy: AuditPolicy }) {
  const { t } = useTranslation()
  const [scopes, setScopes] = useState<Partial<Record<PrivacyScope, string>>>(
    {}
  )
  const matches = matchingScopeExceptions(policy.exceptions, scopes)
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
  // rules can also match a replacement.
  const partialExample =
    detected &&
    mode === 'replace' &&
    !failedCheck &&
    policy.final_check === 'reject' &&
    policy.replacement !== '[REDACTED]' &&
    policy.categories.some((category) => category !== 'phone')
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
      <p className='text-muted-foreground text-sm'>
        {t('This example illustrates only the built-in phone number rule.')}
      </p>
      <section className='space-y-3 rounded-lg border p-4'>
        <h3 className='text-sm font-medium'>{t('Request scope')}</h3>
        <div className='flex flex-wrap gap-2'>
          <Button
            type='button'
            size='sm'
            variant={!matches.length ? 'outline' : 'ghost'}
            aria-pressed={!matches.length}
            onClick={() => setScopes({})}
          >
            {t('Site default')}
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
        <p className='text-muted-foreground text-xs'>
          {t('Select matching settings to compare how the request is handled.')}
        </p>
      </section>
      <dl className='grid gap-4 rounded-lg border p-4 text-sm sm:grid-cols-2'>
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
      </dl>
      {failedCheck && <p>{t('Outbound content contains sensitive data')}</p>}
      {!detected ? (
        <p>{t('Phone number detection is off for this example.')}</p>
      ) : (
        <div className='space-y-1 rounded-lg border p-4 text-sm'>
          <h3 className='font-medium'>{t('Handling reason')}</h3>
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
