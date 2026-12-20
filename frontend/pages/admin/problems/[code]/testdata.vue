<script setup lang="ts">
import type { ProblemData, ProblemDetailResponse, ProblemTestCase, ProblemTestDataResponse } from '~/types/api'

const route = useRoute()
const api = useApi()
const toast = useToast()
const code = String(route.params.code)

useHead({ title: `Test data · ${code}` })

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
}

hydrateConfig(data.value?.testdata.problem_data)

const testCases = computed(() => [...(data.value?.testdata.test_cases || [])].sort((left, right) => left.order - right.order))
const files = computed(() => data.value?.testdata.files || [])
const totalPoints = computed(() => testCases.value.reduce((total, testCase) => total + (testCase.points || 0), 0))
const pretestCount = computed(() => testCases.value.filter(testCase => testCase.is_pretest).length)
const casePage = ref(1)
const casesPerPage = 25
const casePageCount = computed(() => Math.max(1, Math.ceil(testCases.value.length / casesPerPage)))
const pagedTestCases = computed(() => {
  const start = (casePage.value - 1) * casesPerPage
  return testCases.value.slice(start, start + casesPerPage)
})

watch(() => testCases.value.length, () => {
  casePage.value = Math.min(casePage.value, casePageCount.value)
})

const isSavingConfig = ref(false)

async function saveConfig() {
  isSavingConfig.value = true
  try {
    const result = await api.put<{ problem_data: ProblemData }>(
      `/problems/${encodeURIComponent(code)}/testdata/config`,
      { ...config },
    )
    if (data.value) data.value.testdata.problem_data = result.problem_data
    hydrateConfig(result.problem_data)
    toast.add({ title: 'Đã lưu cấu hình chấm', color: 'success' })
  } catch (caught: unknown) {
    toast.add({ title: 'Không thể lưu cấu hình', description: caught instanceof Error ? caught.message : undefined, color: 'error' })
  } finally {
    isSavingConfig.value = false
  }
}

const fileInput = ref<HTMLInputElement | null>(null)
const selectedFile = ref<File | null>(null)
const dragActive = ref(false)
const isUploading = ref(false)

