<script setup lang="ts">
interface ReplayEvent {
  id: number
  user: string
  problem: string
  t: number
  result?: string
  points: number
  frozen?: boolean
}

interface ReplayResponse {
  version: number
  contest: string
  name?: string
  start_time: string
  end_time: string
  is_frozen: boolean
  frozen_at?: string
  problems?: string[]
  events: ReplayEvent[]
}

interface CellState {
  points: number
  time: number
  tries: number
  result: string
  frozen: boolean
}

interface RowState {
  rank: number
  user: string
  score: number
  penalty: number
  cells: Record<string, CellState>
}

const route = useRoute()
const api = useApi()
const key = computed(() => String(route.params.key))

const { data, pending, error } = await useAsyncData(
  () => `contest-replay-${key.value}`,
  () => api.get<ReplayResponse>(`/contests/${key.value}/replay`),
)

useHead(() => ({
  title: data.value?.name ? `${data.value.name} - Replay` : `Replay kỳ thi ${key.value}`,
}))

const durationSeconds = computed(() => {
  if (!data.value) return 0
  const start = new Date(data.value.start_time).getTime()
  const end = new Date(data.value.end_time).getTime()
  const fromMeta = Math.max(0, Math.floor((end - start) / 1000))
  const events = data.value.events ?? []
  const maxEv = events.length ? Math.max(...events.map(e => e.t)) : 0
  return Math.max(fromMeta, maxEv, 1)
})

const problems = computed(() => {
  if (data.value?.problems?.length) return data.value.problems
  const set = new Set<string>()
  for (const ev of data.value?.events ?? []) set.add(ev.problem)
  return Array.from(set).sort()
})

const currentTime = ref(0)
const isPlaying = ref(false)
const speed = ref(30)
let timer: ReturnType<typeof setInterval> | null = null

const SPEED_OPTIONS = [1, 5, 10, 30, 60, 120, 300]

function stopPlayback() {
  isPlaying.value = false
  if (timer) {
    clearInterval(timer)
    timer = null
  }
}

function togglePlay() {
  if (isPlaying.value) {
    stopPlayback()
    return
  }
  if (currentTime.value >= durationSeconds.value) {
    currentTime.value = 0
  }
  isPlaying.value = true
  timer = setInterval(() => {
    const next = currentTime.value + speed.value * 0.25
    if (next >= durationSeconds.value) {
      currentTime.value = durationSeconds.value
      stopPlayback()
    } else {
      currentTime.value = next
    }
  }, 250)
}

function resetPlayback() {
  stopPlayback()
  currentTime.value = 0
}

function jumpToEnd() {
  stopPlayback()
  currentTime.value = durationSeconds.value
}

onUnmounted(() => stopPlayback())

watch(durationSeconds, (dur) => {
  if (currentTime.value > dur) currentTime.value = dur
})

const activeEvents = computed(() => {
  const cutoff = Math.floor(currentTime.value)
  return (data.value?.events ?? []).filter(ev => ev.t <= cutoff)
})

const scoreboard = computed<RowState[]>(() => {
  const users = new Map<string, Record<string, CellState>>()
  for (const ev of activeEvents.value) {
    let row = users.get(ev.user)
    if (!row) {
      row = {}
      users.set(ev.user, row)
    }
    const prev = row[ev.problem]
    if (!prev) {
      row[ev.problem] = {
        points: ev.frozen ? 0 : ev.points,
        time: Math.max(0, ev.t),
        tries: 1,
        result: ev.frozen ? 'PENDING' : (ev.result || ''),
        frozen: Boolean(ev.frozen),
      }
      continue
    }
    prev.tries += 1
    if (ev.frozen) {
      prev.frozen = true
      continue
    }
    if (ev.points > prev.points || (ev.points === prev.points && ev.t < prev.time)) {
      prev.points = ev.points
      prev.time = Math.max(0, ev.t)
      prev.result = ev.result || prev.result
      prev.frozen = false
    }
  }

  const rows: RowState[] = []
  for (const [user, cells] of users.entries()) {
    let score = 0
    let penalty = 0
    for (const cell of Object.values(cells)) {
      score += cell.points
      if (cell.points > 0) penalty += cell.time
    }
    rows.push({ rank: 1, user, score, penalty, cells })
  }
  rows.sort((a, b) => {
    if (b.score !== a.score) return b.score - a.score
    if (a.penalty !== b.penalty) return a.penalty - b.penalty
    return a.user.localeCompare(b.user)
  })
  for (let i = 0; i < rows.length; i++) {
    const cur = rows[i]
    if (!cur) continue
    const prev = i > 0 ? rows[i - 1] : undefined
    if (prev && cur.score === prev.score && cur.penalty === prev.penalty) {
      cur.rank = prev.rank
    } else {
      cur.rank = i + 1
    }
  }
  return rows
})

