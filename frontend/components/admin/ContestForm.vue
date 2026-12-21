<script setup lang="ts">
import type { ContestItem, ContestProblem } from '~/types/api'

// Shared create/edit form for a contest. `contestKey` empty means create.
// The payload mirrors services.ContestInput on the Go side: omitted pointer
// fields fall back to the schema default on create.
const props = defineProps<{ contestKey?: string }>()

const api = useApi()
const toast = useToast()

const isEdit = computed(() => Boolean(props.contestKey))

interface ProblemRow {
  problem_code: string
  points: number
  partial: boolean
  short_name: string
}

const form = reactive({
  key: '',
  name: '',
  description: '',
  summary: '',
  start_time: '',
  end_time: '',
  time_limit_minutes: '' as string,
  frozen_last_minutes: 0,
  is_visible: false,
  is_rated: false,
  is_organization_private: false,
  hide_problem_tags: false,
  run_pretests_only: false,
  use_clarifications: false,
  scoreboard_visibility: 'V',
  format_name: 'default',
  format_lso: false,
  format_cumtime: false,
  points_precision: 3,
  rate_all: false,
  rate_disqualified: true,
  rating_floor: '' as string,
  rating_ceiling: '' as string,
  access_code: '',
})

// Follow the format default only until a penalty is saved or entered, including zero.
const penaltyOverride = ref<number>()
const penalty = computed({
  get: () => penaltyOverride.value ?? (form.format_name === 'icpc' ? 20 : 5),
  set: (value: number) => { penaltyOverride.value = value },
})

const problems = ref<ProblemRow[]>([])
const availableProblems = ref<Array<{ code: string; name: string }>>([])
const loading = ref(false)
const saving = ref(false)
const loadError = ref('')

onMounted(async () => {
  try {
    const res = await api.get<{ problems: Array<{ code: string; name: string }> }>('/problems', { per_page: 200 })
    availableProblems.value = res.problems ?? []
  } catch {
    availableProblems.value = []
  }
})

/** `datetime-local` needs `YYYY-MM-DDTHH:mm` in local time. */
function toLocalInput(iso: string | null | undefined): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function fromLocalInput(value: string): string | null {
  if (!value) return null
  const d = new Date(value)
  return Number.isNaN(d.getTime()) ? null : d.toISOString()
}

if (isEdit.value) {
  loading.value = true
  try {
    const [detail, probs] = await Promise.all([
      api.get<{ contest: ContestItem & Record<string, unknown> }>(`/contests/${props.contestKey}`),
      api.get<{ problems: ContestProblem[] }>(`/contests/${props.contestKey}/problems`)
        .catch(() => ({ problems: [] as ContestProblem[] })),
    ])
    const c = detail.contest as Record<string, any>
    form.key = String(c.key ?? '')
    form.name = String(c.name ?? '')
    form.description = String(c.description ?? '')
    form.summary = String(c.summary ?? '')
    form.start_time = toLocalInput(c.start_time)
    form.end_time = toLocalInput(c.end_time)
    // The API carries INTERVAL as microseconds.
    form.time_limit_minutes = c.time_limit ? String(Math.round(Number(c.time_limit) / 60_000_000)) : ''
    form.frozen_last_minutes = Number(c.frozen_last_minutes ?? 0)
    form.is_visible = Boolean(c.is_visible)
    form.is_rated = Boolean(c.is_rated)
    form.is_organization_private = Boolean(c.is_organization_private)
    form.hide_problem_tags = Boolean(c.hide_problem_tags)
    form.run_pretests_only = Boolean(c.run_pretests_only)
    form.use_clarifications = Boolean(c.use_clarifications)
    form.scoreboard_visibility = String(c.scoreboard_visibility ?? 'V')
    form.format_name = String(c.format_name ?? 'default')
    const cfg = (c.format_config && typeof c.format_config === 'object') ? c.format_config as Record<string, any> : {}
    if (cfg.penalty != null) penaltyOverride.value = Number(cfg.penalty)
    form.format_lso = Boolean(cfg.LSO)
    form.format_cumtime = Boolean(cfg.cumtime)
    form.points_precision = Number(c.points_precision ?? 3)
    form.rate_all = Boolean(c.rate_all)
    form.rate_disqualified = c.rate_disqualified !== false
    form.rating_floor = c.rating_floor == null ? '' : String(c.rating_floor)
    form.rating_ceiling = c.rating_ceiling == null ? '' : String(c.rating_ceiling)
    form.access_code = String(c.access_code ?? '')

    problems.value = probs.problems.map(p => ({
      problem_code: p.problem_code,
      points: p.points,
      partial: p.partial !== false,
      short_name: p.short_name ?? '',
    }))
  } catch (caught: unknown) {
    loadError.value = caught instanceof Error ? caught.message : 'Không tải được kỳ thi'
  } finally {
    loading.value = false
  }
}

