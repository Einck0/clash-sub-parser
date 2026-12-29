import { nextTick, reactive, shallowRef } from 'vue'
import { createRouter, createWebHashHistory, type RouteRecordRaw } from 'vue-router'
import { t } from '@/locale'
import { canLeave } from '@/draft'
import { layerReturnFocus } from '@/ui/layers'
import { session } from '@/features/auth/session'

const pages = {
  dashboard: () => import('@/features/dashboard/DashboardView.vue'),
  subscriptions: () => import('@/features/subscriptions/SubscriptionsView.vue'),
  nodes: () => import('@/features/nodes/NodesView.vue'),
  probes: () => import('@/features/probes/ProbesView.vue'),
  policy: () => import('@/features/policy/PolicyView.vue'),
  rules: () => import('@/features/rules/RulesView.vue'),
  dns: () => import('@/features/dns/DnsView.vue'),
  chains: () => import('@/features/chains/ChainsView.vue'),
  publications: () => import('@/features/publications/PublicationsView.vue'),
  settings: () => import('@/features/settings/SettingsView.vue'),
}
export type Section = keyof typeof pages
export const sections: { label: () => string; items: Section[] }[] = [
  { label: () => '', items: ['dashboard'] },
  { label: () => t('资源', 'Resources'), items: ['subscriptions', 'nodes', 'probes'] },
  { label: () => t('配置', 'Configuration'), items: ['policy', 'rules', 'dns', 'chains'] },
  { label: () => t('交付', 'Delivery'), items: ['publications'] },
  { label: () => t('系统', 'System'), items: ['settings'] },
]
const labels: Record<Section, [string, string]> = {
  dashboard: ['概览','Overview'], subscriptions: ['订阅','Subscriptions'], nodes: ['节点','Nodes'],
  probes: ['探测','Probes'], policy: ['策略','Policies'], rules: ['规则','Rules'],
  dns: ['DNS','DNS'], chains: ['代理链','Proxy chains'], publications: ['导出与链接','Exports & links'], settings: ['设置','Settings'],
}
export function pageName(section: Section) { return t(...labels[section]) }

export const routes: RouteRecordRaw[] = [{ path: '/', redirect: '/dashboard' }]
for (const section of Object.keys(pages) as Section[]) {
  const component = pages[section]
  const meta = { section }
  routes.push({ path: `/${section}`, name: section, component, meta })
  if (section !== 'dashboard' && section !== 'publications') {
    routes.push({ path: `/${section}/:id`, name: `${section}-detail`, component, meta })
    routes.push({ path: `/${section}/:id/:action`, name: `${section}-action`, component, meta })
  }
}
// A string redirect would carry the unrecognized URL's query and fragment forward.
routes.push({ path: '/:pathMatch(.*)*', redirect: { path: '/dashboard', query: {}, hash: '' } })
export const router = createRouter({ history: createWebHashHistory(), routes })
const lists = reactive(new Map<Section, string>())
export const failedPage = shallowRef('')
export function listLocation(section: Section) { return lists.get(section) ?? `/${section}` }
export function backToList() {
  return router.push(listLocation(router.currentRoute.value.meta.section as Section))
}

interface Position { y: number; anchor?: string; offset?: number; focus?: string; control?: number }
const focusable = 'a[href],button,input:not([type=hidden]),select,textarea,summary,[tabindex="0"]'
function controls(row: HTMLElement) {
  return row.matches(focusable) ? [row] : Array.from(row.querySelectorAll<HTMLElement>(focusable))
}
const positions = new Map<string, Position>()
let entrance: Animation | undefined
function remember(key: string) {
  entrance?.cancel()
  const bar = document.querySelector('.global-bar')?.getBoundingClientRect().bottom ?? 56
  const rows = document.querySelectorAll<HTMLElement>('main [data-anchor]')
  const first = Array.from(rows).find(row => row.getBoundingClientRect().bottom > bar)
  const active = layerReturnFocus() ?? (document.activeElement instanceof HTMLElement ? document.activeElement : null)
  const focus = active?.closest<HTMLElement>('main [data-anchor]')
  positions.delete(key)
  positions.set(key, {
    y: window.scrollY, anchor: first?.dataset.anchor, offset: first?.getBoundingClientRect().top,
    focus: focus?.dataset.anchor,
    control: focus && active ? active === focus ? -1 : controls(focus).indexOf(active) : undefined,
  })
  if (positions.size > 32) positions.delete(positions.keys().next().value!)
}

let cancelRestore: (() => void) | undefined
function restore(key: string) {
  const saved = positions.get(key)
  const main = document.querySelector('main')
  if (!main || !window.scrollTo) return
  main.focus({ preventScroll: true })
  if (!saved) {
    window.scrollTo(0, 0)
    if (typeof main.animate === 'function' && window.matchMedia?.('(prefers-reduced-motion: no-preference)').matches) {
      entrance = main.animate([
        { opacity: 0, transform: 'translateY(10px)' }, { opacity: 1, transform: 'none' },
      ], { duration: 280, easing: 'cubic-bezier(.16,1,.3,1)' })
    }
    return
  }
  // A newly mounted list often has no rows until its first page arrives. Stop as soon as the user takes over.
  const changes = new MutationObserver(attempt)
  const events = ['pointerdown', 'keydown', 'wheel', 'touchstart']
  const timer = window.setTimeout(stop, 8000)
  function stop() {
    changes.disconnect()
    window.clearTimeout(timer)
    for (const event of events) window.removeEventListener(event, stop, true)
  }
  function attempt() {
    if (!saved || !main) return
    const rows = Array.from(main.querySelectorAll<HTMLElement>('[data-anchor]'))
    const row = saved.anchor && rows.find(el => el.dataset.anchor === saved.anchor)
    const target = row ? window.scrollY + row.getBoundingClientRect().top - (saved.offset ?? 56) : saved.y
    window.scrollTo(0, target)
    const selected = saved.focus && rows.find(el => el.dataset.anchor === saved.focus)
    if (selected) {
      const candidates = controls(selected)
      const control = saved.control === -1 ? selected : candidates[saved.control ?? 0]
      const destination = control && !control.matches(':disabled') ? control : candidates.find(el => !el.matches(':disabled'))
      destination?.focus({ preventScroll: true })
    }
    if ((!saved.focus || selected) && (row || (!saved.anchor && Math.abs(window.scrollY - target) < 2))) stop()
  }
  changes.observe(main, { subtree: true, childList: true })
  for (const event of events) window.addEventListener(event, stop, true)
  cancelRestore = stop
  attempt()
}

export function clearNavigation() {
  cancelRestore?.()
  entrance?.cancel()
  positions.clear()
  lists.clear()
}
if ('scrollRestoration' in window.history) window.history.scrollRestoration = 'manual'
router.beforeEach((to, from) => {
  if (!from.name) return true
  if (session.expired) return false
  return to.path === from.path || canLeave()
})
router.afterEach((to, from, failure) => {
  if (failure) return
  failedPage.value = ''
  const section = to.meta.section as Section
  if (to.name === section) lists.set(section, to.fullPath)
  if (to.path === from.path) return
  cancelRestore?.()
  if (from.name) remember(from.fullPath)
  void nextTick(() => restore(to.fullPath))
})
router.onError((_error, to) => { failedPage.value = to.fullPath })
