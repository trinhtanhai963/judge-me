<script setup lang="ts">
import type { ProblemGroupsResponse, ProblemListResponse, ProblemTypesResponse, SolvedResponse } from '~/types/api'

// Port of vnoj/templates/problem/list.html + problem/search-form.html.
// Layout comes from problem.scss: #common-content splits into #content-left
// (the table) and #content-right (the sticky .info-float sidebar), so the ids
// and the order of those two divs matter.
//
// Labels are the msgstr values from vnoj/locale/vi/LC_MESSAGES/django.po.
useHead({ title: 'Danh sách bài' })

const route = useRoute()
const router = useRouter()
const api = useApi()
const { isLoggedIn, user } = useAuth()
const { theme } = useTheme()

const PER_PAGE = 50

const page = computed(() => Number(route.query.page ?? 1) || 1)
const showTypes = computed(() => route.query.show_types === '1')
const hideSolved = computed(() => route.query.hide_solved === '1')

// Form state is local until submitted, matching the original's GET form: the
// sidebar only takes effect on "Tìm", not on every keystroke.
const search = ref(String(route.query.search ?? ''))
const category = ref(String(route.query.category ?? ''))
const selectedType = ref(String(route.query.type ?? '').split(',')[0] ?? '')

const [{ data: groupData }, { data: typeData }] = await Promise.all([
  useAsyncData('problem-groups', () => api.get<ProblemGroupsResponse>('/problem-groups')),
  useAsyncData('problem-types', () => api.get<ProblemTypesResponse>('/problem-types')),
])

// ListVisibleProblemsRow carries group_id but no group name, so the label is
// resolved client-side from /problem-groups.
const groupNames = computed(() => {
  const m = new Map<number, string>()
  for (const g of groupData.value?.groups ?? []) m.set(g.id, g.full_name || g.name)
  return m
})

const { data, error } = await useAsyncData(
  () => `problems-${JSON.stringify(route.query)}`,
  () =>
    api.get<ProblemListResponse>('/problems', {
      page: page.value,
      per_page: PER_PAGE,
      search: String(route.query.search ?? '') || undefined,
      group_id: route.query.category ? Number(route.query.category) : undefined,
      type_id: selectedType.value ? Number(selectedType.value) : undefined,
      hide_solved: hideSolved.value ? '1' : undefined,
    }),
  { watch: [() => route.query] },
)

// Solved/attempted markers need the viewer's solved set. /users/:name/solved
// returns problem ids, which is what the table compares against.
const { data: solvedData } = await useAsyncData(
  () => `solved-${user.value?.username ?? 'anon'}`,
  () =>
    isLoggedIn.value && user.value
      ? api
          .get<SolvedResponse>(`/users/${user.value.username}/solved`)
          .catch(() => ({ solved: [], total_count: 0 }))
      : Promise.resolve({ solved: [], total_count: 0 }),
  { watch: [() => user.value?.username] },
)

const solvedIds = computed(() => new Set(solvedData.value?.solved ?? []))

const problems = computed(() => data.value?.problems ?? [])

function submitFilters(extra: Record<string, string | undefined> = {}) {
  router.push({
    query: {
      ...route.query,
      page: undefined,
      search: search.value || undefined,
      category: category.value || undefined,
      type: selectedType.value || undefined,
      ...extra,
    },
  })
}

function toggleFlag(name: 'hide_solved' | 'show_types' | 'has_public_editorial') {
  submitFilters({ [name]: route.query[name] === '1' ? undefined : '1' })
}

function goPage(p: number) {
  router.push({ query: { ...route.query, page: p === 1 ? undefined : p } })
}

/** The original opens a server-picked random problem; this picks from the page. */
function goRandom() {
  const rows = problems.value
  if (!rows.length) return
  const pick = rows[Math.floor(Math.random() * rows.length)]
  if (pick) router.push(`/problems/${pick.code}`)
}

const tabs = computed(() => {
  const t = [{ name: 'list', icon: 'fa-list', text: 'Danh sách', to: '/problems' }]
  if (user.value?.is_staff) {
    t.unshift({ name: 'create', icon: 'fa-plus', text: 'Tạo bài mới', to: '/admin/problems/create' })
  }
  return t
})

const tableColspan = computed(() => 6 + (isLoggedIn.value ? 1 : 0) + (showTypes.value ? 1 : 0))

function pct(v: number | null) {
  return `${(v ?? 0).toFixed(1)}%`
}
</script>

