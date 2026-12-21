<script setup lang="ts">
import type { AdminOverviewResponse, SubmissionListItem } from '~/types/api'

useHead({ title: 'Tổng quan quản trị' })

const api = useApi()
const lastUpdated = ref<Date | null>(null)
const mounted = ref(false)

const { data, pending, error, refresh } = await useAsyncData<AdminOverviewResponse>(
  'admin-overview',
  async () => {
    const result = await api.get<AdminOverviewResponse>('/admin/overview')
    lastUpdated.value = new Date()
    return result
  },
)

const metrics = computed(() => data.value ? [
  {
    label: 'Người dùng',
    value: data.value.users.total,
    hint: `${data.value.users.active} hoạt động · ${data.value.users.disabled} bị khóa`,
    tone: 'neutral' as const,
  },
  {
    label: 'Bài tập',
    value: data.value.problems.total,
    hint: `${data.value.problems.private} bản nháp · ${data.value.problems.deleted} đã xóa`,
    tone: 'neutral' as const,
  },
  {
    label: 'Bài nộp hôm nay',
    value: data.value.submissions.today,
    hint: `${data.value.submissions.queued} chờ · ${data.value.submissions.grading} đang chấm`,
    tone: data.value.submissions.queued > 0 ? 'warning' as const : 'neutral' as const,
  },
  {
    label: 'Máy chấm online',
    value: data.value.judges.online,
    hint: `${data.value.judges.offline} offline · queue ${data.value.judges.queue}`,
    tone: data.value.judges.online > 0 ? 'success' as const : 'danger' as const,
  },
] : [])

const contentModels = [
  { label: 'Bài tập', to: '/admin/problems', addTo: '/admin/problems/create' },
  { label: 'Import Polygon', to: '/admin/problems/polygon', addTo: '' },
  { label: 'Kỳ thi', to: '/admin/contests', addTo: '/admin/contests/create' },
  { label: 'Bài nộp', to: '/admin/submissions', addTo: '' },
  { label: 'Bài viết', to: '/admin/posts', addTo: '' },
]

const systemModels = [
  { label: 'Máy chấm', to: '/admin/judges', addTo: '' },
  { label: 'Người dùng', to: '/admin/users', addTo: '' },
  { label: 'Tổ chức', to: '/admin/organizations', addTo: '' },
  { label: 'Cài đặt hệ thống', to: '/admin/settings', addTo: '' },
]

const attentionItems = computed(() => {
  if (!data.value) return []

  return [
    {
      label: 'Bài nộp đang chờ',
      value: data.value.submissions.queued,
      to: '/admin/submissions?status=QU',
      tone: data.value.submissions.queued > 0 ? 'warning' : 'neutral',
    },
    {
      label: 'Máy chấm ngoại tuyến',
      value: data.value.judges.offline,
      to: '/admin/judges',
      tone: data.value.judges.offline > 0 ? 'danger' : 'neutral',
    },
    {
      label: 'Lỗi chấm hôm nay (IE / CE)',
      value: data.value.submissions.failed_today,
      to: '/admin/submissions?result=IE,CE',
      tone: data.value.submissions.failed_today > 0 ? 'warning' : 'neutral',
    },
  ]
})

function submissionState(submission: SubmissionListItem) {
  return submission.status === 'D' && submission.result
    ? submission.result
    : submission.status
}

function formatDate(value: string | null) {
  if (!value) return '—'
  return new Intl.DateTimeFormat('vi-VN', {
    day: '2-digit',
    month: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
  }).format(new Date(value))
}

async function refreshOverview() {
  await refresh()
  lastUpdated.value = new Date()
}

let pollingTimer: ReturnType<typeof setInterval> | undefined

onMounted(() => {
  mounted.value = true
  pollingTimer = setInterval(() => {
    if (document.visibilityState === 'visible') refreshOverview()
  }, 15_000)
})

