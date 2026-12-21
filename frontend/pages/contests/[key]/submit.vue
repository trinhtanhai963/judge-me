<script setup lang="ts">
import type { ContestDetailResponse, ContestProblem, ProblemDetailResponse } from '~/types/api'
import { ApiRequestError } from '~/composables/useApi'

definePageMeta({ middleware: 'auth' })

const route = useRoute()
const router = useRouter()
const api = useApi()
const key = computed(() => String(route.params.key))
const { current, inThisContest } = useContestState(key)
const snapshot = useContestProblems()
const now = useState('contest-clock', () => Date.now())
const { data, error } = await useAsyncData(
  () => `contest-submit-${key.value}`,
  () => api.get<ContestDetailResponse>(`/contests/${key.value}`),
)
if (error.value) {
  throw createError({
    statusCode: error.value instanceof ApiRequestError ? error.value.status : 500,
    statusMessage: error.value.message,
    fatal: true,
  })
}
const contest = computed(() => data.value?.contest)
const ended = computed(() => !!contest.value && now.value >= Date.parse(contest.value.end_time))
const problems = computed(() => current.value?.key === key.value && snapshot.value?.id === current.value.id
  ? snapshot.value.problems : [])
// Joining in-place via ContestTabs skips route middleware, so refresh the snapshot here.
watch(() => current.value?.id, async (id) => {
  if (!id || current.value?.key !== key.value || snapshot.value?.id === id) return
  try {
    const res = await api.get<{ problems: ContestProblem[] }>(`/contests/${key.value}/problems`)
    if (current.value?.id === id) snapshot.value = { id, problems: res.problems }
  } catch {
    // Keep existing snapshot on transient errors.
  }
})
const selected = computed({
  get: () => String(route.query.problem ?? problems.value[0]?.problem_code ?? ''),
  set: (problem: string) => router.replace({ query: { ...route.query, problem, resubmit: undefined } }),
})
const valid = computed(() => problems.value.some(p => p.problem_code === selected.value))
const { data: problem, status, error: detailError, refresh } = await useAsyncData(
  `contest-editor-${key.value}`,
  () => valid.value ? api.get<ProblemDetailResponse>(`/problems/${encodeURIComponent(selected.value)}`) : Promise.resolve(null),
  { watch: [selected, valid] },
)
useHead(() => ({ title: contest.value ? `Nộp bài — ${contest.value.name}` : 'Nộp bài' }))
</script>

<template>
  <div v-if="contest">
    <ContestTabs
      :title="`Nộp bài — ${contest.name}`"
      :contest-key="key"
      active-tab="submit"
      :in-contest="inThisContest"
      :ended="ended"
    />
    <div id="content-body">
      <div v-if="!inThisContest" class="alert alert-warning">
        Bạn không có lượt thi đang hoạt động.
        <NuxtLink :to="`/contests/${key}`">Quay lại kỳ thi</NuxtLink>.
      </div>
      <div v-else-if="!problems.length" class="alert alert-info">Kỳ thi này chưa có bài nào.</div>
      <template v-if="problems.length">
        <label for="id_problem"><i>Bài tập: </i></label>
        <select id="id_problem" v-model="selected" name="problem">
          <option v-if="!valid" disabled :value="selected">Chọn bài trong kỳ thi</option>
          <option v-for="p in problems" :key="p.id" :value="p.problem_code">
            {{ p.short_name || p.problem_code }} — {{ p.problem_name }}<template v-if="contest.format_name !== 'icpc'"> ({{ p.points }} điểm)</template>
          </option>
        </select>
        <p v-if="!valid" role="alert">Bài này không thuộc kỳ thi. Hãy chọn một bài trong danh sách.</p>
        <p v-else-if="detailError" role="alert">Không tải được bài. <button type="button" @click="refresh()">Thử lại</button></p>
      </template>
      <ProblemSubmitForm
        v-if="problem"
        :problem="problem"
        :contest-key="key"
        :disabled="!valid || status !== 'success' || problem.problem.code !== selected"
      />
    </div>
  </div>
</template>

<style scoped>
#id_problem { max-width: 100%; margin-bottom: 0.5em; }
#content-body { padding-bottom: 5em; }
</style>
