<script setup lang="ts">
import type { CommentItem, CommentsResponse } from '~/types/api'

const props = defineProps<{
  page: string
}>()

const api = useApi()
const { isLoggedIn, user } = useAuth()

const { data, pending, refresh } = await useAsyncData(
  () => `comments-${props.page}`,
  () => api.get<CommentsResponse>('/comments', { page: props.page }).catch(() => ({ comments: [], locked: false })),
  { watch: [() => props.page] },
)

const newBody = ref('')
const posting = ref(false)
const replyToId = ref<number | null>(null)
const replyBody = ref('')
const editingId = ref<number | null>(null)
const editBody = ref('')
const errorMsg = ref('')

const rootComments = computed(() => (data.value?.comments ?? []).filter(c => !c.parent_id))
const repliesMap = computed(() => {
  const map = new Map<number, CommentItem[]>()
  for (const c of data.value?.comments ?? []) {
    if (c.parent_id) {
      const list = map.get(c.parent_id) ?? []
      list.push(c)
      map.set(c.parent_id, list)
    }
  }
  return map
})

function formatTime(iso: string) {
  return new Date(iso).toLocaleString('vi-VN')
}

function canModify(c: CommentItem) {
  return Boolean(user.value && (user.value.is_staff || user.value.id === c.author_id))
}

async function submitComment(parentId: number | null = null) {
  const text = (parentId ? replyBody.value : newBody.value).trim()
  if (!text) return
  errorMsg.value = ''
  posting.value = true
  try {
    await api.post('/comments', {
      page: props.page,
      body: text,
      parent_id: parentId ?? undefined,
    })
    if (parentId) {
      replyBody.value = ''
      replyToId.value = null
    } else {
      newBody.value = ''
    }
    await refresh()
  } catch (err: unknown) {
    errorMsg.value = err instanceof Error ? err.message : 'Không thể gửi bình luận'
  } finally {
    posting.value = false
  }
}

function startEdit(c: CommentItem) {
  editingId.value = c.id
  editBody.value = c.body
}

async function saveEdit(id: number) {
  const body = editBody.value.trim()
  if (!body) return
  try {
    await api.put(`/comments/${id}`, { body })
    editingId.value = null
    await refresh()
  } catch (err: unknown) {
    errorMsg.value = err instanceof Error ? err.message : 'Không thể sửa bình luận'
  }
}

async function removeComment(id: number) {
  if (!window.confirm('Xóa bình luận này?')) return
  try {
    await api.del(`/comments/${id}`)
    await refresh()
  } catch (err: unknown) {
    errorMsg.value = err instanceof Error ? err.message : 'Không thể xóa bình luận'
  }
}

async function vote(c: CommentItem, score: -1 | 1) {
  if (!isLoggedIn.value) return
  const next = c.user_vote === score ? 0 : score
  try {
    await api.post(`/comments/${c.id}/vote`, { score: next })
    await refresh()
  } catch {
    // ignore transient error
  }
}
</script>

