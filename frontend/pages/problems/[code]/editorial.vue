<script setup lang="ts">
import MarkdownIt from 'markdown-it'

interface EditorialDTO {
  problem_code: string
  content: string
  is_public: boolean
  publish_on?: string
  can_edit?: boolean
}

const route = useRoute()
const api = useApi()
const { isStaff } = useAuth()
const code = computed(() => String(route.params.code || ''))
useHead(() => ({ title: `Lời giải - ${code.value}` }))

// Safe markdown renderer: raw HTML disabled to prevent XSS in editorials.
const md = new MarkdownIt({
  html: false,
  linkify: true,
  breaks: false,
  typographer: false,
})
md.core.ruler.push('vnoj_editorial_spoiler', (state) => {
  const tokens = state.tokens
  for (let i = 0; i < tokens.length; i++) {
    if (tokens[i]!.type !== 'blockquote_open') continue
    for (let j = i + 1; j < tokens.length; j++) {
      const t = tokens[j]!
      if (t.type === 'blockquote_close') break
      if (t.type !== 'inline') continue
      if (t.content.startsWith('!')) {
        tokens[i]!.attrJoin('class', 'spoiler')
        t.content = t.content.slice(1).trimStart()
        if (t.children?.length && t.children[0]!.type === 'text') {
          t.children[0]!.content = t.children[0]!.content.replace(/^!\s*/, '')
        }
      }
      break
    }
  }
})
const defaultTable = md.renderer.rules.table_open
md.renderer.rules.table_open = (tokens, idx, opts, env, self) => {
  tokens[idx]!.attrJoin('class', 'table')
  return defaultTable ? defaultTable(tokens, idx, opts, env, self) : self.renderToken(tokens, idx, opts)
}
md.core.ruler.push('vnoj_editorial_inc_header', (state) => {
  for (const token of state.tokens) {
    if (token.type !== 'heading_open' && token.type !== 'heading_close') continue
    const level = Number(token.tag.slice(1))
    if (Number.isFinite(level)) token.tag = `h${Math.min(6, level + 2)}`
  }
})

const { data, error, refresh } = await useAsyncData<EditorialDTO>(
  () => `editorial-${code.value}`,
  () => api.get<EditorialDTO>(`/problems/${encodeURIComponent(code.value)}/editorial`),
  { watch: [code] },
)

const canEdit = computed(() => Boolean(data.value?.can_edit || isStaff.value))
const renderedHtml = computed(() => md.render(data.value?.content ?? ''))

const editing = ref(false)
const showPreview = ref(false)
const saving = ref(false)
const saveError = ref('')
const saveSuccess = ref('')
const editContent = ref('')
const editIsPublic = ref(false)
const editPublishOn = ref('')

const previewHtml = computed(() => md.render(editContent.value))

function toDateTimeLocal(iso?: string): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function startEdit() {
  editContent.value = data.value?.content ?? ''
  editIsPublic.value = data.value?.is_public ?? false
  editPublishOn.value = toDateTimeLocal(data.value?.publish_on)
  saveError.value = ''
  saveSuccess.value = ''
  showPreview.value = false
  editing.value = true
}

function cancelEdit() {
  editing.value = false
  saveError.value = ''
}

async function saveEditorial() {
  saving.value = true
  saveError.value = ''
  saveSuccess.value = ''
  try {
    const payload: { content: string; is_public: boolean; publish_on?: string } = {
      content: editContent.value,
      is_public: editIsPublic.value,
    }
    if (editPublishOn.value) {
      const parsed = new Date(editPublishOn.value)
      if (!Number.isNaN(parsed.getTime())) {
        payload.publish_on = parsed.toISOString()
      }
    }
    const updated = await api.put<EditorialDTO>(
      `/problems/${encodeURIComponent(code.value)}/editorial`,
      payload,
    )
    data.value = updated
    editing.value = false
    saveSuccess.value = 'Đã lưu lời giải.'
  } catch (e: unknown) {
    saveError.value = e instanceof Error ? e.message : 'Không thể lưu lời giải'
  } finally {
    saving.value = false
  }
}

function onMarkdownClick(e: MouseEvent) {
  const target = (e.target as HTMLElement | null)?.closest('blockquote.spoiler')
  if (target) target.classList.toggle('is-visible')
}
</script>

<template>
  <div id="content-body">
    <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 1em; flex-wrap: wrap; gap: 0.5em">
      <h2>Lời giải: <NuxtLink :to="`/problems/${code}`">{{ code }}</NuxtLink></h2>
      <div style="display: flex; gap: 0.5em; flex-wrap: wrap">
        <NuxtLink :to="`/problems/${code}`" class="inline-button">Đề bài</NuxtLink>
        <NuxtLink :to="`/problems/${code}/rank`" class="inline-button">Bảng xếp hạng</NuxtLink>
        <button v-if="canEdit && !editing" type="button" class="inline-button" @click="startEdit">
          {{ data ? 'Chỉnh sửa' : 'Tạo lời giải' }}
        </button>
        <button type="button" class="inline-button" @click="refresh()">Làm mới</button>
      </div>
    </div>

    <div v-if="saveSuccess" class="alert alert-success" style="margin-bottom: 1em">
      {{ saveSuccess }}
    </div>

    <template v-if="editing">
      <div v-if="saveError" class="alert alert-warning" style="margin-bottom: 1em">
        {{ saveError }}
      </div>
      <div style="display: flex; gap: 1em; align-items: center; flex-wrap: wrap; margin-bottom: 0.75em">
        <label style="display: inline-flex; align-items: center; gap: 0.35em; cursor: pointer">
          <input v-model="editIsPublic" type="checkbox">
          Công khai lời giải
        </label>
        <label style="display: inline-flex; align-items: center; gap: 0.35em">
          Thời điểm công bố:
          <input v-model="editPublishOn" type="datetime-local" style="padding: 0.25em 0.4em">
        </label>
        <button type="button" class="inline-button" @click="showPreview = !showPreview">
          {{ showPreview ? 'Quay lại soạn thảo' : 'Xem trước' }}
        </button>
      </div>

      <textarea
        v-if="!showPreview"
        v-model="editContent"
        rows="16"
        placeholder="Nhập lời giải bằng Markdown (HTML thô bị tắt để bảo mật)..."
        style="width: 100%; font-family: monospace; padding: 0.75em; box-sizing: border-box"
      />
      <!-- eslint-disable-next-line vue/no-v-html -- markdown-it rendered with html: false -->
      <div v-else class="content-description problem-content" style="border: 1px solid #ddd; padding: 1em; min-height: 12em" v-html="previewHtml" @click="onMarkdownClick" />

      <div style="display: flex; gap: 0.5em; margin-top: 0.75em">
        <button type="button" class="inline-button" :disabled="saving" @click="saveEditorial">
          {{ saving ? 'Đang lưu...' : 'Lưu lời giải' }}
        </button>
        <button type="button" class="inline-button" :disabled="saving" @click="cancelEdit">Hủy</button>
      </div>
    </template>

    <template v-else>
      <div v-if="error" class="alert alert-warning">
        Không thể hiển thị lời giải: {{ error.message }}
      </div>
      <template v-else-if="data">
        <div v-if="!data.is_public" class="alert alert-info" style="margin-bottom: 1em">
          Lời giải hiện đang ở chế độ riêng tư (người có quyền chỉnh sửa hoặc đã AC xem được).
        </div>
        <!-- eslint-disable-next-line vue/no-v-html -- markdown-it rendered with html: false -->
        <div class="content-description problem-content" v-html="renderedHtml" @click="onMarkdownClick" />
      </template>
    </template>
  </div>
</template>
