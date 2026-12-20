<script setup lang="ts">
import type {
  BlogPostListResponse,
  OrganizationContestsResponse,
  OrganizationDetailResponse,
  OrganizationMembersResponse,
  OrganizationProblemsResponse,
} from '~/types/api'

const route = useRoute()
const router = useRouter()
const api = useApi()
const { isLoggedIn, user } = useAuth()

const slug = computed(() => String(route.params.slug))
const tab = computed(() => {
  const raw = String(route.query.tab ?? 'home')
  return ['home', 'members', 'problems', 'contests'].includes(raw) ? raw : 'home'
})
const page = computed(() => Math.max(Number(route.query.page ?? 1) || 1, 1))
const PER_PAGE = 50

const {
  data: orgRes,
  error: orgError,
  refresh: refreshOrg,
} = await useAsyncData(
  () => `org-detail-${slug.value}`,
  () => api.get<OrganizationDetailResponse>(`/organizations/${encodeURIComponent(slug.value)}`),
  { watch: [slug] },
)

const org = computed(() => orgRes.value?.organization)

useHead(() => ({
  title: org.value ? org.value.name : slug.value,
}))

const { data: membersData, pending: membersPending } = await useAsyncData(
  () => `org-members-${slug.value}-${page.value}-${tab.value}`,
  () => tab.value === 'members'
    ? api.get<OrganizationMembersResponse>(`/organizations/${encodeURIComponent(slug.value)}/members`, { page: page.value, per_page: PER_PAGE })
    : Promise.resolve(null),
  { watch: [slug, tab, page] },
)

const { data: problemsData, pending: problemsPending } = await useAsyncData(
  () => `org-problems-${slug.value}-${page.value}-${tab.value}`,
  () => tab.value === 'problems'
    ? api.get<OrganizationProblemsResponse>(`/organizations/${encodeURIComponent(slug.value)}/problems`, { page: page.value, per_page: PER_PAGE })
    : Promise.resolve(null),
  { watch: [slug, tab, page] },
)

const { data: contestsData, pending: contestsPending } = await useAsyncData(
  () => `org-contests-${slug.value}-${page.value}-${tab.value}`,
  () => tab.value === 'contests'
    ? api.get<OrganizationContestsResponse>(`/organizations/${encodeURIComponent(slug.value)}/contests`, { page: page.value, per_page: PER_PAGE })
    : Promise.resolve(null),
  { watch: [slug, tab, page] },
)

const canManage = computed(() => Boolean(org.value?.is_admin || user.value?.is_staff))

const { data: orgPostsData, refresh: refreshOrgPosts } = await useAsyncData(
  () => `org-posts-${slug.value}-${org.value?.id ?? 0}`,
  () => org.value?.id
    ? api.get<BlogPostListResponse>('/posts', { org_id: org.value.id, per_page: 10 }).catch(() => ({ posts: [], total: 0, page: 1, per_page: 10 }))
    : Promise.resolve({ posts: [], total: 0, page: 1, per_page: 10 }),
  { watch: [() => org.value?.id] },
)

const postComposerOpen = ref(false)
const postSubmitting = ref(false)
const postForm = reactive({
  title: '',
  summary: '',
  content: '',
})

async function createOrgPost() {
  if (!org.value || !postForm.title.trim() || !postForm.content.trim()) return
  postSubmitting.value = true
  actionError.value = ''
  try {
    await api.post(`/organizations/${encodeURIComponent(org.value.slug)}/posts`, {
      title: postForm.title.trim(),
      summary: postForm.summary.trim(),
      content: postForm.content,
    })
    postForm.title = ''
    postForm.summary = ''
    postForm.content = ''
    postComposerOpen.value = false
    actionMessage.value = 'Đã đăng bài viết cho tổ chức.'
    await refreshOrgPosts()
  } catch (err: unknown) {
    actionError.value = err instanceof Error ? err.message : 'Không thể đăng bài viết'
  } finally {
    postSubmitting.value = false
  }
}

const joinReason = ref('')
const actionPending = ref(false)
const actionError = ref('')
const actionMessage = ref('')

function setTab(nextTab: string) {
  router.push({ query: { tab: nextTab === 'home' ? undefined : nextTab } })
}

function goPage(p: number) {
  router.push({ query: { ...route.query, page: p } })
}

