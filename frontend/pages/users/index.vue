<script setup lang="ts">
import type { UserListResponse, UserSearchResponse } from '~/types/api'

// Port of vnoj/templates/user/list.html → base-users.html →
// base-users-table.html + users-table.html. users.scss styles
// `.users-table`, `.user-name`, `.personal-info` and `.user-points`, so the
// table keeps that structure including the float-based name cell.
useHead({ title: 'Bảng xếp hạng' })

const route = useRoute()
const router = useRouter()
const api = useApi()

const PER_PAGE = 50
const page = computed(() => Number(route.query.page ?? 1) || 1)
const search = ref(String(route.query.search ?? ''))

const { data, error } = await useAsyncData(
  () => `users-${JSON.stringify(route.query)}`,
  async () => {
    const q = String(route.query.search ?? '').trim()
    if (!q) return api.get<UserListResponse>('/users', { page: page.value, per_page: PER_PAGE })

    // ?search= returns a narrower row set with no pagination, so the extra
    // columns are marked unknown rather than faked as zero.
    const res = await api.get<UserSearchResponse>('/users', { search: q })
    return {
      users: res.users.map((u) => ({
        id: u.id,
        username: u.username,
        display_name: u.display_name,
        points: null,
        performance_points: u.performance_points,
        problem_count: null,
        rating: u.rating,
        max_rating: null,
        avatar_url: null,
        is_unlisted: false,
      })),
      total: res.users.length,
      page: 1,
      per_page: PER_PAGE,
      searched: true,
    }
  },
  { watch: [() => route.query] },
)

/** Search results have no server-side rank, so the column is blank for them. */
const searched = computed(() => Boolean((data.value as { searched?: boolean } | null)?.searched))

function applySearch() {
  router.push({ query: { ...route.query, page: undefined, search: search.value || undefined } })
}

function goPage(p: number) {
  router.push({ query: { ...route.query, page: p === 1 ? undefined : p } })
}

const tabs = [
  { name: 'list', icon: 'fa-users', text: 'Bảng xếp hạng', to: '/users' },
]

function num(v: number | null, digits = 2) {
  return v === null ? '—' : v.toFixed(digits)
}
</script>

<template>
  <div>
    <PageTabs title="Bảng xếp hạng" :tabs="tabs" active="list" />

    <div id="content-body">
      <div class="top-pagination-bar">
        <UiVPagination :page="page" :per-page="PER_PAGE" :total="data?.total ?? 0" @change="goPage" />
        <form id="search-form" name="form" @submit.prevent="applySearch">
          <input
            id="search-handle"
            v-model="search"
            type="text"
            name="search"
            placeholder="Tìm kiếm bằng username"
          />
        </form>
      </div>

      <div id="common-content">
        <div id="content-left" class="users">
          <div class="h-scrollable-table">
            <div v-if="error" class="alert alert-warning">{{ error.message }}</div>
            <table v-else class="users-table table striped">
              <thead>
                <tr>
                  <th class="header rank" style="width: 5%">Hạng</th>
                  <th class="header rank" style="width: 5%">
                    <span class="rate-group">
                      <svg class="rate-box rate-primary0" viewBox="0 0 16 16">
                        <circle cx="8" cy="8" r="7"></circle>
                        <path clip-path="url(#rating-clip)" d="M0 16v-4.8h16 0v16z"></path>
                      </svg>
                    </span>
                  </th>
                  <th class="header username">Tên truy cập</th>
                  <th class="header points">Điểm</th>
                  <th class="problems">Số bài</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="(u, i) in data?.users ?? []" :id="`user-${u.username}`" :key="u.id">
                  <td>{{ searched ? '' : (page - 1) * PER_PAGE + i + 1 }}</td>
                  <td><RatingNumber v-if="u.rating !== null" :rating="u.rating" /></td>
                  <td class="user-name">
                    <div>
                      <div style="float: left">
                        <UserLink :username="u.username" :display-name="u.display_name" :rating="u.rating" />
                      </div>
                    </div>
                  </td>
                  <td :title="num(u.performance_points)" class="user-points">
                    {{ num(u.performance_points) }}
                  </td>
                  <td>{{ u.problem_count ?? '—' }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </div>

      <div class="bottom-pagination-bar">
        <UiVPagination :page="page" :per-page="PER_PAGE" :total="data?.total ?? 0" @change="goPage" />
      </div>
    </div>
  </div>
</template>
