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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { Controller, useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import { DateTimePicker } from '@/components/datetime-picker'
import { Button } from '@/components/ui/button'
import { Field, FieldDescription, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'

import { previewRule, saveRule } from './api'
import { UnlimitedModelPicker } from './model-picker'
import { RequestTable } from './request-table'
import { CompensationTotals } from './summary'
import type { Candidates, Rule } from './types'

const integer = z.number().int().min(0).max(Number.MAX_SAFE_INTEGER)
const ruleSchema = z
  .object({
    revision: integer,
    enabled: z.boolean(),
    pause_reason: z.string().max(500),
    starts_at: integer,
    recent_days: integer.min(1),
    output_token_max: integer,
    compensate_client_gone: z.boolean(),
    unlimited_models: z.array(z.string()),
    remaining_unlimited: z.boolean(),
    remaining_limit: integer,
    gift_validity: z.enum(['restore_remaining', 'preserve_expiry']),
  })
  .refine((rule) => rule.remaining_unlimited || rule.remaining_limit > 0, {
    path: ['remaining_limit'],
    message: 'Enter a positive request limit',
  })
  .refine((rule) => !rule.enabled || rule.starts_at > 0, {
    path: ['starts_at'],
    message: 'Set a compensation start time before enabling claims',
  })

export function CompensationRules(props: { rule: Rule; models: string[] }) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const schema = ruleSchema.refine(
    (rule) =>
      !props.rule.enabled ||
      rule.enabled ||
      rule.pause_reason.trim().length > 0,
    { path: ['pause_reason'], message: 'Enter a pause reason' }
  )
  const form = useForm<Rule>({
    resolver: zodResolver(schema),
    defaultValues: ruleSchema.parse({
      ...props.rule,
      compensate_client_gone: props.rule.compensate_client_gone ?? false,
    }),
  })
  const values = form.watch()
  const [preview, setPreview] = useState<{
    result: Candidates
    signature: string
  }>()
  useEffect(() => {
    const subscription = form.watch((_, event) => {
      if (event.type === 'change') setPreview(undefined)
    })
    return () => subscription.unsubscribe()
  }, [form])
  const signature = JSON.stringify(values)
  const validPreview =
    preview?.signature === signature ? preview.result : undefined
  const previewMutation = useMutation({
    mutationFn: previewRule,
    onSuccess: (result, rule) =>
      setPreview({ result, signature: JSON.stringify(rule) }),
  })
  const saveMutation = useMutation({
    mutationFn: saveRule,
    onSuccess: (data) => {
      form.reset(data.rule)
      setPreview(undefined)
      void client.invalidateQueries({ queryKey: ['compensation'] })
    },
  })
  return (
    <form
      onSubmit={form.handleSubmit((rule) => previewMutation.mutate(rule))}
      className='space-y-5'
    >
      <p className='text-muted-foreground text-sm'>
        {t(
          'Saved conditions apply continuously. Previewing or saving does not credit funds.'
        )}
      </p>
      <div className='grid gap-4 sm:grid-cols-2'>
        <Field>
          <FieldLabel htmlFor='compensation-enabled'>
            {t('Enable self-service claims')}
          </FieldLabel>
          <Controller
            name='enabled'
            control={form.control}
            render={({ field }) => (
              <Switch
                id='compensation-enabled'
                checked={field.value}
                onCheckedChange={field.onChange}
              />
            )}
          />
        </Field>
        <Field>
          <FieldLabel htmlFor='compensation-pause'>
            {t('Pause reason')}
          </FieldLabel>
          <Input
            id='compensation-pause'
            maxLength={500}
            aria-invalid={!!form.formState.errors.pause_reason}
            {...form.register('pause_reason')}
          />
          {form.formState.errors.pause_reason && (
            <p role='alert'>{t('Enter a pause reason')}</p>
          )}
        </Field>
        <Field>
          <FieldLabel htmlFor='compensation-start'>
            {t('Compensation start time (Beijing)')}
          </FieldLabel>
          <Controller
            name='starts_at'
            control={form.control}
            render={({ field }) => (
              <DateTimePicker
                id='compensation-start'
                compact
                timeZone='Asia/Shanghai'
                value={field.value ? new Date(field.value * 1000) : undefined}
                onChange={(date) =>
                  field.onChange(date ? Math.floor(date.getTime() / 1000) : 0)
                }
              />
            )}
          />
          {form.formState.errors.starts_at && (
            <p role='alert'>
              {t(form.formState.errors.starts_at.message ?? '')}
            </p>
          )}
        </Field>
        <Field>
          <FieldLabel htmlFor='compensation-days'>
            {t('Recent request days')}
          </FieldLabel>
          <Input
            id='compensation-days'
            type='number'
            min={1}
            step={1}
            {...form.register('recent_days', { valueAsNumber: true })}
          />
        </Field>
        <Field>
          <FieldLabel htmlFor='compensation-output'>
            {t('Maximum output tokens for compensation')}
          </FieldLabel>
          <Input
            id='compensation-output'
            type='number'
            min={0}
            step={1}
            {...form.register('output_token_max', { valueAsNumber: true })}
          />
        </Field>
        <Field>
          <FieldLabel htmlFor='compensation-validity'>
            {t('Returned gift validity')}
          </FieldLabel>
          <NativeSelect
            id='compensation-validity'
            {...form.register('gift_validity')}
          >
            <NativeSelectOption value='restore_remaining'>
              {t('Restore remaining validity at consumption')}
            </NativeSelectOption>
            <NativeSelectOption value='preserve_expiry'>
              {t('Preserve original expiry')}
            </NativeSelectOption>
          </NativeSelect>
          <p className='text-muted-foreground text-xs'>
            {t(
              'Timed gifts are restored separately from the first successful credit time. Permanent gifts remain permanent.'
            )}
          </p>
        </Field>
        <Field>
          <FieldLabel htmlFor='compensation-client-gone'>
            {t('Allow compensation for interrupted requests')}
          </FieldLabel>
          <Controller
            name='compensate_client_gone'
            control={form.control}
            render={({ field }) => (
              <Switch
                id='compensation-client-gone'
                aria-describedby='compensation-client-gone-description'
                checked={field.value}
                onCheckedChange={field.onChange}
              />
            )}
          />
          <FieldDescription id='compensation-client-gone-description'>
            {t(
              'Requests marked client_gone must still meet output token, time and request limit conditions when enabled. When disabled, they cannot be claimed. Manual compensation is unaffected.'
            )}
          </FieldDescription>
        </Field>
      </div>
      <Field>
        <FieldLabel htmlFor='compensation-models'>
          {t('Models with unlimited compensation requests')}
        </FieldLabel>
        <Controller
          name='unlimited_models'
          control={form.control}
          render={({ field }) => (
            <UnlimitedModelPicker
              models={props.models}
              value={field.value}
              onChange={field.onChange}
            />
          )}
        />
      </Field>
      <div className='grid gap-4 sm:grid-cols-2'>
        <Field>
          <FieldLabel htmlFor='compensation-unlimited'>
            {t('Unlimited compensation for all other models')}
          </FieldLabel>
          <Controller
            name='remaining_unlimited'
            control={form.control}
            render={({ field }) => (
              <Switch
                id='compensation-unlimited'
                checked={field.value}
                onCheckedChange={field.onChange}
              />
            )}
          />
        </Field>
        <Field>
          <FieldLabel htmlFor='compensation-limit'>
            {t('Compensation request limit for other models')}
          </FieldLabel>
          <Input
            id='compensation-limit'
            type='number'
            min={1}
            step={1}
            disabled={values.remaining_unlimited}
            {...form.register('remaining_limit', { valueAsNumber: true })}
          />
          <p className='text-muted-foreground text-xs'>
            {t(
              'All other models share this limit per user and original request day. Manual compensation does not use this allowance.'
            )}
          </p>
          {form.formState.errors.remaining_limit && (
            <p role='alert'>
              {t(form.formState.errors.remaining_limit.message ?? '')}
            </p>
          )}
        </Field>
      </div>
      {Object.entries(form.formState.errors)
        .filter(
          ([key]) =>
            key !== 'starts_at' &&
            key !== 'remaining_limit' &&
            key !== 'pause_reason'
        )
        .map(([key]) => (
          <p role='alert' key={key}>
            {t('Enter valid whole numbers for compensation settings.')}
          </p>
        ))}
      <div className='flex flex-wrap gap-3'>
        <Button
          type='submit'
          variant='outline'
          disabled={previewMutation.isPending || saveMutation.isPending}
        >
          {t('Preview current conditions')}
        </Button>
        <Button
          type='button'
          disabled={
            !validPreview || saveMutation.isPending || previewMutation.isPending
          }
          onClick={() => saveMutation.mutate(form.getValues())}
        >
          {t('Save compensation settings')}
        </Button>
      </div>
      <section className='space-y-3 rounded-lg border p-4'>
        <h2 className='font-semibold'>
          {t('Currently claimable requests (preview)')}
        </h2>
        {validPreview ? (
          <>
            <p role='status'>
              {t('{{count}} requests currently match these conditions.', {
                count: validPreview.items.length,
              })}
            </p>
            <p>
              {t('{{count}} users involved', {
                count: new Set(validPreview.items.map((item) => item.user_id))
                  .size,
              })}
            </p>
            <CompensationTotals groups={validPreview.summary ?? []} />
            <RequestTable admin items={validPreview.items} />
          </>
        ) : (
          <p role='status' className='text-muted-foreground text-sm'>
            {t(
              'Preview the current conditions before saving. Changes invalidate the previous preview.'
            )}
          </p>
        )}
      </section>
    </form>
  )
}
