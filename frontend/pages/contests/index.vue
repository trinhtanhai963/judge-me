<script setup lang="ts">
import type { ContestItem, ContestListResponse } from '~/types/api'

useHead({ title: 'Các kỳ thi' })

const route = useRoute()
const router = useRouter()
const api = useApi()

const tab = computed(() => String(route.query.tab ?? 'all'))
const searchQuery = ref(String(route.query.search ?? ''))
const page = computed(() => Number(route.query.page ?? 1) || 1)
const PER_PAGE = 20

const { data, pending, error } = await useAsyncData(
  () => `contests-${tab.value}-${page.value}-${searchQuery.value}`,
  () => api.get<ContestListResponse>('/contests', {
    tab: tab.value === 'all' ? undefined : tab.value,
    page: page.value,
    per_page: PER_PAGE,
    search: searchQuery.value || undefined,
  }),
  { watch: [() => route.query] },
)

function setTab(t: string) {
  router.push({ query: { ...route.query, tab: t === 'all' ? undefined : t, page: 1 } })
}

function handleSearch() {
  router.push({ query: { ...route.query, search: searchQuery.value || undefined, page: 1 } })
}

function formatDate(iso: string) {
  if (!iso) return ''
  return new Date(iso).toLocaleString('vi-VN', {
    dateStyle: 'medium',
    timeStyle: 'short',
  })
}

function formatDateRange(c: ContestItem) {
  const start = formatDate(c.start_time)
  const end = formatDate(c.end_time)
  if (start && end) return `${start} - ${end}`
  return start || end
}

function getStatusCategory(c: ContestItem): 'ongoing' | 'upcoming' | 'past' {
  const now = new Date().getTime()
  const start = new Date(c.start_time).getTime()
  const end = new Date(c.end_time).getTime()
  if (now < start) return 'upcoming'
  if (now >= start && now <= end) return 'ongoing'
  return 'past'
}

const ongoingContests = computed(() => (data.value?.contests ?? []).filter(c => getStatusCategory(c) === 'ongoing'))
const upcomingContests = computed(() => (data.value?.contests ?? []).filter(c => getStatusCategory(c) === 'upcoming'))
const pastContests = computed(() => (data.value?.contests ?? []).filter(c => getStatusCategory(c) === 'past'))
const allContests = computed(() => data.value?.contests ?? [])
</script>

