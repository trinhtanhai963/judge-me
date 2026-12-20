<script setup lang="ts">
import type { ContestItem, ContestListResponse } from '~/types/api'

useHead({ title: 'Quản lý kỳ thi' })

const route = useRoute()
const api = useApi()
const toast = useToast()

const page = ref(Math.max(Number(route.query.page) || 1, 1))
const perPage = 50
const searchInput = ref(typeof route.query.search === 'string' ? route.query.search : '')
const appliedSearch = ref(searchInput.value.trim())

const requestQuery = computed(() => ({
  page: page.value,
  per_page: perPage,
  search: appliedSearch.value || undefined,
  include_hidden: '1',
}))

const { data, pending, error, refresh } = await useAsyncData<ContestListResponse>(
  'admin-contests-list',
  () => api.get<ContestListResponse>('/contests', requestQuery.value),
  { watch: [requestQuery] },
)

const pageCount = computed(() => Math.max(Math.ceil((data.value?.total || 0) / perPage), 1))
const firstItem = computed(() => (data.value?.total ? (page.value - 1) * perPage + 1 : 0))
const lastItem = computed(() => Math.min(page.value * perPage, data.value?.total || 0))

let searchTimer: ReturnType<typeof setTimeout> | undefined
watch(searchInput, (value) => {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    page.value = 1
    appliedSearch.value = value.trim()
  }, 300)
})
onBeforeUnmount(() => {
  if (searchTimer) clearTimeout(searchTimer)
})

function formatDate(iso: string) {
  if (!iso) return '—'
  return new Date(iso).toLocaleString('vi-VN', { dateStyle: 'short', timeStyle: 'short' })
}

function statusOf(c: ContestItem): 'upcoming' | 'ongoing' | 'past' {
  const now = Date.now()
  if (now < new Date(c.start_time).getTime()) return 'upcoming'
  if (now <= new Date(c.end_time).getTime()) return 'ongoing'
  return 'past'
}

const statusLabel = { upcoming: 'Sắp diễn ra', ongoing: 'Đang diễn ra', past: 'Đã kết thúc' } as const
const statusTone = { upcoming: 'primary', ongoing: 'success', past: 'neutral' } as const

function describeError(caught: unknown) {
  return caught instanceof Error ? caught.message : 'Đã xảy ra lỗi không xác định.'
}

const deleteModalOpen = ref(false)
const contestToDelete = ref<ContestItem | null>(null)
const isDeleting = ref(false)

function confirmDelete(contest: ContestItem) {
  contestToDelete.value = contest
  deleteModalOpen.value = true
}

async function executeDelete() {
  if (!contestToDelete.value) return
  isDeleting.value = true
  try {
    await api.del(`/contests/${encodeURIComponent(contestToDelete.value.key)}`)
    toast.add({
      title: 'Đã xóa kỳ thi',
      description: `${contestToDelete.value.key} cùng toàn bộ lượt tham gia và xếp hạng đã bị xóa.`,
      color: 'success',
    })
    deleteModalOpen.value = false
    contestToDelete.value = null
    if ((data.value?.contests.length || 0) === 1 && page.value > 1) page.value--
    else await refresh()
  } catch (caught: unknown) {
    toast.add({ title: 'Không thể xóa kỳ thi', description: describeError(caught), color: 'error' })
  } finally {
    isDeleting.value = false
  }
}

const rateModalOpen = ref(false)
const contestToRate = ref<ContestItem | null>(null)
const isRating = ref(false)

function confirmRate(contest: ContestItem) {
  contestToRate.value = contest
  rateModalOpen.value = true
}

async function executeRate() {
  if (!contestToRate.value) return
  isRating.value = true
  try {
    const res = await api.post<{ participants_rated: number }>(
      `/contests/${encodeURIComponent(contestToRate.value.key)}/rate`,
    )
    toast.add({
      title: 'Đã tính rating',
      description: `${res.participants_rated} thí sinh được cập nhật rating.`,
      color: 'success',
    })
    rateModalOpen.value = false
    contestToRate.value = null
  } catch (caught: unknown) {
    toast.add({ title: 'Không thể tính rating', description: describeError(caught), color: 'error' })
  } finally {
    isRating.value = false
  }
}

