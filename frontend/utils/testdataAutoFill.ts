export interface AutoPairedTestCase {
  type: 'C'
  input_file: string
  output_file: string
  points: number
  is_pretest: boolean
}

export type AutoPairResult =
  | { ok: true; format: string; cases: AutoPairedTestCase[] }
  | { ok: false; error: string }

const EOCD_SIG = 0x06054b50
const CD_HEADER_SIG = 0x02014b50

/**
 * Reads file paths from a ZIP archive's Central Directory without inflating
 * payloads (pure browser APIs, zero external dependencies).
 */
export async function readZipFileNames(file: File): Promise<string[]> {
  const size = file.size
  const tailLen = Math.min(size, 65557)
  const tailBuf = await file.slice(size - tailLen, size).arrayBuffer()
  const tail = new DataView(tailBuf)

  let eocdOffset = -1
  for (let i = tailLen - 22; i >= 0; i--) {
    if (tail.getUint32(i, true) === EOCD_SIG) {
      eocdOffset = i
      break
    }
  }
  if (eocdOffset < 0) {
    throw new Error('File không phải định dạng ZIP hợp lệ.')
  }

  const cdSize = tail.getUint32(eocdOffset + 12, true)
  const cdOffset = tail.getUint32(eocdOffset + 16, true)
  const cdEnd = cdOffset + cdSize
  if (cdEnd > size || cdOffset > size) {
    throw new Error('Cấu trúc ZIP không hợp lệ (ZIP64 chưa được hỗ trợ xem trước).')
  }

  const cdBuf = await file.slice(cdOffset, cdEnd).arrayBuffer()
  const cd = new DataView(cdBuf)
  const cdBytes = new Uint8Array(cdBuf)
  const decoder = new TextDecoder('utf-8')

  const names: string[] = []
  let pos = 0
  while (pos + 46 <= cdBytes.length) {
    if (cd.getUint32(pos, true) !== CD_HEADER_SIG) break
    const nameLen = cd.getUint16(pos + 28, true)
    const extraLen = cd.getUint16(pos + 30, true)
    const commentLen = cd.getUint16(pos + 32, true)
    const nameStart = pos + 46
    const nameEnd = nameStart + nameLen
    if (nameEnd > cdBytes.length) break

    const raw = decoder.decode(cdBytes.subarray(nameStart, nameEnd)).replace(/\\/g, '/').replace(/^\/+/, '')
    pos = nameEnd + extraLen + commentLen

    if (!raw || raw.endsWith('/')) continue
    if (raw.startsWith('__MACOSX/') || raw.split('/').includes('.DS_Store')) continue
    names.push(raw)
  }

  return names
}

/**
 * Mirrors VNOJ's fill_testcases() detection for Themis, CMS, and Polygon naming.
 */
export function autoPairTestCases(fileNames: string[], maxCases = 500): AutoPairResult {
  const formats = ['Themis', 'CMS', 'Polygon']
  const inPatterns = [
    /^(.+\.inp|.+\.in|inp|in)$/,
    /^input\.(.+\d+)$/,
    /^(.+\d+)$/,
  ]
  const outPatterns = [
    /^(.+\.out|.+\.ok|.+\.ans|out|ok|ans)$/,
    /^output\.(.+\d+)$/,
    /^(.+\d+\.a)$/,
  ]

  const inFiles: string[] = []
  const outFiles: string[] = []
  let detectedType = -1

  for (const fullPath of fileNames) {
    const normalized = fullPath.replace(/\\/g, '/')
    const lastSlash = normalized.lastIndexOf('/')
    const baseName = normalized.slice(lastSlash + 1).toLowerCase()
    if (!baseName) continue

    for (let type = 0; type < 3; type++) {
      if (inPatterns[type]!.test(baseName)) {
        if (detectedType !== -1 && detectedType !== type) {
          return { ok: false, error: 'Các file không cùng một định dạng (Themis / CMS / Polygon).' }
        }
        detectedType = type
        inFiles.push(normalized)
        break
      }
      if (outPatterns[type]!.test(baseName)) {
        if (detectedType !== -1 && detectedType !== type) {
          return { ok: false, error: 'Các file không cùng một định dạng (Themis / CMS / Polygon).' }
        }
        detectedType = type
        outFiles.push(normalized)
        break
      }
    }
  }

  if (!inFiles.length) {
    return { ok: false, error: 'Không tìm thấy cặp file input/output theo định dạng Themis, CMS hoặc Polygon.' }
  }
  if (inFiles.length !== outFiles.length) {
    return {
      ok: false,
      error: `Số lượng file input (${inFiles.length}) không khớp với số lượng file output (${outFiles.length}).`,
    }
  }

  const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' })
  inFiles.sort(collator.compare)
  outFiles.sort(collator.compare)

  const count = Math.min(inFiles.length, maxCases)
  const cases: AutoPairedTestCase[] = []
  for (let i = 0; i < count; i++) {
    cases.push({
      type: 'C',
      input_file: inFiles[i]!,
      output_file: outFiles[i]!,
      points: 1,
      is_pretest: false,
    })
  }

  return { ok: true, format: formats[detectedType] || 'Themis', cases }
}

/**
 * Mirrors VNOJ's companion file auto-fill when picking an input or output file.
 */
export function guessCompanionFile(path: string, target: 'input' | 'output', availableFiles: string[]): string | null {
  if (!path) return null
  const candidate = target === 'output'
    ? path.replace(/in(?!.*?in)/i, 'out')
    : path.replace(/out(?!.*?out)/i, 'in')
  if (candidate !== path && availableFiles.includes(candidate)) {
    return candidate
  }
  return null
}
