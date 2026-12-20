<script setup lang="ts">
import { ApiRequestError } from '~/composables/useApi'

useHead({ title: 'Đặt lại mật khẩu' })
definePageMeta({ middleware: 'guest' })

const route = useRoute()
const { resetPassword } = useAuth()

const token = computed(() => route.query.token as string || '')
const password = ref('')
const passwordConfirm = ref('')
const errorMsg = ref('')
const successMsg = ref('')
const pending = ref(false)

const localError = computed(() => {
  if (!token.value) return 'Token không hợp lệ hoặc đã hết hạn.'
  if (password.value && password.value.length < 8) return 'Mật khẩu tối thiểu 8 ký tự'
  if (new TextEncoder().encode(password.value).length > 72) return 'Mật khẩu tối đa 72 byte'
  if (passwordConfirm.value && password.value !== passwordConfirm.value) return 'Hai mật khẩu không khớp'
  return ''
})

async function onSubmit() {
  if (localError.value || !token.value) return
  errorMsg.value = ''
  successMsg.value = ''
  pending.value = true
  try {
    await resetPassword(token.value, password.value)
    successMsg.value = 'Đặt lại mật khẩu thành công!'
  } catch (err) {
    errorMsg.value =
      err instanceof ApiRequestError
        ? err.message
        : err instanceof Error
          ? err.message
          : 'Không thể đặt lại mật khẩu, thử lại sau'
  } finally {
    pending.value = false
  }
}
</script>

<template>
  <div>
    <h2>Đặt lại mật khẩu</h2>
    <hr />

    <div id="content-body" style="text-align: center">
      <div id="center-float">
        <div v-if="!token" class="alert alert-danger" style="margin-bottom: 20px;">
          Token không hợp lệ hoặc đã hết hạn. <NuxtLink to="/forgot-password">Yêu cầu đặt lại mật khẩu mới</NuxtLink>
        </div>
        
        <form v-else id="edit-form" class="form-area" @submit.prevent="onSubmit">
          <div v-if="errorMsg || localError" id="form-errors">
            <p class="error">{{ errorMsg || localError }}</p>
          </div>
          <div v-if="successMsg" class="alert alert-success" style="margin-bottom: 15px;">
            <p>{{ successMsg }} <NuxtLink to="/login">Đăng nhập ngay</NuxtLink></p>
          </div>

          <template v-if="!successMsg">
            <div class="block-header">
              Mật khẩu mới
            </div>
            <span class="fullwidth">
              <input v-model="password" type="password" name="password" autocomplete="new-password" required />
            </span>

            <div class="block-header">
              Xác nhận mật khẩu mới
            </div>
            <span class="fullwidth">
              <input v-model="passwordConfirm" type="password" name="password_confirm" autocomplete="new-password" required />
            </span>

            <hr />
            <button style="float: right" type="submit" :disabled="pending || !!localError">Đặt lại mật khẩu!</button>
          </template>
        </form>
      </div>
    </div>
  </div>
</template>

<style>
.block-header {
  color: #555;
  font-size: 1.1em;
  font-weight: 600;
  padding-bottom: 0.2em;
  padding-left: 2px;
  margin-top: 0.75em;
  text-align: left;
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
</style>
