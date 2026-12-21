<script setup lang="ts">
import type { SubmissionDetailResponse, SubmissionTestCase } from '~/types/api'
import { ApiRequestError } from '~/composables/useApi'
import { formatMemory, isInProgress, resultClass, resultLabel } from '~/utils/submission'

// Port of vnoj/templates/submission/status.html, info-base.html and
// status-testcases.html. submission.scss styles .submissions-status-table,
// .case-row, .batch-cases and the case-* verdict spans, so those names are
// reproduced rather than restyled.
const route = useRoute()
const api = useApi()
const config = useRuntimeConfig()
const { user, isStaff } = useAuth()

const id = computed(() => Number(route.params.id))
const downloadUrl = computed(() => `${config.public.apiBase}/api/v1/submissions/${id.value}/download`)

const { data, refresh, error } = await useAsyncData(
  () => `submission-${id.value}`,
  () => api.get<SubmissionDetailResponse>(`/submissions/${id.value}`),
)

if (error.value) {
  const status = error.value instanceof ApiRequestError ? error.value.status : 500
  throw createError({
    statusCode: status,
    statusMessage: status === 404 ? 'Không tìm thấy bài nộp' : error.value.message,
    fatal: true,
  })
}

const sub = computed(() => data.value?.submission)
const contest = computed(() => user.value?.current_contest?.contest_id === sub.value?.contest_object_id
  ? user.value?.current_contest : null)
const grading = computed(() => (sub.value ? isInProgress(sub.value.status) : false))