function formatDuration(sec: number) {
  const s = Math.max(0, Math.floor(sec))
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const r = s % 60
  return [h, m, r].map(v => String(v).padStart(2, '0')).join(':')
}

function cellClass(cell?: CellState) {
  if (!cell) return ''
  if (cell.frozen) return 'replay-frozen'
  if (cell.result === 'AC') return 'replay-ac'
  if (cell.points > 0) return 'replay-partial'
  return 'replay-wa'
}
</script>

<template>
  <div>
    <div class="tabs">
      <h2>Replay: {{ data?.name || key }}</h2>
      <ul>
        <li class="tab">
          <NuxtLink :to="`/contests/${key}`">Thông tin</NuxtLink>
        </li>
        <li class="tab">
          <NuxtLink :to="`/contests/${key}/ranking`">Bảng xếp hạng</NuxtLink>
        </li>
        <li class="tab active">
          <NuxtLink :to="`/contests/${key}/replay`">Replay</NuxtLink>
        </li>
      </ul>
    </div>

    <div id="content-body" class="content-description">
      <div v-if="error" class="alert alert-warning">
        {{ error.message }}
      </div>
      <div v-else-if="pending && !data" class="text-center">Đang tải dữ liệu replay...</div>
      <template v-else-if="data">
        <div v-if="data.is_frozen" class="alert alert-warning" style="margin-bottom: 1em;">
          Bảng điểm đang trong thời gian đóng băng. Các bài nộp sau thời điểm freeze được ẩn kết quả.
        </div>

        <div class="replay-controls">
          <button type="button" class="button" @click="togglePlay">
            {{ isPlaying ? 'Tạm dừng' : 'Phát' }}
          </button>
          <button type="button" class="button" @click="resetPlayback">Về đầu</button>
          <button type="button" class="button" @click="jumpToEnd">Tới cuối</button>

          <label class="replay-speed">
            Tốc độ:
            <select v-model.number="speed">
              <option v-for="opt in SPEED_OPTIONS" :key="opt" :value="opt">{{ opt }}x</option>
            </select>
          </label>

          <span class="replay-clock">
            {{ formatDuration(currentTime) }} / {{ formatDuration(durationSeconds) }}
            ({{ activeEvents.length }} / {{ data.events.length }} lượt nộp)
          </span>
        </div>

        <div class="replay-slider-wrap">
          <input
            v-model.number="currentTime"
            type="range"
            min="0"
            :max="durationSeconds"
            step="1"
            aria-label="Thanh thời gian replay"
            class="replay-slider"
          />
        </div>

        <div class="h-scrollable-table">
          <table class="table striped replay-table">
            <thead>
              <tr>
                <th style="width: 60px;">#</th>
                <th>Thí sinh</th>
                <th style="width: 90px;">Điểm</th>
                <th style="width: 100px;">Thời gian</th>
                <th v-for="p in problems" :key="p">{{ p }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-if="!scoreboard.length">
                <td :colspan="4 + problems.length" class="text-center">
                  Chưa có bài nộp tại mốc thời gian này.
                </td>
              </tr>
              <tr v-for="row in scoreboard" :key="row.user">
                <td>{{ row.rank }}</td>
                <td>
                  <NuxtLink :to="`/user/${row.user}`">{{ row.user }}</NuxtLink>
                </td>
                <td><strong>{{ row.score }}</strong></td>
                <td>{{ formatDuration(row.penalty) }}</td>
                <td v-for="p in problems" :key="p" :class="cellClass(row.cells[p])">
                  <template v-if="row.cells[p]">
                    <span v-if="row.cells[p].frozen">? ({{ row.cells[p].tries }})</span>
                    <span v-else>{{ row.cells[p].points }} ({{ row.cells[p].tries }})</span>
                  </template>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </template>
    </div>
  </div>
</template>

<style scoped>
.replay-controls {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
  margin-bottom: 0.75rem;
}

.replay-speed {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  margin-left: 0.5rem;
}

.replay-clock {
  margin-left: auto;
  font-variant-numeric: tabular-nums;
  font-size: 0.9rem;
}

.replay-slider-wrap {
  margin-bottom: 1rem;
}

.replay-slider {
  width: 100%;
  cursor: pointer;
}

.replay-ac {
  background: rgba(34, 197, 94, 0.18);
  font-weight: 600;
}

.replay-partial {
  background: rgba(234, 179, 8, 0.18);
}

.replay-wa {
  background: rgba(239, 68, 68, 0.14);
}

.replay-frozen {
  background: rgba(59, 130, 246, 0.16);
  font-style: italic;
}
</style>
