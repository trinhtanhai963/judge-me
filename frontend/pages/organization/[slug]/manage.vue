<script setup lang="ts">
import type {
  OrganizationDetailResponse,
  OrganizationMember,
  OrganizationMembersResponse,
  OrganizationRequestItem,
  OrganizationRequestsResponse,
} from '~/types/api'

definePageMeta({
  middleware: ['auth'],
})

const route = useRoute()
const api = useApi()
const { user } = useAuth()

const slug = computed(() => String(route.params.slug))
const memberPage = ref(1)
const PER_PAGE = 50

const { data: orgRes, error: orgError, refresh: refreshOrg } = await useAsyncData(
  () => `org-manage-${slug.value}`,
  () => api.get<OrganizationDetailResponse>(`/organizations/${encodeURIComponent(slug.value)}`),
  { watch: [slug] },
)

const org = computed(() => orgRes.value?.organization)
const canManage = computed(() => Boolean(org.value?.is_admin || user.value?.is_staff))

useHead(() => ({
  title: org.value ? `Quản lý ${org.value.name}` : `Quản lý ${slug.value}`,
}))

const form = reactive({
  name: '',
  short_name: '',
  about: '',
  logo_override_image: '',
  is_open: false,
})

watch(org, (value) => {
  if (!value) return
  form.name = value.name
  form.short_name = value.short_name || ''
  form.about = value.about || ''
  form.logo_override_image = value.logo_override_image || ''
  form.is_open = Boolean(value.is_open)
}, { immediate: true })

const { data: requestsData, refresh: refreshRequests } = await useAsyncData(
  () => `org-manage-requests-${slug.value}`,
  () => canManage.value
    ? api.get<OrganizationRequestsResponse>(`/organizations/${encodeURIComponent(slug.value)}/requests`)
    : Promise.resolve({ requests: [] }),
  { watch: [slug, canManage] },
)

const { data: membersData, refresh: refreshMembers } = await useAsyncData(
  () => `org-manage-members-${slug.value}-${memberPage.value}`,
  () => api.get<OrganizationMembersResponse>(`/organizations/${encodeURIComponent(slug.value)}/members`, {
    page: memberPage.value,
    per_page: PER_PAGE,
  }),
  { watch: [slug, memberPage] },
)

const saving = ref(false)
const actionBusy = ref(false)
const feedback = ref('')
const feedbackError = ref('')

async function saveInfo() {
  feedback.value = ''
  feedbackError.value = ''
  if (!form.name.trim()) {
    feedbackError.value = 'Tên tổ chức không được để trống.'
    return
  }
  saving.value = true
  try {
    await api.put(`/organizations/${encodeURIComponent(slug.value)}`, {
      name: form.name.trim(),
      short_name: form.short_name.trim(),
      about: form.about,
      logo_override_image: form.logo_override_image.trim(),
      is_open: form.is_open,
    })
    feedback.value = 'Đã lưu thông tin tổ chức.'
    await refreshOrg()
  } catch (caught: unknown) {
    feedbackError.value = caught instanceof Error ? caught.message : 'Không thể lưu thay đổi.'
  } finally {
    saving.value = false
  }
}

async function reviewRequest(req: OrganizationRequestItem, approve: boolean) {
  feedback.value = ''
  feedbackError.value = ''
  actionBusy.value = true
  try {
    const action = approve ? 'approve' : 'reject'
    await api.post(`/organizations/${encodeURIComponent(slug.value)}/requests/${req.id}/${action}`, {})
    feedback.value = approve ? `Đã duyệt ${req.username}.` : `Đã từ chối ${req.username}.`
    await Promise.all([refreshRequests(), refreshMembers(), refreshOrg()])
  } catch (caught: unknown) {
    feedbackError.value = caught instanceof Error ? caught.message : 'Không thể xử lý yêu cầu.'
  } finally {
    actionBusy.value = false
  }
}

