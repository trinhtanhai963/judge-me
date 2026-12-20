<script setup lang="ts">
import type { ContestItem, ContestProblem } from '~/types/api'
import { ApiRequestError } from '~/composables/useApi'

const route = useRoute()
const api = useApi()
const { isLoggedIn, fetchMe } = useAuth()

const key = computed(() => String(route.params.key))

const { data: contestData, error, refresh: refreshContest } = await useAsyncData(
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

const { data: problemsData, refresh: refreshProblems } = await useAsyncData(
  () => `contest-problems-${key.value}`,
  () => api.get<{ problems: ContestProblem[] }>(`/contests/${key.value}/problems`).catch(() => ({ problems: [] })),
)

const problems = computed(() => problemsData.value?.problems ?? [])

const { inThisContest } = useContestState(key)

const joining = ref(false)
const joinError = ref('')
const accessCode = ref('')
const showAccessCodePrompt = ref(false)
const pendingAction = ref<'join' | 'virtual'>('join')

async function performJoin(mode: 'join' | 'virtual') {
  joining.value = true
  joinError.value = ''
  try {
    await api.post(`/contests/${key.value}/${mode}`, {
      access_code: accessCode.value.trim(),
    })
    showAccessCodePrompt.value = false
    accessCode.value = ''
    await fetchMe()
    await Promise.all([refreshContest(), refreshProblems()])
  } catch (err: any) {
    joinError.value = err.message || 'Không thể tham gia kỳ thi'
  } finally {
    joining.value = false
  }
}

async function joinContest() {
  if (contest.value?.requires_access_code && !contest.value?.has_joined && !showAccessCodePrompt.value) {
    pendingAction.value = 'join'
    showAccessCodePrompt.value = true
    return
  }
  await performJoin('join')
}

async function joinVirtual() {
  if (!confirm('Bắt đầu một lượt thi ảo mới? Thời gian tính từ bây giờ.')) return
  if (contest.value?.requires_access_code && !showAccessCodePrompt.value) {
    pendingAction.value = 'virtual'
    showAccessCodePrompt.value = true
    return
  }
  await performJoin('virtual')
}

async function leaveContest() {
  if (!confirm('Bạn chắc chắn muốn rời khỏi kỳ thi?')) return
  joining.value = true
  try {
    await api.post(`/contests/${key.value}/leave`)
    await fetchMe()
    await Promise.all([refreshContest(), refreshProblems()])
  } catch (err: any) {
    joinError.value = err.message || 'Không thể rời kỳ thi'
  } finally {
    joining.value = false
  }
}

function formatDate(iso: string | undefined | null) {
  if (!iso) return ''
  return new Date(iso).toLocaleString('vi-VN', {
    dateStyle: 'medium',
    timeStyle: 'short',
  })
}

const nowTime = ref(Date.now())
onMounted(() => {
  const timer = setInterval(() => { nowTime.value = Date.now() }, 1000)
  onUnmounted(() => clearInterval(timer))
})

const startTime = computed(() => contest.value?.start_time ? new Date(contest.value.start_time).getTime() : 0)
const endTime = computed(() => contest.value?.end_time ? new Date(contest.value.end_time).getTime() : 0)

const isLive = computed(() => nowTime.value >= startTime.value && nowTime.value <= endTime.value)
const isEnded = computed(() => nowTime.value > endTime.value)
const isUpcoming = computed(() => nowTime.value < startTime.value)

const countdownText = computed(() => {
  if (!contest.value) return ''
  if (isUpcoming.value) {
    const diff = Math.max(0, Math.floor((startTime.value - nowTime.value) / 1000))
    const h = Math.floor(diff / 3600)
    const m = Math.floor((diff % 3600) / 60)
    const s = diff % 60
    return `Bắt đầu sau ${h}h ${m}m ${s}s`
  }
  if (isLive.value) {
    const diff = Math.max(0, Math.floor((endTime.value - nowTime.value) / 1000))
    const h = Math.floor(diff / 3600)
    const m = Math.floor((diff % 3600) / 60)
    const s = diff % 60
    return `Kỳ thi kết thúc sau ${h}h ${m}m ${s}s`
  }
  return 'Kỳ thi đã kết thúc'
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
      :joining="joining"
      @join="joinContest"
      @leave="leaveContest"
      @virtual="joinVirtual"
    />

    <div id="content-body">
      <div v-if="joinError" class="alert alert-warning" style="margin-bottom: 1em">
        {{ joinError }}
      </div>

      <form
        v-if="isLoggedIn && showAccessCodePrompt"
        class="contest-access-box"
        @submit.prevent="performJoin(pendingAction)"
      >
        <label for="contest-access-code"><b>Mã truy cập kỳ thi:</b></label>
        <input
          id="contest-access-code"
          v-model="accessCode"
          type="text"
          placeholder="Nhập mã truy cập..."
          required
        />
        <button type="submit" class="button" :disabled="joining">Xác nhận</button>
        <button type="button" class="button" @click="showAccessCodePrompt = false">Hủy</button>
      </form>

      <div id="banner">
        <a href="#" class="date" @click.prevent>
          {{ countdownText }}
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
                <th>Điểm</th>
              </tr>
            </thead>
            <tbody>
              <tr v-if="!problems.length">
                <td colspan="4" class="text-center">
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
                  <NuxtLink :to="`/problems/${p.problem_code}`">
                    {{ p.problem_name }}
                  </NuxtLink>
                </td>
                <td>{{ p.points }}</td>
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
.contest-access-box {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  padding: 10px 12px;
  margin-bottom: 12px;
  border: 1px solid rgba(128, 128, 128, 0.35);
  border-radius: 4px;
  background: rgba(128, 128, 128, 0.12);
}

.contest-access-box input {
  padding: 4px 8px;
  max-width: 100%;
  box-sizing: border-box;
}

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
