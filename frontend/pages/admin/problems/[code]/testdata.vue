<script setup lang="ts">
import type { ProblemData, ProblemDetailResponse, ProblemTestCase, ProblemTestDataResponse } from '~/types/api'
import { autoPairTestCases, guessCompanionFile, readZipFileNames } from '~/utils/testdataAutoFill'

definePageMeta({
  layout: 'default',
})

const route = useRoute()
const api = useApi()
const { theme } = useTheme()
const code = String(route.params.code)

const notice = ref<{ tone: 'success' | 'warning' | 'error'; title: string; description?: string } | null>(null)
function notify(payload: { title: string; description?: string; color?: 'success' | 'warning' | 'error' }) {
  notice.value = {
    tone: payload.color || 'warning',
    title: payload.title,
    description: payload.description,
  }
}
const toast = { add: notify }

useHead({ title: `Test data · ${code}` })

interface EditableRow {
  uid: number
  type: 'C' | 'S' | 'E'
  input_file: string
  output_file: string
  points: number
  is_pretest: boolean
  output_prefix: number | null
  output_limit: number | null
  checker: string
  checker_args: string
  generator_args: string
  markedDelete: boolean
}

const checkerOptions = [
  { value: 'standard', label: 'Standard' },
  { value: 'bridged', label: 'Custom checker' },
  { value: 'floats', label: 'Floats' },
  { value: 'floatsabs', label: 'Floats (absolute)' },
  { value: 'floatsrel', label: 'Floats (relative)' },
  { value: 'identical', label: 'Byte identical' },
  { value: 'linecount', label: 'Line-by-line' },
]

const graderOptions = [
  { value: 'standard', label: 'Standard' },
  { value: 'interactive', label: 'Interactive' },
  { value: 'signature', label: 'Function signature (IOI)' },
  { value: 'output_only', label: 'Output only' },
]

const { data, pending, error, refresh } = await useAsyncData(
  `admin-testdata-${code}`,
  async () => {
    const [problem, testdata] = await Promise.all([
      api.get<ProblemDetailResponse>(`/problems/${encodeURIComponent(code)}`),
      api.get<ProblemTestDataResponse>(`/problems/${encodeURIComponent(code)}/testdata`),
    ])
    return { problem, testdata }
  },
)

const config = reactive({
  generator: '',
  output_prefix: null as number | null,
  output_limit: null as number | null,
  feedback: '',
  grader: 'standard',
  grader_args: '',
  checker: 'standard',
  checker_args: '',
  custom_checker: '',
  custom_validator: '',
  interactive_judge: '',
  unicode: false,
  nobigmath: false,
  precision: 6,
})

const ioMethod = ref<'standard' | 'file'>('standard')
const ioInputFile = ref('')
const ioOutputFile = ref('')

function parseJsonObject(raw: string): Record<string, unknown> {
  try {
    const parsed = JSON.parse(raw)
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? parsed : {}
  } catch {
    return {}
  }
}

function hydrateConfig(problemData: ProblemData | undefined) {
  if (!problemData) return
  Object.assign(config, {
    generator: problemData.generator || '',
    output_prefix: problemData.output_prefix,
    output_limit: problemData.output_limit,
    feedback: problemData.feedback || '',
    grader: problemData.grader || 'standard',
    grader_args: problemData.grader_args || '',
    checker: problemData.checker || 'standard',
    checker_args: problemData.checker_args || '',
    custom_checker: problemData.custom_checker || '',
    custom_validator: problemData.custom_validator || '',
    interactive_judge: problemData.interactive_judge || '',
    unicode: problemData.unicode ?? false,
    nobigmath: problemData.nobigmath ?? false,
    precision: problemData.precision ?? 6,
  })
  const parsedArgs = parseJsonObject(config.grader_args)
  ioMethod.value = parsedArgs.io_method === 'file' ? 'file' : 'standard'
  ioInputFile.value = typeof parsedArgs.io_input_file === 'string' ? parsedArgs.io_input_file : ''
  ioOutputFile.value = typeof parsedArgs.io_output_file === 'string' ? parsedArgs.io_output_file : ''
}

function syncIoArgsIntoGraderArgs() {
  if (config.grader !== 'standard') return
  const current = parseJsonObject(config.grader_args)
  if (ioMethod.value === 'standard') {
    delete current.io_method
    delete current.io_input_file
    delete current.io_output_file
    config.grader_args = Object.keys(current).length ? JSON.stringify(current) : ''
  } else {
    current.io_method = 'file'
    if (ioInputFile.value.trim()) current.io_input_file = ioInputFile.value.trim()
    else delete current.io_input_file
    if (ioOutputFile.value.trim()) current.io_output_file = ioOutputFile.value.trim()
    else delete current.io_output_file
    config.grader_args = JSON.stringify(current)
  }
}

watch([ioMethod, ioInputFile, ioOutputFile, () => config.grader], syncIoArgsIntoGraderArgs)

let nextUid = 1
const rows = ref<EditableRow[]>([])
const previewFiles = ref<string[]>([])
const pendingZipFile = ref<File | null>(null)
const autoFillBanner = ref('')
const autoFillFormat = ref('')

