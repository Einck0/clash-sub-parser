<script setup lang="ts">
import { computed, ref } from 'vue'
import { ChevronUpIcon, ChevronDownIcon, PencilSquareIcon, TrashIcon } from '@heroicons/vue/24/outline'
import ModalDialog from '../../ui/ModalDialog.vue'
import ConfirmModal from '../../ui/ConfirmModal.vue'
import { type RuleCategory, type CreateCategoryPayload, type UpdateCategoryPayload } from './rulesTypes'
import { useUnsavedChanges } from '../../composables/useUnsavedChanges'
import { uiText } from '../../locales/redesign'
import { t } from '../../locales'

const props = defineProps<{
  modelValue: boolean; categories: RuleCategory[]; saving: boolean; blocked?: boolean; error?: string
}>()
const emit = defineEmits<{
  'update:modelValue': [open: boolean]
  retry: []
  'create-category': [payload: CreateCategoryPayload]
  'update-category': [id: string, payload: UpdateCategoryPayload]
  'delete-category': [category: RuleCategory]
  'move-category': [id: string, direction: 'up' | 'down']
}>()
const name = ref('')
const weight = ref<number | ''>(100)
const initialWeight = ref(100)
const editing = ref<RuleCategory | null>(null)
const editedName = ref('')
const editedWeight = ref<number | ''>(0)
const deleting = ref<RuleCategory | null>(null)
const dirty = computed(() => props.modelValue && (name.value !== '' || weight.value !== initialWeight.value ||
  !!editing.value && (editedName.value !== editing.value.name || editedWeight.value !== editing.value.sort_order)))
const editDirty = computed(() => !!editing.value && (editedName.value !== editing.value.name || editedWeight.value !== editing.value.sort_order))
const { confirmDiscard } = useUnsavedChanges(dirty, () => uiText('放弃未保存的分类修改？', 'Discard unsaved category changes?'))
function validWeight(value: number | '') { return typeof value === 'number' && Number.isInteger(value) }
function create() {
  if (props.saving || props.blocked || !name.value.trim() || !validWeight(weight.value)) return
  emit('create-category', { name: name.value.trim(), sort_order: Number(weight.value) })
}
function createSucceeded() {
  name.value = ''
  initialWeight.value = (props.categories.at(-1)?.sort_order ?? 100) + 10
  weight.value = initialWeight.value
}
function updateSucceeded() { editing.value = null }
function deleteSucceeded() { deleting.value = null }
function edit(category: RuleCategory) {
  if (props.saving || props.blocked || !discardEdit()) return
  editing.value = category
  editedName.value = category.name
  editedWeight.value = category.sort_order
}
function discardEdit() {
  if (props.saving) return false
  if (editDirty.value && !window.confirm(uiText('放弃此分类的未保存修改？', 'Discard changes to this category?'))) return false
  updateSucceeded()
  return true
}
function saveEdit() {
  if (!editing.value || props.saving || props.blocked || !editedName.value.trim() || !validWeight(editedWeight.value)) return
  emit('update-category', editing.value.id, { name: editedName.value.trim(), sort_order: Number(editedWeight.value) })
}
function close() {
  if (props.saving || !confirmDiscard()) return
  createSucceeded()
  updateSucceeded()
  emit('update:modelValue', false)
}
defineExpose({ createSucceeded, updateSucceeded, deleteSucceeded })
</script>

