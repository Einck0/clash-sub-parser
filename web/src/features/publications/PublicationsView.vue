<script setup lang="ts">
import { ref } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { t } from '@/locale'
import { PageHeader } from '@/ui'
import Snapshot from './Snapshot.vue'
import LiveLinks from './LiveLinks.vue'
import DirectLinks from './DirectLinks.vue'

const route = useRoute(), router = useRouter()
const lookup = ref('')
const frozen = /^(?:snapshot_)?[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$/
function lookupPublication() {
  if (frozen.test(lookup.value.trim())) void router.push({name:'publications-detail',params:{id:lookup.value.trim()}})
}
</script>

<template>
  <Snapshot v-if="route.params.id" :id="String(route.params.id)" />
  <template v-else>
    <PageHeader :title="t('发布','Publications')" :description="t('实时链接使用最新保存的配置。冻结发布始终交付同一份文件。','Live links use the latest saved configuration. Frozen publications always deliver the same file.')">
      <RouterLink class="primary" to="/publications/new">{{ t('新建冻结发布','New frozen publication') }}</RouterLink>
    </PageHeader>
    <section class="section stack">
      <h2>{{ t('冻结发布','Frozen publications') }}</h2>
      <p>{{ t('DNS、策略和规则变更不会改写旧发布。重新生成并激活后，请更新客户端地址。','DNS, policy and rule changes do not rewrite frozen publications. Generate and activate a new one, then update the client URL.') }}</p>
      <p class="muted">{{ t('请保存发布 ID 以便查询和撤销。查询不能找回专属令牌。','Save the publication ID for status checks and revocation. Lookup cannot recover a dedicated token.') }}</p>
      <form class="row lookup" @submit.prevent="lookupPublication">
        <label class="field">{{ t('按发布 ID 查询，不要粘贴链接','Look up by publication ID, not URL') }}<input v-model="lookup" type="search" maxlength="64" autocomplete="off" spellcheck="false" placeholder="snapshot_…" :aria-invalid="!!lookup && !frozen.test(lookup.trim())" /></label>
        <button :disabled="!frozen.test(lookup.trim())">{{ t('查看状态','Check status') }}</button>
      </form>
      <p v-if="lookup && !frozen.test(lookup.trim())" role="status">{{ t('请输入完整的发布 ID，不要包含地址或令牌。','Enter the complete publication ID without an address or token.') }}</p>
    </section>
    <DirectLinks />
    <LiveLinks />
  </template>
</template>

<style scoped>
.lookup { align-items: end }
.lookup label { flex: 0 1 440px }
</style>
