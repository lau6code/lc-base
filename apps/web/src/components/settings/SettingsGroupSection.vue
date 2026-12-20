<script setup lang="ts">
import { Check, Close, Edit, RefreshLeft } from '@element-plus/icons-vue'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

import IconButton from '@/components/IconButton.vue'
import SettingField from '@/components/settings/SettingField.vue'
import type { SettingView } from '@/types'

interface SettingsGroup {
  key: string
  titleKey: string
}

const props = defineProps<{
  group: SettingsGroup
  items: SettingView[]
  /** 编辑中的值（键 → 值），有值就压过后端值。 */
  draftValues: Record<string, unknown>
  /** 本组是否处于编辑状态；只读时不渲染恢复默认。 */
  editing: boolean
  /** 本组改动过的项数；为 0 时保存不可用。 */
  changedCount: number
  saving: boolean
  /** 分组名是否由外层展示，页内不再重复标题。 */
  showTitle?: boolean
}>()

const emit = defineEmits<{
  edit: [key: string, value: unknown]
  startEdit: []
  save: []
  cancel: []
  reset: [key: string]
}>()

const { t } = useI18n()

function valueOf(item: SettingView): unknown {
  return props.draftValues[item.key] !== undefined ? props.draftValues[item.key] : item.value
}

const groupName = computed(() => t(props.group.titleKey))
const editLabel = computed(() => `${t('common.edit')} · ${groupName.value}`)
const saveLabel = computed(() => `${t('common.save')} · ${groupName.value}`)
const cancelLabel = computed(() => t('common.cancel'))
</script>

<template>
  <section class="settings-view__group app-panel">
    <header
      class="settings-view__group-head"
      :class="{ 'settings-view__group-head--plain': showTitle === false }"
    >
      <h2 v-if="showTitle !== false" class="settings-view__group-title">
        <span class="settings-view__group-mark" aria-hidden="true"></span>
        {{ t(group.titleKey) }}
      </h2>

      <div class="settings-view__group-actions">
        <span v-if="editing && changedCount > 0" class="settings-view__changed">
          {{ t('settings.changedCount', { count: changedCount }) }}
        </span>
        <template v-if="editing">
          <IconButton
            :label="saveLabel"
            :icon="Check"
            type="primary"
            size="small"
            :loading="saving"
            :disabled="changedCount === 0"
            @click="emit('save')"
          />
          <IconButton
            :label="cancelLabel"
            :icon="Close"
            size="small"
            :disabled="saving"
            @click="emit('cancel')"
          />
        </template>
        <IconButton
          v-else
          :label="editLabel"
          :icon="Edit"
          size="small"
          @click="emit('startEdit')"
        />
      </div>
    </header>

    <div v-for="item in items" :key="item.key" class="settings-view__item">
      <div class="settings-view__item-head">
        <code class="settings-view__item-key app-mono">{{ item.key }}</code>
        <IconButton
          v-if="item.editable && editing"
          :label="t('settings.reset')"
          :icon="RefreshLeft"
          size="small"
          @click="emit('reset', item.key)"
        />
      </div>
      <SettingField
        :setting="item"
        :editing="editing"
        :model-value="valueOf(item)"
        @update:model-value="(value: unknown) => emit('edit', item.key, value)"
      />
    </div>

    <slot name="extra" />
  </section>
</template>

<style scoped>
.settings-view__group {
  margin-bottom: 18px;
}

.settings-view__group-title {
  display: flex;
  align-items: center;
  gap: 10px;
  margin: 0;
  color: var(--app-ink);
  font-size: 16px;
  font-weight: 650;
  letter-spacing: -0.01em;
}

.settings-view__group-mark {
  width: 3px;
  height: 16px;
  border-radius: 2px;
  background: var(--app-signal);
}

.settings-view__group-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 4px;
}

.settings-view__group-head--plain {
  justify-content: flex-end;
}

.settings-view__group-actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}

.settings-view__changed {
  color: var(--app-ink-muted);
  font-size: 12px;
}

.settings-view__item {
  padding: 14px 0;
  border-bottom: 1px solid var(--app-line-soft);
}

.settings-view__item:last-of-type {
  border-bottom: none;
}

.settings-view__item-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 6px;
}

.settings-view__item-key {
  font-size: 12px;
  color: var(--app-ink-muted);
}
</style>
