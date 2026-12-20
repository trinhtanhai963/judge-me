<script setup lang="ts">
import { ratingClass, ratingName, ratingProgress } from '~/utils/rating'

/**
 * Port of vnoj/templates/user/rating.html — the little donut plus the number,
 * where the filled fraction is the user's progress through their tier.
 *
 * The <path> is clipped by #rating-clip, declared once in the layout, and
 * ranks.scss colours the circle and path via the rate-* class.
 */
const props = defineProps<{ rating: number | null }>()

const fill = computed(() => Number((ratingProgress(props.rating ?? 0) * 16).toFixed(2)))
const cls = computed(() => ratingClass(props.rating))
</script>

<template>
  <span class="rate-group" :title="ratingName(rating)">
    <svg class="rate-box" :class="cls" viewBox="0 0 16 16">
      <circle cx="8" cy="8" r="7"></circle>
      <path clip-path="url(#rating-clip)" :d="`M0 16v-${fill}h16 0v16z`"></path>
    </svg>
    <span class="rating" :class="cls">{{ rating }}</span>
  </span>
</template>
