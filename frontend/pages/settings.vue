<script setup lang="ts">
import type { TwoFASetupResponse } from '~/types/api'

// Port of vnoj/templates/user/edit-profile.html. widgets.scss styles
// `.centered-form`, `.settings`/`.pane`, `.block-header grayed` and
// `.inline-header`, so the two-pane settings layout is reproduced with those
// class names.
//
// Fields the Go backend does not accept yet (full name, affiliated
// organizations, newsletter) are omitted, and password change has no endpoint
// at all, so that row links nowhere rather than pretending to work.
// ponytail: no password change — needs a backend endpoint.
useHead({ title: 'Chỉnh sửa hồ sơ' })

definePageMeta({ middleware: 'auth' })

const api = useApi()
const { user, fetchMe } = useAuth()
const { theme, setTheme } = useTheme()

type SettingsTab = 'profile' | 'security' | 'tokens'
const activeTab = ref<SettingsTab>('profile')

const form = reactive({
  display_name: user.value?.display_name ?? '',
  about: user.value?.about ?? '',
  timezone: user.value?.timezone || 'Asia/Ho_Chi_Minh',
  ace_theme: user.value?.ace_theme || 'github',
  site_theme: user.value?.site_theme || theme.value,
  math_engine: user.value?.math_engine || 'mathjax',
})

const initialProfile = reactive({
  display_name: form.display_name,
  about: form.about,
  timezone: form.timezone,
  ace_theme: form.ace_theme,
  site_theme: form.site_theme,
  math_engine: form.math_engine,
})

const profileLoaded = ref(false)
const saving = ref(false)
const message = ref('')
const errorMsg = ref('')

/** Ace ships these themes; the original offers the same list. */
const ACE_THEMES = ['github', 'twilight', 'monokai', 'tomorrow_night', 'solarized_dark', 'solarized_light']

async function loadProfile() {
  if (!user.value?.username) return
  try {
    const profile = await api.get<{
      display_name?: string | null
      about?: string | null
      timezone?: string | null
      ace_theme?: string | null
      site_theme?: string | null
      math_engine?: string | null
    }>(`/users/${encodeURIComponent(user.value.username)}`)
    const next = {
      display_name: profile.display_name ?? '',
      about: profile.about ?? '',
      timezone: profile.timezone || 'Asia/Ho_Chi_Minh',
      ace_theme: profile.ace_theme || 'github',
      site_theme: profile.site_theme || theme.value,
      math_engine: profile.math_engine || 'mathjax',
    }
    Object.assign(form, next)
    Object.assign(initialProfile, next)
    profileLoaded.value = true
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : 'Không thể tải thông tin hồ sơ'
  }
}

async function save() {
  if (!profileLoaded.value) {
    errorMsg.value = 'Hồ sơ chưa tải xong. Vui lòng thử lại.'
    return
  }
  saving.value = true
  message.value = ''
  errorMsg.value = ''
  try {
    const payload: Record<string, string> = {}
    const keys: Array<keyof typeof form> = ['display_name', 'about', 'timezone', 'ace_theme', 'site_theme', 'math_engine']
    for (const k of keys) {
      if (form[k] !== initialProfile[k]) {
        payload[k] = form[k]
      }
    }
    if (Object.keys(payload).length > 0) {
      await api.put(`/users/${encodeURIComponent(user.value!.username)}`, payload)
      Object.assign(initialProfile, { ...form })
    }
    // Keep the cookie in step so the rendered theme matches the saved one.
    setTheme(form.site_theme === 'dark' ? 'dark' : 'light')
    await fetchMe()
    message.value = 'Đã lưu thay đổi.'
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : 'Không thể lưu cài đặt'
  } finally {
    saving.value = false
  }
}

const { changePassword, resendVerification, isEmailVerified } = useAuth()

const oldPassword = ref('')
const newPassword = ref('')
const confirmPassword = ref('')
const pwdError = ref('')
const pwdSuccess = ref('')
const changingPwd = ref(false)

const pwdLocalError = computed(() => {
  if (newPassword.value && newPassword.value.length < 8) return 'Mật khẩu tối thiểu 8 ký tự'
  if (newPassword.value && new TextEncoder().encode(newPassword.value).length > 72) return 'Mật khẩu tối đa 72 byte'
  if (confirmPassword.value && newPassword.value !== confirmPassword.value) return 'Hai mật khẩu không khớp'
  return ''
})

async function onPasswordChange() {
  if (pwdLocalError.value) return
  pwdError.value = ''
  pwdSuccess.value = ''
  changingPwd.value = true
  try {
    await changePassword(oldPassword.value, newPassword.value)
    pwdSuccess.value = 'Đổi mật khẩu thành công.'
    oldPassword.value = ''
    newPassword.value = ''
    confirmPassword.value = ''
  } catch (err) {
    pwdError.value = err instanceof Error ? err.message : 'Không thể đổi mật khẩu'
  } finally {
    changingPwd.value = false
  }
}

