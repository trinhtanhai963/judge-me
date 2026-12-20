<script setup lang="ts">
import type { ContestRankingResponse, RankingSolution } from '~/types/api'
import { ApiRequestError } from '~/composables/useApi'

interface RankingResponse extends ContestRankingResponse {}

const route = useRoute()
const router = useRouter()
const api = useApi()

const PER_PAGE = 50
const key = computed(() => String(route.params.key))
const page = computed(() => Math.max(1, Number(route.query.page) || 1))
const { user, fetchMe } = useAuth()
const isStaff = computed(() => Boolean(user.value?.is_staff))
const showUnfrozen = ref(false)

const { data: rankingData, error, refresh } = await useAsyncData(
  () => `contest-ranking-${key.value}-${page.value}`,
  () => api.get<RankingResponse>(`/contests/${key.value}/ranking`, {
    page: page.value,
    per_page: PER_PAGE,
    unfrozen: showUnfrozen.value ? '1' : undefined,
  }),
  { watch: [showUnfrozen, page] },
)

const total = computed(() => rankingData.value?.total ?? 0)
const perPage = computed(() => rankingData.value?.per_page ?? PER_PAGE)
const totalPages = computed(() => Math.max(1, Math.ceil(total.value / perPage.value)))

function goPage(next: number) {
  if (next < 1 || next > totalPages.value) return
  router.push({ query: { ...route.query, page: next === 1 ? undefined : String(next) } })
}

if (error.value) {
  const status = error.value instanceof ApiRequestError ? error.value.status : 500
  throw createError({
    statusCode: status,
    statusMessage: status === 404 ? 'Không tìm thấy kỳ thi' : error.value.message,
    fatal: true,
  })
}

const contest = computed(() => rankingData.value?.contest)
const problems = computed(() => rankingData.value?.problems ?? [])
const rankings = computed(() => rankingData.value?.rankings ?? [])
const isICPC = computed(() => contest.value?.format_name === 'icpc')
const isFrozen = computed(() => Boolean(rankingData.value?.is_frozen))

const hideFrozenBanner = ref(false)
onMounted(() => {
  try {
    hideFrozenBanner.value = localStorage.getItem(`hide-frozen-alert-${key.value}`) === '1'
  } catch {
    hideFrozenBanner.value = false
  }
})

function dismissFrozenBanner() {
  hideFrozenBanner.value = true
  try {
    localStorage.setItem(`hide-frozen-alert-${key.value}`, '1')
  } catch {}
}

const { inThisContest } = useContestState(key)
const isEnded = computed(() =>
  Boolean(contest.value && new Date(contest.value.end_time).getTime() < Date.now()),
)

const joining = ref(false)

async function contestAction(path: string) {
  joining.value = true
  try {
    await api.post(`/contests/${key.value}/${path}`)
    await fetchMe()
    await refresh()
  } finally {
    joining.value = false
  }
}

useHead(() => ({
  title: contest.value ? `${contest.value.name} - Bảng xếp hạng` : 'Bảng xếp hạng',
}))

const showOrgFilter = ref(false)
const selectedOrgs = ref<string[]>([])
const showFullInfo = ref(false)
const showVirtual = ref(true)

const availableOrgs = computed(() => {
  const set = new Set<string>()
  rankings.value.forEach((r) => {
    if (r.organization) set.add(r.organization)
  })
  return Array.from(set).sort()
})

const filteredRankings = computed(() => {
  return rankings.value.filter((r) => {
    if (!showVirtual.value && r.is_virtual) return false
    if (selectedOrgs.value.length && (!r.organization || !selectedOrgs.value.includes(r.organization))) return false
    return true
  })
})

function getScoreCellClass(sol?: RankingSolution) {
  if (!sol) return ''
  if (sol.is_frozen && (sol.pending ?? 0) > 0) return 'pending'
  if (sol.is_pretest) {
    if (sol.is_full) return 'pretest-full-score'
    if (sol.is_partial) return 'pretest-partial-score'
    return 'pretest-failed-score'
  }
  if (sol.is_first_solve) return 'first-solve'
  if (sol.is_full) return 'full-score'
  if (sol.is_partial) return 'partial-score'
  return 'failed-score'
}

