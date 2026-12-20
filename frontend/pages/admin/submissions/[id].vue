<script setup lang="ts">
import type { SubmissionDetailResponse } from '~/types/api'

const route = useRoute()
const api = useApi()
const toast = useToast()
const id = Number(route.params.id)

useHead({ title: `Bài nộp #${id}` })

const { data, pending, error, refresh } = await useAsyncData<SubmissionDetailResponse>(
  `admin-submission-${id}`,
  () => api.get(`/submissions/${id}`),
)

const { connected } = useJudgeStream(() => `/ws/submissions/${id}`, () => refresh())
const actionRunning = ref(false)
const expandedCases = ref<number[]>([])
const casePage = ref(1)
const casesPerPage = 25

const submission = computed(() => data.value?.submission)
const displayState = computed(() => {
  if (!submission.value) return '—'
  return submission.value.status === 'D' && submission.value.result ? submission.value.result : submission.value.status
})
const inProgress = computed(() => submission.value ? ['QU', 'P', 'G'].includes(submission.value.status) : false)
const testCases = computed(() => data.value?.test_cases || [])
const casePageCount = computed(() => Math.max(1, Math.ceil(testCases.value.length / casesPerPage)))
const pagedTestCases = computed(() => {
  const start = (casePage.value - 1) * casesPerPage
  return testCases.value.slice(start, start + casesPerPage)
})
const streamLabel = computed(() => inProgress.value ? (connected.value ? 'Realtime' : 'Đang kết nối') : 'Đã chấm xong')