function relativeFilePath(path: string) {
  const prefix = `${code}/`
  return path.startsWith(prefix) ? path.slice(prefix.length) : path
}

function encodedFilePath(path: string) {
  return relativeFilePath(path).split('/').map(segment => encodeURIComponent(segment)).join('/')
}

const serverFiles = computed(() => (data.value?.testdata.files || []).map(relativeFilePath))
const availableFiles = computed(() => {
  const set = new Set<string>([...serverFiles.value, ...previewFiles.value])
  return Array.from(set).sort((a, b) => a.localeCompare(b, undefined, { numeric: true, sensitivity: 'base' }))
})

function hydrateRows(cases: ProblemTestCase[] | undefined) {
  const sorted = [...(cases || [])].sort((a, b) => a.order - b.order)
  rows.value = sorted.map(tc => ({
    uid: nextUid++,
    type: (tc.type === 'S' || tc.type === 'E' ? tc.type : 'C'),
    input_file: tc.input_file || '',
    output_file: tc.output_file || '',
    points: tc.points ?? 0,
    is_pretest: tc.is_pretest ?? false,
    output_prefix: tc.output_prefix,
    output_limit: tc.output_limit,
    checker: tc.checker || '',
    checker_args: tc.checker_args || '',
    generator_args: tc.generator_args || '',
    markedDelete: false,
  }))
}

hydrateConfig(data.value?.testdata.problem_data)
hydrateRows(data.value?.testdata.test_cases)

// Track whether each row is inside an S..E batch (mirrors VNOJ handle_table_reorder).
const rowInBatch = computed(() => {
  const result: boolean[] = []
  let inBatch = false
  for (const row of rows.value) {
    if (row.type === 'S') {
      result.push(false)
      inBatch = true
    } else if (row.type === 'E') {
      result.push(false)
      inBatch = false
    } else {
      result.push(inBatch)
    }
  }
  return result
})

const activeRowCount = computed(() => rows.value.filter(r => !r.markedDelete).length)
const totalPoints = computed(() => {
  let sum = 0
  rows.value.forEach((row, idx) => {
    if (row.markedDelete) return
    if (row.type === 'S' || (row.type === 'C' && !rowInBatch.value[idx])) {
      sum += Number(row.points) || 0
    }
  })
  return Math.round(sum * 100) / 100
})

const allMarkedDelete = computed({
  get: () => rows.value.length > 0 && rows.value.every(r => r.markedDelete),
  set: (checked: boolean) => {
    rows.value.forEach((r) => { r.markedDelete = checked })
  },
})

function newEmptyRow(): EditableRow {
  return {
    uid: nextUid++,
    type: 'C',
    input_file: '',
    output_file: '',
    points: 1,
    is_pretest: false,
    output_prefix: null,
    output_limit: null,
    checker: '',
    checker_args: '',
    generator_args: '',
    markedDelete: false,
  }
}

function insertRowAt(index: number) {
  if (rows.value.length >= 500) {
    toast.add({ title: 'Tối đa 500 testcase', color: 'warning' })
    return
  }
  rows.value.splice(index, 0, newEmptyRow())
}

function fileOptionsFor(currentValue: string) {
  if (!currentValue || availableFiles.value.includes(currentValue)) {
    return availableFiles.value
  }
  return [currentValue, ...availableFiles.value]
}

function onSelectFileField(row: EditableRow, field: 'input_file' | 'output_file') {
  const other = field === 'input_file' ? 'output_file' : 'input_file'
  if (row[other]) return
  const target = field === 'input_file' ? 'output' : 'input'
  const guessed = guessCompanionFile(row[field], target, availableFiles.value)
  if (guessed) row[other] = guessed
}

// Drag-and-drop row reordering
const dragIndex = ref<number | null>(null)
const dragOverIndex = ref<number | null>(null)

function onRowDragStart(index: number, event: DragEvent) {
  dragIndex.value = index
  if (event.dataTransfer) {
    event.dataTransfer.effectAllowed = 'move'
    event.dataTransfer.setData('text/plain', String(index))
  }
}

function onRowDrop(targetIndex: number) {
  const from = dragIndex.value
  dragIndex.value = null
  dragOverIndex.value = null
  if (from === null || from === targetIndex) return
  const [moved] = rows.value.splice(from, 1)
  if (!moved) return
  rows.value.splice(targetIndex, 0, moved)
}

function onRowDragEnd() {
  dragIndex.value = null
  dragOverIndex.value = null
}

// ZIP selection & instant VNOJ auto-fill
const zipInput = ref<HTMLInputElement | null>(null)

