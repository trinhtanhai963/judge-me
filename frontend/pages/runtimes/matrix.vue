<script setup lang="ts">
interface JudgeRuntimeRow {
  name: string
  tier: number
  disabled: boolean
  executors: Record<string, string>
  executor_flags?: Record<string, string>
}

interface MatrixResponse {
  judges: JudgeRuntimeRow[]
  languages: string[]
}

useHead({ title: 'Ma trận ngôn ngữ máy chấm' })

const api = useApi()
const { data, pending, error, refresh } = await useAsyncData<MatrixResponse>(
  'runtime-matrix',
  () => api.get<MatrixResponse>('/languages/matrix'),
)

const judges = computed(() => data.value?.judges ?? [])
const languages = computed(() => data.value?.languages ?? [])
</script>

<template>
  <div id="content-body">
    <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 1em">
      <h2>Ma trận phiên bản ngôn ngữ (Runtime Matrix)</h2>
      <button type="button" class="inline-button" :disabled="pending" @click="refresh()">
        Làm mới
      </button>
    </div>

    <div v-if="error" class="alert alert-warning">
      Không tải được ma trận ngôn ngữ: {{ error.message }}
    </div>
    <div v-else-if="!judges.length" class="alert alert-info">
      Hiện không có máy chấm nào đang kết nối.
    </div>
    <div v-else style="overflow-x: auto">
      <table class="table striped">
        <thead>
          <tr>
            <th>Ngôn ngữ</th>
            <th v-for="j in judges" :key="j.name">
              {{ j.name }}
              <div style="font-size: 0.8em; opacity: 0.75">
                Tier {{ j.tier }}<span v-if="j.disabled"> · tạm tắt</span>
              </div>
            </th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="lang in languages" :key="lang">
            <td><strong>{{ lang }}</strong></td>
            <td v-for="j in judges" :key="`${lang}-${j.name}`">
              <div v-if="j.executors[lang]">
                <div>{{ j.executors[lang] }}</div>
                <code v-if="j.executor_flags?.[lang]" style="font-size: 0.78em; opacity: 0.72">{{ j.executor_flags[lang] }}</code>
              </div>
              <span v-else style="opacity: 0.4">—</span>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>
