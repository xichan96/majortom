import { describe, expect, it } from 'vitest'
import { renderMarkdown } from './markdown'

describe('renderMarkdown', () => {
  it('escapes raw HTML in paragraphs', () => {
    const out = renderMarkdown('<img src=x onerror=alert(1)>')
    expect(out).not.toContain('<img')
    expect(out).toContain('&lt;img')
  })

  it('renders inline emphasis, code and links', () => {
    const out = renderMarkdown('**bold** _not_ *em* `a<b` ~~gone~~ [site](https://example.com)')
    expect(out).toContain('<strong>bold</strong>')
    expect(out).toContain('<em>em</em>')
    expect(out).toContain('<code>a&lt;b</code>')
    expect(out).toContain('<del>gone</del>')
    expect(out).toContain('href="https://example.com"')
    expect(out).toContain('rel="noopener noreferrer"')
  })

  it('does not turn javascript: links into anchors', () => {
    const out = renderMarkdown('[x](javascript:alert(1))')
    expect(out).not.toContain('href="javascript:')
  })

  it('escapes code fence contents and reports the language', () => {
    const out = renderMarkdown('```go\nx := "<tag>"\n```')
    expect(out).toContain('data-copy-code')
    expect(out).toContain('<span>go</span>')
    expect(out).toContain('&lt;tag&gt;')
  })

  it('closes an unterminated code fence at end of input', () => {
    const out = renderMarkdown('```\nplain')
    expect(out).toContain('<pre><code>plain</code></pre>')
  })

  it('clamps heading level to 4 and strips closing hashes', () => {
    expect(renderMarkdown('###### deep ######')).toBe('<h4>deep</h4>')
  })

  it('renders blockquotes, lists and hr', () => {
    expect(renderMarkdown('> a\n> b')).toBe('<blockquote>a<br>b</blockquote>')
    expect(renderMarkdown('- a\n- b')).toBe('<ul><li>a</li><li>b</li></ul>')
    expect(renderMarkdown('1. a\n2. b')).toBe('<ol><li>a</li><li>b</li></ol>')
    expect(renderMarkdown('---')).toBe('<hr>')
  })

  it('renders a pipe table only when a separator row follows', () => {
    const table = renderMarkdown('| a | b |\n| --- | --- |\n| 1 | 2 |')
    expect(table).toContain('<table class="md-table">')
    expect(table).toContain('<th>a</th>')
    expect(table).toContain('<td>2</td>')
    // A lone pipe line is a paragraph, not a table.
    expect(renderMarkdown('| a | b |')).toBe('<p>| a | b |</p>')
  })

  it('normalises CRLF input', () => {
    expect(renderMarkdown('a\r\nb')).toBe('<p>a<br>b</p>')
  })
})