<template>
  <div>
    <div class="tabs">
      <h2>Các kỳ thi</h2>
      <ul>
        <li class="tab" :class="{ active: tab === 'all' }">
          <a href="#" @click.prevent="setTab('all')"><i class="tab-icon fa fa-list"></i> Tất cả</a>
        </li>
        <li class="tab" :class="{ active: tab === 'current' }">
          <a href="#" @click.prevent="setTab('current')"><i class="tab-icon fa fa-play"></i> Đang diễn ra</a>
        </li>
        <li class="tab" :class="{ active: tab === 'upcoming' }">
          <a href="#" @click.prevent="setTab('upcoming')"><i class="tab-icon fa fa-clock-o"></i> Sắp diễn ra</a>
        </li>
        <li class="tab" :class="{ active: tab === 'past' }">
          <a href="#" @click.prevent="setTab('past')"><i class="tab-icon fa fa-history"></i> Đã kết thúc</a>
        </li>
      </ul>
    </div>

    <div id="content-body" class="content-description">
      <div v-if="error" class="alert alert-warning">
        {{ error.message }}
      </div>

      <div v-else>
        <!-- Custom Filtered Tab View -->
        <template v-if="tab !== 'all'">
          <div class="top-pagination-bar" style="display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 0.5em; margin-bottom: 1em;">
            <UiVPagination
              v-if="data && data.total > PER_PAGE"
              :page="data.page"
              :per-page="data.per_page"
              :total="data.total"
              @change="(p) => router.push({ query: { ...route.query, page: p } })"
            />
            <div style="display: flex; align-items: center;">
              <form id="search-form" name="form" action="" method="get" @submit.prevent="handleSearch">
                <input id="search" type="text" v-model="searchQuery" placeholder="Tìm kiếm kỳ thi..." />
              </form>
            </div>
          </div>

          <div class="h-scrollable-table">
            <table class="contest-list table striped">
              <thead>
                <tr>
                  <th style="width: 75%">Kỳ thi</th>
                  <th>Thí sinh</th>
                  <th style="width: 15%"></th>
                </tr>
              </thead>
              <tbody>
                <tr v-if="pending && !data">
                  <td colspan="3" class="text-center">Đang tải...</td>
                </tr>
                <tr v-else-if="!allContests.length">
                  <td colspan="3" class="text-center">Không có kỳ thi nào</td>
                </tr>
                <tr v-for="c in allContests" :key="c.id">
                  <td>
                    <div class="contest-block">
                      <NuxtLink :to="`/contests/${c.key}`" class="contest-list-title">
                        {{ c.name }}
                      </NuxtLink>
                      <span class="contest-tags">
                        <span v-if="c.is_organization_private" style="background-color: #cccccc; color: #000000" class="contest-tag">
                          <i class="fa fa-lock"></i> riêng tư
                        </span>
                        <span v-if="c.is_rated" style="background-color: #e54c14; color: #ffffff" class="contest-tag">
                          <i class="fa fa-bar-chart"></i> rated
                        </span>
                      </span>
                      <br />
                      <div class="time time-left">
                        {{ formatDateRange(c) }}
                      </div>
                    </div>
                  </td>
                  <td>
                    <NuxtLink :to="`/contests/${c.key}/ranking`">{{ c.user_count }}</NuxtLink>
                  </td>
                  <td>
                    <NuxtLink :to="`/contests/${c.key}`" class="unselectable button full participate-button join-warning">
                      {{ getStatusCategory(c) === 'past' ? 'Thi ảo' : 'Tham gia' }}
                    </NuxtLink>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </template>

        <!-- All Tab View: Structured Sections -->
        <template v-else>
          <div v-if="ongoingContests.length">
            <h4>Kỳ thi đang diễn ra</h4>
            <div class="h-scrollable-table">
              <table class="contest-list table striped">
                <thead>
                  <tr>
                    <th style="width: 75%">Kỳ thi</th>
                    <th>Thí sinh</th>
                    <th style="width: 15%"></th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="c in ongoingContests" :key="c.id">
                    <td>
                      <div class="contest-block">
                        <NuxtLink :to="`/contests/${c.key}`" class="contest-list-title">
                          {{ c.name }}
                        </NuxtLink>
                        <span class="contest-tags">
                          <span v-if="c.is_rated" style="background-color: #e54c14; color: #ffffff" class="contest-tag">
                            <i class="fa fa-bar-chart"></i> rated
                          </span>
                        </span>
                        <br />
                        <div class="time time-left">
                          {{ formatDateRange(c) }}
                        </div>
                      </div>
                    </td>
                    <td>
                      <NuxtLink :to="`/contests/${c.key}/ranking`">{{ c.user_count }}</NuxtLink>
                    </td>
                    <td>
                      <NuxtLink :to="`/contests/${c.key}`" class="unselectable button full participate-button join-warning">
                        Tham gia
                      </NuxtLink>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
            <br />
          </div>

          <div v-if="upcomingContests.length">
            <h4>Kỳ thi sắp diễn ra</h4>
            <div class="h-scrollable-table">
              <table class="contest-list table striped">
                <thead>
                  <tr>
                    <th style="width: 75%">Kỳ thi</th>
                    <th>Thí sinh</th>
                    <th style="width: 15%"></th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="c in upcomingContests" :key="c.id">
                    <td>
                      <div class="contest-block">
                        <NuxtLink :to="`/contests/${c.key}`" class="contest-list-title">
                          {{ c.name }}
                        </NuxtLink>
                        <span class="contest-tags">
                          <span v-if="c.is_rated" style="background-color: #e54c14; color: #ffffff" class="contest-tag">
                            <i class="fa fa-bar-chart"></i> rated
                          </span>
                        </span>
                        <br />
                        <div class="time time-left">
                          {{ formatDateRange(c) }}
                        </div>
                      </div>
                    </td>
                    <td>
                      <NuxtLink :to="`/contests/${c.key}/ranking`">{{ c.user_count }}</NuxtLink>
                    </td>
                    <td>
                      <NuxtLink :to="`/contests/${c.key}`" class="unselectable button full participate-button">
                        Xem
                      </NuxtLink>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
            <br />
          </div>

          <h4 id="past-contests">Kỳ thi đã kết thúc</h4>
          <div class="top-pagination-bar" style="display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 0.5em; margin-bottom: 1em;">
            <UiVPagination
              v-if="data && data.total > PER_PAGE"
              :page="data.page"
              :per-page="data.per_page"
              :total="data.total"
              @change="(p) => router.push({ query: { ...route.query, page: p } })"
            />
            <div style="display: flex; align-items: center;">
              <form id="search-form" name="form" action="" method="get" @submit.prevent="handleSearch">
                <input id="search" type="text" v-model="searchQuery" placeholder="Tìm kiếm kỳ thi..." />
              </form>
            </div>
          </div>

          <div class="h-scrollable-table">
            <table class="contest-list table striped">
              <thead>
                <tr>
                  <th style="width: 75%">Kỳ thi</th>
                  <th>Thí sinh</th>
                  <th style="width: 15%"></th>
                </tr>
              </thead>
              <tbody>
                <tr v-if="pending && !data">
                  <td colspan="3" class="text-center">Đang tải...</td>
                </tr>
                <tr v-else-if="!pastContests.length && !allContests.length">
                  <td colspan="3" class="text-center">Không có kỳ thi nào</td>
                </tr>
                <tr v-for="c in (pastContests.length ? pastContests : allContests)" :key="c.id">
                  <td>
                    <div class="contest-block">
                      <NuxtLink :to="`/contests/${c.key}`" class="contest-list-title">
                        {{ c.name }}
                      </NuxtLink>
                      <span class="contest-tags">
                        <span v-if="c.is_organization_private" style="background-color: #cccccc; color: #000000" class="contest-tag">
                          <i class="fa fa-lock"></i> riêng tư
                        </span>
                        <span v-if="c.is_rated" style="background-color: #e54c14; color: #ffffff" class="contest-tag">
                          <i class="fa fa-bar-chart"></i> rated
                        </span>
                      </span>
                      <br />
                      <div class="time time-left">
                        {{ formatDateRange(c) }}
                      </div>
                    </div>
                  </td>
                  <td>
                    <NuxtLink :to="`/contests/${c.key}/ranking`">{{ c.user_count }}</NuxtLink>
                  </td>
                  <td>
                    <NuxtLink :to="`/contests/${c.key}`" class="unselectable button full participate-button">
                      Thi ảo
                    </NuxtLink>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </template>
      </div>
    </div>
  </div>
</template>

<style scoped>
#search-form,
#search-form #search {
  max-width: 100%;
  box-sizing: border-box;
}
@media (max-width: 600px) {
  .tabs {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
  }

  .tabs ul {
    display: flex;
    flex-wrap: wrap;
    width: 100%;
    padding-left: 0;
  }

  .tabs ul li {
    white-space: nowrap;
  }
}
</style>
