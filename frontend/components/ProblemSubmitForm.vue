<script setup lang="ts">
import type {
  LanguagesResponse,
  ProblemDetailResponse,
  SubmissionDetailResponse,
  SubmitResponse,
  TemplateResponse,
} from '~/types/api'
import { ApiRequestError } from '~/composables/useApi'

const props = defineProps<{
  problem: ProblemDetailResponse
  contestKey?: string
  disabled?: boolean
}>()

const route = useRoute()
const api = useApi()
const { fetchMe } = useAuth()

const code = computed(() => props.problem.problem.code)

// The problem's allow-list is authoritative when non-empty; otherwise every
// judge language is permitted, matching the backend rule in SubmissionService.
const { data: allLanguages } = await useAsyncData('languages', () =>
  api.get<LanguagesResponse>('/languages'),
)

const languages = computed(() => {
  const allowed = props.problem.allowed_languages ?? []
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

watch(
  languages,
  (list) => {
    if (!list.length) {
      selectedKey.value = ''
      return
    }
    if (!selectedKey.value || !list.some((l) => l.key === selectedKey.value)) {
      selectedKey.value = list[0]!.key
    }
  },
  { immediate: true },
)

// Track the last template we inserted, so we know if the user modified it
const lastInsertedTemplate = ref('')

// Prefill the language template, but never overwrite user's typed or resubmitted code.
watch(selectedKey, async (key) => {
  if (!key || skipTemplatePrefill.value) return
  if (source.value.trim() && source.value !== lastInsertedTemplate.value) return

  try {
    const tpl = await api.get<TemplateResponse>(`/templates/${key}`)
    if (skipTemplatePrefill.value || selectedKey.value !== key) return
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
    const previous = source.value
    const res = await api.get<SubmissionDetailResponse>(`/submissions/${id}`)
    if (resubmitId.value !== id || source.value !== previous) return
    if (res.submission.problem_code !== code.value) {
      resubmitWarning.value = 'Mã nguồn không thuộc bài đã chọn.'
      skipTemplatePrefill.value = false
      return
    }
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

const { current: currentContest, inThisContest } = useContestState(() => props.contestKey ?? '')
const blocked = computed(() => props.disabled || (!!props.contestKey && !inThisContest.value))

async function onSubmit() {
  if (blocked.value || pending.value) return
  error.value = ''
  if (!languages.value.length || !selectedKey.value) {
    error.value = 'Hiện chưa có ngôn ngữ hợp lệ để nộp bài này.'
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
      problem_code: code.value,
      language: selectedKey.value,
      source_code: source.value,
      contest_key: props.contestKey || undefined,
    })
    if (res.contest_key !== undefined && res.contest_key !== (currentContest.value?.key ?? '')) {
      await fetchMe().catch(() => {})
    }
    await navigateTo({ path: `/submissions/${res.submission_id}`, query: { contest: res.contest_key || undefined } })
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
    case 409:
      return 'Lượt thi đã đổi, hết giờ hoặc bài không còn thuộc kỳ thi. Chưa nộp bài. Hãy giữ lại mã nguồn và kiểm tra kỳ thi.'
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
  <div>
    <div v-if="!languages.length" class="alert alert-warning">
      Hiện chưa có ngôn ngữ nào khả dụng để nộp bài này.
    </div>

    <div v-if="contestKey && !inThisContest" class="alert alert-warning" role="alert">
      Lượt thi không còn hoạt động. Hãy giữ lại mã nguồn và kiểm tra kỳ thi trước khi nộp.
    </div>
    <div v-else-if="currentContest" class="alert" :class="contestKey ? 'alert-info' : 'alert-warning'">
      <template v-if="contestKey">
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
            <select id="id_language" v-model="selectedKey" name="language" :disabled="!languages.length">
              <option v-if="!languages.length" value="">Chưa có ngôn ngữ</option>
              <option v-for="l in languages" :key="l.id" :value="l.key">{{ l.name }}</option>
            </select>
          </div>
        </div>
      </div>

      <hr />

      <div class="submit-bar">
        <input type="submit" value="Nộp bài!" class="button" :disabled="blocked || pending || !languages.length" />
      </div>
    </form>
  </div>
</template>
