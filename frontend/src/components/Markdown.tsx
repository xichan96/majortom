import { renderMarkdown } from '../markdown'

export function Markdown({ content }: { content: string }) {
  return <div className="md" dangerouslySetInnerHTML={{ __html: renderMarkdown(content) }} />
}
