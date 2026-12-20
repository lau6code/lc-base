<script setup lang="ts">
import {
  ElButton,
  ElDialog,
  ElForm,
  ElFormItem,
  ElInput,
  ElMessage,
  ElOption,
  ElSelect,
  type FormInstance,
  type FormRules,
} from 'element-plus'
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Check } from '@element-plus/icons-vue'

import { createUser, updateUser } from '@/api/users'
import { useAuthStore } from '@/stores/auth'
import type { Role, User } from '@/types'
import { envelopeFor, messageFor } from '@/utils/userPassword'

const props = defineProps<{
  /** 正在编辑的用户；null = 新建。 */
  editing: User | null
  roles: Role[]
}>()

const visible = defineModel<boolean>({ required: true })

const emit = defineEmits<{
  saved: []
}>()

const { t } = useI18n()
const auth = useAuthStore()

const formRef = ref<FormInstance>()
const submitting = ref(false)
const form = reactive({ username: '', displayName: '', email: '', password: '', roles: [] as string[] })

const isSelf = (user: User) => auth.user?.id === user.id

/** 口令长度按字节判（后端 8..72 字节）。 */
function passwordBytes(value: string): number {
  return new TextEncoder().encode(value).length
}

const rules = computed<FormRules>(() => ({
  username: [{ required: true, message: t('users.usernameRequired'), trigger: 'blur' }],
  password: [
    {
      validator: (_rule, value: string, callback: (error?: Error) => void) => {
        if (props.editing) {
          callback()
          return
        }
        if (!value) {
          callback(new Error(t('users.passwordRequired')))
          return
        }
        const bytes = passwordBytes(value)
        if (bytes < 8 || bytes > 72) {
          callback(new Error(t('users.passwordInvalid')))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
  roles: [
    {
      type: 'array',
      required: true,
      min: 1,
      message: t('users.rolesRequired'),
      trigger: 'change',
    },
  ],
}))

watch(visible, (open) => {
  if (!open) return
  const user = props.editing
  form.username = user?.username ?? ''
  form.displayName = user?.display_name ?? ''
  form.email = user?.email ?? ''
  form.password = ''
  form.roles = user ? [...user.roles] : ['user']
  formRef.value?.clearValidate()
})

async function submitForm() {
  if (!formRef.value) return
  const valid = await formRef.value.validate().catch(() => false)
  if (!valid) return

  submitting.value = true
  try {
    if (props.editing) {
      const isSelfEdit = isSelf(props.editing)
      await updateUser(props.editing.id, {
        display_name: form.displayName,
        email: form.email,
        ...(isSelfEdit ? {} : { roles: form.roles }),
      })
      ElMessage.success(t('users.updated'))
    } else {
      const envelope = await envelopeFor(form.username, form.password)
      await createUser({
        username: form.username,
        display_name: form.displayName,
        email: form.email,
        envelope,
        roles: form.roles,
      })
      ElMessage.success(t('users.created'))
    }
    visible.value = false
    emit('saved')
  } catch (err) {
    ElMessage.error(messageFor(err))
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <ElDialog
    v-model="visible"
    :title="editing ? t('users.editTitle') : t('users.createTitle')"
    width="480px"
    :close-on-click-modal="false"
  >
    <ElForm
      ref="formRef"
      :model="form"
      :rules="rules"
      label-width="90px"
      :validate-on-rule-change="false"
      @submit.prevent="submitForm"
    >
      <ElFormItem :label="t('users.username')" prop="username">
        <ElInput v-model="form.username" :disabled="editing !== null" autocomplete="off" />
      </ElFormItem>
      <ElFormItem :label="t('users.displayName')" prop="displayName">
        <ElInput v-model="form.displayName" />
      </ElFormItem>
      <ElFormItem :label="t('users.email')" prop="email">
        <ElInput v-model="form.email" />
      </ElFormItem>
      <ElFormItem v-if="!editing" :label="t('users.password')" prop="password">
        <ElInput v-model="form.password" type="password" show-password autocomplete="new-password" />
      </ElFormItem>
      <ElFormItem :label="t('users.roles')" prop="roles">
        <!-- 自己的角色不能调：选择器锁死，提交不带 roles。 -->
        <ElSelect
          v-model="form.roles"
          multiple
          class="users-view__roles"
          :disabled="editing !== null && isSelf(editing)"
        >
          <ElOption
            v-for="role in roles"
            :key="role.key"
            :label="`${role.name}（${role.key}）`"
            :value="role.key"
          />
        </ElSelect>
      </ElFormItem>
    </ElForm>
    <template #footer>
      <ElButton :disabled="submitting" @click="visible = false">
        {{ t('common.cancel') }}
      </ElButton>
      <ElButton type="primary" :icon="Check" :loading="submitting" @click="submitForm">
        {{ t('common.save') }}
      </ElButton>
    </template>
  </ElDialog>
</template>

<style scoped>
.users-view__roles {
  width: 100%;
}
</style>
