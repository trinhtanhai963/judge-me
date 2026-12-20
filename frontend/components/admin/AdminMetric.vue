<script setup lang="ts">
withDefaults(defineProps<{
  label: string
  value: number | string
  hint?: string
  icon?: string
  tone?: 'neutral' | 'primary' | 'success' | 'warning' | 'danger'
}>(), {
  hint: '',
  icon: '',
  tone: 'neutral',
})
</script>

<template>
  <article class="admin-metric" :data-tone="tone">
    <p>{{ label }}</p>
    <strong>{{ value }}</strong>
    <small v-if="hint">{{ hint }}</small>
  </article>
</template>

<style scoped>
.admin-metric {
  min-width: 0;
  border: 1px solid var(--ui-border);
  border-radius: 4px;
  background: var(--ui-bg-muted);
  padding: 12px 14px;
}

.admin-metric p {
  margin: 0;
  color: var(--ui-text-muted);
  font-size: 12.5px;
  font-weight: 600;
}

.admin-metric strong {
  display: block;
  margin-top: 3px;
  color: var(--ui-text-highlighted);
  font-size: 23px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  line-height: 1.15;
}

.admin-metric[data-tone='primary'] strong { color: var(--ui-primary); }
.admin-metric[data-tone='danger'] strong { color: var(--ui-error); }
.admin-metric[data-tone='warning'] strong { color: var(--ui-warning); }
.admin-metric[data-tone='success'] strong { color: var(--ui-success); }

.admin-metric small {
  display: block;
  margin-top: 3px;
  overflow: hidden;
  color: var(--ui-text-dimmed);
  font-size: 12px;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
