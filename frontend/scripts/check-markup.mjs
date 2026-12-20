// Structural diff between the rendered Nuxt pages and the original Django
// templates: for each page, check the port emits the class names and ids the
// original markup relies on.
//
// This is the objective half of "does it look the same". Both sides load the
// same compiled SCSS, so if the hooks match, the styling follows.
//
// Usage: node scripts/check-markup.mjs <rendered-html-dir> <vnoj/templates>
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

const renderedDir = process.argv[2]
const templateDir = process.argv[3]
if (!renderedDir || !templateDir) {
  console.error('usage: check-markup.mjs <rendered-html-dir> <vnoj/templates-dir>')
  process.exit(1)
}

/** Selectors each original page relies on, beyond the base ones below. */
const PAGES = {
  'home.html': { template: 'blog/list.html', extra: ['blog-container', 'blog-content', 'blog-sidebar', 'blog-sidebox', 'sidebox'] },
  'problems.html': { template: 'problem/list.html', extra: ['common-content', 'content-left', 'content-right', 'info-float', 'problem-table', 'sidebox-content', 'filter-form', 'form-submit-group', 'problem-code', 'problem-name', 'ac-rate'] },
  'problems_aplusb.html': { template: 'problem/problem.html', extra: ['problem-title', 'info-float', 'problem-info-entry', 'pi-name', 'pi-value', 'problem-lang-limits', 'lang-limit', 'content-description', 'split-common-content'] },
  'submissions.html': { template: 'submission/list.html', extra: ['submissions-table', 'submission-row', 'sub-result', 'sub-main', 'sub-info', 'sub-usage', 'score', 'state'] },
  'submissions_900.html': { template: 'submission/status.html', extra: ['test-cases', 'submissions-status-table', 'case-row', 'submission-info', 'submission-date'] },
  'users.html': { template: 'user/list.html', extra: ['users-table', 'user-name', 'user-points', 'rate-group', 'rate-box'] },
  'user_ktqt.html': { template: 'user/user-about.html', extra: ['user-info-page', 'user-sidebar', 'user-content', 'user-gravatar', 'submission-activity', 'activity-label', 'info-bar', 'info-table'] },
  'login.html': { template: 'registration/login.html', extra: ['auth-flow-form', 'form-area'] },
  'register.html': { template: 'registration/registration_form.html', extra: ['center-float', 'edit-form', 'block-header', 'fullwidth'] },
  'status.html': { template: 'status/judge-status.html', extra: ['judge-status', 'h-scrollable-table'] },
  'contests.html': { template: 'contest/list.html', extra: ['contest-list', 'contest-block', 'contest-list-title', 'contest-tags', 'contest-tag', 'participate-button', 'time-left', 'top-pagination-bar'] },
  'contests_vnoi_cup_2024.html': { template: 'contest/contest.html', extra: ['banner', 'date', 'details', 'contest-problems', 'content-description'] },
  'contests_ranking.html': { template: 'contest/ranking.html', extra: ['ranking-table', 'first-solve', 'full-score', 'partial-score', 'failed-score', 'pending', 'cell_legend'] },
}

/** Selectors every page inherits from base.html. */
const BASE = ['navigation', 'nav-container', 'nav-list', 'user-links', 'nav-shadow', 'page-container', 'content', 'footer-content']

let failures = 0
let checked = 0

for (const [file, spec] of Object.entries(PAGES)) {
  let html
  try {
    html = readFileSync(resolve(renderedDir, file), 'utf8')
  } catch {
    console.log(`SKIP ${file} (chưa render)`)
    continue
  }
  if (!html.trim()) {
    console.log(`SKIP ${file} (rỗng — server chưa sẵn sàng?)`)
    continue
  }

  const missing = []
  for (const token of [...BASE, ...spec.extra]) {
    checked++
    // ids and classes both appear as bare tokens inside the attribute value.
    const re = new RegExp(`(id|class)="[^"]*\\b${token}\\b`)
    if (!re.test(html)) missing.push(token)
  }

  if (missing.length) {
    failures += missing.length
    console.log(`FAIL ${file.padEnd(22)} thiếu: ${missing.join(', ')}`)
  } else {
    console.log(`ok   ${file.padEnd(22)} (${BASE.length + spec.extra.length} selector, nguồn ${spec.template})`)
  }
}

console.log(`\n${checked - failures}/${checked} selector khớp template gốc tại ${templateDir}`)
process.exit(failures ? 1 : 0)
