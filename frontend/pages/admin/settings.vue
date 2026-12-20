<script setup lang="ts">
import type { AdminSettings } from '~/types/api'

useHead({ title: 'Cài đặt hệ thống' })

const api = useApi()
const toast = useToast()

const { data, pending, error, refresh } = await useAsyncData<AdminSettings>('admin-settings', () =>
  api.get('/admin/settings'),
)

const form = reactive({
  site_name: 'judge-me',
  site_url: 'http://localhost:8080',
  site_default_language: 'vi',
  require_email_verified: false,
  judge_min_time_limit: 0.1,
  judge_max_time_limit: 10.0,
  judge_min_memory_limit: 16384,
  judge_max_memory_limit: 1048576,
  judge_min_points: 0,
  smtp_host: '',
  smtp_port: 587,
  smtp_username: '',
  smtp_password: '',
  clear_smtp_password: false,
})

const passwordSet = ref(false)
const saving = ref(false)
const testRecipient = ref('')
const testingEmail = ref(false)

function hydrate(s: AdminSettings | null | undefined) {
  if (!s) return
  form.site_name = s.site_name
  form.site_url = s.site_url
  form.site_default_language = s.site_default_language
  form.require_email_verified = s.require_email_verified
  form.judge_min_time_limit = s.judge_min_time_limit
  form.judge_max_time_limit = s.judge_max_time_limit
  form.judge_min_memory_limit = s.judge_min_memory_limit
  form.judge_max_memory_limit = s.judge_max_memory_limit
  form.judge_min_points = s.judge_min_points
  form.smtp_host = s.smtp_host
  form.smtp_port = s.smtp_port
  form.smtp_username = s.smtp_username
  form.smtp_password = ''
  form.clear_smtp_password = false
  passwordSet.value = s.smtp_password_set
}

hydrate(data.value)
watch(data, (val) => hydrate(val))

async function saveSettings() {
  saving.value = true
  try {
    const payload: Record<string, unknown> = {
      site_name: form.site_name.trim(),
      site_url: form.site_url.trim(),
      site_default_language: form.site_default_language.trim(),
      require_email_verified: form.require_email_verified,
      judge_min_time_limit: Number(form.judge_min_time_limit),
      judge_max_time_limit: Number(form.judge_max_time_limit),
      judge_min_memory_limit: Number(form.judge_min_memory_limit),
      judge_max_memory_limit: Number(form.judge_max_memory_limit),
      judge_min_points: Number(form.judge_min_points),
      smtp_host: form.smtp_host.trim(),
      smtp_port: Number(form.smtp_port) || 587,
      smtp_username: form.smtp_username.trim(),
      clear_smtp_password: form.clear_smtp_password,
    }
    if (form.smtp_password !== '') {
      payload.smtp_password = form.smtp_password
    }
    const updated = await api.put<AdminSettings>('/admin/settings', payload)
    data.value = updated
    hydrate(updated)
    toast.add({ title: 'Đã lưu cài đặt hệ thống', color: 'success' })
  } catch (caught: unknown) {
    toast.add({
      title: 'Không thể lưu cài đặt',
      description: caught instanceof Error ? caught.message : undefined,
      color: 'error',
    })
  } finally {
    saving.value = false
  }
}

async function sendTestEmail() {
  const to = testRecipient.value.trim()
  if (!to) return
  testingEmail.value = true
  try {
    await api.post('/admin/settings/test-email', { to })
    toast.add({ title: 'Đã gửi email kiểm tra', description: to, color: 'success' })
  } catch (caught: unknown) {
    toast.add({
      title: 'Gửi email thất bại',
      description: caught instanceof Error ? caught.message : undefined,
      color: 'error',
    })
  } finally {
    testingEmail.value = false
  }
}
</script>

