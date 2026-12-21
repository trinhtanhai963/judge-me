// Self-check for utils/submission.ts. Run with:
//   node --experimental-strip-types scripts/check-submission.ts
//
// The memory expectations were produced by running the real Django filter
// (vnoj/judge/jinja2/filesize.py kbsimpleformat) over the same inputs, so a
// regression here means the port drifted from the original rendering.
import assert from 'node:assert/strict'
import {
  formatCompactMemory,
  formatCompactTime,
  formatMemory,
  formatTime,
  resultClass,
  resultCode,
  resultLabel,
} from '../utils/submission.ts'

// formatMemory displays memory in MiB with 2 decimal places ("X.XX MB").
assert.equal(formatMemory(0), '0.00 MB')
assert.equal(formatMemory(1), '0.00 MB')
assert.equal(formatMemory(512), '0.50 MB')
assert.equal(formatMemory(1024), '1.00 MB')
assert.equal(formatMemory(1536), '1.50 MB')
assert.equal(formatMemory(65536), '64.00 MB')
assert.equal(formatMemory(262144), '256.00 MB')
assert.equal(formatMemory(1048576), '1024.00 MB')
assert.equal(formatMemory(2097152), '2048.00 MB')
assert.equal(formatMemory(null), '—')

assert.equal(formatTime(0), '0.00s')
assert.equal(formatTime(1.005), '1.00s')
assert.equal(formatTime(2.5), '2.50s')
assert.equal(formatTime(null), '—')

assert.equal(formatCompactMemory(0), '0 MB')
assert.equal(formatCompactMemory(1536), '1.5 MB')
assert.equal(formatCompactMemory(65536), '64 MB')
assert.equal(formatCompactMemory(1048576), '1024 MB')
assert.equal(formatCompactMemory(null), '—')
assert.equal(formatCompactTime(0), '0s')
assert.equal(formatCompactTime(0.12), '0.12s')
assert.equal(formatCompactTime(1.5), '1.5s')
assert.equal(formatCompactTime(null), '—')

// Verdict codes double as CSS classes (status.scss).
assert.equal(resultClass('AC', 'D'), 'AC')
assert.equal(resultClass('WA', 'D'), 'WA')
assert.equal(resultClass(null, 'QU'), 'QU')
assert.equal(resultClass(null, 'G'), 'G')
// A scored-but-not-full AC uses the yellow ._AC, as in submission/row.html.
assert.equal(resultClass('AC', 'D', { points: 50, total: 100 }), '_AC')
assert.equal(resultClass('AC', 'D', { points: 100, total: 100 }), 'AC')
assert.equal(resultClass('AC', 'D', { points: null, total: 100 }), 'AC')

assert.equal(resultCode(null, 'QU'), 'QU')
assert.equal(resultCode('TLE', 'D'), 'TLE')
assert.equal(resultLabel('AC', 'D'), 'Kết quả đúng (AC)')
assert.equal(resultLabel(null, 'G'), 'Đang chấm')

console.log('submission: ok')
