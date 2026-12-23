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
import { useQuery } from '@tanstack/react-query'
import { useEffect, useId, useRef, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import type { z } from 'zod'

import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { toIntlLocale } from '@/i18n/languages'
import { formatExplicitCurrencyAmount } from '@/lib/currency'
import { handleServerError } from '@/lib/handle-server-error'
import {
  getServerErrorSources,
  requireServerSuccess,
} from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { adjustUserQuota, getAdminBalancePreview } from '../api'
import {
  adjustmentAmountPattern,
  pendingQuotaAdjustmentSchema,
  quotaAdjustmentSchema,
} from '../lib/quota-adjustment'
import type { ManageUserQuotaPayload, QuotaAdjustMode } from '../types'

interface UserQuotaDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  userId: number
  currentQuota: number
  onSuccess: () => void
}

const defaultValues: z.infer<typeof quotaAdjustmentSchema> = {
  mode: 'add',
  amount: '',
  reason: '',
}
const modeLabels: Record<QuotaAdjustMode, string> = {
  add: 'Add',
  subtract: 'Subtract',
  override: 'Override',
}

export function UserQuotaDialog(props: UserQuotaDialogProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const actorID = useAuthStore((s) => s.auth.user?.id)
  const storageKey = `admin-balance-adjustment:${actorID}:${props.userId}`
  const formID = useId()
  const form = useForm({
    resolver: zodResolver(quotaAdjustmentSchema),
    defaultValues,
  })
  const values = form.watch()
  const [pending, setPending] = useState<ManageUserQuotaPayload | null>(null)
  const [saving, setSaving] = useState(false)
  const [cachePending, setCachePending] = useState(false)
  const [generation, setGeneration] = useState(0)
  const submitting = useRef(false)

  useEffect(() => {
    if (!props.open) return
    form.reset(defaultValues)
    setPending(null)
    setCachePending(false)
    setGeneration((previous) => previous + 1)
    try {
      const stored = sessionStorage.getItem(storageKey)
      if (!stored) return
      const result = pendingQuotaAdjustmentSchema.safeParse(JSON.parse(stored))
      if (!result.success || result.data.id !== props.userId) {
        sessionStorage.removeItem(storageKey)
        return
      }
      setPending(result.data)
      form.reset({
        mode: result.data.mode,
        amount: result.data.amount,
        reason: result.data.reason,
      })
    } catch (error) {
      handleServerError(error)
    }
  }, [props.open, props.userId, storageKey, form])

  const preview = useQuery({
    queryKey: [
      'admin-balance-preview',
      props.userId,
      values.mode,
      values.amount,
      generation,
    ],
    queryFn: async () =>
      requireServerSuccess(
        await getAdminBalancePreview(props.userId, values.mode, values.amount)
      ),
    enabled:
      props.open &&
      !pending &&
      (values.amount === '' ||
        (adjustmentAmountPattern.test(values.amount) &&
          (values.mode === 'override' || Number(values.amount) > 0))),
    retry: false,
    staleTime: Infinity,
    refetchOnWindowFocus: false,
    meta: { errorToast: false },
  })
  const data = preview.data?.data
  const currency = data?.currency || pending?.currency || ''
  const valid = quotaAdjustmentSchema.safeParse(values).success

  const submit = async () => {
    if (
      submitting.current ||
      (!pending && (!valid || !data || preview.isFetching))
    ) {
      return
    }
    submitting.current = true
    setSaving(true)
    try {
      let payload = pending
      if (!payload) {
        if (!data) return
        payload = {
          id: props.userId,
          action: 'add_quota' as const,
          mode: values.mode,
          amount: values.amount,
          currency,
          reason: values.reason.trim(),
          operation_id: crypto.randomUUID(),
          expected_snapshot: data.snapshot,
          conversion_key: data.conversion_key,
        }
      }
      // Persist before sending. Reloading/reopening resumes this exact operation;
      // an uncertain response must never turn the next click into another credit.
      sessionStorage.setItem(storageKey, JSON.stringify(payload))
      setPending(payload)
      const response = await adjustUserQuota(payload)
      requireServerSuccess(response)
      if (!response.data) {
        throw new Error(
          'Adjustment status is unknown. Retry the same operation.'
        )
      }
      if (response.data.cache_refresh_pending) {
        setCachePending(true)
        toast.warning(t('Balance adjustment saved. Cache refresh is pending.'))
        props.onSuccess()
        return
      }
      sessionStorage.removeItem(storageKey)
      setPending(null)
      setCachePending(false)
      toast.success(t('Quota adjusted successfully'))
      props.onOpenChange(false)
      props.onSuccess()
    } catch (error) {
      if (
        getServerErrorSources(error).some(
          (source) => source.code === 'ADMIN_BALANCE_REJECTED'
        )
      ) {
        sessionStorage.removeItem(storageKey)
        setPending(null)
      }
      handleServerError(error, t('Failed to adjust quota'))
    } finally {
      submitting.current = false
      setSaving(false)
    }
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={(open) => {
        if (!saving) props.onOpenChange(open)
      }}
      title={t('Adjust Quota')}
      description={t('Adjust the account wallet separately from gift credit.')}
      footer={
        <>
          <Button
            variant='outline'
            disabled={saving}
            onClick={() => props.onOpenChange(false)}
          >
            {t('Cancel')}
          </Button>
          <Button
            form={formID}
            type='submit'
            disabled={
              saving ||
              (!pending &&
                (!valid || !data || preview.isFetching || preview.isError))
            }
          >
            {pending ? t('Retry adjustment') : t('Confirm')}
          </Button>
        </>
      }
    >
      <Form {...form}>
        <form
          id={formID}
          onSubmit={form.handleSubmit(submit)}
          className='space-y-4'
        >
          {pending ? (
            <p role='status'>
              {cachePending
                ? t('Balance adjustment saved. Cache refresh is pending.')
                : t(
                    'An adjustment is awaiting confirmation. Retry it before making another change.'
                  )}
            </p>
          ) : (
            <>
              {preview.isError ? (
                <ErrorState
                  title={t('Failed to load')}
                  description={t(
                    'Refresh the balance preview before confirming.'
                  )}
                  className='min-h-0'
                  onRetry={() => {
                    void preview.refetch()
                  }}
                />
              ) : (
                <p className='text-muted-foreground text-sm' aria-live='polite'>
                  {data
                    ? `${data.username} (ID: ${props.userId}) · ${formatExplicitCurrencyAmount(data.before, data.currency, locale)} → ${formatExplicitCurrencyAmount(data.after, data.currency, locale)}`
                    : t('Loading...')}
                </p>
              )}
              <Button
                type='button'
                variant='outline'
                size='sm'
                disabled={saving || preview.isFetching}
                onClick={() => {
                  void preview.refetch()
                }}
              >
                {t('Refresh balance')}
              </Button>
            </>
          )}
          <div className='space-y-2'>
            <Label>{t('Mode')}</Label>
            <div role='group' aria-label={t('Mode')} className='flex gap-1'>
              {(['add', 'subtract', 'override'] as const).map((mode) => (
                <Button
                  key={mode}
                  type='button'
                  size='sm'
                  variant={values.mode === mode ? 'default' : 'outline'}
                  aria-pressed={values.mode === mode}
                  disabled={saving || !!pending}
                  onClick={() => {
                    form.setValue('mode', mode)
                    form.setValue('amount', '')
                  }}
                >
                  {t(modeLabels[mode])}
                </Button>
              ))}
            </div>
          </div>
          <FormField
            control={form.control}
            name='amount'
            render={({ field }) => (
              <FormItem>
                <FormLabel>
                  {t('Amount')} ({currency})
                </FormLabel>
                <FormControl>
                  <Input
                    inputMode='decimal'
                    maxLength={30}
                    disabled={saving || !!pending}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='reason'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Adjustment reason')}</FormLabel>
                <FormControl>
                  <Textarea
                    maxLength={1000}
                    disabled={saving || !!pending}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
        </form>
      </Form>
    </Dialog>
  )
}
