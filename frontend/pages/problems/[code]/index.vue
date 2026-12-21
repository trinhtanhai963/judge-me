<script setup lang="ts">
import type { ProblemDetailResponse, SolvedResponse } from '~/types/api'
import { ApiRequestError } from '~/composables/useApi'
import { formatMemory } from '~/utils/submission'

// Port of vnoj/templates/problem/problem.html on top of common-content.html.
// Reuses VNOJ compiled selectors (.problem-title, #common-content,
// #content-right, .info-float, .problem-info-entry, .problem-tabs, .tab-content)
// while keeping mobile stacking full-width and unique tab IDs.
const route = useRoute()
const api = useApi()
const { isLoggedIn, user } = useAuth()
const { current } = useContestState()
const snapshot = useContestProblems()
const activeContest = computed(() => current.value && current.value.key === route.params.key ? current.value : null)
const contestProblem = computed(() => activeContest.value && snapshot.value?.id === activeContest.value.id
  ? snapshot.value.problems.find(p => p.problem_code === code.value) : undefined)
const { theme } = useTheme()

const code = computed(() => String(route.params.code))

const { data, error } = await useAsyncData(
  () => `problem-${code.value}`,
  () => api.get<ProblemDetailResponse>(`/problems/${code.value}`, { lang: 'vi' }),
)

if (error.value) {
  const status = error.value instanceof ApiRequestError ? error.value.status : 500
  throw createError({
    statusCode: status,
    statusMessage: status === 404 ? 'Không tìm thấy bài tập' : error.value.message,
    fatal: true,
  })
}

const { data: solvedData } = await useAsyncData(
  () => `solved-detail-${user.value?.username ?? 'anon'}`,
  () =>
    !activeContest.value && isLoggedIn.value && user.value
      ? api
          .get<SolvedResponse>(`/users/${user.value.username}/solved`)
          .catch(() => ({ solved: [], total_count: 0 }))
      : Promise.resolve({ solved: [], total_count: 0 }),
  { watch: [() => user.value?.username] },
)

const problem = computed(() => data.value?.problem)
const solved = computed(() => {
  if (activeContest.value) return !!contestProblem.value?.solved
  const id = problem.value?.id
  return id != null && (solvedData.value?.solved ?? []).includes(id)
})

const pdfHref = computed(() =>
  problem.value?.pdf_url || `/api/v1/problems/${encodeURIComponent(code.value)}/pdf`,
)

