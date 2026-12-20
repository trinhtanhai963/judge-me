<script setup lang="ts">
import type {
  ContestProblem,
  LanguagesResponse,
  ProblemDetailResponse,
  SubmissionDetailResponse,
  SubmitResponse,
  TemplateResponse,
} from '~/types/api'
import { ApiRequestError } from '~/composables/useApi'

// Port of vnoj/templates/problem/submit.html + submit-form.html. problem.scss
// styles `.form-area #submit-wrapper`, `#editor`, `#language` and
// `.submit-bar`, so the ids and the wrapping form.form-area are kept.
definePageMeta({ middleware: 'auth' })

const route = useRoute()
const api = useApi()
const { user } = useAuth()

const code = computed(() => String(route.params.code))

const { data: problem, error: problemError } = await useAsyncData(
  () => `problem-submit-${code.value}`,
  () => api.get<ProblemDetailResponse>(`/problems/${code.value}`),
)

if (problemError.value) {
  throw createError({ statusCode: 404, statusMessage: 'Không tìm thấy bài tập', fatal: true })
}

useHead(() => ({ title: `Gửi bài giải — ${problem.value?.name ?? code.value}` }))

// The problem's allow-list is authoritative when non-empty; otherwise every
// judge language is permitted, matching the backend rule in SubmissionService.
const { data: allLanguages } = await useAsyncData('languages', () =>
  api.get<LanguagesResponse>('/languages'),
)

const languages = computed(() => {
  const allowed = problem.value?.allowed_languages ?? []
  return allowed.length ? allowed : (allLanguages.value?.languages ?? [])
})

const selectedKey = ref('')
const source = ref('')
const error = ref('')
const resubmitWarning = ref('')
const pending = ref(false)

const resubmitId = computed(() => {
  const n = Number(route.query.resubmit)
  return Number.isInteger(n) && n > 0 ? n : 0
})

// Skip template prefill while loading or after populating a resubmitted source.
const skipTemplatePrefill = ref(resubmitId.value > 0)

const aceMode = computed(() => languages.value.find((l) => l.key === selectedKey.value)?.ace_mode ?? 'text')

watch(
  languages,
  (list) => {
    if (!selectedKey.value && list.length) selectedKey.value = list[0]!.key
  },
  { immediate: true },
)

// Track the last template we inserted, so we know if the user modified it
const lastInsertedTemplate = ref('')

// Prefill the language template, but never overwrite user's typed or resubmitted code.
watch(selectedKey, async (key) => {
  if (!key || skipTemplatePrefill.value) return
  // If the editor is not empty AND the user has modified it from the last template, don't overwrite
  if (source.value.trim() && source.value !== lastInsertedTemplate.value) return
  
  try {
    const tpl = await api.get<TemplateResponse>(`/templates/${key}`)
    if (skipTemplatePrefill.value) return
    if (source.value.trim() && source.value !== lastInsertedTemplate.value) return
    if (tpl.template) {
      source.value = tpl.template
      lastInsertedTemplate.value = tpl.template
    }
  } catch {
    // No template for this language is normal.
  }
}, { immediate: true })

async function loadResubmit(id: number) {
  if (!id) return
  resubmitWarning.value = ''
  skipTemplatePrefill.value = true
  try {
    const res = await api.get<SubmissionDetailResponse>(`/submissions/${id}`)
    if (typeof res.source !== 'string') {
      resubmitWarning.value = `Không có mã nguồn khả dụng từ bài nộp #${id}.`
      skipTemplatePrefill.value = false
      return
    }
    const langKey = res.submission.language_key
    if (langKey && languages.value.some((l) => l.key === langKey)) {
      selectedKey.value = langKey
    } else if (langKey) {
      resubmitWarning.value = `Ngôn ngữ ${langKey} không được phép cho bài này; đã giữ nguyên ngôn ngữ hiện tại.`
    }
    source.value = res.source
    lastInsertedTemplate.value = ''
  } catch (err) {
    skipTemplatePrefill.value = false
    if (err instanceof ApiRequestError) {
      if (err.status === 403) {
        resubmitWarning.value = `Bạn không có quyền xem mã nguồn của bài nộp #${id} để nộp lại.`
      } else if (err.status === 404) {
        resubmitWarning.value = `Không tìm thấy bài nộp #${id}.`
      } else {
        resubmitWarning.value = err.message || `Không thể tải bài nộp #${id}.`
      }
    } else {
      resubmitWarning.value = `Không thể tải bài nộp #${id}.`
    }
  }
}