async function onZipChange(event: Event) {
  const file = (event.target as HTMLInputElement).files?.[0]
  if (!file) return
  if (file.size > 128 * 1024 * 1024) {
    toast.add({ title: 'File quá lớn', description: 'Giới hạn tải lên là 128 MB.', color: 'warning' })
    if (zipInput.value) zipInput.value.value = ''
    return
  }
  pendingZipFile.value = file
  try {
    const names = await readZipFileNames(file)
    previewFiles.value = names
    const paired = autoPairTestCases(names)
    if (paired.ok) {
      rows.value = paired.cases.map(tc => ({
        uid: nextUid++,
        type: tc.type,
        input_file: tc.input_file,
        output_file: tc.output_file,
        points: tc.points,
        is_pretest: tc.is_pretest,
        output_prefix: null,
        output_limit: null,
        checker: '',
        checker_args: '',
        generator_args: '',
        markedDelete: false,
      }))
      autoFillFormat.value = paired.format
      autoFillBanner.value = `Đã tự động điền ${paired.cases.length} testcase (${paired.format}) từ ${file.name} và chưa được lưu! Chỉnh sửa bảng bên dưới nếu cần rồi bấm "Lưu lại".`
    } else {
      autoFillBanner.value = ''
      toast.add({ title: 'Không thể tự động ghép testcase', description: paired.error, color: 'warning' })
    }
  } catch (caught: unknown) {
    previewFiles.value = []
    autoFillBanner.value = ''
    toast.add({ title: 'Không thể đọc danh sách file trong ZIP', description: caught instanceof Error ? caught.message : undefined, color: 'warning' })
  }
}

function autoFillFromExistingFiles() {
  const paired = autoPairTestCases(availableFiles.value)
  if (!paired.ok) {
    toast.add({ title: 'Không thể tự động điền', description: paired.error, color: 'warning' })
    return
  }
  rows.value = paired.cases.map(tc => ({
    uid: nextUid++,
    type: tc.type,
    input_file: tc.input_file,
    output_file: tc.output_file,
    points: tc.points,
    is_pretest: tc.is_pretest,
    output_prefix: null,
    output_limit: null,
    checker: '',
    checker_args: '',
    generator_args: '',
    markedDelete: false,
  }))
  autoFillFormat.value = paired.format
  autoFillBanner.value = `Đã tự động điền ${paired.cases.length} testcase (${paired.format}) và chưa được lưu! Chỉnh sửa bảng bên dưới nếu cần rồi bấm "Lưu lại".`
}

// Manage existing files drawer (for custom checkers/graders and deleting files)
const showFiles = ref(false)
const extraFileInput = ref<HTMLInputElement | null>(null)
const isUploadingExtra = ref(false)

async function onExtraFileUpload(event: Event) {
  const file = (event.target as HTMLInputElement).files?.[0]
  if (!file) return
  if (file.size > 128 * 1024 * 1024) {
    toast.add({ title: 'File quá lớn', description: 'Giới hạn tải lên là 128 MB.', color: 'warning' })
    return
  }
  isUploadingExtra.value = true
  try {
    const form = new FormData()
    form.append('file', file)
    await api.upload(`/problems/${encodeURIComponent(code)}/testdata`, form)
    toast.add({ title: 'Đã tải file lên', description: file.name, color: 'success' })
    if (extraFileInput.value) extraFileInput.value.value = ''
    await refresh()
  } catch (caught: unknown) {
    toast.add({ title: 'Tải lên thất bại', description: caught instanceof Error ? caught.message : undefined, color: 'error' })
  } finally {
    isUploadingExtra.value = false
  }
}

async function deleteFile(path: string) {
  if (!window.confirm(`Xóa file ${relativeFilePath(path)}?`)) return
  try {
    await api.del(`/problems/${encodeURIComponent(code)}/testdata/files/${encodedFilePath(path)}`)
    toast.add({ title: 'Đã xóa file', description: relativeFilePath(path), color: 'success' })
    await refresh()
  } catch (caught: unknown) {
    toast.add({ title: 'Không thể xóa file', description: caught instanceof Error ? caught.message : undefined, color: 'error' })
  }
}

// Single atomic Save All action
const isSaving = ref(false)

async function saveAll() {
  isSaving.value = true
  try {
    if (pendingZipFile.value) {
      const form = new FormData()
      form.append('file', pendingZipFile.value)
      await api.upload(`/problems/${encodeURIComponent(code)}/testdata`, form)
      pendingZipFile.value = null
      previewFiles.value = []
      if (zipInput.value) zipInput.value.value = ''
    }

    syncIoArgsIntoGraderArgs()
    await api.put<{ problem_data: ProblemData }>(
      `/problems/${encodeURIComponent(code)}/testdata/config`,
      { ...config },
    )

    const payload = rows.value
      .filter(r => !r.markedDelete)
      .map((r, idx) => ({
        order: idx,
        type: r.type,
        input_file: r.type === 'C' ? r.input_file : '',
        output_file: r.type === 'C' ? r.output_file : '',
        points: Number(r.points) || 0,
        is_pretest: r.is_pretest,
        output_prefix: r.output_prefix,
        output_limit: r.output_limit,
        checker: r.checker,
        checker_args: r.checker_args,
        generator_args: r.generator_args,
      }))

    await api.put(`/problems/${encodeURIComponent(code)}/testdata/cases`, { test_cases: payload })

    autoFillBanner.value = ''
    toast.add({ title: 'Đã lưu test data', description: `${payload.length} testcase`, color: 'success' })
    await refresh()
    hydrateConfig(data.value?.testdata.problem_data)
    hydrateRows(data.value?.testdata.test_cases)
  } catch (caught: unknown) {
    toast.add({ title: 'Lưu thất bại', description: caught instanceof Error ? caught.message : undefined, color: 'error' })
  } finally {
    isSaving.value = false
  }
}

