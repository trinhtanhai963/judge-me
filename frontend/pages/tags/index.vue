<script setup lang="ts">
interface TagItem {
  id: number
  name: string
  code: string
  group: string
  group_code?: string
  problem_count: number
}

interface TagProblem {
  code: string
  name: string
  points: number
  ac_rate: number
  user_count: number
}

interface TagFilterResponse {
  tags: string[]
  mode: 'and' | 'or'
  problems: TagProblem[]
}

useHead({ title: 'Nhãn bài tập (Tags)' })

const api = useApi()
const selectedTags = ref<string[]>([])
const filterMode = ref<'and' | 'or'>('and')
const tagProblems = ref<TagProblem[]>([])
const loadingProblems = ref(false)
const problemError = ref('')

const { data, error } = await useAsyncData<{ tags: TagItem[] }>(
  'tags-list',
  () => api.get<{ tags: TagItem[] }>('/tags'),
)

const tags = computed(() => data.value?.tags ?? [])

async function loadFilteredProblems() {
  if (!selectedTags.value.length) {
    tagProblems.value = []
    problemError.value = ''
    return
  }
  loadingProblems.value = true
  problemError.value = ''
  try {
    const params = new URLSearchParams({
      tags: selectedTags.value.join(','),
      mode: filterMode.value,
    })
    const res = await api.get<TagFilterResponse>(`/tags/filter?${params.toString()}`)
    tagProblems.value = res.problems ?? []
  } catch (e: unknown) {
    problemError.value = e instanceof Error ? e.message : 'Không tải được danh sách bài tập'
    tagProblems.value = []
  } finally {
    loadingProblems.value = false
  }
}

async function toggleTag(code: string) {
  const idx = selectedTags.value.indexOf(code)
  if (idx >= 0) {
    selectedTags.value.splice(idx, 1)
  } else {
    selectedTags.value.push(code)
  }
  await loadFilteredProblems()
}

async function setMode(mode: 'and' | 'or') {
  if (filterMode.value === mode) return
  filterMode.value = mode
  await loadFilteredProblems()
}

function clearSelection() {
  selectedTags.value = []
  tagProblems.value = []
  problemError.value = ''
}

async function openRandom() {
  problemError.value = ''
  try {
    let qs = ''
    if (selectedTags.value.length === 1) {
      qs = `?tag=${encodeURIComponent(selectedTags.value[0]!)}`
    } else if (selectedTags.value.length > 1) {
      const params = new URLSearchParams({
        tags: selectedTags.value.join(','),
        mode: filterMode.value,
      })
      qs = `?${params.toString()}`
    }
    const res = await api.get<{ code: string }>(`/problems/random${qs}`)
    if (res?.code) {
      await navigateTo(`/problems/${res.code}`)
    }
  } catch (e: unknown) {
    problemError.value = e instanceof Error ? e.message : 'Không tìm thấy bài tập ngẫu nhiên phù hợp'
  }
}
</script>

<template>
  <div id="content-body">
    <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 1em; flex-wrap: wrap; gap: 0.5em">
      <h2>Nhãn bài tập (Tags)</h2>
      <div style="display: flex; gap: 0.5em; align-items: center; flex-wrap: wrap">
        <div style="display: inline-flex; gap: 0.25em; align-items: center">
          <span>Chế độ:</span>
          <button
            type="button"
            class="inline-button"
            :style="filterMode === 'and' ? 'font-weight: 700; outline: 2px solid currentColor' : ''"
            @click="setMode('and')"
          >
            AND
          </button>
          <button
            type="button"
            class="inline-button"
            :style="filterMode === 'or' ? 'font-weight: 700; outline: 2px solid currentColor' : ''"
            @click="setMode('or')"
          >
            OR
          </button>
        </div>
        <button v-if="selectedTags.length" type="button" class="inline-button" @click="clearSelection">
          Xóa chọn ({{ selectedTags.length }})
        </button>
        <button type="button" class="inline-button" @click="openRandom">
          Bài ngẫu nhiên
        </button>
      </div>
    </div>

    <div v-if="error" class="alert alert-warning">
      Không tải được danh sách tag: {{ error.message }}
    </div>
    <div v-else-if="!tags.length" class="alert alert-info">
      Chưa có tag nào.
    </div>
    <div v-else style="display: flex; flex-wrap: wrap; gap: 0.5em; margin-bottom: 1.5em">
      <button
        v-for="t in tags"
        :key="t.code"
        type="button"
        class="inline-button"
        :style="selectedTags.includes(t.code) ? 'font-weight: 700; outline: 2px solid currentColor' : ''"
        @click="toggleTag(t.code)"
      >
        {{ t.name }} ({{ t.problem_count }})
      </button>
    </div>

    <div v-if="problemError && !selectedTags.length" class="alert alert-warning" style="margin-bottom: 1em">
      {{ problemError }}
    </div>

    <div v-if="selectedTags.length">
      <h3>
        Bài tập có tag: {{ selectedTags.join(filterMode === 'and' ? ' AND ' : ' OR ') }}
      </h3>
      <div v-if="loadingProblems" class="alert alert-info">Đang tải...</div>
      <div v-else-if="problemError" class="alert alert-warning">{{ problemError }}</div>
      <div v-else-if="!tagProblems.length" class="alert alert-info">Không có bài tập công khai nào.</div>
      <div v-else class="h-scrollable-table">
        <table class="table striped">
          <thead>
            <tr>
              <th>Mã bài</th>
              <th>Tên bài</th>
              <th>Điểm</th>
              <th>Tỉ lệ AC</th>
              <th>Số người AC</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="p in tagProblems" :key="p.code">
              <td><NuxtLink :to="`/problems/${p.code}`">{{ p.code }}</NuxtLink></td>
              <td><NuxtLink :to="`/problems/${p.code}`">{{ p.name }}</NuxtLink></td>
              <td>{{ p.points }}</td>
              <td>{{ p.ac_rate.toFixed(1) }}%</td>
              <td>{{ p.user_count }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </div>
</template>
