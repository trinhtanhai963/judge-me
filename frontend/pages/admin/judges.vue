<script setup lang="ts">
import type { JudgeCreateResponse, JudgeListItem, JudgeListResponse } from '~/types/api'

useHead({ title: 'Máy chấm' })

const api = useApi()
const toast = useToast()
const filter = ref<'all' | 'online' | 'offline' | 'disabled'>('all')
const actionNames = ref<string[]>([])

const createOpen = ref(false)
const creating = ref(false)
const createForm = reactive({
  name: '',
  workers: 1,
  tier: 1,
  description: '',
  auth_key: '',
})
const createdCredentials = ref<{ name: string; workers: number; names: string[]; auth_key: string } | null>(null)

const { data, pending, error, refresh } = await useAsyncData<JudgeListResponse>('admin-judges', () => api.get('/judges'))

const judges = computed(() => (data.value?.judges || []).filter((judge) => {
  if (filter.value === 'online') return judge.online && !judge.disabled
  if (filter.value === 'offline') return !judge.online && !judge.disabled
  if (filter.value === 'disabled') return judge.disabled
  return true
}))

const metrics = computed(() => ({
  total: data.value?.judges.length || 0,
  online: data.value?.judges.filter(judge => judge.online).length || 0,
  offline: data.value?.judges.filter(judge => !judge.online && !judge.disabled).length || 0,
  disabled: data.value?.judges.filter(judge => judge.disabled).length || 0,
}))

let pollTimer: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  pollTimer = setInterval(() => {
    if (document.visibilityState === 'visible' && !actionNames.value.length) refresh()
  }, 5_000)
})
onBeforeUnmount(() => { if (pollTimer) clearInterval(pollTimer) })

function formatUptime(seconds: number | null) {
  if (seconds === null) return '—'
  const days = Math.floor(seconds / 86400)
  const hours = Math.floor((seconds % 86400) / 3600)
  const minutes = Math.floor((seconds % 3600) / 60)
  if (days) return `${days}d ${hours}h`
  if (hours) return `${hours}h ${minutes}m`
  return `${minutes}m`
}

function formatPing(value: number | null) {
  return value === null ? '—' : `${Math.round(value * 1000)} ms`
}

function statusLabel(judge: JudgeListItem) {
  if (judge.disabled) return 'Đã tắt'
  if (judge.online) return 'Online'
  return 'Offline'
}

function statusTone(judge: JudgeListItem) {
  if (judge.disabled) return 'danger'
  if (judge.online) return 'success'
  return 'neutral'
}

async function toggleDisabled(judge: JudgeListItem) {
  const disabled = !judge.disabled
  if (disabled && !window.confirm(`Vô hiệu hóa máy chấm ${judge.name}?`)) return
  actionNames.value.push(judge.name)
  try {
    await api.post(`/judges/${encodeURIComponent(judge.name)}/disable`, { disabled })
    toast.add({ title: disabled ? 'Đã vô hiệu hóa máy chấm' : 'Đã kích hoạt máy chấm', description: judge.name, color: 'success' })
    await refresh()
  } catch (caught: unknown) {
    toast.add({ title: 'Không thể đổi trạng thái', description: caught instanceof Error ? caught.message : undefined, color: 'error' })
  } finally {
    actionNames.value = actionNames.value.filter(name => name !== judge.name)
  }
}

async function disconnect(judge: JudgeListItem) {
  if (!window.confirm(`Ngắt kết nối máy chấm ${judge.name}? Bài đang chấm có thể chuyển sang lỗi nội bộ.`)) return
  actionNames.value.push(judge.name)
  try {
    await api.post(`/judges/${encodeURIComponent(judge.name)}/disconnect?force=true`, {})
    toast.add({ title: 'Đã gửi yêu cầu ngắt kết nối', description: judge.name, color: 'success' })
    await refresh()
  } catch (caught: unknown) {
    toast.add({ title: 'Không thể ngắt kết nối', description: caught instanceof Error ? caught.message : undefined, color: 'error' })
  } finally {
    actionNames.value = actionNames.value.filter(name => name !== judge.name)
  }
}