const cloneModalOpen = ref(false)
const contestToClone = ref<ContestItem | null>(null)
const cloneKey = ref('')
const cloneName = ref('')
const isCloning = ref(false)

function openClone(contest: ContestItem) {
  contestToClone.value = contest
  cloneKey.value = `${contest.key}-copy`.slice(0, 32)
  cloneName.value = `${contest.name} (Copy)`
  cloneModalOpen.value = true
}

async function executeClone() {
  if (!contestToClone.value) return
  if (!/^[a-zA-Z0-9_-]{1,32}$/.test(cloneKey.value.trim())) {
    toast.add({ title: 'Mã kỳ thi mới không hợp lệ (1-32 ký tự chữ, số, _ hoặc -)', color: 'warning' })
    return
  }
  isCloning.value = true
  try {
    const res = await api.post<{ contest: ContestItem }>(
      `/contests/${encodeURIComponent(contestToClone.value.key)}/clone`,
      { key: cloneKey.value.trim(), name: cloneName.value.trim() },
    )
    toast.add({ title: 'Đã nhân bản kỳ thi', description: res.contest.key, color: 'success' })
    cloneModalOpen.value = false
    await refresh()
  } catch (caught: unknown) {
    toast.add({ title: 'Không thể nhân bản', description: describeError(caught), color: 'error' })
  } finally {
    isCloning.value = false
  }
}
</script>

