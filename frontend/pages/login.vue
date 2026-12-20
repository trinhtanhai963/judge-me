<script setup lang="ts">
import { ApiRequestError } from '~/composables/useApi'

// Port of vnoj/templates/registration/login.html. misc.scss styles
// `.auth-flow-form` and `.form-area`; the two-row table with the user/key
// icons is what gives the form its original shape.
useHead({ title: 'Đăng nhập' })
definePageMeta({ middleware: 'guest' })

const route = useRoute()
const router = useRouter()
const api = useApi()
const { login, fetchMe } = useAuth()

const username = ref('')
const password = ref('')
const totpCode = ref('')
const needsTotp = ref(false)
const errorMsg = ref('')
const isEmailNotVerified = ref(false)
const pending = ref(false)
const oauthPending = ref('')
const oauthMfaCode = ref('')
const passkeyPending = ref(false)
const isOAuthMfaRequired = computed(() => route.query.mfa_required === '1')

function b64UrlToBuffer(value: string): ArrayBuffer {
  const padded = value.replace(/-/g, '+').replace(/_/g, '/').padEnd(Math.ceil(value.length / 4) * 4, '=')
  const binary = atob(padded)
  const bytes = new Uint8Array(binary.length)
  for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i)
  return bytes.buffer
}

function bufferToB64Url(buffer: ArrayBuffer): string {
  const bytes = new Uint8Array(buffer)
  let binary = ''
  for (let i = 0; i < bytes.length; i++) binary += String.fromCharCode(bytes[i]!)
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/g, '')
}

async function loginWithPasskey() {
  errorMsg.value = ''
  if (!username.value.trim()) {
    errorMsg.value = 'Vui lòng nhập tên đăng nhập trước khi dùng Passkey.'
    return
  }
  if (typeof window === 'undefined' || !window.PublicKeyCredential || !navigator.credentials) {
    errorMsg.value = 'Trình duyệt này không hỗ trợ WebAuthn/Passkey.'
    return
  }
  passkeyPending.value = true
  try {
    const start = await api.post<{
      challenge_id: string
      options: {
        publicKey: {
          challenge: string
          allowCredentials?: Array<{ id: string; type: PublicKeyCredentialType; transports?: AuthenticatorTransport[] }>
          [key: string]: unknown
        }
      }
    }>('/auth/login/webauthn/challenge', { username: username.value.trim() })

    const pk = start.options.publicKey
    const publicKey: PublicKeyCredentialRequestOptions = {
      ...(pk as unknown as PublicKeyCredentialRequestOptions),
      challenge: b64UrlToBuffer(pk.challenge),
      allowCredentials: pk.allowCredentials?.map(c => ({
        ...c,
        id: b64UrlToBuffer(c.id),
      })),
    }

    const cred = await navigator.credentials.get({ publicKey }) as PublicKeyCredential | null
    if (!cred) throw new Error('Đã hủy xác thực Passkey.')
    const resp = cred.response as AuthenticatorAssertionResponse
    await api.post('/auth/login/webauthn', {
      challenge_id: start.challenge_id,
      credential: {
        id: cred.id,
        rawId: bufferToB64Url(cred.rawId),
        type: cred.type,
        response: {
          authenticatorData: bufferToB64Url(resp.authenticatorData),
          clientDataJSON: bufferToB64Url(resp.clientDataJSON),
          signature: bufferToB64Url(resp.signature),
          userHandle: resp.userHandle ? bufferToB64Url(resp.userHandle) : undefined,
        },
      },
    })
    await fetchMe()
    await router.replace(nextPath.value)
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : 'Đăng nhập Passkey thất bại.'
  } finally {
    passkeyPending.value = false
  }
}

const nextPath = computed(() => {
  const requested = typeof route.query.next === 'string' ? route.query.next : '/'
  return requested.startsWith('/') && !requested.startsWith('//') ? requested : '/'
})

async function startOAuth(provider: 'google' | 'github') {
  errorMsg.value = ''
  oauthPending.value = provider
  try {
    const res = await api.get<{ authorization_url: string }>(`/auth/oauth/${provider}/start`)
    if (res.authorization_url) {
      window.location.href = res.authorization_url
    } else {
      errorMsg.value = 'Không nhận được URL đăng nhập OAuth.'
    }
  } catch (err) {
    if (err instanceof ApiRequestError && err.status === 503) {
      errorMsg.value = `Đăng nhập ${provider === 'google' ? 'Google' : 'GitHub'} chưa được cấu hình trên máy chủ.`
    } else {
      errorMsg.value = err instanceof Error ? err.message : 'Không thể bắt đầu đăng nhập OAuth.'
    }
  } finally {
    oauthPending.value = ''
  }
}

async function onOAuthMfaSubmit() {
  errorMsg.value = ''
  pending.value = true
  try {
    await api.post('/auth/oauth/mfa', { code: oauthMfaCode.value.trim() })
    await fetchMe()
    await router.replace(nextPath.value)
  } catch (err) {
    if (err instanceof ApiRequestError && err.status === 429) {
      errorMsg.value = 'Bạn đã thử quá nhiều lần. Vui lòng đợi ít phút rồi thử lại.'
    } else if (err instanceof ApiRequestError && err.status === 401) {
      errorMsg.value =
        err.message === 'invalid_totp'
          ? 'Mã xác thực 2FA không đúng. Phiên OAuth tạm đã bị hủy, vui lòng đăng nhập lại.'
          : 'Phiên xác thực OAuth đã hết hạn hoặc không hợp lệ. Vui lòng đăng nhập lại.'
    } else {
      errorMsg.value = err instanceof Error ? err.message : 'Không thể hoàn tất xác thực 2FA.'
    }
  } finally {
    pending.value = false
  }
}

