<script setup lang="ts">
interface RankedSubRow {
  rank: number
  submission_id: number
  username: string
  rating: number | null
  language: string
  points: number
  time: number
  memory: number
  result: string
  date: string
}

interface RankResponse {
  problem: string
  submissions: RankedSubRow[]
  total: number
  page: number
  per_page: number
}

const route = useRoute()
const code = computed(() => String(route.params.code || ''))
const page = ref(1)
const language = ref('')
useHead(() => ({ title: `Bảng xếp hạng - ${code.value}` }))

const api = useApi()
const { data, pending, error, refresh } = await useAsyncData<RankResponse>(
  () => `problem-rank-${code.value}-${language.value}-${page.value}`,
  () => {
    const params = new URLSearchParams({ page: String(page.value), per_page: '50' })
    if (language.value.trim()) params.set('language', language.value.trim())
    return api.get<RankResponse>(`/problems/${encodeURIComponent(code.value)}/rank?${params.toString()}`)
  },
  { watch: [code, page, language] },
)

const rows = computed(() => data.value?.submissions ?? [])
const totalPages = computed(() => Math.max(1, Math.ceil((data.value?.total ?? 0) / (data.value?.per_page ?? 50))))
</script>

<template>
  <div id="content-body">
    <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 1em">
      <h2>Bảng xếp hạng bài: <NuxtLink :to="`/problems/${code}`">{{ code }}</NuxtLink></h2>
      <div style="display: flex; gap: 0.5em; align-items: center">
        <input
          v-model="language"
          type="text"
          placeholder="Ngôn ngữ (vd: CPP20)"
          style="padding: 0.3em 0.5em; width: 12em"
          @change="page = 1"
        >
        <button type="button" class="inline-button" :disabled="pending" @click="refresh()">
          Lọc
        </button>
      </div>
    </div>

    <div v-if="error" class="alert alert-warning">
      Không tải được bảng xếp hạng: {{ error.message }}
    </div>
    <div v-else-if="!rows.length" class="alert alert-info">
      Chưa có bài nộp nào được chấm xong.
    </div>
    <div v-else style="overflow-x: auto">
      <table class="table striped">
        <thead>
          <tr>
            <th>#</th>
            <th>Người dùng</th>
            <th>Điểm</th>
            <th>Kết quả</th>
            <th>Thời gian (s)</th>
            <th>Bộ nhớ (KB)</th>
            <th>Ngôn ngữ</th>
            <th>Bài nộp</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="r in rows" :key="r.submission_id">
            <td>{{ r.rank }}</td>
            <td><NuxtLink :to="`/user/${r.username}`">{{ r.username }}</NuxtLink></td>
            <td>{{ r.points }}</td>
            <td><strong>{{ r.result }}</strong></td>
            <td>{{ r.time.toFixed(3) }}</td>
            <td>{{ Math.round(r.memory) }}</td>
            <td>{{ r.language }}</td>
            <td><NuxtLink :to="`/submissions/${r.submission_id}`">#{{ r.submission_id }}</NuxtLink></td>
          </tr>
        </tbody>
      </table>

      <div style="display: flex; gap: 0.75em; align-items: center; margin-top: 1em">
        <button type="button" class="inline-button" :disabled="page <= 1" @click="page -= 1">Trước</button>
        <span>Trang {{ page }} / {{ totalPages }} ({{ data?.total ?? 0 }} người dùng)</span>
        <button type="button" class="inline-button" :disabled="page >= totalPages" @click="page += 1">Sau</button>
      </div>
    </div>
  </div>
</template>
