<script setup lang="ts">
import { ElAvatar } from 'element-plus'
import { computed } from 'vue'

import { avatarUrl } from '@/api/auth'
import type { User } from '@/types'

const props = withDefaults(
  defineProps<{
    user: User | null
    size?: number
  }>(),
  { size: 32 },
)

const src = computed(() => (props.user?.avatar_file_id ? avatarUrl(props.user.id) : ''))

const initial = computed(() => {
  const name = props.user?.display_name || props.user?.username || ''
  return name ? name.slice(0, 1).toUpperCase() : '?'
})
</script>

<template>
  <ElAvatar :size="size" :src="src" class="user-avatar">
    {{ initial }}
  </ElAvatar>
</template>

<style scoped>
.user-avatar {
  background: var(--el-color-primary);
  color: #fff;
  font-weight: 600;
  flex-shrink: 0;
}
</style>