function problemLabel(idx: number, shortName?: string | null) {
  if (shortName) return shortName
  let n = idx + 1
  let out = ''
  while (n > 0) {
    out = String.fromCharCode(((n - 1) % 26) + 65) + out
    n = Math.floor((n - 1) / 26)
  }
  return out
}

function formatDuration(seconds: number) {
  const s = Math.max(0, Math.round(seconds))
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${h}:${pad(m)}:${pad(s % 60)}`
}

function formatICPCSub(sol: RankingSolution) {
  const tries = sol.tries ?? 0
  if (sol.is_full) {
    return tries > 1 ? `+${tries - 1}` : '+'
  }
  if (tries > 0) return `-${tries}`
  return '0'
}

const totalAC = computed(() => {
  const counts: Record<string, number> = {}
  for (const p of problems.value) counts[p.problem_code] = 0
  for (const r of filteredRankings.value) {
    for (const p of problems.value) {
      if (r.solutions?.[p.problem_code]?.is_full) counts[p.problem_code]!++
    }
  }
  return counts
})

const exportingCSV = ref(false)

async function exportCSV() {
  if (!total.value && !rankings.value.length) return
  if (exportingCSV.value) return
  exportingCSV.value = true
  try {
    const pageLimit = 100
    const allEntries = []
    let p = 1
    let maxPages = 1
    while (p <= maxPages) {
      const resp = await api.get<RankingResponse>(`/contests/${key.value}/ranking`, {
        page: p,
        per_page: pageLimit,
        unfrozen: showUnfrozen.value ? '1' : undefined,
      })
      allEntries.push(...(resp.rankings ?? []))
      const count = resp.total ?? allEntries.length
      maxPages = Math.max(1, Math.ceil(count / pageLimit))
      if (!(resp.rankings?.length)) break
      p++
    }
    const filteredAll = allEntries.filter((r) => {
      if (!showVirtual.value && r.is_virtual) return false
      if (selectedOrgs.value.length && (!r.organization || !selectedOrgs.value.includes(r.organization))) return false
      return true
    })
    const headers = ['Rank', 'Username', 'Full Name', 'Organization', 'Score', ...problems.value.map(pr => pr.problem_code)]
    const rows = filteredAll.map(r => [
      r.rank,
      `"${r.username}"`,
      `"${(r.full_name || '').replaceAll('"', '""')}"`,
      `"${(r.organization || '').replaceAll('"', '""')}"`,
      r.score,
      ...problems.value.map(pr => r.solutions?.[pr.problem_code]?.points ?? 0),
    ])
    const csvContent = [headers.join(','), ...rows.map(row => row.join(','))].join('\n')
    const blob = new Blob(['\uFEFF' + csvContent], { type: 'text/csv;charset=utf-8;' })
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.setAttribute('href', url)
    link.setAttribute('download', `ranking_${key.value}.csv`)
    document.body.appendChild(link)
    link.click()
    document.body.removeChild(link)
    URL.revokeObjectURL(url)
  } finally {
    exportingCSV.value = false
  }
}

const { connected } = useJudgeStream(
  () => `/ws/contests/${contest.value?.id ?? 0}`,
  () => { refresh() },
  { debounceMs: 1000 },
)
</script>

