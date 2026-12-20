<script setup lang="ts">
import type { TicketDetailResponse } from '~/types/api'

definePageMeta({ middleware: 'auth' })

const route = useRoute()
const api = useApi()
const id = computed(() => String(route.params.id))

const { data, refresh } = await useAsyncData(
  () => `ticket-${id.value}`,
  () => api.get<TicketDetailResponse>(`/tickets/${encodeURIComponent(id.value)}`),
)

const ticket = computed(() => data.value?.ticket)
useHead(() => ({ title: ticket.value ? `Phiếu #${ticket.value.id} - ${ticket.value.title}` : 'Phiếu hỗ trợ' }))

const replyBody = ref('')
const sending = ref(false)
const toggling = ref(false)
const errorMsg = ref('')

async function sendMessage() {
  if (!replyBody.value.trim()) return
  errorMsg.value = ''
  sending.value = true
  try {
    await api.post(`/tickets/${encodeURIComponent(id.value)}/messages`, { body: replyBody.value.trim() })
    replyBody.value = ''
    await refresh()
  } catch (err: unknown) {
    errorMsg.value = err instanceof Error ? err.message : 'Không thể gửi phản hồi'
  } finally {
    sending.value = false
  }
}

async function toggleOpen() {
  if (!ticket.value) return
  toggling.value = true
  try {
    await api.post(`/tickets/${ticket.value.id}/${ticket.value.is_open ? 'close' : 'open'}`, {})
    await refresh()
  } finally {
    toggling.value = false
  }
}
</script>

<template>
  <div v-if="ticket">
    <div class="ticket-head">
      <div>
        <h2>#{{ ticket.id }} · {{ ticket.title }}</h2>
        <div class="ticket-meta">
          Người gửi: <UserLink :username="ticket.user_username" /> ·
          {{ new Date(ticket.time).toLocaleString('vi-VN') }} ·
          <b>{{ ticket.is_open ? 'Đang mở' : 'Đã đóng' }}</b>
          <template v-if="ticket.linked_item">
            · Liên kết: <NuxtLink :to="ticket.linked_item">{{ ticket.linked_item }}</NuxtLink>
          </template>
        </div>
      </div>
      <div class="ticket-actions">
        <NuxtLink to="/tickets">&larr; Danh sách phiếu</NuxtLink>
        <button type="button" :disabled="toggling" @click="toggleOpen">
          {{ ticket.is_open ? 'Đóng phiếu' : 'Mở lại' }}
        </button>
      </div>
    </div>
    <hr />

    <div id="content-body">
      <div class="ticket-messages">
        <div v-for="m in data?.messages ?? []" :key="m.id" class="ticket-msg">
          <div class="ticket-msg__head">
            <UserLink :username="m.user_username" />
            <span>{{ new Date(m.time).toLocaleString('vi-VN') }}</span>
          </div>
          <div class="ticket-msg__body">{{ m.body }}</div>
        </div>
        <p v-if="!(data?.messages.length)" style="opacity: 0.75">Chưa có tin nhắn nào.</p>
      </div>

      <p v-if="errorMsg" class="ticket-err">{{ errorMsg }}</p>

      <form v-if="ticket.is_open" class="ticket-reply" @submit.prevent="sendMessage">
        <textarea v-model="replyBody" rows="3" placeholder="Viết phản hồi..." required />
        <button type="submit" :disabled="sending">{{ sending ? 'Đang gửi...' : 'Gửi phản hồi' }}</button>
      </form>
      <p v-else style="opacity: 0.75; margin-top: 12px">Phiếu đã đóng. Nhấn "Mở lại" để tiếp tục trao đổi.</p>
    </div>
  </div>
</template>

<style scoped>
.ticket-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}

.ticket-meta {
  font-size: 13px;
  opacity: 0.85;
}

.ticket-actions {
  display: flex;
  align-items: center;
  gap: 10px;
}

.ticket-messages {
  display: grid;
  gap: 10px;
  margin-bottom: 14px;
}

.ticket-msg {
  border: 1px solid rgba(128, 128, 128, 0.3);
  border-radius: 4px;
  padding: 10px 12px;
}

.ticket-msg__head {
  display: flex;
  justify-content: space-between;
  font-size: 12.5px;
  opacity: 0.8;
  margin-bottom: 6px;
}

.ticket-msg__body {
  white-space: pre-wrap;
}

.ticket-reply {
  display: grid;
  gap: 8px;
  justify-items: start;
}

.ticket-reply textarea {
  width: 100%;
  box-sizing: border-box;
  padding: 8px;
  font: inherit;
}

.ticket-err {
  color: #b42318;
  font-size: 13px;
}
</style>
