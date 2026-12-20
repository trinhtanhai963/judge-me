<script setup lang="ts">
import type { AdminUserListItem, AdminUserListResponse, LanguagesResponse, UserDetailResponse } from '~/types/api'

useHead({ title: 'Quản lý người dùng' })

const route = useRoute()
const api = useApi()
const toast = useToast()
const { user: currentUser, isSuperuser } = useAuth()

const page = ref(Math.max(Number(route.query.page) || 1, 1))
const perPage = 50
const searchInput = ref(typeof route.query.search === 'string' ? route.query.search : '')
const search = ref(searchInput.value.trim())
const status = ref(typeof route.query.status === 'string' ? route.query.status : '')
const role = ref(typeof route.query.role === 'string' ? route.query.role : '')

const { data: languages } = await useAsyncData<LanguagesResponse>('admin-user-languages', () => api.get('/languages'))
const query = computed(() => ({ page: page.value, per_page: perPage, search: search.value || undefined, status: status.value || undefined, role: role.value || undefined }))
const { data, pending, error, refresh } = await useAsyncData<AdminUserListResponse>('admin-users-list', () => api.get('/admin/users', query.value), { watch: [query] })

let searchTimer: ReturnType<typeof setTimeout> | undefined
watch(searchInput, (value) => {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => { page.value = 1; search.value = value.trim() }, 300)
})
watch([status, role], () => { page.value = 1 })
onBeforeUnmount(() => { if (searchTimer) clearTimeout(searchTimer) })

const pageCount = computed(() => Math.max(Math.ceil((data.value?.total || 0) / perPage), 1))
const hasFilters = computed(() => Boolean(search.value || status.value || role.value))

function resetFilters() {
  searchInput.value = ''
  search.value = ''
  status.value = ''
  role.value = ''
  page.value = 1
}

function roleLabel(item: AdminUserListItem) {
  if (item.is_superuser) return 'Superuser'
  if (item.is_staff) return 'Staff'
  return 'User'
}

function formatDate(value: string | null) {
  if (!value) return 'Chưa đăng nhập'
  return new Intl.DateTimeFormat('vi-VN', { day: '2-digit', month: '2-digit', year: '2-digit', hour: '2-digit', minute: '2-digit' }).format(new Date(value))
}

function formatNumber(value: number | null | undefined) {
  return new Intl.NumberFormat('vi-VN', { maximumFractionDigits: 2 }).format(value ?? 0)
}

const formOpen = ref(false)
const editingUser = ref<AdminUserListItem | null>(null)
const isLoadingDetail = ref(false)
const isSaving = ref(false)
const formError = ref('')
const form = reactive({
  username: '',
  email: '',
  password: '',
  display_name: '',
  about: '',
  timezone: 'Asia/Ho_Chi_Minh',
  language_id: 'PY3',
  is_staff: false,
  is_superuser: false,
  is_unlisted: false,
})

function resetForm() {
  Object.assign(form, {
    username: '', email: '', password: '', display_name: '', about: '',
    timezone: 'Asia/Ho_Chi_Minh', language_id: languages.value?.languages[0]?.key || 'PY3',
    is_staff: false, is_superuser: false, is_unlisted: false,
  })
  formError.value = ''
}

function openCreate() {
  editingUser.value = null
  resetForm()
  formOpen.value = true
}

async function openEdit(item: AdminUserListItem) {
  editingUser.value = item
  resetForm()
  formOpen.value = true
  isLoadingDetail.value = true
  try {
    const detail = await api.get<UserDetailResponse>(`/users/${encodeURIComponent(item.username)}`)
    Object.assign(form, {
      username: detail.user.username,
      email: detail.user.email,
      password: '',
      display_name: detail.user.display_name || '',
      about: detail.user.about || '',
      timezone: detail.user.timezone || 'UTC',
      language_id: detail.user.language_id || 'PY3',
      is_staff: detail.user.is_staff ?? false,
      is_superuser: detail.user.is_superuser ?? false,
      is_unlisted: detail.user.is_unlisted ?? false,
    })
  } catch (caught: unknown) {
    formError.value = caught instanceof Error ? caught.message : 'Không thể tải thông tin người dùng.'
  } finally {
    isLoadingDetail.value = false
  }
}

function validateForm() {
  if (!/^[A-Za-z0-9_]{3,30}$/.test(form.username)) return 'Username cần 3–30 ký tự chữ, số hoặc dấu gạch dưới.'
  if (!form.email.includes('@')) return 'Email không hợp lệ.'
  if (!editingUser.value && form.password.length < 8) return 'Mật khẩu mới cần ít nhất 8 ký tự.'
  if (form.password && form.password.length < 8) return 'Mật khẩu mới cần ít nhất 8 ký tự.'
  return ''
}

