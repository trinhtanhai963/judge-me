<script setup lang="ts">
import type { ContestItem, ContestProblem } from '~/types/api'
import { ApiRequestError } from '~/composables/useApi'

const route = useRoute()
const api = useApi()

const key = computed(() => String(route.params.key))

const { data: contestData, error } = await useAsyncData(
  () => `contest-${key.value}`,
  () => api.get<{ contest: ContestItem }>(`/contests/${key.value}`),
)

if (error.value) {
  const status = error.value instanceof ApiRequestError ? error.value.status : 500
  throw createError({
    statusCode: status,
    statusMessage: status === 404 ? 'Không tìm thấy kỳ thi' : error.value.message,
    fatal: true,
  })
}

const contest = computed(() => contestData.value?.contest)

useHead(() => ({
  title: contest.value?.name ?? key.value,
}))

const { data: problemsData } = await useAsyncData(
  () => `contest-problems-${key.value}`,
  () => api.get<{ problems: ContestProblem[] }>(`/contests/${key.value}/problems`).catch(() => ({ problems: [] })),
)

const problems = computed(() => problemsData.value?.problems ?? [])

const { current, inThisContest, isVirtual } = useContestState(key)

function formatDate(iso: string | undefined | null) {
  if (!iso) return ''
  return new Date(iso).toLocaleString('vi-VN', {
    dateStyle: 'medium',
    timeStyle: 'short',
  })
}

const nowTime = useState('contest-clock', () => Date.now())

const startTime = computed(() => contest.value?.start_time ? new Date(contest.value.start_time).getTime() : 0)
const endTime = computed(() => contest.value?.end_time ? new Date(contest.value.end_time).getTime() : 0)

const isLive = computed(() => nowTime.value >= startTime.value && nowTime.value < endTime.value)
const isEnded = computed(() => nowTime.value >= endTime.value)
const isUpcoming = computed(() => nowTime.value < startTime.value)

const isICPC = computed(() => contest.value?.format_name === 'icpc')

const countdownText = computed(() => {
  if (!contest.value) return null
  const run = current.value?.key === key.value ? current.value : null
  if (!run && isEnded.value) return { prefix: 'Kỳ thi đã kết thúc', duration: '' }
  const deadline = run ? Date.parse(run.end_time) : isUpcoming.value ? startTime.value : endTime.value
  const diff = Math.max(0, Math.ceil((deadline - nowTime.value) / 1000))
  if (run && !diff) return { prefix: 'Lượt thi đã kết thúc', duration: '' }
  const h = Math.floor(diff / 3600)
  const m = Math.floor((diff % 3600) / 60)
  const s = diff % 60
  const prefix = run
    ? (isVirtual.value ? 'Lượt thi ảo còn' : 'Thời gian làm bài còn lại')
    : (isUpcoming.value ? 'Bắt đầu sau' : 'Kỳ thi kết thúc sau')
  return { prefix, duration: `${h}h ${m}m ${s}s` }
})

const formatLabel = computed(() => {
  switch (contest.value?.format_name) {
    case 'vnoj': return 'VNOJ'
    case 'icpc': return 'ICPC'
    case 'ioi16':
    case 'ioi': return 'IOI'
    case 'atcoder': return 'AtCoder'
    default: return 'VNOJ / Default'
  }
})

const scoreboardVisLabel = computed(() => {
  switch (contest.value?.scoreboard_visibility) {
    case 'C': return 'chỉ hiển thị với thí sinh tham gia'
    case 'P': return 'chỉ hiển thị sau khi kết thúc lượt thi'
    case 'H': return 'đang ẩn (chỉ ban tổ chức)'
    default: return 'công khai'
  }
})
</script>