const isRejudging = ref(false)

async function rejudgeAll() {
  if (!window.confirm(`Đưa toàn bộ bài nộp của ${code} vào hàng đợi chấm lại?`)) return
  isRejudging.value = true
  try {
    await api.post(`/problems/${encodeURIComponent(code)}/rejudge`, {})
    toast.add({ title: 'Đã bắt đầu chấm lại', description: 'Tác vụ chạy nền; bạn có thể rời trang này.', color: 'success' })
  } catch (caught: unknown) {
    toast.add({ title: 'Không thể bắt đầu chấm lại', description: caught instanceof Error ? caught.message : undefined, color: 'error' })
  } finally {
    isRejudging.value = false
  }
}
</script>

<template>
  <div class="vnoj-td" :data-theme="theme">
    <div class="td-title-row">
      <h2>
        Sửa dữ liệu cho
        <NuxtLink :to="`/problems/${code}`" class="td-problem-link">
          {{ data?.problem.name || code }}
        </NuxtLink>
      </h2>
      <div class="td-header-actions">
        <NuxtLink :to="`/admin/problems/${code}`" class="td-btn td-btn--ghost">
          <i class="fa fa-pencil"></i> Sửa bài
        </NuxtLink>
        <button type="button" class="td-btn td-btn--warn" :disabled="isRejudging" @click="rejudgeAll">
          <i class="fa" :class="isRejudging ? 'fa-spinner fa-spin' : 'fa-refresh'"></i> Chấm lại tất cả
        </button>
      </div>
    </div>
    <hr class="td-ruler">

    <div v-if="notice" class="td-alert" :data-tone="notice.tone" role="status">
      <div>
        <strong>{{ notice.title }}</strong>
        <span v-if="notice.description"> — {{ notice.description }}</span>
      </div>
      <button type="button" class="td-alert__close" aria-label="Đóng thông báo" @click="notice = null">×</button>
    </div>

    <div v-if="pending && !data" class="td-loading">
      <i class="fa fa-spinner fa-spin"></i> Đang tải test data...
    </div>

    <div v-else-if="error" class="td-alert" data-tone="error" role="alert">
      <div><strong>Không thể tải test data:</strong> {{ error.message }}</div>
    </div>

    <form v-else @submit.prevent="saveAll">
      <!-- Top 2-column settings table (VNOJ style) -->
      <table class="td-settings">
        <tbody>
          <tr>
            <th>Data zip file:</th>
            <td>
              <div class="td-zip-row">
                <input ref="zipInput" type="file" accept=".zip" class="td-file-native" @change="onZipChange">
                <span v-if="pendingZipFile" class="td-zip-pending">{{ pendingZipFile.name }} (chưa tải lên)</span>
                <span v-else-if="data?.testdata.problem_data.zipfile" class="td-muted">Hiện tại: <code>{{ data.testdata.problem_data.zipfile }}</code></span>
                <button type="button" class="td-link-btn" @click="showFiles = !showFiles">
                  {{ showFiles ? 'Ẩn' : 'Quản lý' }} file ({{ serverFiles.length }})
                </button>
              </div>
              <div v-if="showFiles" class="td-file-manager">
                <div class="td-file-manager__bar">
                  <span>{{ serverFiles.length }} file trong thư mục <code>{{ code }}</code></span>
                  <label class="td-upload-inline">
                    <input ref="extraFileInput" type="file" hidden @change="onExtraFileUpload">
                    <button
                      type="button"
                      class="td-btn td-btn--ghost td-btn--xs"
                      :disabled="isUploadingExtra"
                      @click="extraFileInput?.click()"
                    >
                      <i class="fa" :class="isUploadingExtra ? 'fa-spinner fa-spin' : 'fa-upload'"></i> Thêm file lẻ
                    </button>
                  </label>
                </div>
                <div v-if="data?.testdata.files?.length" class="td-file-list">
                  <div v-for="file in data.testdata.files" :key="file" class="td-file-item">
                    <code>{{ relativeFilePath(file) }}</code>
                    <button type="button" class="td-icon-del" aria-label="Xóa file" title="Xóa file" @click="deleteFile(file)">
                      <i class="fa fa-trash-o"></i>
                    </button>
                  </div>
                </div>
                <div v-else class="td-muted td-file-empty">Chưa có file dữ liệu nào trên máy chủ.</div>
              </div>
            </td>
          </tr>

          <tr>
            <th>Grader:</th>
            <td>
              <select v-model="config.grader" class="td-select">
                <option v-for="item in graderOptions" :key="item.value" :value="item.value">{{ item.label }}</option>
              </select>
            </td>
          </tr>

          <tr v-if="config.grader === 'standard'">
            <th>IO Method:</th>
            <td>
              <div class="td-inline-group">
                <select v-model="ioMethod" class="td-select">
                  <option value="standard">Standard Input/Output</option>
                  <option value="file">File Input/Output</option>
                </select>
                <template v-if="ioMethod === 'file'">
                  <input v-model="ioInputFile" type="text" class="td-input" placeholder="INPUT.INP">
                  <input v-model="ioOutputFile" type="text" class="td-input" placeholder="OUTPUT.OUT">
                </template>
              </div>
            </td>
          </tr>

          <tr v-if="config.grader === 'interactive'">
            <th>Interactive judge:</th>
            <td>
              <input v-model="config.interactive_judge" type="text" class="td-input td-input--wide" placeholder="Tên file interactive judge (vd: interactor.cpp)">
            </td>
          </tr>

          <tr v-if="config.grader === 'signature'">
            <th>Grader args:</th>
            <td>
              <input v-model="config.grader_args" type="text" class="td-input td-input--wide td-mono" placeholder="JSON hoặc tham số hàm">
            </td>
          </tr>

          <tr>
            <th>Checker:</th>
            <td>
              <div class="td-inline-group">
                <select v-model="config.checker" class="td-select">
                  <option v-for="item in checkerOptions" :key="item.value" :value="item.value">{{ item.label }}</option>
                </select>
                <label v-if="config.checker.startsWith('floats')" class="td-inline-label">
                  <span>Precision:</span>
                  <input v-model.number="config.precision" type="number" min="0" max="20" class="td-input td-input--sm">
                </label>
                <template v-if="config.checker === 'bridged'">
                  <select v-if="availableFiles.length" v-model="config.custom_checker" class="td-select">
                    <option value="">— Chọn file checker —</option>
                    <option v-for="f in availableFiles" :key="f" :value="f">{{ f }}</option>
                  </select>
                  <input v-else v-model="config.custom_checker" type="text" class="td-input" placeholder="checker.cpp">
                  <input v-model="config.checker_args" type="text" class="td-input td-mono" placeholder="Checker args (JSON)">
                </template>
              </div>
            </td>
          </tr>

          <tr>
            <th>Output limit length:</th>
            <td>
              <div class="td-limit-cell">
                <input v-model.number="config.output_limit" type="number" min="0" class="td-input td-input--md" placeholder="Không giới hạn">
                <span class="td-hint">Có thể để trống. Chỉ đặt khi output lớn hơn 20MB.</span>
              </div>
            </td>
          </tr>
        </tbody>
      </table>

      <details class="td-advanced">
        <summary>Tùy chọn nâng cao</summary>
        <div class="td-advanced__body">
          <div class="td-adv-grid">
            <label><span>Output prefix</span><input v-model.number="config.output_prefix" type="number" min="0" class="td-input" placeholder="Không giới hạn"></label>
            <label><span>Generator</span><input v-model="config.generator" type="text" class="td-input" placeholder="Tên file generator"></label>
            <label><span>Custom validator</span><input v-model="config.custom_validator" type="text" class="td-input" placeholder="Tên file validator"></label>
          </div>
          <div class="td-adv-checks">
            <label><input v-model="config.unicode" type="checkbox"> <span>Bật Unicode</span></label>
            <label><input v-model="config.nobigmath" type="checkbox"> <span>Tắt BigInteger / BigDecimal</span></label>
          </div>
          <label class="td-adv-full">
            <span>Feedback tạo init.yml</span>
            <textarea v-model="config.feedback" rows="2" class="td-input td-textarea" />
          </label>
        </div>
      </details>

      <!-- Full-width Save button -->
      <button type="submit" class="td-save-full" :disabled="isSaving">
        <i v-if="isSaving" class="fa fa-spinner fa-spin"></i>
        {{ isSaving ? 'Đang lưu...' : 'Lưu lại' }}
      </button>

      <!-- Auto-fill yellow banner (VNOJ style) -->
      <div v-if="autoFillBanner" class="td-notice">
        <div>
          <strong>Testcase đã được điền tự động!</strong>
          <p>{{ autoFillBanner }}</p>
        </div>
        <button type="button" class="td-notice__close" aria-label="Đóng" @click="autoFillBanner = ''">×</button>
      </div>

      <!-- Summary bar -->
      <div class="td-table-bar">
        <span><strong>{{ activeRowCount }}</strong> testcase · Tổng <strong>{{ totalPoints }}</strong> điểm</span>
        <button
          v-if="availableFiles.length"
          type="button"
          class="td-btn td-btn--ghost td-btn--xs"
          @click="autoFillFromExistingFiles"
        >
          <i class="fa fa-magic"></i> Tự động điền từ file có sẵn
        </button>
      </div>

      <!-- Inline-editable testcase table (exact VNOJ columns) -->
      <div class="td-table-wrap">
        <table class="td-case-table">
          <thead>
            <tr>
              <th class="col-add">
                <button type="button" class="td-add-btn td-add-btn--head" title="Thêm dòng ở đầu" @click="insertRowAt(0)">+</button>
              </th>
              <th class="col-order">#</th>
              <th class="col-type">Type</th>
              <th class="col-file">Input file</th>
              <th class="col-file">Output file</th>
              <th class="col-points">Points</th>
              <th class="col-check">Pretest?</th>
              <th class="col-check">
                <span>Xóa?</span>
                <input v-model="allMarkedDelete" type="checkbox" title="Chọn xóa tất cả">
              </th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="(row, idx) in rows"
              :key="row.uid"
              :class="{
                'is-deleted': row.markedDelete,
                'is-batch-start': row.type === 'S',
                'is-batch-end': row.type === 'E',
                'is-drag-over': dragOverIndex === idx,
              }"
              draggable="true"
              @dragstart="onRowDragStart(idx, $event)"
              @dragover.prevent="dragOverIndex = idx"
              @drop.prevent="onRowDrop(idx)"
              @dragend="onRowDragEnd"
            >
              <td class="col-add">
                <button type="button" class="td-add-btn" title="Thêm dòng bên dưới" @click="insertRowAt(idx + 1)">+</button>
              </td>
              <td class="col-order" title="Kéo để đổi thứ tự">
                <span class="td-grip">⋮</span>{{ idx + 1 }}
              </td>
              <td class="col-type">
                <select v-model="row.type" class="td-cell-select">
                  <option value="C">Normal case</option>
                  <option value="S">Batch start</option>
                  <option value="E">Batch end</option>
                </select>
              </td>
              <td class="col-file">
                <select v-if="row.type === 'C'" v-model="row.input_file" class="td-cell-select" @change="onSelectFileField(row, 'input_file')">
                  <option value="">—</option>
                  <option v-for="f in fileOptionsFor(row.input_file)" :key="f" :value="f">{{ f }}</option>
                </select>
                <span v-else class="td-dash">—</span>
              </td>
              <td class="col-file">
                <select v-if="row.type === 'C'" v-model="row.output_file" class="td-cell-select" @change="onSelectFileField(row, 'output_file')">
                  <option value="">—</option>
                  <option v-for="f in fileOptionsFor(row.output_file)" :key="f" :value="f">{{ f }}</option>
                </select>
                <span v-else class="td-dash">—</span>
              </td>
              <td class="col-points">
                <input
                  v-if="row.type === 'S' || (row.type === 'C' && !rowInBatch[idx])"
                  v-model.number="row.points"
                  type="number"
                  min="0"
                  step="0.01"
                  class="td-cell-input td-cell-input--num"
                >
                <span v-else class="td-dash">—</span>
              </td>
              <td class="col-check">
                <input
                  v-if="row.type === 'S' || (row.type === 'C' && !rowInBatch[idx])"
                  v-model="row.is_pretest"
                  type="checkbox"
                >
              </td>
              <td class="col-check">
                <input v-model="row.markedDelete" type="checkbox">
              </td>
            </tr>
            <tr v-if="!rows.length">
              <td colspan="8" class="td-empty">
                Chưa có testcase. Chọn file ZIP ở trên để tự động điền hoặc bấm <strong>+</strong> để thêm dòng.
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <div class="td-bottom-actions">
        <button type="submit" class="td-btn td-btn--primary" :disabled="isSaving">
          <i class="fa" :class="isSaving ? 'fa-spinner fa-spin' : 'fa-save'"></i>
          {{ isSaving ? 'Đang lưu...' : 'Lưu lại' }}
        </button>
      </div>
    </form>
  </div>
