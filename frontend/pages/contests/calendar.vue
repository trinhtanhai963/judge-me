<script setup lang="ts">
import type { ContestItem, ContestListResponse } from '~/types/api'

useHead({ title: 'Lịch kỳ thi' })

const api = useApi()
const config = useRuntimeConfig()

const today = new Date()
const viewYear = ref(today.getFullYear())
const viewMonth = ref(today.getMonth()) // 0-indexed

const { data, pending, error } = await useAsyncData(
  'contests-calendar',
  () => api.get<ContestListResponse>('/contests', { per_page: 100 }),
)

const icsUrl = computed(() => `${config.public.apiBase}/api/v1/contests.ics`)

const MONTH_NAMES = [
  'Tháng 1', 'Tháng 2', 'Tháng 3', 'Tháng 4', 'Tháng 5', 'Tháng 6',
  'Tháng 7', 'Tháng 8', 'Tháng 9', 'Tháng 10', 'Tháng 11', 'Tháng 12',
]
const WEEKDAYS = ['T2', 'T3', 'T4', 'T5', 'T6', 'T7', 'CN']

function prevMonth() {
  if (viewMonth.value === 0) {
    viewMonth.value = 11
    viewYear.value -= 1
  } else {
    viewMonth.value -= 1
  }
}

function nextMonth() {
  if (viewMonth.value === 11) {
    viewMonth.value = 0
    viewYear.value += 1
  } else {
    viewMonth.value += 1
  }
}

function goToday() {
  const now = new Date()
  viewYear.value = now.getFullYear()
  viewMonth.value = now.getMonth()
}

function dayKey(y: number, m: number, d: number) {
  return `${y}-${String(m + 1).padStart(2, '0')}-${String(d).padStart(2, '0')}`
}

const contestsByDay = computed(() => {
  const map = new Map<string, ContestItem[]>()
  for (const c of data.value?.contests ?? []) {
    const start = new Date(c.start_time)
    const end = new Date(c.end_time)
    if (Number.isNaN(start.getTime())) continue
    const cur = new Date(start.getFullYear(), start.getMonth(), start.getDate())
    const last = Number.isNaN(end.getTime())
      ? cur
      : new Date(end.getFullYear(), end.getMonth(), end.getDate())
    let guard = 0
    while (cur <= last && guard < 31) {
      const k = dayKey(cur.getFullYear(), cur.getMonth(), cur.getDate())
      const list = map.get(k) ?? []
      list.push(c)
      map.set(k, list)
      cur.setDate(cur.getDate() + 1)
      guard++
    }
  }
  return map
})

interface CalendarCell {
  key: string
  day: number
  inMonth: boolean
  isToday: boolean
  contests: ContestItem[]
}

const calendarCells = computed<CalendarCell[]>(() => {
  const first = new Date(viewYear.value, viewMonth.value, 1)
  const daysInMonth = new Date(viewYear.value, viewMonth.value + 1, 0).getDate()
  // Monday-first offset: Sun(0) -> 6, Mon(1) -> 0, ...
  const offset = (first.getDay() + 6) % 7
  const prevDays = new Date(viewYear.value, viewMonth.value, 0).getDate()
  const todayKey = dayKey(today.getFullYear(), today.getMonth(), today.getDate())

  const cells: CalendarCell[] = []
  for (let i = offset - 1; i >= 0; i--) {
    const d = prevDays - i
    const pm = viewMonth.value === 0 ? 11 : viewMonth.value - 1
    const py = viewMonth.value === 0 ? viewYear.value - 1 : viewYear.value
    const k = dayKey(py, pm, d)
    cells.push({ key: k, day: d, inMonth: false, isToday: k === todayKey, contests: contestsByDay.value.get(k) ?? [] })
  }
  for (let d = 1; d <= daysInMonth; d++) {
    const k = dayKey(viewYear.value, viewMonth.value, d)
    cells.push({ key: k, day: d, inMonth: true, isToday: k === todayKey, contests: contestsByDay.value.get(k) ?? [] })
  }
  const rem = (7 - (cells.length % 7)) % 7
  for (let d = 1; d <= rem; d++) {
    const nm = viewMonth.value === 11 ? 0 : viewMonth.value + 1
    const ny = viewMonth.value === 11 ? viewYear.value + 1 : viewYear.value
    const k = dayKey(ny, nm, d)
    cells.push({ key: k, day: d, inMonth: false, isToday: k === todayKey, contests: contestsByDay.value.get(k) ?? [] })
  }
  return cells
})
</script>

