<script setup lang="ts">
interface ImpersonationState {
  impersonating: boolean
  actor_id?: number
  actor_username?: string
  target_username?: string
  reason?: string
  expires_at?: string
}

const api = useApi()
const { user, fetchMe } = useAuth()

const state = ref<ImpersonationState>({ impersonating: false })
const stopping = ref(false)
const errorMsg = ref('')

async function refreshStatus() {
  if (!user.value) {
    state.value = { impersonating: false }
    return
  }
  try {
    state.value = await api.get<ImpersonationState>('/auth/impersonation')
  } catch {
    state.value = { impersonating: false }
  }
}

async function stopImpersonating() {
  if (stopping.value) return
  stopping.value = true
  errorMsg.value = ''
  try {
    const res = await api.post<{ stopped: boolean; restored: boolean }>('/admin/impersonate/stop')
    state.value = { impersonating: false }
    await fetchMe()
    await navigateTo(res.restored ? '/admin/users' : '/login')
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : 'Không thể thoát phiên mạo danh'
  } finally {
    stopping.value = false
  }
}

const formattedExpiry = computed(() => {
  if (!state.value.expires_at) return ''
  const d = new Date(state.value.expires_at)
  return Number.isNaN(d.getTime()) ? '' : d.toLocaleTimeString('vi-VN')
})

onMounted(refreshStatus)
watch(() => user.value?.username, () => {
  void refreshStatus()
})
</script>

<template>
  <div v-if="state.impersonating" class="impersonate-banner" role="alert">
    <div class="impersonate-banner__text">
      <strong>Đang mạo danh tài khoản:</strong>
      Bạn (<code>{{ state.actor_username }}</code>) đang thao tác với quyền của
      <code>{{ state.target_username }}</code>.
      <span v-if="state.reason"> Lý do: "{{ state.reason }}".</span>
      <span v-if="formattedExpiry"> Hết hạn lúc {{ formattedExpiry }}.</span>
      <span v-if="errorMsg" class="impersonate-banner__error"> {{ errorMsg }}</span>
    </div>
    <button
      type="button"
      class="impersonate-banner__btn"
      :disabled="stopping"
      @click="stopImpersonating"
    >
      {{ stopping ? 'Đang thoát...' : 'Thoát phiên mạo danh' }}
    </button>
  </div>
</template>

<style scoped>
.impersonate-banner {
  position: sticky;
  top: 0;
  z-index: 1000;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 10px 16px;
  background: #b45309;
  color: #fffbeb;
  border-bottom: 2px solid #78350f;
  font-size: 0.92rem;
}

.impersonate-banner code {
  background: rgba(0, 0, 0, 0.2);
  color: #fff;
  padding: 1px 5px;
  border-radius: 3px;
}

.impersonate-banner__error {
  color: #fecaca;
  font-weight: 600;
}

.impersonate-banner__btn {
  padding: 5px 12px;
  background: #fffbeb;
  color: #78350f;
  border: 1px solid #78350f;
  border-radius: 4px;
  font-weight: 600;
  cursor: pointer;
}

.impersonate-banner__btn:disabled {
  opacity: 0.65;
  cursor: wait;
}
</style>
