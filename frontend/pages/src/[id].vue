<script setup lang="ts">
import type { SubmissionDetailResponse } from '~/types/api'
import { ApiRequestError } from '~/composables/useApi'

// Port of vnoj/templates/submission/source.html and info-base.html.
const route = useRoute()
const api = useApi()
const { user, isStaff } = useAuth()

const id = computed(() => Number(route.params.id))

const { data, refresh, error } = await useAsyncData(
  () => `submission-source-${id.value}`,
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
const source = computed(() => data.value?.source ?? '')
const lines = computed(() => (source.value ? source.value.split('\n') : []))

useHead(() => ({
  title: `Bài nộp ${sub.value?.problem_name ?? ''} của ${sub.value?.user_username ?? ''}`,
}))

const isOwner = computed(() => sub.value?.user_username === user.value?.username)

async function rejudge() {
  if (!confirm('Bạn có chắc chắn muốn chấm lại?')) return
  await api.post(`/submissions/${id.value}/rejudge`).catch(() => {})
  refresh()
}

const copied = ref(false)
async function copyCode() {
  if (!source.value) return
  try {
    await navigator.clipboard.writeText(source.value)
    copied.value = true
    setTimeout(() => {
      copied.value = false
    }, 2000)
  } catch (e) {
    console.error('Failed to copy', e)
  }
}
</script>

<template>
  <div v-if="sub">
    <h2>Bài nộp <NuxtLink :to="`/problems/${sub.problem_code}`">{{ sub.problem_name }}</NuxtLink> của {{ sub.user_username }}</h2>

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
      <div>
        <NuxtLink :to="`/submissions/${id}`">Xem trạng thái</NuxtLink>
      </div>
      <div>
        <NuxtLink :to="`/src/${id}/raw`" target="_blank">Xem mã nguồn thô</NuxtLink>
      </div>
      <div v-if="isOwner">
        <NuxtLink :to="`/problems/${sub.problem_code}/submit?resubmit=${id}`">Nộp lại</NuxtLink>
      </div>
      <div v-if="isStaff"><a href="#" @click.prevent="rejudge">Chấm lại</a></div>

      <br />
      <hr />

      <template v-if="data?.can_see_source && source">
        <div class="copy-clipboard" style="float: right;">
          <button
            class="btn-clipboard"
            type="button"
            style="cursor: pointer;"
            @click="copyCode"
          >
            {{ copied ? 'Copied!' : 'Copy' }}
          </button>
        </div>

        <div class="source-wrap">
          <table>
            <tbody>
              <tr>
                <td class="source-ln">
                  <div>
                    <template v-for="(_, index) in lines" :key="index">
                      <a :href="`#line-${index + 1}`" :name="`line-${index + 1}`">
                        <pre class="line">{{ index + 1 }}</pre>
                      </a>
                    </template>
                  </div>
                </td>
                <td class="source-code">
                  <pre><code>{{ source }}</code></pre>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </template>

      <div v-else-if="!data?.can_see_source">
        <p>Bạn không có quyền xem mã nguồn của bài nộp này.</p>
      </div>
    </div>
  </div>
</template>

<style scoped>
.line {
  position: relative;
}

.highlighter {
  position: absolute;
  width: 9999px;
  top: 0;
  bottom: 0;
  left: 0;
  right: 0;
}

a:active .line .highlighter {
  background: rgba(255, 212, 0, 0.48);
}

.copy-clipboard {
  margin-top: 0 !important;
}
</style>
