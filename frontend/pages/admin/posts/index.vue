<script setup lang="ts">
import type { BlogPost, BlogPostListResponse } from '~/types/api'

useHead({ title: 'Quản lý bài viết' })

const api = useApi()
const toast = useToast()

const page = ref(1)
const { data, pending, error, refresh } = await useAsyncData<BlogPostListResponse>(
  'admin-posts',
  () => api.get('/posts', { all: '1', page: page.value, per_page: 25 }),
  { watch: [page] },
)

const modalOpen = ref(false)
const saving = ref(false)
const editingPost = ref<BlogPost | null>(null)
const form = reactive({
  title: '',
  slug: '',
  summary: '',
  content: '',
  is_visible: true,
})

function openCreate() {
  editingPost.value = null
  Object.assign(form, {
    title: '',
    slug: '',
    summary: '',
    content: '',
    is_visible: true,
  })
  modalOpen.value = true
}

function openEdit(post: BlogPost) {
  editingPost.value = post
  Object.assign(form, {
    title: post.title,
    slug: post.slug || '',
    summary: post.summary || '',
    content: post.content,
    is_visible: post.is_visible,
  })
  modalOpen.value = true
}

async function savePost() {
  saving.value = true
  try {
    const payload = {
      title: form.title.trim(),
      slug: form.slug.trim(),
      summary: form.summary.trim(),
      content: form.content,
      is_visible: form.is_visible,
    }
    if (editingPost.value) {
      await api.put(`/posts/${editingPost.value.id}`, payload)
      toast.add({ title: 'Đã cập nhật bài viết', color: 'success' })
    } else {
      await api.post('/posts', payload)
      toast.add({ title: 'Đã tạo bài viết', color: 'success' })
    }
    modalOpen.value = false
    await refresh()
  } catch (caught: unknown) {
    toast.add({
      title: 'Không thể lưu bài viết',
      description: caught instanceof Error ? caught.message : undefined,
      color: 'error',
    })
  } finally {
    saving.value = false
  }
}

async function deletePost(post: BlogPost) {
  if (!window.confirm(`Xóa bài viết "${post.title}"?`)) return
  try {
    await api.del(`/posts/${post.id}`)
    toast.add({ title: 'Đã xóa bài viết', color: 'success' })
    await refresh()
  } catch (caught: unknown) {
    toast.add({
      title: 'Không thể xóa bài viết',
      description: caught instanceof Error ? caught.message : undefined,
      color: 'error',
    })
  }
}
</script>

<template>
  <div>
    <AdminPageHeader title="Bài viết" description="Thông báo và tin tức trang chủ.">
      <template #actions>
        <UButton icon="i-lucide-plus" size="sm" label="Viết bài mới" @click="openCreate" />
      </template>
    </AdminPageHeader>

    <section class="adm-card">
      <UAlert v-if="error" color="error" variant="soft" title="Không thể tải bài viết" :description="error.message" class="m-3" />

      <div class="adm-table-wrap">
        <table class="adm-table">
          <thead>
            <tr>
              <th>Tiêu đề</th>
              <th>Tác giả</th>
              <th>Trạng thái</th>
              <th>Điểm</th>
              <th>Ngày đăng</th>
              <th aria-label="Thao tác" />
            </tr>
          </thead>
          <tbody>
            <tr v-for="post in data?.posts ?? []" :key="post.id">
              <td>
                <NuxtLink :to="`/post/${post.id}`" class="adm-link">{{ post.title }}</NuxtLink>
                <span class="adm-subtext adm-mono">{{ post.slug }}</span>
              </td>
              <td>{{ post.author_username }}</td>
              <td>
                <span class="adm-pill" :data-tone="post.is_visible ? 'success' : 'warning'">
                  {{ post.is_visible ? 'Hiển thị' : 'Bản nháp' }}
                </span>
              </td>
              <td class="adm-num">{{ post.score }}</td>
              <td class="adm-num">{{ new Date(post.publish_on).toLocaleDateString('vi-VN') }}</td>
              <td>
                <div class="adm-actions">
                  <UButton icon="i-lucide-pencil" color="neutral" variant="ghost" size="xs" @click="openEdit(post)" />
                  <UButton icon="i-lucide-trash-2" color="error" variant="ghost" size="xs" @click="deletePost(post)" />
                </div>
              </td>
            </tr>
            <tr v-if="!pending && !(data?.posts.length)">
              <td colspan="6" class="adm-empty">
                <strong>Chưa có bài viết nào</strong>
                <span>Nhấn "Viết bài mới" để đăng thông báo đầu tiên lên trang chủ.</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <UModal v-model:open="modalOpen">
      <template #content>
        <form class="adm-modal" @submit.prevent="savePost">
          <div class="adm-modal-head">
            <div>
              <h3>{{ editingPost ? 'Sửa bài viết' : 'Viết bài mới' }}</h3>
              <p>Hỗ trợ Markdown và công thức LaTeX.</p>
            </div>
            <UButton icon="i-lucide-x" color="neutral" variant="ghost" size="xs" @click="modalOpen = false" />
          </div>
          <div class="adm-modal-body">
            <UFormField label="Tiêu đề" required>
              <UInput v-model="form.title" class="w-full" required />
            </UFormField>
            <UFormField label="Slug (tùy chọn)">
              <UInput v-model="form.slug" class="w-full adm-mono" placeholder="Tự sinh nếu trống" />
            </UFormField>
            <UFormField label="Tóm tắt">
              <UTextarea v-model="form.summary" :rows="2" class="w-full" />
            </UFormField>
            <UFormField label="Nội dung (Markdown)" required>
              <UTextarea v-model="form.content" :rows="8" class="w-full" required />
            </UFormField>
            <label class="flex items-center gap-2 text-sm">
              <UCheckbox v-model="form.is_visible" />
              <span>Công khai lên bảng tin</span>
            </label>
          </div>
          <div class="adm-modal-foot">
            <UButton color="neutral" variant="ghost" label="Hủy" @click="modalOpen = false" />
            <UButton type="submit" icon="i-lucide-save" :label="editingPost ? 'Lưu thay đổi' : 'Đăng bài'" :loading="saving" />
          </div>
        </form>
      </template>
    </UModal>
  </div>
</template>
