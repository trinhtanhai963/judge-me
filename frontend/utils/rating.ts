/**
 * Rating tiers, ported from vnoj/judge/ratings.py:191-206.
 *
 * The class names are the ones ranks.scss styles, so they are emitted verbatim
 * rather than mapped to something else — `rate-international-master` and
 * `rate-master` share a colour but are distinct classes upstream, and
 * `rate-legendary-grandmaster` additionally recolours its first letter.
 */
const RATING_VALUES = [1200, 1400, 1600, 1900, 2200, 2300, 2400, 2600, 2900]

const RATING_LEVELS = [
  'Newbie',
  'Pupil',
  'Specialist',
  'Expert',
  'Candidate Master',
  'Master',
  'International Master',
  'Grandmaster',
  'International Grandmaster',
  'Legendary Grandmaster',
] as const

const RATING_CLASS = [
  'rate-newbie',
  'rate-pupil',
  'rate-specialist',
  'rate-expert',
  'rate-candidate-master',
  'rate-master',
  'rate-international-master',
  'rate-grandmaster',
  'rate-international-grandmaster',
  'rate-legendary-grandmaster',
] as const

/** bisect_right over RATING_VALUES, matching Python's bisect. */
export function ratingLevel(rating: number): number {
  let lo = 0
  let hi = RATING_VALUES.length
  while (lo < hi) {
    const mid = (lo + hi) >> 1
    if (rating < RATING_VALUES[mid]!) hi = mid
    else lo = mid + 1
  }
  return lo
}

export function ratingName(rating: number | null): string {
  if (rating === null) return 'Unrated'
  return RATING_LEVELS[ratingLevel(rating)]!
}

export function ratingClass(rating: number | null): string {
  if (rating === null) return 'rate-none'
  return RATING_CLASS[ratingLevel(rating)]!
}

/** Fraction of the way through the current tier; 1.0 at the top tier. */
export function ratingProgress(rating: number): number {
  const level = ratingLevel(rating)
  if (level === RATING_VALUES.length) return 1
  const prev = level === 0 ? 0 : RATING_VALUES[level - 1]!
  const next = RATING_VALUES[level]!
  return (rating - prev) / (next - prev)
}

export function ratingTier(rating: number | null) {
  return { name: ratingName(rating), class: ratingClass(rating) }
}
