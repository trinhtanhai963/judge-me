<script setup lang="ts">
import type { TicketItem } from '~/types/api'

useHead({ title: 'Phiếu hỗ trợ' })
definePageMeta({ middleware: 'auth' })

const api = useApi()
const route = useRoute()
const router = useRouter()

const statusFilter = ref<'all' | 'open' | 'closed'>('all')
const { data, pending, refresh } = await useAsyncData(
  'tickets-list',
  () => api.get<{ tickets: TicketItem[] }>('/tickets', { status: statusFilter.value }),
  { watch: [statusFilter] },
)

const problemQuery = typeof route.query.problem === 'string' ? route.query.problem.trim() : ''
const title = ref(problemQuery ? `Báo lỗi đề bài ${problemQuery}` : '')
const body = ref('')
const linkedItem = ref(problemQuery ? `/problems/${problemQuery}` : '')
const creating = ref(false)
const errorMsg = ref('')

async function createTicket() {
  if (!title.value.trim()) return
  errorMsg.value = ''
  creating.value = true
  try {
    const res = await api.post<{ ticket: TicketItem }>('/tickets', {
      title: title.value.trim(),
      body: body.value.trim(),
      linked_item: linkedItem.value.trim() || null,
    })
    title.value = ''
    body.value = ''
    linkedItem.value = ''
    await router.push(`/tickets/${res.ticket.id}`)
  } catch (err: unknown) {
    errorMsg.value = err instanceof Error ? err.message : 'Không thể tạo phiếu hỗ trợ'
  } finally {
    creating.value = false
  }
}
</script>

<template>
  <div>
    <h2>Phiếu hỗ trợ</h2>
    <hr />

    <div id="content-body">
      <div class="ticket-layout">
        <div class="ticket-list-panel">
          <div class="ticket-toolbar">
            <span>Lọc trạng thái:</span>
            <select v-model="statusFilter" @change="() => refresh()">
              <option value="all">Tất cả</option>
              <option value="open">Đang mở</option>
              <option value="closed">Đã đóng</option>
            </select>
          </div>

          <div class="h-scrollable-table">
            <table class="table striped" style="width: 100%">
              <thead>
                <tr>
                  <th>#</th>
                  <th>Tiêu đề</th>
                  <th>Người gửi</th>
                  <th>Trạng thái</th>
                  <th>Thời gian</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="t in data?.tickets ?? []" :key="t.id">
                  <td>{{ t.id }}</td>
                  <td>
                    <NuxtLink :to="`/tickets/${t.id}`"><b>{{ t.title }}</b></NuxtLink>
                  </td>
                  <td><UserLink :username="t.user_username" /></td>
                  <td>
                    <span :class="t.is_open ? 'ticket-open' : 'ticket-closed'">
                      {{ t.is_open ? 'Đang mở' : 'Đã đóng' }}
                    </span>
                  </td>
                  <td>{{ new Date(t.time).toLocaleString('vi-VN') }}</td>
                </tr>
                <tr v-if="!pending && !(data?.tickets.length)">
                  <td colspan="5" style="text-align: center; padding: 18px">Chưa có phiếu hỗ trợ nào.</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>

        <form class="ticket-create-panel" @submit.prevent="createTicket">
          <h4>Tạo phiếu hỗ trợ mới</h4>
          <p v-if="errorMsg" class="ticket-err">{{ errorMsg }}</p>
          <label>
            <span>Tiêu đề *</span>
            <input v-model="title" type="text" required maxlength="200" placeholder="Ví dụ: Lỗi chấm bài #123" />
          </label>
          <label>
            <span>Liên kết liên quan (tùy chọn)</span>
            <input v-model="linkedItem" type="text" placeholder="/submissions/123 hoặc /problems/aplusb" />
          </label>
          <label>
            <span>Nội dung chi tiết</span>
            <textarea v-model="body" rows="4" placeholder="Mô tả vấn đề bạn gặp phải..." />
          </label>
          <button type="submit" :disabled="creating">{{ creating ? 'Đang gửi...' : 'Gửi phiếu hỗ trợ' }}</button>
        </form>
      </div>
    </div>
  </div>
</template>

<style scoped>
.ticket-layout {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 320px;
  gap: 18px;
}

.ticket-toolbar {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 10px;
  font-size: 13.5px;
}

.ticket-create-panel {
  display: grid;
  gap: 10px;
  align-content: start;
  border: 1px solid rgba(128, 128, 128, 0.3);
  border-radius: 4px;
  padding: 14px;
}

.ticket-create-panel h4 {
  margin: 0;
}

.ticket-create-panel label {
  display: grid;
  gap: 4px;
  font-size: 13px;
}

.ticket-create-panel input,
.ticket-create-panel textarea {
  width: 100%;
  box-sizing: border-box;
  padding: 6px 8px;
  font: inherit;
}

.ticket-open {
  color: #173;
  font-weight: 700;
}

.ticket-closed {
  opacity: 0.7;
}

.ticket-err {
  color: #b42318;
  font-size: 13px;
  margin: 0;
}

.ticket-list-panel,
.ticket-create-panel {
  min-width: 0;
}

@media (max-width: 860px) {
  .ticket-layout {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
