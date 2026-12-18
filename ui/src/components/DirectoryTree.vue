<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, reactive, shallowReactive, watch } from 'vue'
import { ChevronRight, Folder, FolderOpen, LoaderCircle } from '@lucide/vue'
import { cacheDirectory, listDirectory } from '../directories'
import { virtualRows } from '../virtualRows'
import { basename, dirname } from '../bridge'
import { db, fail } from '../state'
import type { Entry } from '../types'

const props = defineProps<{
  session: string
  path: string
  entries: Entry[]
  searching: boolean
  loading: boolean
  state: { path: string; scroll: number; branches: Map<string, string[]> }
}>()
const emit = defineEmits<{ open: [path: string] }>()
const rowHeight = 27
let disposed = false
onBeforeUnmount(() => {
  disposed = true
  // Retain only expanded branches needed to reconstruct the visible tree.
  const state = props.state
  if (!tree.value?.clientHeight || props.loading) return
  state.scroll = tree.value.scrollTop
  state.path = props.path
  state.branches.clear()
  for (const [path, list] of children) {
    if (expanded.has(path) && path !== props.path) state.branches.set(path, list)
  }
})
const expanded = reactive(new Set(props.state.branches.keys()))
const pending = reactive(new Set<string>())
const children = shallowReactive(new Map(props.state.branches))
props.state.branches.clear()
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
  const folders: string[] = []
  for (const v of entries) {
    if (v.dir && !v.link) folders.push(v.path)
    if (folders.length === 3000) break
  }
  cacheDirectory(children, path, folders, (list) => list.length, 64)
  for (const p of expanded) {
    if (!children.has(p) && !parents.value.has(p)) expanded.delete(p)
  }
}
const nodes = computed(() => {
  const result: { path: string; level: number; open: boolean; canOpen: boolean }[] = []
  function add(path: string, level: number) {
    if (level > 128 || result.length >= 3000) return
    const list = children.get(path)
    const active = parents.value.get(path)
    const open = expanded.has(path) && (!!active || !!list)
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
const { viewport: tree, window: page } = virtualRows(nodes, rowHeight)
watch(
  [() => props.path, () => props.entries, () => props.searching, () => props.loading],
  async () => {
    if (props.loading || props.searching || !props.path.startsWith('/')) return
    cache(props.path, props.entries)
    for (const p of parents.value.keys()) expanded.add(p)
    expanded.add(props.path)
    await nextTick()
    const el = tree.value
    if (!el?.clientHeight || props.loading) return
    if (props.state.path === props.path) {
      el.scrollTop = props.state.scroll
      props.state.path = ''
      return
    }
    const index = nodes.value.findIndex((n) => n.path === props.path)
    if (index < 0) return
    const top = index * rowHeight + 4
    if (top < el.scrollTop) el.scrollTop = top
    else if (top + rowHeight > el.scrollTop + el.clientHeight)
      el.scrollTop = top + rowHeight - el.clientHeight
  },
  { immediate: true },
)
async function toggle(path: string) {
  if (expanded.delete(path) || pending.has(path)) return
  pending.add(path)
  try {
    const result = await listDirectory(props.session, path)
    if (disposed) return
    cache(path, result.entries)
    expanded.add(path)
  } catch (e) {
    if (!disposed) fail(e)
  } finally {
    pending.delete(path)
  }
}
</script>
<template>
  <div ref="tree" class="directory-tree scroll">
    <div :style="{ minHeight: page.total, paddingTop: page.before }">
      <div
        v-for="n in page.rows"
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
    </div>
    <div class="muted" v-if="nodes.length >= 3000">目录树仅显示前 3000 项</div>
  </div>
</template>
