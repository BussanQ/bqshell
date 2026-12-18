<script setup lang="ts">
import {
  computed,
  nextTick,
  onMounted,
  onUnmounted,
  reactive,
  ref,
  shallowRef,
  watch,
  watchEffect,
} from 'vue'
import { FolderTree, History } from '@lucide/vue'
import { listDirectory } from '../directories'
import DirectoryTree from './DirectoryTree.vue'
import {
  ArrowLeft,
  ArrowRight,
  ArrowUp,
  ArrowUpDown,
  Bookmark,
  Download,
  Ellipsis,
  File,
  FileImage,
  FilePlus2,
  FileText,
  Folder,
  FolderPlus,
  HardDrive,
  Home,
  Link2,
  LoaderCircle,
  RefreshCw,
  Search,
  Server,
  Upload,
  X,
} from '@lucide/vue'
import {
  api,
  basename,
  bytes,
  copy,
  date,
  dirname,
  join,
  on,
  pick,
  reveal,
  shellQuote,
  validName,
} from '../bridge'
import { ask, confirm, db, enqueue, events, fail, info, menu, profiles, saveLater, toast, ui } from '../state'
import type { Entry, Tab } from '../types'
import Modal from './Modal.vue'
const props = defineProps<{ tab: Tab; local: boolean; dual: boolean; visible: boolean }>()
const t = props.tab
const owner = t.session
const session = computed(() => (props.local ? 'local' : owner))
const cwd = computed({
  get: () => (props.local ? t.localPath : t.remotePath),
  set: (v) => {
    if (props.local) t.localPath = v
    else t.remotePath = v
  },
})
const other = computed(() => (props.local ? t.remotePath : t.localPath))
const root = ref<HTMLElement>()
const entries = shallowRef<Entry[]>([]),
  selection = ref<string[]>([]),
  location = ref(''),
  busy = ref(false),
  error = ref(''),
  filter = ref(''),
  search = ref(false)
const tree = ref(true),
  listView = ref<HTMLElement>(),
  scrollTop = ref(0),
  viewHeight = ref(0)
const treeState = { path: '', scroll: 0, branches: new Map<string, string[]>() }
const collator = new Intl.Collator('zh-CN', { numeric: true })

const history = reactive<string[]>([]),
  index = ref(-1)
const sort = ref<'name' | 'modified' | 'size' | 'mode'>('name'),
  desc = ref(false)
const attrs = ref<Entry>(),
  permissions = ref(''),
  results = ref(''),
  anchor = ref(-1)
const favorite = computed(() =>
  props.local
    ? db.localBookmarks
    : profiles.value.find((p) => p.id === t.profile.id)?.bookmarks || t.profile.bookmarks,
)
// Eagerly drop the sorted array when the pane is hidden. A lazy computed
// would keep its last value until the template reads it again.
const visible = shallowRef<Entry[]>([])
watchEffect(() => {
  const pattern = filter.value.toLowerCase()
  const hidden = db.settings.showHidden
  const list = entries.value.filter(
    (f) =>
      (hidden || !f.name.startsWith('.')) &&
      (results.value || !pattern || f.name.toLowerCase().includes(pattern)),
  )
  const k = sort.value
  const direction = desc.value ? -1 : 1
  visible.value = list.sort(
    (a, b) => +b.dir - +a.dir || direction * (k === 'name' ? collator.compare(a.name, b.name) : a[k] - b[k]),
  )
})
const selectionSet = computed(() => new Set(selection.value))
const selected = computed(() => {
  const paths = selectionSet.value
  return paths.size ? visible.value.filter((x) => paths.has(x.path)) : []
})
const rowHeight = 26
const overscan = 4
const start = computed(() =>
  Math.min(visible.value.length, Math.max(0, Math.floor(scrollTop.value / rowHeight) - overscan)),
)
const end = computed(() =>
  Math.min(visible.value.length, start.value + Math.ceil(viewHeight.value / rowHeight) + 2 * overscan + 2),
)
const windowRows = computed(() => visible.value.slice(start.value, end.value))
function top() {
  if (listView.value) listView.value.scrollTop = 0
  scrollTop.value = 0
}
watch([filter, sort, desc], () => {
  top()
  clearSelect()
})
const hasRemote = computed(() => t.profile.protocol !== 'local')
let request = 0,
  loaded = '',
  disposed = false,
  unlisten: () => void
