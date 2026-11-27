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
import { useId, useState } from 'react'
import { useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { privacyCategoryLabel } from '../audit-policy'
import type { AuditSettings } from '../types'

export function AddRuleTypeDialog(props: {
  onClose: () => void
  onAdd?: (category: string) => void
}) {
  const { t } = useTranslation()
  const form = useFormContext<AuditSettings>()
  const types = form.watch('policy.rule_types') ?? {}
  const [name, setName] = useState('')
  const id = useId()
  const value = name.trim()
  const duplicate = Object.keys(types).some(
    (type) => privacyCategoryLabel(t, type) === value
  )
  const canAdd = value.length > 0 && [...value].length <= 64 && !duplicate
  function add(event: React.FormEvent) {
    event.preventDefault()
    event.stopPropagation()
    if (!canAdd) return
    const category = `custom:${value}`
    form.setValue(
      'policy.rule_types',
      { ...types, [category]: true },
      { shouldDirty: true }
    )
    props.onAdd?.(category)
    props.onClose()
  }
  return (
    <Dialog
      open
      title={t('Add type')}
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      contentClassName='sm:max-w-md'
      footer={
        <>
          <Button type='button' variant='outline' onClick={props.onClose}>
            {t('Cancel')}
          </Button>
          <Button type='submit' form={id} disabled={!canAdd}>
            {t('Add')}
          </Button>
        </>
      }
    >
      <form id={id} onSubmit={add} className='grid gap-2'>
        <Label htmlFor={`${id}-name`}>{t('Type name')}</Label>
        <Input
          id={`${id}-name`}
          value={name}
          onChange={(e) => setName(e.target.value)}
          maxLength={64}
          placeholder={t('e.g. Project code')}
          aria-invalid={duplicate}
          aria-describedby={`${id}-hint`}
        />
        <p
          id={`${id}-hint`}
          className={
            duplicate
              ? 'text-destructive text-xs'
              : 'text-muted-foreground text-xs'
          }
        >
          {duplicate
            ? t('A type with this name already exists.')
            : t(
                'New types are enabled by default and can be shared by multiple rules.'
              )}
        </p>
      </form>
    </Dialog>
  )
}

export function AuditRuleTypes(props: {
  onTrial: () => void
  onStats: () => void
}) {
  const { t, i18n } = useTranslation()
  const form = useFormContext<AuditSettings>()
  const types = form.watch('policy.rule_types') ?? {}
  const rules = form.watch('policy.rules')
  const [adding, setAdding] = useState(false)
  const [deleting, setDeleting] = useState<string | null>(null)
  const affectedRules = rules.filter((rule) => rule.category === deleting)
  function removeType(category: string) {
    const remainingTypes = { ...types }
    delete remainingTypes[category]
    form.setValue('policy.rule_types', remainingTypes, { shouldDirty: true })
    form.setValue(
      'policy.rules',
      rules.filter((rule) => rule.category !== category),
      { shouldDirty: true }
    )
    setDeleting(null)
  }
  return (
    <section className='flex min-w-0 flex-col gap-3 rounded-lg border p-4'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <h4 className='font-medium'>{t('Detection types')}</h4>
        <Button
          type='button'
          size='sm'
          variant='outline'
          onClick={() => setAdding(true)}
        >
          {t('Add type')}
        </Button>
      </div>
      <p className='text-muted-foreground text-xs'>
        {Object.keys(types).length
          ? t('Turning off a type pauses all of its rules.')
          : t('No detection types have been added.')}
      </p>
      <div className='divide-y'>
        {Object.entries(types).map(([category, enabled]) => (
          <div key={category} className='flex items-center gap-2 py-2'>
            <Label className='flex min-w-0 flex-1 items-center justify-between gap-2'>
              <span className='min-w-0 break-words'>
                {privacyCategoryLabel(t, category)}
              </span>
              <Switch
                checked={enabled}
                onCheckedChange={(checked) =>
                  form.setValue(
                    'policy.rule_types',
                    { ...types, [category]: checked },
                    { shouldDirty: true }
                  )
                }
              />
            </Label>
            <Button
              type='button'
              size='sm'
              variant='ghost'
              className='text-destructive shrink-0'
              aria-label={t('Delete type {{name}}', {
                name: privacyCategoryLabel(t, category),
              })}
              onClick={() => {
                if (rules.some((rule) => rule.category === category)) {
                  setDeleting(category)
                } else removeType(category)
              }}
            >
              {t('Delete')}
            </Button>
          </div>
        ))}
      </div>
      <div className='mt-auto flex flex-wrap gap-2 border-t pt-4'>
        <Button
          type='button'
          size='sm'
          variant='outline'
          onClick={props.onTrial}
        >
          {t('Dry run')}
        </Button>
        <Button
          type='button'
          size='sm'
          variant='outline'
          onClick={props.onStats}
        >
          {t('View hit statistics')}
        </Button>
      </div>
      {deleting !== null && (
        <ConfirmDialog
          open
          destructive
          onOpenChange={(open) => {
            if (!open) setDeleting(null)
          }}
          title={t('Delete type {{name}}', {
            name: privacyCategoryLabel(t, deleting),
          })}
          desc={t(
            'Saving will delete this type and the rules listed below ({{number}}).',
            {
              number: formatNumber(
                affectedRules.length,
                toIntlLocale(i18n.resolvedLanguage || i18n.language)
              ),
            }
          )}
          confirmText={t('Delete type and rules')}
          handleConfirm={() => removeType(deleting)}
        >
          <ul className='max-h-44 list-disc space-y-1 overflow-y-auto ps-5 text-sm'>
            {affectedRules.map((rule) => (
              <li key={rule.name} className='break-words'>
                {rule.name}
              </li>
            ))}
          </ul>
        </ConfirmDialog>
      )}
      {adding && <AddRuleTypeDialog onClose={() => setAdding(false)} />}
    </section>
  )
}