<template>
  <div>
    <AdminPageHeader
      title="Cài đặt hệ thống"
      description="Lưu trong DB, ưu tiên hơn .env."
    >
      <template #actions>
        <UButton
          icon="i-lucide-refresh-cw"
          color="neutral"
          variant="outline"
          size="sm"
          label="Tải lại"
          :loading="pending"
          @click="() => refresh()"
        />
        <UButton
          icon="i-lucide-save"
          color="primary"
          size="sm"
          label="Lưu cài đặt"
          :loading="saving"
          @click="saveSettings"
        />
      </template>
    </AdminPageHeader>

    <UAlert v-if="error" color="error" variant="soft" title="Không thể tải cài đặt" :description="error.message" class="mb-4" />

    <form v-if="data" class="settings-grid" @submit.prevent="saveSettings">
      <section class="adm-card settings-section">
        <div class="settings-section__head">
          <h2>Hệ thống &amp; Xác thực</h2>
        </div>
        <div class="settings-fields settings-fields--2">
          <UFormField label="Tên hệ thống (SITE_NAME)" required>
            <UInput v-model="form.site_name" placeholder="judge-me" class="w-full" required />
          </UFormField>
          <UFormField label="URL gốc (SITE_URL)" required hint="Link gốc cho email xác thực">
            <UInput v-model="form.site_url" placeholder="https://oj.example.com" class="w-full" required />
          </UFormField>
          <UFormField label="Ngôn ngữ mặc định" required>
            <select v-model="form.site_default_language" class="settings-select">
              <option value="vi">Tiếng Việt (vi)</option>
              <option value="en">English (en)</option>
            </select>
          </UFormField>
          <div class="settings-checkbox-wrap">
            <label class="settings-checkbox">
              <UCheckbox v-model="form.require_email_verified" />
              <span>
                <strong>Bắt buộc xác thực email</strong>
                <small>Chỉ bật sau khi gửi thử SMTP thành công.</small>
              </span>
            </label>
          </div>
        </div>
      </section>

      <section class="adm-card settings-section">
        <div class="settings-section__head">
          <h2>Giới hạn tạo / sửa bài tập</h2>
        </div>
        <div class="settings-fields settings-fields--3">
          <UFormField label="Time limit tối thiểu (giây)" required>
            <UInput v-model.number="form.judge_min_time_limit" type="number" step="0.05" min="0.01" class="w-full" required />
          </UFormField>
          <UFormField label="Time limit tối đa (giây)" required>
            <UInput v-model.number="form.judge_max_time_limit" type="number" step="0.1" min="0.1" class="w-full" required />
          </UFormField>
          <UFormField label="Điểm tối thiểu (Min points)" required>
            <UInput v-model.number="form.judge_min_points" type="number" step="0.5" min="0" class="w-full" required />
          </UFormField>
          <UFormField label="Memory limit tối thiểu (KB)" required>
            <UInput v-model.number="form.judge_min_memory_limit" type="number" step="1024" min="1" class="w-full" required />
          </UFormField>
          <UFormField label="Memory limit tối đa (KB)" required>
            <UInput v-model.number="form.judge_max_memory_limit" type="number" step="1024" min="1" class="w-full" required />
          </UFormField>
        </div>
      </section>

      <section class="adm-card settings-section">
        <div class="settings-section__head">
          <div class="settings-head-row">
            <div>
              <h2>SMTP Mail</h2>
            </div>
            <span class="adm-pill" :data-tone="passwordSet ? 'success' : 'neutral'">
              {{ passwordSet ? 'Đã đặt' : 'Chưa đặt' }}
            </span>
          </div>
        </div>

        <div class="settings-fields settings-fields--2">
          <UFormField label="SMTP Host">
            <UInput v-model="form.smtp_host" placeholder="smtp.gmail.com" class="w-full" />
          </UFormField>
          <UFormField label="SMTP Port" required>
            <UInput v-model.number="form.smtp_port" type="number" min="1" max="65535" class="w-full" required />
          </UFormField>
          <UFormField label="SMTP Username / Email gửi">
            <UInput v-model="form.smtp_username" placeholder="noreply@example.com" class="w-full" />
          </UFormField>
          <UFormField
            label="SMTP Password / App Password"
            :hint="passwordSet ? 'Để trống để giữ nguyên' : ''"
          >
            <UInput
              v-model="form.smtp_password"
              type="password"
              autocomplete="new-password"
              :placeholder="passwordSet ? '••••••••' : 'Mật khẩu SMTP'"
              :disabled="form.clear_smtp_password"
              class="w-full"
            />
          </UFormField>
        </div>

        <div v-if="passwordSet" class="settings-clear-pass">
          <label class="settings-checkbox settings-checkbox--inline">
            <UCheckbox v-model="form.clear_smtp_password" />
            <span>Xóa mật khẩu SMTP hiện tại</span>
          </label>
        </div>

        <div class="settings-test-mail">
          <UFormField label="Email thử nghiệm">
            <div class="settings-test-row">
              <UInput v-model="testRecipient" type="email" placeholder="nguoi-nhan@example.com" class="w-full" />
              <UButton
                type="button"
                icon="i-lucide-send"
                color="neutral"
                variant="outline"
                label="Gửi email thử"
                :loading="testingEmail"
                :disabled="!testRecipient.trim()"
                @click="sendTestEmail"
              />
            </div>
          </UFormField>
        </div>
      </section>

      <div class="settings-footer">
        <UButton type="submit" icon="i-lucide-save" color="primary" label="Lưu cài đặt" :loading="saving" />
      </div>
    </form>
  </div>
