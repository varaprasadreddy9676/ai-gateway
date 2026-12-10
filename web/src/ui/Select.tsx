import { ChevronDown, Check } from 'lucide-react'
import { Select as BaseSelect } from '@base-ui/react/select'

export type SelectOption = { value: string; label: string; disabled?: boolean }

type Props = {
  value: string
  onChange: (value: string) => void
  options: SelectOption[]
  label?: string
  className?: string
  disabled?: boolean
  name?: string
  required?: boolean
}

export function Select({ value, onChange, options, label, className = '', disabled, name, required }: Props) {
  return <BaseSelect.Root value={value} onValueChange={next => { if (typeof next === 'string') onChange(next) }} name={name} required={required} disabled={disabled}>
    <BaseSelect.Trigger className={`select-trigger ${className}`} aria-label={label}>
      <BaseSelect.Value>{options.find(option => option.value === value)?.label || 'Select an option'}</BaseSelect.Value>
      <BaseSelect.Icon><ChevronDown size={14}/></BaseSelect.Icon>
    </BaseSelect.Trigger>
    <BaseSelect.Portal>
      <BaseSelect.Positioner className="select-positioner" sideOffset={4}>
        <BaseSelect.Popup className="select-popup">
          <BaseSelect.List>
            {options.map(option => <BaseSelect.Item key={option.value} value={option.value} disabled={option.disabled} className="select-option">
              <BaseSelect.ItemText>{option.label}</BaseSelect.ItemText>
              <BaseSelect.ItemIndicator><Check size={14}/></BaseSelect.ItemIndicator>
            </BaseSelect.Item>)}
          </BaseSelect.List>
        </BaseSelect.Popup>
      </BaseSelect.Positioner>
    </BaseSelect.Portal>
  </BaseSelect.Root>
}