<template>
  <section class="vnoj-comments">
    <h4>Bình luận ({{ data?.comments.length ?? 0 }})</h4>

    <p v-if="errorMsg" class="comment-err">{{ errorMsg }}</p>

    <div v-if="data?.locked && !user?.is_staff" class="comment-locked">
      Bình luận trên trang này đã bị khóa.
    </div>

    <form v-else-if="isLoggedIn" class="comment-compose" @submit.prevent="submitComment(null)">
      <textarea v-model="newBody" rows="3" placeholder="Viết bình luận của bạn..." required />
      <div class="comment-compose-actions">
        <button type="submit" :disabled="posting || !newBody.trim()">Gửi bình luận</button>
      </div>
    </form>

    <p v-else class="comment-login-hint">
      <NuxtLink to="/login">Đăng nhập</NuxtLink> để tham gia bình luận.
    </p>

    <div v-if="pending && !data" class="comment-loading">Đang tải bình luận...</div>

    <div v-for="c in rootComments" :key="c.id" class="comment-item">
      <div class="comment-head">
        <UserLink :username="c.author_username" :display-name="c.author_display_name" />
        <span class="comment-time">· {{ formatTime(c.time) }}</span>
        <span class="comment-votes">
          <button
            type="button"
            title="Upvote"
            :class="{ active: c.user_vote === 1 }"
            :disabled="!isLoggedIn"
            @click="vote(c, 1)"
          >
            ▲
          </button>
          <b>{{ c.score }}</b>
          <button
            type="button"
            title="Downvote"
            :class="{ active: c.user_vote === -1 }"
            :disabled="!isLoggedIn"
            @click="vote(c, -1)"
          >
            ▼
          </button>
        </span>
      </div>

      <div v-if="editingId === c.id" class="comment-edit-box">
        <textarea v-model="editBody" rows="2" />
        <div class="comment-inline-actions">
          <button type="button" @click="saveEdit(c.id)">Lưu</button>
          <button type="button" @click="editingId = null">Hủy</button>
        </div>
      </div>
      <div v-else class="comment-body">{{ c.body }}</div>

      <div class="comment-actions">
        <button v-if="isLoggedIn && (!data?.locked || user?.is_staff)" type="button" @click="replyToId = replyToId === c.id ? null : c.id">
          Trả lời
        </button>
        <button v-if="canModify(c)" type="button" @click="startEdit(c)">Sửa</button>
        <button v-if="canModify(c)" type="button" @click="removeComment(c.id)">Xóa</button>
      </div>

      <form v-if="replyToId === c.id" class="comment-reply-form" @submit.prevent="submitComment(c.id)">
        <textarea v-model="replyBody" rows="2" placeholder="Viết câu trả lời..." required />
        <div class="comment-inline-actions">
          <button type="submit" :disabled="posting || !replyBody.trim()">Gửi trả lời</button>
          <button type="button" @click="replyToId = null">Hủy</button>
        </div>
      </form>

      <div v-for="r in repliesMap.get(c.id) ?? []" :key="r.id" class="comment-reply-item">
        <div class="comment-head">
          <UserLink :username="r.author_username" :display-name="r.author_display_name" />
          <span class="comment-time">· {{ formatTime(r.time) }}</span>
          <span class="comment-votes">
            <button type="button" :class="{ active: r.user_vote === 1 }" :disabled="!isLoggedIn" @click="vote(r, 1)">▲</button>
            <b>{{ r.score }}</b>
            <button type="button" :class="{ active: r.user_vote === -1 }" :disabled="!isLoggedIn" @click="vote(r, -1)">▼</button>
          </span>
        </div>

        <div v-if="editingId === r.id" class="comment-edit-box">
          <textarea v-model="editBody" rows="2" />
          <div class="comment-inline-actions">
            <button type="button" @click="saveEdit(r.id)">Lưu</button>
            <button type="button" @click="editingId = null">Hủy</button>
          </div>
        </div>
        <div v-else class="comment-body">{{ r.body }}</div>

        <div v-if="canModify(r)" class="comment-actions">
          <button type="button" @click="startEdit(r)">Sửa</button>
          <button type="button" @click="removeComment(r.id)">Xóa</button>
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.vnoj-comments {
  margin-top: 18px;
}

.comment-err {
  color: #b42318;
  font-size: 13px;
}

.comment-locked,
.comment-login-hint {
  font-size: 13.5px;
  opacity: 0.85;
  margin-bottom: 10px;
}

.comment-compose textarea,
.comment-reply-form textarea,
.comment-edit-box textarea {
  width: 100%;
  box-sizing: border-box;
  padding: 6px 8px;
  font: inherit;
}

.comment-compose-actions,
.comment-inline-actions {
  display: flex;
  gap: 8px;
  margin-top: 6px;
}

.comment-item {
  border-top: 1px solid rgba(128, 128, 128, 0.25);
  padding: 10px 0;
}

.comment-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  font-size: 13px;
}

.comment-time {
  opacity: 0.7;
  font-size: 12px;
}

.comment-votes {
  margin-left: auto;
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.comment-votes button {
  border: 0;
  background: transparent;
  cursor: pointer;
  opacity: 0.6;
  padding: 0 3px;
}

.comment-votes button.active {
  opacity: 1;
  color: #1958c1;
}

.comment-body {
  margin: 5px 0;
  white-space: pre-wrap;
}

.comment-actions {
  display: flex;
  gap: 10px;
  font-size: 12px;
}

.comment-actions button {
  border: 0;
  background: transparent;
  padding: 0;
  color: inherit;
  opacity: 0.75;
  cursor: pointer;
}

.comment-actions button:hover {
  opacity: 1;
  text-decoration: underline;
}

.comment-reply-form {
  margin: 8px 0 8px 20px;
}

.comment-reply-item {
  margin: 8px 0 0 22px;
  padding-left: 12px;
  border-left: 2px solid rgba(128, 128, 128, 0.35);
}
</style>
