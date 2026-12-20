<script setup lang="ts">
import type { SubmissionDetailResponse } from '~/types/api'

definePageMeta({
  layout: false,
})

const route = useRoute()
const api = useApi()
const id = computed(() => Number(route.params.id))

const { data } = await useAsyncData(
  () => `submission-raw-${id.value}`,
  () => api.get<SubmissionDetailResponse>(`/submissions/${id.value}`),
)
</script>

<template>
  <pre style="word-wrap: break-word; white-space: pre-wrap; font-family: monospace; padding: 10px;" v-if="data?.can_see_source && data?.source">{{ data.source }}</pre>
  <pre v-else style="padding: 10px;">Không có mã nguồn hoặc bạn không có quyền xem.</pre>
</template>
