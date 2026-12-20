<script setup lang="ts">
defineProps<{ lines: { label: string; value: string }[] }>()
</script>

<template>
  <dl class="result-facts">
    <div v-for="(line, index) in lines" :key="`${line.label}-${index}`" class="result-facts__row">
      <dt class="result-facts__key app-mono">{{ line.label }}</dt>
      <dd class="result-facts__value app-mono">{{ line.value }}</dd>
    </div>
  </dl>
</template>

<style scoped>
.result-facts {
  display: grid;
  gap: 6px;
  margin: 0;
  padding: 12px 14px;
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
}

.result-facts__row {
  display: grid;
  grid-template-columns: minmax(120px, max-content) 1fr;
  gap: 12px;
}

.result-facts__key {
  margin: 0;
  color: var(--app-ink-muted);
  font-size: 12px;
}

.result-facts__value {
  margin: 0;
  color: var(--app-ink);
  font-size: 12.5px;
  word-break: break-all;
}
</style>
