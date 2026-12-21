<script setup lang="ts">
import type { ContestDetailResponse } from '~/types/api'

const props = withDefaults(
  defineProps<{
    title: string
    contestKey?: string
    activeTab?: string
    // inContest = Django's is_in_contest: the user is sitting in THIS contest
    // right now (current_contest points here). Only then do we show Leave and
    // the Submit tab.
    inContest?: boolean
    canJoin?: boolean
    ended?: boolean
  }>(),
  {
    contestKey: '',
    activeTab: 'detail',
    inContest: false,
    canJoin: true,
    ended: false,
  },
)

const api = useApi()
const { isLoggedIn, isStaff, isSuperuser, fetchMe } = useAuth()
const { inAnyContest } = useContestState()
const action = computed(() => props.inContest ? 'leave' : props.ended ? 'virtual' : 'join')
const joining = ref(false)
const actionError = ref('')
const showCode = ref(false)
const accessCode = ref('')
const codeInput = ref<HTMLInputElement>()

function resetPrompt() {
  accessCode.value = ''
  showCode.value = false
  actionError.value = ''
}

watch([() => props.contestKey, action, isLoggedIn], resetPrompt)

function confirmAction() {
  if (action.value === 'leave') return confirm('Bạn chắc chắn muốn rời khỏi kỳ thi?')
  const warning = inAnyContest.value ? 'Bạn đang trong một kỳ thi khác. Chuyển sang kỳ thi này? ' : ''
  return confirm(warning + (action.value === 'virtual'
    ? 'Bắt đầu một lượt thi ảo mới? Thời gian tính từ bây giờ.'
    : 'Bạn chắc chắn muốn tham gia kỳ thi? Đồng hồ sẽ bắt đầu tính ngay.'))
}

async function contestAction() {
  if (joining.value) return
  const key = props.contestKey
  const mode = action.value
  joining.value = true
  actionError.value = ''
  try {
    // The ranking response does not include access requirements or past live participation.
    if (mode !== 'leave' && !isStaff.value && !isSuperuser.value && !showCode.value) {
      const { contest } = await api.get<ContestDetailResponse>(`/contests/${key}`)
      if (key !== props.contestKey || mode !== action.value) return
      showCode.value = Boolean(contest.requires_access_code && (mode === 'virtual' || !contest.has_joined))
      if (showCode.value) return
    }
    const code = accessCode.value.trim()
    if (showCode.value && !code) {
      actionError.value = 'Vui lòng nhập mã truy cập kỳ thi.'
      return
    }
    if (!confirmAction()) return
    await api.post(`/contests/${key}/${mode}`, showCode.value ? { access_code: code } : undefined)
    resetPrompt()
    await fetchMe()
    await refreshNuxtData()
  } catch (err) {
    if (err instanceof Error && err.message === 'invalid contest access code') {
      showCode.value = true
      actionError.value = 'Mã truy cập kỳ thi không đúng. Vui lòng thử lại.'
    } else {
      actionError.value = err instanceof Error ? err.message : 'Không thể cập nhật lượt thi.'
    }
  } finally {
    joining.value = false
    if (showCode.value) {
      await nextTick()
      codeInput.value?.focus()
    }
  }
}
</script>

<template>
  <div class="tabs">
    <h2>{{ title }}</h2>
    <ul>
      <li v-if="contestKey" class="tab" :class="{ active: activeTab === 'detail' }">
        <NuxtLink :to="`/contests/${contestKey}`">
          <i class="tab-icon fa fa-info-circle"></i> Thông tin
        </NuxtLink>
      </li>

      <li v-if="contestKey" class="tab" :class="{ active: activeTab === 'ranking' }">
        <NuxtLink :to="`/contests/${contestKey}/ranking`">
          <i class="tab-icon fa fa-bar-chart"></i> Bảng xếp hạng
        </NuxtLink>
      </li>

      <li v-if="contestKey && inContest" class="tab" :class="{ active: activeTab === 'submit' }">
        <NuxtLink :to="`/contests/${contestKey}/submit`">
          <i class="tab-icon fa fa-upload"></i> Nộp bài
        </NuxtLink>
      </li>

      <li v-if="contestKey" class="tab" :class="{ active: activeTab === 'submissions' }">
        <NuxtLink :to="`/submissions?contest=${contestKey}`">
          <i class="tab-icon fa fa-bar-chart"></i> Bài nộp
        </NuxtLink>
      </li>

      <li v-if="isLoggedIn && contestKey && (inContest || ended || canJoin)" class="contest-action-item">
        <form
          class="contest-join-pseudotab unselectable button"
          @submit.prevent="contestAction"
        >
          <input
            type="submit"
            :disabled="joining"
            :class="inContest ? 'leaving-forever' : 'contest-join'"
            :value="inContest ? 'Rời kỳ thi' : ended ? 'Thi ảo (Virtual join)' : 'Tham gia kỳ thi'"
          />
        </form>
      </li>
      <li v-else-if="!isLoggedIn && contestKey" class="contest-action-item">
        <form
          class="contest-join-pseudotab unselectable button"
          @submit.prevent="navigateTo(`/login?next=/contests/${contestKey}`)"
        >
          <input type="submit" value="Đăng nhập để tham gia" />
        </form>
      </li>
    </ul>
  </div>
  <div v-if="actionError" id="contest-action-error" class="alert alert-warning" role="alert">
    {{ actionError }}
  </div>
  <form v-if="showCode" class="contest-access-box" @submit.prevent="contestAction">
    <label for="contest-access-code"><b>Mã truy cập kỳ thi:</b></label>
    <input
      id="contest-access-code"
      ref="codeInput"
      v-model="accessCode"
      type="text"
      required
      :disabled="joining"
      :aria-describedby="actionError ? 'contest-action-error' : undefined"
    />
    <button type="submit" class="button" :disabled="joining">Xác nhận</button>
    <button type="button" class="button" :disabled="joining" @click="resetPrompt">Hủy</button>
  </form>
</template>

<style scoped>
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

.contest-action-item {
  display: inline-flex;
  align-items: flex-end;
  margin-left: 0.5em;
  vertical-align: bottom;
}

.contest-action-item form.contest-join-pseudotab {
  display: inline-flex;
  align-items: center;
  margin-left: 0;
  margin-bottom: -1px;
  padding: 6px 10px !important;
  line-height: 1.5;
  border-bottom-left-radius: 0;
  border-bottom-right-radius: 0;
}

@media (max-width: 600px) {
  .tabs {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
  }

  .tabs ul {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-end;
    gap: 4px;
    width: 100%;
    padding-left: 0;
  }

  .tabs ul li {
    white-space: nowrap;
  }

  .contest-action-item {
    margin-left: 0;
  }
}
</style>