async function onSubmit() {
  errorMsg.value = ''
  isEmailNotVerified.value = false
  pending.value = true
  try {
    await login(username.value, password.value, needsTotp.value ? totpCode.value : undefined)
    await router.replace(nextPath.value)
  } catch (err: any) {
    if (err instanceof ApiRequestError && err.status === 403 && err.message === 'email_not_verified') {
      errorMsg.value = 'Email chưa được xác thực'
      isEmailNotVerified.value = true
    } else if (err instanceof ApiRequestError && err.status === 401) {
      if (err.message === 'totp_required') {
        needsTotp.value = true
        errorMsg.value = 'Tài khoản đã bật 2FA. Vui lòng nhập mã TOTP hoặc mã dự phòng.'
      } else if (err.message === 'invalid_totp') {
        needsTotp.value = true
        errorMsg.value = 'Mã xác thực 2FA không đúng.'
      } else {
        errorMsg.value = 'Tên đăng nhập hoặc mật khẩu không đúng.'
      }
    } else {
      errorMsg.value = err instanceof Error ? err.message : 'Không thể đăng nhập'
    }
  } finally {
    pending.value = false
  }
}
</script>

<template>
  <div>
    <h2>Đăng nhập</h2>
    <hr />

    <div id="content-body">
      <div class="auth-flow-form">
        <form v-if="isOAuthMfaRequired" class="form-area" @submit.prevent="onOAuthMfaSubmit">
          <p class="grayed" style="margin-top: 0;">
            Tài khoản của bạn đã bật xác thực hai lớp (2FA). Vui lòng nhập mã TOTP 6 chữ số hoặc mã dự phòng để hoàn tất đăng nhập OAuth.
          </p>
          <div v-if="errorMsg" id="form-errors" style="max-width: fit-content">
            <p class="error">{{ errorMsg }}</p>
          </div>
          <table border="0" style="text-align: left">
            <tbody>
              <tr>
                <th><i class="fa fa-shield fa-fw"></i></th>
                <td>
                  <input
                    id="id_oauth_mfa_code"
                    v-model="oauthMfaCode"
                    type="text"
                    name="code"
                    autocomplete="one-time-code"
                    placeholder="Mã 2FA / mã dự phòng"
                    required
                  />
                </td>
              </tr>
            </tbody>
          </table>
          <hr />
          <div style="display: flex; justify-content: space-between; align-items: center;">
            <NuxtLink to="/login">Hủy</NuxtLink>
            <button type="submit" :disabled="pending || !oauthMfaCode.trim()">Xác nhận</button>
          </div>
        </form>

        <form v-else class="form-area" @submit.prevent="onSubmit">
          <div v-if="errorMsg" id="form-errors" style="max-width: fit-content">
            <p class="error">
              {{ errorMsg }}
              <template v-if="isEmailNotVerified">
                <br />
                <NuxtLink :to="`/check-email?email=${encodeURIComponent(username)}`">Nhấn vào đây để xác thực</NuxtLink>
              </template>
            </p>
          </div>

          <table border="0" style="text-align: left">
            <tbody>
              <tr>
                <th><i class="fa fa-user fa-fw"></i></th>
                <td>
                  <input
                    id="id_username"
                    v-model="username"
                    type="text"
                    name="username"
                    autocomplete="username"
                    required
                  />
                </td>
              </tr>
              <tr>
                <th><i class="fa fa-key fa-fw"></i></th>
                <td>
                  <input
                    id="id_password"
                    v-model="password"
                    type="password"
                    name="password"
                    autocomplete="current-password"
                    required
                  />
                </td>
              </tr>
              <tr v-if="needsTotp">
                <th><i class="fa fa-shield fa-fw"></i></th>
                <td>
                  <input
                    id="id_totp_code"
                    v-model="totpCode"
                    type="text"
                    name="totp_code"
                    autocomplete="one-time-code"
                    placeholder="Mã 2FA / mã dự phòng"
                    required
                  />
                </td>
              </tr>
            </tbody>
          </table>
          <hr />
          <button style="float: right" type="submit" :disabled="pending">Đăng nhập!</button>
          <div style="clear: both;"></div>
        </form>
        <div v-if="!isOAuthMfaRequired" class="oauth-buttons">
          <button
            type="button"
            class="oauth-btn"
            :disabled="passkeyPending || pending"
            @click="loginWithPasskey"
          >
            {{ passkeyPending ? 'Đang xác thực Passkey...' : 'Đăng nhập bằng Passkey' }}
          </button>
          <button
            type="button"
            class="oauth-btn"
            :disabled="oauthPending !== ''"
            @click="startOAuth('google')"
          >
            {{ oauthPending === 'google' ? 'Đang chuyển hướng...' : 'Đăng nhập bằng Google' }}
          </button>
          <button
            type="button"
            class="oauth-btn"
            :disabled="oauthPending !== ''"
            @click="startOAuth('github')"
          >
            {{ oauthPending === 'github' ? 'Đang chuyển hướng...' : 'Đăng nhập bằng GitHub' }}
          </button>
        </div>
        <div style="margin-top: 15px; display: flex; flex-direction: column; gap: 8px;">
          <NuxtLink to="/register">Chưa có tài khoản? Đăng ký</NuxtLink>
          <NuxtLink to="/forgot-password">Quên mật khẩu?</NuxtLink>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.oauth-buttons {
  margin-top: 14px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.oauth-btn {
  width: 100%;
  padding: 7px 12px;
  cursor: pointer;
}
</style>