<template>
  <div>
    <AdminPageHeader
      title="Kỳ thi"
      description="Quản lý kỳ thi và rating."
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
        <UButton to="/admin/contests/create" icon="i-lucide-plus" size="sm" label="Tạo kỳ thi" />
      </template>
    </AdminPageHeader>

    <section class="adm-card">
      <div class="adm-toolbar">
        <UInput
          v-model="searchInput"
          icon="i-lucide-search"
          placeholder="Tìm theo mã hoặc tên kỳ thi..."
          size="sm"
          class="adm-search"
        />
      </div>

      <UAlert
        v-if="error"
        title="Không thể tải danh sách kỳ thi"
        :description="error.message"
        color="error"
        variant="soft"
        class="m-3"
      />

      <div class="adm-table-wrap">
        <table class="adm-table">
          <thead>
            <tr>
              <th>Kỳ thi</th>
              <th>Trạng thái</th>
              <th>Bắt đầu</th>
              <th>Kết thúc</th>
              <th>Thí sinh</th>
              <th>Thiết lập</th>
              <th aria-label="Thao tác" />
            </tr>
          </thead>
          <tbody>
            <tr v-for="contest in data?.contests || []" :key="contest.id">
              <td>
                <NuxtLink :to="`/admin/contests/${contest.key}`" class="adm-link">{{ contest.key }}</NuxtLink>
                <span class="adm-subtext">{{ contest.name }}</span>
              </td>
              <td>
                <span class="adm-pill" :data-tone="statusTone[statusOf(contest)]">
                  {{ statusLabel[statusOf(contest)] }}
                </span>
              </td>
              <td>{{ formatDate(contest.start_time) }}</td>
              <td>{{ formatDate(contest.end_time) }}</td>
              <td class="adm-num">{{ contest.user_count ?? 0 }}</td>
              <td>
                <div class="contest-flags">
                  <span v-if="contest.is_rated" class="adm-pill" data-tone="primary">Rated</span>
                  <span v-if="!contest.is_visible" class="adm-pill" data-tone="warning">Ẩn</span>
                  <span v-if="contest.is_organization_private" class="adm-pill">Tổ chức</span>
                  <span v-if="!contest.is_rated && contest.is_visible && !contest.is_organization_private">—</span>
                </div>
              </td>
              <td>
                <div class="adm-actions">
                  <UButton
                    :to="`/contests/${contest.key}/ranking`"
                    icon="i-lucide-list-ordered"
                    color="neutral"
                    variant="ghost"
                    size="xs"
                    title="Bảng xếp hạng"
                    aria-label="Xem bảng xếp hạng"
                  />
                  <UButton
                    :to="`/admin/contests/${contest.key}`"
                    icon="i-lucide-pencil"
                    color="neutral"
                    variant="ghost"
                    size="xs"
                    title="Chỉnh sửa"
                    aria-label="Chỉnh sửa kỳ thi"
                  />
                  <UButton
                    icon="i-lucide-copy"
                    color="neutral"
                    variant="ghost"
                    size="xs"
                    title="Nhân bản kỳ thi"
                    aria-label="Nhân bản kỳ thi"
                    @click="openClone(contest)"
                  />
                  <UButton
                    v-if="contest.is_rated"
                    icon="i-lucide-bar-chart-3"
                    color="neutral"
                    variant="ghost"
                    size="xs"
                    title="Tính rating"
                    aria-label="Tính rating"
                    @click="confirmRate(contest)"
                  />
                  <UButton
                    icon="i-lucide-trash-2"
                    color="error"
                    variant="ghost"
                    size="xs"
                    title="Xóa"
                    aria-label="Xóa kỳ thi"
                    @click="confirmDelete(contest)"
                  />
                </div>
              </td>
            </tr>
            <tr v-if="!pending && !data?.contests.length">
              <td colspan="7" class="adm-empty">
                <strong>Không tìm thấy kỳ thi</strong>
                <span>Thử đổi từ khóa hoặc tạo kỳ thi mới.</span>
              </td>
            </tr>
            <tr v-if="pending && !data">
              <td colspan="7" class="adm-empty">Đang tải...</td>
            </tr>
          </tbody>
        </table>
      </div>

      <footer class="adm-pagination">
        <span>Hiển thị {{ firstItem }}–{{ lastItem }} trong {{ data?.total || 0 }} kỳ thi</span>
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

    <UModal v-model:open="rateModalOpen">
      <template #content>
        <div class="adm-modal">
          <div class="adm-modal-head">
            <div>
              <h3>Tính rating cho {{ contestToRate?.key }}?</h3>
              <p>
                Rating cũ của kỳ thi này sẽ bị thay thế và rating hiện tại của thí sinh được cập nhật lại.
                Chỉ chạy sau khi kết quả đã chốt.
              </p>
            </div>
          </div>
          <div class="adm-modal-foot">
            <UButton color="neutral" variant="ghost" label="Hủy" @click="rateModalOpen = false" />
            <UButton label="Tính rating" :loading="isRating" @click="executeRate" />
          </div>
        </div>
      </template>
    </UModal>

    <UModal v-model:open="cloneModalOpen">
      <template #content>
        <form class="adm-modal" @submit.prevent="executeClone">
          <div class="adm-modal-head">
            <div>
              <h3>Nhân bản kỳ thi {{ contestToClone?.key }}</h3>
              <p>Sao chép cấu hình và danh sách bài tập sang kỳ thi mới (trạng thái ẩn).</p>
            </div>
            <UButton icon="i-lucide-x" color="neutral" variant="ghost" size="xs" @click="cloneModalOpen = false" />
          </div>
          <div class="adm-modal-body">
            <UFormField label="Mã kỳ thi mới" required>
              <UInput v-model="cloneKey" class="w-full" autofocus />
            </UFormField>
            <UFormField label="Tên kỳ thi mới">
              <UInput v-model="cloneName" class="w-full" />
            </UFormField>
          </div>
          <div class="adm-modal-foot">
            <UButton color="neutral" variant="ghost" label="Hủy" @click="cloneModalOpen = false" />
            <UButton type="submit" icon="i-lucide-copy" label="Nhân bản" :loading="isCloning" />
          </div>
        </form>
      </template>
    </UModal>

    <UModal v-model:open="deleteModalOpen">
      <template #content>
        <div class="adm-modal">
          <div class="adm-modal-head adm-modal-head--danger">
            <div>
              <h3>Xóa kỳ thi {{ contestToDelete?.key }}?</h3>
              <p>Toàn bộ lượt tham gia, điểm và rating của kỳ thi sẽ bị xóa vĩnh viễn. Không thể hoàn tác.</p>
            </div>
          </div>
          <div class="adm-modal-foot">
            <UButton color="neutral" variant="ghost" label="Hủy" @click="deleteModalOpen = false" />
            <UButton color="error" icon="i-lucide-trash-2" label="Xóa vĩnh viễn" :loading="isDeleting" @click="executeDelete" />
          </div>
        </div>
      </template>
    </UModal>
  </div>
</template>

<style scoped>
.contest-flags {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}
</style>
