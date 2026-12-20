<script setup lang="ts">
// Port of the make_tab macro and .tabs wrapper in
// vnoj/templates/tabs-base.html. A tab without a link renders as <span>, which
// is how the original marks the current page's own tab.
export interface TabItem {
  name: string
  icon: string
  text: string
  to?: string
  href?: string
}

defineProps<{
  title: string
  tabs: TabItem[]
  active: string
}>()
</script>

<template>
  <div class="tabs">
    <h2>{{ title }}</h2>
    <ul>
      <li v-for="t in tabs" :key="t.name" class="tab" :class="{ active: t.name === active }">
        <NuxtLink v-if="t.to" :to="t.to"><i class="tab-icon fa" :class="t.icon"></i> {{ t.text }}</NuxtLink>
        <a v-else-if="t.href" :href="t.href"><i class="tab-icon fa" :class="t.icon"></i> {{ t.text }}</a>
        <span v-else><i class="tab-icon fa" :class="t.icon"></i> {{ t.text }}</span>
      </li>
    </ul>
  </div>
</template>
