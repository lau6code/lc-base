import { ElMessage } from 'element-plus'
import { watch } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'

import { setUnauthorizedHandler } from '@/api/client'
import { errorMessageFrom } from '@/api/errorMessages'
import { i18n } from '@/i18n'
import { useAuthStore } from '@/stores/auth'
import { useSetupStore } from '@/stores/setup'
import { useSystemStore } from '@/stores/system'

// history base 必须与 vite 的 base 一致（后端把 dist/ 挂在站点根路径）。
export const router = createRouter({
  history: createWebHistory(import.meta.env.BASE_URL),
  routes: [
    {
      path: '/setup',
      name: 'setup',
      component: () => import('@/views/SetupView.vue'),
      meta: { layout: 'blank', titleKey: 'route.setup' },
    },
    {
      path: '/login',
      name: 'login',
      component: () => import('@/views/LoginView.vue'),
      meta: { layout: 'blank', titleKey: 'route.login' },
    },
    {
      path: '/system/users',
      name: 'users',
      component: () => import('@/views/admin/UsersView.vue'),
      meta: { requiresAuth: true, requiresAdmin: true, titleKey: 'route.users' },
    },
    {
      path: '/welcome',
      name: 'welcome',
      component: () => import('@/views/WelcomeView.vue'),
      meta: { requiresAuth: true, titleKey: 'route.welcome' },
    },
    {
      // 登录后的默认落点是欢迎页（不区分角色）；路径统一收敛到 /welcome，侧栏才能高亮。
      path: '/',
      redirect: { name: 'welcome' },
    },
    {
      path: '/system/roles',
      name: 'roles',
      component: () => import('@/views/admin/RolesView.vue'),
      meta: { requiresAuth: true, requiresAdmin: true, titleKey: 'route.roles' },
    },
    {
      path: '/system/settings',
      name: 'settings',
      component: () => import('@/views/admin/SettingsView.vue'),
      meta: { requiresAuth: true, requiresAdmin: true, titleKey: 'route.settings' },
    },
    {
      path: '/system/ops',
      name: 'ops',
      component: () => import('@/views/admin/OpsView.vue'),
      meta: { requiresAuth: true, requiresAdmin: true, titleKey: 'route.ops' },
    },
    {
      path: '/system/audit',
      name: 'audit',
      component: () => import('@/views/admin/AuditView.vue'),
      meta: { requiresAuth: true, requiresAdmin: true, titleKey: 'route.operationAudit' },
    },
    {
      path: '/system/key-tools',
      name: 'key-tools',
      component: () => import('@/views/admin/KeyToolsView.vue'),
      meta: { requiresAuth: true, requiresAdmin: true, titleKey: 'route.keyTools' },
    },
    {
      path: '/system/files',
      name: 'files',
      component: () => import('@/views/FilesView.vue'),
      meta: { requiresAuth: true, requiresAdmin: true, titleKey: 'route.files' },
    },
    {
      path: '/:pathMatch(.*)*',
      redirect: '/',
    },
  ],
})

router.beforeEach(async (to) => {
  const setup = useSetupStore()
  const auth = useAuthStore()

  // 状态未知（问失败）也送去向导：那里的错误提示会显示失败原因。
  await setup.ensureLoaded()

  if (setup.initialized !== true) {
    if (to.name !== 'setup') {
      return { name: 'setup' }
    }
    return true
  }

  if (to.name === 'setup') {
    return { name: 'login' }
  }

  if (!auth.initialized) {
    await auth.fetchMe()
  }
  // 「我是谁」失败是**故障**，不是未登录：留在原页面并让界面提示原因。
  // 当成未登录把人送去登录页，真实故障就被藏起来了。
  if (auth.probeError) {
    return true
  }
  if (to.meta.requiresAuth && !auth.user) {
    return { name: 'login', query: { redirect: to.fullPath } }
  }
  if (to.meta.requiresAdmin && !auth.isAdmin) {
    return { name: 'welcome' }
  }
  if (to.name === 'login' && auth.user) {
    return { name: 'welcome' }
  }
  return true
})

export function applyDocumentTitle(titleKey: unknown) {
  if (typeof titleKey !== 'string') return
  const system = useSystemStore()
  const routeTitle = i18n.global.t(titleKey)
  document.title = system.title ? `${routeTitle} · ${system.title}` : routeTitle
}

// 会话失效（401 且 error.code=unauthenticated）→ 清登录态并回登录页，回来后从 redirect 继续原来的页面。
// 登录页的凭据错误、改密的旧口令错误等 401 都不是会话失效；首次探测阶段（initialized=false）
// 的 401 是「未登录」，由上面的路由守卫处理。
setUnauthorizedHandler(() => {
  const auth = useAuthStore()
  if (!auth.initialized) return
  auth.sessionExpired()
  const current = router.currentRoute.value
  if (current.name === 'login' || current.name === 'setup') return
  void router.push({ name: 'login', query: { redirect: current.fullPath } })
})

const CHUNK_RELOAD_KEY = 'lc:chunk-reload'

function isChunkLoadError(error: unknown): boolean {
  const message = error instanceof Error ? error.message : String(error)
  return /Failed to fetch dynamically imported module|error loading dynamically imported module|Importing a module script failed|Unable to preload CSS/i.test(
    message,
  )
}

// 发版后旧页面会请求已下线的 chunk，服务短暂不可用也会让懒加载失败。
// 自动刷新一次去拿新入口；仍失败就明确提示，避免刷新死循环。
router.onError((error, to) => {
  if (!isChunkLoadError(error)) {
    ElMessage.error(errorMessageFrom(error))
    return
  }
  if (sessionStorage.getItem(CHUNK_RELOAD_KEY) === null) {
    sessionStorage.setItem(CHUNK_RELOAD_KEY, '1')
    window.location.assign(to.fullPath)
    return
  }
  ElMessage.error(i18n.global.t('app.chunkLoadFailed'))
})

router.afterEach((to) => {
  sessionStorage.removeItem(CHUNK_RELOAD_KEY)
  applyDocumentTitle(to.meta.titleKey)
})

// 切换语言时重算标题。
watch(
  () => i18n.global.locale.value,
  () => {
    applyDocumentTitle(router.currentRoute.value.meta.titleKey)
  },
)
