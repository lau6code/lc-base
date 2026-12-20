<script setup lang="ts">
import { ElDialog, ElMessage } from 'element-plus'
import { Delete, Upload } from '@element-plus/icons-vue'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import { deleteAvatar, uploadAvatar } from '@/api/auth'
import { errorMessageFrom } from '@/api/errorMessages'
import type { User } from '@/types'

import IconButton from '../IconButton.vue'
import UserAvatar from '../user/UserAvatar.vue'

const props = defineProps<{
  modelValue: boolean
  user: User | null
}>()

const emit = defineEmits<{
  'update:modelValue': [visible: boolean]
  /** 头像已变更，带后端最新用户供刷新。 */
  updated: [user: User | null]
}>()

const { t } = useI18n()

const fileInput = ref<HTMLInputElement>()
const busy = ref(false)

const visible = computed({
  get: () => props.modelValue,
  set: (value: boolean) => emit('update:modelValue', value),
})

const hasAvatar = computed(() => !!props.user?.avatar_file_id)

function pickFile() {
  if (!fileInput.value) return
  // 先清空再打开：同一文件连选两次 change 不触发；清空在打开选择前才保留选中文件。
  fileInput.value.value = ''
  fileInput.value.click()
}

async function onFileSelected(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return

  busy.value = true
  try {
    const res = await uploadAvatar(file)
    if (!res.user) {
      // 换了头像却拿不到用户信息就无法刷新，按失败处理。
      throw new Error('上传成功但响应里没有用户信息')
    }
    emit('updated', res.user)
    ElMessage.success(t('avatar.updated'))
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  } finally {
    busy.value = false
  }
}

async function onRemove() {
  busy.value = true
  try {
    await deleteAvatar()
    // 清空后后端不回用户对象，本地抹掉引用立即回到首字母。
    if (props.user) {
      emit('updated', { ...props.user, avatar_file_id: null })
    }
    ElMessage.success(t('avatar.removed'))
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <ElDialog v-model="visible" :title="t('avatar.title')" width="380px" :close-on-click-modal="false">
    <div class="avatar-dialog">
      <UserAvatar :user="user" :size="96" />
      <p class="avatar-dialog__hint">{{ t('avatar.hint') }}</p>
      <input
        ref="fileInput"
        class="avatar-dialog__file"
        type="file"
        accept="image/*"
        :aria-label="t('avatar.upload')"
        @change="onFileSelected"
      />
      <div class="avatar-dialog__actions">
        <IconButton
          :label="t('avatar.upload')"
          :icon="Upload"
          type="primary"
          :loading="busy"
          @click="pickFile"
        />
        <IconButton
          :label="t('avatar.remove')"
          :icon="Delete"
          type="danger"
          :disabled="busy || !hasAvatar"
          @click="onRemove"
        />
      </div>
    </div>
  </ElDialog>
</template>

<style scoped>
.avatar-dialog {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 12px;
}

.avatar-dialog__hint {
  margin: 0;
  color: var(--el-text-color-secondary);
  font-size: 13px;
  text-align: center;
}

.avatar-dialog__actions {
  display: flex;
  gap: 8px;
}

/* 视觉隐藏但不用 hidden：需保留在无障碍树中。 */
.avatar-dialog__file {
  position: absolute;
  width: 1px;
  height: 1px;
  padding: 0;
  margin: -1px;
  overflow: hidden;
  clip: rect(0, 0, 0, 0);
  white-space: nowrap;
  border: 0;
}
</style>
