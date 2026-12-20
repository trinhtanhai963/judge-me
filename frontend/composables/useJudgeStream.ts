import type { JudgeEvent } from '~/types/api'

/**
 * Judge event stream.
 *
 * The bridge treats clients as pure listeners: there is no subscribe message,
 * the topic comes from the URL, and every payload is just
 * `{type, submission_id}` with no verdict data. So this composable is a
 * notification channel — on any event the caller refetches over REST, which
 * stays the single source of truth.
 *
 * Two server behaviours it has to tolerate (both verified in ws_hub.go /
 * grading.go): the server drops a connection whose 64-message buffer fills up,
 * and it rate-limits `test-case` events to 5 per 500 ms per submission. Hence
 * auto-reconnect plus a debounce on the refetch.
 */
export function useJudgeStream(
  path: MaybeRefOrGetter<string>,
  onEvent: (event: JudgeEvent) => void,
  opts: { debounceMs?: number; batchTerminal?: boolean } = {},
) {
  const connected = ref(false)
  const debounceMs = opts.debounceMs ?? 300
  const batchTerminal = opts.batchTerminal ?? false

  let socket: WebSocket | null = null
  let reconnectTimer: ReturnType<typeof setTimeout> | null = null
  let debounceTimer: ReturnType<typeof setTimeout> | null = null
  let attempt = 0
  let closedByUs = false
  let lastEvent: JudgeEvent | null = null

  function flush() {
    if (lastEvent) {
      onEvent(lastEvent)
      lastEvent = null
    }
  }

  function schedule(event: JudgeEvent) {
    lastEvent = event
    // Single-submission views deliver terminal states immediately; aggregate
    // list views can set batchTerminal to coalesce grading-end bursts.
    if (
      !batchTerminal &&
      ['grading-end', 'compile-error', 'compile-message', 'internal-error', 'terminated'].includes(event.type)
    ) {
      if (debounceTimer) clearTimeout(debounceTimer)
      debounceTimer = null
      flush()
      return
    }
    if (debounceTimer) return
    debounceTimer = setTimeout(() => {
      debounceTimer = null
      flush()
    }, debounceMs)
  }

  function connect() {
    if (!import.meta.client) return
    const isDev = import.meta.dev
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:'
    const host = isDev ? 'localhost:8080' : location.host
    const url = `${proto}//${host}${toValue(path)}`

    socket = new WebSocket(url)

    socket.onopen = () => {
      connected.value = true
      attempt = 0
      // Trigger a refresh to catch any events that happened between the initial fetch and WS connection
      onEvent({ type: 'processing', submission_id: 0 } as JudgeEvent)
    }

    socket.onmessage = (msg) => {
      try {
        schedule(JSON.parse(msg.data as string) as JudgeEvent)
      } catch {
        // Ignore anything that isn't the documented payload.
      }
    }

    socket.onclose = () => {
      connected.value = false
      socket = null
      if (closedByUs) return
      // Exponential backoff, capped at 30s.
      attempt++
      const delay = Math.min(1000 * 2 ** (attempt - 1), 30_000)
      reconnectTimer = setTimeout(connect, delay)
    }

    socket.onerror = () => {
      socket?.close()
    }
  }

  function disconnect() {
    closedByUs = true
    if (reconnectTimer) clearTimeout(reconnectTimer)
    if (debounceTimer) clearTimeout(debounceTimer)
    socket?.close()
    socket = null
    connected.value = false
  }

  onMounted(connect)
  onBeforeUnmount(disconnect)

  return { connected, disconnect }
}
