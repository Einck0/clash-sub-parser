import { computed, ref, watch } from 'vue'
import { useRoute, useRouter, type LocationQuery, type LocationQueryRaw } from 'vue-router'

// The shell remounts on path changes only. Apply history as one snapshot before
// the list's batched data watcher runs, without replaying user-edit effects.
export function useListQuery(options: {
  read: (query:LocationQuery) => void
  filters: () => LocationQueryRaw
  extra?: () => LocationQueryRaw
  onFilterEdit?: () => void
}) {
  const route = useRoute()
  const router = useRouter()
  const path = route.path
  const page = ref(1)
  const size = ref(25)
  const query = computed(() => ({...options.filters(), ...options.extra?.(), page:page.value, page_size:size.value}))
  let restoring = false
  let pending = ''
  let applied = ''
  function restore(input:LocationQuery) {
    restoring = true
    try {
      options.read(input)
      const n = Number(input.page)
      page.value = Number.isSafeInteger(n) && n > 0 ? n : 1
      size.value = [25,50,100].includes(Number(input.page_size)) ? Number(input.page_size) : 25
      applied = JSON.stringify(query.value)
    } finally { restoring = false }
  }
  restore(route.query)
  watch(() => route.query, input => {
    if (route.path === path && route.fullPath !== pending) restore(input)
  }, {flush:'sync'})
  watch(() => JSON.stringify(options.filters()), () => {
    if (restoring) return
    page.value = 1
    options.onFilterEdit?.()
  }, {flush:'sync'})
  watch(size, () => { if (!restoring) page.value = 1 }, {flush:'sync'})
  watch(() => JSON.stringify(query.value), async key => {
    if (route.path !== path || key === applied) return
    applied = key
    const entries = Object.entries(query.value).filter(([,value]) => !Array.isArray(value) || value.length > 0)
    const to = {path,query:Object.fromEntries(entries)}
    const target = router.resolve(to).fullPath
    pending = target
    try { await router.replace(to) }
    finally { if (pending === target) pending = '' }
  })

  function clampTo(total:() => number | undefined) {
    watch([total,page,size], ([count]) => {
      if (count !== undefined) page.value = Math.min(page.value,Math.max(1,Math.ceil(count/size.value)))
    })
  }
  return {page,size,clampTo}
}
