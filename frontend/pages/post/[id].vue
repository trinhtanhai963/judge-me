<script setup lang="ts">
import type { BlogPost } from '~/types/api'
import { ApiRequestError } from '~/composables/useApi'

const route = useRoute()
const api = useApi()
const { isLoggedIn } = useAuth()
const id = computed(() => String(route.params.id))

const { data, error, refresh } = await useAsyncData(
  () => `post-${id.value}`,
  () => api.get<{ post: BlogPost }>(`/posts/${encodeURIComponent(id.value)}`),
)

if (error.value) {
  const status = error.value instanceof ApiRequestError ? error.value.status : 500
  throw createError({
    statusCode: status,
    statusMessage: status === 404 ? 'Không tìm thấy bài viết' : error.value.message,
    fatal: true,
  })
}

const post = computed(() => data.value?.post)
useHead(() => ({ title: post.value?.title || 'Bài viết' }))

async function vote(score: -1 | 1) {
  if (!post.value || !isLoggedIn.value) return
  const next = post.value.user_vote === score ? 0 : score
  await api.post(`/posts/${post.value.id}/vote`, { score: next })
  await refresh()
}
</script>

<template>
  <div v-if="post">
    <h2>{{ post.title }}</h2>
    <div class="post-meta">
      Đăng bởi <UserLink :username="post.author_username" /> ·
      {{ new Date(post.publish_on).toLocaleString('vi-VN') }}
      <span class="post-votes">
        <button type="button" :class="{ active: post.user_vote === 1 }" :disabled="!isLoggedIn" @click="vote(1)">▲</button>
        <b>{{ post.score }}</b>
        <button type="button" :class="{ active: post.user_vote === -1 }" :disabled="!isLoggedIn" @click="vote(-1)">▼</button>
      </span>
    </div>
    <hr />

    <div id="content-body">
      <div class="content-description">
        <MarkdownStatement :source="post.content" />
      </div>
      <hr />
      <CommentSection :page="`b:${post.id}`" />
    </div>
  </div>
</template>

<style scoped>
.post-meta {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13.5px;
  opacity: 0.85;
}

.post-votes {
  margin-left: auto;
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.post-votes button {
  border: 0;
  background: transparent;
  cursor: pointer;
  opacity: 0.6;
}

.post-votes button.active {
  opacity: 1;
  color: #1958c1;
}
</style>
