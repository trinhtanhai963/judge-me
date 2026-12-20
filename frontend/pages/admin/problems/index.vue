<script setup lang="ts">
import type {
  Problem,
  ProblemGroup,
  ProblemGroupsResponse,
  ProblemListItem,
  ProblemListResponse,
  ProblemType,
  ProblemTypesResponse,
} from '~/types/api'

useHead({ title: 'Quản lý bài tập' })

const route = useRoute()
const api = useApi()
const toast = useToast()

const page = ref(Math.max(Number(route.query.page) || 1, 1))
const perPage = 50
const searchInput = ref(typeof route.query.search === 'string' ? route.query.search : '')
const appliedSearch = ref(searchInput.value.trim())
const groupId = ref(typeof route.query.group_id === 'string' ? route.query.group_id : '')
const typeId = ref(typeof route.query.type_id === 'string' ? route.query.type_id : '')
const visibility = ref<'all' | 'public' | 'private'>(
  route.query.visibility === 'public' || route.query.visibility === 'private'
    ? route.query.visibility
    : 'all',
)

const { data: metadata } = await useAsyncData('admin-problem-metadata', async () => {
  const [groups, types] = await Promise.all([
    api.get<ProblemGroupsResponse>('/problem-groups'),
    api.get<ProblemTypesResponse>('/problem-types'),
  ])
  return { groups: groups.groups, types: types.types }
})

const requestQuery = computed(() => ({
  page: page.value,
  per_page: perPage,
  search: appliedSearch.value || undefined,
  group_id: groupId.value ? Number(groupId.value) : undefined,
  type_id: typeId.value ? Number(typeId.value) : undefined,
  visibility: visibility.value === 'all' ? undefined : visibility.value,
}))

const { data, pending, error, refresh } = await useAsyncData<ProblemListResponse>(
  'admin-problems-list',
  () => api.get<ProblemListResponse>('/problems', requestQuery.value),
  { watch: [requestQuery] },
)

const pageCount = computed(() => Math.max(Math.ceil((data.value?.total || 0) / perPage), 1))
const firstItem = computed(() => data.value?.total ? (page.value - 1) * perPage + 1 : 0)
const lastItem = computed(() => Math.min(page.value * perPage, data.value?.total || 0))
const hasFilters = computed(() => Boolean(appliedSearch.value || groupId.value || typeId.value || visibility.value !== 'all'))

let searchTimer: ReturnType<typeof setTimeout> | undefined
watch(searchInput, (value) => {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    page.value = 1
    appliedSearch.value = value.trim()
  }, 300)
})

watch([groupId, typeId, visibility], () => {
  page.value = 1
})

onBeforeUnmount(() => {
  if (searchTimer) clearTimeout(searchTimer)
})

function resetFilters() {
  searchInput.value = ''
  appliedSearch.value = ''
  groupId.value = ''
  typeId.value = ''
  visibility.value = 'all'
  page.value = 1
}

function groupName(problem: ProblemListItem) {
  if (!problem.group_id) return '—'
  return metadata.value?.groups.find(group => group.id === problem.group_id)?.full_name || `#${problem.group_id}`
}

function visibilityLabel(problem: ProblemListItem) {
  if (problem.is_organization_private) return 'Tổ chức'
  return problem.is_public ? 'Công khai' : 'Bản nháp'
}

function visibilityTone(problem: ProblemListItem) {
  if (problem.is_organization_private) return 'primary'
  return problem.is_public ? 'success' : 'warning'
}

function formatRate(value: number | null) {
  return value === null ? '—' : `${value.toFixed(1)}%`
}

const deleteModalOpen = ref(false)
const problemToDelete = ref<ProblemListItem | null>(null)
const isDeleting = ref(false)

function confirmDelete(problem: ProblemListItem) {
  problemToDelete.value = problem
  deleteModalOpen.value = true
}

async function executeDelete() {
  if (!problemToDelete.value) return
  isDeleting.value = true
  try {
    await api.del(`/problems/${encodeURIComponent(problemToDelete.value.code)}`)
    toast.add({
      title: 'Đã chuyển vào thùng rác',
      description: `Bài ${problemToDelete.value.code} không còn xuất hiện trong danh sách công khai.`,
      color: 'success',
    })
    deleteModalOpen.value = false
    problemToDelete.value = null
    if ((data.value?.problems.length || 0) === 1 && page.value > 1) page.value--
    else await refresh()
  } catch (caught: unknown) {
    toast.add({
      title: 'Không thể xóa bài tập',
      description: caught instanceof Error ? caught.message : undefined,
      color: 'error',
    })
  } finally {
    isDeleting.value = false
  }
}