function addProblem() {
  problems.value.push({ problem_code: '', points: 100, partial: true, short_name: '' })
}

function removeProblem(index: number) {
  problems.value.splice(index, 1)
}

function numberOrNull(value: string): number | null {
  const trimmed = value.trim()
  if (!trimmed) return null
  const n = Number(trimmed)
  return Number.isFinite(n) ? n : null
}

async function save() {
  const start = fromLocalInput(form.start_time)
  const end = fromLocalInput(form.end_time)
  if (!form.name.trim()) {
    toast.add({ title: 'Thiếu tên kỳ thi', color: 'warning' })
    return
  }
  if (!start || !end) {
    toast.add({ title: 'Thiếu thời gian bắt đầu hoặc kết thúc', color: 'warning' })
    return
  }
  if (new Date(end) <= new Date(start)) {
    toast.add({ title: 'Thời gian kết thúc phải sau thời gian bắt đầu', color: 'warning' })
    return
  }
  const badProblem = problems.value.find(p => !p.problem_code.trim())
  if (badProblem) {
    toast.add({ title: 'Có bài chưa nhập mã', color: 'warning' })
    return
  }

  const minutes = numberOrNull(form.time_limit_minutes)

  const payload = {
    key: form.key.trim(),
    name: form.name.trim(),
    description: form.description,
    summary: form.summary,
    start_time: start,
    end_time: end,
    time_limit_seconds: minutes === null ? null : Math.round(minutes * 60),
    frozen_last_minutes: form.frozen_last_minutes,
    is_visible: form.is_visible,
    is_rated: form.is_rated,
    is_organization_private: form.is_organization_private,
    hide_problem_tags: form.hide_problem_tags,
    run_pretests_only: form.run_pretests_only,
    use_clarifications: form.use_clarifications,
    scoreboard_visibility: form.scoreboard_visibility,
    format_name: form.format_name,
    format_config: (() => {
      if (form.format_name === 'vnoj') return { penalty: Math.max(0, Number(penalty.value) || 0), LSO: form.format_lso }
      if (form.format_name === 'icpc' || form.format_name === 'atcoder') return { penalty: Math.max(0, Number(penalty.value) || 0) }
      if (form.format_name === 'ioi16' || form.format_name === 'ioi') return { cumtime: form.format_cumtime }
      return {}
    })(),
    points_precision: form.points_precision,
    rate_all: form.rate_all,
    rate_disqualified: form.rate_disqualified,
    rating_floor: numberOrNull(form.rating_floor),
    rating_ceiling: numberOrNull(form.rating_ceiling),
    access_code: form.access_code || null,
    problems: problems.value.map((p, i) => ({
      problem_code: p.problem_code.trim(),
      points: Number(p.points) || 0,
      partial: p.partial,
      order: i,
      short_name: p.short_name.trim() || null,
    })),
  }

  saving.value = true
  try {
    if (isEdit.value) {
      await api.put(`/contests/${props.contestKey}`, payload)
      toast.add({ title: 'Đã lưu kỳ thi', color: 'success' })
    } else {
      await api.post('/contests', payload)
      toast.add({ title: 'Đã tạo kỳ thi', color: 'success' })
      await navigateTo(`/admin/contests/${payload.key}`)
    }
  } catch (caught: unknown) {
    toast.add({
      title: isEdit.value ? 'Không thể lưu' : 'Không thể tạo kỳ thi',
      description: caught instanceof Error ? caught.message : 'Đã xảy ra lỗi không xác định.',
      color: 'error',
    })
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div>
    <UAlert
      v-if="loadError"
      title="Không tải được kỳ thi"
      :description="loadError"
      color="error"
      variant="soft"
      class="cf-alert"
    />

    <form class="cf-form" @submit.prevent="save">
      <section class="cf-card">
        <h3>Thông tin chung</h3>
        <div class="cf-grid">
          <UFormField label="Mã kỳ thi" required :hint="isEdit ? 'Không đổi được' : 'A-Z, 0-9, _, - (tối đa 32)'">
            <UInput v-model="form.key" :disabled="isEdit" class="w-full" />
          </UFormField>
          <UFormField label="Tên kỳ thi" required>
            <UInput v-model="form.name" class="w-full" />
          </UFormField>
          <UFormField label="Bắt đầu" required>
            <UInput v-model="form.start_time" type="datetime-local" class="w-full" />
          </UFormField>
          <UFormField label="Kết thúc" required>
            <UInput v-model="form.end_time" type="datetime-local" class="w-full" />
          </UFormField>
          <UFormField label="Giới hạn thời gian (phút)" hint="Để trống = cả kỳ thi">
            <UInput v-model="form.time_limit_minutes" type="number" min="1" class="w-full" />
          </UFormField>
          <UFormField label="Đóng băng bảng điểm (phút cuối)">
            <UInput v-model.number="form.frozen_last_minutes" type="number" min="0" class="w-full" />
          </UFormField>
        </div>

        <UFormField label="Mô tả (markdown)" class="cf-block">
          <UTextarea v-model="form.description" :rows="8" class="w-full" />
        </UFormField>
        <UFormField label="Tóm tắt (dùng cho SEO)" class="cf-block">
          <UTextarea v-model="form.summary" :rows="2" class="w-full" />
        </UFormField>
      </section>

      <section class="cf-card">
        <h3>Thể thức &amp; hiển thị</h3>
        <div class="cf-grid">
          <UFormField label="Thể thức">
            <select v-model="form.format_name" class="cf-select">
              <option value="default">default (DMOJ chuẩn)</option>
              <option value="vnoj">vnoj (VNOJ — penalty + LSO)</option>
              <option value="icpc">icpc (ICPC — số bài + phạt phút)</option>
              <option value="ioi16">ioi16 (IOI — cộng max từng subtask)</option>
              <option value="atcoder">atcoder (AtCoder — max AC + penalty)</option>
            </select>
          </UFormField>
          <UFormField v-if="['vnoj', 'icpc', 'atcoder'].includes(form.format_name)" label="Phạt mỗi lần nộp sai (phút)">
            <UInput v-model.number="penalty" type="number" min="0" class="w-full" />
          </UFormField>
          <UFormField label="Bảng điểm">
            <select v-model="form.scoreboard_visibility" class="cf-select">
              <option value="V">Luôn hiện</option>
              <option value="C">Chỉ trong kỳ thi</option>
              <option value="P">Sau khi tham gia</option>
              <option value="H">Ẩn</option>
            </select>
          </UFormField>
          <UFormField label="Số chữ số thập phân của điểm">
            <UInput v-model.number="form.points_precision" type="number" min="0" max="10" class="w-full" />
          </UFormField>
          <UFormField label="Mã truy cập" hint="Tùy chọn">
            <UInput v-model="form.access_code" class="w-full" />
          </UFormField>
        </div>

        <div class="cf-checks">
          <label><input v-model="form.is_visible" type="checkbox" /> Công khai kỳ thi</label>
          <label><input v-model="form.is_organization_private" type="checkbox" /> Chỉ dành cho tổ chức</label>
          <label><input v-model="form.hide_problem_tags" type="checkbox" /> Ẩn nhãn bài tập</label>
          <label><input v-model="form.run_pretests_only" type="checkbox" /> Chỉ chạy pretest</label>
          <label><input v-model="form.use_clarifications" type="checkbox" /> Cho phép hỏi đáp</label>
          <label v-if="form.format_name === 'vnoj'"><input v-model="form.format_lso" type="checkbox" /> VNOJ LSO (chỉ tính thời gian bài cuối)</label>
          <label v-if="form.format_name === 'ioi16' || form.format_name === 'ioi'"><input v-model="form.format_cumtime" type="checkbox" /> IOI tính thời gian phụ (cumtime)</label>
        </div>
      </section>

      <section class="cf-card">
        <h3>Rating</h3>
        <div class="cf-checks">
          <label><input v-model="form.is_rated" type="checkbox" /> Kỳ thi tính rating</label>
          <label><input v-model="form.rate_all" type="checkbox" /> Tính cả thí sinh không nộp bài</label>
          <label><input v-model="form.rate_disqualified" type="checkbox" /> Tính cả thí sinh bị loại</label>
        </div>
        <div class="cf-grid">
          <UFormField label="Rating tối thiểu" hint="Không giới hạn">
            <UInput v-model="form.rating_floor" type="number" class="w-full" />
          </UFormField>
          <UFormField label="Rating tối đa" hint="Không giới hạn">
            <UInput v-model="form.rating_ceiling" type="number" class="w-full" />
          </UFormField>
        </div>
        <p class="cf-note">
          Rating được tính bằng lệnh riêng ở trang danh sách, sau khi kết quả đã chốt.
        </p>
      </section>

      <section class="cf-card">
        <div class="cf-card__head">
          <h3>Bài tập ({{ problems.length }})</h3>
          <UButton icon="i-lucide-plus" size="xs" color="neutral" variant="outline" label="Thêm bài" @click="addProblem" />
        </div>

        <p v-if="!problems.length" class="cf-note">Chưa có bài nào. Thêm ít nhất một bài trước khi mở kỳ thi.</p>

        <table v-else class="cf-table">
          <thead>
            <tr>
              <th>#</th>
              <th>Mã bài</th>
              <th>Điểm</th>
              <th>Nhãn ngắn</th>
              <th>Điểm thành phần</th>
              <th aria-label="Thao tác" />
            </tr>
          </thead>
          <tbody>
            <tr v-for="(p, i) in problems" :key="i">
              <td>{{ i + 1 }}</td>
              <td><UInput v-model="p.problem_code" list="cf-problem-codes" size="xs" placeholder="VD: AB1" /></td>
              <td><UInput v-model.number="p.points" type="number" min="0" size="xs" class="cf-narrow" /></td>
              <td><UInput v-model="p.short_name" size="xs" class="cf-narrow" /></td>
              <td><input v-model="p.partial" type="checkbox" /></td>
              <td>
                <UButton icon="i-lucide-trash-2" color="error" variant="ghost" size="xs" aria-label="Xóa bài" @click="removeProblem(i)" />
              </td>
            </tr>
          </tbody>
        </table>

        <datalist id="cf-problem-codes">
          <option v-for="item in availableProblems" :key="item.code" :value="item.code">
            {{ item.code }} — {{ item.name }}
          </option>
        </datalist>

        <p class="cf-note">
          Danh sách này <strong>thay thế toàn bộ</strong> bài tập của kỳ thi khi lưu.
        </p>
      </section>

      <div class="cf-actions">
        <UButton to="/admin/contests" color="neutral" variant="ghost" label="Quay lại" />
        <UButton type="submit" :loading="saving" :label="isEdit ? 'Lưu thay đổi' : 'Tạo kỳ thi'" />
      </div>
    </form>
  </div>
</template>

<style scoped>
.cf-alert { margin-bottom: 14px; }
.cf-form { display: grid; gap: 14px; }
.cf-card { border: 1px solid var(--ui-border); border-radius: 8px; background: var(--ui-bg); padding: 16px; }
.cf-card h3 { margin: 0 0 14px; color: var(--ui-text-highlighted); font-size: 15px; font-weight: 600; }
.cf-card__head { display: flex; align-items: center; justify-content: space-between; gap: 10px; margin-bottom: 12px; }
.cf-card__head h3 { margin: 0; }
.cf-grid { display: grid; align-items: end; gap: 12px; grid-template-columns: repeat(2, minmax(0, 1fr)); }
@media (max-width: 720px) { .cf-grid { grid-template-columns: 1fr; } }
.cf-block { margin-top: 12px; }
.cf-checks { display: flex; flex-wrap: wrap; gap: 16px; margin: 6px 0 12px; color: var(--ui-text); font-size: 13.5px; }
.cf-checks label { display: inline-flex; align-items: center; gap: 7px; cursor: pointer; }
.cf-note { margin: 10px 0 0; color: var(--ui-text-muted); font-size: 12.5px; }
.cf-select {
  width: 100%;
  height: 32px;
  border: 1px solid var(--ui-border-accented);
  border-radius: 6px;
  outline: none;
  background: var(--ui-bg);
  padding: 0 10px;
  color: var(--ui-text);
  font: inherit;
  font-size: 13px;
}
.cf-select:focus { border-color: var(--ui-primary); }
.cf-table { width: 100%; border-collapse: collapse; font-size: 13.5px; }
.cf-table th { border-bottom: 1px solid var(--ui-border); padding: 8px 10px; color: var(--ui-text-muted); font-size: 12px; font-weight: 600; text-align: left; }
.cf-table td { border-bottom: 1px solid var(--ui-border-muted); padding: 8px 10px; color: var(--ui-text-muted); vertical-align: middle; }
.cf-narrow { width: 110px; }
.cf-actions { display: flex; justify-content: flex-end; gap: 8px; }
</style>
