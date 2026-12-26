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
import { useEffect, useId, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { z } from 'zod'

import { Dialog } from '@/components/dialog'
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
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'
import { requireServerSuccess } from '@/lib/server-error-message'

import { getUser, updateUserEmail } from '../api'
import type { User } from '../types'
import { useUsers } from './users-provider'

const emailSchema = z.object({
  email: z
    .string()
    .trim()
    .max(50, 'Please enter a valid email address')
    .pipe(z.email('Please enter a valid email address')),
})

interface Props {
  open: boolean
  onOpenChange: (open: boolean) => void
  user: User
  onSuccess: (email: string) => void
}

export function UserEmailDialog(props: Props) {
  const { t } = useTranslation()
  const inputID = useId()
  const { requestVerification, verificationActive } = useUsers()
  const [currentEmail, setCurrentEmail] = useState('')
  const form = useForm({
    resolver: zodResolver(emailSchema),
    defaultValues: { email: '' },
  })
  const email = form.watch('email')
  const [loading, setLoading] = useState(false)
  const [ready, setReady] = useState(false)
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    if (!props.open) return
    let active = true
    form.reset({ email: '' })
    setLoading(true)
    setReady(false)
    getUser(props.user.id)
      .then((response) => {
        const result = requireServerSuccess(response)
        if (!result.data || !active) return
        setCurrentEmail(result.data.email || '')
        setReady(true)
      })
      .finally(() => {
        if (active) setLoading(false)
      })
      .catch((error) => {
        if (active) handleServerError(error)
      })
    return () => {
      active = false
    }
  }, [props.open, props.user.id, form])

  const submit = async (values: z.infer<typeof emailSchema>) => {
    if (!ready || saving) return
    const normalized = values.email.toLowerCase()
    if (!normalized || normalized === currentEmail.trim().toLowerCase()) return
    setSaving(true)
    try {
      const proof = await requestVerification({
        scope: 'admin.user.email.update',
        context: {
          user_id: props.user.id,
          current_email: currentEmail,
          email: normalized,
        },
        title: t('Verify to change user email'),
      })
      if (!proof) return
      const response = requireServerSuccess(
        await updateUserEmail(
          props.user.id,
          { current_email: currentEmail, email: normalized },
          proof.proof_token
        )
      )
      if (!response.data) return
      if (
        response.data.cache_refresh_pending ||
        response.data.notification_failed
      ) {
        toast.warning(
          t(
            'Email saved. Some cache updates or notifications could not be completed.'
          )
        )
      } else {
        toast.success(t('Email updated successfully'))
      }
      props.onSuccess(response.data.email)
      props.onOpenChange(false)
    } catch (error) {
      handleServerError(AuthOperationError.from(error), t('Update failed'))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Dialog
      open={props.open && !verificationActive}
      onOpenChange={(open) => {
        if (!saving) props.onOpenChange(open)
      }}
      title={t('Change email')}
      description={`${props.user.username} (ID: ${props.user.id})`}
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
            type='submit'
            form={inputID}
            disabled={
              !ready ||
              loading ||
              saving ||
              !email.trim() ||
              email.trim().toLowerCase() === currentEmail.trim().toLowerCase()
            }
          >
            {saving ? t('Saving...') : t('Save changes')}
          </Button>
        </>
      }
    >
      <Form {...form}>
        <form
          id={inputID}
          onSubmit={form.handleSubmit(submit)}
          className='space-y-4'
        >
          <div>
            <Label>{t('Current email')}</Label>
            <p className='mt-1 break-all'>
              {loading ? t('Loading...') : currentEmail || '—'}
            </p>
          </div>
          <FormField
            control={form.control}
            name='email'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('New email')}</FormLabel>
                <FormControl>
                  <Input
                    type='email'
                    maxLength={50}
                    required
                    disabled={!ready || saving}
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
