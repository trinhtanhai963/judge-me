<script setup lang="ts">
import type { SubmissionListItem } from '~/types/api'
import { formatCompactMemory, formatCompactTime, formatExactDate, resultClass, resultLabel } from '~/utils/submission'

/**
 * Port of vnoj/templates/submission/row.html.
 *
 * submission.scss lays the row out as .sub-result / .sub-main / .sub-usage,
 * so those three blocks and their inner class names are what make the row look
 * like the original. The verdict colour comes from the class on .sub-result
 * being the verdict code itself (status.scss).
 *
 * Note the original renders memory with kbdetailformat ("1.00 MB") here, while
 * the problem sidebar uses kbsimpleformat ("1M"). Only the simple form is
 * ported so far, so this cell is slightly terser than upstream.
 * ponytail: single memory formatter. Add kbdetailformat if the difference shows.
 */
const props = defineProps<{
  submission: SubmissionListItem
  /** Hidden when the list is already scoped to one problem. */
  showProblem?: boolean
  canView?: boolean
}>()

const s = computed(() => props.submission)
const api = useApi()
const { isStaff, isSuperuser } = useAuth()
const rejudgePending = ref(false)

async function rejudge() {
  if (rejudgePending.value) return
  if (!window.confirm('Bạn có chắc chắn muốn chấm lại bài nộp này?')) return

  rejudgePending.value = true
  try {
    await api.post(`/submissions/${s.value.id}/rejudge`, {})
    window.location.reload()
  } catch (error) {
    window.alert(error instanceof Error ? error.message : 'Không thể chấm lại bài nộp.')
  } finally {
    rejudgePending.value = false
  }
}

/** is_graded upstream: anything past the queue/processing/grading states. */
const isGraded = computed(() => !['QU', 'P', 'G'].includes(s.value.status))

/** IE/CE/AB carry no score, and the original prints "---" for them. */
const scoreText = computed(() => {
  const sub = s.value
  if (['IE', 'CE', 'AB'].includes(sub.status)) return '---'

  // If case_total exists, use case_points/case_total to match upstream exactly (e.g., 930 / 1000).
  if (sub.case_total) {
    const points = Number((sub.case_points ?? 0).toFixed(3)).toString()
    return `${points} / ${(sub.case_total).toFixed(0)}`
  }

  // Fallback to problem points fraction if case_total is 0 (legacy data).
  // floatformat(-3): up to three decimals, trailing zeros dropped.
  const points = Number((sub.points ?? 0).toFixed(3)).toString()
  return `${points} / ${(sub.problem_points ?? 0).toFixed(0)}`
})

const rowClass = computed(() =>
  resultClass(s.value.result, s.value.status, {
    points: s.value.points,
    total: s.value.problem_points,
  }),
)

/** TLE hides the time, since the number would just be the limit. */
const usage = computed(() => {
  const sub = s.value
  if (!isGraded.value || ['CE', 'IE', 'AB'].includes(sub.status)) {
    return { time: '---', memory: '---' }
  }
  return {
    time: sub.result === 'TLE' ? '---' : formatCompactTime(sub.time),
    memory: formatCompactMemory(sub.memory),
  }
})
</script>

<template>
  <div class="submission-row" :id="String(s.id)">
    <div class="sub-result" :class="rowClass">
      <div class="score">
        <template v-if="isGraded">{{ scoreText }}</template>
        <i v-else class="fa fa-spinner fa-pulse grading-spinner"></i>
      </div>
      <div class="state">
        <span :title="resultLabel(s.result, s.status)" class="status">{{ s.result ?? s.status }}</span> |
        <span class="language">{{ s.language_key }}</span>
      </div>
    </div>

    <div class="sub-main">
      <div class="sub-info" :class="{ 'sub-info-grading': s.status === 'G' }">
        <div v-if="showProblem" class="name">
          <NuxtLink :to="`/problems/${s.problem_code}`">{{ s.problem_name }}</NuxtLink>
        </div>
        <div>
          <UserLink :username="s.user_username" />
          <br class="xs-br" />
          <span class="time">&nbsp;{{ formatExactDate(s.date) }}</span>
        </div>
      </div>

      <div v-if="canView" class="sub-prop">
        <div>
          <NuxtLink :to="`/submissions/${s.id}`">
            <i class="fa fa-eye fa-fw"></i><span class="label">xem</span>
          </NuxtLink>
          ·
          <NuxtLink :to="`/src/${s.id}`">
            <i class="fa fa-file-code-o fa-fw"></i><span class="label">mã nguồn</span>
          </NuxtLink>
          <template v-if="isStaff || isSuperuser">
            &middot;
            <a href="#" @click.prevent="rejudge">chấm lại</a>
            &middot;
            <NuxtLink :to="`/submissions/diff?a=${s.id}`">diff</NuxtLink>
            &middot;
            <NuxtLink :to="`/admin/problems/${s.problem_code}`">quản trị</NuxtLink>
          </template>
        </div>
      </div>
    </div>

    <div class="sub-usage">
      <div class="time">{{ usage.time }}</div>
      <div class="memory">{{ usage.memory }}</div>
    </div>
  </div>
</template>

<style scoped>
.submission-row .sub-main {
  gap: 12px;
  flex-wrap: wrap;
}

.submission-row .sub-usage {
  width: auto;
  min-width: 82px;
}
</style>
