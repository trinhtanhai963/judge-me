<script setup lang="ts">
import type {
  LanguagesResponse,
  Problem,
  ProblemDetailResponse,
  ProblemGroupsResponse,
  ProblemTypesResponse,
  SourceVisibility,
} from '~/types/api'

const route = useRoute()
const api = useApi()
const toast = useToast()

const routeCode = String(route.params.code)
const isCreate = routeCode === 'create'
const problemCode = isCreate ? '' : routeCode

useHead({ title: isCreate ? 'Tạo bài tập' : `Chỉnh sửa ${problemCode}` })

const tabs = [
  { id: 'general', label: 'Cơ bản', icon: 'i-lucide-sliders-horizontal' },
  { id: 'content', label: 'Nội dung', icon: 'i-lucide-file-text' },
  { id: 'access', label: 'Hiển thị', icon: 'i-lucide-shield-check' },
  { id: 'judge', label: 'Chấm bài', icon: 'i-lucide-cpu' },
] as const
type EditorTab = (typeof tabs)[number]['id']

const activeTab = ref<EditorTab>('general')
const isSaving = ref(false)
const formError = ref('')

const state = reactive({
  code: '',
  name: '',
  description: '',
  summary: '',
  pdf_url: '',
  source: '',
  time_limit: 1,
  memory_limit: 65536,
  points: 100,
  partial: false,
  short_circuit: false,
  is_public: false,
  group_id: null as number | null,
  type_ids: [] as number[],
  language_ids: [] as number[],
  is_organization_private: false,
  organization_id: null as number | null,
  is_manually_managed: false,
  is_full_markup: false,
  submission_source_visibility_mode: 'F' as SourceVisibility,
  testcase_visibility_mode: 'O',
  testcase_result_visibility_mode: 'A',
  allow_view_feedback: false,
  date: '',
})

const { data: bootData, pending: pendingLoad, error: loadError } = await useAsyncData(
  `admin-problem-editor-${routeCode}`,
  async () => {
    const [groups, types, languages, detail] = await Promise.all([
      api.get<ProblemGroupsResponse>('/problem-groups'),
      api.get<ProblemTypesResponse>('/problem-types'),
      api.get<LanguagesResponse>('/languages'),
      isCreate ? Promise.resolve(null) : api.get<ProblemDetailResponse>(`/problems/${encodeURIComponent(problemCode)}`),
    ])
    return {
      groups: groups.groups,
      types: types.types,
      languages: languages.languages,
      detail,
    }
  },
)

function toLocalDateTime(value: string | null) {
  if (!value) return ''
  const date = new Date(value)
  const localDate = new Date(date.getTime() - date.getTimezoneOffset() * 60_000)
  return localDate.toISOString().slice(0, 16)
}

function normalizeMultiline(value: string | null | undefined) {
  return (value || '').replace(/\r\n?/g, '\n')
}

if (bootData.value?.detail) {
  const detail = bootData.value.detail
  const problem = detail.problem
  Object.assign(state, {
    code: problem.code,
    name: detail.name,
    description: normalizeMultiline(detail.description),
    summary: problem.summary || '',
    pdf_url: problem.pdf_url || '',
    source: problem.source || '',
    time_limit: problem.time_limit,
    memory_limit: problem.memory_limit,
    points: problem.points,
    partial: problem.partial ?? false,
    short_circuit: problem.short_circuit ?? false,
    is_public: problem.is_public ?? false,
    group_id: problem.group_id,
    type_ids: detail.types.map(type => type.id),
    language_ids: detail.allowed_languages.map(language => language.id),
    is_organization_private: problem.is_organization_private ?? false,
    organization_id: problem.organization_id,
    is_manually_managed: problem.is_manually_managed ?? false,
    is_full_markup: problem.is_full_markup ?? false,
    submission_source_visibility_mode: problem.submission_source_visibility_mode || 'F',
    testcase_visibility_mode: problem.testcase_visibility_mode || 'O',
    testcase_result_visibility_mode: problem.testcase_result_visibility_mode || 'A',
    allow_view_feedback: problem.allow_view_feedback ?? false,
    date: toLocalDateTime(problem.date),
  })
} else if (isCreate && bootData.value) {
  state.language_ids = bootData.value.languages.map(language => language.id)
}

