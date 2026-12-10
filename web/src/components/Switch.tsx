import { useId } from 'react'
import { Switch as BaseSwitch } from '@base-ui/react/switch'

export interface SwitchProps {
  checked: boolean
  onCheckedChange: (checked: boolean) => void
  label?: string
  ariaLabel?: string
  description?: string
  disabled?: boolean
  name?: string
  id?: string
  className?: string
}

export function Switch({
  checked,
  onCheckedChange,
  label,
  ariaLabel,
  description,
  disabled = false,
  name,
  id,
  className = '',
}: SwitchProps) {
  const generatedId = useId()
  const switchId = id ?? generatedId

  const control = (
    <BaseSwitch.Root
      id={switchId}
      checked={checked}
      onCheckedChange={(next) => onCheckedChange(next)}
      disabled={disabled}
      name={name}
      className="g-switch"
      aria-label={ariaLabel ?? (!label && !id ? 'Toggle' : undefined)}
    >
      <BaseSwitch.Thumb className="g-switch-thumb" />
    </BaseSwitch.Root>
  )

  if (!label) return control

  return (
    <label
      htmlFor={switchId}
      className={['g-switch-row', className].filter(Boolean).join(' ')}
    >
      {control}
      <span>
        <span className="g-field-label">{label}</span>
        {description && <span className="g-field-hint">{description}</span>}
      </span>
    </label>
  )
}