useHead(() => ({
  title: data.value?.name ?? code.value,
  meta: [
    {
      name: 'description',
      content: (data.value?.description ?? '').slice(0, 200).replace(/[#*`]/g, ''),
    },
  ],
}))

function formatTimeLimit(value: number | null | undefined): string {
  if (value == null || !Number.isFinite(value)) return '—'
  if (Number.isInteger(value)) return `${value.toFixed(1)}s`
  return `${value}s`
}

const timeLimits = computed(() =>
  (data.value?.language_limits ?? []).filter((l) => l.time_limit != null),
)
const memoryLimits = computed(() =>
  (data.value?.language_limits ?? []).filter((l) => l.memory_limit != null),
)

const allowedLanguageLabels = computed(() => {
  const seen = new Set<string>()
  const labels: string[] = []
  for (const lang of data.value?.allowed_languages ?? []) {
    const label = (lang.common_name || lang.name || '').trim()
    if (!label || seen.has(label)) continue
    seen.add(label)
    labels.push(label)
  }
  return labels
})

const typesLabel = computed(() => {
  const list = (data.value?.types ?? [])
    .map((t) => (t.full_name || t.name || '').trim())
    .filter(Boolean)
  return list.length ? list.join(', ') : 'Chưa phân loại'
})

const hasAdminLinks = computed(() => Boolean(data.value?.editable || user.value?.is_staff))

const typesOpen = ref(false)
const langsOpen = ref(true)

const activeTab = computed<'submit' | 'comments'>(() => {
  if (!isLoggedIn.value) return 'comments'
  return !activeContest.value && route.hash === '#comments' ? 'comments' : 'submit'
})
</script>

<template>
  <div v-if="data" class="problem-detail-page" :data-theme="theme">
    <div v-if="activeContest" class="alert alert-info">
      <NuxtLink :to="`/contests/${activeContest.key}`">{{ activeContest.name }}</NuxtLink>
      <template v-if="contestProblem?.short_name"> — Bài {{ contestProblem.short_name }}</template>
    </div>
    <div class="problem-title">
      <NuxtLink v-if="solved" :to="{ path: '/submissions', query: { problem: code, user: user?.username, contest: activeContest?.key } }" class="title-state-link">
        <i
          class="solved-problem-color title-state fa"
          :class="problem?.is_public ? 'fa-check-circle' : 'fa-lock'"
        ></i>
      </NuxtLink>
      <h2 class="problem-heading">{{ data.name }}</h2>
      <span class="spacer"></span>
      <a class="view-pdf" :href="pdfHref" target="_blank" rel="noopener">
        <span class="pdf-icon">
          <span class="fa fa-file-pdf-o pdf-icon-logo"></span>
          <span class="pdf-icon-bar"></span>
        </span>
        Xem dạng PDF
      </a>
    </div>
    <hr />

    <div id="content-body">
      <div id="common-content" class="problem-common-content">
        <div id="content-right" class="problem-sidebar">
          <div class="info-float">
            <NuxtLink
              :to="activeContest ? `/contests/${activeContest.key}/submit?problem=${code}` : `/problems/${code}/submit`"
              class="unselectable button full"
            >Gửi bài giải</NuxtLink>

            <hr class="sidebar-hr" />
            <div class="sidebar-links">
              <div v-if="isLoggedIn">
                <NuxtLink
                  :to="activeContest ? `/submissions?problem=${code}&user=${user?.username}&contest=${activeContest.key}` : `/submissions?problem=${code}&user=${user?.username}`"
                >Bài nộp của tôi</NuxtLink>
              </div>
              <div>
                <NuxtLink
                  :to="activeContest ? `/submissions?problem=${code}&contest=${activeContest.key}` : `/submissions?problem=${code}`"
                >Danh sách bài nộp</NuxtLink>
              </div>
              <div>
                <NuxtLink :to="activeContest ? `/contests/${activeContest.key}/ranking` : `/problems/${code}/rank`">Bài giải tốt nhất</NuxtLink>
              </div>
              <div v-if="!activeContest"><NuxtLink :to="`/problems/${code}/editorial`">Lời giải</NuxtLink></div>
            </div>

            <template v-if="hasAdminLinks">
              <hr class="sidebar-hr" />
              <div class="sidebar-links">
                <div v-if="data.editable"><NuxtLink :to="`/admin/problems/${code}`">Sửa đề bài</NuxtLink></div>
                <div v-if="data.editable"><NuxtLink :to="`/admin/problems/${code}/testdata`">Sửa đổi test</NuxtLink></div>
                <div v-if="user?.is_staff"><NuxtLink :to="`/admin/submissions?problem=${code}`">Quản lý bài nộp</NuxtLink></div>
              </div>
            </template>

            <hr class="sidebar-hr" />

            <div class="problem-info-entry">
              <i class="fa fa-check fa-fw"></i><span class="pi-name">Điểm:</span>
              <span class="pi-value">
                {{ (contestProblem?.points ?? problem?.points ?? 0).toFixed(2) }}<template v-if="problem?.partial && contestProblem?.partial !== false"> (từng phần)</template>
              </span>
            </div>

            <div class="problem-info-entry">
              <i class="fa fa-clock-o fa-fw"></i><span class="pi-name" title="Giới hạn thời gian">Thời gian:</span>
              <span class="pi-value">{{ formatTimeLimit(problem?.time_limit) }}</span>
            </div>
            <div v-if="timeLimits.length" class="problem-lang-limits">
              <div v-for="l in timeLimits" :key="`t${l.id}`" class="lang-limit">
                <span class="lang-name">{{ l.language_name }}</span>
                <span class="lang-tl">{{ formatTimeLimit(l.time_limit) }}</span>
              </div>
            </div>

            <div class="problem-info-entry">
              <i class="fa fa-server fa-fw"></i><span class="pi-name" title="Giới hạn bộ nhớ">Bộ nhớ:</span>
              <span class="pi-value">{{ formatMemory(problem?.memory_limit ?? null) }}</span>
            </div>
            <div v-if="memoryLimits.length" class="problem-lang-limits">
              <div v-for="l in memoryLimits" :key="`m${l.id}`" class="lang-limit">
                <span class="lang-name">{{ l.language_name }}</span>
                <span class="lang-ml">{{ formatMemory(l.memory_limit) }}</span>
              </div>
            </div>

            <hr class="sidebar-hr" />

            <div v-if="data.authors.length" class="problem-info-entry">
              <i class="fa fa-pencil-square-o fa-fw"></i><span class="pi-name">Tác giả:</span>
              <div class="pi-value authors-value">
                <template v-for="(a, i) in data.authors" :key="a.id">
                  <UserLink :username="a.username" :display-name="a.display_name" /><span v-if="i < data.authors.length - 1">, </span>
                </template>
              </div>
            </div>

            <div v-if="problem?.source" class="problem-info-entry">
              <i class="fa fa-book fa-fw"></i><span class="pi-name">Nguồn bài:</span>
              <div class="pi-value authors-value">{{ problem.source }}</div>
            </div>

            <div v-if="!activeContest" id="problem-types" class="problem-toggle-group">
              <button
                type="button"
                class="toggle unselectable problem-toggle-btn"
                :class="typesOpen ? 'open' : 'closed'"
                :aria-expanded="typesOpen"
                aria-controls="problem-types-list"
                @click="typesOpen = !typesOpen"
              >
                <i class="fa fa-chevron-right fa-fw"></i>Dạng bài
              </button>
              <div v-show="typesOpen" id="problem-types-list" class="toggled">
                {{ typesLabel }}
              </div>
            </div>

            <div v-if="allowedLanguageLabels.length" id="allowed-langs" class="problem-toggle-group">
              <button
                type="button"
                class="toggle unselectable problem-toggle-btn"
                :class="langsOpen ? 'open' : 'closed'"
                :aria-expanded="langsOpen"
                aria-controls="allowed-langs-list"
                @click="langsOpen = !langsOpen"
              >
                <i class="fa fa-chevron-right fa-fw"></i>Ngôn ngữ cho phép
              </button>
              <div v-show="langsOpen" id="allowed-langs-list" class="toggled">
                {{ allowedLanguageLabels.join(', ') }}
              </div>
            </div>
          </div>
        </div>

        <div id="content-left" class="split-common-content problem-main">
          <div class="content-description screen problem-statement">
            <MarkdownStatement :source="data.description ?? ''" :full-markup="Boolean(problem?.is_full_markup)" />
            <hr />
            <div class="problem-clarify-row">
              <NuxtLink :to="`/tickets?problem=${encodeURIComponent(code)}`" class="button clarify">
                Báo lỗi đề bài
              </NuxtLink>
            </div>
          </div>

          <div class="problem-tabs">
            <ul>
              <li v-if="isLoggedIn">
                <NuxtLink
                  :to="{ hash: '#submit' }"
                  :class="{ active: activeTab === 'submit' }"
                >
                  Nộp bài
                </NuxtLink>
              </li>
              <li v-if="!activeContest">
                <NuxtLink
                  :to="{ hash: '#comments' }"
                  :class="{ active: activeTab === 'comments' }"
                >
                  Bình luận
                </NuxtLink>
              </li>
            </ul>
          </div>

          <div
            v-if="isLoggedIn"
            id="tab-submit"
            class="tab-content"
            :class="{ active: activeTab === 'submit' }"
          >
            <ProblemSubmitForm :key="code" :problem="data" :contest-key="String(route.params.key ?? '')" />
          </div>

          <div
            v-if="!activeContest"
            id="tab-comments"
            class="tab-content"
            :class="{ active: activeTab === 'comments' }"
          >
            <CommentSection v-if="problem" :page="`p:${problem.code}`" />
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.problem-detail-page {
  --pd-text: #222222;
}

.problem-detail-page[data-theme='dark'] {
  --pd-text: #f0f0f0;
}

.problem-title {
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.problem-heading {
  display: inline-block;
  margin: 0;
}

.title-state {
  font-size: 2em;
  width: 1.1em;
  display: inline-block;
  line-height: 1;
}

.view-pdf {
  white-space: nowrap;
  flex-shrink: 0;
}

.info-float a {
  vertical-align: middle;
}

.sidebar-hr {
  margin: 0.65em 0;
}

.sidebar-links {
  display: grid;
  gap: 0.25em;
}

.problem-info-entry {
  display: grid;
  grid-template-columns: 1.25em max-content minmax(0, 1fr);
  column-gap: 0.25em;
  align-items: baseline;
  padding-top: 0.5em;
}

.problem-info-entry > .pi-name {
  white-space: nowrap;
}

.problem-info-entry > .pi-name::after {
  content: none;
}

.problem-info-entry > .pi-value {
  min-width: 0;
  text-align: left;
  overflow-wrap: anywhere;
}

.problem-info-entry > .authors-value {
  grid-column: 2 / -1;
  margin-left: 0;
  text-align: left;
}

.lang-limit {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  column-gap: 0.25em;
  align-items: baseline;
  margin-left: 1.5em;
}

.lang-limit > .lang-name {
  min-width: 0;
  overflow-wrap: anywhere;
}

.lang-limit > .lang-tl,
.lang-limit > .lang-ml {
  white-space: nowrap;
  text-align: left;
}

.problem-toggle-group {
  padding-top: 0.85em;
}

/* Override global style.css button gradient/white-text rule cleanly */
.problem-toggle-btn {
  display: flex;
  align-items: center;
  gap: 2px;
  width: 100%;
  border: 0;
  padding: 2px 0;
  background: transparent !important;
  background-image: none !important;
  color: var(--pd-text) !important;
  font: inherit;
  font-weight: 600;
  text-align: left;
  cursor: pointer;
}

.problem-toggle-btn .fa {
  transition: transform 0.15s ease;
}

.problem-toggle-btn.open .fa {
  transform: rotate(90deg);
}

.problem-toggle-btn:focus-visible {
  outline: 2px solid #4db7fe;
  outline-offset: 2px;
}

.problem-main {
  min-width: 0;
}

.problem-statement {
  min-width: 0;
  max-width: 100%;
  overflow-x: auto;
}

.problem-statement :deep(img) {
  max-width: 100%;
  height: auto;
}

.problem-statement :deep(pre),
.problem-statement :deep(table) {
  max-width: 100%;
  overflow-x: auto;
}

.problem-statement :deep(pre) {
  display: block;
}

.problem-clarify-row {
  display: flex;
  justify-content: flex-end;
  margin-top: 0.6em;
}

.problem-clarify-row .clarify {
  float: none !important;
  display: inline-block;
  width: auto;
  margin: 0;
}

.problem-tabs {
  margin-top: 1.25em;
}

.problem-tabs ul {
  flex-wrap: wrap;
}

.tab-content {
  padding: 16px 0;
}

@media (min-width: 700px) {
  .problem-sidebar {
    max-width: 12.5em;
    min-width: 12.5em;
  }
}

@media (max-width: 699px) {
  .problem-common-content {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }

  .problem-sidebar {
    width: 100%;
    max-width: none;
    min-width: 0;
    padding: 0;
    box-sizing: border-box;
  }

  .problem-sidebar .info-float {
    width: 100% !important;
    max-width: none;
    position: static !important;
    padding: 10px 12px;
    border: 1px solid rgba(128, 128, 128, 0.3);
    border-radius: 4px;
    box-sizing: border-box;
  }

  .problem-main {
    width: 100% !important;
  }

  .problem-clarify-row {
    justify-content: flex-start;
  }

  .problem-tabs a {
    padding: 9px 14px;
  }
}
</style>
