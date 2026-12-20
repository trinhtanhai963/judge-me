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
  <div>
    <AdminPageHeader
      title="Tổng quan"
      description="Tổng quan hệ thống và bài nộp mới."
    >
      <template #actions>
        <span v-if="mounted && lastUpdated" class="overview-updated">
          Cập nhật lúc {{ lastUpdated.toLocaleTimeString('vi-VN', { hour: '2-digit', minute: '2-digit', second: '2-digit' }) }}
        </span>
        <UButton
          icon="i-lucide-refresh-cw"
          color="neutral"
          variant="outline"
          size="sm"
          :loading="pending"
          label="Làm mới"
          @click="refreshOverview"
        />
      </template>
    </AdminPageHeader>

    <UAlert
      v-if="error"
      color="error"
      variant="soft"
      icon="i-lucide-circle-alert"
      title="Không thể tải dữ liệu quản trị"
      :description="error.message"
      class="mb-4"
    />

    <div v-if="pending && !data" class="adm-metrics">
      <USkeleton v-for="index in 4" :key="index" class="h-[92px] rounded-lg" />
    </div>
    <div v-else class="adm-metrics">
      <AdminMetric
        v-for="metric in metrics"
        :key="metric.label"
        v-bind="metric"
      />
    </div>

    <div class="overview-grid">
      <section class="adm-card">
        <div class="adm-card-head">
          <div>
            <h2>Bài nộp gần đây</h2>
            <p>8 bài nộp mới nhất trên hệ thống.</p>
          </div>
          <UButton to="/admin/submissions" label="Xem tất cả" trailing-icon="i-lucide-arrow-right" color="neutral" variant="ghost" size="sm" />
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

      <aside class="overview-side">
        <section class="adm-card">
          <div class="adm-card-head">
            <div>
              <h2>Cần chú ý</h2>
            </div>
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
          </div>
        </section>

        <section class="adm-card">
          <div class="adm-card-head">
            <div>
              <h2>Thao tác nhanh</h2>
            </div>
          </div>
          <div class="overview-quick">
            <UButton to="/admin/problems/create" icon="i-lucide-plus" label="Tạo bài tập" color="neutral" variant="outline" block />
            <UButton to="/admin/contests/create" icon="i-lucide-trophy" label="Tạo kỳ thi" color="neutral" variant="outline" block />
            <UButton to="/admin/judges" icon="i-lucide-server" label="Kiểm tra máy chấm" color="neutral" variant="outline" block />
            <UButton to="/admin/organizations" icon="i-lucide-building-2" label="Quản lý tổ chức" color="neutral" variant="outline" block />
          </div>
        </section>
      </aside>
    </div>
  </div>
</template>

<style scoped>
.overview-updated {
  color: var(--ui-text-dimmed);
  font-size: 12.5px;
}

.overview-grid {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 300px;
  gap: 14px;
  margin-top: 14px;
}

.overview-side {
  display: grid;
  align-content: start;
  gap: 14px;
}

.overview-nowrap {
  white-space: nowrap;
}

.overview-list {
  display: grid;
}

.overview-list__row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  border-top: 1px solid var(--ui-border-muted);
  padding: 11px 16px;
  color: var(--ui-text);
  font-size: 13.5px;
  text-decoration: none;
}

.overview-list__row:first-child {
  border-top: 0;
}

.overview-list__row:hover {
  background: var(--ui-bg-muted);
}

.overview-quick {
  display: grid;
  gap: 8px;
  padding: 14px 16px;
}

@media (max-width: 999px) {
  .overview-grid { grid-template-columns: 1fr; }
}
</style>
