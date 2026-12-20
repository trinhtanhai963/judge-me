<script setup lang="ts">
import { ApiRequestError } from '~/composables/useApi'

useHead({ title: 'Kiểm tra hộp thư' })
definePageMeta({ middleware: 'guest' })

const route = useRoute()
const { resendVerification } = useAuth()

const email = computed(() => route.query.email as string || '')
const pending = ref(false)
const successMsg = ref('')
const errorMsg = ref('')

async function onResend() {
  if (!email.value) return
  errorMsg.value = ''
  successMsg.value = ''
  pending.value = true
  try {
    await resendVerification(email.value)
    successMsg.value = 'Email xác thực đã được gửi lại. Vui lòng kiểm tra hộp thư.'
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : 'Không thể gửi lại email xác thực'
  } finally {
    pending.value = false
  }
}
</script>

<template>
  <div>
    <h2>Kiểm tra hộp thư</h2>
    <hr />

    <div id="content-body" style="text-align: center">
      <div id="center-float" style="width: 500px; max-width: 100%; display: inline-block; text-align: left;">
        <div class="alert alert-info" style="margin-bottom: 20px;">
          Chúng tôi đã gửi email xác thực tới <strong>{{ email }}</strong>. Vui lòng kiểm tra hộp thư (kể cả thư mục Spam) và nhấn vào link để kích hoạt tài khoản.
        </div>
        
        <div v-if="errorMsg" class="alert alert-danger" style="margin-bottom: 10px;">
          {{ errorMsg }}
        </div>
        <div v-if="successMsg" class="alert alert-success" style="margin-bottom: 10px;">
          {{ successMsg }}
        </div>

        <div style="margin-top: 20px; text-align: center;">
          <button @click="onResend" :disabled="pending" style="margin-right: 10px;">Gửi lại email xác thực</button>
          <NuxtLink to="/login" class="button">Quay lại đăng nhập</NuxtLink>
        </div>
      </div>
    </div>
  </div>
</template>
