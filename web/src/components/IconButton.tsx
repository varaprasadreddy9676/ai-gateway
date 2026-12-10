import { forwardRef, type ButtonHTMLAttributes, type ReactNode } from 'react'

export type IconButtonVariant = 'ghost' | 'secondary' | 'danger'
export type IconButtonSize = 'sm' | 'md'

export interface IconButtonProps extends Omit<ButtonHTMLAttributes<HTMLButtonElement>, 'aria-label'> {
  'aria-label': string
  variant?: IconButtonVariant
  size?: IconButtonSize
  icon?: ReactNode
}

export const IconButton = forwardRef<HTMLButtonElement, IconButtonProps>(function IconButton(
  {
    variant = 'ghost',
    size = 'sm',
    icon,
    children,
    className = '',
    type = 'button',
    title,
    ...rest
  },
  ref,
) {
  const classes = ['g-icon-btn', `g-icon-btn-${variant}`, `g-icon-btn-${size}`, className]
    .filter(Boolean)
    .join(' ')

  return (
    <button
      ref={ref}
      type={type}
      title={title ?? rest['aria-label']}
      className={classes}
      {...rest}
    >
      {icon ?? children}
    </button>
  )
})
