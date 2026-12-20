// Self-check for utils/gravatar.ts. Run: node --experimental-strip-types
// scripts/check-gravatar.ts  (or `npm run check`)
//
// The vectors are RFC 1321 appendix A.5, plus the URL shape produced by
// vnoj/judge/jinja2/gravatar.py.
import assert from 'node:assert/strict'
import { md5, gravatar } from '../utils/gravatar.ts'

assert.equal(md5(''), 'd41d8cd98f00b204e9800998ecf8427e')
assert.equal(md5('a'), '0cc175b9c0f1b6a831c399e269772661')
assert.equal(md5('abc'), '900150983cd24fb0d6963f7d28e17f72')
assert.equal(md5('message digest'), 'f96b697d7cb7938d525a2f31aaf161d0')
assert.equal(md5('abcdefghijklmnopqrstuvwxyz'), 'c3fcd3d76192e4007dfb496cca67e13b')
assert.equal(
  md5('ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789'),
  'd174ab98d277d9f5a5611c2c9f419d9f',
)
assert.equal(
  md5('12345678901234567890123456789012345678901234567890123456789012345678901234567890'),
  '57edf4a22be3c955ac49da2e2107b67a',
)

// Multi-block input: 200 bytes crosses the 64-byte chunk boundary three times.
// Expected value from `crypto.createHash('md5')`.
assert.equal(md5('x'.repeat(200)), '30a83621ce5422fbdfdd539777458c78')

// Non-ASCII must hash as UTF-8, matching utf8bytes() on the Django side.
assert.equal(md5('café'), '07117fe4a1ebd544965dc19573183da2')

// Email is trimmed and lowercased before hashing, as in gravatar.py.
assert.equal(md5('user@example.com'), 'b58996c504c5638798eb6b511e6f49af')
assert.equal(
  gravatar('  User@Example.COM '),
  'https://www.gravatar.com/avatar/b58996c504c5638798eb6b511e6f49af?d=identicon&s=80',
)
assert.equal(gravatar('user@example.com', 32).endsWith('?d=identicon&s=32'), true)
assert.equal(gravatar(null), `https://www.gravatar.com/avatar/${md5('')}?d=identicon&s=80`)

console.log('gravatar: ok')
