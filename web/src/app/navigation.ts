import { Squares2X2Icon, CircleStackIcon, ServerStackIcon, QueueListIcon, ListBulletIcon, GlobeAltIcon, ShareIcon, ArrowDownTrayIcon, Cog6ToothIcon } from '@heroicons/vue/24/outline'
import type { RouteRecordRaw } from 'vue-router'

export const workspaces = [
  { id: 'overview', path: '/overview', group: 'inventory', icon: Squares2X2Icon, component: () => import('../features/overview/OverviewPage.vue') },
  { id: 'sources', path: '/sources', group: 'inventory', icon: CircleStackIcon, component: () => import('../features/sources/SourcesPage.vue') },
  { id: 'nodes', path: '/nodes', group: 'inventory', icon: ServerStackIcon, component: () => import('../features/nodes/NodesPage.vue') },
  { id: 'groups', path: '/groups', group: 'orchestration', icon: QueueListIcon, component: () => import('../features/groups/GroupsPage.vue') },
  { id: 'rules', path: '/rules', group: 'orchestration', icon: ListBulletIcon, component: () => import('../features/rules/RulesPage.vue') },
  { id: 'dns', path: '/dns', group: 'orchestration', icon: GlobeAltIcon, component: () => import('../features/dns/DnsPage.vue') },
  { id: 'chains', path: '/chains', group: 'orchestration', icon: ShareIcon, component: () => import('../features/chains/ChainsPage.vue') },
  { id: 'exports', path: '/exports', group: 'delivery', icon: ArrowDownTrayIcon, component: () => import('../features/exports/ExportsPage.vue') },
  { id: 'settings', path: '/settings/connection', group: 'management', icon: Cog6ToothIcon, component: () => import('../features/settings/SettingsPage.vue') },
] as const
export const navigationGroups = ['inventory', 'orchestration', 'delivery', 'management'] as const
export const mobilePrimary = ['nodes', 'sources', 'groups', 'exports'] as const
export const routes: RouteRecordRaw[] = [
  { path: '/', redirect: '/nodes' },
  ...workspaces.map(item => ({
    path: item.id === 'settings' ? '/settings/:section(connection|probes|filter|security|appearance)?' : item.path,
    name: item.id, component: item.component, meta: { titleKey: `nav.${item.id}`, workspace: item.id },
  })),
  { path: '/:pathMatch(.*)*', name: 'not-found', component: () => import('./NotFoundPage.vue'), meta: { titleKey: 'app.notFound' } },
]