const workerPreviewHint = computed(() => {
  const count = Math.max(1, Math.min(32, Number(createForm.workers) || 1))
  const base = createForm.name.trim() || 'hgoj'
  if (count <= 1) return '1 máy chấm đơn'
  return `Tạo ${base}-1 .. ${base}-${count}`
})

async function createJudge() {
  const name = createForm.name.trim()
  if (!name) return
  const workers = Math.max(1, Math.min(32, Number(createForm.workers) || 1))
  creating.value = true
  try {
    const payload: Record<string, unknown> = {
      name,
      workers,
      tier: Number(createForm.tier) || 1,
      description: createForm.description.trim() || undefined,
    }
    if (createForm.auth_key.trim()) {
      payload.auth_key = createForm.auth_key.trim()
    }
    const res = await api.post<JudgeCreateResponse>('/judges', payload)
    const createdNames = res.judges?.length ? res.judges.map(j => j.name) : [res.judge.name]
    const resolvedWorkers = res.workers || createdNames.length
    const resolvedName = res.name || (resolvedWorkers > 1 ? name : res.judge.name)
    createdCredentials.value = {
      name: resolvedName,
      workers: resolvedWorkers,
      names: createdNames,
      auth_key: res.auth_key,
    }
    createForm.name = ''
    createForm.workers = 1
    createForm.tier = 1
    createForm.description = ''
    createForm.auth_key = ''
    createOpen.value = false
    toast.add({
      title: resolvedWorkers > 1 ? `Đã tạo cụm ${resolvedWorkers} máy chấm` : 'Đã tạo máy chấm',
      description: createdNames.join(', '),
      color: 'success',
    })
    await refresh()
  } catch (caught: unknown) {
    toast.add({ title: 'Không thể tạo máy chấm', description: caught instanceof Error ? caught.message : undefined, color: 'error' })
  } finally {
    creating.value = false
  }
}

async function deleteJudge(judge: JudgeListItem) {
  if (!window.confirm(`Xóa vĩnh viễn máy chấm ${judge.name}?`)) return
  actionNames.value.push(judge.name)
  try {
    await api.del(`/judges/${encodeURIComponent(judge.name)}`)
    toast.add({ title: 'Đã xóa máy chấm', description: judge.name, color: 'success' })
    await refresh()
  } catch (caught: unknown) {
    toast.add({ title: 'Không thể xóa máy chấm', description: caught instanceof Error ? caught.message : undefined, color: 'error' })
  } finally {
    actionNames.value = actionNames.value.filter(name => name !== judge.name)
  }
}

const judgeEnvSnippet = computed(() => {
  if (!createdCredentials.value) return ''
  return [
    'BRIDGE_HOST=127.0.0.1',
    'BRIDGE_PORT=1506',
    'PROBLEMS_DIR=/opt/judge-me/problems',
    '',
    `JUDGE_ID=${createdCredentials.value.name}`,
    `JUDGE_KEY=${createdCredentials.value.auth_key}`,
    `JUDGE_WORKERS=${createdCredentials.value.workers}`,
  ].join('\n')
})

async function copyText(text: string, label: string) {
  try {
    await navigator.clipboard.writeText(text)
    toast.add({ title: `Đã sao chép ${label}`, color: 'success' })
  } catch {
    toast.add({ title: 'Không thể sao chép tự động', color: 'warning' })
  }
}
</script>

