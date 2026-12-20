<script setup lang="ts">
import type {
  ContestDetailResponse,
  ContestProblem,
  LanguagesResponse,
  ProblemDetailResponse,
  SubmitResponse,
  TemplateResponse,
} from '~/types/api'
import { ApiRequestError } from '~/composables/useApi'

// Submitting from inside a contest. The backend attributes the submission to
// the user's current participation (SubmissionService reads
// users.current_contest_id), so the payload is the same as the normal submit
// page — only the problem picker is contest-scoped.
definePageMeta({ middleware: 'auth' })

const route = useRoute()
const router = useRouter()
const api = useApi()

const key = computed(() => String(route.params.key))

const { data: contestData, error: contestError } = await useAsyncData(
  () => `contest-submit-${key.value}`,
  () => api.get<ContestDetailResponse>(`/contests/${key.value}`),
)

if (contestError.value) {
  const status = contestError.value instanceof ApiRequestError ? contestError.value.status : 500
  throw createError({
    statusCode: status,
    statusMessage: status === 404 ? 'Không tìm thấy kỳ thi' : contestError.value.message,
    fatal: true,
  })
}

const contest = computed(() => contestData.value?.contest)

// Submitting only counts for the contest while the user is actually sitting in
// it. That comes from the global participation, so it matches every other page.
const { inThisContest: inContest } = useContestState(key)

const { data: problemsData } = await useAsyncData(
  () => `contest-submit-problems-${key.value}`,
  () => api.get<{ problems: ContestProblem[] }>(`/contests/${key.value}/problems`)
    .catch(() => ({ problems: [] as ContestProblem[] })),
)
const problems = computed(() => problemsData.value?.problems ?? [])

useHead(() => ({ title: contest.value ? `Nộp bài — ${contest.value.name}` : 'Nộp bài' }))

// ?problem= preselects a problem when arriving from the contest problem list.
const selectedProblem = ref(String(route.query.problem ?? ''))
watch(problems, (list) => {
  if (!selectedProblem.value && list.length) selectedProblem.value = list[0]!.problem_code
}, { immediate: true })

// Keep the URL in sync so the choice survives a refresh or a shared link.
watch(selectedProblem, (code) => {
  if (code && code !== route.query.problem) {
    router.replace({ query: { ...route.query, problem: code } })
  }
})

// Per-problem language allow-list, same rule as the standalone submit page.
const { data: problemDetail } = await useAsyncData(
  () => `contest-submit-detail-${selectedProblem.value}`,
  () => selectedProblem.value
    ? api.get<ProblemDetailResponse>(`/problems/${selectedProblem.value}`)
    : Promise.resolve(null),
  { watch: [selectedProblem] },
)

const { data: allLanguages } = await useAsyncData('languages', () =>
  api.get<LanguagesResponse>('/languages'),
)

const languages = computed(() => {
  const allowed = problemDetail.value?.allowed_languages ?? []
  return allowed.length ? allowed : (allLanguages.value?.languages ?? [])
})

const selectedKey = ref('')
const source = ref('')
const error = ref('')
const pending = ref(false)

watch(languages, (list) => {
  if (list.length && !list.some(l => l.key === selectedKey.value)) {
    selectedKey.value = list[0]!.key
  }
}, { immediate: true })

const lastInsertedTemplate = ref('')

watch(selectedKey, async (k) => {
  if (!k) return
  // Never clobber code the user has typed.
  if (source.value.trim() && source.value !== lastInsertedTemplate.value) return
  try {
    const tpl = await api.get<TemplateResponse>(`/templates/${k}`)
    if (tpl.template) {
      source.value = tpl.template
      lastInsertedTemplate.value = tpl.template
    }
  } catch {
    // A language without a template is normal.
  }
}, { immediate: true })

const TOO_LONG = 65536

async function onSubmit() {
  error.value = ''
  if (!selectedProblem.value) {
    error.value = 'Chọn một bài trong kỳ thi'
    return
  }
  if (!source.value.trim()) {
    error.value = 'Source code không được để trống'
    return
  }
  if (source.value.length > TOO_LONG) {
    error.value = `Source code quá dài (tối đa ${TOO_LONG} ký tự)`
    return
  }
  pending.value = true
  try {
    const res = await api.post<SubmitResponse>('/submit', {
      problem_code: selectedProblem.value,
      language: selectedKey.value,
      source_code: source.value,
      contest_key: key.value,
    })
    await navigateTo(`/submissions/${res.submission_id}`)
  } catch (err) {
    error.value = submitErrorMessage(err)
  } finally {
    pending.value = false
  }
}

function submitErrorMessage(err: unknown): string {
  if (!(err instanceof ApiRequestError)) return 'Không thể nộp bài, thử lại sau'
  switch (err.status) {
    case 429:
      return 'Bạn nộp quá nhanh — tối đa 10 bài mỗi 60 giây. Chờ một chút rồi thử lại.'
    case 403:
      return err.message || 'Bạn chưa tham gia kỳ thi này hoặc không có quyền nộp'
    case 404:
      return 'Không tìm thấy bài tập'
    default:
      return err.message
  }
}

async function onFile(e: Event) {
  const file = (e.target as HTMLInputElement).files?.[0]
  if (file) source.value = await file.text()
}
</script>

<template>
  <div v-if="contest">
    <ContestTabs
      :title="`Nộp bài — ${contest.name}`"
      :contest-key="key"
      active-tab="submit"
      :in-contest="inContest"
    />

    <div id="content-body">
      <div v-if="!inContest" class="alert alert-warning">
        Bạn chưa vào kỳ thi này — bài nộp sẽ được tính như bài nộp thường, không
        vào bảng điểm.
        <NuxtLink :to="`/contests/${key}`">Vào kỳ thi trước</NuxtLink>.
      </div>
      <div v-if="error" class="alert alert-warning alert-dismissable">
        <a class="close" href="#" @click.prevent="error = ''">x</a>
        {{ error }}
      </div>

      <div v-if="!problems.length" class="alert alert-info">
        Kỳ thi này chưa có bài nào.
      </div>

      <form v-else id="problem_submit" class="form-area" @submit.prevent="onSubmit">
        <div id="submit-wrapper">
          <div id="editor">
            <div style="margin-bottom: 0.5em">
              <label for="id_problem"><i>Bài tập: </i></label>
              <select id="id_problem" v-model="selectedProblem" name="problem">
                <option v-for="p in problems" :key="p.id" :value="p.problem_code">
                  {{ p.short_name || p.problem_code }} — {{ p.problem_name }} ({{ p.points }} điểm)
                </option>
              </select>
            </div>
            <div>
              <label for="file_select"><i>Dán bài làm của bạn ở đây hoặc nhập từ file: </i></label>
              <input id="file_select" type="file" @change="onFile" />
            </div>
            <CodeEditor v-model="source" :mode="selectedKey" />
          </div>

          <hr />

          <div id="language">
            <div id="language-select">
              <select id="id_language" v-model="selectedKey" name="language">
                <option v-for="l in languages" :key="l.id" :value="l.key">{{ l.name }}</option>
              </select>
            </div>
          </div>
        </div>

        <hr />

        <div class="submit-bar">
          <input type="submit" value="Nộp bài!" class="button" :disabled="pending" />
        </div>
      </form>
    </div>
  </div>
</template>

<style scoped>
#id_problem,
#file_select {
  max-width: 100%;
  box-sizing: border-box;
}
</style>
