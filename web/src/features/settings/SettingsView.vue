<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink, useRoute } from 'vue-router'
import { t } from '@/locale'
import { PageHeader } from '@/ui'
import ServerSection from './ServerSection.vue'

const route = useRoute()
const sections = computed(() => [
  { id:'auth', title:t('访问安全','Access security'), description:t('管理控制台、导出保护和系统令牌。','Console access, export protection and system token.') },
  { id:'public-base-url', title:t('公共基址','Public base URL'), description:t('生成客户端链接时使用的地址。','Address used to create client links.') },
  { id:'subscription-fetch', title:t('订阅抓取','Subscription fetching'), description:t('订阅源的出站路径、代理凭据和 User-Agent。','Outbound route, proxy credentials and User-Agent for sources.') },
  { id:'probe-timeout', title:t('探测超时','Probe timeout'), description:t('单节点探测的超时秒数，修改对后续运行生效。','Per-node timeout in seconds. Changes apply to subsequent runs.') },
] as const)
const current = computed(() => sections.value.find(section => section.id === route.params.id))
</script>

<template>
  <template v-if="current">
    <PageHeader :title="current.title" :description="current.description" />
    <ServerSection :key="current.id" :section="current.id" />
  </template>
  <template v-else>
    <PageHeader :title="t('设置','Settings')" :description="t('每个分区独立保存。修改设置不会重写冻结发布。','Save each section independently. Changes never rewrite frozen publications.')" />
    <nav :aria-label="t('服务器设置','Server settings')" class="section">
      <RouterLink v-for="section in sections" :key="section.id" :data-anchor="section.id" class="setting" :to="`/settings/${section.id}`">
        <span>{{ section.title }}</span><span class="muted">{{ section.description }}</span>
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 12h14m-6-6 6 6-6 6" /></svg>
      </RouterLink>
    </nav>
    <section class="section stack">
      <h2>{{ t('相关配置','Related configuration') }}</h2>
      <div class="row">
        <RouterLink class="ghost" to="/probes/schedule">{{ t('周期探测','Probe schedule') }}</RouterLink>
        <RouterLink class="ghost" to="/policy">{{ t('全局节点条件','Global node conditions') }}</RouterLink>
        <RouterLink class="ghost" to="/dns">{{ t('DNS 配置','DNS configuration') }}</RouterLink>
      </div>
      <p class="muted">{{ t('语言和明暗模式可在顶栏切换，仅在当前浏览器生效。','Language and theme are browser preferences available in the top bar.') }}</p>
    </section>
  </template>
</template>

<style scoped>
.setting { display:grid; grid-template-columns:minmax(0,1fr) minmax(0,2fr) 24px; align-items:center; padding:20px 12px; gap:16px; border-bottom:1px solid var(--line); text-decoration:none }
.setting:hover { background:var(--hover) }
.setting span:first-child { font-size:1.125rem }
@media(max-width:671px) { .setting { grid-template-columns:minmax(0,1fr) 24px; gap:8px } .setting svg { grid-column:2; grid-row:1/3 } }
</style>