onBeforeUnmount(() => {
  if (pollingTimer) clearInterval(pollingTimer)
})
</script>

<template>
  <div class="wp-dash">
    <div class="wp-dash__head">
      <h1>Site quản trị hệ thống.</h1>
      <div class="wp-dash__head-actions">
        <span v-if="mounted && lastUpdated" class="overview-updated">
          Cập nhật lúc {{ lastUpdated.toLocaleTimeString('vi-VN', { hour: '2-digit', minute: '2-digit', second: '2-digit' }) }}
        </span>
        <UButton
          icon="i-lucide-refresh-cw"
          color="neutral"
          variant="outline"
          size="xs"
          :loading="pending"
          label="Làm mới"
          @click="refreshOverview"
        />
      </div>
    </div>

    <UAlert
      v-if="error"
      color="error"
      variant="soft"
      icon="i-lucide-circle-alert"
      title="Không thể tải dữ liệu quản trị"
      :description="error.message"
      class="mb-3"
    />

    <div class="wp-dash__grid">
      <div class="wp-dash__main">
        <section class="adm-card">
          <div class="adm-card-head">
            <h2>Quản lý nội dung</h2>
          </div>
          <table class="wp-model-table">
            <tbody>
              <tr v-for="item in contentModels" :key="item.to">
                <td class="wp-model-name">
                  <NuxtLink :to="item.to" class="adm-link">{{ item.label }}</NuxtLink>
                </td>
                <td class="wp-model-actions">
                  <NuxtLink v-if="item.addTo" :to="item.addTo" class="wp-action-link">
                    <UIcon name="i-lucide-plus" class="size-3" /> Thêm vào
                  </NuxtLink>
                  <NuxtLink :to="item.to" class="wp-action-link">
                    <UIcon name="i-lucide-pencil" class="size-3" /> Thay đổi
                  </NuxtLink>
                </td>
              </tr>
            </tbody>
          </table>
        </section>

        <section class="adm-card">
          <div class="adm-card-head">
            <h2>Hệ thống &amp; người dùng</h2>
          </div>
          <table class="wp-model-table">
            <tbody>
              <tr v-for="item in systemModels" :key="item.to">
                <td class="wp-model-name">
                  <NuxtLink :to="item.to" class="adm-link">{{ item.label }}</NuxtLink>
                </td>
                <td class="wp-model-actions">
                  <NuxtLink :to="item.to" class="wp-action-link">
                    <UIcon name="i-lucide-pencil" class="size-3" /> Thay đổi
                  </NuxtLink>
                </td>
              </tr>
            </tbody>
          </table>
        </section>

        <section class="adm-card">
          <div class="adm-card-head">
            <h2>Bài nộp gần đây</h2>
            <NuxtLink to="/admin/submissions" class="wp-action-link">Xem tất cả ›</NuxtLink>
          </div>

          <div class="adm-table-wrap">
            <table class="adm-table">
              <thead>
                <tr>
                  <th>ID</th>
                  <th>Người dùng</th>
                  <th>Bài tập</th>
                  <th>Kết quả</th>
                  <th>Điểm</th>
                  <th>Thời gian</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="submission in data?.recent_submissions || []" :key="submission.id">
                  <td><NuxtLink :to="`/admin/submissions/${submission.id}`" class="adm-link">#{{ submission.id }}</NuxtLink></td>
                  <td>{{ submission.user_username }}</td>
                  <td>
                    <NuxtLink :to="`/admin/problems/${submission.problem_code}`" class="adm-link">
                      {{ submission.problem_code }}
                    </NuxtLink>
                  </td>
                  <td><AdminStatusBadge :status="submissionState(submission)" /></td>
                  <td class="adm-num">{{ submission.points ?? '—' }}</td>
                  <td class="overview-nowrap">{{ formatDate(submission.date) }}</td>
                </tr>
                <tr v-if="!pending && !data?.recent_submissions?.length">
                  <td colspan="6" class="adm-empty">Chưa có bài nộp nào.</td>
                </tr>
              </tbody>
            </table>
          </div>
        </section>
      </div>

      <aside class="wp-dash__side">
        <section class="adm-card">
          <div class="adm-card-head">
            <h2>Tổng quan nhanh</h2>
          </div>
          <div v-if="pending && !data" class="wp-side-loading">
            <USkeleton v-for="index in 4" :key="index" class="h-7 rounded-sm" />
          </div>
          <div v-else class="overview-list">
            <div v-for="metric in metrics" :key="metric.label" class="overview-stat-row">
              <div>
                <div class="overview-stat-label">{{ metric.label }}</div>
                <div class="overview-stat-hint">{{ metric.hint }}</div>
              </div>
              <span class="adm-pill" :data-tone="metric.tone">{{ metric.value }}</span>
            </div>
          </div>
        </section>

        <section class="adm-card">
          <div class="adm-card-head">
            <h2>Cần chú ý</h2>
          </div>
          <div class="overview-list">
            <NuxtLink
              v-for="item in attentionItems"
              :key="item.label"
              :to="item.to"
              class="overview-list__row"
            >
              <span>{{ item.label }}</span>
              <span class="adm-pill" :data-tone="item.tone">{{ item.value }}</span>
            </NuxtLink>
            <div v-if="!pending && !attentionItems.length" class="overview-empty-note">
              Không có mục cảnh báo.
            </div>
          </div>
        </section>
      </aside>
    </div>
  </div>
