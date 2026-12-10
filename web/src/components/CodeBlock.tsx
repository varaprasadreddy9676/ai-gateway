import { useEffect, useState } from 'react'
import { Check, Copy } from 'lucide-react'
import { Button } from './Button'

export interface CodeTab {
  id: string
  label: string
  code: string
}

export interface CodeBlockProps {
  code?: string
  tabs?: CodeTab[]
  label?: string
  className?: string
}

export function CodeBlock({ code = '', tabs, label, className = '' }: CodeBlockProps) {
  const [activeTab, setActiveTab] = useState<string>(tabs?.[0]?.id ?? '')
  const [copied, setCopied] = useState(false)

  const currentTab = tabs?.find((t) => t.id === activeTab) ?? tabs?.[0]
  const content = currentTab ? currentTab.code : code

  useEffect(() => {
    if (!copied) return
    const timer = window.setTimeout(() => setCopied(false), 1800)
    return () => window.clearTimeout(timer)
  }, [copied])

  async function handleCopy() {
    try {
      await navigator.clipboard.writeText(content)
      setCopied(true)
    } catch {
      setCopied(false)
    }
  }

  return (
    <div className={['g-code', className].filter(Boolean).join(' ')}>
      <div className="g-code-head">
        {tabs && tabs.length > 0 ? (
          <div className="g-code-tabs" role="tablist" aria-label={label ?? 'Code language'}>
            {tabs.map((tab) => {
              const active = tab.id === (currentTab?.id ?? '')
              return (
                <button
                  key={tab.id}
                  type="button"
                  role="tab"
                  aria-selected={active}
                  className={`g-code-tab${active ? ' is-active' : ''}`}
                  onClick={() => setActiveTab(tab.id)}
                >
                  {tab.label}
                </button>
              )
            })}
          </div>
        ) : (
          <span className="g-field-hint">{label ?? 'Snippet'}</span>
        )}
        <Button
          size="sm"
          variant="ghost"
          icon={copied ? <Check size={13} /> : <Copy size={13} />}
          onClick={() => void handleCopy()}
          aria-label={copied ? 'Copied' : `Copy ${label ?? 'code'}`}
        >
          {copied ? 'Copied' : 'Copy'}
        </Button>
      </div>
      <pre className="g-code-pre">
        <code>{content}</code>
      </pre>
    </div>
  )
}