const resendSuccess = ref('')
const resendError = ref('')
const resending = ref(false)

async function onResendEmail() {
  if (!user.value?.email) return
  resendError.value = ''
  resendSuccess.value = ''
  resending.value = true
  try {
    await resendVerification(user.value.email)
    resendSuccess.value = 'Đã gửi lại email xác thực.'
  } catch (err) {
    resendError.value = err instanceof Error ? err.message : 'Lỗi khi gửi email'
  } finally {
    resending.value = false
  }
}

// 2FA: the backend exposes setup/enable/disable, but login does not challenge
// for TOTP yet, so enabling here only registers the secret.
const tfa = ref<TwoFASetupResponse | null>(null)
const tfaCode = ref('')
const disablePwd = ref('')
const tfaMsg = ref('')
const tfaErr = ref('')

async function setup2FA() {
  tfaMsg.value = ''
  tfaErr.value = ''
  try {
    tfa.value = await api.post<TwoFASetupResponse>('/auth/2fa/setup')
  } catch (err) {
    tfaErr.value = err instanceof Error ? err.message : 'Không thể khởi tạo 2FA'
  }
}

async function enable2FA() {
  tfaMsg.value = ''
  tfaErr.value = ''
  try {
    await api.post('/auth/2fa/enable', { code: tfaCode.value })
    tfaMsg.value = 'Đã bật xác thực hai lớp.'
    tfa.value = null
    tfaCode.value = ''
    await fetchMe()
  } catch (err) {
    tfaErr.value = err instanceof Error ? err.message : 'Mã xác thực không đúng'
  }
}

async function disable2FA() {
  tfaMsg.value = ''
  tfaErr.value = ''
  if (!disablePwd.value) {
    tfaErr.value = 'Vui lòng nhập mật khẩu để tắt 2FA.'
    return
  }
  try {
    await api.post('/auth/2fa/disable', { password: disablePwd.value })
    tfaMsg.value = 'Đã tắt xác thực hai lớp.'
    disablePwd.value = ''
    await fetchMe()
  } catch (err) {
    tfaErr.value = err instanceof Error ? err.message : 'Không thể tắt 2FA'
  }
}

// ---------------------------------------------------------------------------
// 2FA Scratch Codes regeneration
// ---------------------------------------------------------------------------
const scratchPassword = ref('')
const scratchCodes = ref<string[]>([])
const scratchMsg = ref('')
const scratchErr = ref('')
const regeneratingScratch = ref(false)

async function regenerateScratchCodes() {
  scratchErr.value = ''
  scratchMsg.value = ''
  regeneratingScratch.value = true
  try {
    const res = await api.post<{ scratch_codes: string[] }>('/auth/2fa/scratch-codes', {
      password: scratchPassword.value,
    })
    scratchCodes.value = res.scratch_codes ?? []
    scratchPassword.value = ''
    scratchMsg.value = 'Đã tạo bộ mã dự phòng mới. Lưu lại ngay vì mã chỉ hiển thị một lần.'
  } catch (err) {
    scratchErr.value = err instanceof Error ? err.message : 'Không thể tạo lại mã dự phòng'
  } finally {
    regeneratingScratch.value = false
  }
}

async function copyText(text: string) {
  try {
    await navigator.clipboard.writeText(text)
  } catch {
    // Clipboard API may be unavailable outside HTTPS/user gesture.
  }
}

// ---------------------------------------------------------------------------
// Personal API Tokens
// ---------------------------------------------------------------------------
interface APITokenItem {
  id: number
  name: string
  prefix: string
  scopes: string
  expires_at?: string
  last_used_at?: string
  created_at: string
}

const tokens = ref<APITokenItem[]>([])
const tokenName = ref('')
const tokenScopeRead = ref(true)
const tokenScopeSubmit = ref(false)
const tokenExpiryDays = ref<number | undefined>(undefined)
const createdToken = ref('')
const tokenErr = ref('')
const tokenMsg = ref('')
const creatingToken = ref(false)

async function loadTokens() {
  try {
    const res = await api.get<{ tokens: APITokenItem[] }>('/auth/tokens')
    tokens.value = res.tokens ?? []
  } catch {
    // Ignore silently when unauthenticated or endpoint disabled.
  }
}

