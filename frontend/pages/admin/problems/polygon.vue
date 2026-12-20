<script setup lang="ts">
type PolygonMode = 'import' | 'update'
type PolygonStatus = 'queued' | 'extracting' | 'converting' | 'verifying' | 'done' | 'error'

interface PolygonEnqueueResponse {
  task_id: number
  problem_code: string
  mode: PolygonMode
  status: PolygonStatus
  ws_topic: string
}

interface PolygonTaskSummary {
  code?: string
  title?: string
  time_limit?: number
  memory_limit?: number
  test_count?: number
  groups?: Array<{ name: string; points: number; dependencies?: string[] }>
  samples_count?: number
  has_testlib?: boolean
  statement_language?: string
  statement_images?: string[]
  files_written?: number
  files_skipped?: number
  quota_delta?: number
  total_bytes?: number
}

interface PolygonTaskResponse {
  id: number
  problem_code: string
  requested_by?: number
  mode: PolygonMode
  status: PolygonStatus
  progress: number
  summary?: PolygonTaskSummary
  error_message?: string
  ws_topic: string
  created_at: string
  updated_at: string
}

interface PolygonWSMessage {
  task_id: number
  stage: PolygonStatus
  progress: number
  message?: string
}

useHead({ title: 'Nhập / Cập nhật Polygon' })

const route = useRoute()
const api = useApi()
const toast = useToast()

const initialCode = typeof route.query.code === 'string' ? route.query.code : ''
const mode = ref<PolygonMode>(initialCode ? 'update' : 'import')
const problemCode = ref(initialCode)
const selectedFile = ref<File | null>(null)
const fileInput = ref<HTMLInputElement | null>(null)
const dragActive = ref(false)
const isSubmitting = ref(false)

const activeTaskId = ref<number | null>(null)
const taskStatus = ref<PolygonStatus | null>(null)
const taskProgress = ref(0)
const taskMessage = ref('')
const taskError = ref('')
const taskSummary = ref<PolygonTaskSummary | null>(null)
const resolvedCode = ref('')
const wsConnected = ref(false)
const usingPolling = ref(false)

let socket: WebSocket | null = null
let pollTimer: ReturnType<typeof setInterval> | null = null
let disposed = false

const MAX_UPLOAD_BYTES = 128 * 1024 * 1024
const CODE_PATTERN = /^[a-zA-Z0-9_]{1,32}$/

const isTerminal = computed(() => taskStatus.value === 'done' || taskStatus.value === 'error')
const canSubmit = computed(() => {
  if (isSubmitting.value || !selectedFile.value) return false
  if (mode.value === 'update') return CODE_PATTERN.test(problemCode.value.trim())
  const trimmed = problemCode.value.trim()
  return trimmed === '' || CODE_PATTERN.test(trimmed)
})

const stageLabel = computed(() => {
  const labels: Record<PolygonStatus, string> = {
    queued: 'Đang xếp hàng',
    extracting: 'Đang giải nén archive',
    converting: 'Đang chuyển đổi & lưu trữ',
    verifying: 'Đang kiểm tra',
    done: 'Hoàn tất',
    error: 'Thất bại',
  }
  return taskStatus.value ? labels[taskStatus.value] : ''
})

function formatBytes(bytes: number) {
  const abs = Math.abs(bytes)
  const sign = bytes < 0 ? '-' : ''
  if (abs < 1024) return `${sign}${abs} B`
  if (abs < 1024 * 1024) return `${sign}${(abs / 1024).toFixed(1)} KB`
  return `${sign}${(abs / 1024 / 1024).toFixed(2)} MB`
}

function selectFile(file: File | undefined) {
  if (!file) return
  if (!file.name.toLowerCase().endsWith('.zip')) {
    toast.add({ title: 'Sai định dạng', description: 'Chỉ chấp nhận file nén Polygon .zip.', color: 'warning' })
    return
  }
  if (file.size > MAX_UPLOAD_BYTES) {
    toast.add({ title: 'File quá lớn', description: 'Giới hạn tải lên là 128 MB.', color: 'warning' })
    return
  }
  selectedFile.value = file
}

function onFileChange(event: Event) {
  selectFile((event.target as HTMLInputElement).files?.[0])
}

function onDrop(event: DragEvent) {
  dragActive.value = false
  selectFile(event.dataTransfer?.files?.[0])
}

function stopPolling() {
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
  usingPolling.value = false
}

function closeSocket() {
  if (socket) {
    socket.onopen = null
    socket.onmessage = null
    socket.onerror = null
    socket.onclose = null
    socket.close()
    socket = null
  }
  wsConnected.value = false
}

