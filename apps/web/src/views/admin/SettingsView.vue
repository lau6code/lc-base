<script lang="ts">
/** 设置页分组；GROUPS 是 check-settings-keys 校验清单之一，分组 key 须与设置项键第一段一致。 */
export const GROUPS = [
  { key: 'core', titleKey: 'settings.groupCore' },
  { key: 'server', titleKey: 'settings.groupServer' },
  { key: 'access', titleKey: 'settings.groupAccess' },
  { key: 'password_transport', titleKey: 'settings.groupPassword' },
  { key: 'logging', titleKey: 'settings.groupLogging' },
  { key: 'audit', titleKey: 'settings.groupAudit' },
  { key: 'cache', titleKey: 'settings.groupCache' },
  { key: 'storage', titleKey: 'settings.groupStorage' },
  { key: 'ldap', titleKey: 'settings.groupLdap' },
  { key: 'database', titleKey: 'settings.groupDatabase' },
  { key: 'twofactor', titleKey: 'settings.groupTwoFactor' },
  { key: 'mail', titleKey: 'settings.groupMail' },
  { key: 'ops', titleKey: 'settings.groupOps' },
] as const
</script>

<script setup lang="ts">
/** 系统设置页；只提交改动过的项，避免整包提交带上 env 钉死项被 409 拒绝。 */
import { ElMessage, ElMessageBox } from 'element-plus'
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import { errorMessageFrom } from '@/api/errorMessages'
import PageHeader from '@/components/layout/PageHeader.vue'
import { getSettings, patchSettings, resetSetting } from '@/api/settings'

import MailTestButton from '@/components/settings/MailTestButton.vue'
import SettingsGroupSection from '@/components/settings/SettingsGroupSection.vue'
import SiteIconSection from '@/components/settings/SiteIconSection.vue'
import TwoFactorImpactNotice from '@/components/settings/TwoFactorImpactNotice.vue'
import { useSystemStore } from '@/stores/system'
import type { SettingView } from '@/types'

const { t } = useI18n()
const system = useSystemStore()

const settings = ref<SettingView[]>([])

const activeGroup = ref<string>(GROUPS[0].key)

const editingGroups = ref<Record<string, boolean>>({})

const savingGroups = ref<Record<string, boolean>>({})

const drafts = ref<Record<string, unknown>>({})

const loadError = ref('')

const saveError = ref('')

const loading = ref(false)

const grouped = computed(() =>
  GROUPS.map((group) => ({
    ...group,
    items: settings.value.filter((item) => item.key.split('.')[0] === group.key),
  })),
)

onMounted(async () => {
  loading.value = true
  try {
    const view = await getSettings()
    settings.value = view.settings
  } catch (err) {
    loadError.value = errorMessageFrom(err)
  } finally {
    loading.value = false
  }
})

function onEdit(key: string, value: unknown) {
  drafts.value = { ...drafts.value, [key]: value }
  saveError.value = ''
}

function groupChangedKeys(group: { key: string; items: SettingView[] }): string[] {
  return group.items
    .filter((item) => drafts.value[item.key] !== undefined)
    .map((item) => item.key)
}

function startEdit(groupKey: string) {
  editingGroups.value = { ...editingGroups.value, [groupKey]: true }
}

async function cancelEdit(group: { key: string; items: SettingView[] }) {
  const keys = groupChangedKeys(group)
  if (keys.length > 0) {
    try {
      await ElMessageBox.confirm(
        t('settings.discardConfirm'),
        t('settings.discardTitle'),
        {
          type: 'warning',
          confirmButtonText: t('common.ok'),
          cancelButtonText: t('common.cancel'),
          closeOnClickModal: false,
        },
      )
    } catch {
      return
    }
  }
  const next = { ...drafts.value }
  for (const key of keys) delete next[key]
  drafts.value = next
  saveError.value = ''
  editingGroups.value = { ...editingGroups.value, [group.key]: false }
}

function applySystemTitle(view: SettingView[]) {
  const item = view.find((s) => s.key === 'core.system_title')
  if (item && typeof item.value === 'string') {
    system.setTitle(item.value)
  }
}

