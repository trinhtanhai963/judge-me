<script setup lang="ts">
// Port of the #contest-info banner in vnoj/templates/base.html:377-397.
// base.scss:248 styles it as a fixed, draggable box — the ids are load-bearing,
// so keep #contest-info and #contest-time-remaining.
const { current: contest, isVirtual } = useContestState()
const minimized = ref(false)

const now = useState('contest-clock', () => Date.now())
let timer: ReturnType<typeof setInterval> | undefined

onMounted(() => {
  now.value = Date.now()
  timer = setInterval(() => { now.value = Date.now() }, 1000)
})
onBeforeUnmount(() => {
  if (timer) clearInterval(timer)
})

// This deadline already includes the personal limit or virtual window.
const secondsRemaining = computed(() => contest.value
  ? Math.max(0, Math.ceil((Date.parse(contest.value.end_time) - now.value) / 1000))
  : 0)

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
  <div v-if="contest" id="contest-info" class="contest-info-widget" :class="{ 'is-min': minimized }" style="display: block">
    <div class="contest-info-head">
      <NuxtLink :to="`/contests/${contest.key}`" :title="contest.name">
        <span v-if="!minimized" class="contest-info-name">{{ contest.name }}</span>
        <span v-if="isVirtual">Thi ảo · </span>
        <span v-if="secondsRemaining > 0" id="contest-time-remaining">{{ remaining }}</span>
        <span v-else>Đã kết thúc</span>
      </NuxtLink>
      <button
        type="button"
        class="contest-info-toggle"
        :title="minimized ? 'Mở rộng' : 'Thu gọn'"
        :aria-label="minimized ? 'Mở rộng hộp kỳ thi' : 'Thu gọn hộp kỳ thi'"
        @click="minimized = !minimized"
      >
        {{ minimized ? '+' : '–' }}
      </button>
    </div>
    <NuxtLink
      v-if="!minimized"
      :to="`/contests/${contest.key}/ranking`"
      style="text-align: center; font-size: 0.7em; color: #DCD427;"
    >
      Xem bảng xếp hạng
    </NuxtLink>
  </div>
</template>

<style scoped>
#contest-info.contest-info-widget {
  /* The submit button floats right. Keep its side clear even on narrow screens. */
  left: 12px !important;
  right: auto !important;
  top: auto !important;
  bottom: 12px !important;
  z-index: 40;
  max-width: min(26em, calc(100vw - 144px));
  cursor: auto;
  box-sizing: border-box;
  border-left: 5px solid #1ba94c;
  padding: 6px 10px;
}

#contest-info.contest-info-widget.is-min {
  padding: 4px 8px;
  font-size: 1em;
}

.contest-info-head {
  display: flex;
  align-items: center;
  gap: 8px;
}

#contest-info .contest-info-head a {
  min-width: 0;
  height: auto;
  text-align: center;
  font-variant-numeric: tabular-nums;
}

.contest-info-name {
  display: block;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.contest-info-toggle {
  border: 1px solid rgba(255, 255, 255, 0.45) !important;
  border-radius: 3px;
  background: transparent !important;
  background-image: none !important;
  color: #fff !important;
  width: 20px;
  height: 20px;
  padding: 0 !important;
  line-height: 18px;
  font-size: 14px;
  font-weight: 700;
  cursor: pointer;
  flex-shrink: 0;
}
</style>
