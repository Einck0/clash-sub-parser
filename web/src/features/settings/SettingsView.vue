<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink, useRoute } from 'vue-router'
import { t } from '@/locale'
import { PageHeader } from '@/ui'
import ServerSection from './ServerSection.vue'

const route = useRoute()
const sections = computed(() => [
  { id:'auth', title:t('访问安全','Access security'), description:t('管理控制台、通用直链的访问权限与系统令牌。','Control console access, direct URL protection and the system token.'), icon:'M12 3l8 3v5c0 5-4 8-8 10-4-2-8-5-8-10V6z M9 12l2 2 4-4' },
  { id:'public-base-url', title:t('公共基址','Public base URL'), description:t('复制直链和实时链接时使用的服务器地址。','Choose the server address used when copying direct URLs and live links.'), icon:'M10 13a5 5 0 0 0 7 0l3-3a5 5 0 0 0-7-7l-2 2 M14 11a5 5 0 0 0-7 0l-3 3a5 5 0 0 0 7 7l2-2' },
  { id:'subscription-fetch', title:t('订阅抓取','Subscription fetching'), description:t('访问订阅源时使用的出站路径、代理凭据和 User-Agent。','Set the outbound route, proxy credentials and User-Agent for sources.'), icon:'M12 3v12m-5-5 5 5 5-5 M4 15v5h16v-5' },
  { id:'probe-timeout', title:t('探测超时','Probe timeout'), description:t('设置单节点探测的时间上限，对后续运行生效。','Limit the time spent probing each node in future runs.'), icon:'M20 13a8 8 0 1 1-16 0 8 8 0 0 1 16 0 M12 9v4l3 2 M9 2h6' },
] as const)
const current = computed(() => sections.value.find(section => section.id === route.params.id))
</script>

<template>
  <template v-if="current">
    <PageHeader :title="current.title" :description="current.description">
      <RouterLink class="ghost" to="/settings">{{ t('全部设置','All settings') }}</RouterLink>
    </PageHeader>
    <ServerSection :key="current.id" :section="current.id" />
  </template>
  <template v-else>
    <PageHeader :title="t('设置','Settings')" :description="t('服务器设置分区保存，保存后会重新读取以确认结果。','Save server settings one section at a time. Each save is checked by reading the section again.')" />
    <div class="settings stack">
      <nav :aria-label="t('服务器设置','Server settings')" class="csp-list">
        <RouterLink v-for="section in sections" :key="section.id" :data-anchor="section.id" class="setting" :to="`/settings/${section.id}`">
          <span class="symbol"><svg viewBox="0 0 24 24" aria-hidden="true"><path :d="section.icon" /></svg></span>
          <strong>{{ section.title }}</strong>
          <span class="muted">{{ section.description }}</span>
          <svg class="chevron" viewBox="0 0 24 24" aria-hidden="true"><path d="m9 5 7 7-7 7" /></svg>
        </RouterLink>
      </nav>
      <section class="stack related">
        <h2>{{ t('相关配置','Related configuration') }}</h2>
        <div class="row">
          <RouterLink class="ghost" to="/probes/schedule">{{ t('周期探测','Probe schedule') }}</RouterLink>
          <RouterLink class="ghost" to="/policy">{{ t('全局节点条件','Global node conditions') }}</RouterLink>
          <RouterLink class="ghost" to="/dns">{{ t('DNS 配置','DNS configuration') }}</RouterLink>
        </div>
        <p class="muted">{{ t('语言和明暗模式在顶栏切换，只影响当前浏览器。','Language and theme are set in the top bar for this browser only.') }}</p>
      </section>
    </div>
  </template>
</template>

<style scoped>
.settings { gap:28px; max-width:68rem }
.setting { display:grid; grid-template-columns:40px minmax(0,1fr) minmax(0,2fr) 20px; align-items:center; gap:16px; padding:20px; text-decoration:none; color:var(--text); overflow-wrap:anywhere }
.setting + .setting { border-top:1px solid var(--line) }
.setting:first-child { border-radius:10px 10px 0 0 }
.setting:last-child { border-radius:0 0 10px 10px }
.setting:is(:hover,:focus-visible) { background:var(--hover) }
.setting strong { font-size:1rem; font-weight:600 }
.symbol { display:grid; place-items:center; height:40px; border-radius:10px; color:var(--accent); background:var(--active) }
.symbol svg { width:22px; height:22px }
.chevron { color:var(--muted) }
.related { gap:12px; font-size:.875rem }
@media (prefers-reduced-motion:no-preference) {
  .chevron { transition:transform var(--motion-fast) var(--ease-out) }
  .setting:is(:hover,:focus-visible) .chevron { transform:translateX(4px) }
}
@media(max-width:719px) {
  .setting { grid-template-columns:36px minmax(0,1fr) 16px; padding:16px 12px; gap:4px 12px }
  .symbol { grid-row:1/3; align-self:start; height:36px }
  .chevron { grid-column:3; grid-row:1/3 }
}
</style>