const cloneModalOpen = ref(false)
const problemToClone = ref<ProblemListItem | null>(null)
const cloneCode = ref('')
const cloneName = ref('')
const isCloning = ref(false)

function openClone(problem: ProblemListItem) {
  problemToClone.value = problem
  cloneCode.value = `${problem.code}_copy`.slice(0, 32)
  cloneName.value = `${problem.name} (Copy)`
  cloneModalOpen.value = true
}

async function executeClone(openAfter = false) {
  if (!problemToClone.value) return
  const code = cloneCode.value.trim()
  if (!/^[a-zA-Z0-9_]{1,32}$/.test(code)) {
    toast.add({ title: 'Mã bài mới chỉ gồm chữ, số hoặc dấu gạch dưới (tối đa 32 ký tự)', color: 'error' })
    return
  }

  isCloning.value = true
  try {
    const response = await api.post<{ problem: Problem }>(`/problems/${encodeURIComponent(problemToClone.value.code)}/clone`, {
      code,
      name: cloneName.value.trim() || undefined,
    })
    toast.add({ title: 'Đã nhân bản bài tập', description: `${response.problem.code} (Bản nháp).`, color: 'success' })
    cloneModalOpen.value = false
    if (openAfter) await navigateTo(`/admin/problems/${response.problem.code}`)
    else await refresh()
  } catch (caught: unknown) {
    toast.add({
      title: 'Không thể nhân bản bài tập',
      description: caught instanceof Error ? caught.message : undefined,
      color: 'error',
    })
  } finally {
    isCloning.value = false
  }
}
</script>