onMounted(() => {
  if (resubmitId.value) {
    loadResubmit(resubmitId.value)
  }
})

watch(resubmitId, (next, prev) => {
  if (next && next !== prev) {
    loadResubmit(next)
  }
})

/** submit-js.html:135 rejects sources over 65536 characters client-side. */
const TOO_LONG = 65536

// While the user is inside a contest the backend files every submission under
// that contest — including one made from the normal problem page. Say so
// instead of letting it happen silently.
const currentContest = useContestState().current
const contestHasThisProblem = computed(() =>
  Boolean(currentContest.value && contestProblems.value.some(p => p.problem_code === code.value)),
)

const { data: contestProblemsData } = await useAsyncData(
  () => `contest-problems-for-submit-${currentContest.value?.key ?? 'none'}`,
  () => currentContest.value
    ? api.get<{ problems: ContestProblem[] }>(`/contests/${currentContest.value.key}/problems`)
        .catch(() => ({ problems: [] as ContestProblem[] }))
    : Promise.resolve({ problems: [] as ContestProblem[] }),
  { watch: [currentContest] },
)
const contestProblems = computed(() => contestProblemsData.value?.problems ?? [])

async function onSubmit() {
  error.value = ''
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
      problem_code: code.value,
      language: selectedKey.value,
      source_code: source.value,
    })
    await navigateTo(`/submissions/${res.submission_id}`)
  } catch (err) {
    error.value = submitErrorMessage(err)
  } finally {
    pending.value = false
  }
}

/** Map the statuses SubmissionService can return onto actionable text. */
function submitErrorMessage(err: unknown): string {
  if (!(err instanceof ApiRequestError)) return 'Không thể nộp bài, thử lại sau'
  switch (err.status) {
    case 429:
      return 'Bạn nộp quá nhanh — tối đa 10 bài mỗi 60 giây. Chờ một chút rồi thử lại.'
    case 403:
      return err.message || 'Bạn không có quyền nộp bài này'
    case 404:
      return 'Không tìm thấy bài tập'
    default:
      return err.message
  }
}

/** Load a local file into the editor, as handleFileSelect() does upstream. */
async function onFile(e: Event) {
  const file = (e.target as HTMLInputElement).files?.[0]
  if (file) source.value = await file.text()
}
</script>

<template>
  <div v-if="problem">
    <h2>
      Nộp bài
      <NuxtLink :to="`/problems/${code}`">{{ problem.name }}</NuxtLink>
    </h2>
    <hr />

    <div id="content-body">
      <div v-if="currentContest" class="alert" :class="contestHasThisProblem ? 'alert-info' : 'alert-warning'">
        <template v-if="contestHasThisProblem">
          Bạn đang trong kỳ thi
          <NuxtLink :to="`/contests/${currentContest.key}`">{{ currentContest.name }}</NuxtLink> —
          bài nộp này sẽ được tính vào bảng điểm kỳ thi.
        </template>
        <template v-else>
          Bạn đang trong kỳ thi
          <NuxtLink :to="`/contests/${currentContest.key}`">{{ currentContest.name }}</NuxtLink>,
          nhưng bài này không thuộc kỳ thi — bài nộp sẽ tính như bài nộp thường.
        </template>
      </div>

      <div v-if="resubmitWarning" class="alert alert-warning alert-dismissable">
        <a class="close" href="#" @click.prevent="resubmitWarning = ''">x</a>
        {{ resubmitWarning }}
      </div>

      <div v-if="error" class="alert alert-warning alert-dismissable">
        <a class="close" href="#" @click.prevent="error = ''">x</a>
        {{ error }}
      </div>

      <form id="problem_submit" class="form-area" @submit.prevent="onSubmit">
        <div id="submit-wrapper">
          <div id="editor">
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
