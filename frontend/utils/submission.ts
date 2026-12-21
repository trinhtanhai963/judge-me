import type { SubmissionResult, SubmissionStatus } from '~/types/api'

/** Human labels, from vnoj/judge/models/submission.py:21-70 and django.po. */
const RESULT_LABELS: Record<string, string> = {
  AC: 'Kết quả đúng (AC)',
  PAC: 'Kết quả đúng một phần (PAC)',
  WA: 'Kết quả sai (WA)',
  TLE: 'Quá thời gian (TLE)',
  MLE: 'Bộ nhớ quá giới hạn (MLE)',
  OLE: 'Output quá giới hạn (OLE)',
  IR: 'Trả về không hợp lệ (IR)',
  RTE: 'Lỗi Runtime (RE)',
  CE: 'Biên dịch gặp lỗi (CE)',
  IE: 'Lỗi máy chấm (IE)',
  SC: 'Bị hủy (SC)',
  AB: 'Bị hủy (AB)',
}

const STATUS_LABELS: Record<SubmissionStatus, string> = {
  QU: 'Đang chờ',
  P: 'Đang xử lý',
  G: 'Đang chấm',
  D: 'Đã xong',
  CE: 'Biên dịch gặp lỗi (CE)',
  IE: 'Lỗi máy chấm (IE)',
  AB: 'Bị hủy (AB)',
}

export function resultLabel(result: SubmissionResult | null, status: SubmissionStatus): string {
  if (result) return RESULT_LABELS[result] ?? result
  return STATUS_LABELS[status] ?? status
}

export function resultCode(result: SubmissionResult | null, status: SubmissionStatus): string {
  return result ?? status
}

/**
 * CSS class for a verdict cell.
 *
 * The classes are the verdict codes themselves — status.scss declares .AC,
 * .WA, .TLE and so on, plus the special `_AC` used for a partially scored
 * accepted submission (vnoj/templates/submission/row.html). Returning the raw
 * code keeps the port's colours identical without a mapping table.
 */
export function resultClass(
  result: SubmissionResult | null,
  status: SubmissionStatus,
  opts: { points?: number | null; total?: number | null } = {},
): string {
  const code = result ?? status
  if (code === 'AC' && opts.points != null && opts.total != null && opts.points < opts.total) {
    return '_AC'
  }
  return code
}

/** QU/P/G mean the judge is still working, so the UI should keep listening. */
export function isInProgress(status: SubmissionStatus): boolean {
  return status === 'QU' || status === 'P' || status === 'G'
}

/** Two decimals plus a unit, matching `{{ submission.time }}s` in row.html. */
export function formatTime(seconds: number | null): string {
  if (seconds === null) return '—'
  return `${seconds.toFixed(2)}s`
}

/** Two decimals max with trailing zeros stripped (e.g. `1.50s` -> `1.5s`). */
export function formatCompactTime(seconds: number | null): string {
  if (seconds === null) return '—'
  return `${Number(seconds.toFixed(2))}s`
}

/**
 * Format memory with 2 decimal places and 'MB' unit.
 */
export function formatMemory(kb: number | null): string {
  if (kb === null) return '—'
  const mb = kb / 1024
  return `${mb.toFixed(2)} MB`
}

/** Format memory in MiB with up to 2 decimals, stripping trailing zeros. */
export function formatCompactMemory(kb: number | null): string {
  if (kb === null) return '—'
  const mb = kb / 1024
  return `${Number(mb.toFixed(2))} MB`
}

/**
 * Exact time format as requested: hh:mm:ss am/pm, DD/MM/YYYY
 */
export function formatExactDate(iso: string | null): string {
  if (!iso) return '—'
  const date = new Date(iso)
  
  const timeStr = date.toLocaleTimeString('en-US', {
    hour: 'numeric',
    minute: '2-digit',
    second: '2-digit',
    hour12: true
  }).toLowerCase()
  
  const dateStr = date.toLocaleDateString('en-GB', {
    day: '2-digit',
    month: '2-digit',
    year: 'numeric'
  })
  
  return `${timeStr}, ${dateStr}`
}