async function joinOrRequest() {
  if (!org.value) return
  actionPending.value = true
  actionError.value = ''
  actionMessage.value = ''
  try {
    const res = await api.post<{ status: string }>(`/organizations/${encodeURIComponent(slug.value)}/join`, {
      reason: joinReason.value.trim(),
    })
    if (res.status === 'joined') {
      actionMessage.value = 'Bạn đã tham gia tổ chức.'
    } else if (res.status === 'requested') {
      actionMessage.value = 'Đã gửi yêu cầu tham gia. Vui lòng chờ quản trị viên duyệt.'
      joinReason.value = ''
    }
    await refreshOrg()
  } catch (caught: unknown) {
    actionError.value = caught instanceof Error ? caught.message : 'Không thể thực hiện yêu cầu.'
  } finally {
    actionPending.value = false
  }
}

async function leaveOrg() {
  if (!org.value) return
  const warning = org.value.is_open
    ? 'Bạn chắc chắn muốn rời tổ chức này?'
    : 'Bạn chắc chắn muốn rời tổ chức này? Lần sau bạn sẽ cần gửi yêu cầu để vào lại.'
  if (!window.confirm(warning)) return

  actionPending.value = true
  actionError.value = ''
  actionMessage.value = ''
  try {
    await api.post(`/organizations/${encodeURIComponent(slug.value)}/leave`, {})
    actionMessage.value = 'Bạn đã rời tổ chức.'
    await refreshOrg()
  } catch (caught: unknown) {
    actionError.value = caught instanceof Error ? caught.message : 'Không thể rời tổ chức.'
  } finally {
    actionPending.value = false
  }
}

function formatDate(iso: string | null | undefined) {
  if (!iso) return '—'
  return new Date(iso).toLocaleString('vi-VN', { dateStyle: 'medium', timeStyle: 'short' })
}
</script>

