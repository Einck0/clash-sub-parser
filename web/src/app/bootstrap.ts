import { createApp, watch } from 'vue'
import { VueQueryPlugin } from '@tanstack/vue-query'
import type { RouterHistory } from 'vue-router'
import Application from './Application.vue'
import { createAppRouter } from './router'
import { createSession } from '../features/auth/session'
import { servicesKey } from '../shared/services'
import { createQueryClient, bindQueryRecovery } from '../shared/query/client'
import { createAppI18n, persistLocale, type Locale } from '../shared/i18n'
import { appearanceKey, createAppearance } from '../shared/ui/appearance'
import * as catalog from './catalog'

export function createApplication(options: { history?: RouterHistory; fetcher?: typeof fetch; locale?: Locale } = {}) {
  const app = createApp(Application)
  const router = createAppRouter(options.history)
  const session = createSession(options.fetcher)
  const queryClient = createQueryClient()
  const i18n = createAppI18n(options.locale, catalog)
  const appearance = createAppearance()
  const unregister = session.registerCleanup(() => { void queryClient.cancelQueries(); queryClient.clear() })
  const unbindRecovery = bindQueryRecovery(queryClient, () => session.canRead.value)
  const stopLocale = watch(i18n.global.locale, persistLocale, { immediate: true })
  app.use(router).use(i18n).use(VueQueryPlugin, { queryClient })
  app.provide(servicesKey, { api: session.api, session, queryClient }).provide(appearanceKey, appearance)
  app.onUnmount(() => { unbindRecovery(); stopLocale(); session.dispose(); unregister(); queryClient.clear(); appearance.dispose() })
  return { app, router, session, queryClient, i18n, appearance }
}
