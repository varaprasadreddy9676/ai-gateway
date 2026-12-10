import { Select as BaseSelect } from '@base-ui/react/select'
import { Check, ChevronDown } from 'lucide-react'

export type SelectOption = {
  value: string
  label: string
  disabled?: boolean
}

export interface SelectProps {
  value: string
  onChange: (value: string) => void
  options: SelectOption[]
  label?: string
  placeholder?: string
  className?: string
  disabled?: boolean
  name?: string
  required?: boolean
  id?: string
}

export function Select({
  value,
  onChange,
  options,
  label,
  placeholder = 'Select an option',
  className = '',
  disabled,
  name,
  required,
  id,
}: SelectProps) {
  const selected = options.find((option) => option.value === value)

  return (
    <BaseSelect.Root
      value={value}
      onValueChange={(next) => {
        if (typeof next === 'string') onChange(next)
      }}
      name={name}
      required={required}
      disabled={disabled}
    >
      <BaseSelect.Trigger
        id={id}
        className={['g-select-trigger', className].filter(Boolean).join(' ')}
        aria-label={label}
      >
        <BaseSelect.Value>{selected?.label ?? placeholder}</BaseSelect.Value>
        <BaseSelect.Icon>
          <ChevronDown size={14} aria-hidden="true" />
        </BaseSelect.Icon>
      </BaseSelect.Trigger>
      <BaseSelect.Portal>
        <BaseSelect.Positioner className="g-select-positioner" sideOffset={6}>
          <BaseSelect.Popup className="g-select-popup">
            <BaseSelect.List>
              {options.map((option) => (
                <BaseSelect.Item
                  key={option.value}
                  value={option.value}
                  disabled={option.disabled}
                  className="g-select-option"
                >
                  <BaseSelect.ItemText>{option.label}</BaseSelect.ItemText>
                  <BaseSelect.ItemIndicator className="g-select-check">
                    <Check size={14} aria-hidden="true" />
                  </BaseSelect.ItemIndicator>
                </BaseSelect.Item>
              ))}
            </BaseSelect.List>
          </BaseSelect.Popup>
        </BaseSelect.Positioner>
      </BaseSelect.Portal>
    </BaseSelect.Root>
  )
}