async function createToken() {
  tokenErr.value = ''
  tokenMsg.value = ''
  createdToken.value = ''
  const selectedScopes: string[] = []
  if (tokenScopeRead.value) selectedScopes.push('read')
  if (tokenScopeSubmit.value) selectedScopes.push('submit')
  if (selectedScopes.length === 0) {
    tokenErr.value = 'Chọn ít nhất một quyền (read hoặc submit).'
    return
  }
  creatingToken.value = true
  try {
    const body: Record<string, unknown> = {
      name: tokenName.value.trim() || 'personal-token',
      scopes: selectedScopes.join(','),
    }
    if (tokenExpiryDays.value && tokenExpiryDays.value > 0) {
      body.expires_in_days = tokenExpiryDays.value
    }
    const res = await api.post<{ token: string }>('/auth/tokens', body)
    createdToken.value = res.token
    tokenName.value = ''
    tokenExpiryDays.value = undefined
    tokenMsg.value = 'Đã tạo token. Sao chép ngay vì hệ thống chỉ hiển thị một lần.'
    await loadTokens()
  } catch (err) {
    tokenErr.value = err instanceof Error ? err.message : 'Không thể tạo token'
  } finally {
    creatingToken.value = false
  }
}

async function revokeToken(id: number) {
  tokenErr.value = ''
  tokenMsg.value = ''
  try {
    await api.del(`/auth/tokens/${id}`)
    tokens.value = tokens.value.filter(t => t.id !== id)
    tokenMsg.value = 'Đã thu hồi token.'
  } catch (err) {
    tokenErr.value = err instanceof Error ? err.message : 'Không thể thu hồi token'
  }
}

// ---------------------------------------------------------------------------
// WebAuthn / Passkey status
// ---------------------------------------------------------------------------
interface PasskeyItem {
  id: number
  name: string
  sign_count: number
  created_at: string
}

const passkeys = ref<PasskeyItem[]>([])
const webauthnAvailable = ref(false)
const passkeyErr = ref('')
const passkeyOk = ref('')
const passkeyName = ref('')
const passkeyBusy = ref(false)

function base64UrlToBuffer(value: string): ArrayBuffer {
  const padded = value.replace(/-/g, '+').replace(/_/g, '/').padEnd(Math.ceil(value.length / 4) * 4, '=')
  const binary = atob(padded)
  const bytes = new Uint8Array(binary.length)
  for (let i = 0; i < binary.length; i++) {
    bytes[i] = binary.charCodeAt(i)
  }
  return bytes.buffer
}

function bufferToBase64Url(buffer: ArrayBuffer): string {
  const bytes = new Uint8Array(buffer)
  let binary = ''
  for (let i = 0; i < bytes.length; i++) {
    binary += String.fromCharCode(bytes[i]!)
  }
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/g, '')
}

async function loadPasskeys() {
  try {
    const res = await api.get<{ credentials: PasskeyItem[]; available?: boolean }>('/auth/2fa/webauthn')
    passkeys.value = res.credentials ?? []
    webauthnAvailable.value = res.available === true
  } catch {
    webauthnAvailable.value = false
  }
}

async function registerPasskey() {
  passkeyErr.value = ''
  passkeyOk.value = ''
  if (typeof window === 'undefined' || !window.PublicKeyCredential || !navigator.credentials) {
    passkeyErr.value = 'Trình duyệt này không hỗ trợ WebAuthn/Passkey.'
    return
  }
  passkeyBusy.value = true
  try {
    const challengeRes = await api.post<{
      options: {
        publicKey: {
          challenge: string
          user: { id: string; name: string; displayName: string }
          excludeCredentials?: Array<{ id: string; type: PublicKeyCredentialType; transports?: AuthenticatorTransport[] }>
          [key: string]: unknown
        }
      }
    }>('/auth/2fa/webauthn/challenge', {})

    const pk = challengeRes.options.publicKey
    const publicKey: PublicKeyCredentialCreationOptions = {
      ...(pk as unknown as PublicKeyCredentialCreationOptions),
      challenge: base64UrlToBuffer(pk.challenge),
      user: {
        ...pk.user,
        id: base64UrlToBuffer(pk.user.id),
      },
      excludeCredentials: pk.excludeCredentials?.map(c => ({
        ...c,
        id: base64UrlToBuffer(c.id),
      })),
    }

    const cred = await navigator.credentials.create({ publicKey }) as PublicKeyCredential | null
    if (!cred) {
      throw new Error('Đã hủy đăng ký Passkey.')
    }
    const resp = cred.response as AuthenticatorAttestationResponse
    const payload: Record<string, unknown> = {
      id: cred.id,
      rawId: bufferToBase64Url(cred.rawId),
      type: cred.type,
      response: {
        attestationObject: bufferToBase64Url(resp.attestationObject),
        clientDataJSON: bufferToBase64Url(resp.clientDataJSON),
      },
    }
    if (cred.authenticatorAttachment) {
      payload.authenticatorAttachment = cred.authenticatorAttachment
    }
    const name = passkeyName.value.trim()
    const query = name ? `?name=${encodeURIComponent(name)}` : ''
    await api.post(`/auth/2fa/webauthn${query}`, payload)
    passkeyName.value = ''
    passkeyOk.value = 'Đã đăng ký Passkey thành công.'
    await loadPasskeys()
  } catch (err) {
    passkeyErr.value = err instanceof Error ? err.message : 'Không thể đăng ký Passkey'
  } finally {
    passkeyBusy.value = false
  }
}