<template>
  <div v-if="contest">
    <ContestTabs
      :title="contest.name"
      :contest-key="key"
      active-tab="detail"
      :in-contest="inThisContest"
      :ended="isEnded"
    />

    <div id="content-body">
      <div id="banner">
        <a href="#" class="date" @click.prevent>
          <template v-if="countdownText">
            {{ countdownText.prefix }}&nbsp;<span v-if="countdownText.duration" style="white-space: nowrap">{{ countdownText.duration }}</span>
          </template>
        </a>
        <div id="time">
          Thời gian làm bài: <b>{{ formatDate(contest.start_time) }}</b> đến <b>{{ formatDate(contest.end_time) }}</b>
        </div>
        <div id="details">
          <ul>
            <li v-if="contest.authors && contest.authors.length">
              Tác giả: <b>{{ contest.authors.join(', ') }}</b>
            </li>
            <li>
              <span v-if="contest.is_rated">Kỳ thi này được <b>tích lũy điểm (rated)</b> cho thí sinh tham gia.</span>
              <span v-else>Kỳ thi này <b>không tích lũy điểm (unrated)</b>.</span>
            </li>
            <li v-if="contest.frozen_last_minutes">
              Bảng điểm sẽ đóng băng trong <b>{{ contest.frozen_last_minutes }} phút cuối</b>.
            </li>
            <li v-if="contest.run_pretests_only">
              Trong thời gian thi, bài nộp chỉ chấm <b>pretest</b>.
            </li>
            <li>
              Thể thức kỳ thi: <b>{{ formatLabel }}</b>
            </li>
            <li>
              Bảng điểm: <b>{{ scoreboardVisLabel }}</b>.
            </li>
            <li v-if="isEnded">
              <NuxtLink :to="`/contests/${key}/replay`">Xem phát lại bảng điểm (Replay)</NuxtLink>
            </li>
          </ul>
        </div>
      </div>

      <div v-if="contest.announcements && contest.announcements.length" class="contest-announcements">
        <h3><i class="fa fa-bullhorn"></i> Thông báo kỳ thi</h3>
        <div v-for="ann in contest.announcements" :key="ann.id" class="contest-announcement-item">
          <div class="contest-announcement-head">
            <strong>{{ ann.title || 'Thông báo' }}</strong>
            <span>{{ formatDate(ann.created_at) }}</span>
          </div>
          <MarkdownStatement v-if="ann.description" :source="ann.description" />
        </div>
      </div>

      <br />

      <div v-if="isLive || isEnded || inThisContest" class="contest-problems">
        <h2 style="margin-bottom: 0.2em; float: left;">
          <i class="fa fa-fw fa-question-circle"></i> Danh sách bài tập
        </h2>
        <div style="clear: both;"></div>

        <div class="h-scrollable-table">
          <table class="table striped">
            <thead>
              <tr>
                <th>#</th>
                <th><i class="fa fa-check"></i></th>
                <th>Bài tập</th>
                <th v-if="!isICPC">Điểm</th>
              </tr>
            </thead>
            <tbody>
              <tr v-if="!problems.length">
                <td :colspan="isICPC ? 3 : 4" class="text-center">
                  {{ isLive && !inThisContest ? 'Hãy tham gia kỳ thi để xem danh sách bài tập.' : 'Chưa có bài tập nào hoặc kỳ thi chưa diễn ra.' }}
                </td>
              </tr>
              <tr v-for="(p, i) in problems" :key="p.id">
                <td style="width: 1.5em;"><b>{{ p.short_name || String.fromCharCode(65 + i) }}</b></td>
                <td style="width: 1.5em;">
                  <i v-if="p.solved" class="solved-problem-color fa fa-check-circle"></i>
                  <i v-else-if="p.attempted" class="attempted-problem-color fa fa-frown-o"></i>
                  <i v-else class="unsolved-problem-color fa"></i>
                </td>
                <td style="text-align: left; padding-left: 2em;">
                  <NuxtLink :to="inThisContest ? `/contests/${key}/problems/${p.problem_code}` : `/problems/${p.problem_code}`">
                    {{ p.problem_name }}
                  </NuxtLink>
                </td>
                <td v-if="!isICPC">{{ p.points }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
      <div v-else class="alert alert-info">
        Danh sách bài tập sẽ được hiển thị khi kỳ thi bắt đầu.
      </div>

      <br />

      <div v-if="contest.description" class="content-description">
        <MarkdownStatement :source="contest.description" />
      </div>
    </div>
  </div>
</template>

<style>
.contest-announcements {
  margin-top: 14px;
}

.contest-announcements h3 {
  margin-bottom: 8px;
}

.contest-announcement-item {
  border: 1px solid #d9d9d9;
  border-left: 4px solid #368;
  border-radius: 4px;
  padding: 10px 14px;
  margin-bottom: 10px;
}

.contest-announcement-head {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 4px;
}

.contest-announcement-head span {
  color: #777;
  font-size: 0.9em;
}
</style>
