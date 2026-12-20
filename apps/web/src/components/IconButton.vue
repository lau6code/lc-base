<script setup lang="ts">
import { ElButton, ElTooltip } from 'element-plus'
import type { Component } from 'vue'

const emit = defineEmits<{
  click: [event: MouseEvent]
}>()

withDefaults(
  defineProps<{
    label: string
    icon: Component
    type?: 'primary' | 'success' | 'warning' | 'danger' | 'info'
    size?: 'large' | 'default' | 'small'
    loading?: boolean
    disabled?: boolean
    placement?: 'top' | 'bottom' | 'left' | 'right'
  }>(),
  { size: 'default', placement: 'top' },
)
</script>

<template>
  <ElTooltip
    :content="label"
    :placement="placement"
    :show-after="500"
    :disabled="loading"
  >
    <span class="icon-button__trigger">
      <ElButton
        class="icon-button"
        :class="{ 'icon-button--small': size === 'small' }"
        :icon="icon"
        :type="type"
        :size="size"
        :loading="loading"
        :disabled="disabled"
        :aria-label="label"
        @click="emit('click', $event)"
      />
    </span>
  </ElTooltip>
</template>

<style scoped>
.icon-button__trigger {
  display: inline-flex;
}
</style>