function snapshot() {
  return JSON.stringify(state)
}

const initialSnapshot = ref(snapshot())
const isDirty = computed(() => snapshot() !== initialSnapshot.value)

const publishState = computed(() => {
  if (state.is_organization_private) return { label: 'Tổ chức', tone: 'organization' }
  if (state.is_public) return { label: 'Công khai', tone: 'public' }
  return { label: 'Bản nháp', tone: 'private' }
})

const selectedTypeCount = computed(() => state.type_ids.length)
const selectedLanguageCount = computed(() => state.language_ids.length)

function toggleSelection(collection: number[], id: number) {
  const index = collection.indexOf(id)
  if (index >= 0) collection.splice(index, 1)
  else collection.push(id)
}

function validate() {
  if (!/^[A-Za-z0-9_]{1,32}$/.test(state.code)) return 'Mã bài chỉ được chứa chữ, số, dấu gạch dưới và tối đa 32 ký tự.'
  if (!state.name.trim()) return 'Tên bài không được để trống.'
  if (!(state.time_limit > 0)) return 'Giới hạn thời gian phải lớn hơn 0.'
  if (!(state.memory_limit > 0)) return 'Giới hạn bộ nhớ phải lớn hơn 0.'
  if (state.points < 0) return 'Điểm bài không thể âm.'
  if (state.is_organization_private && !state.organization_id) return 'Cần nhập ID tổ chức khi giới hạn bài theo tổ chức.'
  return ''
}

function requestBody(): Record<string, unknown> {
  return {
    code: state.code.trim(),
    name: state.name.trim(),
    description: state.description,
    summary: state.summary,
    pdf_url: state.pdf_url.trim(),
    source: state.source.trim(),
    time_limit: Number(state.time_limit),
    memory_limit: Number(state.memory_limit),
    points: Number(state.points),
    partial: state.partial,
    short_circuit: state.short_circuit,
    is_public: state.is_public,
    group_id: state.group_id || null,
    type_ids: state.type_ids,
    language_ids: state.language_ids,
    is_organization_private: state.is_organization_private,
    organization_id: state.is_organization_private ? state.organization_id : null,
    is_manually_managed: state.is_manually_managed,
    is_full_markup: state.is_full_markup,
    submission_source_visibility_mode: state.submission_source_visibility_mode,
    testcase_visibility_mode: state.testcase_visibility_mode,
    testcase_result_visibility_mode: state.testcase_result_visibility_mode,
    allow_view_feedback: state.allow_view_feedback,
    date: state.date ? new Date(state.date).toISOString() : null,
  }
}

async function save(continueEditing: boolean) {
  formError.value = validate()
  if (formError.value) return

  isSaving.value = true
  try {
    if (isCreate) {
      const result = await api.post<{ problem: Problem }>('/problems', requestBody())
      initialSnapshot.value = snapshot()
      toast.add({ title: 'Đã tạo bài tập', description: `${result.problem.code} (${state.is_public ? 'Công khai' : 'Bản nháp'}).`, color: 'success' })
      await navigateTo(continueEditing ? `/admin/problems/${result.problem.code}` : '/admin/problems')
      return
    }

    const result = await api.put<{ message: string, rescored_submissions: number }>(
      `/problems/${encodeURIComponent(problemCode)}`,
      requestBody(),
    )
    initialSnapshot.value = snapshot()
    toast.add({
      title: 'Đã lưu thay đổi',
      description: result.rescored_submissions > 0
        ? `Đã tính lại điểm cho ${result.rescored_submissions} bài nộp.`
        : `Bài ${problemCode} đã được cập nhật.`,
      color: 'success',
    })
    if (!continueEditing) await navigateTo('/admin/problems')
  } catch (caught: unknown) {
    formError.value = caught instanceof Error ? caught.message : 'Không thể lưu bài tập.'
    toast.add({ title: 'Không thể lưu bài tập', description: formError.value, color: 'error' })
  } finally {
    isSaving.value = false
  }
}

