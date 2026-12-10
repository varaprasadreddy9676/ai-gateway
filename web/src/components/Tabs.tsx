import { useId, useRef, type KeyboardEvent, type ReactNode } from 'react'
import { motion } from 'motion/react'

export interface TabItem<T extends string = string> {
  value: T
  label: string
  icon?: ReactNode
  badge?: ReactNode
  disabled?: boolean
}

export interface TabsProps<T extends string = string> {
  items: TabItem<T>[]
  value: T
  onChange: (value: T) => void
  ariaLabel?: string
  className?: string
}

export function Tabs<T extends string = string>({
  items,
  value,
  onChange,
  ariaLabel = 'Tabs',
  className = '',
}: TabsProps<T>) {
  const layoutId = useId()
  const listRef = useRef<HTMLDivElement>(null)

  function onKeyDown(e: KeyboardEvent<HTMLButtonElement>, index: number) {
    const enabled = items.filter((item) => !item.disabled)
    if (!enabled.length) return

    let nextIndex = -1
    if (e.key === 'ArrowRight') nextIndex = (index + 1) % items.length
    else if (e.key === 'ArrowLeft') nextIndex = (index - 1 + items.length) % items.length
    else if (e.key === 'Home') nextIndex = 0
    else if (e.key === 'End') nextIndex = items.length - 1
    else return

    e.preventDefault()
    const step = e.key === 'ArrowLeft' || e.key === 'End' ? -1 : 1
    let probe = nextIndex
    for (let i = 0; i < items.length; i += 1) {
      if (!items[probe]?.disabled) break
      probe = (probe + step + items.length) % items.length
    }
    const target = items[probe]
    if (!target || target.disabled) return
    onChange(target.value)
    const buttons = listRef.current?.querySelectorAll<HTMLButtonElement>('[role="tab"]')
    buttons?.[probe]?.focus()
  }

  return (
    <div
      ref={listRef}
      className={['g-tabs', className].filter(Boolean).join(' ')}
      role="tablist"
      aria-label={ariaLabel}
    >
      {items.map((item, idx) => {
        const active = item.value === value
        return (
          <button
            key={item.value}
            type="button"
            role="tab"
            aria-selected={active}
            tabIndex={active ? 0 : -1}
            disabled={item.disabled}
            className={`g-tab${active ? ' is-active' : ''}`}
            onClick={() => onChange(item.value)}
            onKeyDown={(e) => onKeyDown(e, idx)}
          >
            {item.icon}
            <span>{item.label}</span>
            {item.badge}
            {active && (
              <motion.span
                layoutId={`tabs-underline-${layoutId}`}
                className="g-tab-underline"
                transition={{ type: 'spring', stiffness: 460, damping: 36 }}
              />
            )}
          </button>
        )
      })}
    </div>
  )
}
