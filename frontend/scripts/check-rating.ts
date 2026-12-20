// Self-check for utils/rating.ts. Run with:
//   node --experimental-strip-types scripts/check-rating.ts
//
// Boundaries matter: rating_level uses bisect_right, so a rating exactly on a
// threshold belongs to the *higher* tier. Getting this off by one would
// mis-colour every user sitting on a round number.
import assert from 'node:assert/strict'
import { ratingClass, ratingLevel, ratingName, ratingProgress } from '../utils/rating.ts'

assert.equal(ratingLevel(0), 0)
assert.equal(ratingLevel(1199), 0)
assert.equal(ratingLevel(1200), 1) // threshold belongs to the next tier
assert.equal(ratingLevel(1399), 1)
assert.equal(ratingLevel(1400), 2)
assert.equal(ratingLevel(1600), 3)
assert.equal(ratingLevel(1900), 4)
assert.equal(ratingLevel(2200), 5)
assert.equal(ratingLevel(2300), 6)
assert.equal(ratingLevel(2400), 7)
assert.equal(ratingLevel(2600), 8)
assert.equal(ratingLevel(2900), 9)
assert.equal(ratingLevel(4000), 9) // clamped at the top tier

assert.equal(ratingName(null), 'Unrated')
assert.equal(ratingName(1199), 'Newbie')
assert.equal(ratingName(1200), 'Pupil')
assert.equal(ratingName(2900), 'Legendary Grandmaster')

assert.equal(ratingClass(null), 'rate-none')
assert.equal(ratingClass(1500), 'rate-specialist')
assert.equal(ratingClass(2300), 'rate-international-master')
assert.equal(ratingClass(2950), 'rate-legendary-grandmaster')

assert.equal(ratingProgress(0), 0)
assert.equal(ratingProgress(600), 0.5)
assert.equal(ratingProgress(1300), 0.5) // halfway from 1200 to 1400
assert.equal(ratingProgress(3000), 1) // top tier saturates

console.log('rating: ok')