async function deletePasskey(id: number) {
  passkeyErr.value = ''
  passkeyOk.value = ''
  try {
    await api.del(`/auth/2fa/webauthn/${id}`)
    passkeys.value = passkeys.value.filter(p => p.id !== id)
  } catch (err) {
    passkeyErr.value = err instanceof Error ? err.message : 'Không thể xóa passkey'
  }
}

function formatShortDate(raw?: string) {
  if (!raw) return '—'
  const d = new Date(raw)
  return Number.isNaN(d.getTime()) ? '—' : d.toLocaleDateString('vi-VN')
}

onMounted(() => {
  void loadProfile()
  void loadTokens()
  void loadPasskeys()
})
</script>

<template>
  <div class="acct-settings" :data-theme="theme">
    <div class="acct-header">
      <h2>Cài đặt tài khoản</h2>
      <div class="acct-tabs" role="tablist" aria-label="Nhóm cài đặt">
        <button
          type="button"
          role="tab"
          :aria-selected="activeTab === 'profile'"
          :class="{ 'is-active': activeTab === 'profile' }"
          @click="activeTab = 'profile'"
        >
          Hồ sơ
        </button>
        <button
          type="button"
          role="tab"
          :aria-selected="activeTab === 'security'"
          :class="{ 'is-active': activeTab === 'security' }"
          @click="activeTab = 'security'"
        >
          Bảo mật
        </button>
        <button
          type="button"
          role="tab"
          :aria-selected="activeTab === 'tokens'"
          :class="{ 'is-active': activeTab === 'tokens' }"
          @click="activeTab = 'tokens'"
        >
          API Token
        </button>
      </div>
    </div>

    <div class="acct-body">
      <!-- Tab 1: Hồ sơ -->
      <form v-show="activeTab === 'profile'" class="acct-card" @submit.prevent="save">
        <div class="acct-card__head">
          <h3>Thông tin cá nhân</h3>
          <a
            href="https://www.gravatar.com/"
            target="_blank"
            rel="noopener"
            class="acct-link"
          >
            Đổi ảnh đại diện (Gravatar)
          </a>
        </div>

        <div class="acct-card__body">
          <div v-if="errorMsg" class="acct-alert acct-alert--error">{{ errorMsg }}</div>
          <div v-if="message" class="acct-alert acct-alert--success">{{ message }}</div>

          <div class="acct-field">
            <label for="acct-email">Email</label>
            <div class="acct-email-row">
              <input id="acct-email" type="email" :value="user?.email" disabled />
              <span v-if="isEmailVerified" class="acct-pill acct-pill--success">Đã xác thực</span>
              <span v-else class="acct-pill acct-pill--warning">Chưa xác thực</span>
              <button
                v-if="!isEmailVerified"
                type="button"
                class="acct-btn acct-btn--secondary"
                :disabled="resending"
                @click="onResendEmail"
              >
                {{ resending ? 'Đang gửi…' : 'Gửi lại email' }}
              </button>
            </div>
            <div v-if="resendSuccess" class="acct-feedback acct-feedback--success">{{ resendSuccess }}</div>
            <div v-if="resendError" class="acct-feedback acct-feedback--error">{{ resendError }}</div>
          </div>

          <div class="acct-field">
            <label for="acct-display-name">Họ và tên</label>
            <input id="acct-display-name" v-model="form.display_name" type="text" name="display_name" />
          </div>

          <div class="acct-field">
            <label for="acct-about">Tự giới thiệu</label>
            <textarea id="acct-about" v-model="form.about" name="about" rows="4" />
          </div>
        </div>

        <div class="acct-card__head acct-card__head--sub">
          <h3>Hiển thị &amp; soạn thảo</h3>
        </div>

        <div class="acct-card__body">
          <div class="acct-grid">
            <div class="acct-field" title="Chọn thành phố lớn gần bạn nhất">
              <label for="acct-timezone">Múi giờ</label>
              <select id="acct-timezone" v-model="form.timezone">
                <option value="Asia/Ho_Chi_Minh">Asia/Ho_Chi_Minh</option>
                <option value="UTC">UTC</option>
              </select>
            </div>
            <div class="acct-field">
              <label for="acct-site-theme">Giao diện web</label>
              <select id="acct-site-theme" v-model="form.site_theme">
                <option value="light">Light</option>
                <option value="dark">Dark</option>
              </select>
            </div>
            <div class="acct-field">
              <label for="acct-ace-theme">Giao diện khung code</label>
              <select id="acct-ace-theme" v-model="form.ace_theme">
                <option v-for="t in ACE_THEMES" :key="t" :value="t">{{ t }}</option>
              </select>
            </div>
            <div class="acct-field">
              <label for="acct-math-engine">Bộ xử lý toán học</label>
              <select id="acct-math-engine" v-model="form.math_engine">
                <option value="mathjax">MathJax</option>
                <option value="svg">SVG</option>
              </select>
            </div>
          </div>
        </div>

        <div class="acct-card__foot">
          <button type="submit" class="acct-btn acct-btn--primary" :disabled="saving">
            {{ saving ? 'Đang lưu…' : 'Cập nhật' }}
          </button>
        </div>
      </form>

      <!-- Tab 2: Bảo mật -->
      <div v-show="activeTab === 'security'" class="acct-stack">
        <form class="acct-card" @submit.prevent="onPasswordChange">
          <div class="acct-card__head">
            <h3>Đổi mật khẩu</h3>
          </div>

          <div class="acct-card__body">
            <div v-if="pwdError || pwdLocalError" class="acct-alert acct-alert--error">{{ pwdError || pwdLocalError }}</div>
            <div v-if="pwdSuccess" class="acct-alert acct-alert--success">{{ pwdSuccess }}</div>

            <div class="acct-field">
              <label for="acct-old-pwd">Mật khẩu hiện tại</label>
              <input id="acct-old-pwd" v-model="oldPassword" type="password" required autocomplete="current-password" />
            </div>
            <div class="acct-grid">
              <div class="acct-field">
                <label for="acct-new-pwd">Mật khẩu mới</label>
                <input id="acct-new-pwd" v-model="newPassword" type="password" required autocomplete="new-password" />
              </div>
              <div class="acct-field">
                <label for="acct-confirm-pwd">Xác nhận mật khẩu mới</label>
                <input id="acct-confirm-pwd" v-model="confirmPassword" type="password" required autocomplete="new-password" />
              </div>
            </div>
          </div>

          <div class="acct-card__foot">
            <button type="submit" class="acct-btn acct-btn--primary" :disabled="changingPwd || !!pwdLocalError">
              {{ changingPwd ? 'Đang đổi…' : 'Đổi mật khẩu' }}
            </button>
          </div>
        </form>

        <section class="acct-card">
          <div class="acct-card__head">
            <h3>Xác thực hai lớp (2FA)</h3>
          </div>

          <div class="acct-card__body">
            <div v-if="tfaErr" class="acct-alert acct-alert--error">{{ tfaErr }}</div>
            <div v-if="tfaMsg" class="acct-alert acct-alert--info">{{ tfaMsg }}</div>

            <div v-if="!tfa" class="acct-inline-form">
              <button type="button" class="acct-btn acct-btn--primary" @click="setup2FA">
                {{ user?.mfa_enabled ? 'Thiết lập lại 2FA' : 'Bật 2FA' }}
              </button>
              <template v-if="user?.mfa_enabled">
                <input
                  v-model="disablePwd"
                  type="password"
                  placeholder="Mật khẩu để tắt 2FA"
                  autocomplete="current-password"
                  class="acct-grow"
                />
                <button type="button" class="acct-btn acct-btn--secondary" :disabled="!disablePwd" @click="disable2FA">
                  Tắt 2FA
                </button>
              </template>
            </div>

            <div v-else class="acct-stack acct-stack--sm">
              <div class="acct-field">
                <label>Ứng dụng xác thực (URI)</label>
                <a :href="tfa.provisioning_uri" class="acct-link acct-break">{{ tfa.provisioning_uri }}</a>
              </div>
              <div class="acct-grid">
                <div class="acct-field">
                  <label>Mã bí mật</label>
                  <pre class="acct-code-box"><code>{{ tfa.secret }}</code></pre>
                </div>
                <div class="acct-field">
                  <label>Mã dự phòng</label>
                  <pre class="acct-code-box"><code>{{ tfa.scratch_codes.join('\n') }}</code></pre>
                </div>
              </div>
              <div class="acct-inline-form">
                <input v-model="tfaCode" type="text" placeholder="Mã 6 chữ số" class="acct-grow" />
                <button type="button" class="acct-btn acct-btn--primary" @click="enable2FA">Xác nhận</button>
              </div>
            </div>

            <hr class="acct-divider" />

            <div class="acct-subsection">
              <h4>Mã dự phòng (Scratch Codes)</h4>
              <div v-if="scratchErr" class="acct-alert acct-alert--error">{{ scratchErr }}</div>
              <div v-if="scratchMsg" class="acct-alert acct-alert--info">{{ scratchMsg }}</div>
              <form class="acct-inline-form" @submit.prevent="regenerateScratchCodes">
                <input
                  v-model="scratchPassword"
                  type="password"
                  placeholder="Nhập mật khẩu để xác nhận"
                  autocomplete="current-password"
                  class="acct-grow"
                  required
                />
                <button type="submit" class="acct-btn acct-btn--secondary" :disabled="regeneratingScratch || !scratchPassword">
                  Tạo lại mã dự phòng
                </button>
              </form>
              <div v-if="scratchCodes.length" class="acct-secret-box">
                <pre><code>{{ scratchCodes.join('\n') }}</code></pre>
                <button type="button" class="acct-btn acct-btn--secondary" @click="copyText(scratchCodes.join('\n'))">
                  Sao chép mã
                </button>
              </div>
            </div>
          </div>
        </section>

        <section class="acct-card">
          <div class="acct-card__head">
            <h3>Passkey / WebAuthn</h3>
          </div>

          <div class="acct-card__body">
            <div v-if="passkeyErr" class="acct-alert acct-alert--error">{{ passkeyErr }}</div>
            <div v-if="passkeyOk" class="acct-alert acct-alert--success">{{ passkeyOk }}</div>

            <p v-if="!webauthnAvailable" class="acct-muted">
              Máy chủ chưa bật WebAuthn.
            </p>
            <form v-else class="acct-inline-form" @submit.prevent="registerPasskey">
              <input
                v-model="passkeyName"
                type="text"
                maxlength="64"
                placeholder="Tên thiết bị (vd: Laptop, YubiKey)"
                class="acct-grow"
              />
              <button type="submit" class="acct-btn acct-btn--primary" :disabled="passkeyBusy">
                {{ passkeyBusy ? 'Đang đăng ký…' : 'Đăng ký Passkey' }}
              </button>
            </form>

            <div v-if="passkeys.length" class="acct-table-wrap">
              <table class="acct-table">
                <thead>
                  <tr>
                    <th>Tên</th>
                    <th>Lượt dùng</th>
                    <th>Ngày tạo</th>
                    <th />
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="pk in passkeys" :key="pk.id">
                    <td>{{ pk.name }}</td>
                    <td>{{ pk.sign_count }}</td>
                    <td>{{ formatShortDate(pk.created_at) }}</td>
                    <td class="acct-table__actions">
                      <button type="button" class="acct-btn acct-btn--danger" @click="deletePasskey(pk.id)">Xóa</button>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </div>
        </section>
      </div>

      <!-- Tab 3: API Token -->
      <section v-show="activeTab === 'tokens'" class="acct-card">
        <div class="acct-card__head">
          <h3>Personal API Tokens</h3>
        </div>

        <div class="acct-card__body">
          <p class="acct-muted">
            <code>read</code>: đọc dữ liệu công khai · <code>submit</code>: nộp/hủy bài.
          </p>

          <div v-if="tokenErr" class="acct-alert acct-alert--error">{{ tokenErr }}</div>
          <div v-if="tokenMsg" class="acct-alert acct-alert--info">{{ tokenMsg }}</div>

          <div v-if="createdToken" class="acct-secret-box">
            <div class="acct-secret-box__label">Token mới (chỉ hiện 1 lần)</div>
            <pre><code>{{ createdToken }}</code></pre>
            <button type="button" class="acct-btn acct-btn--secondary" @click="copyText(createdToken)">Sao chép token</button>
          </div>

          <form class="acct-token-form" @submit.prevent="createToken">
            <input v-model="tokenName" type="text" maxlength="100" placeholder="Tên token (vd: cli-laptop)" class="acct-grow" />
            <label class="acct-check"><input v-model="tokenScopeRead" type="checkbox" /> read</label>
            <label class="acct-check"><input v-model="tokenScopeSubmit" type="checkbox" /> submit</label>
            <input
              v-model.number="tokenExpiryDays"
              type="number"
              min="1"
              max="3650"
              placeholder="Số ngày"
              class="acct-days"
            />
            <button type="submit" class="acct-btn acct-btn--primary" :disabled="creatingToken">
              {{ creatingToken ? 'Đang tạo…' : 'Tạo token' }}
            </button>
          </form>

          <div v-if="tokens.length" class="acct-table-wrap">
            <table class="acct-table">
              <thead>
                <tr>
                  <th>Tên</th>
                  <th>Prefix</th>
                  <th>Quyền</th>
                  <th>Hết hạn</th>
                  <th>Dùng gần nhất</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                <tr v-for="tok in tokens" :key="tok.id">
                  <td>{{ tok.name }}</td>
                  <td><code>{{ tok.prefix }}...</code></td>
                  <td><code>{{ tok.scopes }}</code></td>
                  <td>{{ formatShortDate(tok.expires_at) }}</td>
                  <td>{{ formatShortDate(tok.last_used_at) }}</td>
                  <td class="acct-table__actions">
                    <button type="button" class="acct-btn acct-btn--danger" @click="revokeToken(tok.id)">Thu hồi</button>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
          <p v-else class="acct-muted">Chưa có API token nào.</p>
        </div>
      </section>
    </div>
  </div>
