<script setup lang="ts">
import type { ProblemDetailResponse, SolvedResponse } from '~/types/api'
import { ApiRequestError } from '~/composables/useApi'
import { formatMemory } from '~/utils/submission'

// Port of vnoj/templates/problem/problem.html on top of common-content.html.
// The shell (#common-content > #content-right/.info-float + #content-left)
// comes from common-content.html:59-75, and problem.scss styles the sidebar
// entries by class (.problem-info-entry, .pi-name, .pi-value).
const route = useRoute()
const api = useApi()
const { isLoggedIn, user } = useAuth()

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
    isLoggedIn.value && user.value
      ? api
          .get<SolvedResponse>(`/users/${user.value.username}/solved`)
          .catch(() => ({ solved: [], total_count: 0 }))
      : Promise.resolve({ solved: [], total_count: 0 }),
  { watch: [() => user.value?.username] },
)

const problem = computed(() => data.value?.problem)
const solved = computed(() => {
  const id = problem.value?.id
  return id != null && (solvedData.value?.solved ?? []).includes(id)
})

useHead(() => ({
  title: data.value?.name ?? code.value,
  meta: [
    {
      name: 'description',
      content: (data.value?.description ?? '').slice(0, 200).replace(/[#*`]/g, ''),
    },
  ],
}))

/** The sidebar shows per-language overrides under the global limit. */
const timeLimits = computed(() =>
  (data.value?.language_limits ?? []).filter((l) => l.time_limit != null),
)
const memoryLimits = computed(() =>
  (data.value?.language_limits ?? []).filter((l) => l.memory_limit != null),
)

const typesOpen = ref(false)
const langsOpen = ref(true)
</script>

<template>
  <div v-if="data">
    <div class="problem-title">
      <NuxtLink v-if="solved" :to="`/submissions?problem=${code}&user=${user?.username}`">
        <i
          class="solved-problem-color title-state fa"
          :class="problem?.is_public ? 'fa-check-circle' : 'fa-lock'"
        ></i>
      </NuxtLink>
      <h2 style="display: inline-block">{{ data.name }}</h2>
      <span class="spacer"></span>
      <a v-if="problem?.pdf_url" class="view-pdf" :href="problem.pdf_url" target="_blank" rel="noopener">
        <span class="pdf-icon">
          <span class="fa fa-file-pdf-o pdf-icon-logo"></span>
          <span class="pdf-icon-bar"></span>
        </span>
        Xem dạng PDF
      </a>
    </div>
    <hr />

    <div class="problem-tabs" style="display: flex; gap: 0.75em; align-items: center; margin-bottom: 0.75em; flex-wrap: wrap">
      <NuxtLink :to="`/problems/${code}`" class="inline-button" style="font-weight: 700">Đề bài</NuxtLink>
      <NuxtLink :to="`/problems/${code}/editorial`" class="inline-button">Lời giải</NuxtLink>
      <NuxtLink :to="`/problems/${code}/rank`" class="inline-button">Bảng xếp hạng</NuxtLink>
      <a :href="`/api/v1/problems/${code}/pdf`" class="inline-button" target="_blank" rel="noopener">Tải PDF</a>
    </div>

    <div id="content-body">
      <div id="common-content">
        <div id="content-right">
          <div class="info-float">
            <NuxtLink :to="`/problems/${code}/submit`" class="unselectable button full">Gửi bài giải</NuxtLink>

            <hr style="padding-bottom: 0.3em" />
            <div v-if="isLoggedIn">
              <NuxtLink :to="`/submissions?problem=${code}&user=${user?.username}`">Bài nộp của tôi</NuxtLink>
            </div>
            <div><NuxtLink :to="`/submissions?problem=${code}`">Danh sách bài nộp</NuxtLink></div>

            <template v-if="data.editable">
              <hr />
              <div><NuxtLink :to="`/admin/problems/${code}`">Sửa đề bài</NuxtLink></div>
              <div><NuxtLink :to="`/admin/problems/${code}/testdata`">Sửa đổi test</NuxtLink></div>
            </template>

            <hr style="padding-top: 0.3em" />

            <div class="problem-info-entry">
              <i class="fa fa-check fa-fw"></i><span class="pi-name">Điểm:</span>
              <span class="pi-value">
                {{ (problem?.points ?? 0).toFixed(2) }}<template v-if="problem?.partial"> (OI)</template>
              </span>
            </div>

            <div class="problem-info-entry">
              <i class="fa fa-clock-o fa-fw"></i><span class="pi-name">Giới hạn thời gian:</span>
              <span class="pi-value">{{ problem?.time_limit }}s</span>
            </div>
            <div v-if="timeLimits.length" class="problem-lang-limits">
              <div v-for="l in timeLimits" :key="`t${l.id}`" class="lang-limit">
                <span class="lang-name">{{ l.language_name }}</span>
                <span class="lang-tl">{{ l.time_limit }}s</span>
              </div>
            </div>

            <div class="problem-info-entry">
              <i class="fa fa-server fa-fw"></i><span class="pi-name">Giới hạn bộ nhớ:</span>
              <span class="pi-value">{{ formatMemory(problem?.memory_limit ?? null) }}</span>
            </div>
            <div v-if="memoryLimits.length" class="problem-lang-limits">
              <div v-for="l in memoryLimits" :key="`m${l.id}`" class="lang-limit">
                <span class="lang-name">{{ l.language_name }}</span>
                <span class="lang-ml">{{ formatMemory(l.memory_limit) }}</span>
              </div>
            </div>

            <div class="problem-info-entry">
              <i class="fa fa-keyboard-o fa-fw"></i><span class="pi-name">Input:</span>
              <span class="pi-value">stdin</span>
            </div>
            <div class="problem-info-entry">
              <i class="fa fa-print fa-fw"></i><span class="pi-name">Output:</span>
              <span class="pi-value">stdout</span>
            </div>

            <hr style="padding-top: 0.7em" />

            <div v-if="data.authors.length" class="problem-info-entry">
              <i class="fa fa-pencil-square-o fa-fw"></i><span class="pi-name">Tác giả:</span>
              <div class="pi-value authors-value">
                <template v-for="(a, i) in data.authors" :key="a.id">
                  <UserLink :username="a.username" :display-name="a.display_name" /><span v-if="i < data.authors.length - 1">, </span>
                </template>
              </div>
            </div>

            <div v-if="problem?.source" class="problem-info-entry">
              <i class="fa fa-pencil-square-o fa-fw"></i><span class="pi-name">Nguồn bài:</span>
              <div class="pi-value authors-value">{{ problem.source }}</div>
            </div>

            <div v-if="data.types.length" id="problem-types">
              <div class="toggle unselectable" :class="typesOpen ? 'open' : 'closed'" @click="typesOpen = !typesOpen">
                <i class="fa fa-chevron-right fa-fw"></i>Dạng bài
              </div>
              <div v-show="typesOpen" class="toggled">
                {{ data.types.map((t) => t.full_name || t.name).join(', ') }}
              </div>
            </div>

            <div v-if="data.allowed_languages.length" id="allowed-langs">
              <div class="toggle unselectable" :class="langsOpen ? 'open' : 'closed'" @click="langsOpen = !langsOpen">
                <i class="fa fa-chevron-right fa-fw"></i>Ngôn ngữ cho phép
              </div>
              <div v-show="langsOpen" class="toggled">
                {{ data.allowed_languages.map((l) => l.common_name || l.name).join(', ') }}
              </div>
            </div>
          </div>
        </div>

        <div id="content-left" class="split-common-content">
          <div class="content-description screen">
            <MarkdownStatement :source="data.description ?? ''" :full-markup="Boolean(problem?.is_full_markup)" />
            <hr />
          </div>
          <CommentSection v-if="problem" :page="`p:${problem.code}`" />
        </div>
      </div>
    </div>
  </div>
</template>

<!-- Page-scoped rules from the {% block content_media %} <style> in
     vnoj/templates/problem/problem.html:9-57. They are inline upstream rather
     than part of style.scss, so they have to be carried over here or the
     sidebar loses its width cap and the info rows lose their spacing.
     Not `scoped`: the markup they target is plain HTML, and scoping would
     rewrite the selectors away from the original names. -->
<style>
.problem-title .title-state {
  font-size: 2em;
  float: left;
  width: 1.1em;
  display: block;
  margin-top: 0.16em;
}

.info-float a {
  vertical-align: middle;
}

#content-right {
  max-width: 12.5em;
  min-width: 12.5em;
}

#problem-types,
#allowed-langs,
#available-judges {
  padding-top: 1em;
}

.problem-info-entry {
  padding-top: 0.5em;
}
</style>
