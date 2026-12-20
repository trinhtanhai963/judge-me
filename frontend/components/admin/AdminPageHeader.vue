<script setup lang="ts">
defineProps<{
  title: string
  description?: string
}>()
</script>

<template>
  <header class="admin-page-header">
    <div>
      <h1>{{ title }}</h1>
      <p v-if="description">{{ description }}</p>
    </div>
    <div v-if="$slots.actions" class="admin-page-header__actions">
      <slot name="actions" />
    </div>
  </header>
</template>

<style scoped>
.admin-page-header {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: 16px;
  padding-bottom: 10px;
  margin-bottom: 16px;
  border-bottom: 1px solid var(--ui-border);
}

h1 {
  margin: 0;
  color: var(--ui-text-highlighted);
  font-size: 22px;
  font-weight: 600;
  line-height: 1.25;
}

p {
  margin: 3px 0 0;
  color: var(--ui-text-muted);
  font-size: 13.5px;
}

.admin-page-header__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
}

@media (max-width: 639px) {
  .admin-page-header { align-items: stretch; flex-direction: column; }
  .admin-page-header__actions { justify-content: flex-start; }
}
</style>