async function save(group: { key: string; items: SettingView[] }) {
  const keys = groupChangedKeys(group)
  if (keys.length === 0) return

  const payload: Record<string, unknown> = {}
  for (const key of keys) payload[key] = drafts.value[key]

  savingGroups.value = { ...savingGroups.value, [group.key]: true }
  saveError.value = ''
  try {
    const view = await patchSettings(payload)
    settings.value = view.settings
    applySystemTitle(view.settings)
    // 只清本组草稿，别的组可能仍开着编辑。
    const next = { ...drafts.value }
    for (const key of keys) delete next[key]
    drafts.value = next
    editingGroups.value = { ...editingGroups.value, [group.key]: false }
    ElMessage.success(t('settings.saved'))
  } catch (err) {
    saveError.value = errorMessageFrom(err)
  } finally {
    savingGroups.value = { ...savingGroups.value, [group.key]: false }
  }
}

async function reset(key: string) {
  try {
    await ElMessageBox.confirm(
      t('settings.resetConfirm'),
      t('settings.resetTitle'),
      {
        type: 'warning',
        confirmButtonText: t('common.ok'),
        cancelButtonText: t('common.cancel'),
        closeOnClickModal: false,
      },
    )
  } catch {
    return
  }
  try {
    const view = await resetSetting(key)
    settings.value = view.settings
    applySystemTitle(view.settings)
    drafts.value = { ...drafts.value, [key]: undefined }
    delete drafts.value[key]
    ElMessage.success(t('settings.resetDone'))
  } catch (err) {
    saveError.value = errorMessageFrom(err)
  }
}

</script>

<template>
  <div class="settings-view">
    <PageHeader :title="t('route.settings')" :description="t('settings.subtitle')" />

    <p v-if="loadError" class="settings-view__error">{{ loadError }}</p>
    <p v-if="saveError" class="settings-view__error">{{ saveError }}</p>

    <el-tabs v-model="activeGroup" tab-position="left" class="settings-view__tabs">
      <el-tab-pane
        v-for="group in grouped"
        :key="group.key"
        :name="group.key"
        :label="t(group.titleKey)"
      >
        <template #label>
          <span class="settings-view__tab-label">
            {{ t(group.titleKey) }}
            <span
              v-if="groupChangedKeys(group).length > 0"
              class="settings-view__tab-dot"
              :title="t('settings.changedCount', { count: groupChangedKeys(group).length })"
            ></span>
          </span>
        </template>
        <SettingsGroupSection
          :group="group"
          :items="group.items"
          :draft-values="drafts"
          :editing="editingGroups[group.key] === true"
          :changed-count="groupChangedKeys(group).length"
          :saving="savingGroups[group.key] === true"
          :show-title="false"
          @edit="onEdit"
          @start-edit="startEdit(group.key)"
          @save="save(group)"
          @cancel="cancelEdit(group)"
          @reset="reset"
        >
          <template v-if="group.key === 'twofactor'" #extra>
            <TwoFactorImpactNotice />
          </template>
          <template v-if="group.key === 'mail'" #extra>
            <!-- 测试邮件测的是已保存配置；有未保存改动时禁用。 -->
            <MailTestButton
              :disabled-reason="
                groupChangedKeys(group).length > 0 ? t('settings.mailTestNeedSave') : undefined
              "
            />
          </template>
        </SettingsGroupSection>
      </el-tab-pane>

      <el-tab-pane name="site-icon" :label="t('settings.iconTitle')">
        <SiteIconSection :show-title="false" />
      </el-tab-pane>
    </el-tabs>
  </div>
</template>

<style scoped>
.settings-view__error {
  margin: 0 0 12px;
  padding: 8px 12px;
  border-left: 3px solid var(--el-color-error);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
  color: var(--el-color-error);
  font-size: 13px;
}

.settings-view {
  max-width: 1080px;
}

.settings-view__tabs :deep(.el-tabs__header) {
  margin-bottom: 12px;
}

.settings-view__tabs :deep(.el-tabs__content) {
  padding-left: 16px;
}

.settings-view__tab-label {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.settings-view__tab-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--app-signal);
}
</style>