function stopTracking() {
  stopPolling()
  closeSocket()
}

async function fetchTaskStatus(taskId: number) {
  try {
    const task = await api.get<PolygonTaskResponse>(`/polygon/tasks/${taskId}`)
    if (activeTaskId.value !== taskId || disposed) return
    taskStatus.value = task.status
    taskProgress.value = task.progress
    taskError.value = task.error_message || ''
    if (task.problem_code) resolvedCode.value = task.problem_code
    if (task.summary && Object.keys(task.summary).length > 0) {
      taskSummary.value = task.summary
    }
    if (task.status === 'done') {
      stopTracking()
      toast.add({
        title: mode.value === 'import' ? 'Nhập bài Polygon hoàn tất' : 'Cập nhật Polygon hoàn tất',
        description: resolvedCode.value || undefined,
        color: 'success',
      })
    } else if (task.status === 'error') {
      stopTracking()
      toast.add({
        title: 'Xử lý Polygon thất bại',
        description: task.error_message || undefined,
        color: 'error',
      })
    }
  } catch (caught: unknown) {
    if (activeTaskId.value !== taskId || disposed) return
    taskMessage.value = caught instanceof Error ? caught.message : 'Không thể lấy trạng thái tác vụ.'
  }
}

function startPollingFallback(taskId: number) {
  if (disposed || isTerminal.value || pollTimer) return
  usingPolling.value = true
  void fetchTaskStatus(taskId)
  pollTimer = setInterval(() => {
    if (disposed || activeTaskId.value !== taskId || isTerminal.value) {
      stopPolling()
      return
    }
    void fetchTaskStatus(taskId)
  }, 2000)
}

function connectWebSocket(taskId: number) {
  if (!import.meta.client || disposed) return
  closeSocket()
  const isDev = import.meta.dev
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:'
  const host = isDev ? 'localhost:8080' : location.host
  const url = `${proto}//${host}/ws/polygon/${taskId}`

  try {
    socket = new WebSocket(url)
  } catch {
    startPollingFallback(taskId)
    return
  }

  socket.onopen = () => {
    if (activeTaskId.value !== taskId || disposed) {
      closeSocket()
      return
    }
    wsConnected.value = true
    stopPolling()
    void fetchTaskStatus(taskId)
  }

  socket.onmessage = (event) => {
    if (activeTaskId.value !== taskId || disposed) return
    try {
      const msg = JSON.parse(event.data as string) as PolygonWSMessage
      if (msg.stage) taskStatus.value = msg.stage
      if (typeof msg.progress === 'number') taskProgress.value = msg.progress
      if (msg.message) taskMessage.value = msg.message
      if (msg.stage === 'done' || msg.stage === 'error') {
        void fetchTaskStatus(taskId)
      }
    } catch {
      // Ignore malformed frames and rely on REST state.
    }
  }

  socket.onerror = () => {
    wsConnected.value = false
    startPollingFallback(taskId)
  }

  socket.onclose = () => {
    wsConnected.value = false
    socket = null
    if (!disposed && !isTerminal.value && activeTaskId.value === taskId) {
      startPollingFallback(taskId)
    }
  }
}

async function submitPackage() {
  if (!selectedFile.value || !canSubmit.value) return
  const code = problemCode.value.trim()
  if (mode.value === 'update' && !CODE_PATTERN.test(code)) {
    toast.add({ title: 'Mã bài không hợp lệ', description: 'Chỉ gồm 1-32 ký tự chữ, số, dấu gạch dưới.', color: 'warning' })
    return
  }

  stopTracking()
  isSubmitting.value = true
  taskError.value = ''
  taskMessage.value = ''
  taskSummary.value = null
  taskProgress.value = 0
  taskStatus.value = null
  activeTaskId.value = null
  resolvedCode.value = code

  try {
    const form = new FormData()
    form.append('file', selectedFile.value)
    if (mode.value === 'import' && code) {
      form.append('code', code)
    }

    const endpoint = mode.value === 'import'
      ? '/problems/import-polygon'
      : `/problems/${encodeURIComponent(code)}/update-polygon`

    const res = await api.upload<PolygonEnqueueResponse>(endpoint, form)
    activeTaskId.value = res.task_id
    taskStatus.value = res.status || 'queued'
    taskProgress.value = 0
    if (res.problem_code) resolvedCode.value = res.problem_code

    toast.add({
      title: 'Đã đưa gói Polygon vào hàng đợi',
      description: `Tác vụ #${res.task_id}`,
      color: 'success',
    })

    connectWebSocket(res.task_id)
    // Start immediate REST check in case the worker finishes before WS connects.
    void fetchTaskStatus(res.task_id)
  } catch (caught: unknown) {
    taskStatus.value = 'error'
    taskError.value = caught instanceof Error ? caught.message : 'Không thể tải gói Polygon.'
    toast.add({
      title: 'Tải lên thất bại',
      description: taskError.value,
      color: 'error',
    })
  } finally {
    isSubmitting.value = false
  }
}