onBeforeRouteLeave(() => {
  if (!isDirty.value || isSaving.value || !import.meta.client) return true
  return window.confirm('Bạn có thay đổi chưa lưu. Vẫn rời khỏi trang?')
})
</script>

<template>
  <div>
    <AdminPageHeader
      :title="isCreate ? 'Tạo bài tập' : `Chỉnh sửa ${problemCode}`"
      :description="isCreate ? 'Tạo bài tập mới.' : state.name"
    >
      <template #actions>
        <UButton
          v-if="!isCreate"
          :to="`/problems/${problemCode}`"
          target="_blank"
          icon="i-lucide-external-link"
          color="neutral"
          variant="outline"
          size="sm"
          label="Xem trang bài"
        />
        <UButton
          v-if="!isCreate"
          :to="`/admin/problems/${problemCode}/testdata`"
          icon="i-lucide-database"
          color="neutral"
          variant="outline"
          size="sm"
          label="Test data"
        />
      </template>
    </AdminPageHeader>

    <div v-if="pendingLoad" class="editor-loading">
      <UIcon name="i-lucide-loader-circle" class="size-5 animate-spin" />
      Đang tải cấu hình bài tập...
    </div>

    <UAlert
      v-else-if="loadError"
      color="error"
      variant="soft"
      title="Không thể tải bài tập"
      :description="loadError.message"
    />

    <form v-else class="editor-form" @submit.prevent="save(true)">
      <div class="editor-tabs" role="tablist" aria-label="Các phần của bài tập">
        <button
          v-for="tab in tabs"
          :key="tab.id"
          type="button"
          :class="{ 'editor-tab--active': activeTab === tab.id }"
          @click="activeTab = tab.id"
        >
          <UIcon :name="tab.icon" class="size-4" />
          {{ tab.label }}
        </button>
      </div>

      <UAlert
        v-if="formError"
        color="error"
        variant="soft"
        icon="i-lucide-circle-alert"
        title="Cần kiểm tra lại thông tin"
        :description="formError"
        class="editor-error"
      />

      <div class="editor-layout">
        <div class="editor-main">
          <section v-show="activeTab === 'general'" class="editor-panel">
            <div class="editor-panel__header">
              <h2>Thông tin cơ bản</h2>
            </div>
            <div class="editor-panel__body editor-fields">
              <div class="editor-grid editor-grid--2">
                <UFormField label="Mã bài" required hint="A-Z, 0-9, _ (tối đa 32)">
                  <UInput v-model="state.code" :disabled="!isCreate" class="w-full" placeholder="VD: APLUSB" />
                </UFormField>
                <UFormField label="Tên bài" required>
                  <UInput v-model="state.name" class="w-full" placeholder="Tên bài" />
                </UFormField>
              </div>

              <div class="editor-grid editor-grid--3">
                <UFormField label="Điểm">
                  <UInput v-model.number="state.points" type="number" min="0" step="0.01" class="w-full" />
                </UFormField>
                <UFormField label="Thời gian (giây)">
                  <UInput v-model.number="state.time_limit" type="number" min="0.001" step="0.001" class="w-full" />
                </UFormField>
                <UFormField label="Bộ nhớ (KB)" hint="65536 KB = 64 MB">
                  <UInput v-model.number="state.memory_limit" type="number" min="1" class="w-full" />
                </UFormField>
              </div>

              <div class="editor-grid editor-grid--2">
                <UFormField label="Nhóm bài">
                  <select v-model.number="state.group_id" class="editor-select">
                    <option :value="null">Không phân nhóm</option>
                    <option v-for="group in bootData?.groups || []" :key="group.id" :value="group.id">{{ group.full_name }}</option>
                  </select>
                </UFormField>
                <UFormField label="Nguồn bài">
                  <UInput v-model="state.source" class="w-full" placeholder="Kỳ thi / nguồn" />
                </UFormField>
              </div>

              <UFormField label="Ngày công bố" hint="Chỉ hiển thị, không tự công khai">
                <UInput v-model="state.date" type="datetime-local" class="w-full" />
              </UFormField>
            </div>
          </section>

          <section v-show="activeTab === 'content'" class="editor-panel">
            <div class="editor-panel__header">
              <h2>Nội dung bài</h2>
            </div>
            <div class="editor-panel__body editor-fields">
              <UFormField label="Đề bài (Markdown)">
                <UTextarea v-model="state.description" :rows="20" autoresize class="w-full editor-markdown" placeholder="Nhập nội dung đề bài..." />
              </UFormField>
              <UFormField label="Tóm tắt" hint="Mô tả ngắn (SEO)">
                <UTextarea v-model="state.summary" :rows="3" class="w-full" />
              </UFormField>
              <UFormField label="URL đề PDF">
                <UInput v-model="state.pdf_url" type="url" class="w-full" placeholder="https://..." />
              </UFormField>
              <div class="editor-switches">
                <label class="editor-switch-card">
                  <UCheckbox v-model="state.is_full_markup" />
                  <span><strong>Markdown đầy đủ</strong><small>Cho phép HTML/markup nâng cao.</small></span>
                </label>
              </div>
            </div>
          </section>

          <section v-show="activeTab === 'access'" class="editor-panel">
            <div class="editor-panel__header">
              <h2>Hiển thị &amp; truy cập</h2>
            </div>
            <div class="editor-panel__body editor-fields">
              <div class="editor-switches">
                <label class="editor-switch-card">
                  <UCheckbox v-model="state.is_public" />
                  <span><strong>Công khai</strong><small>Hiển thị cho người dùng.</small></span>
                </label>
                <label class="editor-switch-card">
                  <UCheckbox v-model="state.is_organization_private" />
                  <span><strong>Giới hạn tổ chức</strong><small>Chỉ thành viên tổ chức xem.</small></span>
                </label>
              </div>

              <UFormField v-if="state.is_organization_private" label="ID tổ chức" required>
                <UInput v-model.number="state.organization_id" type="number" min="1" class="w-full" />
              </UFormField>

              <div class="editor-grid editor-grid--2">
                <UFormField label="Ai được xem source bài nộp">
                  <select v-model="state.submission_source_visibility_mode" class="editor-select">
                    <option value="F">Theo cấu hình toàn hệ thống</option>
                    <option value="A">Luôn hiển thị</option>
                    <option value="S">Sau khi giải được bài</option>
                    <option value="O">Chỉ bài nộp của chính mình</option>
                  </select>
                </UFormField>
                <UFormField label="Ai được xem testcase">
                  <select v-model="state.testcase_visibility_mode" class="editor-select">
                    <option value="O">Chỉ tác giả</option>
                    <option value="C">Khi không ở trong contest</option>
                    <option value="A">Luôn hiển thị</option>
                  </select>
                </UFormField>
              </div>
            </div>
          </section>

          <section v-show="activeTab === 'judge'" class="editor-panel">
            <div class="editor-panel__header">
              <h2>Cấu hình chấm bài</h2>
            </div>
            <div class="editor-panel__body editor-fields">
              <div class="editor-switches">
                <label class="editor-switch-card">
                  <UCheckbox v-model="state.partial" />
                  <span><strong>Điểm thành phần</strong><small>Tính điểm theo testcase.</small></span>
                </label>
                <label class="editor-switch-card">
                  <UCheckbox v-model="state.short_circuit" />
                  <span><strong>Dừng sớm</strong><small>Dừng khi đủ kết luận.</small></span>
                </label>
                <label class="editor-switch-card">
                  <UCheckbox v-model="state.allow_view_feedback" />
                  <span><strong>Checker feedback</strong><small>Hiện phản hồi từ checker.</small></span>
                </label>
                <label class="editor-switch-card">
                  <UCheckbox v-model="state.is_manually_managed" />
                  <span><strong>Quản lý test thủ công</strong><small>Tắt tự đồng bộ từ máy chấm.</small></span>
                </label>
              </div>

              <UFormField label="Mức chi tiết kết quả testcase">
                <select v-model="state.testcase_result_visibility_mode" class="editor-select">
                  <option value="A">Hiện tất cả testcase</option>
                  <option value="B">Chỉ hiện kết quả batch</option>
                  <option value="S">Chỉ hiện kết quả bài nộp</option>
                </select>
              </UFormField>

              <div>
                <div class="editor-section-label">
                  <span>Ngôn ngữ được phép</span>
                  <small>{{ selectedLanguageCount }}/{{ bootData?.languages.length || 0 }} đã chọn</small>
                </div>
                <div class="editor-choice-grid">
                  <label
                    v-for="language in bootData?.languages || []"
                    :key="language.id"
                    class="editor-choice"
                    :class="{ 'editor-choice--selected': state.language_ids.includes(language.id) }"
                  >
                    <input
                      type="checkbox"
                      :checked="state.language_ids.includes(language.id)"
                      @change="toggleSelection(state.language_ids, language.id)"
                    >
                    <span><strong>{{ language.key }}</strong><small>{{ language.name }}</small></span>
                  </label>
                </div>
              </div>

              <div v-if="!isCreate" class="editor-testdata-callout">
                <div>
                  <strong>Test data và checker</strong>
                  <span>Quản lý file, batch, điểm testcase và cấu hình checker ở màn riêng.</span>
                </div>
                <UButton :to="`/admin/problems/${problemCode}/testdata`" icon="i-lucide-arrow-right" trailing color="neutral" variant="outline" label="Mở Test data" />
              </div>
            </div>
          </section>

          <section class="editor-panel editor-types-panel">
            <div class="editor-panel__header">
              <h2>Loại bài</h2>
              <p>{{ selectedTypeCount }} loại đã chọn.</p>
            </div>
            <div class="editor-panel__body">
              <div class="editor-type-list">
                <button
                  v-for="type in bootData?.types || []"
                  :key="type.id"
                  type="button"
                  :class="{ 'editor-type--selected': state.type_ids.includes(type.id) }"
                  @click="toggleSelection(state.type_ids, type.id)"
                >
                  <UIcon :name="state.type_ids.includes(type.id) ? 'i-lucide-check' : 'i-lucide-plus'" class="size-3" />
                  {{ type.full_name }}
                </button>
                <span v-if="!bootData?.types.length" class="editor-no-options">Chưa có loại bài nào trong hệ thống.</span>
              </div>
            </div>
          </section>
        </div>

        <aside class="editor-side">
          <section class="editor-panel">
            <div class="editor-panel__header">
              <h2>Trạng thái</h2>
            </div>
            <div class="editor-panel__body editor-summary">
              <span class="editor-publish-state" :data-tone="publishState.tone"><i />{{ publishState.label }}</span>
              <dl>
                <div><dt>Mã bài</dt><dd>{{ state.code || 'Chưa đặt' }}</dd></div>
                <div><dt>Điểm</dt><dd>{{ state.points }}</dd></div>
                <div><dt>Giới hạn</dt><dd>{{ state.time_limit }}s · {{ state.memory_limit }}KB</dd></div>
                <div v-if="bootData?.detail?.authors.length"><dt>Tác giả</dt><dd>{{ bootData.detail.authors.map(author => author.username).join(', ') }}</dd></div>
              </dl>
              <small v-if="isDirty" class="editor-unsaved"><UIcon name="i-lucide-circle-dot" class="size-3" /> Chưa lưu</small>
              <small v-else class="editor-saved"><UIcon name="i-lucide-check" class="size-3" /> Đã lưu</small>
            </div>
          </section>
        </aside>
      </div>

      <div class="editor-savebar">
        <UButton to="/admin/problems" color="neutral" variant="ghost" label="Quay lại" />
        <span v-if="isDirty">Có thay đổi chưa lưu</span>
        <span v-else>Đã lưu</span>
        <div>
          <UButton color="neutral" variant="outline" label="Lưu và đóng" :loading="isSaving" @click="save(false)" />
          <UButton type="submit" icon="i-lucide-save" :label="isCreate ? 'Tạo và tiếp tục' : 'Lưu thay đổi'" :loading="isSaving" />
        </div>
      </div>
    </form>
  </div>