function glyph(f: Entry) {
  return f.link
    ? Link2
    : f.dir
      ? Folder
      : /\.(png|jpe?g|gif|bmp|webp)$/i.test(f.name)
        ? FileImage
        : f.name.includes('.')
          ? FileText
          : File
}
function mode(f: Entry) {
  return f.mode.toString(8).padStart(3, '0')
}
function heading(key: typeof sort.value) {
  desc.value = sort.value === key ? !desc.value : false
  sort.value = key
}
function clearSelect() {
  selection.value = []
  anchor.value = -1
}
function current(id: number) {
  return !disposed && request === id && props.visible && owner === t.session
}
async function load(path = cwd.value, position = -1, restore = false) {
  if (!current(request) || !session.value || t.status !== 'online') return
  const id = ++request
  busy.value = true
  error.value = ''
  try {
    const r = await listDirectory(session.value, path)
    if (!current(id)) return
    const changed = loaded !== r.path
    loaded = r.path
    cwd.value = r.path
    location.value = r.path
    if (position !== -1) index.value = position
    else if (history[index.value] !== r.path) {
      history.splice(index.value + 1)
      history.push(r.path)
      if (history.length > 100) history.shift()
      index.value = history.length - 1
    }
    entries.value = r.entries
    if (restore && !changed && !results.value) {
      if (selection.value.length) {
        const paths = new Set(r.entries.map((f) => f.path))
        selection.value = selection.value.filter((path) => paths.has(path))
      }
      await restoreScroll(id)
      return
    }
    clearSelect()
    if (results.value || changed) {
      filter.value = ''
      top()
    }
    results.value = ''
  } catch (e) {
    if (current(id)) error.value = (e as Error).message
  } finally {
    if (current(id)) busy.value = false
  }
}
function jump(n: number) {
  const i = index.value + n
  if (i >= 0 && i < history.length) void load(history[i], i)
}
function showHistory(e: MouseEvent) {
  const recent = [...new Set([...history].reverse())]
  menu(
    e,
    recent.length
      ? recent.map((v) => ({ name: v, run: () => load(v) }))
      : [{ name: '暂无访问记录', disabled: true, run: () => {} }],
  )
}
function searchToggle() {
  search.value = !search.value
  if (!search.value) {
    filter.value = ''
    if (results.value) void load()
  }
}
async function deepSearch() {
  if (!current(request)) return
  if (!filter.value.trim()) {
    void load()
    return
  }
  const id = ++request
  busy.value = true
  error.value = ''
  try {
    const list = await api<Entry[]>('file.search', {
      session: session.value,
      path: cwd.value,
      text: filter.value,
    })
    if (!current(id)) return
    entries.value = list || []
    results.value = filter.value
    clearSelect()
    top()
    if (entries.value.length === 2000) toast('仅显示前 2000 项')
  } catch (e) {
    if (current(id)) error.value = (e as Error).message
  } finally {
    if (current(id)) busy.value = false
  }
}
function mark(e: MouseEvent, f: Entry, i: number) {
  if (e.shiftKey && anchor.value !== -1) {
    selection.value = visible.value
      .slice(Math.min(anchor.value, i), Math.max(anchor.value, i) + 1)
      .map((x) => x.path)
  } else if (e.metaKey || e.ctrlKey) {
    selection.value = selection.value.includes(f.path)
      ? selection.value.filter((x) => x !== f.path)
      : [...selection.value, f.path]
    anchor.value = i
  } else {
    selection.value = [f.path]
    anchor.value = i
  }
}
async function open(f: Entry) {
  if (f.dir) {
    void load(f.path)
    return
  }
  if (f.link) {
    const r = await api<Entry>('file.stat', { session: session.value, path: f.path })
    if (!r.target) {
      toast('无法读取链接目标')
      return
    }
    const target = r.target.startsWith('/') ? r.target : join(dirname(f.path), r.target)
    const dest = await api<Entry>('file.stat', { session: session.value, path: target })
    if (dest.link) return toast('请直接打开链接的最终目标')
    return open(dest)
  }
  if (f.special) return toast('不支持打开特殊文件')
  const target = { path: f.path, session: session.value, tabId: t.id }
  if (glyph(f) === FileImage) ui.preview = target
  else ui.editor = target
}
async function create(dir: boolean) {
  const name = await ask(dir ? '新建文件夹' : '新建文件', cwd.value, '', '创建')
  if (name === null) return
  if (!validName(name)) return fail('请输入有效的文件名')
  const path = join(cwd.value, name)
  await api(dir ? 'file.mkdir' : 'file.create', { session: session.value, path })
  await load()
  if (!dir) ui.editor = { path, session: session.value, tabId: t.id }
}
async function rename(f: Entry) {
  const name = await ask('重命名', dirname(f.path), f.name)
  if (name === null || name === f.name) return
  if (!validName(name)) return fail('请输入有效的文件名')
  await api('file.rename', { session: session.value, path: f.path, to: join(dirname(f.path), name) })
  await load()
}
async function remove() {
  const files = [...selected.value],
    sid = session.value
  if (
    !files.length ||
    !(await confirm(
      '永久删除 ' + files.length + ' 项？',
      (props.local ? '本机' : t.title) +
        '\n' +
        files
          .slice(0, 8)
          .map((f) => f.path)
          .join('\n') +
        '\n\n包含的子目录和文件将一并删除，无法恢复。',
      '永久删除',
      true,
    ))
  )
    return
  try {
    for (const f of files) await api('file.remove', { session: sid, path: f.path, flag: f.dir && !f.link })
  } finally {
    void load()
  }
}
async function details(f: Entry) {
  attrs.value = await api<Entry>('file.stat', { session: session.value, path: f.path })
  permissions.value = mode(attrs.value)
}
async function chmod() {
  if (!attrs.value || !/^0?[0-7]{3}$/.test(permissions.value)) return fail('请输入 000 至 777 的八进制权限')
  await api('file.chmod', {
    session: session.value,
    path: attrs.value.path,
    mode: parseInt(permissions.value, 8),
  })
  attrs.value = undefined
  void load()
}
async function pushFiles(paths: string[], destDir: string, source: string, destination: string) {
  if (!paths.length || !destDir || !destination) return
  for (const p of paths) await enqueue(p, join(destDir, basename(p)), source, destination)
  toast(paths.length + ' 个任务已加入传输队列')
}
async function transfer(alwaysAsk = false) {
  const paths = selected.value.map((f) => f.path)
  if (!paths.length) return
  let dir = other.value
  if (!hasRemote.value || (!props.local && (alwaysAsk || !props.dual))) {
    const [chosen] = await pick({
      directory: true,
      title: hasRemote.value ? '下载到本机' : '复制到…',
      path: db.settings.download || info.home + '/Downloads',
    })
    if (!chosen) return
    dir = chosen
  }
  await pushFiles(paths, dir, session.value, props.local && hasRemote.value ? t.session : 'local')
}
async function upload() {
  const list = await pick({ multiple: true, files: true, directory: true, title: '上传文件或文件夹' })
  await pushFiles(list, cwd.value, 'local', session.value)
}
async function saveCopy(f: Entry) {
  const name = await ask('创建副本', dirname(f.path), f.name + '.copy')
  if (name === null) return
  if (!validName(name)) return fail('请输入有效的文件名')
  await enqueue(f.path, join(dirname(f.path), name), session.value, session.value)
}
function bookmarks(e: MouseEvent) {
  const items = favorite.value
  menu(e, [
    {
      name: items.includes(cwd.value) ? '取消收藏当前目录' : '收藏当前目录',
      run: () => {
        const i = items.indexOf(cwd.value)
        if (i >= 0) items.splice(i, 1)
        else items.push(cwd.value)
        saveLater()
      },
    },
    null,
    ...items.map((v) => ({ name: v, run: () => load(v) })),
  ])
}
async function togglePacked() {
  if (
    !t.packed &&
    !(await confirm(
      '为本次连接开启打包传输？',
      '上传和下载将通过 SSH 执行 tar 和 gzip，完成后在目标目录自动解包。需要远端支持这两个工具，目标必须为新路径。遇到链接、同名文件或不支持的服务器时，可切换到普通传输。打包任务不支持断点续传。',
      '开启',
    ))
  )
    return
  t.packed = !t.packed
}
function fillPaths(paths: string[]) {
  if (paths.some((path) => /[\x00-\x1f\x7f]/.test(path))) return fail('路径包含控制字符，请手动处理')
  events.dispatchEvent(
    new CustomEvent('fill', { detail: { id: t.id, text: paths.map(shellQuote).join(' '), insert: true } }),
  )
}
function actions(e: MouseEvent, f?: Entry) {
  if (f && !selection.value.includes(f.path)) selection.value = [f.path]
  const n = selected.value.length
  const sameShell = props.local ? t.profile.protocol === 'local' : t.profile.protocol === 'ssh'
  menu(e, [
    ...(f
      ? [
          { name: f.dir ? '进入目录' : '打开', run: () => open(f) },
          {
            name: hasRemote.value ? (props.local ? '上传到当前会话' : '下载到本机…') : '复制到…',
            run: () => transfer(true),
          },
          { name: '创建副本', run: () => saveCopy(f), disabled: n !== 1 },
          { name: '复制完整路径', run: () => copy(selected.value.map((x) => x.path).join('\n')) },
          { name: '重命名', run: () => rename(f), disabled: n !== 1 },
          { name: '属性与权限', run: () => details(f), disabled: n !== 1 },
          { name: '永久删除', run: remove, danger: true },
          null,
        ]
      : []),
    ...(sameShell
      ? [
          {
            name: '将路径填入命令栏',
            run: () => fillPaths(f ? selected.value.map((item) => item.path) : [cwd.value]),
          },
        ]
      : []),
    { name: '新建文件夹', run: () => create(true) },
    { name: '新建文件', run: () => create(false) },
    { name: '刷新', run: () => load() },
    {
      name: '查找文件',
      run: () => {
        if (!search.value) searchToggle()
        nextTick(() => root.value?.querySelector<HTMLInputElement>('.toolbar + .toolbar input')?.focus())
      },
    },
    ...(t.profile.protocol === 'ssh' && t.monitor
      ? [{ name: (t.packed ? '停用' : '开启') + '打包传输', run: togglePacked }]
      : []),
    {
      name: (db.settings.showHidden ? '隐藏' : '显示') + '点文件',
      run: () => {
        db.settings.showHidden = !db.settings.showHidden
        saveLater()
      },
    },
    ...(props.local
      ? [{ name: '在访达中显示', run: () => reveal(f?.path || cwd.value) }]
      : [{ name: '上传文件或文件夹…', run: upload }]),
  ])
}
function key(e: KeyboardEvent) {
  if ((e.target as HTMLElement).matches('input,textarea')) return
  if (e.key === 'a' && e.metaKey) {
    e.preventDefault()
    selection.value = visible.value.map((f) => f.path)
  }
  if (e.key === 'Enter' && selected.value.length === 1) void open(selected.value[0]).catch(fail)
  if (e.key === 'Backspace' && e.metaKey) void remove().catch(fail)
  if (e.key === 'F2' && selected.value.length === 1) void rename(selected.value[0]).catch(fail)
  if (e.key === 'ArrowUp' || e.key === 'ArrowDown') {
    e.preventDefault()
    const i = Math.min(visible.value.length - 1, Math.max(0, anchor.value + (e.key === 'ArrowUp' ? -1 : 1)))
    if (visible.value[i]) {
      anchor.value = i
      selection.value = [visible.value[i].path]
      const box = listView.value
      if (box) {
        if (i * rowHeight < box.scrollTop) box.scrollTop = i * rowHeight
        else if ((i + 2) * rowHeight > box.scrollTop + box.clientHeight)
          box.scrollTop = (i + 2) * rowHeight - box.clientHeight
      }
    }
  }
}
function drag(e: DragEvent, f: Entry) {
  if (!selection.value.includes(f.path)) selection.value = [f.path]
  const data = JSON.stringify({ source: session.value, paths: selection.value })
  e.dataTransfer?.setData('application/x-bqfiles', data)
  e.dataTransfer?.setData('text/plain', selection.value.join('\n'))
}
function drop(e: DragEvent) {
  const value = e.dataTransfer?.getData('application/x-bqfiles')
  if (!value) return
  const data = JSON.parse(value)
  if (data.source !== session.value)
    void pushFiles(data.paths, cwd.value, data.source, session.value).catch(fail)
}
async function restoreScroll(id: number) {
  await nextTick()
  if (current(id) && listView.value) listView.value.scrollTop = scrollTop.value
}
watch([() => t.pathTick, cwd], ([tick, path], [oldTick]) => {
  if (tick !== oldTick || path !== loaded) void load(path)
})
watch(
  listView,
  (el, _, cleanup) => {
    if (!el) return
    const observer = new ResizeObserver(() => {
      viewHeight.value = el.clientHeight
    })
    observer.observe(el)
    cleanup(() => {
      observer.disconnect()
      request++
      busy.value = false
      // Recursive results are an explicit snapshot (at most 2,000 items).
      if (!results.value) entries.value = []
    })
    if (results.value && cwd.value === loaded) void restoreScroll(request)
    else void load(cwd.value, -1, true)
  },
  { flush: 'post' },
)
onMounted(() => {
  unlisten = on('drop', async (data) => {
    if (!root.value?.contains(document.elementFromPoint(data.x, data.y)) || !data.paths?.length) return
    if (
      await confirm(
        '将 ' + data.paths.length + ' 项复制到' + (props.local ? '本机' : '远程') + '目录？',
        cwd.value,
        '传输',
      )
    )
      await pushFiles(data.paths, cwd.value, 'local', session.value).catch(fail)
  })
})
onUnmounted(() => {
  request++
  disposed = true
  unlisten?.()
})
</script>
<template>
  <div
    v-if="props.visible"
    ref="root"
    class="file-pane flex-pane"
    @dragover.prevent
    @drop.prevent="drop"
    @keydown="key"
    tabindex="0"
  >
    <div class="toolbar slim tight file-tools">
      <span class="row tight muted" :title="local ? '本地文件' : t.title"
        ><HardDrive v-if="local" /><Server v-else /><b class="scope-label">{{
          local ? '本地' : '远程'
        }}</b></span
      >
      <button class="icon tree-toggle" title="目录树" :class="{ chosen: tree }" @click="tree = !tree">
        <FolderTree />
      </button>
      <button class="icon extra" title="后退" :disabled="index <= 0" @click="jump(-1)"><ArrowLeft /></button>
      <button class="icon extra" title="前进" :disabled="index >= history.length - 1" @click="jump(1)">
        <ArrowRight />
      </button>
      <button class="icon" title="上一级" @click="load(dirname(cwd))"><ArrowUp /></button>
      <button class="icon extra" title="主目录" @click="load('~')"><Home /></button>
      <div class="inline-field grow">
        <input
          v-model="location"
          @keydown.enter="load(location)"
          @keydown.esc="location = cwd"
          spellcheck="false"
          placeholder="输入路径"
          :title="location"
        />
        <button class="icon" title="路径历史" @click="showHistory"><History /></button>
        <button class="icon" @click="bookmarks" title="目录收藏">
          <Bookmark :class="{ blue: favorite.includes(cwd) }" />
        </button>
      </div>
      <button class="icon" title="刷新" @click="load()"><RefreshCw :class="{ spin: busy }" /></button>
      <button class="icon extra" title="新建文件夹" @click="create(true)"><FolderPlus /></button>
      <button class="icon extra" title="新建文件" @click="create(false)"><FilePlus2 /></button>
      <button class="icon" :class="{ chosen: search }" title="查找文件" @click="searchToggle">
        <Search />
      </button>
      <button class="icon blue" v-if="!local" title="上传文件或目录" @click="upload"><Upload /></button>
      <button
        class="icon blue"
        :disabled="!selected.length"
        :title="local ? (hasRemote ? '上传所选' : '复制到…') : '下载所选'"
        @click="transfer()"
      >
        <Upload v-if="local && hasRemote" /><Download v-else />
      </button>
      <button class="icon" title="更多操作" @click="actions($event, selected[0])"><Ellipsis /></button>
    </div>
    <div class="toolbar slim" v-if="search">
      <input
        class="grow"
        v-model="filter"
        placeholder="筛选名称，按 Enter 搜索子目录"
        @keydown.enter="deepSearch"
        @keydown.esc="searchToggle"
      />
      <button @click="deepSearch">递归查找</button><button class="icon" @click="searchToggle"><X /></button>
    </div>
    <div v-if="error" class="file-error">
      <span class="ellipsis" :title="error">{{ error }}</span><button @click="load(loaded || '~')">
        返回
      </button>
    </div>
    <div class="file-area grow">
      <DirectoryTree
        v-if="tree"
        :session="session"
        :path="cwd"
        :entries="entries"
        :searching="!!results"
        :state="treeState"
        :loading="busy"
        @open="load"
      />
      <div
        ref="listView"
        class="scroll grow"
        style="overflow-anchor: none"
        @scroll="scrollTop = listView?.scrollTop || 0"
        @contextmenu.prevent="actions($event)"
        @click.self="clearSelect"
      >
        <!-- WebKit clamps scrollTop when a spacer disappears during a large jump. -->
        <div :style="{ minHeight: (visible.length + 1) * rowHeight + 'px' }">
          <table class="data-table file-list">
            <thead>
              <tr>
                <th @click="heading('name')">名称 <ArrowUpDown v-if="sort === 'name'" /></th>
                <th class="size" @click="heading('size')">大小 <ArrowUpDown v-if="sort === 'size'" /></th>
                <th class="modified" @click="heading('modified')">
                  修改时间 <ArrowUpDown v-if="sort === 'modified'" />
                </th>
                <th class="mode" @click="heading('mode')">权限</th>
                <th class="owner">所有者</th>
              </tr>
            </thead>
            <tbody>
              <tr v-if="start" aria-hidden="true" :style="{ height: start * rowHeight + 'px' }" />
              <tr
                v-for="(f, i) in windowRows"
                :key="f.path"
                :class="{ selected: selectionSet.has(f.path) }"
                draggable="true"
                @dragstart="drag($event, f)"
                @click="mark($event, f, i + start)"
                @dblclick="open(f)"
                @contextmenu.stop.prevent="actions($event, f)"
              >
                <td :title="f.path">
                  <div class="row">
                    <component :is="glyph(f)" :class="{ folder: f.dir, blue: f.link }" /><span
                      class="ellipsis"
                      >{{ results ? f.path : f.name }}</span
                    >
                  </div>
                </td>
                <td class="size">{{ f.dir ? '—' : bytes(f.size) }}</td>
                <td class="modified">{{ date(f.modified * 1000) }}</td>
                <td class="mode code">{{ f.mode ? mode(f) : '—' }}</td>
                <td class="owner">{{ f.owner || '—' }}</td>
              </tr>
              <tr
                v-if="end < visible.length"
                aria-hidden="true"
                :style="{ height: (visible.length - end) * rowHeight + 'px' }"
              />
            </tbody>
          </table>
        </div>
        <div class="empty mini" v-if="!visible.length">
          <LoaderCircle v-if="busy" class="spin" />{{
            busy ? '正在读取…' : filter ? '没有匹配的文件' : error ? '' : '空文件夹'
          }}
        </div>
      </div>
    </div>
    <div class="file-status">
      <span
        >{{ results ? '搜索结果 · ' : '' }}{{ visible.length }} 项{{
          selection.length ? ' · 已选 ' + selected.length + ' 项' : ''
        }}</span
      ><span class="grow" />
      <button
        v-if="!local && t.profile.protocol === 'ssh' && t.monitor"
        class="text-btn"
        style="font-size: 11px; min-height: 20px; padding: 0 10px"
        :class="{ blue: t.packed }"
        @click="togglePacked"
      >
        {{ t.packed ? '打包传输已启用' : '打包传输' }}
      </button>
      <span v-if="!local">{{
        t.profile.protocol === 'ftp' ? (t.profile.tls ? 'FTPS' : 'FTP') : 'SFTP'
      }}</span>
    </div>
  </div>
  <Modal v-if="attrs" title="属性与权限" :width="440" @close="attrs = undefined">
    <div class="padded stack selectable">
      <strong class="wrap">{{ attrs.path }}</strong>
      <span class="wrap" v-if="attrs.link">链接目标 {{ attrs.target }}</span>
      <span>{{ bytes(attrs.size) }} · {{ new Date(attrs.modified * 1000).toLocaleString() }}</span>
      <span>所有者 {{ attrs.owner || '—' }} · 组 {{ attrs.group || '—' }}</span>
      <label class="field"
        >权限（八进制）<input v-model="permissions" :disabled="attrs.link" maxlength="4"
      /></label>
    </div>
    <template #footer
      ><button @click="attrs = undefined">取消</button
      ><button class="primary" :disabled="attrs.link || permissions === mode(attrs)" @click="chmod">
        应用
      </button></template
    >
  </Modal>
</template>
