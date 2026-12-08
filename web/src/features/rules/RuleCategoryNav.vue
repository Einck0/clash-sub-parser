<script setup lang="ts">
import { computed } from 'vue'
import { FolderIcon, Squares2X2Icon } from '@heroicons/vue/24/outline'
import type { RuleCategory } from './rulesTypes'
import { uiText } from '../../locales/redesign'

const props = defineProps<{
  categories: RuleCategory[]
  selectedCategoryId: string | null
  categoryCounts: Map<string, number>
  totalCount: number
}>()

const emit = defineEmits<{
  'update:selectedCategoryId': [id: string | null]
}>()

const isAllSelected = computed(() => {
  return !props.selectedCategoryId || props.selectedCategoryId === 'all'
})

function selectCategory(id: string | null) {
  emit('update:selectedCategoryId', id)
}

function onMobileSelectChange(event: Event) {
  const target = event.target as HTMLSelectElement
  const val = target.value
  emit('update:selectedCategoryId', val === 'all' ? null : val)
}
</script>

<template>
  <div>
    <!-- Mobile Category Select Dropdown -->
    <div class="block md:hidden">
      <label for="rules-mobile-category-select" class="sr-only">{{ uiText('选择分类', 'Select Category') }}</label>
      <div class="relative">
        <select
          id="rules-mobile-category-select"
          class="select select-sm border border-[var(--csp-border-strong)] w-full font-medium bg-[var(--csp-surface)] pr-8"
          :value="selectedCategoryId || 'all'"
          @change="onMobileSelectChange"
        >
          <option value="all">
            {{ uiText('全部规则', 'All Rules') }} ({{ totalCount }})
          </option>
          <option
            v-for="cat in categories"
            :key="cat.id"
            :value="cat.id"
          >
            {{ cat.name }} ({{ categoryCounts.get(cat.id) || 0 }})
          </option>
        </select>
      </div>
    </div>

    <!-- Desktop Sidebar Navigation -->
    <div class="hidden md:block">
      <div class="csp-data-surface overflow-hidden">
        <div class="px-3 py-2 border-b border-[var(--csp-border)] bg-[var(--csp-surface-muted)]">
          <div class="flex items-center justify-between">
            <span class="text-[11px] font-semibold uppercase tracking-[0.06em] text-[var(--csp-text-muted)]">
              {{ uiText('规则分类', 'Categories') }}
            </span>
            <span class="font-mono text-[11px] tabular-nums text-[var(--csp-text-subtle)]">
              {{ categories.length }}
            </span>
          </div>
        </div>

        <nav class="p-1.5 space-y-0.5 max-h-[calc(100vh-14rem)] overflow-y-auto overscroll-contain">
          <!-- All Categories Option -->
          <button
            type="button"
            class="w-full flex items-center justify-between gap-2 px-2.5 py-1.5 rounded-md text-[12.5px] font-medium transition-colors text-left"
            :class="isAllSelected ? 'bg-[var(--csp-surface-active)] text-base-content font-semibold ring-1 ring-inset ring-primary/25' : 'hover:bg-[var(--csp-row-hover)] text-base-content/80'"
            @click="selectCategory(null)"
          >
            <div class="flex items-center gap-2 min-w-0">
              <Squares2X2Icon class="w-3.5 h-3.5 shrink-0" :class="isAllSelected ? 'text-primary' : 'text-[var(--csp-text-muted)]'" />
              <span class="truncate">{{ uiText('全部规则', 'All Rules') }}</span>
            </div>
            <span
              class="font-mono text-[11px] tabular-nums px-1.5 py-px rounded shrink-0"
              :class="isAllSelected ? 'bg-primary/15 text-primary' : 'text-[var(--csp-text-subtle)]'"
            >
              {{ totalCount }}
            </span>
          </button>

          <!-- Individual Category Items -->
          <button
            v-for="cat in categories"
            :key="cat.id"
            type="button"
            class="w-full flex items-center justify-between gap-2 px-2.5 py-1.5 rounded-md text-[12.5px] font-medium transition-colors text-left group"
            :class="selectedCategoryId === cat.id ? 'bg-[var(--csp-surface-active)] text-base-content font-semibold ring-1 ring-inset ring-primary/25' : 'hover:bg-[var(--csp-row-hover)] text-base-content/80'"
            @click="selectCategory(cat.id)"
          >
            <div class="flex items-center gap-2 min-w-0">
              <FolderIcon
                class="w-3.5 h-3.5 shrink-0"
                :class="selectedCategoryId === cat.id ? 'text-primary' : 'text-[var(--csp-text-muted)] group-hover:text-base-content'"
              />
              <span class="truncate">{{ cat.name }}</span>
            </div>
            <div class="flex items-center gap-1.5 shrink-0">
              <span
                class="text-[10px] font-mono tabular-nums"
                :class="selectedCategoryId === cat.id ? 'text-base-content/65' : 'text-[var(--csp-text-subtle)]'"
              >
                #{{ cat.sort_order }}
              </span>
              <span
                class="font-mono text-[11px] tabular-nums px-1.5 py-px rounded"
                :class="selectedCategoryId === cat.id ? 'bg-primary/15 text-primary' : 'text-[var(--csp-text-subtle)]'"
              >
                {{ categoryCounts.get(cat.id) || 0 }}
              </span>
            </div>
          </button>
        </nav>
      </div>
    </div>
  </div>
</template>
