/**
 * Resolve the session during SSR so the first HTML the browser gets already
 * shows the logged-in navbar. Without this the page renders anonymous and
 * flips after hydration.
 */
export default defineNuxtPlugin(async () => {
  const { user, fetchMe } = useAuth()
  if (user.value !== null) return
  try {
    await fetchMe()
  } catch {
    // Backend unreachable at render time: fall back to anonymous rather than
    // failing the whole page.
  }
})
