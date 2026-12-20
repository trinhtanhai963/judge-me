/**
 * Gravatar URLs, matching vnoj/judge/jinja2/gravatar.py.
 *
 * Gravatar keys avatars by MD5 of the lowercased, trimmed email. Web Crypto
 * only offers SHA family digests and Node's crypto is unavailable in the
 * browser bundle, so MD5 is implemented here — it is the one hash that keeps
 * the identicon fallback identical to the Django site's.
 *
 * MD5 is used purely as a lookup key, never for security.
 */

const S = [
  7, 12, 17, 22, 7, 12, 17, 22, 7, 12, 17, 22, 7, 12, 17, 22,
  5, 9, 14, 20, 5, 9, 14, 20, 5, 9, 14, 20, 5, 9, 14, 20,
  4, 11, 16, 23, 4, 11, 16, 23, 4, 11, 16, 23, 4, 11, 16, 23,
  6, 10, 15, 21, 6, 10, 15, 21, 6, 10, 15, 21, 6, 10, 15, 21,
]

// K[i] = floor(2^32 * abs(sin(i + 1)))
const K = Array.from({ length: 64 }, (_, i) => Math.floor(Math.abs(Math.sin(i + 1)) * 2 ** 32))

function rotl(x: number, c: number) {
  return (x << c) | (x >>> (32 - c))
}

export function md5(input: string): string {
  const bytes = new TextEncoder().encode(input)

  // Pad to a multiple of 64 bytes: 0x80, zeros, then the bit length as LE u64.
  const padded = new Uint8Array(((bytes.length + 8) >> 6 << 6) + 64)
  padded.set(bytes)
  padded[bytes.length] = 0x80
  const view = new DataView(padded.buffer)
  view.setUint32(padded.length - 8, bytes.length << 3, true)
  view.setUint32(padded.length - 4, Math.floor(bytes.length / 0x20000000), true)

  let a0 = 0x67452301
  let b0 = 0xefcdab89
  let c0 = 0x98badcfe
  let d0 = 0x10325476

  for (let chunk = 0; chunk < padded.length; chunk += 64) {
    const m = new Uint32Array(16)
    for (let i = 0; i < 16; i++) m[i] = view.getUint32(chunk + i * 4, true)

    let [a, b, c, d] = [a0, b0, c0, d0]
    for (let i = 0; i < 64; i++) {
      let f: number
      let g: number
      if (i < 16) {
        f = (b & c) | (~b & d)
        g = i
      } else if (i < 32) {
        f = (d & b) | (~d & c)
        g = (5 * i + 1) % 16
      } else if (i < 48) {
        f = b ^ c ^ d
        g = (3 * i + 5) % 16
      } else {
        f = c ^ (b | ~d)
        g = (7 * i) % 16
      }
      f = (f + a + K[i]! + m[g]!) | 0
      a = d
      d = c
      c = b
      b = (b + rotl(f, S[i]!)) | 0
    }
    a0 = (a0 + a) | 0
    b0 = (b0 + b) | 0
    c0 = (c0 + c) | 0
    d0 = (d0 + d) | 0
  }

  return [a0, b0, c0, d0]
    .map((w) => {
      let hex = ''
      for (let i = 0; i < 4; i++) hex += ((w >>> (i * 8)) & 0xff).toString(16).padStart(2, '0')
      return hex
    })
    .join('')
}

/** Same signature and query string as the Jinja helper. */
export function gravatar(email: string | null | undefined, size = 80): string {
  const hash = md5((email ?? '').trim().toLowerCase())
  return `https://www.gravatar.com/avatar/${hash}?d=identicon&s=${size}`
}
