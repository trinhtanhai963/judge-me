export default defineNuxtRouteMiddleware(async (to) => {
  const needsSetup = useState<boolean | null>('setup:needs', () => null)

  if (needsSetup.value === null) {
    try {
      const api = useApi()
      const res = await api.get<{ needs_setup: boolean }>('/setup/status')
      needsSetup.value = Boolean(res.needs_setup)
    } catch {
      needsSetup.value = false
    }
  }

  if (needsSetup.value === true && to.path !== '/setup') {
    return navigateTo('/setup')
  }
  if (needsSetup.value === false && to.path === '/setup') {
    return navigateTo('/')
  }
})
