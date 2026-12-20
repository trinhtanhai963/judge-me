import MarkdownIt from 'markdown-it'

/**
 * Statement renderer, matching the pipeline in
 * vnoj/judge/jinja2/markdown/__init__.py:91-125.
 *
 * The Django site runs markdown2 with extras
 * `latex, spoiler, fenced-code-blocks, cuddled-lists, tables, strike`,
 * then post-processes the HTML with add_table_class() and inc_header(+2).
 * Existing statements were authored against that behaviour, so the port has to
 * reproduce all three: tables get `class="table"`, headings shift down two
 * levels (an authored `# Input` becomes `<h3>`), and `>!` blockquotes become
 * click-to-reveal spoilers styled by base-description.scss.
 *
 * Math is deliberately left alone: `$...$` and `$$...$$` pass through untouched
 * and MathJax typesets them client-side, as in vnoj/templates/mathjax-load.html.
 */
function createMarkdownRenderer(allowHtml: boolean): MarkdownIt {
  const md = new MarkdownIt({
    html: allowHtml,
    linkify: true,
    breaks: false,
    typographer: false,
  })

  // markdown2's `spoiler` extra: a blockquote whose content starts with "!".
  // common.js:322 toggles .is-visible on click; the CSS handles the rest.
  md.core.ruler.push('vnoj_spoiler', (state) => {
    const tokens = state.tokens
    for (let i = 0; i < tokens.length; i++) {
      if (tokens[i]!.type !== 'blockquote_open') continue
      // First inline token inside the quote decides whether it is a spoiler.
      for (let j = i + 1; j < tokens.length; j++) {
        const t = tokens[j]!
        if (t.type === 'blockquote_close') break
        if (t.type !== 'inline') continue
        if (t.content.startsWith('!')) {
          tokens[i]!.attrJoin('class', 'spoiler')
          t.content = t.content.slice(1).trimStart()
          if (t.children?.length && t.children[0]!.type === 'text') {
            t.children[0]!.content = t.children[0]!.content.replace(/^!\s*/, '')
          }
        }
        break
      }
    }
  })

  // add_table_class(): every table carries class="table".
  const defaultTable = md.renderer.rules.table_open
  md.renderer.rules.table_open = (tokens, idx, opts, env, self) => {
    tokens[idx]!.attrJoin('class', 'table')
    return defaultTable ? defaultTable(tokens, idx, opts, env, self) : self.renderToken(tokens, idx, opts)
  }

  // inc_header(result, 2): h1 becomes h3, h2 becomes h4, and so on, so statement
  // headings sit below the page's own <h2> title.
  md.core.ruler.push('vnoj_inc_header', (state) => {
    for (const token of state.tokens) {
      if (token.type !== 'heading_open' && token.type !== 'heading_close') continue
      const level = Number(token.tag.slice(1))
      if (Number.isFinite(level)) token.tag = `h${level + 2}`
    }
  })

  return md
}

const mdSafe = createMarkdownRenderer(false)
const mdFull = createMarkdownRenderer(true)

export function renderMarkdown(source: string, fullMarkup = false): string {
  return (fullMarkup ? mdFull : mdSafe).render(source)
}