<template>
  <div>
    <div v-if="orgError" class="org-notice org-notice-error">
      {{ orgError.message }}
    </div>

    <template v-else-if="org">
      <div class="page-title">
        <h2>{{ org.name }}</h2>
        <br />
        <div class="tabs">
          <ul>
            <li class="tab" :class="{ active: tab === 'home' }">
              <a href="#" @click.prevent="setTab('home')"><i class="tab-icon fa fa-info-circle"></i> Giới thiệu</a>
            </li>
            <li class="tab" :class="{ active: tab === 'members' }">
              <a href="#" @click.prevent="setTab('members')"><i class="tab-icon fa fa-university"></i> Thành viên ({{ org.member_count ?? 0 }})</a>
            </li>
            <li class="tab" :class="{ active: tab === 'problems' }">
              <a href="#" @click.prevent="setTab('problems')"><i class="tab-icon fa fa-puzzle-piece"></i> Bài tập</a>
            </li>
            <li class="tab" :class="{ active: tab === 'contests' }">
              <a href="#" @click.prevent="setTab('contests')"><i class="tab-icon fa fa-trophy"></i> Kỳ thi</a>
            </li>
          </ul>
          <span class="spacer"></span>
          <ul v-if="canManage">
            <li class="tab">
              <NuxtLink :to="`/organization/${org.slug}/manage`">
                <i class="tab-icon fa fa-cog"></i> Quản lý
              </NuxtLink>
            </li>
          </ul>
        </div>
      </div>

      <div v-if="tab === 'home'" id="blog-container">
        <div class="blog-content sidebox">
          <h3>Giới thiệu {{ org.name }} <i class="fa fa-info-circle"></i></h3>
          <div class="sidebox-content">
            <div class="org-about-body">
              <MarkdownStatement v-if="org.about" :source="org.about" />
              <p v-else class="org-muted">Tổ chức chưa có mô tả.</p>
            </div>
          </div>

          <div class="org-posts-head">
            <h3>Bài viết tổ chức <i class="fa fa-newspaper-o"></i></h3>
            <button v-if="canManage" type="button" class="org-post-toggle" @click="postComposerOpen = !postComposerOpen">
              {{ postComposerOpen ? 'Đóng' : '+ Đăng bài viết' }}
            </button>
          </div>
          <div class="sidebox-content">
            <form v-if="canManage && postComposerOpen" class="org-post-form" @submit.prevent="createOrgPost">
              <input v-model="postForm.title" type="text" required maxlength="200" placeholder="Tiêu đề bài viết *" />
              <input v-model="postForm.summary" type="text" placeholder="Tóm tắt ngắn (tùy chọn)" />
              <textarea v-model="postForm.content" rows="4" required placeholder="Nội dung bài viết (Markdown) *" />
              <button type="submit" :disabled="postSubmitting">{{ postSubmitting ? 'Đang đăng...' : 'Đăng bài' }}</button>
            </form>

            <div v-if="orgPostsData?.posts.length" class="org-posts-list">
              <article v-for="post in orgPostsData.posts" :key="post.id" class="org-post-row">
                <NuxtLink :to="`/post/${post.id}`"><b>{{ post.title }}</b></NuxtLink>
                <div class="org-post-meta">
                  <UserLink :username="post.author_username" /> · {{ formatDate(post.publish_on) }}
                </div>
                <p v-if="post.summary" class="org-post-summary">{{ post.summary }}</p>
              </article>
            </div>
            <p v-else class="org-muted" style="margin: 12px">Chưa có bài viết nào từ tổ chức này.</p>
          </div>
        </div>

        <div class="blog-sidebar">
          <div class="blog-sidebox sidebox">
            <h3>Thông tin &amp; Tham gia <i class="fa fa-users"></i></h3>
            <div class="sidebox-content org-sidebar-body">
              <div class="org-stat-row">
                <span>Tên viết tắt</span>
                <strong>{{ org.short_name || org.slug }}</strong>
              </div>
              <div class="org-stat-row">
                <span>Thành viên</span>
                <strong>{{ org.member_count ?? 0 }}</strong>
              </div>
              <div class="org-stat-row">
                <span>Điểm PP</span>
                <strong>{{ (org.performance_points ?? 0).toFixed(2) }}</strong>
              </div>
              <div class="org-stat-row">
                <span>Chế độ</span>
                <strong>{{ org.is_open ? 'Tham gia tự do' : 'Cần duyệt' }}</strong>
              </div>
              <div v-if="org.admins.length" class="org-admins">
                <span>Quản trị viên:</span>
                <div>
                  <template v-for="(admin, idx) in org.admins" :key="admin.id">
                    <span v-if="idx > 0">, </span>
                    <UserLink :username="admin.username" :display-name="admin.display_name" />
                  </template>
                </div>
              </div>

              <div v-if="actionError" class="org-notice org-notice-error">{{ actionError }}</div>
              <div v-if="actionMessage" class="org-notice org-notice-ok">{{ actionMessage }}</div>

              <div v-if="isLoggedIn" class="org-join-box">
                <button
                  v-if="org.is_member"
                  type="button"
                  class="unselectable button full"
                  :disabled="actionPending"
                  @click="leaveOrg"
                >
                  {{ actionPending ? 'Đang xử lý...' : 'Rời tổ chức' }}
                </button>
                <button
                  v-else-if="org.is_open"
                  type="button"
                  class="unselectable button full"
                  :disabled="actionPending"
                  @click="joinOrRequest"
                >
                  {{ actionPending ? 'Đang xử lý...' : 'Tham gia tổ chức' }}
                </button>
                <div v-else-if="org.has_pending_request" class="org-pending-note">
                  Yêu cầu tham gia của bạn đang chờ quản trị viên duyệt.
                </div>
                <form v-else @submit.prevent="joinOrRequest">
                  <textarea
                    v-model="joinReason"
                    rows="3"
                    class="org-reason-input"
                    placeholder="Lý do tham gia (tùy chọn)..."
                  />
                  <button
                    type="submit"
                    class="unselectable button full"
                    :disabled="actionPending"
                  >
                    {{ actionPending ? 'Đang gửi...' : 'Gửi yêu cầu tham gia' }}
                  </button>
                </form>
              </div>
              <div v-else class="org-pending-note">
                <NuxtLink :to="`/login?next=${encodeURIComponent(route.fullPath)}`">Đăng nhập</NuxtLink> để tham gia tổ chức.
              </div>
            </div>
          </div>
        </div>
      </div>

      <div v-else-if="tab === 'members'" class="content-description">
        <div v-if="membersPending && !membersData">Đang tải...</div>
        <table v-else class="table striped">
          <thead>
            <tr>
              <th>Thành viên</th>
              <th>Rating</th>
              <th>Điểm PP</th>
              <th>Vai trò</th>
              <th>Ngày tham gia</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="m in membersData?.members || []" :key="m.id">
              <td>
                <UserLink :username="m.username" :display-name="m.display_name" :rating="m.rating" />
              </td>
              <td><RatingNumber :rating="m.rating" /></td>
              <td>{{ (m.performance_points ?? 0).toFixed(2) }}</td>
              <td>{{ m.is_admin ? 'Quản trị viên' : 'Thành viên' }}</td>
              <td>{{ formatDate(m.joined_at) }}</td>
            </tr>
            <tr v-if="!membersData?.members.length">
              <td colspan="5" style="text-align: center; padding: 1.5em;">Chưa có thành viên nào.</td>
            </tr>
          </tbody>
        </table>
        <VPagination
          v-if="(membersData?.total ?? 0) > PER_PAGE"
          :page="page"
          :per-page="PER_PAGE"
          :total="membersData?.total ?? 0"
          @change="goPage"
        />
      </div>

      <div v-else-if="tab === 'problems'" class="content-description">
        <div v-if="problemsPending && !problemsData">Đang tải...</div>
        <table v-else class="table striped">
          <thead>
            <tr>
              <th>Mã bài</th>
              <th>Tên bài</th>
              <th>Điểm</th>
              <th>Người giải</th>
              <th>AC rate</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="p in problemsData?.problems || []" :key="p.id">
              <td><NuxtLink :to="`/problems/${p.code}`">{{ p.code }}</NuxtLink></td>
              <td><NuxtLink :to="`/problems/${p.code}`">{{ p.name }}</NuxtLink></td>
              <td>{{ p.points }}</td>
              <td>{{ p.user_count ?? 0 }}</td>
              <td>{{ p.ac_rate !== null ? `${p.ac_rate.toFixed(1)}%` : '—' }}</td>
            </tr>
            <tr v-if="!problemsData?.problems.length">
              <td colspan="5" style="text-align: center; padding: 1.5em;">Chưa có bài tập nào thuộc tổ chức này.</td>
            </tr>
          </tbody>
        </table>
        <VPagination
          v-if="(problemsData?.total ?? 0) > PER_PAGE"
          :page="page"
          :per-page="PER_PAGE"
          :total="problemsData?.total ?? 0"
          @change="goPage"
        />
      </div>

      <div v-else-if="tab === 'contests'" class="content-description">
        <div v-if="contestsPending && !contestsData">Đang tải...</div>
        <table v-else class="table striped">
          <thead>
            <tr>
              <th>Kỳ thi</th>
              <th>Bắt đầu</th>
              <th>Kết thúc</th>
              <th>Ghi chú</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="c in contestsData?.contests || []" :key="c.id">
              <td><NuxtLink :to="`/contests/${c.key}`">{{ c.name }}</NuxtLink></td>
              <td>{{ formatDate(c.start_time) }}</td>
              <td>{{ formatDate(c.end_time) }}</td>
              <td>{{ c.is_rated ? 'Có tính rating' : 'Không tính rating' }}</td>
            </tr>
            <tr v-if="!contestsData?.contests.length">
              <td colspan="4" style="text-align: center; padding: 1.5em;">Chưa có kỳ thi nào thuộc tổ chức này.</td>
            </tr>
          </tbody>
        </table>
        <VPagination
          v-if="(contestsData?.total ?? 0) > PER_PAGE"
          :page="page"
          :per-page="PER_PAGE"
          :total="contestsData?.total ?? 0"
          @change="goPage"
        />
      </div>
    </template>
  </div>