<template>
  <div>
    <div class="tabs">
      <h2>Lịch kỳ thi</h2>
      <ul>
        <li class="tab">
          <NuxtLink to="/contests">Danh sách kỳ thi</NuxtLink>
        </li>
        <li class="tab active">
          <NuxtLink to="/contests/calendar">Lịch tháng</NuxtLink>
        </li>
      </ul>
    </div>

    <div id="content-body" class="content-description">
      <div class="cal-toolbar">
        <div class="cal-nav">
          <button type="button" class="button" @click="prevMonth">&laquo; Trước</button>
          <strong class="cal-title">{{ MONTH_NAMES[viewMonth] }} {{ viewYear }}</strong>
          <button type="button" class="button" @click="nextMonth">Sau &raquo;</button>
          <button type="button" class="button" @click="goToday">Hôm nay</button>
        </div>
        <a :href="icsUrl" class="button" target="_blank" rel="noopener">
          Đăng ký iCal (.ics)
        </a>
      </div>

      <div v-if="error" class="alert alert-warning">{{ error.message }}</div>
      <div v-else-if="pending && !data" class="text-center">Đang tải lịch kỳ thi...</div>

      <div class="cal-grid" role="grid" aria-label="Lịch các kỳ thi theo tháng">
        <div v-for="wd in WEEKDAYS" :key="wd" class="cal-weekday">{{ wd }}</div>
        <div
          v-for="cell in calendarCells"
          :key="cell.key"
          class="cal-cell"
          :class="{ 'is-outside': !cell.inMonth, 'is-today': cell.isToday }"
        >
          <div class="cal-day-num">{{ cell.day }}</div>
          <div class="cal-events">
            <NuxtLink
              v-for="c in cell.contests"
              :key="`${cell.key}-${c.key}`"
              :to="`/contests/${c.key}`"
              class="cal-event"
              :title="c.name"
            >
              {{ c.name }}
            </NuxtLink>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.cal-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  margin-bottom: 1rem;
}

.cal-nav {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
}

.cal-title {
  min-width: 120px;
  text-align: center;
  font-size: 1.05rem;
}

.cal-grid {
  display: grid;
  grid-template-columns: repeat(7, minmax(0, 1fr));
  border: 1px solid #d1d5db;
  border-radius: 4px;
  overflow: hidden;
}

.cal-weekday {
  padding: 0.45rem;
  text-align: center;
  font-weight: 600;
  background: rgba(148, 163, 184, 0.16);
  border-bottom: 1px solid #d1d5db;
  font-size: 0.85rem;
}

.cal-cell {
  min-height: 92px;
  padding: 0.35rem;
  border-right: 1px solid #e5e7eb;
  border-bottom: 1px solid #e5e7eb;
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
}

.cal-cell:nth-child(7n) {
  border-right: none;
}

.cal-cell.is-outside {
  opacity: 0.45;
}

.cal-cell.is-today {
  background: rgba(59, 130, 246, 0.08);
}

.cal-day-num {
  font-size: 0.8rem;
  font-weight: 600;
}

.cal-events {
  display: flex;
  flex-direction: column;
  gap: 0.2rem;
}

.cal-event {
  display: block;
  font-size: 0.75rem;
  line-height: 1.25;
  padding: 0.15rem 0.3rem;
  border-radius: 3px;
  background: rgba(37, 99, 235, 0.14);
  color: inherit;
  text-decoration: none;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.cal-event:hover {
  background: rgba(37, 99, 235, 0.26);
}
</style>
