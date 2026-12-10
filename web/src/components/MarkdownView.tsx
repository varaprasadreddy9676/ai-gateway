import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'

export interface MarkdownViewProps {
  markdown: string
  className?: string
}

export default function MarkdownView({ markdown, className = '' }: MarkdownViewProps) {
  return (
    <div className={['g-markdown', className].filter(Boolean).join(' ')}>
      <ReactMarkdown remarkPlugins={[remarkGfm]}>{markdown}</ReactMarkdown>
    </div>
  )
}