<template>
  <div>
    <AdminPageHeader
      title="Bài tập"
      description="Quản lý bài tập và cấu hình chấm."
    >
      <template #actions>
        <UButton
          icon="i-lucide-refresh-cw"
          color="neutral"
          variant="outline"
          size="sm"
          :loading="pending"
          label="Làm mới"
          @click="() => refresh()"
        />
        <UButton to="/admin/problems/polygon" icon="i-lucide-upload" color="neutral" variant="outline" size="sm" label="Import Polygon" />
        <UButton to="/admin/problems/create" icon="i-lucide-plus" size="sm" label="Tạo bài tập" />
      </template>
    </AdminPageHeader>

    <section class="adm-card">
      <div class="adm-toolbar">
        <UInput
          v-model="searchInput"
          icon="i-lucide-search"
          placeholder="Tìm mã hoặc tên bài..."
          size="sm"
          class="adm-search"
        />

        <select v-model="visibility" class="adm-select" aria-label="Hiển thị">
          <option value="all">Mọi trạng thái</option>
          <option value="public">Công khai</option>
          <option value="private">Bản nháp</option>
        </select>

        <select v-model="groupId" class="adm-select" aria-label="Nhóm bài">
          <option value="">Mọi nhóm</option>
          <option v-for="group in (metadata?.groups || []) as ProblemGroup[]" :key="group.id" :value="String(group.id)">
            {{ group.full_name }}
          </option>
        </select>

        <select v-model="typeId" class="adm-select" aria-label="Loại bài">
          <option value="">Mọi loại</option>
          <option v-for="type in (metadata?.types || []) as ProblemType[]" :key="type.id" :value="String(type.id)">
            {{ type.full_name }}
          </option>
        </select>

        <UButton
          v-if="hasFilters"
          icon="i-lucide-filter-x"
          color="neutral"
          variant="ghost"
          size="sm"
          label="Xóa lọc"
          @click="resetFilters"
        />
      </div>

      <UAlert
        v-if="error"
        title="Không thể tải danh sách bài tập"
        :description="error.message"
        color="error"
        variant="soft"
        class="m-3"
      />

      <div class="adm-table-wrap">
        <table class="adm-table">
          <thead>
            <tr>
              <th>Bài tập</th>
              <th>Hiển thị</th>
              <th>Nhóm</th>
              <th>Điểm</th>
              <th>Người giải</th>
              <th>AC rate</th>
              <th aria-label="Thao tác" />
            </tr>
          </thead>
          <tbody>
            <tr v-for="problem in data?.problems || []" :key="problem.id">
              <td>
                <NuxtLink :to="`/admin/problems/${problem.code}`" class="adm-link">{{ problem.code }}</NuxtLink>
                <span class="adm-subtext">{{ problem.name }}</span>
              </td>
              <td>
                <span class="adm-pill" :data-tone="visibilityTone(problem)">
                  {{ visibilityLabel(problem) }}
                </span>
              </td>
              <td>{{ groupName(problem) }}</td>
              <td class="adm-num">
                {{ problem.points }}
                <span v-if="problem.partial" class="adm-subtext">Điểm thành phần</span>
              </td>
              <td class="adm-num">{{ problem.user_count ?? 0 }}</td>
              <td class="adm-num">{{ formatRate(problem.ac_rate) }}</td>
              <td>
                <div class="adm-actions">
                  <UButton
                    :to="`/admin/problems/${problem.code}/testdata`"
                    icon="i-lucide-database"
                    color="neutral"
                    variant="ghost"
                    size="xs"
                    title="Test data"
                    aria-label="Test data"
                  />
                  <UButton
                    :to="`/admin/problems/${problem.code}`"
                    icon="i-lucide-pencil"
                    color="neutral"
                    variant="ghost"
                    size="xs"
                    title="Chỉnh sửa"
                    aria-label="Chỉnh sửa bài tập"
                  />
                  <UButton
                    icon="i-lucide-copy"
                    color="neutral"
                    variant="ghost"
                    size="xs"
                    title="Nhân bản"
                    aria-label="Nhân bản bài tập"
                    @click="openClone(problem)"
                  />
                  <UButton
                    icon="i-lucide-trash-2"
                    color="error"
                    variant="ghost"
                    size="xs"
                    title="Xóa"
                    aria-label="Xóa bài tập"
                    @click="confirmDelete(problem)"
                  />
                </div>
              </td>
            </tr>
            <tr v-if="!pending && !data?.problems.length">
              <td colspan="7" class="adm-empty">
                <strong>Không tìm thấy bài tập</strong>
                <span>Thử đổi từ khóa hoặc xóa bớt bộ lọc.</span>
              </td>
            </tr>
            <tr v-if="pending && !data">
              <td colspan="7" class="adm-empty">Đang tải...</td>
            </tr>
          </tbody>
        </table>
      </div>

      <footer class="adm-pagination">
        <span>Hiển thị {{ firstItem }}–{{ lastItem }} trong {{ data?.total || 0 }} bài</span>
        <div>
          <UButton
            icon="i-lucide-chevron-left"
            color="neutral"
            variant="ghost"
            size="xs"
            :disabled="page <= 1 || pending"
            aria-label="Trang trước"
            @click="page--"
          />
          <span>Trang {{ page }} / {{ pageCount }}</span>
          <UButton
            icon="i-lucide-chevron-right"
            color="neutral"
            variant="ghost"
            size="xs"
            :disabled="page >= pageCount || pending"
            aria-label="Trang sau"
            @click="page++"
          />
        </div>
      </footer>
    </section>

    <UModal v-model:open="cloneModalOpen">
      <template #content>
        <div class="adm-modal">
          <div class="adm-modal-head">
            <div>
              <h3>Nhân bản {{ problemToClone?.code }}</h3>
              <p>Bản sao luôn bắt đầu ở trạng thái riêng tư.</p>
            </div>
            <UButton icon="i-lucide-x" color="neutral" variant="ghost" size="xs" @click="cloneModalOpen = false" />
          </div>
          <div class="adm-modal-body">
            <UFormField label="Mã bài mới" required hint="Tối đa 32 ký tự">
              <UInput v-model="cloneCode" autofocus class="w-full" />
            </UFormField>
            <UFormField label="Tên bài mới">
              <UInput v-model="cloneName" class="w-full" />
            </UFormField>
          </div>
          <div class="adm-modal-foot">
            <UButton color="neutral" variant="ghost" label="Hủy" @click="cloneModalOpen = false" />
            <UButton color="neutral" variant="outline" label="Tạo bản sao" :loading="isCloning" @click="executeClone(false)" />
            <UButton label="Tạo và mở" :loading="isCloning" @click="executeClone(true)" />
          </div>
        </div>
      </template>
    </UModal>

    <UModal v-model:open="deleteModalOpen">
      <template #content>
        <div class="adm-modal">
          <div class="adm-modal-head adm-modal-head--danger">
            <div>
              <h3>Chuyển {{ problemToDelete?.code }} vào thùng rác?</h3>
              <p>Bài sẽ bị ẩn nhưng dữ liệu và các bài nộp liên quan vẫn được giữ lại.</p>
            </div>
          </div>
          <div class="adm-modal-foot">
            <UButton color="neutral" variant="ghost" label="Hủy" @click="deleteModalOpen = false" />
            <UButton color="error" icon="i-lucide-trash-2" label="Chuyển vào thùng rác" :loading="isDeleting" @click="executeDelete" />
          </div>
        </div>
      </template>
    </UModal>
  </div>
</template>
