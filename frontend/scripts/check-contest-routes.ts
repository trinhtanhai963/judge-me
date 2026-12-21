import assert from 'node:assert/strict'
import { contestDestination } from '../utils/contestRoutes.ts'

const code = 'aplusb'
const key = 'icpc_test_1'
const base = `/contests/${key}`
const problem = `/problems/${code}`
const query = { resubmit: '42' }
assert.deepEqual(contestDestination(problem, {}, code, key), { path: base + problem, query: {} })
assert.equal(contestDestination(base + problem, {}, code, key), undefined)
assert.equal(contestDestination('/problems/shortestpath', {}, 'shortestpath'), undefined)
assert.deepEqual(contestDestination(base + problem, {}, code), { path: problem, query: {} })
for (const url of [problem + '/submit', '/contests/old/submit']) {
  assert.deepEqual(contestDestination(url, query, code, key), { path: base + '/submit', query: { ...query, problem: code } })
}
assert.equal(contestDestination(problem + '/rank', {}, code, key), base + '/ranking')
assert.deepEqual(contestDestination(problem + '/editorial', {}, code, key), { path: base + problem, query: {} })
assert.deepEqual(contestDestination('/submissions', { problem: code, user: 'me', contest: 'old' }, code, key), {
  path: '/submissions', query: { problem: code, user: 'me', contest: key, contest_id: undefined, before: undefined },
})
assert.equal(contestDestination('/submissions', { problem: code, contest: key }, code, key), undefined)
console.log('contest routes: ok')
