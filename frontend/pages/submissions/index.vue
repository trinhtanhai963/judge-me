<script setup lang="ts">
import type { LanguagesResponse, SubmissionListResponse } from '~/types/api'

// Port of vnoj/templates/submission/list.html. The layout is the same
// #common-content split as the problem list, plus the .ws-closed banner that
// the original shows when the realtime connection drops.
useHead({ title: 'Danh sách bài nộp' })

const route = useRoute()
const router = useRouter()
const api = useApi()
const { isLoggedIn, user } = useAuth()

const PER_PAGE = 20

/** Verdicts offered in the filter, in the order the original lists them. */
const ALL_STATUSES: [string, string][] = [
  ['AC', 'Accepted'],
  ['WA', 'Wrong Answer'],
  ['TLE', 'Time Limit Exceeded'],
  ['MLE', 'Memory Limit Exceeded'],
  ['OLE', 'Output Limit Exceeded'],
  ['IR', 'Invalid Return'],
  ['RTE', 'Runtime Error'],
  ['CE', 'Compile Error'],
  ['IE', 'Internal Error'],
  ['AB', 'Aborted'],
]

const filters = computed(() => ({
  user: String(route.query.user ?? '') || undefined,
  problem: String(route.query.problem ?? '') || undefined,
  language: String(route.query.language ?? '') || undefined,
  result: String(route.query.result ?? '') || undefined,
  // Contest tabs link here as ?contest=<key>; the API accepts the key as well
  // as contest_id.
  contest: String(route.query.contest ?? '') || undefined,
  before: route.query.before ? Number(route.query.before) : undefined,
}))

const contestKey = computed(() => String(route.query.contest ?? ''))

const selectedStatus = ref(String(route.query.result ?? ''))
const selectedLanguage = ref(String(route.query.language ?? ''))

const { data: langData } = await useAsyncData('languages', () =>
  api.get<LanguagesResponse>('/languages').catch(() => ({ languages: [] })),
)

const { data, refresh, error } = await useAsyncData(
  () => `submissions-${JSON.stringify(route.query)}`,
  () => api.get<SubmissionListResponse>('/submissions', { per_page: PER_PAGE, ...filters.value }),
  { watch: [() => route.query] },
)

// The bridge only sends {type, submission_id}, so any event just invalidates
// the list and the REST call stays the source of truth. Coalesce bursts and
// keep at most one refresh in flight plus one trailing refresh.
let refreshing = false
let queuedRefresh = false
async function refreshList() {
  if (refreshing) {
    queuedRefresh = true
    return
  }
  refreshing = true
  try {
    await refresh()
  } finally {
    refreshing = false
    if (queuedRefresh) {
      queuedRefresh = false
      void refreshList()
    }
  }
}

const { connected } = useJudgeStream('/ws/submissions', () => { void refreshList() }, {
  batchTerminal: true,
  debounceMs: 500,
})

function submitFilters() {
  router.push({
    query: {
      ...route.query,
      result: selectedStatus.value || undefined,
      language: selectedLanguage.value || undefined,
      before: undefined,
    },
  })
}

/** Keyset paging: the backend rejects deep `page` offsets. */
function older() {
  if (data.value?.next_cursor) {
    router.push({ query: { ...route.query, before: data.value.next_cursor } })
  }
}

function newest() {
  router.push({ query: { ...route.query, before: undefined } })
}

const tabs = computed(() => {
  const query = { contest: filters.value.contest, problem: filters.value.problem }
  const t = [{ name: 'all_submissions_list', icon: 'fa-list', text: 'Tất cả', to: router.resolve({ path: '/submissions', query }).href }]
  if (isLoggedIn.value && user.value) {
    t.push({
      name: 'my_submissions_tab',
      icon: 'fa-user',
      text: 'Bài nộp của tôi',
      to: router.resolve({ path: '/submissions', query: { ...query, user: user.value.username } }).href,
    })
  }
  return t
})

const activeTab = computed(() =>
  filters.value.user && filters.value.user === user.value?.username
    ? 'my_submissions_tab'
    : 'all_submissions_list',
)

/** show_problem upstream: hidden when the list is scoped to one problem. */
const showProblem = computed(() => !filters.value.problem)
</script>

<template>
  <div>
    <PageTabs title="Danh sách bài nộp" :tabs="tabs" :active="activeTab" />

    <div id="content-body">
      <div id="common-content">
        <div id="content-right" class="submission">
          <div class="info-float">
            <div class="sidebox">
              <h3>Lọc các bài nộp <i class="fa fa-search"></i></h3>
              <div class="sidebox-content">
                <form id="filter-form" name="form" @submit.prevent="submitFilters">
                  <div class="filter-form-group">
                    <label for="status"><i>Trạng thái</i></label>
                    <select id="status" v-model="selectedStatus" name="status">
                      <option value="">Tất cả</option>
                      <option disabled>---</option>
                      <option v-for="[id, name] in ALL_STATUSES" :key="id" :value="id">{{ name }}</option>
                    </select>
                  </div>
                  <div class="filter-form-group">
                    <label for="language"><i>Ngôn ngữ</i></label>
                    <select id="language" v-model="selectedLanguage" name="language">
                      <option value="">Tất cả</option>
                      <option disabled>---</option>
                      <option v-for="l in langData?.languages ?? []" :key="l.id" :value="l.key">
                        {{ l.name }}
                      </option>
                    </select>
                  </div>
                  <div class="form-submit-group">
                    <a id="go" class="button" href="#" @click.prevent="submitFilters">Tìm</a>
                  </div>
                </form>
              </div>
            </div>
          </div>
        </div>

        <div id="content-left" class="submission">
          <div v-if="contestKey" class="alert alert-info" style="margin-bottom: 0.75em">
            Chỉ hiện bài nộp trong kỳ thi
            <NuxtLink :to="`/contests/${contestKey}`">{{ contestKey }}</NuxtLink>.
            <NuxtLink v-if="!filters.problem || user?.current_contest?.key !== contestKey" :to="{ query: { ...route.query, contest: undefined, before: undefined } }">
              Xem tất cả bài nộp
            </NuxtLink>
          </div>

          <div v-if="!connected" class="ws-closed">
            <a href="javascript:void(0)" @click="refresh()">
              Bạn đã bị ngắt kết nối. Tải lại trang để hiển thị thông tin cập nhật mới nhất.
            </a>
          </div>

          <div id="submissions-table">
            <div v-if="error" class="alert alert-warning">{{ error.message }}</div>
            <div v-else-if="!(data?.submissions?.length)" class="submissions-empty">
              Chưa có bài nộp nào.
            </div>
            <template v-else>
              <SubmissionRow
                v-for="s in data?.submissions ?? []"
                :key="s.id"
                :submission="s"
                :show-problem="showProblem"
                :can-view="s.can_view"
              />
            </template>
          </div>

          <div v-if="filters.before || data?.next_cursor" class="bottom-pagination-bar">
            <ul class="pagination">
              <li v-if="filters.before"><a href="#" @click.prevent="newest()">«</a></li>
              <li v-else class="disabled-page"><span>«</span></li>
              <li v-if="data?.next_cursor"><a href="#" @click.prevent="older()">»</a></li>
              <li v-else class="disabled-page"><span>»</span></li>
            </ul>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.submissions-empty {
  padding: 24px 12px;
  text-align: center;
  color: #808080;
}
</style>
