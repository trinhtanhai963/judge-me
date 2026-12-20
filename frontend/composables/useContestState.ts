/**
 * The contest the user is sitting in, for the whole app.
 *
 * The Go API resolves this once per request (ContestMiddleware, the port of
 * Django's `request.participation` / `request.in_contest`) and ships it on
 * `/auth/me`, so every page gets the same answer. Pages must read it from here
 * rather than inferring from whichever contest endpoint they happen to call —
 * that is why the ranking page used to show "Join contest" while the detail page
 * showed "Leave".
 */
export function useContestState(contestKey?: MaybeRefOrGetter<string>) {
  const { user } = useAuth()

  const current = computed(() => user.value?.current_contest ?? null)

  /** In *some* contest. */
  const inAnyContest = computed(() => current.value !== null)

  /** In *this* contest — the check the join/leave button needs. */
  const inThisContest = computed(() => {
    const key = contestKey === undefined ? undefined : toValue(contestKey)
    if (!key || !current.value) return false
    return current.value.key === key
  })

  const isVirtual = computed(() => (current.value?.virtual ?? 0) !== 0)

  return { current, inAnyContest, inThisContest, isVirtual }
}
