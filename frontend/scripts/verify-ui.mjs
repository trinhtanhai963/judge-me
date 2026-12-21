#!/usr/bin/env node
// End-to-end visual acceptance without a database: build, serve against the
// mock API, snapshot every page, then run the markup and CSS-coverage checks.
//
// Usage: node scripts/verify-ui.mjs [--skip-build]
import { execFileSync, spawn } from 'node:child_process'
import { mkdirSync, rmSync, writeFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const here = dirname(fileURLToPath(import.meta.url))
const root = resolve(here, '..')
const outDir = resolve(root, '.verify')
const PORT = 3199
const API_PORT = 8080

const PATHS = [
  ['', 'home'],
  ['problems', 'problems'],
  ['problems/aplusb', 'problems_aplusb'],
  ['submissions', 'submissions'],
  ['submissions/900', 'submissions_900'],
  ['users', 'users'],
  ['user/ktqt', 'user_ktqt'],
  ['login', 'login'],
  ['register', 'register'],
  ['status', 'status'],
  ['contests', 'contests'],
  ['contests/vnoi-cup-2024', 'contests_vnoi_cup_2024'],
  ['contests/vnoi-cup-2024/ranking', 'contests_ranking'],
  ['organizations', 'organizations'],
  ['organization/vnoi', 'organization_vnoi'],
]

// The anonymous snapshot above never renders the logged-in branches, which is
// exactly where the contest join/leave and submit-attribution bugs lived. So
// render the same pages a second time as a user sitting in a contest and assert
// on what must and must not appear.
//
// `must` and `mustNot` are matched against the raw HTML — keep them to strings
// the templates really emit.
const AUTH_PATHS = [
  {
    path: 'contests/vnoi-cup-2024',
    name: 'auth_contest_detail',
    // Sitting in the contest ⇒ Leave, plus the Submit tab appears.
    must: ['Rời kỳ thi', '/contests/vnoi-cup-2024/submit'],
    mustNot: ['Tham gia kỳ thi', 'Thi ảo'],
  },
  {
    path: 'contests/vnoi-cup-2024/submit',
    name: 'auth_contest_submit',
    must: ['id="id_problem"', 'id="problem_submit"'],
    // in-contest ⇒ no "your submission will not count" warning.
    mustNot: ['bài nộp sẽ được tính như bài nộp thường'],
  },
  {
    path: 'problems/aplusb',
    name: 'auth_problem_detail',
    must: ['class="problem-tabs"', 'id="tab-submit"', 'id="problem_submit"', 'Báo lỗi đề bài', '/contests/vnoi-cup-2024/submit?problem=aplusb'],
    mustNot: ['id="comments"', 'id="tab-comments"', '/problems/aplusb/editorial'],
  },
  {
    path: 'problems/aplusb/submit',
    name: 'auth_problem_submit',
    // aplusb IS in the contest, so submitting from the plain problem page must
    // say the submission counts towards it.
    must: ['sẽ được tính vào bảng điểm kỳ thi'],
    mustNot: ['không thuộc kỳ thi'],
  },
  {
    path: 'submissions?contest=vnoi-cup-2024',
    name: 'auth_submissions_contest',
    must: ['Chỉ hiện bài nộp trong kỳ thi', 'Xem tất cả bài nộp'],
    mustNot: [],
  },
  {
    path: '',
    name: 'auth_home_banner',
    // The #contest-info banner is global (base.html:377) — it must render on
    // any page while the user is in a contest.
    must: ['id="contest-info"', 'Xem bảng xếp hạng'],
    mustNot: [],
  },
]

const run = (cmd, args, opts = {}) =>
  execFileSync(cmd, args, { cwd: root, stdio: 'inherit', shell: true, ...opts })

const npxCmd = process.platform === 'win32' ? 'npx.cmd' : 'npx'

if (!process.argv.includes('--skip-build')) {
  console.log('→ build')
  run(npxCmd, ['nuxi', 'build'])
}

console.log('→ khởi động mock API + server')

let children = []
const cleanup = () => {
  children.forEach((c) => c.kill())
  children = []
}
process.on('exit', cleanup)
process.on('SIGINT', () => { cleanup(); process.exit(130) })

/** Boot the mock API and the SSR server with a given auth state. */
function startServers(mockAuth) {
  children = [
    spawn(process.execPath, [resolve(here, 'mock-api.mjs')], {
      cwd: root,
      stdio: 'ignore',
      env: { ...process.env, MOCK_AUTH: mockAuth },
    }),
    spawn(process.execPath, [resolve(root, '.output/server/index.mjs')], {
      cwd: root,
      stdio: 'ignore',
      env: { ...process.env, PORT: String(PORT), MOCK_AUTH: mockAuth },
    }),
  ]
}

startServers('out')

/** Poll until the SSR server answers, rather than sleeping a fixed time. */
async function waitReady(url, timeoutMs = 30_000) {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    try {
      const r = await fetch(url)
      if (r.ok) return
    } catch {
      // not up yet
    }
    await new Promise((r) => setTimeout(r, 400))
  }
  throw new Error(`server không phản hồi sau ${timeoutMs}ms: ${url}`)
}

await waitReady(`http://localhost:${API_PORT}/api/v1/problems`)
await waitReady(`http://localhost:${PORT}/`)

console.log('→ snapshot trang')
rmSync(outDir, { recursive: true, force: true })
mkdirSync(outDir, { recursive: true })
let failed = 0
for (const [path, name] of PATHS) {
  const res = await fetch(`http://localhost:${PORT}/${path}`)
  const html = await res.text()
  if (!res.ok || !html.trim()) {
    console.log(`  FAIL /${path} → HTTP ${res.status}, ${html.length} byte`)
    failed++
  }
  writeFileSync(resolve(outDir, `${name}.html`), html)
}
cleanup()
if (failed) {
  console.error(`\n${failed} trang không render được`)
  process.exit(1)
}

console.log('\n→ snapshot nhánh đăng nhập (đang trong kỳ thi)')
startServers('in-contest')
await waitReady(`http://localhost:${API_PORT}/api/v1/problems`)
await waitReady(`http://localhost:${PORT}/`)

let authFailed = 0
for (const { path, name, must, mustNot } of AUTH_PATHS) {
  const res = await fetch(`http://localhost:${PORT}/${path}`)
  const html = await res.text()
  writeFileSync(resolve(outDir, `${name}.html`), html)

  if (!res.ok || !html.trim()) {
    console.log(`  FAIL /${path} → HTTP ${res.status}, ${html.length} byte`)
    authFailed++
    continue
  }

  const missing = must.filter((s) => !html.includes(s))
  const present = mustNot.filter((s) => html.includes(s))
  if (missing.length || present.length) {
    console.log(`  FAIL /${path}`)
    missing.forEach((s) => console.log(`    thiếu: ${s}`))
    present.forEach((s) => console.log(`    không được có: ${s}`))
    authFailed++
  } else {
    console.log(`  ok   /${path}  (${must.length} phải có, ${mustNot.length} phải không có)`)
  }
}
cleanup()
if (authFailed) {
  console.error(`\n${authFailed} trang sai ở nhánh đăng nhập`)
  process.exit(1)
}

const runNode = (args) => execFileSync(process.execPath, args, { cwd: root, stdio: 'inherit' })

console.log('\n→ so cấu trúc với template Django')
runNode([resolve(here, 'check-markup.mjs'), outDir, resolve(root, '../vnoj/templates')])

console.log('\n→ kiểm tra mọi class/id đều có rule CSS')
runNode([resolve(here, 'check-css-coverage.mjs'), outDir])

console.log(`\nHTML đã lưu tại ${outDir}`)