async function saveUser() {
  formError.value = validateForm()
  if (formError.value) return
  isSaving.value = true
  try {
    const body = { ...form }
    if (editingUser.value) {
      await api.put(`/admin/users/${encodeURIComponent(editingUser.value.username)}`, body)
      toast.add({ title: 'Đã cập nhật người dùng', description: editingUser.value.username, color: 'success' })
    } else {
      await api.post('/admin/users', body)
      toast.add({ title: 'Đã tạo người dùng', description: form.username, color: 'success' })
    }
    formOpen.value = false
    await refresh()
  } catch (caught: unknown) {
    formError.value = caught instanceof Error ? caught.message : 'Không thể lưu người dùng.'
  } finally {
    isSaving.value = false
  }
}

const moderationOpen = ref(false)
const moderationTarget = ref<AdminUserListItem | null>(null)
const moderationReason = ref('')
const isModerating = ref(false)

function openModeration(item: AdminUserListItem) {
  moderationTarget.value = item
  moderationReason.value = ''
  moderationOpen.value = true
}

async function moderateUser() {
  if (!moderationTarget.value) return
  const active = moderationTarget.value.is_active === false
  if (!active && !moderationReason.value.trim()) return
  isModerating.value = true
  try {
    await api.post(`/admin/users/${encodeURIComponent(moderationTarget.value.username)}/moderation`, {
      active,
      reason: moderationReason.value.trim(),
    })
    toast.add({ title: active ? 'Đã mở khóa tài khoản' : 'Đã khóa tài khoản', description: moderationTarget.value.username, color: 'success' })
    moderationOpen.value = false
    await refresh()
  } catch (caught: unknown) {
    toast.add({ title: 'Không thể cập nhật trạng thái', description: caught instanceof Error ? caught.message : undefined, color: 'error' })
  } finally {
    isModerating.value = false
  }
}
</script>