</template>

<style scoped>
.acct-settings,
.acct-settings *,
.acct-settings *::before,
.acct-settings *::after {
  box-sizing: border-box;
}

.acct-settings {
  --as-bg: #ffffff;
  --as-bg-muted: #f8f8f8;
  --as-bg-elevated: #eeeeee;
  --as-border: #cccccc;
  --as-border-muted: #e2e2e2;
  --as-text: #231f20;
  --as-text-strong: #111111;
  --as-text-muted: #666666;
  --as-primary: #1958c1;
  --as-accent: #faa700;
  --as-success-bg: #ded;
  --as-success-fg: #173;
  --as-success-bd: #adb;
  --as-warn-bg: #ffd;
  --as-warn-fg: #863;
  --as-warn-bd: #feb;
  --as-err-bg: #edd;
  --as-err-fg: #944;
  --as-err-bd: #dbb;
  --as-info-bg: #def;
  --as-info-fg: #368;
  --as-info-bd: #bdf;

  max-width: 820px;
  margin: 0 auto;
  color: var(--as-text);
}

.acct-settings[data-theme='dark'] {
  --as-bg: #181818;
  --as-bg-muted: #222222;
  --as-bg-elevated: #2a2a2a;
  --as-border: #3b3b3b;
  --as-border-muted: #2c2c2c;
  --as-text: #eeeeee;
  --as-text-strong: #f8f8f8;
  --as-text-muted: #aaaaaa;
  --as-primary: #66bbff;
  --as-success-bg: #031;
  --as-success-fg: #6f8;
  --as-success-bd: #172;
  --as-warn-bg: #320;
  --as-warn-fg: #fd6;
  --as-warn-bd: #960;
  --as-err-bg: #311;
  --as-err-fg: #f99;
  --as-err-bd: #822;
  --as-info-bg: #023;
  --as-info-fg: #7df;
  --as-info-bd: #068;
}