async function toggleAdmin(member: OrganizationMember) {
  feedback.value = ''
  feedbackError.value = ''
  actionBusy.value = true
  try {
    await api.post(`/organizations/${encodeURIComponent(slug.value)}/admins`, {
      user_id: member.id,
      is_admin: !member.is_admin,
    })
    feedback.value = member.is_admin
      ? `Đã gỡ quyền quản trị của ${member.username}.`
      : `Đã gán quyền quản trị cho ${member.username}.`
    await Promise.all([refreshMembers(), refreshOrg()])
  } catch (caught: unknown) {
    feedbackError.value = caught instanceof Error ? caught.message : 'Không thể cập nhật quyền.'
  } finally {
    actionBusy.value = false
  }
}

async function kickMember(member: OrganizationMember) {
  if (!window.confirm(`Xóa ${member.username} khỏi tổ chức?`)) return
  feedback.value = ''
  feedbackError.value = ''
  actionBusy.value = true
  try {
    await api.del(`/organizations/${encodeURIComponent(slug.value)}/members/${member.id}`)
    feedback.value = `Đã xóa ${member.username} khỏi tổ chức.`
    await Promise.all([refreshMembers(), refreshOrg()])
  } catch (caught: unknown) {
    feedbackError.value = caught instanceof Error ? caught.message : 'Không thể xóa thành viên.'
  } finally {
    actionBusy.value = false
  }
}

function formatDate(iso: string | null) {
  if (!iso) return '—'
  return new Date(iso).toLocaleString('vi-VN', { dateStyle: 'short', timeStyle: 'short' })
}
</script>

