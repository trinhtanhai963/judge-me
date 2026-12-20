export default defineNuxtRouteMiddleware(async (to) => {
  const { user, isStaff, fetchMe } = useAuth()

  if (user.value === null) {
    await fetchMe()
  }

  if (user.value === null) {
    return navigateTo(`/login?next=${encodeURIComponent(to.fullPath)}`)
  }

  if (!isStaff.value) {
    throw createError({ statusCode: 403, statusMessage: 'Chỉ dành cho staff' })
  }
})
