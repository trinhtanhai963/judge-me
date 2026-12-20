<script setup lang="ts">
import type { NuxtError } from '#app'

const props = defineProps<{ error: NuxtError }>()

const code = computed(() => props.error?.statusCode || 500)
const description = computed(() =>
  props.error?.statusMessage || props.error?.message || 'Đã xảy ra lỗi không xác định',
)

const handleError = () => clearError({ redirect: '/' })

useHead(() => ({ title: `${code.value} - ${description.value}` }))
</script>

<template>
  <!-- Port of vnoj/templates/error.html. This intentionally does not use the
       normal navbar/layout: upstream renders fatal errors as a standalone,
       monospace crash page too. -->
  <div class="error-page">
    <h2>SIGSEGV: {{ description }}</h2>
    <pre>{{ description }}
site: fatal signal: Segmentation fault
site died (signal <b>{{ code }}</b>, exit -11)

panic: <a href="#" @click.prevent="handleError">quay lại</a></pre>
  </div>
</template>

<style>
.error-page {
  color: #000;
  background: #fff;
  font-family: "Lucida Console", monospace, serif;
  font-size: 14px;
  -webkit-font-smoothing: none;
  min-height: 100vh;
  padding: 20px 20px 20px 50px;
}

.error-page a {
  color: #000;
  font-weight: bold;
}

.error-page pre {
  font-family: "Lucida Console", monospace, serif;
  line-height: 1.3;
  white-space: pre-wrap;
}
</style>
