<script setup lang="ts">
import type { BlogPostListResponse, ProblemListResponse, SubmissionListResponse } from '~/types/api'

useHead({ title: 'Trang chủ' })

const api = useApi()
const { user } = useAuth()
const page = ref(1)

const [
  { data: postFeed, error: postsError },
  { data: newProblems, error: problemsError },
  { data: recent, error: recentError },
] = await Promise.all([
  useAsyncData(
    'home-posts',
    () => api.get<BlogPostListResponse>('/posts', { page: page.value, per_page: 10 }),
    { watch: [page] },
  ),
  useAsyncData('home-new-problems', () =>
    api.get<ProblemListResponse>('/problems', { per_page: 7 }),
  ),
  useAsyncData('home-recent-subs', () =>
    api.get<SubmissionListResponse>('/submissions', { per_page: 5 }),
  ),
])

const pageCount = computed(() => Math.max(1, Math.ceil((postFeed.value?.total ?? 0) / 10)))

function formatDate(iso: string) {
  return new Date(iso).toLocaleDateString('vi-VN', {
    day: '2-digit',
    month: '2-digit',
    year: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  })
}

function excerpt(summary: string, content: string) {
  const src = (summary || content || '').trim()
  if (src.length <= 320) return src
  return `${src.slice(0, 320)}...`
}
</script>

<template>
  <div id="content-body">
    <div id="blog-container">
      <div class="blog-content sidebox">
        <div class="home-feed-header">
          <h3>Bảng tin&nbsp;<i class="fa fa-info-circle"></i></h3>
          <NuxtLink v-if="user?.is_staff" to="/admin/posts" class="home-manage-posts">
            <i class="fa fa-pencil-square-o"></i> Quản lý bài viết
          </NuxtLink>
        </div>

        <div class="sidebox-content" style="border: unset">
          <div v-if="postsError" class="alert alert-warning">
            {{ postsError.message }}
          </div>
          <div v-else-if="!postFeed?.posts.length" class="home-empty-state">
            Chưa có bài viết nào.
          </div>
          <template v-else>
            <article v-for="post in postFeed?.posts ?? []" :key="post.id" class="blog-post-entry">
              <h4 class="blog-post-title">
                <NuxtLink :to="`/post/${post.id}`">{{ post.title }}</NuxtLink>
              </h4>
              <div class="blog-post-meta">
                Đăng bởi <UserLink :username="post.author_username" /> · {{ formatDate(post.publish_on) }}
                <span class="blog-post-score">· {{ post.score }} điểm</span>
              </div>
              <p class="blog-post-summary">{{ excerpt(post.summary, post.content) }}</p>
              <NuxtLink :to="`/post/${post.id}`" class="blog-read-more">Đọc tiếp &rarr;</NuxtLink>
            </article>

            <div v-if="pageCount > 1" class="blog-pagination">
              <button type="button" :disabled="page <= 1" @click="page--">Trang trước</button>
              <span>Trang {{ page }} / {{ pageCount }}</span>
              <button type="button" :disabled="page >= pageCount" @click="page++">Trang sau</button>
            </div>
          </template>
        </div>
      </div>

      <div class="blog-sidebar">
        <div class="blog-sidebox sidebox">
          <h3>Bài mới <i class="fa fa-puzzle-piece"></i></h3>
          <div class="sidebox-content">
            <div v-if="problemsError" class="alert alert-warning home-sidebox-alert">
              {{ problemsError.message }}
            </div>
            <div v-else-if="!newProblems?.problems.length" class="home-empty-state">
              Chưa có bài tập nào.
            </div>
            <ul v-else class="problem-list">
              <li v-for="p in newProblems?.problems ?? []" :key="p.id">
                <NuxtLink :to="`/problems/${p.code}`">{{ p.name }}</NuxtLink>
              </li>
            </ul>
          </div>
        </div>

        <div class="blog-sidebox sidebox">
          <h3>Các bài nộp <i class="fa fa-history"></i></h3>
          <div class="sidebox-content">
            <div v-if="recentError" class="alert alert-warning home-sidebox-alert">
              {{ recentError.message }}
            </div>
            <div v-else-if="!recent?.submissions.length" class="home-empty-state">
              Chưa có bài nộp nào.
            </div>
            <ul v-else>
              <li v-for="s in recent?.submissions ?? []" :key="s.id">
                <span style="padding-left: 0.25em" class="poster">
                  <UserLink :username="s.user_username" />
                </span>
                &rarr;
                <NuxtLink :to="`/submissions/${s.id}`">{{ s.problem_name }}</NuxtLink>
              </li>
            </ul>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.home-feed-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.home-manage-posts {
  font-size: 13px;
  font-weight: 600;
}

.blog-post-entry {
  padding: 12px 0;
  border-bottom: 1px solid rgba(128, 128, 128, 0.25);
}

.blog-post-entry:last-of-type {
  border-bottom: 0;
}

.blog-post-title {
  margin: 0 0 4px;
  font-size: 18px;
}

.blog-post-meta {
  font-size: 12.5px;
  opacity: 0.8;
  margin-bottom: 6px;
}

.blog-post-summary {
  margin: 0 0 6px;
  white-space: pre-line;
}

.blog-read-more {
  font-size: 13px;
  font-weight: 600;
}

.blog-pagination {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-top: 12px;
}

.blog-pagination button {
  padding: 3px 10px;
  cursor: pointer;
}

.home-empty-state {
  padding: 20px 10px;
  text-align: center;
  color: #808080;
  font-style: italic;
}

.home-sidebox-alert {
  margin: 8px 0;
  padding: 10px 12px;
}
</style>