<template>
  <div v-if="contest">
    <ContestTabs
      :title="`${contest.name} - Bảng xếp hạng`"
      :contest-key="key"
      active-tab="ranking"
      :in-contest="inThisContest"
      :ended="isEnded"
      :joining="joining"
      @join="contestAction('join')"
      @leave="contestAction('leave')"
      @virtual="contestAction('virtual')"
    />

    <div id="content-body">
      <div v-if="!connected" class="alert alert-warning" style="margin-bottom: 1em">
        Đã mất kết nối realtime — tải lại trang để cập nhật bảng xếp hạng.
      </div>

      <div v-if="isFrozen && !hideFrozenBanner" class="alert alert-info ranking-frozen-alert">
        <span>Bảng điểm đang được <b>đóng băng</b> trong những phút cuối của kỳ thi.</span>
        <a href="#" @click.prevent="dismissFrozenBanner">Ẩn thông báo</a>
      </div>

      <div style="display: flex; flex-wrap: wrap; align-items: center; gap: 0.5em; margin-bottom: 1.25em">
        <div id="org-dropdown-check-list" style="position: relative;">
          <button id="filter-by-organization-button" class="inline-button" @click="showOrgFilter = !showOrgFilter">
            <i class="tab-icon fa fa-filter"></i>
            <b>Lọc</b>
          </button>

          <div v-if="showOrgFilter" id="org-check-list-wrapper" style="display: block; position: absolute; z-index: 10;">
            <div>
              <button id="apply-organization-filter" class="inline-button filter-checklist-button" @click="showOrgFilter = false">Lưu</button>
              <button id="clear-organization-filter" class="inline-button filter-checklist-button" @click="selectedOrgs = []">Xóa</button>
            </div>
            <select id="org-check-list" multiple v-model="selectedOrgs" style="width: 200px; height: 100px;">
              <option v-for="org in availableOrgs" :key="org" :value="org">{{ org }}</option>
            </select>
          </div>
        </div>
        <span>
          <input id="show-personal-info-checkbox" type="checkbox" style="vertical-align: bottom" v-model="showFullInfo" />
          <label for="show-personal-info-checkbox" style="vertical-align: bottom"> Hiển thị tên thật / đơn vị</label>
        </span>
        <span>
          <input id="show-virtual-participations-checkbox" type="checkbox" style="vertical-align: bottom" v-model="showVirtual" />
          <label for="show-virtual-participations-checkbox" style="vertical-align: bottom"> Hiển thị thi ảo</label>
        </span>

        <template v-if="isStaff && contest.frozen_last_minutes">
          <button type="button" class="inline-button" @click="showUnfrozen = !showUnfrozen">
            {{ showUnfrozen ? 'Xem bảng đóng băng' : 'Xem bảng thật (Staff)' }}
          </button>
        </template>

        <a href="#" @click.prevent="exportCSV" style="margin-left: auto;">Tải dạng CSV</a>
      </div>

      <div id="ranking-container" class="h-scrollable-table" :class="{ icpc: isICPC }">
        <table id="ranking-table" class="users-table table striped">
          <thead>
            <tr>
              <th class="header rank">#</th>
              <th class="header username">Thí sinh</th>
              <th class="header points">{{ isICPC ? 'Giải / Phạt' : 'Điểm' }}</th>
              <th v-for="(p, idx) in problems" :key="p.problem_code" class="points header">
                <NuxtLink :to="`/problems/${p.problem_code}`" :title="p.problem_name">
                  {{ p.short_name || (isICPC ? problemLabel(idx) : p.problem_code) }}
                  <div v-if="!isICPC" class="point-denominator">{{ p.points }}</div>
                  <div class="problem-code" style="display: none">{{ p.problem_code }}</div>
                </NuxtLink>
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-if="!filteredRankings.length">
              <td :colspan="3 + problems.length" class="text-center">Chưa có bảng xếp hạng</td>
            </tr>
            <tr
              v-for="(r, index) in filteredRankings"
              :key="`${r.user_id}-${r.virtual ?? 0}`"
              :id="`user-${r.username}`"
              :class="{ disqualified: r.is_disqualified }"
            >
              <td class="rank">{{ r.rank || ((page - 1) * perPage + index + 1) }}</td>
              <td class="user-name">
                <div>
                  <div style="float: left">
                    <UserLink :username="r.username" :rating="r.rating" />
                    <sup
                      v-if="r.is_virtual"
                      class="virtual-participation"
                      title="Lượt thi ảo của thí sinh này"
                    >[{{ r.virtual || 1 }}]</sup>
                    <div v-if="showFullInfo && r.full_name" class="personal-info">
                      <span>{{ r.full_name }}</span>
                    </div>
                  </div>
                  <div style="float: right">
                    <div v-if="showFullInfo && r.organization" class="personal-info" style="text-align: right">
                      <span class="organization">{{ r.organization }}</span>
                    </div>
                  </div>
                </div>
              </td>
              <td class="user-points">
                <b>{{ r.score }}</b>
                <div v-if="isICPC" class="icpc-penalty">{{ Math.round(r.time_taken) }}</div>
                <div v-else-if="r.time_taken" class="solving-time">{{ formatDuration(r.time_taken) }}</div>
              </td>
              <td
                v-for="p in problems"
                :key="p.problem_code"
                :class="getScoreCellClass(r.solutions?.[p.problem_code])"
              >
                <template v-if="r.solutions && r.solutions[p.problem_code]">
                  <template v-if="r.solutions[p.problem_code]!.is_frozen && (r.solutions[p.problem_code]!.pending ?? 0) > 0">
                    <span class="pending-count">? ({{ r.solutions[p.problem_code]!.pending }})</span>
                  </template>
                  <template v-else-if="isICPC">
                    <NuxtLink
                      v-if="r.solutions[p.problem_code]!.submission_id"
                      :to="`/submissions/${r.solutions[p.problem_code]!.submission_id}`"
                    >
                      {{ formatICPCSub(r.solutions[p.problem_code]!) }}
                    </NuxtLink>
                    <span v-else>{{ formatICPCSub(r.solutions[p.problem_code]!) }}</span>
                    <div v-if="r.solutions[p.problem_code]!.is_full" class="icpc-time">
                      {{ Math.floor((r.solutions[p.problem_code]!.time || 0) / 60) }}
                    </div>
                  </template>
                  <template v-else>
                    <NuxtLink
                      v-if="r.solutions[p.problem_code]!.submission_id"
                      :to="`/submissions/${r.solutions[p.problem_code]!.submission_id}`"
                    >
                      {{ r.solutions[p.problem_code]!.points }}
                    </NuxtLink>
                    <span v-else>{{ r.solutions[p.problem_code]!.points }}</span>
                    <div v-if="r.solutions[p.problem_code]!.time" class="solving-time">
                      {{ formatDuration(r.solutions[p.problem_code]!.time) }}
                    </div>
                  </template>
                </template>
                <template v-else>&nbsp;</template>
              </td>
            </tr>

            <tr v-if="filteredRankings.length">
              <td colspan="3">Total AC</td>
              <td v-for="p in problems" :key="p.problem_code" class="total-ac">
                {{ totalAC[p.problem_code] ?? 0 }}
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <div v-if="totalPages > 1" class="bottom-pagination-bar">
        <ul class="pagination">
          <li v-if="page > 1"><a href="#" @click.prevent="goPage(page - 1)">«</a></li>
          <li v-else class="disabled-page"><span>«</span></li>
          <li class="disabled-page"><span>Trang {{ page }} / {{ totalPages }}</span></li>
          <li v-if="page < totalPages"><a href="#" @click.prevent="goPage(page + 1)">»</a></li>
          <li v-else class="disabled-page"><span>»</span></li>
        </ul>
      </div>

      <br />

      <table id="cell_legend" class="table" style="width: 14em; margin-left: 0">
        <thead>
          <tr>
            <th scope="col">Màu ô kết quả</th>
          </tr>
        </thead>
        <tbody>
          <tr class="first-solve"><td>Giải được đầu tiên</td></tr>
          <tr class="full-score"><td>Hoàn thành (Full score)</td></tr>
          <tr class="partial-score"><td>Một phần điểm</td></tr>
          <tr class="failed-score"><td>Đã thử, sai</td></tr>
          <tr class="pending"><td>Đang chờ / đóng băng</td></tr>
          <tr><td>Chưa thử</td></tr>
        </tbody>
      </table>
    </div>
  </div>
</template>

<style>
.ranking-frozen-alert {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  align-items: center;
  gap: 0.5em;
  margin-bottom: 1em;
}

.icpc-penalty,
.icpc-time,
.pending-count {
  font-size: 0.85em;
}
</style>
