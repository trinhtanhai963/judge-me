<script setup lang="ts">
import { ratingClass } from '~/utils/rating'

/**
 * Port of link_user() in vnoj/judge/jinja2/reference.py:145-165.
 *
 * The colour class sits on a wrapping <span>, not the anchor — ranks.scss
 * targets both `.rate-expert` and `.rate-expert a`, and
 * `.rate-legendary-grandmaster a::first-letter` only works with that nesting.
 * Staff and banned users take precedence over the rating colour, mirroring
 * Profile.css_class upstream.
 */
const props = defineProps<{
  username: string
  displayName?: string | null
  rating?: number | null
  isStaff?: boolean
  isAdmin?: boolean
  isBanned?: boolean
}>()

const cssClass = computed(() => {
  if (props.isBanned) return 'banned'
  if (props.isAdmin) return 'admin'
  if (props.isStaff) return 'staff'
  return ratingClass(props.rating ?? null)
})

const label = computed(() => props.displayName || props.username)
</script>

<template>
  <span :class="cssClass">
    <NuxtLink :to="`/user/${username}`" style="display: inline-block">{{ label }}</NuxtLink>
  </span>
</template>
