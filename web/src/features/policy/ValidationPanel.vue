<script setup lang="ts">
import { computed, ref } from 'vue'
import { api } from '@/api/client'
import { t } from '@/locale'
import { Notice, Overlay } from '@/ui'
import { useRead } from '../probes/reads'
import { base, problem, type Diagnostic, type Validation } from './model'

const emit = defineEmits<{close:[]}>()
const failure = ref('')
const {data, busy, refresh} = useRead(async signal => {
  failure.value = ''
  try { return await api.get<Validation>(`${base}/validate`,{signal}) }
  catch (cause) { if (!signal.aborted) failure.value = problem(cause) }
})
const labels = computed<Record<string,string>>(() => ({
  missing_match_rule:t('缺少 MATCH / FINAL 兜底，未命中流量按客户端默认处理。','No MATCH / FINAL fallback. Unmatched traffic uses client defaults.'),
  match_not_last:t('兜底之后的规则可能无法生效。','Rules after the fallback may never match.'),
  multiple_match_rules:t('出现多条兜底规则，先匹配的规则可能覆盖后续规则。','Multiple fallbacks. An earlier one may override later rules.'),
  empty_routed_group:t('规则指向空组，请核对来源和 PASS 设置。','A rule targets an empty group. Check sources and PASS settings.'),
  empty_group:t('未使用的空组。','Empty, unrouted group.'),
  group_member_filtered:t('成员被条件排除。','Member excluded by conditions.'),
  node_inactive_or_missing:t('节点已停用或不可用。','A node is inactive or missing.'),
  target_group_not_found:t('目标组不存在。','Target group not found.'),
  cycle_detected:t('引用形成循环。','Cyclic group reference.'),
}))
function description(issue:Diagnostic) { return labels.value[issue.code] || issue.code }
</script>
<template>
  <Overlay open :title="t('已保存配置检查','Saved configuration check')" @close="emit('close')">
    <div class="stack">
      <p class="muted">{{ t('按当前启用规则和策略组检查拓扑、顺序与兜底；不改变顺序。','Checks topology, order and fallbacks for enabled rules and saved groups. Order is not changed.') }}</p>
      <Notice v-if="failure" tone="error" @retry="refresh">{{ failure }}</Notice>
      <p v-else-if="busy" role="status">{{ t('检查中…','Checking…') }}</p>
      <template v-else-if="data">
        <Notice :tone="!data.valid ? 'error' : data.issues?.length ? 'warning' : 'success'">{{ !data.valid ? t('存在错误','Validation failed') : data.issues?.length ? t('通过，但有警告','Valid with warnings') : t('未发现问题','No issues found') }}</Notice>
        <div v-if="data.issues?.length" class="csp-list">
          <section v-for="(issue,i) in data.issues" :key="i" class="stack issue">
            <strong>{{ description(issue) }}</strong>
            <div class="row">
              <span :class="issue.severity === 'error' ? 'error' : 'muted'">{{ issue.severity }}</span>
              <router-link v-if="issue.rule_id" :to="{name:'rules-detail',params:{id:issue.rule_id}}">{{ t('查看规则','View rule') }}</router-link>
              <router-link v-if="issue.target_group_id" :to="{name:'policy-detail',params:{id:issue.target_group_id}}">{{ issue.target_group_name || t('查看策略组','View group') }}</router-link>
            </div>
          </section>
        </div>
      </template>
    </div>
  </Overlay>
</template>
<style scoped>
.issue { padding:12px 16px; gap:8px; overflow-wrap:anywhere }
.issue+.issue { border-top:1px solid var(--line) }
.error { color:var(--danger) }
</style>
