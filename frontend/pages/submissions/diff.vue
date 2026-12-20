<script setup lang="ts">
interface DiffLine {
  type: 'eq' | 'del' | 'add'
  text: string
}

interface DiffResponse {
  a: number
  b: number
  lang_a?: string
  lang_b?: string
  source_a?: string
  source_b?: string
  truncated?: boolean
  lines: DiffLine[]
}

type DiffMode = 'server' | 'client'

const MAX_CLIENT_DIFF_LINES = 2000
const MAX_MYERS_EDIT_DIST = 400

function computeMyersDiff(a: string, b: string, maxLines = MAX_CLIENT_DIFF_LINES, maxD = MAX_MYERS_EDIT_DIST): { lines: DiffLine[]; truncated: boolean } {
  const la = a.replace(/\r\n/g, '\n').split('\n')
  const lb = b.replace(/\r\n/g, '\n').split('\n')

  let prefix = 0
  while (prefix < la.length && prefix < lb.length && la[prefix] === lb[prefix]) {
    prefix++
  }

  const out: DiffLine[] = []
  let truncated = false
  const pushLine = (type: DiffLine['type'], text: string): boolean => {
    if (out.length >= maxLines) {
      truncated = true
      return false
    }
    out.push({ type, text })
    return true
  }

  if (prefix === la.length && prefix === lb.length) {
    for (let i = 0; i < la.length; i++) {
      if (!pushLine('eq', la[i] ?? '')) break
    }
    return { lines: out, truncated }
  }

  let suffix = 0
  while (
    suffix < la.length - prefix &&
    suffix < lb.length - prefix &&
    la[la.length - 1 - suffix] === lb[lb.length - 1 - suffix]
  ) {
    suffix++
  }

  for (let i = 0; i < prefix; i++) {
    if (!pushLine('eq', la[i] ?? '')) return { lines: out, truncated: true }
  }

  const midA = la.slice(prefix, la.length - suffix)
  const midB = lb.slice(prefix, lb.length - suffix)
  const n = midA.length
  const m = midB.length

  if (n === 0) {
    for (const s of midB) {
      if (!pushLine('add', s)) return { lines: out, truncated: true }
    }
  } else if (m === 0) {
    for (const s of midA) {
      if (!pushLine('del', s)) return { lines: out, truncated: true }
    }
  } else {
    const maxEdit = Math.min(n + m, maxD)
    const offset = maxEdit
    const v = new Int32Array(2 * maxEdit + 1)
    const trace: Int32Array[] = []
    let found = false

    for (let d = 0; d <= maxEdit; d++) {
      trace.push(v.slice())
      for (let k = -d; k <= d; k += 2) {
        const kIdx = k + offset
        let x: number
        if (k === -d || (k !== d && (v[kIdx - 1] ?? 0) < (v[kIdx + 1] ?? 0))) {
          x = v[kIdx + 1] ?? 0
        } else {
          x = (v[kIdx - 1] ?? 0) + 1
        }
        let y = x - k
        while (x < n && y < m && midA[x] === midB[y]) {
          x++
          y++
        }
        v[kIdx] = x
        if (x >= n && y >= m) {
          found = true
          break
        }
      }
      if (found) break
    }

    if (!found) {
      for (const s of midA) {
        if (!pushLine('del', s)) return { lines: out, truncated: true }
      }
      for (const s of midB) {
        if (!pushLine('add', s)) return { lines: out, truncated: true }
      }
    } else {
      const rev: DiffLine[] = []
      let x = n
      let y = m
      for (let d = trace.length - 1; d >= 0; d--) {
        const prev = trace[d]
        if (!prev) break
        const k = x - y
        const kIdx = k + offset
        let prevK: number
        if (k === -d || (k !== d && (prev[kIdx - 1] ?? 0) < (prev[kIdx + 1] ?? 0))) {
          prevK = k + 1
        } else {
          prevK = k - 1
        }
        const prevX = prev[prevK + offset] ?? 0
        const prevY = prevX - prevK

        while (x > prevX && y > prevY) {
          rev.push({ type: 'eq', text: midA[x - 1] ?? '' })
          x--
          y--
        }
        if (d > 0) {
          if (x === prevX) {
            rev.push({ type: 'add', text: midB[y - 1] ?? '' })
          } else {
            rev.push({ type: 'del', text: midA[x - 1] ?? '' })
          }
        }
        x = prevX
        y = prevY
      }
      for (let i = rev.length - 1; i >= 0; i--) {
        const item = rev[i]
        if (item && !pushLine(item.type, item.text)) return { lines: out, truncated: true }
      }
    }
  }

  for (let i = la.length - suffix; i < la.length; i++) {
    if (!pushLine('eq', la[i] ?? '')) return { lines: out, truncated: true }
  }
  return { lines: out, truncated }
}