</template>

<style scoped>
.wp-dash__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 12px;
}

.wp-dash__head h1 {
  margin: 0;
  color: var(--ui-text-highlighted);
  font-size: 18px;
  font-weight: 400;
  line-height: 1.25;
}

.wp-dash__head-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.overview-updated {
  color: var(--ui-text-dimmed);
  font-size: 12px;
}

.wp-dash__grid {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 284px;
  gap: 16px;
  align-items: start;
}

.wp-dash__main {
  display: grid;
  gap: 14px;
  min-width: 0;
}

.wp-dash__side {
  display: grid;
  gap: 14px;
  min-width: 0;
}

.wp-model-table {
  width: 100%;
  border-collapse: collapse;
  font-size: 12.5px;
}

.wp-model-table tr + tr td {
  border-top: 1px solid var(--ui-border-muted);
}

.wp-model-table tr:hover td {
  background: var(--ui-bg-muted);
}

.wp-model-table td {
  padding: 6px 12px;
  vertical-align: middle;
}

.wp-model-name {
  font-weight: 600;
}

.wp-model-actions {
  text-align: right;
  white-space: nowrap;
}

.wp-action-link {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  margin-left: 12px;
  color: var(--ui-primary);
  font-size: 12px;
  font-weight: 500;
  text-decoration: none;
}

.wp-action-link:hover {
  text-decoration: underline;
}

.overview-nowrap {
  white-space: nowrap;
}

.overview-list {
  display: grid;
}

.overview-stat-row,
.overview-list__row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  border-top: 1px solid var(--ui-border-muted);
  padding: 7px 12px;
  color: var(--ui-text);
  font-size: 12.5px;
  text-decoration: none;
}

.overview-stat-row:first-child,
.overview-list__row:first-child {
  border-top: 0;
}

.overview-stat-label {
  color: var(--ui-text-highlighted);
  font-weight: 600;
}

.overview-stat-hint {
  color: var(--ui-text-dimmed);
  font-size: 11.5px;
}

.overview-list__row:hover {
  background: var(--ui-bg-muted);
}

.overview-empty-note {
  padding: 10px 12px;
  color: var(--ui-text-dimmed);
  font-size: 12px;
}

.wp-side-loading {
  display: grid;
  gap: 6px;
  padding: 10px 12px;
}

@media (max-width: 960px) {
  .wp-dash__grid {
    grid-template-columns: 1fr;
  }
}
</style>
