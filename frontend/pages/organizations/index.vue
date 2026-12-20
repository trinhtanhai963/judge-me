<script setup lang="ts">
import type { OrganizationListResponse } from '~/types/api'

useHead({ title: 'Các tổ chức' })

const route = useRoute()
const router = useRouter()
const api = useApi()
const { isLoggedIn } = useAuth()

const searchQuery = ref(String(route.query.search ?? ''))
const page = computed(() => Math.max(Number(route.query.page ?? 1) || 1, 1))
const PER_PAGE = 50

const { data, pending, error } = await useAsyncData(
  () => `organizations-${page.value}-${String(route.query.search ?? '')}`,
  () => api.get<OrganizationListResponse>('/organizations', {
    page: page.value,
    per_page: PER_PAGE,
    search: String(route.query.search ?? '') || undefined,
  }),
  { watch: [() => route.query] },
)

function handleSearch() {
  router.push({
    query: {
      ...route.query,
      search: searchQuery.value.trim() || undefined,
      page: 1,
    },
  })
}

function goPage(p: number) {
  router.push({ query: { ...route.query, page: p } })
}

const userOrgs = computed(() => data.value?.user_organizations ?? [])
const allOrgs = computed(() => data.value?.organizations ?? [])
</script>

<template>
  <div>
    <div class="tabs">
      <h2>Các tổ chức</h2>
      <ul>
        <li class="tab active">
          <span><i class="tab-icon fa fa-university"></i> Danh sách tổ chức</span>
        </li>
      </ul>
    </div>

    <div id="content-body" class="content-description">
      <div v-if="error" class="org-notice org-notice-error">
        {{ error.message }}
      </div>

      <template v-else>
        <template v-if="isLoggedIn && userOrgs.length">
          <h4>Tổ chức của bạn</h4>
          <div class="h-scrollable-table">
            <table class="organization-table table striped">
              <thead>
                <tr>
                  <th style="width: 55%">Tên tổ chức</th>
                  <th style="width: 15%">Điểm PP</th>
                  <th style="width: 15%">Thành viên</th>
                  <th style="width: 15%">Trạng thái</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="org in userOrgs" :key="`my-${org.id}`">
                  <td class="organization-name">
                    <NuxtLink :to="`/organization/${org.slug}`">{{ org.name }}</NuxtLink>
                  </td>
                  <td>{{ (org.performance_points ?? 0).toFixed(2) }}</td>
                  <td>{{ org.member_count ?? 0 }}</td>
                  <td>{{ org.is_open ? 'Tham gia tự do' : 'Cần duyệt' }}</td>
                </tr>
              </tbody>
            </table>
          </div>
          <br />
        </template>

        <div class="top-pagination-bar org-toolbar">
          <VPagination
            v-if="(data?.total ?? 0) > PER_PAGE"
            :page="page"
            :per-page="PER_PAGE"
            :total="data?.total ?? 0"
            @change="goPage"
          />
          <form id="search-form" class="org-search-form" @submit.prevent="handleSearch">
            <input
              v-model="searchQuery"
              type="text"
              placeholder="Tìm tổ chức..."
            />
            <button type="submit" class="button">Tìm</button>
          </form>
        </div>

        <h4>Tất cả tổ chức</h4>
        <div v-if="pending && !data">Đang tải...</div>
        <div v-else class="h-scrollable-table">
          <table class="organization-table table striped">
            <thead>
              <tr>
                <th style="width: 55%">Tên tổ chức</th>
                <th style="width: 15%">Điểm PP</th>
                <th style="width: 15%">Thành viên</th>
                <th style="width: 15%">Trạng thái</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="org in allOrgs" :key="org.id">
                <td class="organization-name">
                  <NuxtLink :to="`/organization/${org.slug}`">{{ org.name }}</NuxtLink>
                </td>
                <td>{{ (org.performance_points ?? 0).toFixed(2) }}</td>
                <td>{{ org.member_count ?? 0 }}</td>
                <td>{{ org.is_open ? 'Tham gia tự do' : 'Cần duyệt' }}</td>
              </tr>
              <tr v-if="!allOrgs.length">
                <td colspan="4" style="text-align: center; padding: 1.5em;">
                  Không có tổ chức nào phù hợp.
                </td>
              </tr>
            </tbody>
          </table>
        </div>

        <div v-if="(data?.total ?? 0) > PER_PAGE" class="bottom-pagination-bar">
          <VPagination
            :page="page"
            :per-page="PER_PAGE"
            :total="data?.total ?? 0"
            @change="goPage"
          />
        </div>
      </template>
    </div>
  </div>
</template>

<style>
.org-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 1em;
}

.org-search-form {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  margin-left: auto;
  max-width: 100%;
}

.org-search-form input {
  padding: 4px 8px;
  min-width: 0;
  max-width: 100%;
  box-sizing: border-box;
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
</style>
