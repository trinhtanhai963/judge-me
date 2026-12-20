<script setup lang="ts">
import type { LanguagesResponse, SubmissionListItem, SubmissionListResponse } from '~/types/api'

useHead({ title: 'Quản lý bài nộp' })

const route = useRoute()
const api = useApi()
const toast = useToast()

const page = ref(Math.max(Number(route.query.page) || 1, 1))
const perPage = 50
const userInput = ref(typeof route.query.user === 'string' ? route.query.user : '')
const problemInput = ref(typeof route.query.problem === 'string' ? route.query.problem : '')
const userFilter = ref(userInput.value.trim())
const problemFilter = ref(problemInput.value.trim())
const language = ref(typeof route.query.language === 'string' ? route.query.language : '')
const status = ref(typeof route.query.status === 'string' ? route.query.status : '')
const result = ref(typeof route.query.result === 'string' ? route.query.result : '')

const { data: languageData } = await useAsyncData<LanguagesResponse>('admin-submission-languages', () => api.get('/languages'))

const query = computed(() => ({
  page: page.value,
  per_page: perPage,
  user: userFilter.value || undefined,
  problem: problemFilter.value || undefined,
  language: language.value || undefined,
  status: status.value || undefined,
  result: result.value || undefined,
}))

const { data, pending, error, refresh } = await useAsyncData<SubmissionListResponse>(
  'admin-submissions-list',
  () => api.get('/submissions', query.value),
  { watch: [query] },
)

let refreshing = false
let queuedRefresh = false
async function refreshList() {
  if (refreshing) {
    queuedRefresh = true
    return
  }
  refreshing = true
  try {
    await refresh()
  } finally {
    refreshing = false
    if (queuedRefresh) {
      queuedRefresh = false
      void refreshList()
    }
  }
}

const { connected } = useJudgeStream('/ws/submissions', () => { void refreshList() }, {
  batchTerminal: true,
  debounceMs: 500,
})

let filterTimer: ReturnType<typeof setTimeout> | undefined
watch([userInput, problemInput], () => {
  if (filterTimer) clearTimeout(filterTimer)
  filterTimer = setTimeout(() => {
    page.value = 1
    userFilter.value = userInput.value.trim()
    problemFilter.value = problemInput.value.trim()
  }, 300)
})
watch([language, status, result], () => { page.value = 1 })
onBeforeUnmount(() => { if (filterTimer) clearTimeout(filterTimer) })

const pageCount = computed(() => Math.max(Math.ceil((data.value?.total || 0) / perPage), 1))
const hasFilters = computed(() => Boolean(userFilter.value || problemFilter.value || language.value || status.value || result.value))
const selectedIds = ref<number[]>([])
const allRowsSelected = computed(() => Boolean(data.value?.submissions.length) && data.value!.submissions.every(item => selectedIds.value.includes(item.id)))
const actionIds = ref<number[]>([])

watch(data, () => { selectedIds.value = [] })

function toggleAll() {
  if (allRowsSelected.value) selectedIds.value = []
  else selectedIds.value = (data.value?.submissions || []).map(item => item.id)
}

function toggleSelected(id: number) {
  const index = selectedIds.value.indexOf(id)
  if (index >= 0) selectedIds.value.splice(index, 1)
  else selectedIds.value.push(id)
}

function resetFilters() {
  userInput.value = ''
  problemInput.value = ''
  userFilter.value = ''
  problemFilter.value = ''
  language.value = ''
  status.value = ''
  result.value = ''
  page.value = 1
}

function stateOf(submission: SubmissionListItem) {
  return submission.status === 'D' && submission.result ? submission.result : submission.status
}