.acct-header {
  margin-bottom: 16px;
}

.acct-header h2 {
  margin: 0 0 12px;
  color: var(--as-text-strong);
  font-size: 1.5em;
  font-weight: 700;
}

.acct-tabs {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 2px;
  border-bottom: 1px solid var(--as-border);
}

.acct-tabs button {
  position: relative;
  height: 36px;
  padding: 0 16px;
  border: 1px solid transparent;
  border-bottom: 0;
  border-radius: 4px 4px 0 0;
  background: transparent !important;
  background-image: none;
  color: var(--as-text-muted) !important;
  font: inherit;
  font-size: 14px;
  font-weight: 600;
  cursor: pointer;
  white-space: nowrap;
}

.acct-tabs button:hover {
  color: var(--as-primary) !important;
  background: var(--as-bg-muted) !important;
}

.acct-tabs button.is-active {
  background: var(--as-bg) !important;
  border-color: var(--as-border);
  border-top: 2px solid var(--as-accent);
  color: var(--as-primary) !important;
  margin-bottom: -1px;
  padding-bottom: 1px;
}

.acct-body {
  display: block;
}

.acct-stack {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.acct-stack--sm {
  gap: 12px;
}

.acct-card {
  border: 1px solid var(--as-border);
  border-radius: 4px;
  background: var(--as-bg);
  overflow: hidden;
}

.acct-card__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 16px;
  border-bottom: 1px solid var(--as-border);
  background: var(--as-bg-muted);
}

