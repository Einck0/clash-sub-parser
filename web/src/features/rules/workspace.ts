import { computed, onBeforeUnmount, ref } from 'vue'
import { ApiError } from '@/api/client'
import { useDraft } from '@/draft'
import { t } from '@/locale'
import { groups, problem, type Group } from '../policy/model'
import { useRead } from '../probes/reads'
import { ledger, ruleHeaders, type Rulebook } from './model'

export interface Workspace extends Rulebook {targets:Group[]}
export type Mutation = (options:{headers:ReturnType<typeof ruleHeaders>}) => Promise<unknown>
export type Write = (task:Mutation, success:(result:unknown)=>void) => Promise<void>
export function useWorkspace() {
  const {data,busy,error,refresh} = useRead(async signal => {
    const [book,targets] = await Promise.all([ledger(signal),groups(signal)])
    return {...book,targets}
  })
  const saving = ref(false)
  const failure = ref('')
  const review = ref<'conflict'|'unknown'|'accepted'|'compare'>()
  const locked = computed(() => saving.value || busy.value || !!error.value || !data.value || !!review.value)
  let mounted = true
  onBeforeUnmount(() => { mounted = false })
  useDraft(() => saving.value)
  let finish:(()=>void)|undefined
  async function reread() {
    if (busy.value || saving.value) return
    await refresh()
    if (!mounted || error.value) return
    if (review.value === 'accepted') {
      review.value = undefined
      const done = finish
      finish = undefined
      done?.()
    } else if (review.value) {
      review.value = 'compare'
    }
  }
  const write:Write = async (task, success) => {
    if (locked.value || !data.value) return
    failure.value = ''
    saving.value = true
    try {
      const result = await task({headers:ruleHeaders(data.value.version)})
      if (!mounted) return
      finish = () => success(result)
      review.value = 'accepted'
    } catch (cause) {
      if (!mounted) return
      if (cause instanceof ApiError && cause.status === 409) review.value = 'conflict'
      else if (!(cause instanceof ApiError) || cause.status < 400 || cause.status >= 500 || cause.status === 408) review.value = 'unknown'
      else failure.value = problem(cause)
      return
    } finally { saving.value = false }
    await reread()
  }
  const message = computed(() => {
    if (review.value === 'accepted') return t('已保存。正在核对最新列表；读取失败时只需重新读取，不要重复提交。','Saved. Checking the latest list. If this fails, retry the read only, not the write.')
    if (review.value === 'unknown') return t('提交结果不明。请先读取最新数据核对，避免重复提交。','Write outcome unknown. Check the latest data before making another change.')
    if (review.value === 'conflict') return t('规则或分类已变化，未提交。草稿已保留，请读取最新数据核对。','Rulebook changed. Nothing submitted. Your draft is intact. Load the latest data to compare.')
    if (review.value === 'compare') return t('已读取最新数据，草稿未变。请比对已保存内容；确认仍需修改后才可再次提交。创建结果不明时，请先在规则列表确认是否已经创建。','Latest data loaded; the draft is unchanged. Compare what is saved before submitting again. If a create outcome was unknown, first check whether the rule already exists in the list.')
    return failure.value
  })
  function acknowledge() {
    if (review.value === 'compare' && !error.value && !busy.value) review.value = undefined
  }
  return {data,busy,error,saving,locked,review,message,write,reread,acknowledge,clear:() => {failure.value = ''}}
}
