<script setup lang="ts">
// Port of vnoj/templates/list-pages.html. The class names (.pagination,
// .active-page, .disabled-page) are styled by misc.scss, and the ellipsis
// gaps mirror Django's paginator page_range with holes.
const props = defineProps<{
  page: number
  perPage: number
  total: number
  /** Pages shown either side of the current one. */
  window?: number
}>()

const emit = defineEmits<{ change: [page: number] }>()

// The API returns total/page/per_page but no total_pages.
const pageCount = computed(() => Math.max(1, Math.ceil(props.total / props.perPage)))

/** null renders as an ellipsis, matching `{% if not page %}` in the original. */
const pageRange = computed<(number | null)[]>(() => {
  const last = pageCount.value
  const cur = props.page
  const w = props.window ?? 2
  if (last <= 2 * w + 5) return Array.from({ length: last }, (_, i) => i + 1)

  const out: (number | null)[] = [1]
  const from = Math.max(2, cur - w)
  const to = Math.min(last - 1, cur + w)
  if (from > 2) out.push(null)
  for (let p = from; p <= to; p++) out.push(p)
  if (to < last - 1) out.push(null)
  out.push(last)
  return out
})
</script>

<template>
  <ul v-if="pageCount > 1" class="pagination">
    <li v-if="page > 1"><a href="#" @click.prevent="emit('change', page - 1)">«</a></li>
    <li v-else class="disabled-page"><span>«</span></li>

    <template v-for="(p, i) in pageRange" :key="i">
      <li v-if="p === null" class="disabled-page"><span>...</span></li>
      <li v-else :class="{ 'active-page': p === page }">
        <a href="#" @click.prevent="emit('change', p)">{{ p }}</a>
      </li>
    </template>

    <li v-if="page < pageCount"><a href="#" @click.prevent="emit('change', page + 1)">»</a></li>
    <li v-else class="disabled-page"><span>»</span></li>
  </ul>
</template>