.acct-card__head--sub {
  border-top: 1px solid var(--as-border);
}

.acct-card__head h3 {
  margin: 0;
  color: var(--as-text-strong);
  font-size: 15px;
  font-weight: 700;
}

.acct-card__body {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 16px;
}

.acct-card__foot {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  padding: 10px 16px;
  border-top: 1px solid var(--as-border);
  background: var(--as-bg-muted);
}

.acct-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

.acct-field {
  display: flex;
  flex-direction: column;
  gap: 5px;
  min-width: 0;
}

.acct-field label {
  color: var(--as-text-strong);
  font-size: 13.5px;
  font-weight: 600;
}

.acct-field input,
.acct-field select,
.acct-field textarea,
.acct-inline-form input,
.acct-token-form input[type='text'],
.acct-token-form input[type='number'] {
  width: 100%;
  min-height: 34px;
  padding: 6px 10px;
  border: 1px solid var(--as-border);
  border-radius: 4px;
  background: var(--as-bg);
  color: var(--as-text);
  font: inherit;
  font-size: 14px;
}

.acct-field textarea {
  min-height: 88px;
  resize: vertical;
}

.acct-field input:disabled {
  background: var(--as-bg-elevated);
  color: var(--as-text-muted);
}

.acct-field input:focus,
.acct-field select:focus,
.acct-field textarea:focus,
.acct-inline-form input:focus,
.acct-token-form input:focus {
  outline: none;
  border-color: var(--as-primary);
}

.acct-email-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.acct-email-row input {
  flex: 1 1 220px;
  width: auto;
}

