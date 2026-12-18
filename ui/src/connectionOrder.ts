import { computed, ref, shallowRef } from 'vue'
import { db, profiles, saveLater } from './state'
import type { Profile } from './types'

// Expansion is shared for this app session. Only manual ordering survives a restart.
export const expanded = ref(new Set<string>())
const collator = new Intl.Collator('zh-CN')
export const orderedProfiles = computed(() =>
  db.settings.manualProfileOrder
    ? db.profiles
    : [...db.profiles].sort((a, b) => +b.favorite - +a.favorite || collator.compare(a.name, b.name)),
)

export function parentFolder(path: string) {
  return path.substring(0, path.lastIndexOf('/'))
}

const paths = computed(() => new Set([...db.folders, ...profiles.value.map((p) => p.folder).filter(Boolean)]))
function visibleParent(path: string) {
  let parent = parentFolder(path)
  // Imported paths may omit an intermediate group.
  while (parent && !paths.value.has(parent)) parent = parentFolder(parent)
  return parent
}
export const folderChildren = computed(() => {
  const children = new Map<string, string[]>()
  for (const path of paths.value) {
    if (!path) continue
    const parent = visibleParent(path)
    const siblings = children.get(parent)
    if (siblings) siblings.push(path)
    else children.set(parent, [path])
  }
  if (!db.settings.manualFolderOrder) {
    for (const siblings of children.values()) siblings.sort(collator.compare)
  }
  return children
})

function flatten(children: Map<string, string[]>) {
  const paths: string[] = []
  function append(parent: string) {
    for (const path of children.get(parent) || []) {
      paths.push(path)
      append(path)
    }
  }
  append('')
  return paths
}
export const folders = computed(() => flatten(folderChildren.value))

function moved<T>(items: T[], from: T, to: T, after: boolean) {
  const start = items.indexOf(from)
  const end = items.indexOf(to)
  if (start < 0 || end < 0 || start === end) return
  const insert = end + Number(after) - Number(start < end)
  if (start === insert) return
  const result = items.slice()
  result.splice(start, 1)
  result.splice(insert, 0, from)
  return result
}

const dragType = 'application/x-bqshell-row'
function dragRows<T>(canMove: (from: T, to: T) => boolean, move: (from: T, to: T, after: boolean) => void) {
  let source: T | undefined
  const target = shallowRef<T>()
  const after = ref(false)
  function reset() {
    source = undefined
    target.value = undefined
  }
  function mark(event: DragEvent, row: T) {
    if (source === undefined || source === row || !canMove(source, row)) return
    event.preventDefault()
    if (event.dataTransfer) event.dataTransfer.dropEffect = 'move'
    const rect = (event.currentTarget as HTMLElement).getBoundingClientRect()
    after.value = event.clientY >= rect.top + rect.height / 2
    target.value = row
  }
  return (row: T) => ({
    draggable: true,
    'data-drop': target.value === row ? (after.value ? 'after' : 'before') : undefined,
    onDragstart(event: DragEvent) {
      if (!event.dataTransfer) return
      source = row
      event.dataTransfer.effectAllowed = 'move'
      event.dataTransfer.setData(dragType, 'move')
    },
    // WebKit may receive a quick release before the first dragover on this row.
    onDragenter: (event: DragEvent) => mark(event, row),
    onDragover: (event: DragEvent) => mark(event, row),
    onDragleave(event: DragEvent) {
      if ((event.currentTarget as HTMLElement).contains(event.relatedTarget as Node | null)) return
      if (target.value === row) target.value = undefined
    },
    onDrop(event: DragEvent) {
      if (source === undefined || target.value !== row || !canMove(source, row)) return
      event.preventDefault()
      if (event.dataTransfer?.getData(dragType) === 'move') move(source, row, after.value)
      reset()
    },
    onDragend: reset,
  })
}

export function useConnectionOrder(compact: boolean) {
  const dragProfile = dragRows<Profile>(
    (from, to) => !compact || from.folder === to.folder,
    (from, to, after) => {
      // Move within the complete list so filtering and virtualization never discard hidden rows.
      const next = moved(orderedProfiles.value, from, to, after)
      if (!next) return
      db.profiles = next
      db.settings.manualProfileOrder = true
      saveLater()
    },
  )
  const dragFolder = dragRows<string>(
    (from, to) => visibleParent(from) === visibleParent(to),
    (from, to, after) => {
      const children = new Map(folderChildren.value)
      const parent = visibleParent(from)
      const next = moved(children.get(parent) || [], from, to, after)
      if (!next) return
      children.set(parent, next)
      db.folders = flatten(children)
      db.settings.manualFolderOrder = true
      saveLater()
    },
  )
  return { dragFolder, dragProfile }
}
