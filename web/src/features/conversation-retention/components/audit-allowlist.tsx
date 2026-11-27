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
import { Address4, Address6 } from 'ip-address'
import { useId, useState } from 'react'
import { useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { z } from 'zod'

import { StaticDataTable } from '@/components/data-table/static/static-data-table'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import type { AuditAllowlistEntry, AuditSettings } from '../types'

export function AuditAllowlist() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const form = useFormContext<AuditSettings>()
  const entries = form.watch('policy.allowlist') ?? []
  const id = useId()
  const [kind, setKind] = useState<AuditAllowlistEntry['type']>('exact')
  const [value, setValue] = useState('')
  const labels = {
    exact: t('Exact match'),
    domain_suffix: t('Domain and subdomains'),
    ip_cidr: t('IP range'),
  }
  const descriptions = {
    exact: t('Only this complete value'),
    domain_suffix: t(
      'Email addresses and URLs using this domain or its subdomains'
    ),
    ip_cidr: t('IP addresses within this range'),
  }

  function addEntry() {
    const trimmed = value.trim()
    if (!trimmed || entries.length >= 128) return
    let normalized = kind === 'exact' ? value : trimmed
    if (kind === 'ip_cidr') {
      try {
        if (trimmed.includes(':')) {
          z.cidrv6().parse(trimmed)
          const address = new Address6(trimmed)
          const network = address.startAddress()
          normalized = network.isMapped4()
            ? `${network.to4in6()}/${address.subnetMask}`
            : address.networkForm()
        } else {
          z.cidrv4().parse(trimmed)
          normalized = new Address4(trimmed).networkForm()
        }
      } catch {
        toast.error(t('Enter an IPv4 or IPv6 network in CIDR notation'))
        return
      }
    }
    if (kind === 'domain_suffix') {
      const domain = trimmed.replaceAll(/^\.|\.$/g, '')
      try {
        if (/[\s/:?#@%\\]/.test(domain)) throw new Error()
        // A nonnumeric final label keeps the URL parser in domain mode during IDNA conversion.
        const suffix = '.invalid'
        const host = new URL(`https://${domain}${suffix}`).hostname.slice(
          0,
          -suffix.length
        )
        if (host.endsWith('.')) throw new Error()
        normalized = z.hostname().parse(host)
      } catch {
        toast.error(t('Enter a domain name without a URL path'))
        return
      }
    }
    if (
      entries.some((entry) => entry.type === kind && entry.value === normalized)
    ) {
      toast.error(t('This allowlist entry already exists'))
      return
    }
    form.setValue(
      'policy.allowlist',
      [...entries, { type: kind, value: normalized }],
      { shouldDirty: true }
    )
    setValue('')
  }

  return (
    <section className='space-y-5' aria-labelledby={id}>
      <div className='space-y-1'>
        <h3 id={id} className='text-base font-medium'>
          {t('Redaction allowlist')}{' '}
          <span className='text-muted-foreground text-xs font-normal'>
            {formatNumber(entries.length, locale)} / {formatNumber(128, locale)}
          </span>
        </h3>
        <p className='text-muted-foreground text-sm'>
          {t(
            'Allowlisted values keep their original text. Other sensitive information in the same request follows the audit settings.'
          )}
        </p>
      </div>
      <StaticDataTable
        data={entries}
        getRowKey={(entry) => JSON.stringify([entry.type, entry.value])}
        emptyContent={t('No allowlist entries yet.')}
        columns={[
          {
            id: 'type',
            header: t('Match type'),
            cell: (entry) => labels[entry.type],
          },
          {
            id: 'value',
            header: t('Match value'),
            cell: (entry) => (
              <span className='font-mono wrap-anywhere whitespace-normal'>
                {entry.value}
              </span>
            ),
          },
          {
            id: 'scope',
            header: t('Content kept unchanged'),
            cell: (entry) => descriptions[entry.type],
          },
          {
            id: 'remove',
            header: <span className='sr-only'>{t('Remove')}</span>,
            cell: (_, index) => (
              <Button
                type='button'
                size='sm'
                variant='ghost'
                onClick={() =>
                  form.setValue(
                    'policy.allowlist',
                    entries.filter((_, i) => i !== index),
                    { shouldDirty: true }
                  )
                }
              >
                {t('Remove')}
              </Button>
            ),
          },
        ]}
      />
      <div className='bg-muted/35 space-y-3 rounded-lg p-4'>
        <h4 className='text-sm font-medium'>{t('Add allowlist entry')}</h4>
        <div className='grid items-end gap-3 sm:grid-cols-[auto_minmax(0,1fr)_auto]'>
          <div className='grid gap-1.5'>
            <Label htmlFor={`${id}-type`}>{t('Match type')}</Label>
            <NativeSelect
              id={`${id}-type`}
              value={kind}
              onChange={(e) =>
                setKind(e.target.value as AuditAllowlistEntry['type'])
              }
            >
              {Object.entries(labels).map(([key, label]) => (
                <NativeSelectOption key={key} value={key}>
                  {label}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>
          <div className='grid gap-1.5'>
            <Label htmlFor={`${id}-value`}>{t('Match value')}</Label>
            <Input
              id={`${id}-value`}
              value={value}
              placeholder={
                {
                  exact: 'support@example.com',
                  domain_suffix: 'example.org',
                  ip_cidr: '192.0.2.0/24',
                }[kind]
              }
              onChange={(e) => setValue(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault()
                  addEntry()
                }
              }}
            />
          </div>
          <Button
            type='button'
            variant='outline'
            disabled={!value.trim() || entries.length >= 128}
            onClick={addEntry}
          >
            {t('Add to allowlist')}
          </Button>
        </div>
      </div>
      <p className='text-muted-foreground text-xs'>
        {t(
          'To change how requests from a group, model or channel are handled, open Scope exceptions.'
        )}
      </p>
    </section>
  )
}