</template>

<style scoped>
.vnoj-td {
  --td-bg: #ffffff;
  --td-bg-muted: #f6f6f6;
  --td-border: #cccccc;
  --td-text: #222222;
  --td-text-muted: #666666;
  --td-link: #1f6feb;
  --td-blue: #337ab7;
  --td-blue-hover: #286090;
  --td-head-bg: #231f20;
  --td-head-text: #f3f4f6;
  width: 100%;
  max-width: 100%;
  color: var(--td-text);
  font-size: 13.5px;
}

.vnoj-td[data-theme='dark'] {
  --td-bg: #1f1f1f;
  --td-bg-muted: #282828;
  --td-border: #3d3d3d;
  --td-text: #e5e5e5;
  --td-text-muted: #a3a3a3;
  --td-link: #66bbff;
  --td-blue: #2f6ea8;
  --td-blue-hover: #245887;
  --td-head-bg: #111111;
  --td-head-text: #f3f4f6;
}

.td-title-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.td-title-row h2 {
  margin: 0;
  color: var(--td-text);
  font-size: 1.55em;
  font-weight: 400;
  line-height: 1.25;
}

.td-problem-link {
  color: var(--td-link);
  text-decoration: none;
}

.td-problem-link:hover {
  text-decoration: underline;
}