<template>
  <div class="problems-page" :data-theme="theme">
    <PageTabs title="Danh sách bài" :tabs="tabs" active="list" />

    <div id="content-body">
      <div v-if="(data?.total ?? 0) > PER_PAGE" class="top-pagination-bar">
        <UiVPagination :page="page" :per-page="PER_PAGE" :total="data?.total ?? 0" @change="goPage" />
      </div>

      <div id="common-content">
        <div id="content-right" class="problems">
          <div class="info-float">
            <div class="sidebox">
              <h3>Tìm kiếm bài tập <i class="fa fa-search"></i></h3>
              <div class="sidebox-content">
                <form id="filter-form" name="form" @submit.prevent="submitFilters()">
                  <div>
                    <input id="search" v-model="search" type="text" name="search" placeholder="Tìm bài..." />
                  </div>
                  <div v-if="isLoggedIn">
                    <input
                      id="hide_solved"
                      type="checkbox"
                      name="hide_solved"
                      value="1"
                      :checked="hideSolved"
                      @change="toggleFlag('hide_solved')"
                    />
                    <label for="hide_solved">Ẩn các bài đã AC</label>
                  </div>
                  <div>
                    <input
                      id="show_types"
                      type="checkbox"
                      name="show_types"
                      value="1"
                      :checked="showTypes"
                      @change="toggleFlag('show_types')"
                    />
                    <label for="show_types">Hiện dạng bài</label>
                  </div>
                  <div class="filter-form-group">
                    <label for="category"><i>Nhóm</i></label>
                    <select id="category" v-model="category" name="category" @change="submitFilters()">
                      <option value="">Tất cả</option>
                      <option disabled>---</option>
                      <option v-for="g in groupData?.groups ?? []" :key="g.id" :value="String(g.id)">
                        {{ g.full_name || g.name }}
                      </option>
                    </select>
                  </div>
                  <div class="filter-form-group">
                    <label for="types"><i>Dạng bài</i></label>
                    <select id="types" v-model="selectedType" name="type" @change="submitFilters()">
                      <option value="">Tất cả</option>
                      <option disabled>---</option>
                      <option v-for="t in typeData?.types ?? []" :key="t.id" :value="String(t.id)">
                        {{ t.full_name || t.name }}
                      </option>
                    </select>
                  </div>
                  <div class="form-submit-group">
                    <a id="go" class="button" href="#" @click.prevent="submitFilters()">Tìm</a>
                    <a id="random" class="button" href="#" @click.prevent="goRandom">Ngẫu nhiên</a>
                  </div>
                </form>
              </div>
            </div>
          </div>
        </div>

        <div id="content-left" class="problems h-scrollable-table">
          <div v-if="error" class="alert alert-warning">{{ error.message }}</div>
          <table v-else id="problem-table" class="table striped">
            <thead>
              <tr>
                <th v-if="isLoggedIn" class="solved"><i class="fa fa-check"></i></th>
                <th class="problem-code">ID</th>
                <th class="problem-name">Bài</th>
                <th class="category">Nhóm</th>
                <th v-if="showTypes" class="types">Dạng</th>
                <th class="points">Điểm</th>
                <th class="ac-rate">% AC</th>
                <th class="users"># AC</th>
              </tr>
            </thead>
            <tbody>
              <tr v-if="!problems.length">
                <td :colspan="tableColspan" class="problems-empty">Không có bài tập nào.</td>
              </tr>
              <tr v-for="problem in problems" v-else :key="problem.id">
                <td v-if="isLoggedIn" class="solved" :solved="solvedIds.has(problem.id) ? 1 : -1">
                  <NuxtLink v-if="solvedIds.has(problem.id)" :to="`/submissions?problem=${problem.code}&user=${user?.username}`">
                    <i class="solved-problem-color fa" :class="problem.is_public ? 'fa-check-circle' : 'fa-lock'"></i>
                  </NuxtLink>
                  <i v-else class="unsolved-problem-color fa" :class="{ 'fa-lock': !problem.is_public }"></i>
                </td>
                <td class="problem-code">
                  <NuxtLink :to="`/problems/${problem.code}`">{{ problem.code }}</NuxtLink>
                </td>
                <td class="problem-name">
                  <NuxtLink :to="`/problems/${problem.code}`">{{ problem.name }}</NuxtLink>
                </td>
                <td class="category">{{ problem.group_id ? groupNames.get(problem.group_id) : '' }}</td>
                <td v-if="showTypes" class="types">{{ (data?.problem_types?.[problem.id] ?? []).join(', ') }}</td>
                <td class="p">{{ problem.points.toFixed(2) }}</td>
                <td class="ac-rate">{{ pct(problem.ac_rate) }}</td>
                <td class="users">
                  <NuxtLink :to="`/submissions?problem=${problem.code}&result=AC`">{{ problem.user_count ?? 0 }}</NuxtLink>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <div v-if="(data?.total ?? 0) > PER_PAGE" class="bottom-pagination-bar">
        <UiVPagination :page="page" :per-page="PER_PAGE" :total="data?.total ?? 0" @change="goPage" />
      </div>
    </div>
  </div>
</template>

<style scoped>
#category,
#types {
  visibility: visible !important;
}

#content-left.problems {
  min-width: 0;
}

#problem-table .problem-code {
  white-space: nowrap;
}

#filter-form input[type="checkbox"] {
  margin-right: 6px;
  vertical-align: middle;
}

.problems-page[data-theme='dark'] :deep(#problem-table th),
.problems-page[data-theme='dark'] :deep(.sidebox h3) {
  background-color: #2b2b2b;
  color: #e5e5e5;
}

.problems-page[data-theme='dark'] :deep(.sidebox h3 .fa) {
  color: #e5e5e5;
}

.problems-empty {
  padding: 24px 12px;
  text-align: center;
  color: #808080;
}
</style>
