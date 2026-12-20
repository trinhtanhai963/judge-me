import type { MeResponse, MessageResponse, RegisterResponse } from '~/types/api'
import { ApiRequestError } from './useApi'

/**
 * Current-user state.
 *
 * `useState` keeps the value in the SSR payload, so the navbar renders with
 * the right user in the server HTML instead of flashing an anonymous state
 * on hydration.
 */
export function useAuth() {
  const user = useState<MeResponse | null>('auth:user', () => null)
  const api = useApi()

  async function fetchMe() {
    try {
      user.value = await api.get<MeResponse>('/auth/me')
    } catch (err) {
      // 401 just means "not logged in" — not an error worth surfacing.
      if (err instanceof ApiRequestError && err.status === 401) {
        user.value = null
        return
      }
      throw err
    }
  }

  /** Cookie mode: the server sets `vnoj_session`, nothing to store here. */
  async function login(username: string, password: string, totpCode?: string) {
    const payload: Record<string, string> = { username, password }
    if (totpCode?.trim()) payload.totp_code = totpCode.trim()
    await api.post('/auth/login', payload)
    await fetchMe()
  }

  async function register(
    username: string,
    email: string,
    password: string,
    displayName?: string,
    timezone?: string,
    languageId?: string
  ) {
    return await api.post<RegisterResponse>('/auth/register', {
      username,
      email,
      password,
      display_name: displayName,
      timezone,
      language_id: languageId,
    })
  }

  async function logout() {
    try {
      await api.post('/auth/logout')
    } finally {
      user.value = null
    }
  }

  async function forgotPassword(email: string) {
    return await api.post<MessageResponse>('/auth/forgot-password', { email })
  }

  async function resetPassword(token: string, newPassword: string) {
    return await api.post<MessageResponse>('/auth/reset-password', { token, new_password: newPassword })
  }

  async function verifyEmail(token: string) {
    return await api.post<MessageResponse>('/auth/verify-email', { token })
  }

  async function resendVerification(email: string) {
    return await api.post<MessageResponse>('/auth/resend-verification', { email })
  }

  async function changePassword(oldPassword: string, newPassword: string) {
    return await api.post<MessageResponse>('/auth/change-password', { old_password: oldPassword, new_password: newPassword })
  }

  return {
    user,
    isLoggedIn: computed(() => user.value !== null),
    isEmailVerified: computed(() => user.value?.email_verified ?? false),
    isStaff: computed(() => user.value?.is_staff === true),
    isSuperuser: computed(() => user.value?.is_superuser === true),
    displayName: computed(() => user.value?.display_name || user.value?.username || ''),
    fetchMe,
    login,
    register,
    logout,
    forgotPassword,
    resetPassword,
    verifyEmail,
    resendVerification,
    changePassword,
  }
}
