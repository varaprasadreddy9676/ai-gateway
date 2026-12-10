import type { ReactNode } from 'react'

export interface KbdProps {
  children: ReactNode
  className?: string
}

export function Kbd({ children, className = '' }: KbdProps) {
  return <kbd className={['g-kbd', className].filter(Boolean).join(' ')}>{children}</kbd>
}
