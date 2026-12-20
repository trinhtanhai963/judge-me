import type { ApiError } from '~/types/api'

/** Thrown by useApi so callers can branch on HTTP status. */
export class ApiRequestError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message)
    this.name = 'ApiRequestError'
  }
}

/**
 * Fetch wrapper for the Go API.
 *
 * Auth rides on the `vnoj_session` cookie, so requests must send credentials.
 * During SSR the browser cookie is not attached automatically — it is
 * forwarded from the incoming request instead, otherwise server-rendered HTML
 * would always look anonymous.
 */
export function useApi() {
  const config = useRuntimeConfig()

  function requestHeaders() {
    const headers: Record<string, string> = {}
    if (import.meta.server) {
      const cookie = useRequestHeaders(['cookie']).cookie
      if (cookie) headers.cookie = cookie
    }
    return headers
  }

  async function request<T>(path: string, opts: {
    method?: 'GET' | 'POST' | 'PUT' | 'DELETE'
    body?: Record<string, unknown>
    query?: Record<string, string | number | undefined>
  } = {}): Promise<T> {
    const base = import.meta.server ? config.apiBase : config.public.apiBase

    try {
      return await $fetch<T>(`${base}/api/v1${path}`, {
        method: opts.method ?? 'GET',
        body: opts.body,
        query: opts.query,
        headers: requestHeaders(),
        credentials: 'include',
      })
    } catch (err: unknown) {
      throw normalizeError(err)
    }
  }

  async function upload<T>(path: string, form: FormData): Promise<T> {
    const base = import.meta.server ? config.apiBase : config.public.apiBase
    try {
      return await $fetch<T>(`${base}/api/v1${path}`, {
        method: 'POST',
        body: form,
        headers: requestHeaders(),
        credentials: 'include',
      })
    } catch (err: unknown) {
      throw normalizeError(err)
    }
  }

  return {
    request,
    get: <T>(path: string, query?: Record<string, string | number | undefined>) =>
      request<T>(path, { query }),
    post: <T>(path: string, body?: Record<string, unknown>) => request<T>(path, { method: 'POST', body }),
    put: <T>(path: string, body?: Record<string, unknown>) => request<T>(path, { method: 'PUT', body }),
    del: <T>(path: string) => request<T>(path, { method: 'DELETE' }),
    upload,
  }
}

/**
 * The backend now returns `{error}` uniformly, but a proxy or gateway failure
 * can still produce plain text, so fall back to the raw string.
 */
function normalizeError(err: unknown): ApiRequestError {
  const e = err as { status?: number; statusCode?: number; data?: unknown; message?: string }
  const status = e.status ?? e.statusCode ?? 0
  const data = e.data

  if (typeof data === 'string' && data) return new ApiRequestError(status, data)
  if (data && typeof data === 'object' && typeof (data as ApiError).error === 'string') {
    return new ApiRequestError(status, (data as ApiError).error)
  }
  return new ApiRequestError(status, e.message ?? 'Đã xảy ra lỗi không xác định')
}