watch(() => testCases.value.length, () => {
  casePage.value = Math.min(casePage.value, casePageCount.value)
})
const cleanError = computed(() => {
  if (!submission.value?.error) return ''
  // eslint-disable-next-line no-control-regex
  return submission.value.error.replace(/\x1b\[[0-9;]*[a-zA-Z]/g, '')
})

function formatDate(value: string | null) {
  return value ? new Intl.DateTimeFormat('vi-VN', { dateStyle: 'medium', timeStyle: 'medium' }).format(new Date(value)) : '—'
}

function formatTime(value: number | null) {
  return value === null ? '—' : `${value.toFixed(3)} s`
}

function formatMemory(value: number | null) {
  if (value === null) return '—'
  return value >= 1024 ? `${(value / 1024).toFixed(1)} MB` : `${value} KB`
}

function toggleCase(caseId: number) {
  const index = expandedCases.value.indexOf(caseId)
  if (index >= 0) expandedCases.value.splice(index, 1)
  else expandedCases.value.push(caseId)
}

async function rejudge() {
  if (!window.confirm(`Chấm lại bài nộp #${id}?`)) return
  actionRunning.value = true
  try {
    await api.post(`/submissions/${id}/rejudge`, {})
    toast.add({ title: 'Đã đưa vào hàng đợi chấm lại', color: 'success' })
    await refresh()
  } catch (caught: unknown) {
    toast.add({ title: 'Không thể chấm lại', description: caught instanceof Error ? caught.message : undefined, color: 'error' })
  } finally {
    actionRunning.value = false
  }
}

async function abort() {
  if (!window.confirm(`Hủy chấm bài nộp #${id}?`)) return
  actionRunning.value = true
  try {
    await api.post(`/submissions/${id}/abort`, {})
    toast.add({ title: 'Đã gửi yêu cầu hủy', color: 'success' })
    await refresh()
  } catch (caught: unknown) {
    toast.add({ title: 'Không thể hủy', description: caught instanceof Error ? caught.message : undefined, color: 'error' })
  } finally {
    actionRunning.value = false
  }
}
</script>

<template>
  <div>
    <AdminPageHeader :title="`Bài nộp #${id}`" :description="submission ? `${submission.user_username} · ${submission.problem_code}` : 'Chi tiết chấm bài'">
      <template #actions>
        <span class="adm-pill" :data-tone="!inProgress ? 'neutral' : connected ? 'success' : 'warning'">{{ streamLabel }}</span>
        <UButton icon="i-lucide-refresh-cw" color="neutral" variant="outline" size="sm" label="Làm mới" :loading="pending" @click="() => refresh()" />
        <UButton v-if="inProgress" icon="i-lucide-square" color="error" variant="soft" size="sm" label="Hủy chấm" :loading="actionRunning" @click="abort" />
        <UButton icon="i-lucide-rotate-cw" size="sm" label="Chấm lại" :loading="actionRunning" @click="rejudge" />
      </template>
    </AdminPageHeader>

    <div v-if="pending && !data" class="adm-loading"><UIcon name="i-lucide-loader-circle" class="size-5 animate-spin" /> Đang tải bài nộp...</div>
    <UAlert v-else-if="error" color="error" variant="soft" title="Không thể tải bài nộp" :description="error.message" />

    <template v-else-if="submission">
      <div class="adm-metrics">
        <AdminMetric label="Kết quả" :value="displayState" hint="Trạng thái hiện tại" :tone="displayState === 'AC' ? 'success' : inProgress ? 'warning' : 'danger'" />
        <AdminMetric label="Điểm" :value="submission.points ?? '—'" :hint="`Tối đa ${submission.problem_points}`" />
        <AdminMetric label="Thời gian" :value="formatTime(submission.time)" :hint="formatMemory(submission.memory)" />
        <AdminMetric label="Testcase" :value="data?.test_cases.length || 0" :hint="`${submission.case_points ?? 0}/${submission.case_total ?? 0} điểm case`" />
      </div>

      <div class="detail-layout">
        <main class="detail-main">
          <section class="adm-card">
            <div class="adm-card-head">
              <div>
                <h2>Kết quả testcase</h2>
                <p>Nhấp vào dòng để xem feedback và output.</p>
              </div>
            </div>
            <div class="adm-table-wrap">
              <table class="adm-table">
                <thead><tr><th>Case</th><th>Kết quả</th><th>Thời gian</th><th>Bộ nhớ</th><th>Điểm</th><th>Batch</th><th /></tr></thead>
                <tbody>
                  <template v-for="testCase in pagedTestCases" :key="testCase.id">
                    <tr class="detail-case" @click="toggleCase(testCase.id)">
                      <td class="adm-num"><strong>#{{ testCase.case }}</strong></td>
                      <td><AdminStatusBadge :status="testCase.status" /></td>
                      <td class="adm-num">{{ formatTime(testCase.time) }}</td>
                      <td class="adm-num">{{ formatMemory(testCase.memory) }}</td>
                      <td class="adm-num">{{ testCase.points ?? 0 }} / {{ testCase.total ?? 0 }}</td>
                      <td>{{ testCase.batch ?? '—' }}</td>
                      <td><UIcon v-if="testCase.feedback || testCase.extended_feedback || testCase.output" :name="expandedCases.includes(testCase.id) ? 'i-lucide-chevron-up' : 'i-lucide-chevron-down'" class="size-4" /></td>
                    </tr>
                    <tr v-if="expandedCases.includes(testCase.id) && (testCase.feedback || testCase.extended_feedback || testCase.output)" class="detail-feedback">
                      <td colspan="7">
                        <div v-if="testCase.feedback"><strong>Feedback</strong><pre>{{ testCase.feedback }}</pre></div>
                        <div v-if="testCase.extended_feedback"><strong>Feedback mở rộng</strong><pre>{{ testCase.extended_feedback }}</pre></div>
                        <div v-if="testCase.output"><strong>Output</strong><pre>{{ testCase.output }}</pre></div>
                      </td>
                    </tr>
                  </template>
                  <tr v-if="!data?.test_cases.length"><td colspan="7" class="adm-empty">{{ inProgress ? 'Máy chấm chưa trả về testcase.' : 'Bài nộp không có dữ liệu testcase.' }}</td></tr>
                </tbody>
              </table>
            </div>
            <div v-if="testCases.length > casesPerPage" class="adm-pagination">
              <span>{{ (casePage - 1) * casesPerPage + 1 }}–{{ Math.min(casePage * casesPerPage, testCases.length) }} trong {{ testCases.length }} testcase</span>
              <div>
                <UButton icon="i-lucide-chevron-left" color="neutral" variant="ghost" size="xs" aria-label="Trang testcase trước" :disabled="casePage <= 1" @click="casePage--" />
                <span>Trang {{ casePage }} / {{ casePageCount }}</span>
                <UButton icon="i-lucide-chevron-right" color="neutral" variant="ghost" size="xs" aria-label="Trang testcase sau" :disabled="casePage >= casePageCount" @click="casePage++" />
              </div>
            </div>
          </section>

          <section v-if="cleanError" class="adm-card detail-error-panel">
            <div class="adm-card-head"><div><h2>Thông báo biên dịch / hệ thống</h2></div></div>
            <pre class="detail-error">{{ cleanError }}</pre>
          </section>

          <section v-if="data?.can_see_source" class="adm-card">
            <div class="adm-card-head"><div><h2>Mã nguồn</h2><p>{{ submission.language_name }} · {{ submission.language_key }}</p></div></div>
            <pre class="detail-source"><code>{{ data.source || 'Không có mã nguồn.' }}</code></pre>
          </section>
        </main>

        <aside class="detail-side">
          <section class="adm-card">
            <div class="adm-card-head"><div><h2>Thông tin</h2></div></div>
            <dl class="detail-info">
              <div><dt>Người dùng</dt><dd><NuxtLink :to="`/admin/users?search=${submission.user_username}`">{{ submission.user_username }}</NuxtLink></dd></div>
              <div><dt>Bài tập</dt><dd><NuxtLink :to="`/admin/problems/${submission.problem_code}`">{{ submission.problem_code }}</NuxtLink></dd></div>
              <div><dt>Ngôn ngữ</dt><dd>{{ submission.language_name }}</dd></div>
              <div><dt>Ngày nộp</dt><dd>{{ formatDate(submission.date) }}</dd></div>
              <div><dt>Máy chấm ID</dt><dd>{{ submission.judged_on_id ?? '—' }}</dd></div>
              <div><dt>Chấm xong</dt><dd>{{ formatDate(submission.judged_date) }}</dd></div>
              <div><dt>Chấm lại</dt><dd>{{ formatDate(submission.rejudged_date) }}</dd></div>
              <div><dt>Contest ID</dt><dd>{{ submission.contest_object_id ?? '—' }}</dd></div>
            </dl>
          </section>
        </aside>
      </div>
    </template>
  </div>
</template>

<style scoped>
.detail-layout { display: grid; grid-template-columns: minmax(0, 1fr) 290px; gap: 14px; margin-top: 14px; }
.detail-main,
.detail-side { display: grid; min-width: 0; align-content: start; gap: 14px; }
.detail-case { cursor: pointer; }
.detail-feedback td { background: var(--ui-bg-muted); padding: 12px 16px; white-space: normal; }
.detail-feedback td > div + div { margin-top: 10px; }
.detail-feedback strong { display: block; margin-bottom: 4px; color: var(--ui-text); font-size: 12.5px; }
.detail-feedback pre { overflow-x: auto; margin: 0; color: var(--ui-text-muted); font: 12.5px/1.55 ui-monospace, monospace; white-space: pre-wrap; }
.detail-error-panel { border-color: rgb(239 68 68 / 35%); }
.detail-error { max-height: 360px; overflow: auto; margin: 0; background: rgb(127 29 29 / 6%); padding: 14px 16px; color: var(--ui-text); font: 13px/1.6 ui-monospace, monospace; white-space: pre-wrap; }
.detail-source { max-height: 600px; overflow: auto; margin: 0; background: var(--ui-bg-muted); padding: 14px 16px; color: var(--ui-text); font: 13px/1.6 ui-monospace, monospace; tab-size: 4; }
.detail-info { margin: 0; padding: 4px 16px; }
.detail-info > div { display: flex; align-items: baseline; justify-content: space-between; gap: 12px; border-bottom: 1px solid var(--ui-border-muted); padding: 10px 0; font-size: 13px; }
.detail-info > div:last-child { border-bottom: 0; }
.detail-info dt { color: var(--ui-text-muted); }
.detail-info dd { overflow: hidden; margin: 0; color: var(--ui-text); text-align: right; text-overflow: ellipsis; }
.detail-info a { color: var(--ui-primary); font-weight: 600; text-decoration: none; }
@media (max-width: 999px) { .detail-layout { grid-template-columns: 1fr; } }
</style>
