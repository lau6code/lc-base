import 'vue-router'

declare module 'vue-router' {
  interface RouteMeta {
    requiresAuth?: boolean
    requiresAdmin?: boolean
    titleKey?: string
    /** 布局：'blank' = 空白布局；'default' = 带导航外壳。 */
    layout?: 'blank' | 'default'
  }
}

export {}
