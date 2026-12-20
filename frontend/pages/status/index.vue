<script setup lang="ts">
import type { JudgeListResponse } from '~/types/api'

// Port of vnoj/templates/status/judge-status.html + judge-status-table.html.
// The `Online` column is staff-only upstream (see_all_judges), and runtimes
// are omitted because the judge/runtime join has no endpoint yet.
// ponytail: no runtime column. Add when /judges exposes judge_runtimes.
useHead({ title: 'Trạng thái máy chấm' })

const api = useApi()
const { isStaff } = useAuth()

const { data, error } = await useAsyncData('judge-status', () =>
  api.get<JudgeListResponse>('/judges'),
)

const tabs = [{ name: 'judges', icon: 'fa-server', text: 'Máy chấm', to: '/status' }]

/** Coarse duration, as timedelta('localized') renders it upstream. */
function uptime(seconds: number | null): string {
  if (seconds === null) return 'N/A'
  const d = Math.floor(seconds / 86400)
  const h = Math.floor((seconds % 86400) / 3600)
  const m = Math.floor((seconds % 3600) / 60)
  if (d) return `${d} ngày ${h} giờ`
  if (h) return `${h} giờ ${m} phút`
  return `${m} phút`
}
</script>

<template>
  <div>
    <PageTabs title="Trạng thái máy chấm" :tabs="tabs" active="judges" />

    <div id="content-body">
      <div v-if="error" class="alert alert-warning">{{ error.message }}</div>

      <div v-else class="h-scrollable-table">
        <table id="judge-status" class="table striped">
          <thead>
            <tr>
              <th>Máy chấm</th>
              <th v-if="isStaff">Trực tuyến</th>
              <th>Thời gian hoạt động</th>
              <th>Ping</th>
              <th>Tải</th>
            </tr>
          </thead>
          <tbody>
            <tr v-if="!data?.judges.length">
              <td colspan="5"><em>Hiện không có máy chấm nào.</em></td>
            </tr>
            <tr v-for="j in data?.judges ?? []" v-else :key="j.id">
              <td>{{ j.name }}</td>
              <td v-if="isStaff">
                <i v-if="j.online" style="color: #44ad41" class="fa fa-check-circle"></i>
                <i v-else style="color: #de2121" class="fa fa-minus-circle"></i>
              </td>
              <td>{{ j.online ? uptime(j.uptime) : 'N/A' }}</td>
              <td class="ping">{{ j.online && j.ping !== null ? `${j.ping.toFixed(3)} ms` : 'N/A' }}</td>
              <td>{{ j.online && j.load !== null ? j.load.toFixed(3) : 'N/A' }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </div>
</template>

<!-- From vnoj/templates/status/media-css.html, which the original includes
     into {% block media %} on this page. -->
<style>
td.ping {
  white-space: nowrap;
}
</style>
