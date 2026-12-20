<script setup lang="ts">
import { ApiRequestError } from '~/composables/useApi'

useHead({ title: 'Xác thực Email' })

const route = useRoute()
const { verifyEmail, resendVerification } = useAuth()

const token = computed(() => route.query.token as string || '')
const verifying = ref(true)
const success = ref(false)
const errorMsg = ref('')

const resendEmail = ref('')
const resending = ref(false)
const resendSuccess = ref('')
const resendError = ref('')

onMounted(async () => {
  if (!token.value) {
    verifying.value = false
    errorMsg.value = 'Token không hợp lệ hoặc đã hết hạn.'
    return
  }

  try {
    await verifyEmail(token.value)
    success.value = true
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : 'Token không hợp lệ hoặc đã hết hạn.'
  } finally {
    verifying.value = false
  }
})

async function onResend() {
  resendError.value = ''
  resendSuccess.value = ''
  resending.value = true
  try {
    await resendVerification(resendEmail.value)
    resendSuccess.value = 'Email xác thực đã được gửi lại. Vui lòng kiểm tra hộp thư.'
  } catch (err) {
    resendError.value = err instanceof Error ? err.message : 'Không thể gửi lại email xác thực'
  } finally {
    resending.value = false
  }
}
</script>

<template>
  <div>
    <h2>Xác thực Email</h2>
    <hr />

    <div id="content-body" style="text-align: center">
      <div id="center-float" style="width: 500px; max-width: 100%; display: inline-block; text-align: left;">
        <div v-if="verifying" class="alert alert-info">
          Đang xác thực email của bạn...
        </div>
        
        <div v-else-if="success" class="alert alert-success">
          Tài khoản đã được xác thực thành công! <NuxtLink to="/login">Đăng nhập ngay</NuxtLink>
        </div>

        <div v-else>
          <div class="alert alert-danger" style="margin-bottom: 20px;">
            {{ errorMsg }}
          </div>

          <form class="form-area" @submit.prevent="onResend">
            <h4>Gửi lại email xác thực</h4>
            <div v-if="resendError" class="alert alert-danger" style="margin-bottom: 10px;">
              {{ resendError }}
            </div>
            <div v-if="resendSuccess" class="alert alert-success" style="margin-bottom: 10px;">
              {{ resendSuccess }}
            </div>
            
            <div style="margin-bottom: 10px;">
              <input v-model="resendEmail" type="email" placeholder="Nhập email của bạn" required style="width: 100%; padding: 5px;" />
            </div>
            
            <button type="submit" :disabled="resending">Gửi lại email xác thực</button>
          </form>
        </div>
      </div>
    </div>
  </div>
</template>
