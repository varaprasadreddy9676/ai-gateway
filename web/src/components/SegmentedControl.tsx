import { useId, type ReactNode } from 'react'
import { motion } from 'motion/react'

export interface SegmentedOption<T extends string = string> {
  value: T
  label: string
  icon?: ReactNode
  disabled?: boolean
}

export interface SegmentedControlProps<T extends string = string> {
  options: SegmentedOption<T>[]
  value: T
  onChange: (value: T) => void
  ariaLabel?: string
  className?: string
}

export function SegmentedControl<T extends string = string>({
  options,
  value,
  onChange,
  ariaLabel = 'Options',
  className = '',
}: SegmentedControlProps<T>) {
  const layoutId = useId()

  return (
    <div
      className={['g-segmented', className].filter(Boolean).join(' ')}
      role="radiogroup"
      aria-label={ariaLabel}
    >
      {options.map((opt) => {
        const active = opt.value === value
        return (
          <button
            key={opt.value}
            type="button"
            role="radio"
            aria-checked={active}
            disabled={opt.disabled}
            className={`g-segmented-btn${active ? ' is-active' : ''}`}
            onClick={() => onChange(opt.value)}
          >
            {active && (
              <motion.span
                layoutId={`segmented-${layoutId}`}
                className="g-segmented-pill"
                transition={{ type: 'spring', stiffness: 460, damping: 36 }}
              />
            )}
            <span className="g-segmented-label">
              {opt.icon}
              <span>{opt.label}</span>
            </span>
          </button>
        )
      })}
    </div>
  )
}