<template>
  <div>
    <AdminPageHeader title="Người dùng" description="Tài khoản, phân quyền và khóa/mở khóa.">
      <template #actions>
        <UButton icon="i-lucide-refresh-cw" color="neutral" variant="outline" size="sm" label="Làm mới" :loading="pending" @click="() => refresh()" />
        <UButton icon="i-lucide-user-plus" size="sm" label="Tạo người dùng" @click="openCreate" />
      </template>
    </AdminPageHeader>

    <section class="adm-card">
      <div class="adm-toolbar">
        <UInput v-model="searchInput" icon="i-lucide-search" size="sm" placeholder="Username, tên hoặc email..." class="adm-search" />
        <select v-model="status" class="adm-select">
          <option value="">Mọi trạng thái</option>
          <option value="active">Đang hoạt động</option>
          <option value="disabled">Đã khóa</option>
        </select>
        <select v-model="role" class="adm-select">
          <option value="">Mọi vai trò</option>
          <option value="user">User</option>
          <option value="staff">Staff</option>
          <option value="superuser">Superuser</option>
        </select>
        <UButton v-if="hasFilters" icon="i-lucide-filter-x" color="neutral" variant="ghost" size="sm" label="Xóa lọc" @click="resetFilters" />
      </div>

      <UAlert v-if="error" color="error" variant="soft" title="Không thể tải người dùng" :description="error.message" class="m-3" />

      <div class="adm-table-wrap">
        <table class="adm-table">
          <thead>
            <tr>
              <th>Người dùng</th>
              <th>Email</th>
              <th>Vai trò</th>
              <th>Trạng thái</th>
              <th>Điểm / PP</th>
              <th>Rating</th>
              <th>Truy cập cuối</th>
              <th />
            </tr>
          </thead>
          <tbody>
            <tr v-for="item in data?.users || []" :key="item.id">
              <td>
                <NuxtLink :to="`/user/${item.username}`" target="_blank" class="adm-link">{{ item.username }}</NuxtLink>
                <span class="adm-subtext">{{ item.display_name || 'Chưa đặt tên hiển thị' }}</span>
              </td>
              <td class="user-email">{{ item.email }}</td>
              <td>
                <div class="user-role-wrap">
                  <span class="adm-pill" :data-tone="item.is_superuser || item.is_staff ? 'primary' : 'neutral'">{{ roleLabel(item) }}</span>
                  <span v-if="item.is_unlisted" class="adm-pill">Ẩn BXH</span>
                </div>
              </td>
              <td>
                <span class="adm-pill" :data-tone="item.is_active === false ? 'danger' : 'success'">
                  {{ item.is_active === false ? 'Đã khóa' : 'Hoạt động' }}
                </span>
                <span v-if="item.ban_reason" class="adm-subtext user-ban" :title="item.ban_reason">{{ item.ban_reason }}</span>
              </td>
              <td class="adm-num">
                <strong>{{ formatNumber(item.points) }}</strong>
                <span class="adm-subtext">{{ formatNumber(item.performance_points) }} PP · {{ item.problem_count ?? 0 }} bài</span>
              </td>
              <td class="adm-num">{{ item.rating ?? '—' }}</td>
              <td class="user-nowrap">{{ formatDate(item.last_access) }}</td>
              <td>
                <div class="adm-actions">
                  <UButton icon="i-lucide-pencil" color="neutral" variant="ghost" size="xs" aria-label="Sửa người dùng" @click="openEdit(item)" />
                  <UButton
                    :icon="item.is_active === false ? 'i-lucide-lock-open' : 'i-lucide-ban'"
                    :color="item.is_active === false ? 'success' : 'error'"
                    variant="ghost"
                    size="xs"
                    :disabled="item.username === currentUser?.username"
                    :aria-label="item.is_active === false ? 'Mở khóa' : 'Khóa tài khoản'"
                    @click="openModeration(item)"
                  />
                </div>
              </td>
            </tr>
            <tr v-if="!pending && !data?.users.length">
              <td colspan="8" class="adm-empty"><strong>Không có người dùng phù hợp</strong><span>Thử đổi từ khóa hoặc bộ lọc.</span></td>
            </tr>
            <tr v-if="pending && !data">
              <td colspan="8" class="adm-empty">Đang tải...</td>
            </tr>
          </tbody>
        </table>
      </div>

      <footer class="adm-pagination">
        <span>{{ data?.total || 0 }} tài khoản</span>
        <div>
          <UButton icon="i-lucide-chevron-left" color="neutral" variant="ghost" size="xs" :disabled="page <= 1 || pending" @click="page--" />
          <span>Trang {{ page }} / {{ pageCount }}</span>
          <UButton icon="i-lucide-chevron-right" color="neutral" variant="ghost" size="xs" :disabled="page >= pageCount || pending" @click="page++" />
        </div>
      </footer>
    </section>

    <UModal v-model:open="formOpen" :ui="{ content: 'sm:max-w-2xl' }">
      <template #content>
        <form class="adm-modal" @submit.prevent="saveUser">
          <div class="adm-modal-head">
            <div>
              <h3>{{ editingUser ? `Sửa ${editingUser.username}` : 'Tạo người dùng' }}</h3>
              <p>{{ editingUser ? 'Để trống mật khẩu nếu không muốn thay đổi.' : 'Tạo tài khoản trực tiếp, không qua đăng ký công khai.' }}</p>
            </div>
            <UButton icon="i-lucide-x" color="neutral" variant="ghost" size="xs" @click="formOpen = false" />
          </div>
          <div v-if="isLoadingDetail" class="adm-loading"><UIcon name="i-lucide-loader-circle" class="size-4 animate-spin" /> Đang tải...</div>
          <div v-else class="adm-modal-body">
            <UAlert v-if="formError" color="error" variant="soft" title="Không thể lưu" :description="formError" />
            <div class="adm-form-grid">
              <UFormField label="Username" required><UInput v-model="form.username" :disabled="Boolean(editingUser)" class="w-full" /></UFormField>
              <UFormField label="Email" required><UInput v-model="form.email" type="email" class="w-full" /></UFormField>
            </div>
            <div class="adm-form-grid">
              <UFormField label="Tên hiển thị"><UInput v-model="form.display_name" class="w-full" /></UFormField>
              <UFormField :label="editingUser ? 'Mật khẩu mới' : 'Mật khẩu'" :required="!editingUser"><UInput v-model="form.password" type="password" class="w-full" placeholder="Tối thiểu 8 ký tự" /></UFormField>
            </div>
            <UFormField label="Giới thiệu"><UTextarea v-model="form.about" :rows="3" class="w-full" /></UFormField>
            <div class="adm-form-grid">
              <UFormField label="Múi giờ"><UInput v-model="form.timezone" class="w-full" placeholder="Asia/Ho_Chi_Minh" /></UFormField>
              <UFormField label="Ngôn ngữ mặc định">
                <select v-model="form.language_id" class="adm-select w-full">
                  <option v-for="item in languages?.languages || []" :key="item.id" :value="item.key">{{ item.name }}</option>
                </select>
              </UFormField>
            </div>
            <div class="user-permissions">
              <label><UCheckbox v-model="form.is_unlisted" /><span><strong>Ẩn khỏi bảng xếp hạng</strong><small>Dùng cho bot, tài khoản test hoặc tài khoản nội bộ.</small></span></label>
              <label :class="{ 'user-permission--disabled': !isSuperuser }"><UCheckbox v-model="form.is_staff" :disabled="!isSuperuser" /><span><strong>Staff</strong><small>Được truy cập và vận hành trang admin.</small></span></label>
              <label :class="{ 'user-permission--disabled': !isSuperuser }"><UCheckbox v-model="form.is_superuser" :disabled="!isSuperuser" @update:model-value="value => { if (value) form.is_staff = true }" /><span><strong>Superuser</strong><small>Được cấp và thu hồi quyền staff.</small></span></label>
            </div>
          </div>
          <div class="adm-modal-foot">
            <UButton color="neutral" variant="ghost" label="Hủy" @click="formOpen = false" />
            <UButton type="submit" icon="i-lucide-save" :label="editingUser ? 'Lưu thay đổi' : 'Tạo người dùng'" :loading="isSaving" :disabled="isLoadingDetail" />
          </div>
        </form>
      </template>
    </UModal>

    <UModal v-model:open="moderationOpen">
      <template #content>
        <form class="adm-modal" @submit.prevent="moderateUser">
          <div class="adm-modal-head" :class="{ 'adm-modal-head--danger': moderationTarget?.is_active !== false }">
            <div>
              <h3>{{ moderationTarget?.is_active === false ? `Mở khóa ${moderationTarget.username}` : `Khóa ${moderationTarget?.username}` }}</h3>
              <p>{{ moderationTarget?.is_active === false ? 'Tài khoản sẽ có thể đăng nhập trở lại.' : 'Lý do được lưu lại để staff khác biết bối cảnh.' }}</p>
            </div>
          </div>
          <div v-if="moderationTarget?.is_active !== false" class="adm-modal-body">
            <UFormField label="Lý do khóa tài khoản" required>
              <UTextarea v-model="moderationReason" :rows="4" class="w-full" autofocus placeholder="Lý do và thời hạn (nếu có)..." />
            </UFormField>
            <small class="user-note">Lưu ý: phiên đăng nhập hiện tại của người dùng có thể còn hiệu lực cho tới khi hết hạn.</small>
          </div>
          <div v-else-if="moderationTarget?.ban_reason" class="adm-modal-body">
            <div class="user-previous-reason">
              <strong>Lý do khóa trước đó</strong>
              <p>{{ moderationTarget.ban_reason }}</p>
            </div>
          </div>
          <div class="adm-modal-foot">
            <UButton color="neutral" variant="ghost" label="Hủy" @click="moderationOpen = false" />
            <UButton :color="moderationTarget?.is_active === false ? 'success' : 'error'" :icon="moderationTarget?.is_active === false ? 'i-lucide-lock-open' : 'i-lucide-ban'" :label="moderationTarget?.is_active === false ? 'Mở khóa' : 'Khóa tài khoản'" :loading="isModerating" :disabled="moderationTarget?.is_active !== false && !moderationReason.trim()" type="submit" />
          </div>
        </form>
      </template>
    </UModal>
  </div>
</template>

<style scoped>
.user-email { max-width: 220px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.user-role-wrap { display: flex; flex-wrap: wrap; gap: 4px; }
.user-ban { max-width: 180px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.user-nowrap { white-space: nowrap; }
.user-permissions { display: grid; gap: 8px; }
.user-permissions label { display: flex; align-items: flex-start; gap: 10px; border: 1px solid var(--ui-border); border-radius: 6px; padding: 10px 12px; cursor: pointer; }
.user-permissions label.user-permission--disabled { opacity: 0.6; cursor: not-allowed; }
.user-permissions strong,
.user-permissions small { display: block; }
.user-permissions strong { color: var(--ui-text-highlighted); font-size: 13.5px; }
.user-permissions small { margin-top: 2px; color: var(--ui-text-muted); font-size: 12.5px; }
.user-note { color: var(--ui-text-dimmed); font-size: 12.5px; }
.user-previous-reason { border: 1px solid var(--ui-border); border-radius: 6px; padding: 10px 12px; font-size: 13px; }
.user-previous-reason p { margin: 4px 0 0; color: var(--ui-text-muted); }
</style>
