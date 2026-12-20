<script setup lang="ts">
import { ApiRequestError } from '~/composables/useApi'

// Port of vnoj/templates/registration/registration_form.html. The original is
// centred in #center-float with `.block-header` labels above full-width
// inputs; the fields the Go backend does not accept yet (full name, timezone,
// default language, organizations) are left out rather than faked.
// ponytail: three fields only. Add the rest when /auth/register takes them.
useHead({ title: 'Đăng ký' })
definePageMeta({ middleware: 'guest' })

const { register } = useAuth()

// Same rule the backend enforces in handlers/auth.go:33, checked here so the
// user sees it before a round trip.
const USERNAME_RE = /^[a-zA-Z0-9_]{3,30}$/

const username = ref('')
const email = ref('')
const password = ref('')
const password2 = ref('')
const displayName = ref('')
const timezone = ref('')
const languageId = ref('')
const languages = ref<any[]>([])
const timezones = ref<string[]>([])
const errorMsg = ref('')
const pending = ref(false)
const showPassReq = ref(false)

const api = useApi()

onMounted(async () => {
  try {
    const res = await api.get<{ languages: any[] }>('/languages')
    languages.value = res.languages
    if (languages.value.length > 0) {
      languageId.value = 'PY3'
    }
  } catch (e) {
    console.error('Failed to load languages', e)
  }
  
  try {
    timezones.value = Intl.supportedValuesOf('timeZone')
    timezone.value = Intl.DateTimeFormat().resolvedOptions().timeZone
  } catch (e) {
    console.error('Timezone not supported', e)
  }
})

const localError = computed(() => {
  if (username.value && !USERNAME_RE.test(username.value)) {
    return 'Tên đăng nhập: 3-30 ký tự, chỉ chữ, số và dấu gạch dưới'
  }
  if (password.value && password.value.length < 8) return 'Mật khẩu tối thiểu 8 ký tự'
  // bcrypt truncates past 72 bytes, so the backend rejects longer passwords.
  if (new TextEncoder().encode(password.value).length > 72) return 'Mật khẩu tối đa 72 byte'
  if (password2.value && password.value !== password2.value) return 'Hai mật khẩu không khớp'
  return ''
})

async function onSubmit() {
  if (localError.value) return
  errorMsg.value = ''
  pending.value = true
  try {
    await register(username.value, email.value, password.value, displayName.value, timezone.value, languageId.value)
    await navigateTo(`/check-email?email=${encodeURIComponent(email.value)}`)
  } catch (err) {
    errorMsg.value =
      err instanceof ApiRequestError && err.status === 409
        ? 'Tên đăng nhập hoặc email đã được sử dụng'
        : err instanceof Error
          ? err.message
          : 'Không thể đăng ký, thử lại sau'
  } finally {
    pending.value = false
  }
}
</script>

<template>
  <div>
    <h2>Đăng ký</h2>
    <hr />

    <div id="content-body" style="text-align: center">
      <div id="center-float">
        <form id="edit-form" class="form-area" @submit.prevent="onSubmit">
          <div v-if="errorMsg || localError" id="form-errors">
            <p class="error">{{ errorMsg || localError }}</p>
          </div>

          <div class="block-header">
            Họ và tên
            <small>(có thể bỏ trống)</small>
          </div>
          <span class="fullwidth">
            <input v-model="displayName" type="text" name="display_name" autocomplete="name" />
          </span>

          <div class="block-header">Tên truy cập</div>
          <span class="fullwidth">
            <input v-model="username" type="text" name="username" autocomplete="username" required />
          </span>

          <div class="block-header">
            Email
            <small>(nên dùng nhà cung cấp phổ biến, ví dụ gmail)</small>
          </div>
          <span class="fullwidth">
            <input v-model="email" type="email" name="email" autocomplete="email" required />
          </span>

          <div class="block-header">
            Mật khẩu
            <small>(<a href="#" class="pass-req-link" @click.prevent="showPassReq = !showPassReq">?</a>)</small>
          </div>
          <div v-show="showPassReq" class="pass-req alert alert-info">
            <ul>
              <li>Mật khẩu tối thiểu 8 ký tự.</li>
              <li>Mật khẩu tối đa 72 byte.</li>
            </ul>
          </div>
          <span class="fullwidth">
            <input v-model="password" type="password" name="password1" autocomplete="new-password" required />
          </span>

          <div class="block-header">
            Mật khẩu<sup style="font-size: 0.7em; padding-left: 0.2em">2</sup>
            <small>(nhập lại để xác nhận)</small>
          </div>
          <span class="fullwidth">
            <input v-model="password2" type="password" name="password2" autocomplete="new-password" required />
          </span>

          <div class="block-header">
            Múi giờ
            <small>(chọn thành phố gần bạn nhất)</small>
          </div>
          <span class="fullwidth">
            <select v-model="timezone" style="width: 100%">
              <option v-for="tz in timezones" :key="tz" :value="tz">{{ tz }}</option>
            </select>
          </span>
          <div style="text-align: right; margin-top: 2px;">
            <small>hoặc <a href="#">chọn từ bản đồ</a></small>
          </div>

          <div class="block-header">Ngôn ngữ mặc định</div>
          <span class="fullwidth">
            <select v-model="languageId" style="width: 100%">
              <option v-for="lang in languages" :key="lang.id" :value="lang.key">{{ lang.name }}</option>
            </select>
          </span>

          <hr />
          <button style="float: right" type="submit" :disabled="pending || !!localError">Đăng ký!</button>
          
          <div style="clear: both; margin-top: 15px; text-align: left; font-size: 0.9em;">
            Với việc đăng ký tài khoản, bạn đã đồng ý với <a href="/terms">Điều khoản & Điều kiện</a>.
          </div>
        </form>
      </div>
    </div>
  </div>
</template>

<!-- Page-scoped rules from the {% block media %} <style> in
     vnoj/templates/registration/registration_form.html:36-99. The form is
     styled inline upstream, not in style.scss, so the block headers and
     full-width inputs need these carried across. -->
<style>
.block-header {
  color: #555;
  font-size: 1.1em;
  font-weight: 600;
  padding-bottom: 0.2em;
  padding-left: 2px;
  margin-top: 0.75em;
}

.fullwidth {
  display: block;
  overflow: hidden;
}

.fullwidth input {
  width: 100%;
}

#edit-form {
  border: unset;
  background: unset;
}

#center-float {
  display: inline-block;
  text-align: initial;
  max-width: 100%;
  width: 450px;
}

.pass-req {
  padding: 0;
}

small {
  font-size: 0.7em;
  padding-left: 0.6em;
}
</style>