<template>
  <div>
    <AdminPageHeader title="Máy chấm" description="Kết nối, tải và hàng đợi (tự cập nhật 5s).">
      <template #actions>
        <UButton icon="i-lucide-plus" color="primary" size="sm" label="Thêm máy chấm" @click="createOpen = !createOpen" />
        <UButton icon="i-lucide-refresh-cw" color="neutral" variant="outline" size="sm" label="Làm mới" :loading="pending" @click="() => refresh()" />
      </template>
    </AdminPageHeader>

    <section v-if="createOpen" class="adm-card judge-create-card">
      <div class="judge-create-header">
        <strong>Đăng ký máy chấm mới</strong>
        <UButton icon="i-lucide-x" color="neutral" variant="ghost" size="xs" @click="createOpen = false" />
      </div>
      <form class="judge-create-form" @submit.prevent="createJudge">
        <UFormField label="Tên máy chấm" required hint="2–50 ký tự (chữ, số, ., _, -)">
          <UInput v-model="createForm.name" placeholder="hgoj" class="w-full" required />
        </UFormField>
        <UFormField label="Số luồng" required :hint="workerPreviewHint">
          <UInput v-model.number="createForm.workers" type="number" min="1" max="32" class="w-full" />
        </UFormField>
        <UFormField label="Tier" required>
          <UInput v-model.number="createForm.tier" type="number" min="1" class="w-full" />
        </UFormField>
        <UFormField label="Mô tả">
          <UInput v-model="createForm.description" placeholder="Tùy chọn" class="w-full" />
        </UFormField>
        <UFormField label="Auth key" hint="Tự sinh nếu trống">
          <UInput v-model="createForm.auth_key" placeholder="Tự sinh nếu trống" class="w-full adm-mono" />
        </UFormField>
        <div class="judge-create-actions">
          <UButton type="button" color="neutral" variant="ghost" size="sm" label="Hủy" @click="createOpen = false" />
          <UButton type="submit" icon="i-lucide-save" size="sm" label="Tạo máy chấm" :loading="creating" />
        </div>
      </form>
    </section>

    <section v-if="createdCredentials" class="adm-card judge-secret-card">
      <div class="judge-secret-header">
        <div>
          <strong v-if="createdCredentials.workers > 1">
            Auth key chung cho {{ createdCredentials.workers }} luồng: {{ createdCredentials.names.join(', ') }} (chỉ hiển thị một lần)
          </strong>
          <strong v-else>
            Auth key cho {{ createdCredentials.name }} (chỉ hiển thị một lần)
          </strong>
          <p>Dán vào phần <code>.env</code> của stack <code>compose.judge.yaml</code> trên Dockge.</p>
        </div>
        <div class="adm-actions">
          <UButton icon="i-lucide-copy" size="xs" variant="outline" label="Sao chép .env" @click="copyText(judgeEnvSnippet, '.env')" />
          <UButton icon="i-lucide-key" size="xs" variant="outline" label="Sao chép key" @click="copyText(createdCredentials.auth_key, 'auth key')" />
          <UButton icon="i-lucide-x" color="neutral" variant="ghost" size="xs" @click="createdCredentials = null" />
        </div>
      </div>
      <pre class="judge-snippet">{{ judgeEnvSnippet }}</pre>
    </section>

    <div class="adm-metrics">
      <AdminMetric label="Đang kết nối" :value="data?.connected || 0" :hint="`${metrics.total} đã đăng ký`" :tone="data?.connected ? 'success' : 'danger'" />
      <AdminMetric label="Hàng đợi" :value="data?.queued || 0" hint="Đang chờ chấm" :tone="data?.queued ? 'warning' : 'neutral'" />
      <AdminMetric label="Ngoại tuyến" :value="metrics.offline" hint="Không tính máy tắt" :tone="metrics.offline ? 'warning' : 'neutral'" />
      <AdminMetric label="Vô hiệu hóa" :value="metrics.disabled" hint="Không nhận bài" :tone="metrics.disabled ? 'danger' : 'neutral'" />
    </div>

    <section class="adm-card judge-card-wrap">
      <div class="adm-toolbar judge-toolbar">
        <div class="judge-filters">
          <button
            v-for="item in [
              { value: 'all', label: 'Tất cả', count: metrics.total },
              { value: 'online', label: 'Online', count: metrics.online },
              { value: 'offline', label: 'Offline', count: metrics.offline },
              { value: 'disabled', label: 'Đã tắt', count: metrics.disabled },
            ]"
            :key="item.value"
            type="button"
            :class="{ 'judge-filter--active': filter === item.value }"
            @click="filter = item.value as typeof filter"
          >
            {{ item.label }} ({{ item.count }})
          </button>
        </div>
      </div>

      <UAlert v-if="error" color="error" variant="soft" title="Không thể tải trạng thái máy chấm" :description="error.message" class="m-3" />

      <div class="adm-table-wrap">
        <table class="adm-table">
          <thead>
            <tr>
              <th>Tên máy chấm</th>
              <th>Trạng thái</th>
              <th>Tier</th>
              <th>Ping</th>
              <th>Tải</th>
              <th>Uptime</th>
              <th aria-label="Thao tác" />
            </tr>
          </thead>
          <tbody>
            <tr v-for="judge in judges" :key="judge.id">
              <td>
                <strong class="adm-mono">{{ judge.name }}</strong>
                <span class="adm-subtext">{{ judge.description || '—' }}</span>
              </td>
              <td>
                <span class="adm-pill" :data-tone="statusTone(judge)">{{ statusLabel(judge) }}</span>
              </td>
              <td class="adm-num">{{ judge.tier ?? '—' }}</td>
              <td class="adm-num">{{ judge.online ? formatPing(judge.ping) : '—' }}</td>
              <td class="adm-num">{{ judge.online && judge.load !== null ? `${(judge.load * 100).toFixed(0)}%` : '—' }}</td>
              <td class="adm-num">{{ judge.online ? formatUptime(judge.uptime) : '—' }}</td>
              <td>
                <div class="adm-actions">
                  <UButton
                    v-if="judge.online"
                    icon="i-lucide-unplug"
                    color="error"
                    variant="ghost"
                    size="xs"
                    label="Ngắt kết nối"
                    :loading="actionNames.includes(judge.name)"
                    @click="disconnect(judge)"
                  />
                  <UButton
                    :icon="judge.disabled ? 'i-lucide-power' : 'i-lucide-ban'"
                    :color="judge.disabled ? 'success' : 'neutral'"
                    variant="outline"
                    size="xs"
                    :label="judge.disabled ? 'Kích hoạt' : 'Vô hiệu hóa'"
                    :loading="actionNames.includes(judge.name)"
                    @click="toggleDisabled(judge)"
                  />
                  <UButton
                    icon="i-lucide-trash-2"
                    color="error"
                    variant="ghost"
                    size="xs"
                    label="Xóa"
                    :loading="actionNames.includes(judge.name)"
                    @click="deleteJudge(judge)"
                  />
                </div>
              </td>
            </tr>
            <tr v-if="!pending && !judges.length">
              <td colspan="7" class="adm-empty">
                <strong>Không có máy chấm phù hợp</strong>
                <span>Chọn bộ lọc khác để xem danh sách.</span>
              </td>
            </tr>
            <tr v-if="pending && !data">
              <td colspan="7" class="adm-empty">Đang tải...</td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
  </div>
