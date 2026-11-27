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
import { useEffect, useRef, useState } from 'react'
import { useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'

import { privacyCategoryLabel } from '../audit-policy'
import type { AuditPolicy, AuditSettings } from '../types'
import { AddRuleTypeDialog } from './audit-rule-types'

export function AuditRuleFields(props: { onEdit: (index: number) => void }) {
  const { t } = useTranslation()
  const form = useFormContext<AuditSettings>()
  const rules = form.watch('policy.rules')
  return (
    <section className='space-y-3 rounded-lg border p-4'>
      <div className='flex items-center justify-between gap-2'>
        <h4 className='font-medium'>{t('Enterprise rules')}</h4>
        <Button
          type='button'
          size='sm'
          variant='outline'
          onClick={() => props.onEdit(rules.length)}
        >
          {t('Add rule')}
        </Button>
      </div>
      {!rules.length && (
        <p className='text-muted-foreground text-sm'>
          {t('No enterprise rules configured.')}
        </p>
      )}
      {rules.length > 0 && (
        <div className='bg-muted/40 text-muted-foreground hidden gap-2 px-1 py-2 text-xs sm:grid sm:grid-cols-[minmax(0,1.4fr)_minmax(0,1fr)_7.5rem]'>
          <span>{t('Rule name and pattern')}</span>
          <span>{t('Detection type')}</span>
          <span>{t('Actions')}</span>
        </div>
      )}
      <ul className='divide-y'>
        {rules.map((rule, i) => (
          <li
            key={rule.name}
            className='grid items-center gap-2 py-3 sm:grid-cols-[minmax(0,1.4fr)_minmax(0,1fr)_7.5rem]'
          >
            <div className='min-w-0'>
              <p className='font-medium break-words'>{rule.name}</p>
              <code className='block text-xs break-all'>{rule.pattern}</code>
            </div>
            <Button
              type='button'
              size='sm'
              variant='secondary'
              className='h-auto max-w-full justify-self-start px-2 py-1 text-start text-xs break-all whitespace-normal'
              aria-label={t('Change type for {{name}}', { name: rule.name })}
              onClick={() => props.onEdit(i)}
            >
              {privacyCategoryLabel(t, rule.category)}
            </Button>
            <div className='flex flex-wrap gap-1'>
              <Button
                size='sm'
                variant='outline'
                type='button'
                aria-label={t('Edit {{name}}', { name: rule.name })}
                onClick={() => props.onEdit(i)}
              >
                {t('Edit')}
              </Button>
              <Button
                size='sm'
                variant='ghost'
                type='button'
                aria-label={t('Remove {{name}}', { name: rule.name })}
                onClick={() =>
                  form.setValue(
                    'policy.rules',
                    rules.filter((_, j) => j !== i)
                  )
                }
              >
                {t('Remove rule')}
              </Button>
            </div>
          </li>
        ))}
      </ul>
    </section>
  )
}

export function AuditRuleEditor(props: {
  index: number
  formId: string
  initialPatternError?: string
  onClose: () => void
}) {
  const { t } = useTranslation()
  const form = useFormContext<AuditSettings>()
  const rules = form.getValues('policy.rules')
  const types = form.watch('policy.rule_types') ?? {}
  const categories = Object.keys(types)
  const [addingType, setAddingType] = useState(false)
  const existing = rules[props.index]
  const formId = props.formId
  const [draft, setDraft] = useState<AuditPolicy['rules'][number]>(
    () =>
      existing ?? {
        name: '',
        category: categories.length === 1 ? categories[0] : '',
        pattern: '',
      }
  )
  const [submitted, setSubmitted] = useState(false)
  const [serverError, setServerError] = useState(props.initialPatternError)
  const patternRef = useRef<HTMLInputElement>(null)
  const nameRef = useRef<HTMLInputElement>(null)
  const typeRef = useRef<HTMLSelectElement>(null)
  useEffect(() => {
    const input = props.initialPatternError
      ? patternRef.current
      : nameRef.current
    input?.focus()
  }, [props.initialPatternError])
  const name = draft.name.trim()
  const duplicate = rules.some(
    (r, i) => i !== props.index && r.name.trim() === name
  )
  let nameError: string | undefined
  if (submitted && !name) nameError = t('Required')
  if (submitted && duplicate) nameError = t('Rule names must be unique')
  const missingType = !Object.hasOwn(types, draft.category)
  const patternError =
    serverError ||
    (submitted && !draft.pattern.trim() ? t('Required') : undefined)
  function apply(event: React.FormEvent) {
    event.preventDefault()
    event.stopPropagation()
    setSubmitted(true)
    if (!name || duplicate) {
      nameRef.current?.focus()
      return
    }
    if (missingType) {
      typeRef.current?.focus()
      return
    }
    if (!draft.pattern.trim() || serverError) {
      patternRef.current?.focus()
      return
    }
    const next = [...rules]
    next[props.index] = {
      name,
      category: draft.category,
      pattern: draft.pattern,
      ...(draft.replacement ? { replacement: draft.replacement } : {}),
    }
    form.setValue('policy.rules', next, { shouldDirty: true })
    props.onClose()
  }
  return (
    <>
      <div className='space-y-1 pb-4'>
        <h3 className='text-base font-medium'>
          {existing ? t('Edit rule') : t('Add rule')}
        </h3>
        <p className='text-muted-foreground text-sm'>
          {t('Multiple rules can share this type.')}
        </p>
      </div>
      <form
        id={formId}
        onSubmit={apply}
        noValidate
        className='grid gap-5 rounded-lg border p-5 sm:grid-cols-[minmax(0,1.55fr)_minmax(0,1fr)]'
      >
        <div className='grid gap-1.5'>
          <Label htmlFor={`${formId}-name`}>{t('Rule name')}</Label>
          <Input
            id={`${formId}-name`}
            required
            ref={nameRef}
            value={draft.name}
            onChange={(e) => setDraft({ ...draft, name: e.target.value })}
            aria-invalid={!!nameError}
            aria-describedby={nameError ? `${formId}-name-error` : undefined}
          />
          {nameError && (
            <p id={`${formId}-name-error`} className='text-destructive text-xs'>
              {nameError}
            </p>
          )}
        </div>
        <div className='grid gap-1.5'>
          <Label htmlFor={`${formId}-category`}>{t('Detection type')}</Label>
          <NativeSelect
            className='w-full'
            id={`${formId}-category`}
            value={draft.category}
            ref={typeRef}
            aria-invalid={submitted && missingType}
            aria-describedby={
              submitted && missingType ? `${formId}-type-error` : undefined
            }
            onChange={(e) => {
              if (e.target.value === 'add-type') setAddingType(true)
              else setDraft({ ...draft, category: e.target.value })
            }}
          >
            <NativeSelectOption value='' disabled>
              {t('Choose a detection type')}
            </NativeSelectOption>
            {categories.map((category) => (
              <NativeSelectOption key={category} value={category}>
                {privacyCategoryLabel(t, category)}
              </NativeSelectOption>
            ))}
            <NativeSelectOption value='add-type'>
              {t('Add type')}
            </NativeSelectOption>
          </NativeSelect>
          {submitted && missingType && (
            <p id={`${formId}-type-error`} className='text-destructive text-xs'>
              {t('Choose a detection type')}
            </p>
          )}
        </div>
        <div className='grid gap-1.5 border-t pt-4 sm:col-span-2 sm:pe-[39%]'>
          <Label htmlFor={`${formId}-pattern`}>
            {t('Match format (regular expression)')}
          </Label>
          <Input
            id={`${formId}-pattern`}
            className='font-mono'
            spellCheck={false}
            required
            ref={patternRef}
            value={draft.pattern}
            onChange={(e) => {
              setDraft({ ...draft, pattern: e.target.value })
              setServerError(undefined)
            }}
            aria-invalid={!!patternError}
            aria-describedby={
              patternError ? `${formId}-pattern-error` : `${formId}-example`
            }
          />
          {patternError && (
            <p
              id={`${formId}-pattern-error`}
              className='text-destructive text-xs'
            >
              {patternError}
            </p>
          )}
          <p id={`${formId}-example`} className='text-muted-foreground text-xs'>
            {t('For example, EMP-[0-9]{6} matches the employee ID EMP-000123.')}
          </p>
        </div>
        <div className='grid gap-1.5'>
          <Label htmlFor={`${formId}-replacement`}>
            {t('Replacement text (optional)')}
          </Label>
          <Input
            id={`${formId}-replacement`}
            maxLength={64}
            placeholder={form.getValues('policy.replacement')}
            value={draft.replacement ?? ''}
            onChange={(e) =>
              setDraft({ ...draft, replacement: e.target.value })
            }
          />
          <p className='text-muted-foreground text-xs'>
            {t('Leave blank to use the default replacement text.')}
          </p>
        </div>
      </form>
      {addingType && (
        <AddRuleTypeDialog
          onClose={() => setAddingType(false)}
          onAdd={(category) => setDraft({ ...draft, category })}
        />
      )}
    </>
  )
}
