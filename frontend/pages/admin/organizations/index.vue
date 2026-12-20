<script setup lang="ts">
import type { OrganizationListResponse } from '~/types/api'

useHead({ title: 'Quản lý tổ chức' })

const api = useApi()
const toast = useToast()

const page = ref(1)
const perPage = 50
const searchInput = ref('')
const search = ref('')

let searchTimer: ReturnType<typeof setTimeout> | undefined
watch(searchInput, (value) => {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    page.value = 1
    search.value = value.trim()
  }, 300)
})
onBeforeUnmount(() => {
  if (searchTimer) clearTimeout(searchTimer)
})

const query = computed(() => ({
  page: page.value,
  per_page: perPage,
  search: search.value || undefined,
}))

const { data, pending, error, refresh } = await useAsyncData<OrganizationListResponse>(
  'admin-organizations',
  () => api.get('/organizations', query.value),
  { watch: [query] },
)

const pageCount = computed(() => Math.max(Math.ceil((data.value?.total || 0) / perPage), 1))

const createOpen = ref(false)
const isCreating = ref(false)
const createError = ref('')
const form = reactive({
  name: '',
  slug: '',
  short_name: '',
  about: '',
  is_open: false,
})

function openCreate() {
  Object.assign(form, { name: '', slug: '', short_name: '', about: '', is_open: false })
  createError.value = ''
  createOpen.value = true
}

function autoSlug() {
  if (form.slug) return
  form.slug = form.name
    .toLowerCase()
    .normalize('NFD')
    .replace(/[\u0300-\u036f]/g, '')
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-|-$/g, '')
    .slice(0, 60)
}

async function createOrg() {
  if (!form.name.trim()) {
    createError.value = 'Tên tổ chức không được để trống.'
    return
  }
  if (!/^[a-z0-9][a-z0-9-]{1,60}$/.test(form.slug.trim())) {
    createError.value = 'Slug cần 2–61 ký tự thường (a-z, 0-9, -).'
    return
  }

  isCreating.value = true
  createError.value = ''
  try {
    await api.post('/organizations', {
      name: form.name.trim(),
      slug: form.slug.trim(),
      short_name: form.short_name.trim(),
      about: form.about,
      is_open: form.is_open,
    })
    toast.add({ title: 'Đã tạo tổ chức', description: form.name.trim(), color: 'success' })
    createOpen.value = false
    await refresh()
  } catch (caught: unknown) {
    createError.value = caught instanceof Error ? caught.message : 'Không thể tạo tổ chức.'
  } finally {
    isCreating.value = false
  }
}
</script>

