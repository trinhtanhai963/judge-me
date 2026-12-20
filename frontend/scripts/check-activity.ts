// Self-check for utils/activity.ts. Run with:
//   node --experimental-strip-types scripts/check-activity.ts
//
// The level formula is relative to the user's busiest day, so a quiet user's
// single submission still shows as the darkest square — that is the upstream
// behaviour (user_profile.js:87-89) and the test pins it.
import assert from 'node:assert/strict'
import { buildActivityGrid } from '../utils/activity.ts'

// Fixed end date keeps the window deterministic. 2026-08-02 is a Sunday.
const end = new Date(2026, 7, 2)
assert.equal(end.getDay(), 0)

{
  const g = buildActivityGrid({}, end)
  assert.equal(g.total, 0)
  // 366 days inclusive (2026-08-03 .. 2027-08-02 spans no leap day, but the
  // window here is 2025-08-03 .. 2026-08-02).
  const cells = g.rows.flat().filter(Boolean).length
  assert.equal(cells, 365)
  assert.equal(g.rows.length, 7)
  // Every day is zero, so every level is zero.
  assert.ok(g.rows.flat().every((c) => !c || c.level === 0))
}

{
  // One busy day and one quiet day: the max defines the scale.
  const g = buildActivityGrid({ '2026-08-02': 10, '2026-08-01': 1, '2026-07-31': 5 }, end)
  assert.equal(g.total, 16)
  const byDate = new Map(g.rows.flat().filter(Boolean).map((c) => [c!.isoDate, c!]))
  assert.equal(byDate.get('2026-08-02')!.level, 4) // ceil(10/10*4)
  assert.equal(byDate.get('2026-08-01')!.level, 1) // ceil(1/10*4)
  assert.equal(byDate.get('2026-07-31')!.level, 2) // ceil(5/10*4)
}

{
  // A lone submission scales against itself, so it is the darkest shade.
  const g = buildActivityGrid({ '2026-08-02': 1 }, end)
  const cell = g.rows.flat().find((c) => c?.isoDate === '2026-08-02')
  assert.equal(cell!.level, 4)
}

{
  // rows[] is grouped by weekday, not chronologically, so the first cell of
  // row N is the earliest occurrence of that weekday in the window.
  // The window here starts 2025-08-03, itself a Sunday, so row 0 starts there
  // and nothing needs padding.
  const g = buildActivityGrid({}, end)
  assert.equal(g.rows[0]![0]!.isoDate, '2025-08-03')
  assert.equal(g.rows[0]![0]!.weekday, 0)

  // Shift the end to a Wednesday: the window then starts on a Wednesday, so
  // the Sun/Mon/Tue rows each begin with one blank cell.
  const wed = new Date(2026, 7, 5)
  assert.equal(wed.getDay(), 3)
  const g2 = buildActivityGrid({}, wed)
  for (let w = 0; w < 3; w++) assert.equal(g2.rows[w]![0], null)
  assert.equal(g2.rows[3]![0]!.isoDate, '2025-08-06')
  assert.equal(g2.rows[3]![0]!.weekday, 3)
}

// Dates are local, not UTC — a UTC-based implementation would report the
// previous day for positive offsets like Asia/Ho_Chi_Minh.
{
  const g = buildActivityGrid({ '2026-08-02': 3 }, end)
  const cell = g.rows.flat().find((c) => c?.isoDate === '2026-08-02')
  assert.equal(cell!.activity, 3)
  assert.equal(cell!.dayNum, 365) // the last day of the window
}

console.log('activity: ok')
