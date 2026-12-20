<script setup lang="ts">
const props = defineProps<{
  status: string | null | undefined
}>()

const normalized = computed(() => props.status || '—')

const tone = computed(() => {
  if (['AC', 'D', 'online', 'active'].includes(normalized.value)) return 'success'
  if (['QU', 'P', 'G', 'PAC', 'pending'].includes(normalized.value)) return 'warning'
  if (['WA', 'TLE', 'MLE', 'RTE', 'IR', 'OLE', 'CE', 'IE', 'AB', 'offline', 'disabled'].includes(normalized.value)) return 'danger'
  return 'neutral'
})
</script>

<template>
  <span class="adm-pill" :data-tone="tone">{{ normalized }}</span>
</template>
