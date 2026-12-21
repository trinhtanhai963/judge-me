<script setup lang="ts">
import type { ProblemDetailResponse } from '~/types/api'

// Port of vnoj/templates/problem/submit.html + submit-form.html.
definePageMeta({ middleware: 'auth' })

const route = useRoute()
const api = useApi()

const code = computed(() => String(route.params.code))

const { data: problem, error: problemError } = await useAsyncData(
  () => `problem-submit-${code.value}`,
  () => api.get<ProblemDetailResponse>(`/problems/${code.value}`),
)

if (problemError.value) {
  throw createError({ statusCode: 404, statusMessage: 'Không tìm thấy bài tập', fatal: true })
}

useHead(() => ({ title: `Gửi bài giải — ${problem.value?.name ?? code.value}` }))
</script>

<template>
  <div v-if="problem">
    <h2>
      Nộp bài
      <NuxtLink :to="`/problems/${code}`">{{ problem.name }}</NuxtLink>
    </h2>
    <hr />

    <div id="content-body">
      <ProblemSubmitForm :key="code" :problem="problem" />
    </div>
  </div>
</template>