onBeforeUnmount(() => {
  disposed = true
  stopTracking()
})
</script>

<template>
  <div>
    <AdminPageHeader
      title="Nhập / Cập nhật Polygon"
      description="Tải gói ZIP Codeforces Polygon vào hàng đợi nền bền vững, tự động bỏ qua file không đổi khi cập nhật."
    >
      <template #actions>
        <UButton to="/admin/problems" icon="i-lucide-arrow-left" color="neutral" variant="outline" size="sm" label="Danh sách bài" />
      </template>
    </AdminPageHeader>

    <div class="grid gap-6 lg:grid-cols-2">
      <section class="rounded-lg border border-default bg-default p-5 space-y-5">
        <div class="flex gap-2">
          <UButton
            :color="mode === 'import' ? 'primary' : 'neutral'"
            :variant="mode === 'import' ? 'solid' : 'outline'"
            size="sm"
            icon="i-lucide-file-plus"
            label="Nhập bài mới"
            @click="mode = 'import'"
          />
          <UButton
            :color="mode === 'update' ? 'primary' : 'neutral'"
            :variant="mode === 'update' ? 'solid' : 'outline'"
            size="sm"
            icon="i-lucide-refresh-cw"
            label="Cập nhật bài có sẵn"
            @click="mode = 'update'"
          />
        </div>

        <div class="space-y-1.5">
          <label class="text-sm font-medium">
            Mã bài
            <span v-if="mode === 'import'" class="text-xs text-muted font-normal">(tùy chọn — để trống sẽ lấy short-name trong problem.xml)</span>
            <span v-else class="text-xs text-error">*</span>
          </label>
          <UInput
            v-model="problemCode"
            placeholder="vd: sum_ab"
            icon="i-lucide-hash"
            :disabled="isSubmitting"
          />
          <p v-if="problemCode.trim() && !CODE_PATTERN.test(problemCode.trim())" class="text-xs text-error">
            Mã bài gồm 1-32 ký tự chữ, số hoặc dấu gạch dưới.
          </p>
        </div>

        <div
          class="rounded-lg border-2 border-dashed p-6 text-center transition-colors cursor-pointer"
          :class="dragActive ? 'border-primary bg-primary/5' : 'border-default hover:border-primary/60'"
          @dragover.prevent="dragActive = true"
          @dragleave.prevent="dragActive = false"
          @drop.prevent="onDrop"
          @click="fileInput?.click()"
        >
          <input
            ref="fileInput"
            type="file"
            accept=".zip,application/zip"
            class="hidden"
            @change="onFileChange"
          >
          <UIcon name="i-lucide-upload-cloud" class="size-8 mx-auto text-muted mb-2" />
          <p v-if="!selectedFile" class="text-sm text-muted">
            Kéo thả file Polygon <span class="font-mono">.zip</span> vào đây hoặc nhấn để chọn (tối đa 128 MB).
          </p>
          <div v-else class="space-y-1">
            <p class="text-sm font-medium">{{ selectedFile.name }}</p>
            <p class="text-xs text-muted">{{ formatBytes(selectedFile.size) }}</p>
          </div>
        </div>

        <UAlert
          v-if="mode === 'import'"
          color="neutral"
          variant="soft"
          icon="i-lucide-shield-check"
          title="Chống ghi đè trùng mã"
          description="Nếu mã bài đã tồn tại, tác vụ sẽ dừng an toàn thay vì ghi đè test data cũ."
        />
        <UAlert
          v-else
          color="neutral"
          variant="soft"
          icon="i-lucide-fingerprint"
          title="Cập nhật gia tăng SHA-256"
          description="Các file trùng băm sẽ được bỏ qua để tiết kiệm I/O, hạn mức dung lượng và cache."
        />

        <div class="flex items-center justify-end gap-2">
          <UButton
            v-if="selectedFile"
            color="neutral"
            variant="ghost"
            size="sm"
            label="Xóa file"
            :disabled="isSubmitting"
            @click="selectedFile = null; if (fileInput) fileInput.value = ''"
          />
          <UButton
            color="primary"
            icon="i-lucide-play"
            :loading="isSubmitting"
            :disabled="!canSubmit"
            :label="mode === 'import' ? 'Bắt đầu nhập' : 'Bắt đầu cập nhật'"
            @click="submitPackage"
          />
        </div>
      </section>

      <section class="rounded-lg border border-default bg-default p-5 space-y-4">
        <div class="flex items-center justify-between gap-2">
          <h2 class="text-base font-semibold">Tiến độ xử lý</h2>
          <div class="flex items-center gap-2 text-xs text-muted">
            <span v-if="activeTaskId" class="font-mono">#{{ activeTaskId }}</span>
            <span v-if="activeTaskId && !isTerminal" class="inline-flex items-center gap-1">
              <span
                class="inline-block size-2 rounded-full"
                :class="wsConnected ? 'bg-success' : 'bg-warning'"
              />
              {{ wsConnected ? 'WebSocket trực tiếp' : (usingPolling ? 'Polling dự phòng' : 'Đang kết nối') }}
            </span>
          </div>
        </div>

        <div v-if="!taskStatus" class="py-12 text-center text-sm text-muted">
          Chưa có tác vụ nào đang chạy. Chọn file Polygon và bấm bắt đầu.
        </div>

        <template v-else>
          <div class="space-y-2">
            <div class="flex items-center justify-between text-sm">
              <span class="font-medium">{{ stageLabel }}</span>
              <span class="font-mono text-muted">{{ taskProgress }}%</span>
            </div>
            <div class="h-2.5 w-full overflow-hidden rounded-full bg-elevated">
              <div
                class="h-full transition-all duration-300"
                :class="taskStatus === 'error' ? 'bg-error' : (taskStatus === 'done' ? 'bg-success' : 'bg-primary')"
                :style="{ width: `${Math.max(0, Math.min(100, taskProgress))}%` }"
              />
            </div>
            <p v-if="taskMessage && !taskError" class="text-xs text-muted">{{ taskMessage }}</p>
          </div>

          <UAlert
            v-if="taskError"
            color="error"
            variant="soft"
            icon="i-lucide-alert-triangle"
            title="Lỗi xử lý"
            :description="taskError"
          />

          <div v-if="taskSummary" class="rounded-md border border-default bg-elevated/40 p-4 space-y-2 text-sm">
            <div class="flex justify-between">
              <span class="text-muted">Mã bài</span>
              <span class="font-mono font-medium">{{ taskSummary.code || resolvedCode }}</span>
            </div>
            <div v-if="taskSummary.title" class="flex justify-between gap-4">
              <span class="text-muted">Tiêu đề</span>
              <span class="text-right font-medium">{{ taskSummary.title }}</span>
            </div>
            <div class="flex justify-between">
              <span class="text-muted">Giới hạn</span>
              <span class="font-mono">{{ taskSummary.time_limit }}s / {{ taskSummary.memory_limit }} KB</span>
            </div>
            <div class="flex justify-between">
              <span class="text-muted">Test / Mẫu</span>
              <span class="font-mono">{{ taskSummary.test_count ?? 0 }} / {{ taskSummary.samples_count ?? 0 }}</span>
            </div>
            <div class="flex justify-between">
              <span class="text-muted">File ghi / Bỏ qua (SHA-256)</span>
              <span class="font-mono">{{ taskSummary.files_written ?? 0 }} / {{ taskSummary.files_skipped ?? 0 }}</span>
            </div>
            <div v-if="typeof taskSummary.quota_delta === 'number'" class="flex justify-between">
              <span class="text-muted">Biến động dung lượng</span>
              <span class="font-mono">{{ formatBytes(taskSummary.quota_delta) }}</span>
            </div>
            <div v-if="taskSummary.has_testlib" class="flex justify-between">
              <span class="text-muted">Testlib</span>
              <span class="text-success font-medium">Có phát hiện testlib.h</span>
            </div>
          </div>

          <div v-if="taskStatus === 'done' && (taskSummary?.code || resolvedCode)" class="flex flex-wrap gap-2 pt-2">
            <UButton
              :to="`/admin/problems/${encodeURIComponent(taskSummary?.code || resolvedCode)}`"
              color="primary"
              size="sm"
              icon="i-lucide-pencil"
              label="Mở bài tập"
            />
            <UButton
              :to="`/admin/problems/${encodeURIComponent(taskSummary?.code || resolvedCode)}/testdata`"
              color="neutral"
              variant="outline"
              size="sm"
              icon="i-lucide-database"
              label="Xem test data"
            />
            <UButton
              :href="`/api/v1/problems/${encodeURIComponent(taskSummary?.code || resolvedCode)}/pdf`"
              target="_blank"
              color="neutral"
              variant="soft"
              size="sm"
              icon="i-lucide-file-text"
              label="Xem PDF"
            />
          </div>
        </template>
      </section>
    </div>
  </div>
</template>