.acct-inline-form,
.acct-token-form {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.acct-grow {
  flex: 1 1 200px;
  width: auto !important;
}

.acct-days {
  width: 110px !important;
  flex: 0 0 110px;
}

.acct-check {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 13.5px;
  color: var(--as-text);
  cursor: pointer;
  white-space: nowrap;
}

.acct-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  height: 34px;
  padding: 0 14px;
  border: 1px solid var(--as-border);
  border-radius: 4px;
  background: var(--as-bg-muted);
  color: var(--as-text-strong);
  font: inherit;
  font-size: 13.5px;
  font-weight: 600;
  cursor: pointer;
  white-space: nowrap;
}

.acct-btn:hover:not(:disabled) {
  background: var(--as-bg-elevated);
}

.acct-btn:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

.acct-btn--primary {
  border-color: var(--as-primary);
  background: var(--as-primary);
  color: #ffffff;
}

.acct-settings[data-theme='dark'] .acct-btn--primary {
  color: #111111;
}

.acct-btn--primary:hover:not(:disabled) {
  filter: brightness(1.06);
  background: var(--as-primary);
}

.acct-btn--secondary {
  border-color: var(--as-border);
  background: var(--as-bg);
  color: var(--as-text);
}

.acct-btn--danger {
  height: 28px;
  padding: 0 10px;
  border-color: var(--as-err-bd);
  background: var(--as-err-bg);
  color: var(--as-err-fg);
  font-size: 12.5px;
}

.acct-pill {
  display: inline-flex;
  align-items: center;
  padding: 2px 8px;
  border: 1px solid var(--as-border);
  border-radius: 4px;
  font-size: 12.5px;
  font-weight: 600;
  white-space: nowrap;
}

.acct-pill--success {
  border-color: var(--as-success-bd);
  background: var(--as-success-bg);
  color: var(--as-success-fg);
}

.acct-pill--warning {
  border-color: var(--as-warn-bd);
  background: var(--as-warn-bg);
  color: var(--as-warn-fg);
}

.acct-alert {
  padding: 8px 12px;
  border: 1px solid var(--as-border);
  border-radius: 4px;
  font-size: 13.5px;
}

.acct-alert--error {
  border-color: var(--as-err-bd);
  background: var(--as-err-bg);
  color: var(--as-err-fg);
}

.acct-alert--success {
  border-color: var(--as-success-bd);
  background: var(--as-success-bg);
  color: var(--as-success-fg);
}

.acct-alert--info {
  border-color: var(--as-info-bd);
  background: var(--as-info-bg);
  color: var(--as-info-fg);
}

.acct-feedback {
  font-size: 13px;
}

.acct-feedback--success {
  color: var(--as-success-fg);
}

.acct-feedback--error {
  color: var(--as-err-fg);
}

.acct-link {
  color: var(--as-primary);
  font-size: 13.5px;
  font-weight: 600;
  text-decoration: none;
}

.acct-link:hover {
  text-decoration: underline;
}

.acct-break {
  word-break: break-all;
}

.acct-muted {
  margin: 0;
  color: var(--as-text-muted);
  font-size: 13.5px;
}

.acct-divider {
  margin: 4px 0;
  border: 0;
  border-top: 1px solid var(--as-border-muted);
}

.acct-subsection {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.acct-subsection h4 {
  margin: 0;
  color: var(--as-text-strong);
  font-size: 14px;
  font-weight: 700;
}

.acct-code-box {
  margin: 0;
  padding: 8px 10px;
  border: 1px solid var(--as-border);
  border-radius: 4px;
  background: var(--as-bg-muted);
  font-size: 12.5px;
  overflow-x: auto;
}

.acct-secret-box {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 8px;
  padding: 10px 12px;
  border: 1px dashed var(--as-border);
  border-radius: 4px;
  background: var(--as-bg-muted);
}

.acct-secret-box__label {
  color: var(--as-text-strong);
  font-size: 13px;
  font-weight: 700;
}

.acct-secret-box pre {
  width: 100%;
  margin: 0;
  overflow-x: auto;
  font-size: 13px;
}

.acct-table-wrap {
  overflow-x: auto;
  border: 1px solid var(--as-border);
  border-radius: 4px;
}

.acct-table {
  width: 100%;
  border-collapse: collapse;
  font-size: 13.5px;
}

.acct-table th {
  padding: 8px 12px;
  border-bottom: 1px solid var(--as-border);
  background: var(--as-bg-elevated);
  color: var(--as-text-strong);
  font-size: 12.5px;
  font-weight: 700;
  text-align: left;
  white-space: nowrap;
}

.acct-table td {
  padding: 8px 12px;
  border-top: 1px solid var(--as-border-muted);
  color: var(--as-text);
  vertical-align: middle;
}

.acct-table__actions {
  text-align: right;
  white-space: nowrap;
}

@media (max-width: 680px) {
  .acct-grid {
    grid-template-columns: 1fr;
  }

  .acct-card__head {
    flex-direction: column;
    align-items: flex-start;
  }
}
</style>
