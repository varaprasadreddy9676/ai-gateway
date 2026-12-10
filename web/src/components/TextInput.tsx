import { forwardRef, useState, type InputHTMLAttributes, type ReactNode } from 'react'
import { Eye, EyeOff } from 'lucide-react'
import { IconButton } from './IconButton'

export interface TextInputProps extends InputHTMLAttributes<HTMLInputElement> {
  iconLeft?: ReactNode
  rightSlot?: ReactNode
  invalid?: boolean
  allowReveal?: boolean
}

export const TextInput = forwardRef<HTMLInputElement, TextInputProps>(function TextInput(
  {
    iconLeft,
    rightSlot,
    invalid = false,
    allowReveal = false,
    type = 'text',
    disabled,
    className = '',
    ...rest
  },
  ref,
) {
  const [revealed, setRevealed] = useState(false)
  const effectiveType = allowReveal && type === 'password' ? (revealed ? 'text' : 'password') : type

  const wrapClasses = [
    'g-input-wrap',
    invalid ? 'is-invalid' : '',
    disabled ? 'is-disabled' : '',
    className,
  ]
    .filter(Boolean)
    .join(' ')

  return (
    <div className={wrapClasses}>
      {iconLeft && (
        <span className="g-input-icon" aria-hidden="true">
          {iconLeft}
        </span>
      )}
      <input
        ref={ref}
        type={effectiveType}
        disabled={disabled}
        aria-invalid={invalid || undefined}
        className="g-input"
        {...rest}
      />
      {(allowReveal || rightSlot) && (
        <div className="g-input-right">
          {allowReveal && type === 'password' && (
            <IconButton
              aria-label={revealed ? 'Hide value' : 'Show value'}
              size="sm"
              variant="ghost"
              onClick={() => setRevealed((prev) => !prev)}
            >
              {revealed ? <EyeOff size={15} /> : <Eye size={15} />}
            </IconButton>
          )}
          {rightSlot}
        </div>
      )}
    </div>
  )
})
