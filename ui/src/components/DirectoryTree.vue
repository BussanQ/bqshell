<script setup lang="ts">
import { computed, nextTick, reactive, ref, shallowReactive, watch } from 'vue'
import { ChevronRight, Folder, FolderOpen, LoaderCircle } from '@lucide/vue'
import { api, basename, dirname } from '../bridge'
import { db, fail } from '../state'
import type { Entry } from '../types'

const props = defineProps<{ session: string; path: string; entries: Entry[]; searching: boolean }>()
const emit = defineEmits<{ open: [path: string] }>()
const tree = ref<HTMLElement>()
const expanded = reactive(new Set<string>())
const pending = reactive(new Set<string>())
const children = shallowReactive(new Map<string, string[]>())
const parents = computed(() => {
  const result = new Map<string, string>()
  let path = props.path
  while (path.startsWith('/') && path !== '/' && result.size < 128) {
    const parent = dirname(path)
    result.set(parent, path)
    path = parent
  }
  return result
})
function cache(path: string, entries: Entry[]) {
  children.delete(path)
  // Only folder names are retained. Ancestors never require implicit reads.
  children.set(
    path,
    entries.filter((v) => v.dir && !v.link).map((v) => v.path),
  )
  if (children.size > 64) children.delete(children.keys().next().value!)
}
watch(
  [() => props.path, () => props.entries, () => props.searching],
  () => {
    if (props.searching || !props.path.startsWith('/')) return
    cache(props.path, props.entries)
    for (const p of parents.value.keys()) expanded.add(p)
    expanded.add(props.path)
    nextTick(() =>
      tree.value?.querySelector('.current')?.scrollIntoView({ block: 'nearest', inline: 'nearest' }),
    )
  },
  { immediate: true },
)
const nodes = computed(() => {
  const result: { path: string; level: number; open: boolean; canOpen: boolean }[] = []
  function add(path: string, level: number) {
    if (level > 128 || result.length >= 3000) return
    const list = children.get(path)
    const active = parents.value.get(path)
    const open = expanded.has(path)
    result.push({ path, level, open, canOpen: !!active || !list || list.length > 0 })
    if (!open) return
    if (active && !list?.includes(active)) add(active, level + 1)
    for (const item of list || []) {
      if (item === path || (!db.settings.showHidden && basename(item).startsWith('.') && item !== active))
        continue
      if (result.length >= 3000) break
      add(item, level + 1)
    }
  }
  add('/', 0)
  return result
})
async function toggle(path: string) {
  if (expanded.delete(path) || pending.has(path)) return
  pending.add(path)
  try {
    const result = await api<{ entries: Entry[] }>('file.list', { session: props.session, path })
    cache(path, result.entries)
    expanded.add(path)
  } catch (e) {
    fail(e)
  } finally {
    pending.delete(path)
  }
}
</script>
<template>
  <div ref="tree" class="directory-tree scroll">
    <div
      v-for="n in nodes"
      :key="n.path"
      class="tree-node"
      :class="{ current: n.path === path }"
      :style="{ paddingLeft: Math.min(74, n.level * 13) + 3 + 'px' }"
    >
      <button class="icon" :disabled="!n.canOpen" :title="n.open ? '收起' : '展开'" @click="toggle(n.path)">
        <LoaderCircle class="spin" v-if="pending.has(n.path)" /><ChevronRight
          v-else-if="n.canOpen"
          :style="{ transform: n.open ? 'rotate(90deg)' : '' }"
        />
      </button>
      <button class="text-btn grow" :title="n.path" @click="emit('open', n.path)">
        <FolderOpen v-if="n.open" /><Folder v-else /><span class="ellipsis">{{ basename(n.path) }}</span>
      </button>
    </div>
    <div class="muted" v-if="nodes.length >= 3000">目录树仅显示前 3000 项</div>
  </div>
</template>