const route = useRoute()
const idA = ref(String(route.query.a || ''))
const idB = ref(String(route.query.b || ''))
const mode = ref<DiffMode>(route.query.mode === 'client' ? 'client' : 'server')
const loading = ref(false)
const errMsg = ref('')
const result = ref<DiffResponse | null>(null)

useHead({ title: 'So sánh mã nguồn bài nộp' })

const api = useApi()

const stats = computed(() => {
  let eq = 0
  let del = 0
  let add = 0
  for (const l of result.value?.lines ?? []) {
    if (l.type === 'eq') eq++
    else if (l.type === 'del') del++
    else if (l.type === 'add') add++
  }
  return { eq, del, add }
})

async function runDiff() {
  const a = Number(idA.value)
  const b = Number(idB.value)
  if (!a || !b || a <= 0 || b <= 0) {
    errMsg.value = 'Vui lòng nhập 2 ID bài nộp hợp lệ.'
    return
  }
  loading.value = true
  errMsg.value = ''
  result.value = null
  try {
    const res = await api.get<DiffResponse>('/submissions/diff', { a, b, mode: mode.value })
    if (mode.value === 'client' && typeof res.source_a === 'string' && typeof res.source_b === 'string') {
      const computedDiff = computeMyersDiff(res.source_a, res.source_b)
      res.lines = computedDiff.lines
      res.truncated = computedDiff.truncated
    }
    result.value = res
  } catch (e: unknown) {
    errMsg.value = e instanceof Error ? e.message : 'Không thể so sánh mã nguồn.'
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  if (idA.value && idB.value) {
    runDiff()
  }
})
</script>

<template>
  <div id="content-body">
    <h2>So sánh mã nguồn bài nộp</h2>
    <form style="display: flex; flex-wrap: wrap; gap: 0.5em; align-items: center; margin: 1em 0" @submit.prevent="runDiff">
      <input v-model="idA" type="number" min="1" placeholder="ID bài A" style="padding: 0.35em 0.5em; width: 10em">
      <input v-model="idB" type="number" min="1" placeholder="ID bài B" style="padding: 0.35em 0.5em; width: 10em">
      <select v-model="mode" style="padding: 0.35em 0.5em">
        <option value="server">Server diff</option>
        <option value="client">Client Myers diff</option>
      </select>
      <button type="submit" class="inline-button" :disabled="loading">
        {{ loading ? 'Đang so sánh...' : 'So sánh' }}
      </button>
    </form>

    <div v-if="errMsg" class="alert alert-warning">{{ errMsg }}</div>

    <div v-if="result">
      <div style="display: flex; flex-wrap: wrap; gap: 1em; align-items: center; margin-bottom: 0.6em; font-size: 0.9em">
        <span>
          #{{ result.a }}<template v-if="result.lang_a"> ({{ result.lang_a }})</template>
          vs
          #{{ result.b }}<template v-if="result.lang_b"> ({{ result.lang_b }})</template>
        </span>
        <span style="color: #1a7f37">+{{ stats.add }}</span>
        <span style="color: #cf222e">-{{ stats.del }}</span>
        <span style="opacity: 0.75">={{ stats.eq }}</span>
        <span style="opacity: 0.75">({{ mode === 'client' ? 'Myers client' : 'Server LCS' }})</span>
      </div>

      <div v-if="result.truncated" class="alert alert-info" style="margin-bottom: 0.6em">
        Kết quả diff quá dài và đã được giới hạn ở {{ result.lines.length }} dòng đầu.
      </div>

      <div style="overflow-x: auto; border: 1px solid #ccc; border-radius: 4px">
        <pre style="margin: 0; font-size: 0.88em; line-height: 1.45"><div
          v-for="(line, i) in result.lines"
          :key="i"
          :style="{
            padding: '0 0.75em',
            background: line.type === 'add' ? 'rgba(46, 160, 67, 0.18)' : line.type === 'del' ? 'rgba(248, 81, 73, 0.18)' : 'transparent',
          }"
        ><span>{{ line.type === 'add' ? '+' : line.type === 'del' ? '-' : ' ' }} </span>{{ line.text }}</div></pre>
      </div>
    </div>
  </div>
</template>
