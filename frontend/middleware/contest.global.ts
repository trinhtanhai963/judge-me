import type { ContestProblem } from '~/types/api'
import { contestDestination } from '~/utils/contestRoutes'

export default defineNuxtRouteMiddleware(async (to) => {
  const path = to.path.replace(/\/$/, '')
  const problemPage = /^\/(?:contests\/[^/]+\/)?problems\/[^/]+(?:\/(?:editorial|rank|submit))?$/.test(path)
  const contestSubmit = /^\/contests\/[^/]+\/submit$/.test(path)
  if (!problemPage && !contestSubmit && !(path === '/submissions' && to.query.problem)) return

  const code = String((problemPage ? to.params.code : to.query.problem) ?? '')
  const { user, fetchMe } = useAuth()
  const api = useApi()
  const snapshot = useContestProblems()
  const hydrating = import.meta.client && useNuxtApp().isHydrating
  // A different tab may have entered, left, or switched contests since the last page.
  if (import.meta.client && !hydrating && user.value) await fetchMe()
  const current = user.value?.current_contest
  if (current && (!hydrating || snapshot.value?.id !== current.id)) {
    const res = await api.get<{ problems: ContestProblem[] }>(`/contests/${current.key}/problems`)
    snapshot.value = { id: current.id, problems: res.problems }
  }
  if (!current) snapshot.value = null
  if (!code) return
  const member = snapshot.value?.problems.some(p => p.problem_code === code)
  const target = contestDestination(path, to.query, code, member ? current?.key : undefined)
  if (target) return navigateTo(typeof target === 'string' ? target : { ...target, hash: to.hash }, { replace: true })
})
