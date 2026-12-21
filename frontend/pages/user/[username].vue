<script setup lang="ts">
import type { HeatmapResponse, UserDetailResponse } from '~/types/api'
import { ApiRequestError } from '~/composables/useApi'
import { buildActivityGrid } from '~/utils/activity'
import { gravatar } from '~/utils/gravatar'

// Port of vnoj/templates/user/user-base.html + user-about.html.
// users.scss lays out .user-info-page as a two-column grid of .user-sidebar
// and .user-content, and colours the heatmap through .activity-0..4, so those
// names are what the markup uses.
const route = useRoute()
const api = useApi()
const { user: me } = useAuth()

const username = computed(() => String(route.params.username))

const { data, error } = await useAsyncData(
  () => `user-${username.value}`,
  () => api.get<UserDetailResponse>(`/users/${username.value}`),
)

if (error.value) {
  const status = error.value instanceof ApiRequestError ? error.value.status : 500
  throw createError({
    statusCode: status,
    statusMessage: status === 404 ? 'Không tìm thấy người dùng này' : error.value.message,
    fatal: true,
  })
}

const { data: heatmap } = await useAsyncData(
  () => `heatmap-${username.value}`,
  () => api.get<HeatmapResponse>(`/users/${username.value}/heatmap`).catch(() => ({ heatmap: [] })),
)

const u = computed(() => data.value?.user)
const isSelf = computed(() => me.value?.username === username.value)

useHead(() => ({ title: u.value?.display_name || username.value }))

const grid = computed(() => {
  const counts: Record<string, number> = {}
  for (const d of heatmap.value?.heatmap ?? []) counts[d.day] = d.count
  return buildActivityGrid(counts)
})

const WEEKDAYS = ['CN', 'T2', 'T3', 'T4', 'T5', 'T6', 'T7']

const tabs = computed(() => {
  const t = [
    { name: 'about', icon: 'fa-info-circle', text: 'Thông tin', to: `/user/${username.value}` },
  ]
  if (isSelf.value) {
    t.push({ name: 'edit', icon: 'fa-edit', text: 'Chỉnh sửa hồ sơ', to: '/settings' })
  }
  return t
})

/** The email row is only rendered for the account owner, as upstream. */
const showEmail = computed(() => isSelf.value || me.value?.is_superuser === true)
</script>

<template>
  <div v-if="u">
    <PageTabs :title="u.display_name || u.username" :tabs="tabs" active="about" />

    <div id="content-body">
      <div class="user-info-page">
        <div class="user-sidebar">
          <img :src="u.avatar_url || gravatar(showEmail ? u.email : u.username, 135)" class="user-gravatar" alt="" />
          <br />
          <div v-if="showEmail">
            <b class="semibold">Email:</b>
            <span style="word-wrap: break-word">{{ u.email }}</span>
          </div>
          <div>
            <b>Số bài đã giải: {{ data?.solved_count ?? 0 }}</b>
          </div>
          <div>
            <b class="semibold">Tổng điểm:</b>&nbsp;<span :title="(u.performance_points ?? 0).toFixed(2)">
              {{ (u.performance_points ?? 0).toFixed(2) }}
            </span>
          </div>

          <br />
          <div>
            <NuxtLink :to="`/submissions?user=${u.username}`">Xem các bài nộp</NuxtLink>
          </div>

          <template v-if="u.rating !== null">
            <br />
            <div><b class="semibold">Rating:</b> <RatingNumber :rating="u.rating" /></div>
            <div v-if="u.max_rating !== null">
              <b class="semibold">Rating tối đa:</b> <RatingNumber :rating="u.max_rating" />
            </div>
          </template>
        </div>

        <div class="user-content">
          <div class="content-description">
            <p v-if="data?.organizations.length" style="margin-top: 0">
              <b>Từ</b>
              <template v-for="(org, i) in data.organizations" :key="org.id">
                <NuxtLink :to="`/organization/${org.slug}`">{{ org.name }}</NuxtLink
                ><span v-if="i < data.organizations.length - 1">, </span>
              </template>
            </p>

            <template v-if="u.about">
              <h4>Thông tin</h4>
              <MarkdownStatement :source="u.about" />
            </template>
            <template v-else>
              <i>{{ isSelf ? 'Bạn chưa cung cấp thông tin về bản thân.' : 'Người dùng không chia sẻ thông tin.' }}</i>
              <br />
            </template>

            <h4 id="submission-activity-header">{{ grid.total }} bài nộp trong năm qua</h4>
            <div id="submission-activity">
              <div id="submission-activity-display">
                <div class="h-scrollable-table">
                  <table id="submission-activity-table">
                    <tr v-for="(row, w) in grid.rows" :id="`submission-${w}`" :key="w">
                      <th class="submission-date-col info-text">{{ WEEKDAYS[w] }}</th>
                      <td
                        v-for="(cell, i) in row"
                        :key="i"
                        :class="cell ? ['activity-label', `activity-${cell.level}`] : ['activity-blank']"
                        :data-day="cell?.dayNum"
                        :aria-label="cell ? `${cell.activity} bài nộp ngày ${cell.isoDate}` : undefined"
                      >
                        <div></div>
                      </td>
                    </tr>
                  </table>
                </div>
                <div class="info-bar">
                  <span id="submission-total-count" class="info-text">{{ grid.total }} bài nộp</span>
                  <table class="info-table">
                    <tbody>
                      <tr>
                        <th class="info-table-text info-text">Ít</th>
                        <td class="activity-0"><div></div></td>
                        <td class="activity-1"><div></div></td>
                        <td class="activity-2"><div></div></td>
                        <td class="activity-3"><div></div></td>
                        <td class="activity-4"><div></div></td>
                        <th class="info-table-text info-text">Nhiều</th>
                      </tr>
                    </tbody>
                  </table>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.user-content {
  min-width: 0;
  max-width: 100%;
}

.content-description {
  overflow-wrap: anywhere;
}

.info-bar {
  flex-wrap: wrap;
  gap: 4px;
}

.info-table {
  width: auto !important;
  min-width: 0 !important;
}

.info-table-text {
  width: auto !important;
  white-space: nowrap;
  padding: 0 4px;
}

@media (max-width: 600px) {
  #submission-activity-table {
    min-width: 520px;
  }
}
</style>
