import { useEffect, useState } from 'react'
import { Check, Copy } from 'lucide-react'

export interface CopyTextProps {
  value: string
  display?: string
  label?: string
  className?: string
}

export function CopyText({ value, display, label = 'value', className = '' }: CopyTextProps) {
  const [copied, setCopied] = useState(false)

  useEffect(() => {
    if (!copied) return
    const timer = window.setTimeout(() => setCopied(false), 1600)
    return () => window.clearTimeout(timer)
  }, [copied])

  async function copy() {
    try {
      await navigator.clipboard.writeText(value)
      setCopied(true)
    } catch {
      setCopied(false)
    }
  }

  return (
    <span className={['g-copy', className].filter(Boolean).join(' ')} title={value}>
      <span className="g-copy-text">{display ?? value}</span>
      <button
        type="button"
        className="g-copy-btn"
        aria-label={copied ? `Copied ${label}` : `Copy ${label}`}
        title={copied ? 'Copied' : `Copy ${label}`}
        onClick={(e) => {
          e.stopPropagation()
          void copy()
        }}
      >
        {copied ? <Check size={12} aria-hidden="true" /> : <Copy size={12} aria-hidden="true" />}
      </button>
    </span>
  )
}