function formatDate(value: string | null) {
  if (!value) return '—'
  return new Intl.DateTimeFormat('vi-VN', { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit' }).format(new Date(value))
}

function formatTime(value: number | null) {
  if (value === null) return '—'
  return value < 1 ? `${Math.round(value * 1000)} ms` : `${value.toFixed(3)} s`
}

function formatMemory(value: number | null) {
  if (value === null) return '—'
  return value >= 1024 ? `${(value / 1024).toFixed(1)} MB` : `${value} KB`
}

function canAbort(submission: SubmissionListItem) {
  return ['QU', 'P', 'G'].includes(submission.status)
}

async function rejudgeOne(submission: SubmissionListItem) {
  actionIds.value.push(submission.id)
  try {
    await api.post(`/submissions/${submission.id}/rejudge`, {})
    toast.add({ title: `Đã đưa #${submission.id} vào hàng đợi`, color: 'success' })
    await refresh()
  } catch (caught: unknown) {
    toast.add({ title: 'Không thể chấm lại', description: caught instanceof Error ? caught.message : undefined, color: 'error' })
  } finally {
    actionIds.value = actionIds.value.filter(id => id !== submission.id)
  }
}

async function abortOne(submission: SubmissionListItem) {
  if (!window.confirm(`Hủy chấm bài nộp #${submission.id}?`)) return
  actionIds.value.push(submission.id)
  try {
    await api.post(`/submissions/${submission.id}/abort`, {})
    toast.add({ title: `Đã gửi yêu cầu hủy #${submission.id}`, color: 'success' })
    await refresh()
  } catch (caught: unknown) {
    toast.add({ title: 'Không thể hủy bài nộp', description: caught instanceof Error ? caught.message : undefined, color: 'error' })
  } finally {
    actionIds.value = actionIds.value.filter(id => id !== submission.id)
  }
}

const bulkRunning = ref(false)

async function rejudgeSelected() {
  if (!selectedIds.value.length || !window.confirm(`Chấm lại ${selectedIds.value.length} bài nộp đã chọn?`)) return
  bulkRunning.value = true
  let succeeded = 0
  for (const id of selectedIds.value) {
    try {
      await api.post(`/submissions/${id}/rejudge`, {})
      succeeded++
    } catch {
      // Continue so one stale/deleted row does not block the rest of the batch.
    }
  }
  bulkRunning.value = false
  toast.add({ title: `Đã xếp hàng ${succeeded}/${selectedIds.value.length} bài nộp`, color: succeeded === selectedIds.value.length ? 'success' : 'warning' })
  selectedIds.value = []
  await refresh()
}
</script>

<template>
  <div>
    <AdminPageHeader title="Bài nộp" description="Hàng đợi, bộ lọc và chấm lại.">
      <template #actions>
        <span class="adm-pill" :data-tone="connected ? 'success' : 'warning'">
          {{ connected ? 'Realtime' : 'Đang kết nối' }}
        </span>
        <UButton icon="i-lucide-refresh-cw" color="neutral" variant="outline" size="sm" label="Làm mới" :loading="pending" @click="() => refresh()" />
      </template>
    </AdminPageHeader>

    <section class="adm-card">
      <div class="adm-toolbar">
        <UInput v-model="userInput" icon="i-lucide-user" placeholder="Username..." size="sm" />
        <UInput v-model="problemInput" icon="i-lucide-box" placeholder="Mã bài..." size="sm" />
        <select v-model="status" class="adm-select" aria-label="Trạng thái xử lý">
          <option value="">Mọi trạng thái</option>
          <option value="QU">Đang chờ</option>
          <option value="P,G">Đang chấm</option>
          <option value="D">Đã chấm xong</option>
          <option value="CE,IE,AB">Lỗi / bị hủy</option>
        </select>
        <select v-model="result" class="adm-select" aria-label="Kết quả">
          <option value="">Mọi kết quả</option>
          <option value="AC">AC</option>
          <option value="PAC">PAC</option>
          <option value="WA">WA</option>
          <option value="TLE">TLE</option>
          <option value="MLE">MLE</option>
          <option value="RTE,IR">Runtime / IR</option>
          <option value="CE,IE">CE / IE</option>
          <option value="AB">AB</option>
        </select>
        <select v-model="language" class="adm-select" aria-label="Ngôn ngữ">
          <option value="">Mọi ngôn ngữ</option>
          <option v-for="item in languageData?.languages || []" :key="item.id" :value="item.key">{{ item.name }}</option>
        </select>
        <UButton v-if="hasFilters" icon="i-lucide-filter-x" color="neutral" variant="ghost" size="sm" label="Xóa lọc" @click="resetFilters" />
      </div>

      <div v-if="selectedIds.length" class="adm-bulkbar">
        <strong>{{ selectedIds.length }} bài đã chọn</strong>
        <UButton icon="i-lucide-rotate-cw" size="xs" label="Chấm lại" :loading="bulkRunning" @click="rejudgeSelected" />
        <UButton color="neutral" variant="ghost" size="xs" label="Bỏ chọn" @click="selectedIds = []" />
      </div>

      <UAlert v-if="error" color="error" variant="soft" title="Không thể tải bài nộp" :description="error.message" class="m-3" />

      <div class="adm-table-wrap">
        <table class="adm-table">
          <thead>
            <tr>
              <th class="sub-check"><input type="checkbox" :checked="allRowsSelected" aria-label="Chọn tất cả" @change="toggleAll"></th>
              <th>ID / Thời gian</th>
              <th>Người dùng</th>
              <th>Bài tập</th>
              <th>Ngôn ngữ</th>
              <th>Kết quả</th>
              <th>Điểm</th>
              <th>Tài nguyên</th>
              <th />
            </tr>
          </thead>
          <tbody>
            <tr v-for="submission in data?.submissions || []" :key="submission.id" :class="{ 'adm-row--selected': selectedIds.includes(submission.id) }">
              <td class="sub-check"><input type="checkbox" :checked="selectedIds.includes(submission.id)" :aria-label="`Chọn bài nộp ${submission.id}`" @change="toggleSelected(submission.id)"></td>
              <td>
                <NuxtLink :to="`/admin/submissions/${submission.id}`" class="adm-link">#{{ submission.id }}</NuxtLink>
                <span class="adm-subtext">{{ formatDate(submission.date) }}</span>
              </td>
              <td>
                <NuxtLink :to="`/admin/users?search=${submission.user_username}`" class="adm-link">{{ submission.user_username }}</NuxtLink>
              </td>
              <td>
                <NuxtLink :to="`/admin/problems/${submission.problem_code}`" class="adm-link">{{ submission.problem_code }}</NuxtLink>
                <span class="adm-subtext sub-prob-name">{{ submission.problem_name }}</span>
              </td>
              <td class="adm-mono">{{ submission.language_key }}</td>
              <td><AdminStatusBadge :status="stateOf(submission)" /></td>
              <td class="adm-num">
                <strong>{{ submission.points ?? '—' }}</strong>
                <span class="adm-subtext">/ {{ submission.problem_points }}</span>
              </td>
              <td class="adm-num">
                <span>{{ formatTime(submission.time) }}</span>
                <span class="adm-subtext">{{ formatMemory(submission.memory) }}</span>
              </td>
              <td>
                <div class="adm-actions">
                  <UButton :to="`/admin/submissions/${submission.id}`" icon="i-lucide-eye" color="neutral" variant="ghost" size="xs" title="Chi tiết" />
                  <UButton icon="i-lucide-rotate-cw" color="neutral" variant="ghost" size="xs" title="Chấm lại" :loading="actionIds.includes(submission.id)" @click="rejudgeOne(submission)" />
                  <UButton v-if="canAbort(submission)" icon="i-lucide-square" color="error" variant="ghost" size="xs" title="Hủy chấm" :loading="actionIds.includes(submission.id)" @click="abortOne(submission)" />
                </div>
              </td>
            </tr>
            <tr v-if="!pending && !data?.submissions.length">
              <td colspan="9" class="adm-empty"><strong>Không có bài nộp phù hợp</strong><span>Thử đổi hoặc xóa bớt bộ lọc.</span></td>
            </tr>
            <tr v-if="pending && !data">
              <td colspan="9" class="adm-empty">Đang tải...</td>
            </tr>
          </tbody>
        </table>
      </div>

      <footer class="adm-pagination">
        <span>{{ data?.total || 0 }} bài nộp</span>
        <div>
          <UButton icon="i-lucide-chevron-left" color="neutral" variant="ghost" size="xs" :disabled="page <= 1 || pending" @click="page--" />
          <span>Trang {{ page }} / {{ pageCount }}</span>
          <UButton icon="i-lucide-chevron-right" color="neutral" variant="ghost" size="xs" :disabled="page >= pageCount || pending" @click="page++" />
        </div>
      </footer>
    </section>
  </div>
</template>

<style scoped>
.sub-check { width: 36px; text-align: center !important; }
.sub-check input { accent-color: var(--ui-primary); }
.sub-prob-name { max-width: 210px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
</style>