.td-header-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}

.td-ruler {
  border: 0;
  border-top: 1px solid var(--td-border);
  margin: 8px 0 14px;
}

.td-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 30px;
  padding: 0 11px;
  border: 1px solid var(--td-border);
  border-radius: 3px;
  font-size: 12.5px;
  font-weight: 600;
  line-height: 1;
  cursor: pointer;
  text-decoration: none;
  white-space: nowrap;
}

.td-btn--xs {
  height: 25px;
  padding: 0 8px;
  font-size: 12px;
}

.td-btn--ghost {
  background: var(--td-bg);
  background-image: none;
  color: var(--td-text) !important;
}

.td-btn--ghost:hover:not(:disabled) {
  background: var(--td-bg-muted);
}

.td-btn--primary {
  border-color: var(--td-blue-hover);
  background: var(--td-blue);
  background-image: none;
  color: #fff !important;
}

.td-btn--primary:hover:not(:disabled) {
  background: var(--td-blue-hover);
}

.td-btn--warn {
  border-color: #d4a106;
  background: #fff8db;
  background-image: none;
  color: #7c5800 !important;
}

.vnoj-td[data-theme='dark'] .td-btn--warn {
  border-color: #8a6d1b;
  background: #332709;
  background-image: none;
  color: #fde68a !important;
}

