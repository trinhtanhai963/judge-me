<script setup lang="ts">
// Port of the #contest-info banner in vnoj/templates/base.html:377-397.
// base.scss:248 styles it as a fixed, draggable box — the ids are load-bearing,
// so keep #contest-info and #contest-time-remaining.
const { current: contest, isVirtual } = useContestState()

const now = ref(Date.now())
const mountedAt = Date.now()
let timer: ReturnType<typeof setInterval> | undefined

onMounted(() => {
  timer = setInterval(() => { now.value = Date.now() }, 1000)
})
onBeforeUnmount(() => {
  if (timer) clearInterval(timer)
})

// The server already applied the participation timing rules (personal time
// limit, virtual window) and sent seconds_remaining; count down locally from
// that rather than re-deriving the window here.
const secondsRemaining = computed(() => {
  if (!contest.value) return 0
  const elapsed = Math.floor((now.value - mountedAt) / 1000)
  return Math.max(0, (contest.value.seconds_remaining ?? 0) - elapsed)
})

/** `H:MM:SS`, matching the `timedelta("localized")` output upstream. */
const remaining = computed(() => {
  const s = secondsRemaining.value
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const sec = s % 60
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${h}:${pad(m)}:${pad(sec)}`
})
</script>

<template>
  <div v-if="contest" id="contest-info" style="display: block">
    <NuxtLink :to="`/contests/${contest.key}`">
      {{ contest.name }} —
      <span v-if="isVirtual">thi ảo</span>
      <span v-else-if="secondsRemaining > 0" id="contest-time-remaining">{{ remaining }}</span>
      <span v-else>đã kết thúc</span>
    </NuxtLink>
    <NuxtLink
      :to="`/contests/${contest.key}/ranking`"
      style="text-align: center; font-size: 0.7em; color: #DCD427;"
    >
      Xem bảng xếp hạng
    </NuxtLink>
  </div>
</template>