<template>
  <div>
    <AdminPageHeader title="Tổ chức" description="Quản lý danh sách tổ chức.">
      <template #actions>
        <UButton icon="i-lucide-refresh-cw" color="neutral" variant="outline" size="sm" label="Làm mới" :loading="pending" @click="() => refresh()" />
        <UButton icon="i-lucide-plus" size="sm" label="Tạo tổ chức" @click="openCreate" />
      </template>
    </AdminPageHeader>

    <section class="adm-card">
      <div class="adm-toolbar">
        <UInput v-model="searchInput" icon="i-lucide-search" placeholder="Tìm theo tên hoặc slug..." size="sm" class="adm-search" />
      </div>

      <UAlert v-if="error" color="error" variant="soft" title="Không thể tải tổ chức" :description="error.message" class="m-3" />

      <div class="adm-table-wrap">
        <table class="adm-table">
          <thead>
            <tr>
              <th>Tổ chức</th>
              <th>Slug</th>
              <th>Chế độ</th>
              <th>Thành viên</th>
              <th>Điểm PP</th>
              <th aria-label="Thao tác" />
            </tr>
          </thead>
          <tbody>
            <tr v-for="org in data?.organizations || []" :key="org.id">
              <td>
                <NuxtLink :to="`/organization/${org.slug}`" target="_blank" class="adm-link">{{ org.name }}</NuxtLink>
                <span v-if="org.short_name" class="adm-subtext">{{ org.short_name }}</span>
              </td>
              <td class="adm-mono">{{ org.slug }}</td>
              <td>
                <span class="adm-pill" :data-tone="org.is_open ? 'success' : 'neutral'">
                  {{ org.is_open ? 'Tự do' : 'Cần duyệt' }}
                </span>
              </td>
              <td class="adm-num">{{ org.member_count ?? 0 }}</td>
              <td class="adm-num">{{ (org.performance_points ?? 0).toFixed(2) }}</td>
              <td>
                <div class="adm-actions">
                  <UButton :to="`/organization/${org.slug}`" target="_blank" icon="i-lucide-external-link" color="neutral" variant="ghost" size="xs" title="Xem trang" />
                  <UButton :to="`/organization/${org.slug}/manage`" target="_blank" icon="i-lucide-settings" color="neutral" variant="ghost" size="xs" title="Quản lý" />
                </div>
              </td>
            </tr>
            <tr v-if="!pending && !data?.organizations.length">
              <td colspan="6" class="adm-empty">
                <strong>Chưa có tổ chức nào</strong>
                <span>Bấm "Tạo tổ chức" để thêm tổ chức đầu tiên.</span>
              </td>
            </tr>
            <tr v-if="pending && !data">
              <td colspan="6" class="adm-empty">Đang tải...</td>
            </tr>
          </tbody>
        </table>
      </div>

      <footer class="adm-pagination">
        <span>{{ data?.total || 0 }} tổ chức</span>
        <div>
          <UButton icon="i-lucide-chevron-left" color="neutral" variant="ghost" size="xs" :disabled="page <= 1 || pending" @click="page--" />
          <span>Trang {{ page }} / {{ pageCount }}</span>
          <UButton icon="i-lucide-chevron-right" color="neutral" variant="ghost" size="xs" :disabled="page >= pageCount || pending" @click="page++" />
        </div>
      </footer>
    </section>

    <UModal v-model:open="createOpen">
      <template #content>
        <form class="adm-modal" @submit.prevent="createOrg">
          <div class="adm-modal-head">
            <div>
              <h3>Tạo tổ chức mới</h3>
              <p>Người tạo sẽ tự động trở thành quản trị viên của tổ chức.</p>
            </div>
            <UButton icon="i-lucide-x" color="neutral" variant="ghost" size="xs" @click="createOpen = false" />
          </div>
          <div class="adm-modal-body">
            <UAlert v-if="createError" color="error" variant="soft" title="Không thể tạo" :description="createError" />
            <UFormField label="Tên tổ chức" required>
              <UInput v-model="form.name" class="w-full" placeholder="VD: CLB Tin học XYZ" @blur="autoSlug" />
            </UFormField>
            <div class="adm-form-grid">
              <UFormField label="Slug (URL)" required hint="a-z, 0-9, -">
                <UInput v-model="form.slug" class="w-full" placeholder="clb-tin-hoc-xyz" />
              </UFormField>
              <UFormField label="Tên viết tắt">
                <UInput v-model="form.short_name" class="w-full" placeholder="XYZ" />
              </UFormField>
            </div>
            <UFormField label="Giới thiệu (Markdown)">
              <UTextarea v-model="form.about" :rows="4" class="w-full" />
            </UFormField>
            <label class="org-check">
              <UCheckbox v-model="form.is_open" />
              <span>Cho phép thành viên tham gia tự do (không cần duyệt)</span>
            </label>
          </div>
          <div class="adm-modal-foot">
            <UButton color="neutral" variant="ghost" label="Hủy" @click="createOpen = false" />
            <UButton type="submit" icon="i-lucide-plus" label="Tạo tổ chức" :loading="isCreating" />
          </div>
        </form>
      </template>
    </UModal>
  </div>
</template>

<style scoped>
.org-check {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13.5px;
  cursor: pointer;
}
</style>