</template>

<style scoped>
.settings-grid {
  display: grid;
  gap: 14px;
}

.settings-section {
  padding: 16px 18px;
}

.settings-section__head {
  margin-bottom: 14px;
  border-bottom: 1px solid var(--ui-border);
  padding-bottom: 10px;
}

.settings-section__head h2 {
  margin: 0;
  color: var(--ui-text-highlighted);
  font-size: 15px;
  font-weight: 600;
}

.settings-section__head p {
  margin: 3px 0 0;
  color: var(--ui-text-muted);
  font-size: 12.5px;
}

.settings-head-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}

.settings-fields {
  display: grid;
  gap: 12px 14px;
}

.settings-fields--2 {
  grid-template-columns: repeat(2, minmax(0, 1fr));
}

.settings-fields--3 {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}

.settings-select {
  width: 100%;
  height: 36px;
  border: 1px solid var(--ui-border-accented);
  border-radius: 6px;
  outline: 0;
  background: var(--ui-bg);
  padding: 0 10px;
  color: var(--ui-text);
  font: inherit;
  font-size: 13.5px;
}

.settings-select:focus {
  border-color: var(--ui-primary);
}

.settings-checkbox-wrap {
  display: flex;
  align-items: end;
}

.settings-checkbox {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  width: 100%;
  border: 1px solid var(--ui-border);
  border-radius: 6px;
  padding: 9px 12px;
  cursor: pointer;
}

.settings-checkbox strong,
.settings-checkbox small {
  display: block;
}

.settings-checkbox strong {
  color: var(--ui-text-highlighted);
  font-size: 13.5px;
}

.settings-checkbox small {
  margin-top: 2px;
  color: var(--ui-text-muted);
  font-size: 12px;
}

.settings-checkbox--inline {
  width: auto;
  display: inline-flex;
  align-items: center;
  border: 0;
  padding: 0;
  margin-top: 10px;
  font-size: 13px;
  color: var(--ui-text-muted);
}

.settings-clear-pass {
  margin-top: 4px;
}

.settings-test-mail {
  margin-top: 14px;
  border-top: 1px dashed var(--ui-border);
  padding-top: 12px;
}

.settings-test-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: 8px;
  max-width: 520px;
}

.settings-footer {
  display: flex;
  justify-content: flex-end;
}

@media (max-width: 820px) {
  .settings-fields--2,
  .settings-fields--3 {
    grid-template-columns: 1fr;
  }
  .settings-head-row {
    flex-direction: column;
  }
}
</style>