</template>

<style scoped>
.judge-card-wrap {
  margin-top: 14px;
}

.judge-toolbar {
  justify-content: space-between;
}

.judge-filters {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

.judge-filters button {
  border: 0;
  border-radius: 6px;
  background: transparent;
  padding: 6px 12px;
  color: var(--ui-text-muted);
  font-size: 13px;
  font-weight: 500;
  cursor: pointer;
}

.judge-filters button:hover {
  background: var(--ui-bg-muted);
  color: var(--ui-text);
}

.judge-filters .judge-filter--active {
  background: color-mix(in srgb, var(--ui-primary) 10%, transparent);
  color: var(--ui-primary);
  font-weight: 600;
}

.judge-create-card,
.judge-secret-card {
  margin-bottom: 14px;
  padding: 14px 16px;
}

.judge-create-header,
.judge-secret-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 12px;
}

.judge-secret-header p {
  margin: 2px 0 0;
  color: var(--ui-text-muted);
  font-size: 12.5px;
}

.judge-create-form {
  display: grid;
  grid-template-columns: repeat(5, minmax(0, 1fr));
  gap: 12px;
  align-items: end;
}

.judge-create-actions {
  grid-column: 1 / -1;
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}

.judge-snippet {
  margin: 0;
  border: 1px solid var(--ui-border);
  border-radius: 6px;
  background: var(--ui-bg-muted);
  padding: 10px 12px;
  font-family: ui-monospace, monospace;
  font-size: 12.5px;
  line-height: 1.5;
  overflow-x: auto;
}

@media (max-width: 900px) {
  .judge-create-form {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 560px) {
  .judge-create-form {
    grid-template-columns: 1fr;
  }
}
</style>