function selectFile(file: File | undefined) {
  if (!file) return
  if (file.size > 128 * 1024 * 1024) {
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

function formatBytes(bytes: number) {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`
}

async function uploadFile() {
  if (!selectedFile.value) return
  isUploading.value = true
  try {
    const form = new FormData()
    form.append('file', selectedFile.value)
    await api.upload(`/problems/${encodeURIComponent(code)}/testdata`, form)
    toast.add({
      title: selectedFile.value.name.toLowerCase().endsWith('.zip') ? 'Đã giải nén test data' : 'Đã tải file lên',
      description: selectedFile.value.name,
      color: 'success',
    })
    selectedFile.value = null
    if (fileInput.value) fileInput.value.value = ''
    await refresh()
    hydrateConfig(data.value?.testdata.problem_data)
  } catch (caught: unknown) {
    toast.add({ title: 'Tải lên thất bại', description: caught instanceof Error ? caught.message : undefined, color: 'error' })
  } finally {
    isUploading.value = false
  }
}

function relativeFilePath(path: string) {
  const prefix = `${code}/`
  return path.startsWith(prefix) ? path.slice(prefix.length) : path
}

function encodedFilePath(path: string) {
  return relativeFilePath(path).split('/').map(segment => encodeURIComponent(segment)).join('/')
}

async function deleteFile(path: string) {
  if (!window.confirm(`Xóa file ${relativeFilePath(path)}?`)) return
  try {
    await api.del(`/problems/${encodeURIComponent(code)}/testdata/files/${encodedFilePath(path)}`)
    toast.add({ title: 'Đã xóa file', description: relativeFilePath(path), color: 'success' })
    await refresh()
    hydrateConfig(data.value?.testdata.problem_data)
  } catch (caught: unknown) {
    toast.add({ title: 'Không thể xóa file', description: caught instanceof Error ? caught.message : undefined, color: 'error' })
  }
}

const caseModalOpen = ref(false)
const editingCase = ref<ProblemTestCase | null>(null)
const isSavingCase = ref(false)
const caseForm = reactive({
  order: 0,
  type: 'C' as 'C' | 'S' | 'E',
  input_file: '',
  output_file: '',
  points: 0,
  is_pretest: false,
  output_prefix: null as number | null,
  output_limit: null as number | null,
  checker: '',
  checker_args: '',
  generator_args: '',
})

function openNewCase() {
  editingCase.value = null
  Object.assign(caseForm, {
    order: testCases.value.length ? Math.max(...testCases.value.map(testCase => testCase.order)) + 1 : 0,
    type: 'C',
    input_file: '',
    output_file: '',
    points: 0,
    is_pretest: false,
    output_prefix: null,
    output_limit: null,
    checker: '',
    checker_args: '',
    generator_args: '',
  })
  caseModalOpen.value = true
}

function openEditCase(testCase: ProblemTestCase) {
  editingCase.value = testCase
  Object.assign(caseForm, {
    order: testCase.order,
    type: testCase.type || 'C',
    input_file: testCase.input_file || '',
    output_file: testCase.output_file || '',
    points: testCase.points || 0,
    is_pretest: testCase.is_pretest ?? false,
    output_prefix: testCase.output_prefix,
    output_limit: testCase.output_limit,
    checker: testCase.checker || '',
    checker_args: testCase.checker_args || '',
    generator_args: testCase.generator_args || '',
  })
  caseModalOpen.value = true
}

async function saveCase() {
  isSavingCase.value = true
  try {
    const body = { ...caseForm }
    if (editingCase.value) {
      await api.put(`/problems/${encodeURIComponent(code)}/testdata/${editingCase.value.id}`, body)
    } else {
      await api.post(`/problems/${encodeURIComponent(code)}/testcases`, body)
    }
    toast.add({ title: editingCase.value ? 'Đã cập nhật testcase' : 'Đã thêm testcase', color: 'success' })
    caseModalOpen.value = false
    await refresh()
    hydrateConfig(data.value?.testdata.problem_data)
  } catch (caught: unknown) {
    toast.add({ title: 'Không thể lưu testcase', description: caught instanceof Error ? caught.message : undefined, color: 'error' })
  } finally {
    isSavingCase.value = false
  }
}

async function deleteCase(testCase: ProblemTestCase) {
  if (!window.confirm(`Xóa testcase ở vị trí ${testCase.order}?`)) return
  try {
    await api.del(`/problems/${encodeURIComponent(code)}/testdata/${testCase.id}`)
    toast.add({ title: 'Đã xóa testcase', color: 'success' })
    await refresh()
    hydrateConfig(data.value?.testdata.problem_data)
  } catch (caught: unknown) {
    toast.add({ title: 'Không thể xóa testcase', description: caught instanceof Error ? caught.message : undefined, color: 'error' })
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

function caseTypeLabel(type: ProblemTestCase['type']) {
  return { C: 'Test thường', S: 'Bắt đầu batch', E: 'Kết thúc batch' }[type || 'C']
}
</script>

<template>
  <div>
    <AdminPageHeader
      :title="`Test data · ${code}`"
      :description="data?.problem.name || 'Quản lý file, testcase và cấu hình chấm.'"
    >
      <template #actions>
        <UButton :to="`/admin/problems/${code}`" icon="i-lucide-pencil" color="neutral" variant="outline" size="sm" label="Sửa bài" />
        <UButton icon="i-lucide-rotate-cw" color="warning" variant="soft" size="sm" label="Chấm lại tất cả" :loading="isRejudging" @click="rejudgeAll" />
      </template>
    </AdminPageHeader>

    <div v-if="pending && !data" class="testdata-loading">
      <UIcon name="i-lucide-loader-circle" class="size-5 animate-spin" /> Đang tải test data...
    </div>

    <UAlert v-else-if="error" color="error" variant="soft" title="Không thể tải test data" :description="error.message" />

    <template v-else>
      <div class="testdata-metrics">
        <AdminMetric label="Testcase" :value="testCases.length" hint="Metadata chấm bài" icon="i-lucide-list-checks" tone="primary" />
        <AdminMetric label="Tổng điểm" :value="totalPoints" hint="Theo cấu hình testcase" icon="i-lucide-sigma" />
        <AdminMetric label="Pretest" :value="pretestCount" hint="Chạy trước test chính" icon="i-lucide-flask-conical" />
        <AdminMetric label="File dữ liệu" :value="files.length" :hint="data?.testdata.problem_data.zipfile || 'Chưa có file zip'" icon="i-lucide-files" />
      </div>

      <div class="testdata-layout">
        <main class="testdata-main">
          <section class="testdata-panel">
            <div class="testdata-panel__header">
              <div><h2>Testcase</h2><p>Thứ tự và cấu trúc batch được gửi trực tiếp sang máy chấm.</p></div>
              <UButton icon="i-lucide-plus" size="xs" label="Thêm testcase" @click="openNewCase" />
            </div>
            <div class="testcase-table-wrap">
              <table class="testcase-table">
                <thead><tr><th>Thứ tự</th><th>Loại</th><th>Input</th><th>Output</th><th>Điểm</th><th>Pretest</th><th>Checker</th><th /></tr></thead>
                <tbody>
                  <tr v-for="testCase in pagedTestCases" :key="testCase.id">
                    <td class="testcase-order">{{ testCase.order }}</td>
                    <td><span class="testcase-type" :data-type="testCase.type || 'C'">{{ caseTypeLabel(testCase.type) }}</span></td>
                    <td class="testcase-file">{{ testCase.input_file || '—' }}</td>
                    <td class="testcase-file">{{ testCase.output_file || '—' }}</td>
                    <td>{{ testCase.points ?? 0 }}</td>
                    <td><UIcon :name="testCase.is_pretest ? 'i-lucide-check' : 'i-lucide-minus'" :class="testCase.is_pretest ? 'testcase-yes' : 'testcase-no'" class="size-3.5" /></td>
                    <td>{{ testCase.checker || 'Mặc định' }}</td>
                    <td><div class="testcase-actions"><UButton icon="i-lucide-pencil" color="neutral" variant="ghost" size="xs" @click="openEditCase(testCase)" /><UButton icon="i-lucide-trash-2" color="error" variant="ghost" size="xs" @click="deleteCase(testCase)" /></div></td>
                  </tr>
                  <tr v-if="!testCases.length"><td colspan="8" class="testcase-empty"><strong>Chưa có testcase</strong><span>Tải file dữ liệu lên, sau đó khai báo testcase đầu tiên.</span></td></tr>
                </tbody>
              </table>
            </div>
            <div v-if="testCases.length > casesPerPage" class="testcase-pagination">
              <span>
                {{ (casePage - 1) * casesPerPage + 1 }}–{{ Math.min(casePage * casesPerPage, testCases.length) }}
                trong {{ testCases.length }} testcase
              </span>
              <div>
                <UButton icon="i-lucide-chevron-left" color="neutral" variant="ghost" size="xs" aria-label="Trang testcase trước" :disabled="casePage <= 1" @click="casePage--" />
                <span>Trang {{ casePage }} / {{ casePageCount }}</span>
                <UButton icon="i-lucide-chevron-right" color="neutral" variant="ghost" size="xs" aria-label="Trang testcase sau" :disabled="casePage >= casePageCount" @click="casePage++" />
              </div>
            </div>
          </section>

          <section class="testdata-panel">
            <div class="testdata-panel__header">
              <div><h2>Cấu hình checker và grader</h2><p>Tương ứng với ProblemData của VNOJ gốc.</p></div>
              <UButton icon="i-lucide-save" size="xs" label="Lưu cấu hình" :loading="isSavingConfig" @click="saveConfig" />
            </div>
            <div class="testdata-panel__body config-fields">
              <div class="config-grid config-grid--2">
                <UFormField label="Grader">
                  <select v-model="config.grader" class="testdata-select"><option v-for="item in graderOptions" :key="item.value" :value="item.value">{{ item.label }}</option></select>
                </UFormField>
                <UFormField label="Checker">
                  <select v-model="config.checker" class="testdata-select"><option v-for="item in checkerOptions" :key="item.value" :value="item.value">{{ item.label }}</option></select>
                </UFormField>
              </div>
              <div class="config-grid config-grid--3">
                <UFormField label="Precision"><UInput v-model.number="config.precision" type="number" min="0" max="20" class="w-full" /></UFormField>
                <UFormField label="Output prefix"><UInput v-model.number="config.output_prefix" type="number" min="0" class="w-full" placeholder="Không giới hạn" /></UFormField>
                <UFormField label="Output limit"><UInput v-model.number="config.output_limit" type="number" min="0" class="w-full" placeholder="Không giới hạn" /></UFormField>
              </div>
              <div class="config-grid config-grid--2">
                <UFormField label="Checker args" hint="JSON object"><UTextarea v-model="config.checker_args" :rows="3" class="w-full config-code" /></UFormField>
                <UFormField label="Grader args"><UTextarea v-model="config.grader_args" :rows="3" class="w-full config-code" /></UFormField>
              </div>
              <div class="config-grid config-grid--3">
                <UFormField label="Generator"><UInput v-model="config.generator" class="w-full" placeholder="Tên file generator" /></UFormField>
                <UFormField label="Custom checker"><UInput v-model="config.custom_checker" class="w-full" placeholder="Tên file checker" /></UFormField>
                <UFormField label="Custom validator"><UInput v-model="config.custom_validator" class="w-full" placeholder="Tên file validator" /></UFormField>
              </div>
              <UFormField label="Interactive judge"><UInput v-model="config.interactive_judge" class="w-full" placeholder="Tên file interactive judge" /></UFormField>
              <div class="config-switches">
                <label><UCheckbox v-model="config.unicode" /><span><strong>Unicode</strong><small>Bật xử lý Unicode trên máy chấm.</small></span></label>
                <label><UCheckbox v-model="config.nobigmath" /><span><strong>Tắt BigInteger/BigDecimal</strong><small>Giới hạn thư viện số lớn nếu cần.</small></span></label>
              </div>
              <UFormField label="Feedback tạo init.yml"><UTextarea v-model="config.feedback" :rows="3" class="w-full" /></UFormField>
            </div>
          </section>
        </main>

        <aside class="testdata-side">
          <section class="testdata-panel">
            <div class="testdata-panel__header"><div><h2>Tải dữ liệu lên</h2><p>ZIP sẽ được giải nén tự động.</p></div></div>
            <div class="testdata-panel__body">
              <input ref="fileInput" type="file" class="testdata-file-input" @change="onFileChange">
              <button
                type="button"
                class="testdata-dropzone"
                :class="{ 'testdata-dropzone--active': dragActive }"
                @click="fileInput?.click()"
                @dragenter.prevent="dragActive = true"
                @dragover.prevent="dragActive = true"
                @dragleave.prevent="dragActive = false"
                @drop.prevent="onDrop"
              >
                <UIcon name="i-lucide-upload-cloud" class="size-5" />
                <strong>{{ selectedFile?.name || 'Chọn hoặc thả file vào đây' }}</strong>
                <span>{{ selectedFile ? formatBytes(selectedFile.size) : 'ZIP, input/output hoặc file checker · tối đa 128 MB' }}</span>
              </button>
              <UButton v-if="selectedFile" icon="i-lucide-upload" label="Tải lên" block class="mt-2" :loading="isUploading" @click="uploadFile" />
            </div>
          </section>

          <section class="testdata-panel">
            <div class="testdata-panel__header"><div><h2>File hiện có</h2><p>{{ files.length }} file trong thư mục {{ code }}.</p></div></div>
            <div class="testdata-files">
              <div v-for="file in files" :key="file" class="testdata-file-row">
                <UIcon name="i-lucide-file" class="size-3.5" />
                <span :title="relativeFilePath(file)">{{ relativeFilePath(file) }}</span>
                <UButton icon="i-lucide-trash-2" color="error" variant="ghost" size="xs" aria-label="Xóa file" @click="deleteFile(file)" />
              </div>
              <div v-if="!files.length" class="testdata-no-files">Chưa có file dữ liệu.</div>
            </div>
          </section>
        </aside>
      </div>
    </template>

    <UModal v-model:open="caseModalOpen">
      <template #content>
        <form class="case-dialog" @submit.prevent="saveCase">
          <div class="case-dialog__header"><div><h3>{{ editingCase ? 'Sửa testcase' : 'Thêm testcase' }}</h3><p>Cấu hình tương thích với batch của VNOJ.</p></div><UButton icon="i-lucide-x" color="neutral" variant="ghost" size="xs" @click="caseModalOpen = false" /></div>
          <div class="case-dialog__body">
            <div class="config-grid config-grid--2">
              <UFormField label="Thứ tự" required><UInput v-model.number="caseForm.order" type="number" min="0" class="w-full" /></UFormField>
              <UFormField label="Loại"><select v-model="caseForm.type" class="testdata-select"><option value="C">Test thường</option><option value="S">Bắt đầu batch</option><option value="E">Kết thúc batch</option></select></UFormField>
            </div>
            <template v-if="caseForm.type === 'C'">
              <div class="config-grid config-grid--2">
                <UFormField label="Input file"><UInput v-model="caseForm.input_file" class="w-full" placeholder="01.in" /></UFormField>
                <UFormField label="Output file"><UInput v-model="caseForm.output_file" class="w-full" placeholder="01.out" /></UFormField>
              </div>
              <div class="config-grid config-grid--2">
                <UFormField label="Điểm"><UInput v-model.number="caseForm.points" type="number" min="0" step="0.01" class="w-full" /></UFormField>
                <UFormField label="Checker riêng"><UInput v-model="caseForm.checker" class="w-full" placeholder="Để trống để dùng mặc định" /></UFormField>
              </div>
              <label class="case-pretest"><UCheckbox v-model="caseForm.is_pretest" /><span>Đây là pretest</span></label>
              <UFormField label="Checker args"><UTextarea v-model="caseForm.checker_args" :rows="2" class="w-full config-code" /></UFormField>
              <UFormField label="Generator args"><UTextarea v-model="caseForm.generator_args" :rows="2" class="w-full config-code" /></UFormField>
              <div class="config-grid config-grid--2">
                <UFormField label="Output prefix"><UInput v-model.number="caseForm.output_prefix" type="number" min="0" class="w-full" /></UFormField>
                <UFormField label="Output limit"><UInput v-model.number="caseForm.output_limit" type="number" min="0" class="w-full" /></UFormField>
              </div>
            </template>
            <UAlert v-else color="neutral" variant="soft" title="Mốc batch" description="Mốc bắt đầu/kết thúc không cần file input/output; thứ tự quyết định testcase nằm trong batch nào." />
          </div>
          <div class="case-dialog__footer"><UButton color="neutral" variant="ghost" label="Hủy" @click="caseModalOpen = false" /><UButton type="submit" icon="i-lucide-save" :label="editingCase ? 'Lưu testcase' : 'Thêm testcase'" :loading="isSavingCase" /></div>
        </form>
      </template>
    </UModal>
  </div>
</template>

<style scoped>
.testdata-loading { display: flex; min-height: 260px; align-items: center; justify-content: center; gap: 8px; color: var(--ui-text-muted); font-size: 13.5px; }
.testdata-metrics { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 12px; margin-bottom: 14px; }
.testdata-layout { display: grid; grid-template-columns: minmax(0, 1fr) 320px; gap: 14px; }
.testdata-main,
.testdata-side { display: grid; min-width: 0; align-content: start; gap: 14px; }
.testdata-panel { overflow: hidden; border: 1px solid var(--ui-border); border-radius: 8px; background: var(--ui-bg); }
.testdata-panel__header { display: flex; align-items: center; justify-content: space-between; gap: 12px; border-bottom: 1px solid var(--ui-border); padding: 12px 16px; }
.testdata-panel__header h2 { margin: 0; color: var(--ui-text-highlighted); font-size: 15px; font-weight: 600; }
.testdata-panel__header p { margin: 2px 0 0; color: var(--ui-text-muted); font-size: 12.5px; }
.testdata-panel__body { padding: 16px; }
.testcase-table-wrap { overflow-x: auto; }
.testcase-table { width: 100%; border-collapse: collapse; font-size: 13.5px; }
.testcase-table th { height: 38px; background: var(--ui-bg-muted); padding: 0 12px; color: var(--ui-text-muted); font-size: 12px; font-weight: 600; text-align: left; white-space: nowrap; }
.testcase-table td { border-top: 1px solid var(--ui-border-muted); padding: 9px 12px; color: var(--ui-text-muted); }
.testcase-table tbody tr:hover { background: var(--ui-bg-muted); }
.testcase-order { color: var(--ui-text-highlighted) !important; font-weight: 600; }
.testcase-file { max-width: 190px; overflow: hidden; font-family: ui-monospace, monospace; font-size: 12.5px; text-overflow: ellipsis; white-space: nowrap; }
.testcase-type { display: inline-flex; border-radius: 5px; background: var(--ui-bg-elevated); padding: 2px 8px; font-size: 12px; font-weight: 600; white-space: nowrap; }
.testcase-type[data-type='S'] { background: color-mix(in srgb, var(--ui-primary) 12%, transparent); color: var(--ui-primary); }
.testcase-type[data-type='E'] { background: rgb(168 85 247 / 12%); color: rgb(126 34 206); }
.testcase-yes { color: rgb(21 128 61); }
.testcase-no { color: var(--ui-text-dimmed); }
.testcase-actions { display: flex; justify-content: flex-end; gap: 2px; }
.testcase-pagination { display: flex; align-items: center; justify-content: space-between; gap: 10px; border-top: 1px solid var(--ui-border); padding: 10px 14px; color: var(--ui-text-muted); font-size: 13px; }
.testcase-pagination > div { display: flex; align-items: center; gap: 6px; }
.testcase-empty { padding: 36px 16px !important; color: var(--ui-text-dimmed) !important; text-align: center; }
.testcase-empty strong,
.testcase-empty span { display: block; margin: 3px; }
.testcase-empty strong { color: var(--ui-text); font-size: 14px; }
.testcase-empty span { font-size: 13px; }
.config-fields { display: grid; gap: 14px; }
.config-grid { display: grid; gap: 12px; }
.config-grid--2 { grid-template-columns: repeat(2, minmax(0, 1fr)); }
.config-grid--3 { grid-template-columns: repeat(3, minmax(0, 1fr)); }
.testdata-select { width: 100%; height: 34px; border: 1px solid var(--ui-border-accented); border-radius: 6px; outline: 0; background: var(--ui-bg); padding: 0 10px; color: var(--ui-text); font: inherit; font-size: 13px; }
.testdata-select:focus { border-color: var(--ui-primary); }
.config-code { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 12.5px; }
.config-switches { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px; }
.config-switches label { display: flex; align-items: flex-start; gap: 10px; border: 1px solid var(--ui-border); border-radius: 6px; padding: 10px 12px; }
.config-switches strong,
.config-switches small { display: block; }
.config-switches strong { color: var(--ui-text-highlighted); font-size: 13.5px; }
.config-switches small { margin-top: 2px; color: var(--ui-text-muted); font-size: 12px; }
.testdata-file-input { display: none; }
.testdata-dropzone { display: grid; width: 100%; min-height: 130px; place-items: center; align-content: center; gap: 6px; border: 1px dashed var(--ui-border-accented); border-radius: 8px; background: var(--ui-bg-muted); padding: 16px; color: var(--ui-text-muted); text-align: center; cursor: pointer; }
.testdata-dropzone:hover,
.testdata-dropzone--active { border-color: var(--ui-primary); background: color-mix(in srgb, var(--ui-primary) 6%, var(--ui-bg)); color: var(--ui-primary); }
.testdata-dropzone strong { max-width: 240px; overflow: hidden; color: var(--ui-text-highlighted); font-size: 13.5px; text-overflow: ellipsis; white-space: nowrap; }
.testdata-dropzone span { color: var(--ui-text-muted); font-size: 12px; line-height: 1.4; }
.testdata-files { max-height: 360px; overflow-y: auto; padding: 6px; }
.testdata-file-row { display: grid; grid-template-columns: auto minmax(0, 1fr) auto; align-items: center; gap: 8px; border-radius: 6px; padding: 5px 6px 5px 8px; color: var(--ui-text-muted); }
.testdata-file-row:hover { background: var(--ui-bg-muted); }
.testdata-file-row > span { overflow: hidden; font-family: ui-monospace, monospace; font-size: 12.5px; text-overflow: ellipsis; white-space: nowrap; }
.testdata-no-files { padding: 28px 12px; color: var(--ui-text-dimmed); font-size: 13px; text-align: center; }
.case-dialog { overflow: hidden; border-radius: 10px; background: var(--ui-bg); }
.case-dialog__header { display: flex; align-items: flex-start; justify-content: space-between; border-bottom: 1px solid var(--ui-border); padding: 14px 18px; }
.case-dialog__header h3 { margin: 0; color: var(--ui-text-highlighted); font-size: 15px; font-weight: 600; }
.case-dialog__header p { margin: 3px 0 0; color: var(--ui-text-muted); font-size: 12.5px; }
.case-dialog__body { display: grid; gap: 12px; padding: 16px 18px; }
.case-dialog__footer { display: flex; justify-content: flex-end; gap: 8px; border-top: 1px solid var(--ui-border); padding: 12px 18px; }
.case-pretest { display: flex; align-items: center; gap: 8px; color: var(--ui-text); font-size: 13.5px; }

@media (max-width: 1099px) {
  .testdata-layout { grid-template-columns: 1fr; }
  .testdata-side { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 799px) {
  .testdata-metrics { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .config-grid--3 { grid-template-columns: 1fr; }
}
@media (max-width: 639px) {
  .testdata-side,
  .config-grid--2,
  .config-switches { grid-template-columns: 1fr; }
}
</style>
