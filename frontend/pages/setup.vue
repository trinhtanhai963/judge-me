<script setup lang="ts">
useHead({ title: 'Thiết lập lần đầu' })

const api = useApi()
const router = useRouter()
const { fetchMe } = useAuth()
const needsSetup = useState<boolean | null>('setup:needs', () => null)

const { data: statusData } = await useAsyncData('setup-status', () =>
  api.get<{ needs_setup: boolean; site_name: string; site_url: string }>('/setup/status'),
)

if (statusData.value && !statusData.value.needs_setup) {
  needsSetup.value = false
  await navigateTo('/')
}

const form = reactive({
  site_name: statusData.value?.site_name || 'judge-me',
  site_url: statusData.value?.site_url || 'http://localhost:8080',
  username: '',
  email: '',
  display_name: '',
  password: '',
  confirm_password: '',
})

const errorMsg = ref('')
const pending = ref(false)

async function onSubmit() {
  errorMsg.value = ''
  if (form.password.length < 8) {
    errorMsg.value = 'Mật khẩu phải có ít nhất 8 ký tự.'
    return
  }
  if (form.password !== form.confirm_password) {
    errorMsg.value = 'Mật khẩu xác nhận không khớp.'
    return
  }

  pending.value = true
  try {
    await api.post('/setup', {
      site_name: form.site_name.trim(),
      site_url: form.site_url.trim(),
      username: form.username.trim(),
      email: form.email.trim(),
      display_name: form.display_name.trim(),
      password: form.password,
    })
    needsSetup.value = false
    await fetchMe()
    await router.replace('/admin')
  } catch (err: unknown) {
    errorMsg.value = err instanceof Error ? err.message : 'Không thể hoàn tất thiết lập'
  } finally {
    pending.value = false
  }
}
</script>

<template>
  <div class="setup-wrap">
    <div class="setup-card">
      <div class="setup-head">
        <h2>Thiết lập hệ thống lần đầu</h2>
        <p>Tạo tài khoản quản trị viên đầu tiên (Superuser) và thông tin trang. Chỉ thực hiện một lần khi cơ sở dữ liệu còn trống.</p>
      </div>

      <div v-if="errorMsg" class="setup-error">
        {{ errorMsg }}
      </div>

      <form class="setup-form" @submit.prevent="onSubmit">
        <div class="setup-grid">
          <label class="setup-field">
            <span>Tên trang (SITE_NAME)</span>
            <input v-model="form.site_name" type="text" required placeholder="judge-me" />
          </label>
          <label class="setup-field">
            <span>URL gốc (SITE_URL)</span>
            <input v-model="form.site_url" type="url" required placeholder="http://localhost:8080" />
          </label>
        </div>

        <hr />

        <div class="setup-grid">
          <label class="setup-field">
            <span>Tên đăng nhập Admin *</span>
            <input v-model="form.username" type="text" required autocomplete="username" placeholder="admin" />
          </label>
          <label class="setup-field">
            <span>Email *</span>
            <input v-model="form.email" type="email" required autocomplete="email" placeholder="admin@example.com" />
          </label>
        </div>

        <label class="setup-field">
          <span>Tên hiển thị</span>
          <input v-model="form.display_name" type="text" placeholder="Quản trị viên (tùy chọn)" />
        </label>

        <div class="setup-grid">
          <label class="setup-field">
            <span>Mật khẩu (tối thiểu 8 ký tự) *</span>
            <input v-model="form.password" type="password" required minlength="8" autocomplete="new-password" />
          </label>
          <label class="setup-field">
            <span>Nhập lại mật khẩu *</span>
            <input v-model="form.confirm_password" type="password" required minlength="8" autocomplete="new-password" />
          </label>
        </div>

        <div class="setup-actions">
          <button type="submit" :disabled="pending">
            {{ pending ? 'Đang khởi tạo...' : 'Tạo Admin & Vào trang quản trị' }}
          </button>
        </div>
      </form>
    </div>
  </div>
</template>

<style scoped>
.setup-wrap {
  max-width: 640px;
  margin: 24px auto;
}

.setup-card {
  border: 1px solid #d5dbe3;
  border-radius: 6px;
  background: #fff;
  padding: 22px 24px;
}

.setup-head h2 {
  margin: 0 0 6px;
}

.setup-head p {
  margin: 0 0 16px;
  color: #5a6577;
  font-size: 13.5px;
  line-height: 1.5;
}

.setup-error {
  margin-bottom: 14px;
  border: 1px solid #f5b8b8;
  border-radius: 4px;
  background: #fff3f3;
  padding: 10px 12px;
  color: #b42318;
  font-size: 13.5px;
}

.setup-form {
  display: grid;
  gap: 12px;
}

.setup-form hr {
  margin: 4px 0;
  border: 0;
  border-top: 1px solid #e5e9f0;
}

.setup-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

.setup-field {
  display: grid;
  gap: 5px;
  font-size: 13px;
}

.setup-field span {
  font-weight: 600;
  color: #2f3a4a;
}

.setup-field input {
  width: 100%;
  box-sizing: border-box;
  border: 1px solid #c9d1dc;
  border-radius: 4px;
  padding: 7px 10px;
  font: inherit;
  font-size: 13.5px;
}

.setup-actions {
  display: flex;
  justify-content: flex-end;
  margin-top: 6px;
}

.setup-actions button {
  border: 0;
  border-radius: 4px;
  background: #1b6ec2;
  padding: 9px 16px;
  color: #fff;
  font: inherit;
  font-weight: 600;
  cursor: pointer;
}

.setup-actions button:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

@media (max-width: 600px) {
  .setup-grid {
    grid-template-columns: 1fr;
  }
}
</style>