</template>

<style>
.org-about-body {
  margin: 1.2em;
}

.org-muted {
  color: #777;
}

.org-sidebar-body {
  padding: 1em;
}

.org-stat-row {
  display: flex;
  justify-content: space-between;
  gap: 8px;
  padding: 5px 0;
  border-bottom: 1px solid #eee;
}

.org-admins {
  margin-top: 8px;
  font-size: 0.95em;
}

.org-admins > span {
  display: block;
  margin-bottom: 3px;
  color: #666;
}

.org-join-box {
  margin-top: 12px;
}

.org-reason-input {
  width: 100%;
  box-sizing: border-box;
  margin-bottom: 8px;
  padding: 6px 8px;
}

.org-pending-note {
  margin-top: 10px;
  padding: 8px 10px;
  border: 1px solid #ddd;
  border-radius: 4px;
  font-size: 0.95em;
}

.org-notice {
  padding: 0.75em 1em;
  margin-top: 10px;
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

.org-posts-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-top: 16px;
}

.org-post-toggle {
  padding: 3px 10px;
  cursor: pointer;
}

.org-post-form {
  display: grid;
  gap: 8px;
  margin: 12px;
  padding-bottom: 12px;
  border-bottom: 1px solid #eee;
}

.org-post-form input,
.org-post-form textarea {
  width: 100%;
  box-sizing: border-box;
  padding: 6px 8px;
  font: inherit;
}

.org-posts-list {
  margin: 12px;
}

.org-post-row {
  padding: 8px 0;
  border-bottom: 1px solid #eee;
}

.org-post-row:last-child {
  border-bottom: 0;
}

.org-post-meta {
  font-size: 12.5px;
  color: #777;
  margin-top: 2px;
}

.org-post-summary {
  margin: 4px 0 0;
  font-size: 13.5px;
}
</style>
