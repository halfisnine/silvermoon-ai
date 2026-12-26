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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { handleServerError } from '@/lib/handle-server-error'
import { getServerErrorSources } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { claim, getOperation, previewClaim } from './api'
import {
  CompensationConfirmation,
  CompensationClaimResult,
} from './claim-dialogs'
import type { ClaimInput, ClaimResult, Preview } from './types'

export function CompensationClaimFlow(props: {
  admin?: boolean
  fundingIDs: number[]
  previewToken?: number
  onPreviewClosed: () => void
  disabled?: boolean
  hasMoreRequests?: boolean
  onShowRecords?: () => void
}) {
  const { t } = useTranslation()
  const actorID = useAuthStore((state) => state.auth.user?.id)
  const storageKey = `compensation-pending:${actorID}:${props.admin ? 'admin' : 'self'}`
  const client = useQueryClient()
  const [pending, setPending] = useState<ClaimInput | null>(() => {
    try {
      const saved: unknown = JSON.parse(
        sessionStorage.getItem(storageKey) ?? 'null'
      )
      if (
        saved &&
        typeof saved === 'object' &&
        'operation_key' in saved &&
        typeof saved.operation_key === 'string' &&
        'funding_ids' in saved &&
        Array.isArray(saved.funding_ids) &&
        'fingerprint' in saved &&
        typeof saved.fingerprint === 'string'
      ) {
        return saved as ClaimInput
      }
    } catch {
      /* Invalid local recovery data cannot authorize a payment. */
    }
    return null
  })
  const [preview, setPreview] = useState<Preview>()
  const [result, setResult] = useState<ClaimResult>()
  const submitting = useRef(false)
  const previewMutation = useMutation({
    mutationFn: () => previewClaim(!!props.admin, props.fundingIDs),
    onSuccess: (data) => {
      setPreview(data)
    },
  })
  const lastPreviewToken = useRef(0)
  useEffect(() => {
    if (props.previewToken && props.previewToken !== lastPreviewToken.current) {
      lastPreviewToken.current = props.previewToken
      if (!pending && props.fundingIDs.length) previewMutation.mutate()
    }
  }, [props.previewToken, props.fundingIDs, pending, previewMutation])
  const submit = useMutation({
    mutationFn: (input: { request: ClaimInput; lookup: boolean }) =>
      input.lookup
        ? getOperation(!!props.admin, input.request.operation_key)
        : claim(!!props.admin, input.request),
    meta: { errorToast: false },
    onSuccess: (data) => {
      setResult(data)
      setPending(null)
      sessionStorage.removeItem(storageKey)
      setPreview(undefined)
      props.onPreviewClosed()
      void client.invalidateQueries({ queryKey: ['compensation'] })
      void client.invalidateQueries({ queryKey: ['marketing-wallet'] })
      void client.invalidateQueries({ queryKey: ['marketing-user'] })
      void client.invalidateQueries({ queryKey: ['marketing-admin'] })
    },
    onError: (error, variables) => {
      if (
        !variables.lookup &&
        getServerErrorSources(error).some(
          (source) => source.code === 'COMPENSATION_REJECTED'
        )
      ) {
        setPending(null)
        sessionStorage.removeItem(storageKey)
        setPreview(undefined)
        props.onPreviewClosed()
        void client.invalidateQueries({ queryKey: ['compensation'] })
      }
      handleServerError(error)
    },
    onSettled: () => {
      submitting.current = false
    },
  })
  const execute = (lookup = false) => {
    if (submitting.current) return
    const request =
      pending ??
      (preview
        ? {
            operation_key: crypto.randomUUID(),
            funding_ids: preview.items.map((item) => item.funding_id),
            fingerprint: preview.fingerprint,
            ...(props.admin
              ? { reason: 'Manual empty-response compensation' }
              : {}),
          }
        : undefined)
    if (!request) return
    try {
      sessionStorage.setItem(storageKey, JSON.stringify(request))
    } catch (error) {
      handleServerError(
        error,
        t('Unable to preserve compensation recovery data.')
      )
      return
    }
    submitting.current = true
    setPending(request)
    submit.mutate({ request, lookup })
  }
  let claimLabel = t('Claim all compensation')
  if (props.admin) {
    claimLabel = t('Preview compensation')
  } else if (props.hasMoreRequests) {
    claimLabel = t('Claim next {{count}} requests', {
      count: props.fundingIDs.length,
    })
  }
  if (!props.admin && previewMutation.isPending) {
    claimLabel = t('Checking compensation amounts...')
  }
  let pendingMessage = t(
    'Your credit status is not confirmed yet. Check the result before trying again.'
  )
  if (submit.isPending) {
    pendingMessage = submit.variables?.lookup
      ? t('Checking your credit status...')
      : t('Returning your compensation. Please wait...')
  }
  return (
    <>
      {pending && (
        <div role='status' className='space-y-3 rounded-lg border p-4'>
          <p>{pendingMessage}</p>
          <div className='flex flex-wrap gap-2'>
            <Button
              variant='outline'
              disabled={submit.isPending}
              onClick={() => execute(true)}
            >
              {props.admin
                ? t('Check compensation result')
                : t('Check credit status')}
            </Button>
            <Button disabled={submit.isPending} onClick={() => execute()}>
              {props.admin ? t('Retry same compensation') : t('Retry claim')}
            </Button>
          </div>
        </div>
      )}
      <Button
        disabled={
          !props.fundingIDs.length ||
          !!pending ||
          !!props.disabled ||
          previewMutation.isPending
        }
        onClick={() => previewMutation.mutate()}
      >
        {claimLabel}
      </Button>
      <CompensationConfirmation
        preview={preview}
        admin={props.admin}
        pending={!!pending || submit.isPending}
        onClose={() => {
          setPreview(undefined)
          props.onPreviewClosed()
        }}
        onConfirm={() => execute()}
      />
      {result && (
        <CompensationClaimResult
          result={result}
          admin={props.admin}
          onClose={() => setResult(undefined)}
          onShowRecords={props.onShowRecords}
        />
      )}
    </>
  )
}