</template>

<style scoped>
.editor-loading { display: flex; min-height: 260px; align-items: center; justify-content: center; gap: 8px; color: var(--ui-text-muted); font-size: 13.5px; }
.editor-form { padding-bottom: 72px; }
.editor-tabs { display: flex; gap: 4px; overflow-x: auto; margin-bottom: 14px; border-bottom: 1px solid var(--ui-border); }
.editor-tabs button { display: flex; min-width: max-content; height: 38px; align-items: center; gap: 7px; border: 0; border-bottom: 2px solid transparent; background: transparent; padding: 0 14px; color: var(--ui-text-muted); font-size: 13.5px; font-weight: 500; cursor: pointer; }
.editor-tabs button:hover { color: var(--ui-text); }
.editor-tabs .editor-tab--active { border-bottom-color: var(--ui-primary); color: var(--ui-primary); font-weight: 600; }
.editor-error { margin-bottom: 14px; }
.editor-layout { display: grid; grid-template-columns: minmax(0, 1fr) 270px; gap: 14px; }
.editor-main,
.editor-side { display: grid; min-width: 0; align-content: start; gap: 14px; }
.editor-panel { overflow: hidden; border: 1px solid var(--ui-border); border-radius: 8px; background: var(--ui-bg); }
.editor-panel__header { border-bottom: 1px solid var(--ui-border); padding: 12px 16px; }
.editor-panel__header h2 { margin: 0; color: var(--ui-text-highlighted); font-size: 15px; font-weight: 600; }
.editor-panel__header p { margin: 3px 0 0; color: var(--ui-text-muted); font-size: 12.5px; }
.editor-panel__body { padding: 16px; }
.editor-fields { display: grid; gap: 16px; }
.editor-grid { display: grid; gap: 12px; }
.editor-grid--2 { grid-template-columns: repeat(2, minmax(0, 1fr)); }
.editor-grid--3 { grid-template-columns: repeat(3, minmax(0, 1fr)); }
.editor-select { width: 100%; height: 34px; border: 1px solid var(--ui-border-accented); border-radius: 6px; outline: none; background: var(--ui-bg); padding: 0 10px; color: var(--ui-text); font: inherit; font-size: 13px; }
.editor-select:focus { border-color: var(--ui-primary); }
.editor-markdown { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 13px; line-height: 1.6; }
.editor-switches { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px; }
.editor-switch-card { display: flex; align-items: flex-start; gap: 10px; border: 1px solid var(--ui-border); border-radius: 6px; padding: 11px 12px; cursor: pointer; }
.editor-switch-card:hover { background: var(--ui-bg-muted); }
.editor-switch-card strong,
.editor-switch-card small { display: block; }
.editor-switch-card strong { color: var(--ui-text-highlighted); font-size: 13.5px; font-weight: 600; }
.editor-switch-card small { margin-top: 2px; color: var(--ui-text-muted); font-size: 12px; line-height: 1.4; }
.editor-section-label { display: flex; align-items: center; justify-content: space-between; margin-bottom: 8px; color: var(--ui-text); font-size: 13.5px; font-weight: 600; }
.editor-section-label small { color: var(--ui-text-muted); font-size: 12.5px; font-weight: 400; }
.editor-choice-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 8px; }
.editor-choice { display: flex; min-width: 0; align-items: center; gap: 8px; border: 1px solid var(--ui-border); border-radius: 6px; padding: 8px 10px; cursor: pointer; }
.editor-choice--selected { border-color: color-mix(in srgb, var(--ui-primary) 50%, var(--ui-border)); background: color-mix(in srgb, var(--ui-primary) 6%, transparent); }
.editor-choice input { accent-color: var(--ui-primary); }
.editor-choice span { min-width: 0; }
.editor-choice strong,
.editor-choice small { display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.editor-choice strong { color: var(--ui-text-highlighted); font-size: 13px; }
.editor-choice small { margin-top: 1px; color: var(--ui-text-muted); font-size: 12px; }
.editor-testdata-callout { display: flex; align-items: center; justify-content: space-between; gap: 12px; border: 1px dashed var(--ui-border-accented); border-radius: 6px; padding: 12px 14px; }
.editor-testdata-callout strong,
.editor-testdata-callout span { display: block; }
.editor-testdata-callout strong { color: var(--ui-text-highlighted); font-size: 13.5px; }
.editor-testdata-callout span { margin-top: 2px; color: var(--ui-text-muted); font-size: 12.5px; }
.editor-types-panel { margin-top: 0; }
.editor-type-list { display: flex; flex-wrap: wrap; gap: 6px; }
.editor-type-list button { display: inline-flex; align-items: center; gap: 5px; border: 1px solid var(--ui-border); border-radius: 6px; background: transparent; padding: 5px 10px; color: var(--ui-text-muted); font-size: 12.5px; cursor: pointer; }
.editor-type-list button:hover { border-color: var(--ui-border-accented); color: var(--ui-text); }
.editor-type-list .editor-type--selected { border-color: color-mix(in srgb, var(--ui-primary) 45%, var(--ui-border)); background: color-mix(in srgb, var(--ui-primary) 10%, transparent); color: var(--ui-primary); font-weight: 600; }
.editor-no-options { color: var(--ui-text-dimmed); font-size: 13px; }
.editor-summary { display: grid; gap: 12px; }
.editor-publish-state { display: inline-flex; width: fit-content; align-items: center; gap: 6px; border-radius: 5px; background: var(--ui-bg-elevated); padding: 4px 10px; color: var(--ui-text-muted); font-size: 12px; font-weight: 600; }
.editor-publish-state i { width: 6px; height: 6px; border-radius: 50%; background: currentColor; }
.editor-publish-state[data-tone='public'] { background: rgb(34 197 94 / 12%); color: rgb(21 128 61); }
.editor-publish-state[data-tone='private'] { background: rgb(245 158 11 / 14%); color: rgb(180 83 9); }
.editor-publish-state[data-tone='organization'] { background: color-mix(in srgb, var(--ui-primary) 12%, transparent); color: var(--ui-primary); }
.editor-summary dl { display: grid; gap: 8px; margin: 0; }
.editor-summary dl > div { display: flex; justify-content: space-between; gap: 8px; font-size: 13px; }
.editor-summary dt { color: var(--ui-text-muted); }
.editor-summary dd { overflow: hidden; margin: 0; color: var(--ui-text); font-weight: 500; text-align: right; text-overflow: ellipsis; white-space: nowrap; }
.editor-unsaved,
.editor-saved { display: flex; align-items: center; gap: 5px; font-size: 12.5px; }
.editor-unsaved { color: rgb(180 83 9); }
.editor-saved { color: rgb(21 128 61); }
.editor-help .editor-panel__body { display: flex; align-items: flex-start; gap: 8px; color: var(--ui-text-muted); }
.editor-help p { margin: 0; color: var(--ui-text-muted); font-size: 12.5px; line-height: 1.5; }
.editor-help strong { color: var(--ui-text); }
.editor-savebar { position: fixed; right: 0; bottom: 0; left: var(--admin-sidebar-width); z-index: 15; display: flex; min-height: 54px; align-items: center; gap: 10px; border-top: 1px solid var(--ui-border); background: var(--ui-bg); padding: 8px 24px; }
.editor-savebar > span { color: var(--ui-text-muted); font-size: 13px; }
.editor-savebar > div { display: flex; gap: 8px; margin-left: auto; }

@media (max-width: 999px) {
  .editor-layout { grid-template-columns: 1fr; }
  .editor-side { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}

@media (max-width: 767px) {
  .editor-savebar { left: 0; padding: 8px 14px; }
  .editor-grid--3 { grid-template-columns: 1fr; }
  .editor-choice-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}

@media (max-width: 639px) {
  .editor-grid--2,
  .editor-switches,
  .editor-side { grid-template-columns: 1fr; }
  .editor-savebar > span,
  .editor-savebar > a { display: none; }
  .editor-savebar > div { width: 100%; }
  .editor-savebar > div > * { flex: 1; }
}
</style>