const cleanError = computed(() => {
  if (!sub.value?.error) return ''
  // eslint-disable-next-line no-control-regex
  return sub.value.error.replace(/\x1b\[[0-9;]*[a-zA-Z]/g, '')
})

useHead(() => ({
  title: `Bài nộp ${sub.value?.problem_name ?? ''} của ${sub.value?.user_username ?? ''}`,
}))

// The hub pushes bare {type, submission_id} events, so each one just triggers
// a refetch; the composable debounces because the judge fires one per case.
const { connected } = useJudgeStream(() => `/ws/submissions/${id.value}`, () => refresh())

/**
 * Group cases by batch, matching the `batches` context variable upstream.
 * A null batch means a standalone case, rendered without a batch header.
 */
interface Batch {
  id: number | null
  cases: SubmissionTestCase[]
  points: number
  total: number
}

const batches = computed<Batch[]>(() => {
  const out: Batch[] = []
  for (const c of data.value?.test_cases ?? []) {
    const last = out[out.length - 1]
    if (last && last.id === (c.batch ?? null)) {
      last.cases.push(c)
      last.points += c.points ?? 0
      last.total += c.total ?? 0
    } else {
      out.push({ id: c.batch ?? null, cases: [c], points: c.points ?? 0, total: c.total ?? 0 })
    }
  }
  return out
})

const groupedStrip = computed(() => {
  const strip: { status: string; count: number; firstId: number }[] = []
  let current: { status: string; count: number; firstId: number } | null = null
  for (const b of batches.value) {
    for (const c of b.cases) {
      if (!current || current.status !== c.status) {
        current = { status: c.status, count: 1, firstId: c.id }
        strip.push(current)
      } else {
        current.count++
      }
    }
  }
  return strip
})

/** Running case number across batches, as the template's counter() does. */
function caseNumber(batchIndex: number, caseIndex: number): number {
  let n = 0
  for (let i = 0; i < batchIndex; i++) n += batches.value[i]!.cases.length
  return n + caseIndex + 1
}

const expanded = ref<Set<number>>(new Set())
function toggle(caseId: number) {
  const next = new Set(expanded.value)
  if (next.has(caseId)) next.delete(caseId)
  else next.add(caseId)
  expanded.value = next
}

const isOwner = computed(() => sub.value?.user_username === user.value?.username)
const canAbort = computed(() => grading.value && (isOwner.value || isStaff.value))

async function abort() {
  await api.post(`/submissions/${id.value}/abort`).catch(() => {})
  refresh()
}

async function rejudge() {
  if (!confirm('Bạn có chắc chắn muốn chấm lại?')) return
  await api.post(`/submissions/${id.value}/rejudge`).catch(() => {})
  refresh()
}

/** Case timings print with three decimals upstream, unlike the two in lists. */
function fmtCaseTime(t: number | null) {
  return t === null ? '—' : `${t.toFixed(3)}s`
}
</script>

<template>
  <div v-if="sub">
    <div v-if="contest" class="alert alert-info">
      <NuxtLink :to="`/contests/${contest.key}`">{{ contest.name }}</NuxtLink> ·
      <NuxtLink :to="{ path: '/submissions', query: { contest: contest.key, problem: sub.problem_code } }">Bài nộp trong kỳ thi</NuxtLink>
    </div>
    <h2>Bài nộp <NuxtLink :to="contest ? `/contests/${contest.key}/problems/${sub.problem_code}` : `/problems/${sub.problem_code}`">{{ sub.problem_name }}</NuxtLink> của {{ sub.user_username }}</h2>

    <span class="submission-info">
      <span class="submission-date">
        {{ sub.date ? new Date(sub.date).toLocaleString('vi-VN') : '' }}
        <br />
        <span>{{ sub.language_name }}</span>
      </span>
    </span>
    <hr />

    <div id="content-body">
      <br />
      <div class="sub-actions">
        <NuxtLink v-if="data?.can_see_source" :to="`/src/${id}`">Xem mã nguồn</NuxtLink>
        <a v-if="data?.can_see_source" :href="downloadUrl" download>Tải mã nguồn</a>
        <NuxtLink v-if="isOwner" :to="contest ? `/contests/${contest.key}/submit?problem=${sub.problem_code}&resubmit=${id}` : `/problems/${sub.problem_code}/submit?resubmit=${id}`">Nộp lại</NuxtLink>
        <NuxtLink v-if="data?.can_see_source" :to="`/submissions/diff?a=${id}`">So sánh với...</NuxtLink>
        <a v-if="isStaff" href="#" @click.prevent="rejudge">Chấm lại</a>
      </div>

      <br />
      <hr class="half-hr" />
      <br />

      <div id="test-cases">
        <h4 v-if="sub.status === 'QU'">
          Chúng tôi đang đợi một máy chấm phù hợp để chấm bài của bạn...
        </h4>
        <h4 v-else-if="sub.status === 'P'">Bài nộp của bạn đang được xử lý...</h4>

        <template v-else-if="sub.status === 'CE'">
          <h3>Biên dịch gặp lỗi</h3>
          <pre>{{ cleanError }}</pre>
        </template>

        <template v-else>
          <template v-if="sub.error">
            <h3>Các cảnh báo biên dịch</h3>
            <pre>{{ cleanError }}</pre>
            <hr class="half-hr" /><br />
          </template>

          <h3>Kết quả</h3>
          <br />

          <!-- One icon per case group -->
          <template v-for="g in groupedStrip" :key="`strip-${g.firstId}`">
            <span style="font-size: 0.85em; margin-right: 4px;">
              <span
                v-if="g.status === 'AC' || g.status === 'PAC'"
                class="fa fa-check"
              ></span>
              <span v-else-if="g.status === 'SC'" class="case-SC">&ndash;</span>
              <a v-else :href="`#${g.firstId}`">
                <span class="fa fa-times case-bad" :class="`case-${g.status}`"></span>
              </a>
              <sup v-if="g.count > 1" :class="`case-${g.status}`"> &times;{{ g.count }}</sup>
            </span>
          </template>
          <span v-if="grading" class="fa fa-spinner fa-pulse"></span>
          <br /><br />

          <template v-for="(b, bi) in batches" :key="`batch-${bi}`">
            <template v-if="b.id !== null">
              <b>Nhóm #{{ b.id }}</b>
              ({{ b.points.toFixed(0) }}/{{ b.total.toFixed(0) }} điểm)
              <br />
            </template>

            <div class="h-scrollable-table">
              <div :class="{ 'batch-cases': b.id !== null }">
                <table class="submissions-status-table">
                  <tbody>
                    <template v-for="(c, ci) in b.cases" :key="c.id">
                      <tr
                        :id="String(c.id)"
                        class="case-row toggle"
                        :class="expanded.has(c.id) ? 'open' : 'closed'"
                        @click="toggle(c.id)"
                      >
                        <td>
                          <i v-if="c.extended_feedback || c.output" class="fa fa-chevron-right fa-fw"></i>
                          <b v-if="b.id !== null">Test #{{ ci + 1 }}:</b>
                          <b v-else>Test case #{{ caseNumber(bi, ci) }}:</b>
                        </td>
                        <td style="min-width: 250px; padding-right: 15px !important;">
                          <span :class="`case-${c.status}`">{{ resultLabel(c.status as never, 'D') }}</span>
                          <template v-if="c.feedback">&nbsp;({{ c.feedback }})</template>
                        </td>
                        <td>
                          <template v-if="c.status !== 'SC'">[<span>{{ fmtCaseTime(c.time) }},</span></template>
                        </td>
                        <td>
                          <template v-if="c.status !== 'SC'">{{ formatMemory(c.memory) }}]</template>
                        </td>
                        <td v-if="b.id === null">
                          ({{ Number((c.points ?? 0).toFixed(3)) }}/{{ (c.total ?? 0).toFixed(0) }})
                        </td>
                      </tr>

                      <tr
                        v-if="expanded.has(c.id) && (c.extended_feedback || c.output)"
                        :id="`${c.id}-output`"
                        class="case-feedback toggled"
                      >
                        <td colspan="5" class="case-output">
                          <div class="case-info">
                            <template v-if="c.output">
                              <strong>Output của bạn (đã được lược bỏ)</strong>
                              <pre class="case-output">{{ c.output }}</pre>
                            </template>
                            <template v-if="c.extended_feedback">
                              <strong>Phản hồi từ trình chấm</strong>
                              <pre class="case-output">{{ c.extended_feedback }}</pre>
                            </template>
                          </div>
                        </td>
                      </tr>
                    </template>
                  </tbody>
                </table>
              </div>
            </div>
            <br />
          </template>

          <template v-if="!grading && batches.length">
            <br />
            <template v-if="sub.result !== 'AB'">
              <b>Tài nguyên: </b>
              <span v-if="sub.result === 'TLE'">---,</span>
              <span v-else>{{ (sub.time ?? 0).toFixed(3) }}s,</span>
              {{ formatMemory(sub.memory) }}
              <br />
              <b>Điểm cuối cùng:</b>
              {{ Number((sub.case_points ?? 0).toFixed(3)) }}/{{ (sub.case_total ?? 0).toFixed(0) }}
              ({{ Number((sub.points ?? 0).toFixed(3)) }}/{{ (sub.problem_points ?? 0).toFixed(3) }} điểm)
            </template>
            <b v-else>Bài nộp đã bị huỷ!</b>
            <br />
          </template>

          <div
            v-if="!batches.length"
            class="sub-result"
            :class="resultClass(sub.result, sub.status)"
            style="width: fit-content; padding: 10px"
          >
            {{ resultLabel(sub.result, sub.status) }}
          </div>
        </template>
      </div>

      <div v-if="canAbort" id="abort-button">
        <br />
        <hr class="half-hr" />
        <br />
        <input type="submit" value="Huỷ bỏ" class="button" style="float: left" @click="abort" />
        <br /><br />
      </div>

      <div v-if="grading && !connected" class="ws-closed">
        <a href="javascript:void(0)" @click="refresh()">
          Bạn đã bị ngắt kết nối. Tải lại trang để hiển thị thông tin cập nhật mới nhất.
        </a>
      </div>

    </div>
  </div>
</template>

<style scoped>
.sub-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
}

.submissions-status-table td {
  padding-top: 0 !important;
  padding-bottom: 0 !important;
}

#test-cases .batch-cases {
  max-width: 100%;
  box-sizing: border-box;
}

pre.case-output {
  overflow-wrap: anywhere;
}
</style>

