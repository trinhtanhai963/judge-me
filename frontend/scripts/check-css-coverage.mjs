// Every class/id the rendered pages use must have a CSS rule somewhere —
// either in the compiled style.css or in the page's own inlined <style>.
// A token with no rule usually means markup was ported but its inline
// {% block media %} styles were left behind in the Django template.
//
// Usage: node scripts/check-css-coverage.mjs <rendered-html-dir>
import { readFileSync, readdirSync } from 'node:fs'
import { resolve, dirname } from 'node:path'
import { fileURLToPath } from 'node:url'

const here = dirname(fileURLToPath(import.meta.url))
const renderedDir = process.argv[2]
if (!renderedDir) {
  console.error('usage: check-css-coverage.mjs <rendered-html-dir>')
  process.exit(1)
}

const baseCss = readFileSync(resolve(here, '../public/static/style.css'), 'utf8')

/**
 * Tokens the ORIGINAL site also styles nowhere — they are semantic hooks for
 * its JavaScript, or leftovers. Verified with:
 *   grep -rn "<token>" vnoj/resources/*.scss
 * Keeping the port faithful means keeping them unstyled too.
 */
const NO_RULE_UPSTREAM = new Set([
  '.anon', '.poster', '#footer-content', '.screen', '.language', '.memory',
  '.p', '.ping', '.closed', '.lang-tl', '.lang-ml', '.pi-value',
  '.pass-req-link', '#go', '#random', '#show_types', '#id_username',
  '#id_password', '#judge-status', '#submission-activity-header',
  '#submission-activity-table', '#rating-clip',
  // Wrapper around .lang-limit rows; problem.scss styles the rows, not the box.
  '.problem-lang-limits',
  // nav-* are per-item hooks the MPTT navbar emits; only .active is styled.
  '.nav-home', '.nav-problems', '.nav-submit', '.nav-user', '.nav-contest',
  '.nav-about', '.nav-status', '.nav-github',
  // Contest upstream hooks (unstyled in original VNOJ SCSS)
  '#past-contests', '#cell_legend', '#filter-by-organization-button',
  '#ranking-container', '#show-personal-info-checkbox',
  '#show-virtual-participations-checkbox', '.contest-problems',
  // JS hooks on the submit form and the leave-contest button. Present in
  // contest-tabs.html:38 and problem/submit-form.html:35-54, with no rule in
  // the upstream SCSS either — media-js.html:3 binds .leaving-forever, and
  // submit-js.html replaces #language-select's contents at runtime.
  '.leaving-forever', '#file_select', '#id_problem', '#language-select',
  // Total AC footer row: upstream emits .total-ac with no rule either
  // (contest-ranking.js:501, nothing in contest.scss).
  '.total-ac',
])

/** Framework-generated, not part of the visual port. */
function isFrameworkToken(bare) {
  return (
    bare.startsWith('fa') ||
    bare.startsWith('router-link') ||
    bare.startsWith('__') ||
    bare === 'teleports' ||
    bare === 'isolate' ||
    bare === 'nuxt-ui-colors' ||
    /^(case|rate|activity|submission-\d|user-|\d)/.test(bare)
  )
}

let totalMissing = 0
for (const file of readdirSync(renderedDir).filter((f) => f.endsWith('.html')).sort()) {
  const html = readFileSync(resolve(renderedDir, file), 'utf8')
  if (!html.trim()) {
    console.log(`SKIP ${file} (rỗng)`)
    continue
  }
  // Nuxt inlines each page's <style> block into the served HTML.
  const pageCss = [...html.matchAll(/<style[^>]*>([\s\S]*?)<\/style>/g)].map((m) => m[1]).join('\n')
  const css = baseCss + pageCss

  const used = new Set()
  for (const m of html.matchAll(/class="([^"]*)"/g)) for (const t of m[1].split(/\s+/)) used.add('.' + t)
  for (const m of html.matchAll(/id="([^"]*)"/g)) for (const t of m[1].split(/\s+/)) used.add('#' + t)

  const missing = []
  for (const token of [...used].sort()) {
    const bare = token.slice(1)
    if (!bare || isFrameworkToken(bare) || NO_RULE_UPSTREAM.has(token)) continue
    if (!new RegExp(escapeRe(token) + '(?![\\w-])').test(css)) missing.push(token)
  }

  totalMissing += missing.length
  console.log(`${missing.length ? 'FAIL' : 'ok  '} ${file.padEnd(24)} ${missing.length ? 'thiếu rule: ' + missing.join(', ') : `${used.size} token`}`)
}

function escapeRe(s) {
  return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

console.log(`\n${totalMissing} token không có rule CSS`)
process.exit(totalMissing ? 1 : 0)