<template>
  <div>
    <div v-if="orgError" class="org-notice org-notice-error">{{ orgError.message }}</div>

    <template v-else-if="org">
      <div class="page-title">
        <h2>Quản lý: {{ org.name }}</h2>
        <br />
        <div class="tabs">
          <ul>
            <li class="tab">
              <NuxtLink :to="`/organization/${org.slug}`"><i class="tab-icon fa fa-arrow-left"></i> Về trang tổ chức</NuxtLink>
            </li>
            <li class="tab active">
              <span><i class="tab-icon fa fa-cog"></i> Quản lý</span>
            </li>
          </ul>
        </div>
      </div>

      <div v-if="!canManage" class="org-notice org-notice-error">
        Bạn không có quyền quản lý tổ chức này.
      </div>

      <div v-else class="content-description org-manage-stack">
        <div v-if="feedbackError" class="org-notice org-notice-error">{{ feedbackError }}</div>
        <div v-if="feedback" class="org-notice org-notice-ok">{{ feedback }}</div>

        <section class="sidebox">
          <h3>Thông tin tổ chức</h3>
          <div class="sidebox-content org-manage-pad">
            <form class="org-manage-form" @submit.prevent="saveInfo">
              <div class="org-manage-row">
                <label>
                  <span>Tên tổ chức</span>
                  <input v-model="form.name" type="text" required />
                </label>
                <label>
                  <span>Tên viết tắt</span>
                  <input v-model="form.short_name" type="text" />
                </label>
              </div>
              <label>
                <span>URL logo (tùy chọn)</span>
                <input v-model="form.logo_override_image" type="text" placeholder="https://..." />
              </label>
              <label>
                <span>Giới thiệu (Markdown)</span>
                <textarea v-model="form.about" rows="6" />
              </label>
              <label class="org-manage-check">
                <input v-model="form.is_open" type="checkbox" />
                <span>Cho phép người dùng tham gia tự do (không cần duyệt)</span>
              </label>
              <div>
                <button type="submit" class="button" :disabled="saving">
                  {{ saving ? 'Đang lưu...' : 'Lưu thay đổi' }}
                </button>
              </div>
            </form>
          </div>
        </section>

        <section class="sidebox">
          <h3>Yêu cầu tham gia đang chờ ({{ requestsData?.requests.length || 0 }})</h3>
          <div class="sidebox-content org-manage-pad">
            <table class="table striped">
              <thead>
                <tr>
                  <th>Người dùng</th>
                  <th>Lý do</th>
                  <th>Thời gian</th>
                  <th style="width: 170px">Thao tác</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="req in requestsData?.requests || []" :key="req.id">
                  <td><UserLink :username="req.username" :display-name="req.display_name" /></td>
                  <td>{{ req.reason || '—' }}</td>
                  <td>{{ formatDate(req.created_at) }}</td>
                  <td class="org-manage-actions">
                    <button type="button" class="button" :disabled="actionBusy" @click="reviewRequest(req, true)">Duyệt</button>
                    <button type="button" class="button" :disabled="actionBusy" @click="reviewRequest(req, false)">Từ chối</button>
                  </td>
                </tr>
                <tr v-if="!requestsData?.requests.length">
                  <td colspan="4" style="text-align: center; padding: 1em;">Không có yêu cầu nào đang chờ.</td>
                </tr>
              </tbody>
            </table>
          </div>
        </section>

        <section class="sidebox">
          <h3>Thành viên ({{ membersData?.total || 0 }})</h3>
          <div class="sidebox-content org-manage-pad">
            <table class="table striped">
              <thead>
                <tr>
                  <th>Thành viên</th>
                  <th>Điểm PP</th>
                  <th>Vai trò</th>
                  <th>Ngày tham gia</th>
                  <th style="width: 200px">Thao tác</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="member in membersData?.members || []" :key="member.id">
                  <td><UserLink :username="member.username" :display-name="member.display_name" :rating="member.rating" /></td>
                  <td>{{ (member.performance_points ?? 0).toFixed(2) }}</td>
                  <td>{{ member.is_admin ? 'Quản trị viên' : 'Thành viên' }}</td>
                  <td>{{ formatDate(member.joined_at) }}</td>
                  <td class="org-manage-actions">
                    <button type="button" class="button" :disabled="actionBusy" @click="toggleAdmin(member)">
                      {{ member.is_admin ? 'Gỡ Admin' : 'Gán Admin' }}
                    </button>
                    <button type="button" class="button" :disabled="actionBusy" @click="kickMember(member)">
                      Xóa
                    </button>
                  </td>
                </tr>
                <tr v-if="!membersData?.members.length">
                  <td colspan="5" style="text-align: center; padding: 1em;">Chưa có thành viên nào.</td>
                </tr>
              </tbody>
            </table>
            <VPagination
              v-if="(membersData?.total ?? 0) > PER_PAGE"
              :page="memberPage"
              :per-page="PER_PAGE"
              :total="membersData?.total ?? 0"
              @change="(p: number) => { memberPage = p }"
            />
          </div>
        </section>
      </div>
    </template>
  </div>
</template>

<style>
.org-manage-stack {
  display: flex;
  flex-direction: column;
  gap: 1.2em;
}

.org-manage-pad {
  padding: 1em;
}

.org-manage-form {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.org-manage-form label > span {
  display: block;
  margin-bottom: 4px;
  font-weight: 600;
}

.org-manage-form input[type='text'],
.org-manage-form textarea {
  width: 100%;
  box-sizing: border-box;
  padding: 6px 8px;
}

.org-manage-row {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
}

.org-manage-check {
  display: flex;
  align-items: center;
  gap: 8px;
}

.org-manage-check > span {
  display: inline;
  margin-bottom: 0;
  font-weight: 400;
}

.org-manage-actions {
  display: flex;
  gap: 6px;
}

.org-notice {
  padding: 0.75em 1em;
  margin-bottom: 1em;
  border: 1px solid #ccc;
  border-radius: 4px;
}

.org-notice-error {
  border-color: #d9534f;
  background: #fdf2f2;
  color: #a94442;
}

.org-notice-ok {
  border-color: #5cb85c;
  background: #f2fbf2;
  color: #3c763d;
}

@media (max-width: 760px) {
  .org-manage-row {
    grid-template-columns: 1fr;
  }
}
</style>
