import type { LocationQuery, RouteLocationRaw } from 'vue-router'

// Use the server's active participation, never a contest key supplied by the link.
export function contestDestination(path: string, query: LocationQuery, code: string, key?: string): RouteLocationRaw | undefined {
  const problem = encodeURIComponent(code)
  const base = `/contests/${key}`
  if (/^\/contests\/[^/]+\/problems\//.test(path)) {
    const target = key ? `${base}/problems/${problem}` : `/problems/${problem}`
    if (path !== target) return { path: target, query }
    return
  }
  if (!key) return
  if (path === '/submissions') {
    if (query.contest !== key || query.contest_id) {
      return { path, query: { ...query, contest: key, contest_id: undefined, before: undefined } }
    }
    return
  }
  if (/^\/(?:problems|contests)\/[^/]+\/submit$/.test(path)) {
    if (path !== `${base}/submit`) return { path: `${base}/submit`, query: { ...query, problem: code } }
    return
  }
  if (/^\/problems\/[^/]+\/rank$/.test(path)) return `${base}/ranking`
  return { path: `${base}/problems/${problem}`, query }
}
