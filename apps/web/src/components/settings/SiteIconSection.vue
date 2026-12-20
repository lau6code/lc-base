<script setup lang="ts">
import { ElMessage } from 'element-plus'
import { Edit, RefreshLeft, Upload } from '@element-plus/icons-vue'
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import { errorMessageFrom } from '@/api/errorMessages'
import { deleteSiteIcon, getSiteIcon, refreshIconLink, resetIconLink, uploadSiteIcon } from '@/api/siteIcon'
import IconButton from '@/components/IconButton.vue'
import type { SiteIconStatus } from '@/types'

const { t } = useI18n()

/** 标题是否由外层展示，页内不再重复标题。 */
withDefaults(defineProps<{ showTitle?: boolean }>(), { showTitle: true })

const editing = ref(false)

const iconStatus = ref<SiteIconStatus | null>(null)
const iconError = ref('')
const iconBusy = ref(false)
const iconFile = ref<HTMLInputElement>()

/** 读取图标状态失败必须让用户看见。 */
async function loadIconStatus() {
  iconError.value = ''
  try {
    iconStatus.value = await getSiteIcon()
  } catch (err) {
    iconError.value = errorMessageFrom(err)
  }
}

onMounted(loadIconStatus)

function pickIconFile() {
  if (!iconFile.value) return
  // 先清空再打开：同一文件连选两次 change 不触发。
  iconFile.value.value = ''
  iconFile.value.click()
}

async function onIconFileSelected(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return

  iconBusy.value = true
  iconError.value = ''
  try {
    const status = await uploadSiteIcon(file)
    iconStatus.value = status
    // 换完刷新链接，否则浏览器仍用旧图标。
    refreshIconLink(status.content_type ?? '', status.checksum_sha256 ?? '')
    ElMessage.success(t('settings.iconUploaded'))
  } catch (err) {
    iconError.value = errorMessageFrom(err)
  } finally {
    iconBusy.value = false
  }
}

async function onIconReset() {
  iconBusy.value = true
  iconError.value = ''
  try {
    await deleteSiteIcon()
    iconStatus.value = await getSiteIcon()
    resetIconLink()
    ElMessage.success(t('settings.iconResetDone'))
  } catch (err) {
    iconError.value = errorMessageFrom(err)
  } finally {
    iconBusy.value = false
  }
}
</script>

<template>
  <section class="settings-view__group app-panel">
    <header
      class="settings-view__group-head"
      :class="{ 'settings-view__group-head--plain': !showTitle }"
    >
      <h2 v-if="showTitle" class="settings-view__group-title">
        <span class="settings-view__group-mark" aria-hidden="true"></span>
        {{ t('settings.iconTitle') }}
      </h2>
      <div class="settings-view__group-actions">
        <IconButton
          :label="`${t('common.edit')} · ${t('settings.iconTitle')}`"
          :icon="Edit"
          size="small"
          @click="editing = !editing"
        />
      </div>
    </header>
    <p class="settings-view__subtitle">{{ t('settings.iconDescription') }}</p>

    <p v-if="iconError" class="settings-view__error">{{ iconError }}</p>

    <div class="settings-view__icon">
      <img
        class="settings-view__icon-preview"
        :src="iconStatus?.custom ? `/site-icon?v=${iconStatus.checksum_sha256}` : '/favicon.svg'"
        :alt="t('settings.iconTitle')"
      />
      <div class="settings-view__icon-actions">
        <p class="settings-view__subtitle">
          {{ iconStatus?.custom ? t('settings.iconCustom') : t('settings.iconDefault') }}
        </p>
        <div v-if="editing" class="settings-view__config-actions">
          <IconButton
            :label="t('settings.iconUpload')"
            :icon="Upload"
            type="primary"
            :loading="iconBusy"
            @click="pickIconFile"
          />
          <IconButton
            :label="t('settings.iconReset')"
            :icon="RefreshLeft"
            :disabled="iconBusy || !iconStatus?.custom"
            @click="onIconReset"
          />
        </div>
      </div>
    </div>

    <input
      ref="iconFile"
      class="settings-view__icon-file"
      type="file"
      accept="image/png,image/x-icon,image/jpeg,image/gif,image/webp,image/svg+xml,.ico,.svg"
      :aria-label="t('settings.iconUpload')"
      @change="onIconFileSelected"
    />
  </section>
</template>

<style scoped>
.settings-view__group {
  position: relative;
  margin-bottom: 18px;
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

.settings-view__group-title {
  display: flex;
  align-items: center;
  gap: 10px;
  margin: 0 0 4px;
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

.settings-view__subtitle {
  margin: 4px 0 0;
  color: var(--app-ink-muted);
  font-size: 13px;
}

.settings-view__error {
  margin: 0 0 12px;
  padding: 8px 12px;
  border-left: 3px solid var(--el-color-error);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
  color: var(--el-color-error);
  font-size: 13px;
}

.settings-view__config-actions {
  display: flex;
  gap: 8px;
  margin-bottom: 16px;
}

.settings-view__icon {
  display: flex;
  align-items: center;
  gap: 16px;
  margin-bottom: 16px;
}

.settings-view__icon-preview {
  width: 48px;
  height: 48px;
  object-fit: contain;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 4px;
  background: var(--el-fill-color-blank);
}

.settings-view__icon-actions {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

/* 视觉隐藏但保留在无障碍树中；外层 section 需 position: relative。 */
.settings-view__icon-file {
  position: absolute;
  width: 1px;
  height: 1px;
  padding: 0;
  margin: 0;
  overflow: hidden;
  clip: rect(0, 0, 0, 0);
  white-space: nowrap;
  border: 0;
}
</style>
