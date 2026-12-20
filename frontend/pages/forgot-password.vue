<script setup lang="ts">
import { ApiRequestError } from '~/composables/useApi'

useHead({ title: 'Quên mật khẩu' })
definePageMeta({ middleware: 'guest' })

const { forgotPassword } = useAuth()

const email = ref('')
const errorMsg = ref('')
const successMsg = ref('')
const pending = ref(false)

async function onSubmit() {
  errorMsg.value = ''
  successMsg.value = ''
  pending.value = true
  try {
    await forgotPassword(email.value)
    successMsg.value = 'Nếu email tồn tại trong hệ thống, bạn sẽ nhận được email hướng dẫn đặt lại mật khẩu. Vui lòng kiểm tra hộp thư (kể cả thư mục Spam).'
  } catch (err) {
    errorMsg.value =
      err instanceof ApiRequestError
        ? err.message
        : err instanceof Error
          ? err.message
          : 'Không thể gửi yêu cầu đặt lại mật khẩu'
  } finally {
    pending.value = false
  }
}
</script>

<template>
  <div>
    <h2>Quên mật khẩu</h2>
    <hr />

    <div id="content-body">
      <div class="auth-flow-form">
        <form class="form-area" @submit.prevent="onSubmit">
          <div v-if="errorMsg" id="form-errors" style="max-width: fit-content">
            <p class="error">{{ errorMsg }}</p>
          </div>
          <div v-if="successMsg" class="alert alert-success" style="max-width: fit-content; margin-bottom: 15px;">
            <p>{{ successMsg }}</p>
          </div>

          <table border="0" style="text-align: left; width: 100%">
            <tbody>
              <tr>
                <th><i class="fa fa-envelope fa-fw"></i></th>
                <td>
                  <input
                    id="id_email"
                    v-model="email"
                    type="email"
                    name="email"
                    autocomplete="email"
                    placeholder="Nhập email của bạn"
                    required
                    style="width: 100%"
                  />
                </td>
              </tr>
            </tbody>
          </table>
          <hr />
          <button style="float: right" type="submit" :disabled="pending">Gửi yêu cầu!</button>
        </form>
        <NuxtLink to="/login">Quay lại đăng nhập</NuxtLink>
      </div>
    </div>
  </div>
</template>
