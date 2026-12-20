<script setup lang="ts">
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
    joining?: boolean
  }>(),
  {
    contestKey: '',
    activeTab: 'detail',
    inContest: false,
    canJoin: true,
    ended: false,
    joining: false,
  },
)

const emit = defineEmits<{
  (e: 'join'): void
  (e: 'leave'): void
  (e: 'virtual'): void
}>()

const { isLoggedIn } = useAuth()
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

      <li v-if="isLoggedIn && contestKey" style="display: inline-block; vertical-align: top;">
        <form
          v-if="inContest"
          class="contest-join-pseudotab unselectable button"
          @submit.prevent="emit('leave')"
        >
          <input
            type="submit"
            :disabled="joining"
            class="leaving-forever"
            value="Rời kỳ thi"
          />
        </form>
        <form
          v-else-if="!ended && canJoin"
          class="contest-join-pseudotab unselectable button"
          @submit.prevent="emit('join')"
        >
          <input
            type="submit"
            :disabled="joining"
            class="contest-join"
            value="Tham gia kỳ thi"
          />
        </form>
        <form
          v-else-if="ended"
          class="contest-join-pseudotab unselectable button"
          @submit.prevent="emit('virtual')"
        >
          <input
            type="submit"
            :disabled="joining"
            class="contest-join"
            value="Thi ảo (Virtual join)"
          />
        </form>
      </li>
      <li v-else-if="!isLoggedIn && contestKey" style="display: inline-block; vertical-align: top;">
        <form
          class="contest-join-pseudotab unselectable button"
          @submit.prevent="navigateTo(`/login?next=/contests/${contestKey}`)"
        >
          <input type="submit" value="Đăng nhập để tham gia" />
        </form>
      </li>
    </ul>
  </div>
</template>
