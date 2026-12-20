/**
 * Submission activity grid, ported from
 * vnoj/resources/user_profile.js:31-110.
 *
 * Two details drive the look and are easy to get wrong: the intensity level is
 * relative to the user's own busiest day (`ceil(activity / max * 4)`), not to
 * fixed thresholds, and the grid is laid out as seven weekday rows with blank
 * cells padding the first partial week.
 */
export interface ActivityCell {
  date: Date
  isoDate: string
  weekday: number
  dayNum: number
  activity: number
  /** 0-4, matching the activity-N classes in users.scss. */
  level: number
}

export interface ActivityGrid {
  /** rows[weekday] — blanks are null, as in the `activity-blank` cells. */
  rows: (ActivityCell | null)[][]
  total: number
}

function isoDate(d: Date): string {
  // Local date, not UTC: toISOString() would shift the day for anyone east of
  // Greenwich, which is everyone this site serves.
  const m = `${d.getMonth() + 1}`.padStart(2, '0')
  const day = `${d.getDate()}`.padStart(2, '0')
  return `${d.getFullYear()}-${m}-${day}`
}

/**
 * @param counts  submissions per ISO date
 * @param endDay  last day shown; the window is the preceding 12 months
 */
export function buildActivityGrid(counts: Record<string, number>, endDay = new Date()): ActivityGrid {
  const end = new Date(endDay.getFullYear(), endDay.getMonth(), endDay.getDate())
  const start = new Date(end.getFullYear() - 1, end.getMonth(), end.getDate() + 1)

  const days: ActivityCell[] = []
  let total = 0
  let dayNum = 1
  for (const d = new Date(start); d <= end; d.setDate(d.getDate() + 1), dayNum++) {
    const iso = isoDate(d)
    const activity = counts[iso] ?? 0
    total += activity
    days.push({ date: new Date(d), isoDate: iso, weekday: d.getDay(), dayNum, activity, level: 0 })
  }

  const max = Math.max(1, ...days.map((d) => d.activity))
  for (const d of days) d.level = Math.ceil((d.activity / max) * 4)

  const rows: (ActivityCell | null)[][] = Array.from({ length: 7 }, () => [])
  // Pad the first column so day one lands on its real weekday row.
  for (let w = 0; w < (days[0]?.weekday ?? 0); w++) rows[w]!.push(null)
  for (const d of days) rows[d.weekday]!.push(d)

  return { rows, total }
}
