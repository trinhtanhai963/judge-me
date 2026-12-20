<script setup lang="ts">
import type { ContestAnnouncement, ContestParticipationAdmin } from '~/types/api'

const route = useRoute()
const api = useApi()
const toast = useToast()
const key = computed(() => String(route.params.key))

useHead(() => ({ title: `Sửa kỳ thi ${key.value}` }))

const section = ref<'settings' | 'announcements' | 'participants'>('settings')
const recomputing = ref(false)

async function recomputeAll() {
  if (!window.confirm(`Tính lại điểm và bảng xếp hạng cho toàn bộ thí sinh của ${key.value}?`)) return
  recomputing.value = true
  try {
    const res = await api.post<{ recomputed: number }>(`/contests/${encodeURIComponent(key.value)}/recompute`, {})
    toast.add({ title: 'Đã tính lại bảng điểm', description: `Đã cập nhật ${res.recomputed} lượt tham gia.`, color: 'success' })
  } catch (caught: unknown) {
    toast.add({ title: 'Không thể tính lại bảng điểm', description: caught instanceof Error ? caught.message : undefined, color: 'error' })
  } finally {
    recomputing.value = false
  }
}

const { data: annData, refresh: refreshAnns } = await useAsyncData(
  () => `admin-contest-anns-${key.value}`,
  () => api.get<{ announcements: ContestAnnouncement[] }>(`/contests/${encodeURIComponent(key.value)}/announcements`),
  { watch: [key] },
)

const annTitle = ref('')
const annDesc = ref('')
const annSaving = ref(false)

async function postAnnouncement() {
  if (!annTitle.value.trim() && !annDesc.value.trim()) {
    toast.add({ title: 'Nhập tiêu đề hoặc nội dung thông báo', color: 'warning' })
    return
  }
  annSaving.value = true
  try {
    await api.post(`/contests/${encodeURIComponent(key.value)}/announcements`, {
      title: annTitle.value.trim(),
      description: annDesc.value.trim(),
    })
    annTitle.value = ''
    annDesc.value = ''
    toast.add({ title: 'Đã đăng thông báo', color: 'success' })
    await refreshAnns()
  } catch (caught: unknown) {
    toast.add({ title: 'Không thể đăng thông báo', description: caught instanceof Error ? caught.message : undefined, color: 'error' })
  } finally {
    annSaving.value = false
  }
}

async function deleteAnnouncement(id: number) {
  if (!window.confirm('Xóa thông báo này?')) return
  try {
    await api.del(`/contests/${encodeURIComponent(key.value)}/announcements/${id}`)
    toast.add({ title: 'Đã xóa thông báo', color: 'success' })
    await refreshAnns()
  } catch (caught: unknown) {
    toast.add({ title: 'Không thể xóa thông báo', description: caught instanceof Error ? caught.message : undefined, color: 'error' })
  }
}

const { data: partData, pending: partPending, refresh: refreshParts } = await useAsyncData(
  () => `admin-contest-parts-${key.value}`,
  () => api.get<{ participations: ContestParticipationAdmin[] }>(`/contests/${encodeURIComponent(key.value)}/participations`),
  { watch: [key] },
)

async function toggleDisqualify(p: ContestParticipationAdmin) {
  const next = !p.is_disqualified
  const label = next ? `Loại thí sinh ${p.username}?` : `Khôi phục thí sinh ${p.username}?`
  if (!window.confirm(label)) return
  try {
    await api.post(`/contests/${encodeURIComponent(key.value)}/participations/${p.id}/disqualify`, {
      disqualified: next,
    })
    toast.add({ title: next ? 'Đã loại thí sinh' : 'Đã khôi phục thí sinh', description: p.username, color: 'success' })
    await refreshParts()
  } catch (caught: unknown) {
    toast.add({ title: 'Không thể cập nhật', description: caught instanceof Error ? caught.message : undefined, color: 'error' })
  }
}

function formatDate(iso: string | null) {
  if (!iso) return '—'
  return new Date(iso).toLocaleString('vi-VN', { dateStyle: 'short', timeStyle: 'short' })
}
</script>