<template>
  <ModalDialog :model-value="modelValue" :title="t('rules.categoryModalTitle')" @update:model-value="close">
    <p class="text-[13px] text-[var(--csp-text-muted)] mb-4">{{ uiText('按权重从小到大执行；分类内保留规则顺序。', 'Lower weights run first; rules keep their order within a category.') }}</p>
    <div v-if="error" role="alert" class="flex flex-wrap gap-2 items-center mb-4 text-error text-sm [overflow-wrap:anywhere]">
      <span class="min-w-0 flex-1 basis-40">{{ error }}</span>
      <button v-if="blocked" type="button" class="btn btn-sm csp-btn-subtle" :disabled="saving" @click="emit('retry')">{{ t('common.retry') }}</button>
    </div>
    <fieldset :disabled="saving || blocked" class="min-w-0 space-y-5">
      <form class="flex flex-wrap items-end gap-2" @submit.prevent="create">
        <div class="flex-1 basis-40 min-w-0">
          <label for="new-category-name" class="block text-xs mb-1">{{ t('rules.categoryName') }}</label>
          <input id="new-category-name" v-model="name" class="input input-sm w-full" :placeholder="t('rules.categoryNamePlaceholder')" required />
        </div>
        <div class="w-24">
          <label for="new-category-sort-order" class="block text-xs mb-1">{{ t('rules.categoryWeight') }}</label>
          <input id="new-category-sort-order" v-model.number="weight" type="number" step="1" class="input input-sm w-full" required />
        </div>
        <button type="submit" class="btn btn-primary btn-sm" :disabled="!name.trim() || !validWeight(weight)">{{ t('common.save') }}</button>
      </form>
      <div class="divide-y divide-[var(--csp-border)] min-w-0">
        <section v-for="(category, index) in categories" :key="category.id" class="py-3 space-y-3">
          <div class="flex flex-wrap items-center gap-2 min-w-0 text-[13px]">
            <span class="text-xs tabular-nums text-[var(--csp-text-muted)]">{{ category.sort_order }}</span>
            <span class="min-w-0 flex-1 basis-28 [overflow-wrap:anywhere]">{{ category.name }}</span>
            <div class="flex gap-1 ml-auto">
              <button type="button" class="btn btn-sm btn-square btn-ghost" :disabled="index === 0 || !!editing" :title="t('rules.moveUp')" :aria-label="t('rules.moveUp')" @click="emit('move-category', category.id, 'up')"><ChevronUpIcon class="size-4" /></button>
              <button type="button" class="btn btn-sm btn-square btn-ghost" :disabled="index === categories.length - 1 || !!editing" :title="t('rules.moveDown')" :aria-label="t('rules.moveDown')" @click="emit('move-category', category.id, 'down')"><ChevronDownIcon class="size-4" /></button>
              <button type="button" class="btn btn-sm btn-square btn-ghost" :title="t('common.edit')" :aria-label="t('common.edit')" data-testid="category-edit" @click="edit(category)"><PencilSquareIcon class="size-4" /></button>
              <button type="button" class="btn btn-sm btn-square btn-ghost text-error" :disabled="!!editing" :title="t('common.delete')" :aria-label="t('common.delete')" @click="deleting = category"><TrashIcon class="size-4" /></button>
            </div>
          </div>
          <form v-if="editing?.id === category.id" class="p-3 bg-[var(--csp-surface-muted)] rounded-lg space-y-3" @submit.prevent="saveEdit">
            <label class="block text-xs">{{ t('rules.categoryName') }}<input v-model="editedName" class="input input-sm mt-1 w-full" data-testid="category-edit-name" required /></label>
            <label class="block text-xs">{{ t('rules.categoryWeight') }}<input v-model.number="editedWeight" type="number" step="1" class="input input-sm mt-1 w-full" required /></label>
            <div class="flex justify-end gap-2">
              <button type="button" class="btn btn-sm btn-ghost" @click="discardEdit">{{ t('common.cancel') }}</button>
              <button type="submit" class="btn btn-sm btn-primary" data-testid="category-edit-save" :disabled="!editedName.trim() || !validWeight(editedWeight)">{{ t('common.save') }}</button>
            </div>
          </form>
        </section>
      </div>
    </fieldset>
    <template #footer>
      <button type="button" class="btn btn-sm csp-btn-subtle" :disabled="saving" @click="close">{{ t('common.close') }}</button>
    </template>
  </ModalDialog>
  <ConfirmModal :model-value="!!deleting" :title="t('rules.deleteCategoryConfirmTitle')"
    :message="(deleting?.name || '') + ' · ' + t('rules.deleteCategoryConfirmDesc')" :loading="saving" tone="danger"
    @confirm="!blocked && deleting && emit('delete-category', deleting)" @cancel="deleting = null">
    <p v-if="error" role="alert" class="text-sm text-error [overflow-wrap:anywhere]">{{ error }}</p>
  </ConfirmModal>
</template>