.td-btn:disabled {
  opacity: 0.6;
  cursor: wait;
}

.td-icon-del {
  border: 0;
  background: none;
  background-image: none;
  color: #c53030 !important;
  cursor: pointer;
  padding: 2px 5px;
  font-size: 13px;
}

.vnoj-td[data-theme='dark'] .td-icon-del {
  color: #f87171 !important;
}

.td-alert {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 12px;
  padding: 8px 12px;
  border: 1px solid var(--td-border);
  border-radius: 3px;
  font-size: 13px;
}

.td-alert[data-tone='success'] {
  border-color: #9ae6b4;
  background: #f0fff4;
  color: #22543d;
}

.td-alert[data-tone='warning'] {
  border-color: #facc15;
  background: #fef9c3;
  color: #713f12;
}

.td-alert[data-tone='error'] {
  border-color: #feb2b2;
  background: #fff5f5;
  color: #742a2a;
}

.vnoj-td[data-theme='dark'] .td-alert[data-tone='success'] {
  border-color: #276749;
  background: #0d2b1c;
  color: #9ae6b4;
}

.vnoj-td[data-theme='dark'] .td-alert[data-tone='warning'] {
  border-color: #975a16;
  background: #2f2408;
  color: #fde68a;
}

.vnoj-td[data-theme='dark'] .td-alert[data-tone='error'] {
  border-color: #9b2c2c;
  background: #2d1212;
  color: #feb2b2;
}

.td-alert__close {
  border: 0;
  background: none;
  background-image: none;
  color: inherit !important;
  font-size: 17px;
  line-height: 1;
  cursor: pointer;
}

.td-loading {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 28px;
  color: var(--td-text-muted);
}

.td-settings {
  width: 100%;
  border-collapse: collapse;
  border: 1px solid var(--td-border);
  background: var(--td-bg);
}

.td-settings tr + tr {
  border-top: 1px solid var(--td-border);
}

.td-settings th {
  width: 24%;
  min-width: 150px;
  max-width: 240px;
  padding: 10px 14px;
  background: var(--td-head-bg);
  color: var(--td-head-text);
  font-size: 13px;
  font-weight: 600;
  text-align: center;
  vertical-align: middle;
}

.td-settings td {
  padding: 9px 14px;
  vertical-align: middle;
  font-size: 13px;
  text-align: center;
}

.td-zip-row,
.td-inline-group {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: center;
  gap: 10px;
}

.td-file-native {
  font-size: 12.5px;
  max-width: 100%;
}

.td-zip-pending {
  color: #b45309;
  font-weight: 600;
  font-size: 12.5px;
}

.td-muted {
  color: var(--td-text-muted);
  font-size: 12.5px;
}

.td-link-btn {
  border: 0;
  background: none;
  background-image: none;
  padding: 0;
  color: var(--td-link) !important;
  font-size: 12.5px;
  cursor: pointer;
  text-decoration: underline;
}

.td-file-manager {
  margin-top: 10px;
  border: 1px solid var(--td-border);
  border-radius: 3px;
  background: var(--td-bg-muted);
  padding: 8px 10px;
  text-align: left;
}

.td-file-manager__bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 8px;
  font-size: 12.5px;
}

.td-file-list {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
  gap: 4px 10px;
  max-height: 180px;
  overflow-y: auto;
}

.td-file-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  padding: 2px 6px;
  border-radius: 3px;
  background: var(--td-bg);
  border: 1px solid var(--td-border);
  font-size: 12px;
}

.td-file-item code {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.td-file-empty {
  padding: 4px 0;
}

.td-select,
.td-input {
  height: 30px;
  padding: 0 8px;
  border: 1px solid var(--td-border);
  border-radius: 3px;
  background: var(--td-bg);
  color: var(--td-text);
  font-size: 13px;
}

.td-input--sm {
  width: 72px;
}

.td-input--md {
  width: 180px;
}

.td-input--wide {
  width: min(100%, 420px);
}

.td-textarea {
  height: auto;
  width: 100%;
  padding: 6px 9px;
  resize: vertical;
}

.td-mono {
  font-family: ui-monospace, monospace;
}

.td-inline-label {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12.5px;
  color: var(--td-text-muted);
}

.td-limit-cell {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 4px;
}

.td-hint {
  font-size: 12px;
  color: var(--td-text-muted);
}

.td-advanced {
  margin-top: 8px;
  border: 1px solid var(--td-border);
  border-radius: 3px;
  background: var(--td-bg);
}

.td-advanced summary {
  padding: 7px 12px;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--td-text-muted);
  cursor: pointer;
}

