import { watch } from 'vue'
import { session } from '../auth/session'

// Ephemeral navigation context only. Expressions and search text never enter URLs or storage.
function fresh() { return {search:'',category:'',collapsed:[] as string[],feedback:'',changed:''} }
export const ruleNavigation = fresh()
watch(() => session.generation, () => Object.assign(ruleNavigation,fresh()), {flush:'sync'})