<template>
  <div>
    <AdminPageHeader :title="`Sửa kỳ thi ${key}`" description="Cấu hình, thông báo và thí sinh.">
      <template #actions>
        <UButton icon="i-lucide-calculator" color="neutral" variant="outline" size="sm" label="Tính lại bảng điểm" :loading="recomputing" @click="recomputeAll" />
        <UButton :to="`/contests/${key}`" icon="i-lucide-external-link" color="neutral" variant="outline" size="sm" label="Xem trang thi" />
        <UButton :to="`/contests/${key}/ranking`" icon="i-lucide-list-ordered" color="neutral" variant="outline" size="sm" label="Bảng xếp hạng" />
      </template>
    </AdminPageHeader>

    <div class="contest-tabs">
      <button type="button" :class="{ active: section === 'settings' }" @click="section = 'settings'">
        Cấu hình &amp; đề bài
      </button>
      <button type="button" :class="{ active: section === 'announcements' }" @click="section = 'announcements'">
        Thông báo ({{ annData?.announcements.length || 0 }})
      </button>
      <button type="button" :class="{ active: section === 'participants' }" @click="section = 'participants'">
        Thí sinh ({{ partData?.participations.length || 0 }})
      </button>
    </div>

    <AdminContestForm v-show="section === 'settings'" :contest-key="key" />

    <div v-if="section === 'announcements'" class="contest-subgrid">
      <section class="adm-card">
        <div class="adm-card-head">
          <div>
            <h2>Đăng thông báo mới</h2>
            <p>Thí sinh đang mở bảng xếp hạng sẽ nhận cập nhật realtime.</p>
          </div>
        </div>
        <form class="adm-card-body contest-ann-form" @submit.prevent="postAnnouncement">
          <UFormField label="Tiêu đề">
            <UInput v-model="annTitle" class="w-full" placeholder="VD: Cập nhật đề bài B" />
          </UFormField>
          <UFormField label="Nội dung (Markdown)">
            <UTextarea v-model="annDesc" :rows="4" class="w-full" placeholder="Nội dung thông báo..." />
          </UFormField>
          <div>
            <UButton type="submit" icon="i-lucide-send" label="Đăng thông báo" :loading="annSaving" />
          </div>
        </form>
      </section>

      <section class="adm-card">
        <div class="adm-card-head">
          <div><h2>Danh sách thông báo</h2></div>
        </div>
        <div class="adm-table-wrap">
          <table class="adm-table">
            <thead>
              <tr>
                <th>Tiêu đề / Nội dung</th>
                <th>Thời gian</th>
                <th aria-label="Thao tác" />
              </tr>
            </thead>
            <tbody>
              <tr v-for="ann in annData?.announcements || []" :key="ann.id">
                <td>
                  <strong>{{ ann.title || 'Thông báo' }}</strong>
                  <span class="adm-subtext">{{ ann.description }}</span>
                </td>
                <td>{{ formatDate(ann.created_at) }}</td>
                <td>
                  <div class="adm-actions">
                    <UButton icon="i-lucide-trash-2" color="error" variant="ghost" size="xs" @click="deleteAnnouncement(ann.id)" />
                  </div>
                </td>
              </tr>
              <tr v-if="!annData?.announcements.length">
                <td colspan="3" class="adm-empty">Chưa có thông báo nào.</td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>
    </div>

    <section v-if="section === 'participants'" class="adm-card">
      <div class="adm-card-head">
        <div>
          <h2>Danh sách lượt tham gia</h2>
          <p>Loại hoặc khôi phục thí sinh khỏi bảng xếp hạng.</p>
        </div>
        <UButton icon="i-lucide-refresh-cw" color="neutral" variant="outline" size="xs" label="Làm mới" :loading="partPending" @click="() => refreshParts()" />
      </div>
      <div class="adm-table-wrap">
        <table class="adm-table">
          <thead>
            <tr>
              <th>Thí sinh</th>
              <th>Loại</th>
              <th>Điểm</th>
              <th>Thời gian</th>
              <th>Bắt đầu</th>
              <th>Trạng thái</th>
              <th aria-label="Thao tác" />
            </tr>
          </thead>
          <tbody>
            <tr v-for="p in partData?.participations || []" :key="p.id">
              <td>
                <NuxtLink :to="`/user/${p.username}`" target="_blank" class="adm-link">{{ p.username }}</NuxtLink>
                <span v-if="p.display_name" class="adm-subtext">{{ p.display_name }}</span>
              </td>
              <td>{{ p.virtual > 0 ? `Thi ảo #${p.virtual}` : 'Chính thức' }}</td>
              <td class="adm-num">{{ p.score }}</td>
              <td class="adm-num">{{ Math.round(p.cumtime) }}</td>
              <td>{{ formatDate(p.real_start) }}</td>
              <td>
                <span class="adm-pill" :data-tone="p.is_disqualified ? 'danger' : 'success'">
                  {{ p.is_disqualified ? 'Bị loại' : 'Hợp lệ' }}
                </span>
              </td>
              <td>
                <div class="adm-actions">
                  <UButton
                    size="xs"
                    :color="p.is_disqualified ? 'success' : 'error'"
                    variant="outline"
                    :label="p.is_disqualified ? 'Khôi phục' : 'Loại'"
                    @click="toggleDisqualify(p)"
                  />
                </div>
              </td>
            </tr>
            <tr v-if="!partData?.participations.length">
              <td colspan="7" class="adm-empty">Chưa có thí sinh nào tham gia.</td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
  </div>
</template>

<style scoped>
.contest-tabs {
  display: flex;
  gap: 4px;
  margin-bottom: 14px;
  border-bottom: 1px solid var(--ui-border);
}

.contest-tabs button {
  border: 0;
  border-bottom: 2px solid transparent;
  background: transparent;
  padding: 9px 14px;
  color: var(--ui-text-muted);
  font-size: 13.5px;
  font-weight: 500;
  cursor: pointer;
}

.contest-tabs button:hover {
  color: var(--ui-text);
}

.contest-tabs button.active {
  border-bottom-color: var(--ui-primary);
  color: var(--ui-primary);
  font-weight: 600;
}

.contest-subgrid {
  display: grid;
  gap: 14px;
}

.contest-ann-form {
  display: grid;
  gap: 12px;
}
</style>