.td-advanced__body {
  padding: 10px 12px 12px;
  border-top: 1px solid var(--td-border);
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.td-adv-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px;
}

.td-adv-grid label,
.td-adv-full {
  display: flex;
  flex-direction: column;
  gap: 4px;
  font-size: 12.5px;
  color: var(--td-text-muted);
}

.td-adv-checks {
  display: flex;
  flex-wrap: wrap;
  gap: 16px;
  font-size: 12.5px;
}

.td-adv-checks label {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  cursor: pointer;
}

.td-save-full {
  width: 100%;
  height: 32px;
  margin: 8px 0 12px;
  border: 1px solid var(--td-blue-hover);
  border-radius: 3px;
  background: var(--td-blue);
  color: #fff;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
}

.td-save-full:hover:not(:disabled) {
  background: var(--td-blue-hover);
}

.td-save-full:disabled {
  opacity: 0.65;
  cursor: wait;
}

.td-notice {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 10px;
  padding: 10px 14px;
  border: 1px solid #facc15;
  border-left: 4px solid #eab308;
  border-radius: 3px;
  background: #fef9c3;
  color: #713f12;
  font-size: 13px;
}

.td-notice p {
  margin: 2px 0 0;
  font-size: 12.5px;
}

.td-notice__close {
  border: 0;
  background: none;
  background-image: none;
  color: #854d0e !important;
  font-size: 18px;
  line-height: 1;
  cursor: pointer;
}

.td-table-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 6px;
  font-size: 12.5px;
  color: var(--td-text-muted);
}

.td-table-wrap {
  width: 100%;
  overflow-x: auto;
  border: 1px solid var(--td-border);
  background: var(--td-bg);
}

.td-case-table {
  width: 100%;
  min-width: 720px;
  border-collapse: collapse;
  font-size: 13px;
}

.td-case-table thead th {
  padding: 8px 8px;
  background: var(--td-head-bg);
  color: var(--td-head-text);
  font-weight: 600;
  text-align: center;
  white-space: nowrap;
}

.td-case-table thead th input[type="checkbox"] {
  display: block;
  margin: 3px auto 0;
}

.td-case-table tbody tr {
  border-top: 1px solid var(--td-border);
}

.td-case-table tbody tr.is-batch-start {
  background: color-mix(in srgb, #faa700 10%, transparent);
}

.td-case-table tbody tr.is-batch-end {
  background: color-mix(in srgb, #6b7280 8%, transparent);
}

.td-case-table tbody tr.is-deleted {
  opacity: 0.45;
  text-decoration: line-through;
}

.td-case-table tbody tr.is-drag-over {
  outline: 2px solid #faa700;
  outline-offset: -2px;
}

.td-case-table td {
  padding: 5px 6px;
  vertical-align: middle;
  text-align: center;
}

.col-add { width: 34px; }
.col-order { width: 52px; white-space: nowrap; cursor: grab; color: var(--td-text-muted); font-variant-numeric: tabular-nums; }
.col-type { width: 130px; }
.col-file { min-width: 170px; }
.col-points { width: 82px; }
.col-check { width: 78px; }

.td-grip {
  margin-right: 4px;
  font-weight: 700;
  color: var(--td-text-muted);
}

.td-add-btn {
  border: 0;
  background: none;
  background-image: none;
  color: var(--td-link) !important;
  font-size: 16px;
  font-weight: 700;
  line-height: 1;
  cursor: pointer;
  padding: 2px 6px;
}

.td-add-btn--head {
  color: #60a5fa !important;
}

.td-cell-select,
.td-cell-input {
  width: 100%;
  height: 28px;
  padding: 0 6px;
  border: 1px solid var(--td-border);
  border-radius: 3px;
  background: var(--td-bg);
  color: var(--td-text);
  font-size: 12.5px;
}

.td-cell-input--num {
  text-align: center;
}

.td-dash {
  color: var(--td-text-muted);
}

.td-empty {
  padding: 22px;
  color: var(--td-text-muted);
}

.td-bottom-actions {
  margin-top: 10px;
  display: flex;
  justify-content: flex-start;
}

@media (max-width: 720px) {
  .td-settings,
  .td-settings tbody,
  .td-settings tr,
  .td-settings th,
  .td-settings td {
    display: block;
    width: 100%;
    max-width: none;
  }
  .td-settings th,
  .td-settings td {
    text-align: left;
  }
  .td-zip-row,
  .td-inline-group {
    justify-content: flex-start;
  }
  .td-limit-cell {
    align-items: flex-start;
  }
  .td-adv-grid {
    grid-template-columns: 1fr;
  }
}
</style>
