import { createRouter, createWebHistory, type RouterHistory } from 'vue-router'
import { routes } from './navigation'
export function createAppRouter(history: RouterHistory = createWebHistory()) {
  return createRouter({ history, routes, scrollBehavior(to, from, saved) {
    if (saved) return saved
    if (to.path !== from.path) return { top: 0 }
    return false
  } })
}
