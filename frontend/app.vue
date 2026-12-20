<script setup lang="ts">
// The theme stylesheet is injected here rather than in nuxt.config so it can
// react to the cookie. Both variants are full stylesheets built from the same
// SCSS, exactly as the Django site serves them.
const { theme, stylesheet } = useTheme()
const route = useRoute()
const isAdmin = computed(() => route.path.startsWith('/admin'))

useHead(() => ({
  link: isAdmin.value ? [] : [{ rel: 'stylesheet', href: stylesheet.value }],
  bodyAttrs: { 'data-theme': theme.value },
}))
</script>

<template>
  <ImpersonateBanner />
  <NuxtLayout>
    <NuxtPage />
  </NuxtLayout>
</template>
