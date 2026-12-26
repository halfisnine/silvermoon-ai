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

import { MultiSelect } from '@/components/multi-select'
import { Button } from '@/components/ui/button'
import { Combobox } from '@/components/ui/combobox'

export function UnlimitedModelPicker(props: {
  models: string[]
  value: string[]
  onChange: (value: string[]) => void
  disabled?: boolean
}) {
  const { t } = useTranslation()
  const [search, setSearch] = useState('')
  const matches = props.models.filter((model) =>
    model.toLowerCase().includes(search.trim().toLowerCase())
  )
  return (
    <MultiSelect
      id='compensation-models'
      placeholder={t('Models with unlimited compensation requests')}
      options={props.models.map((model) => ({ value: model, label: model }))}
      selected={props.value}
      onChange={props.onChange}
      disabled={props.disabled}
      allowCreate={false}
      onSearchChange={setSearch}
      filter={(model, query) =>
        model.toLowerCase().includes(query.trim().toLowerCase())
      }
      renderSelectedSummary={(values) => (
        <span>{t('{{count}} models selected', { count: values.length })}</span>
      )}
      listFooter={
        <div className='flex flex-wrap gap-2 border-t p-2'>
          <Button
            size='sm'
            variant='outline'
            disabled={props.disabled || !matches.length}
            onClick={() =>
              props.onChange([...new Set([...props.value, ...matches])])
            }
          >
            {search.trim() ? t('Select search results') : t('Select all')}
          </Button>
          <Button
            size='sm'
            variant='outline'
            disabled={props.disabled || !matches.length}
            onClick={() =>
              props.onChange(
                props.value.filter((model) => !matches.includes(model))
              )
            }
          >
            {search.trim() ? t('Deselect search results') : t('Deselect all')}
          </Button>
        </div>
      }
    />
  )
}
export function RequestModelPicker(props: {
  models: string[]
  value: string
  onChange: (value: string) => void
}) {
  const { t } = useTranslation()
  return (
    <Combobox
      id='compensation-request-model'
      options={[
        { value: '', label: t('All models') },
        ...props.models.map((model) => ({ value: model, label: model })),
      ]}
      value={props.value}
      onValueChange={(value) => props.onChange(value ?? '')}
      placeholder={t('Search models')}
      emptyText={t('No matching items')}
    />
  )
}
