<script setup lang="ts">
import {
  Document,
  FolderOpened,
  HomeFilled,
  Key,
  Odometer,
  Setting,
  UserFilled,
  User,
} from '@element-plus/icons-vue'
import { ElMenu, ElMenuItem, ElSubMenu } from 'element-plus'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'

import { useAuthStore } from '@/stores/auth'
import type { Component } from 'vue'

interface MenuItem {
  /** ElMenu router 模式按路径 push，不能只用 route name。 */
  path: string
  labelKey: string
  adminOnly?: boolean
  icon: Component
}

interface MenuGroup {
  labelKey: string
  icon: Component
  items: MenuItem[]
}

const GROUPS: MenuGroup[] = [
  {
    labelKey: 'route.systemManagement',
    icon: Setting,
    items: [
      { path: '/system/users', labelKey: 'route.users', adminOnly: true, icon: User },
      { path: '/system/roles', labelKey: 'route.roles', adminOnly: true, icon: UserFilled },
      { path: '/system/settings', labelKey: 'route.settings', adminOnly: true, icon: Setting },
      { path: '/system/ops', labelKey: 'route.ops', adminOnly: true, icon: Odometer },
      { path: '/system/audit', labelKey: 'route.operationAudit', adminOnly: true, icon: Document },
      { path: '/system/key-tools', labelKey: 'route.keyTools', adminOnly: true, icon: Key },
      { path: '/system/files', labelKey: 'route.files', adminOnly: true, icon: FolderOpened },
    ],
  },
]

const TOP_ITEMS: MenuItem[] = [
  { path: '/welcome', labelKey: 'route.welcome', icon: HomeFilled },
]

const { t } = useI18n()
const route = useRoute()
const auth = useAuthStore()

function visible(items: MenuItem[]): MenuItem[] {
  return items.filter((item) => !item.adminOnly || auth.isAdmin)
}

const visibleGroups = computed(() =>
  GROUPS.map((group) => ({ ...group, items: visible(group.items) })).filter(
    (group) => group.items.length > 0,
  ),
)

const visibleTopItems = computed(() => visible(TOP_ITEMS))

const openedGroups = computed(() =>
  visibleGroups.value
    .filter((group) => group.items.some((item) => item.path === route.path))
    .map((group) => group.labelKey),
)
</script>

<template>
  <aside class="app-sidebar">
    <ElMenu :default-active="route.path" :default-openeds="openedGroups" router>
      <ElMenuItem v-for="item in visibleTopItems" :key="item.path" :index="item.path">
        <el-icon><component :is="item.icon" /></el-icon>
        <span class="app-sidebar__label" :title="t(item.labelKey)">{{ t(item.labelKey) }}</span>
      </ElMenuItem>
      <ElSubMenu v-for="group in visibleGroups" :key="group.labelKey" :index="group.labelKey">
        <template #title>
          <el-icon><component :is="group.icon" /></el-icon>
          <span class="app-sidebar__label" :title="t(group.labelKey)">{{ t(group.labelKey) }}</span>
        </template>
        <ElMenuItem v-for="item in group.items" :key="item.path" :index="item.path">
          <el-icon><component :is="item.icon" /></el-icon>
          <span class="app-sidebar__label" :title="t(item.labelKey)">{{ t(item.labelKey) }}</span>
        </ElMenuItem>
      </ElSubMenu>
    </ElMenu>
  </aside>
</template>

<style scoped>
.app-sidebar {
  width: 208px;
  flex-shrink: 0;
  overflow: hidden;
  border-right: 1px solid var(--app-line);
  background: var(--app-surface);
}

.app-sidebar :deep(.el-menu) {
  /* 收紧缩进：Element Plus 默认缩进与图标占位挤占中文菜单宽度。 */
  --el-menu-base-level-padding: 10px;
  --el-menu-level-padding: 10px;
  --el-menu-icon-width: 18px;

  border-right: none;
  background: transparent;
  padding: 12px 8px;
}

.app-sidebar :deep(.el-menu-item),
.app-sidebar :deep(.el-sub-menu__title) {
  height: 40px;
  line-height: 40px;
  border-radius: var(--app-radius-sm);
  color: var(--app-ink-regular);
  font-family: var(--app-font-mono);
  font-size: 13px;
  letter-spacing: 0.01em;
}

.app-sidebar :deep(.el-menu-item) {
  padding-right: 10px;
}

.app-sidebar :deep(.el-menu-item:hover),
.app-sidebar :deep(.el-sub-menu__title:hover) {
  background: var(--app-surface-sunken);
  color: var(--app-ink);
}

.app-sidebar :deep(.el-menu-item.is-active) {
  background: var(--app-signal-soft);
  color: var(--app-signal);
  font-weight: 600;
}

.app-sidebar :deep(.el-menu-item.is-active)::before {
  content: '';
  position: absolute;
  left: 0;
  top: 10px;
  bottom: 10px;
  width: 3px;
  border-radius: 0 2px 2px 0;
  background: var(--app-signal);
}

.app-sidebar :deep(.el-menu-item.is-active .el-icon) {
  color: var(--app-signal);
}

.app-sidebar :deep(.el-sub-menu.is-active > .el-sub-menu__title) {
  color: var(--app-ink);
}

.app-sidebar :deep(.el-icon) {
  font-size: 15px;
}

/* Element Plus 没给省略号，长英文标签会捅出 208px 侧栏；完整文案走 title。 */
.app-sidebar :deep(.app-sidebar__label) {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
