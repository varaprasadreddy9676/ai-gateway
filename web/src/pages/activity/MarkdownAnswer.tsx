import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'

export interface MarkdownAnswerProps {
  markdown: string
}

export default function MarkdownAnswer({ markdown }: MarkdownAnswerProps) {
  return (
    <div className="g-markdown">
      <ReactMarkdown remarkPlugins={[remarkGfm]}>{markdown}</ReactMarkdown>
    </div>
  )
}
