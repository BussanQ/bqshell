<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  ArrowUpFromLine,
  ChevronDown,
  ChevronRight,
  Copy,
  Folder,
  FolderPlus,
  History,
  Monitor,
  MoreHorizontal,
  Network,
  Pencil,
  Plus,
  Search,
  Server,
  Star,
  Trash2,
  Undo2,
} from '@lucide/vue'
import {
  ask,
  confirm,
  connect,
  db,
  fail,
  fileOnlyProfile,
  fresh,
  menu,
  profiles,
  save,
  saveLater,
  toast,
  ui,
} from '../state'
import { api, clone, copy, date, pick, reveal, uid, validName } from '../bridge'
import { protocols, type Profile } from '../types'
import { virtualRows } from '../virtualRows'
import {
  expanded,
  folderChildren,
  folders,
  orderedProfiles,
  parentFolder,
  useConnectionOrder,
} from '../connectionOrder'
import Modal from './Modal.vue'
const props = defineProps<{ compact?: boolean }>()
const search = ref(''),
  field = ref(''),
  group = ref('*')
const selected = ref<string[]>([])
const fields: Record<string, string> = {
  name: '名称',
  host: '主机',
  port: '端口',
  user: '用户名',
  note: '备注',
}
const { dragProfile, dragFolder } = useConnectionOrder(props.compact)
const searchFields = computed(() => (field.value ? [field.value] : Object.keys(fields)))
const query = computed(() => search.value.trim().toLowerCase())
const all = computed(() => {
  const list = orderedProfiles.value.filter((p) => {
    if ((group.value === 'trash') !== !!p.deleted) return false
    if (group.value === 'fav' && !p.favorite) return false
    if (group.value === 'recent' && !p.last) return false
    if (group.value.startsWith('/') && !('/' + p.folder + '/').startsWith(group.value + '/')) return false
    if (!query.value) return true
    return searchFields.value.some((k) =>
      String(p[k as keyof Profile] || '')
        .toLowerCase()
        .includes(query.value),
    )
  })
  return group.value === 'recent' ? list.sort((a, b) => b.last - a.last) : list
})
const searchClosed = ref(new Set<string>())
watch(query, () => searchClosed.value.clear())
function toggle(path: string) {
  const searching = props.compact && query.value
  const paths = searching ? searchClosed.value : new Set(expanded.value)
  if (!paths.delete(path)) paths.add(path)
  if (!searching) {
    db.settings.expandedFolders = [...paths]
    saveLater()
  }
}
const byFolder = computed(() => {
  const index = new Map<string, Profile[]>()
  for (const p of all.value) {
    const list = index.get(p.folder)
    if (list) list.push(p)
    else index.set(p.folder, [p])
  }
  return index
})
const matchingFolders = computed(() => {
  if (!props.compact || !query.value) return
  const matches = new Set<string>()
  for (let path of byFolder.value.keys()) {
    while (path && !matches.has(path)) {
      matches.add(path)
      path = parentFolder(path)
    }
  }
  return matches
})
const visibleFolders = computed(() => {
  const rows: { path: string; open?: boolean }[] = []
  const matches = matchingFolders.value
  function append(parent: string) {
    for (const path of folderChildren.value.get(parent) || []) {
      if (matches && !matches.has(path)) continue
      const expandable = props.compact || folderChildren.value.has(path)
      const open = matches ? !searchClosed.value.has(path) : expanded.value.has(path)
      rows.push({ path, open: expandable ? open : undefined })
      if (open) append(path)
    }
  }
  append('')
  return rows
})
const groups = computed(() => [
  { id: '*', name: '所有连接', icon: Server, count: profiles.value.length },
  { id: 'fav', name: '收藏', icon: Star, count: profiles.value.filter((p) => p.favorite).length },
  { id: 'recent', name: '最近连接', icon: History, count: profiles.value.filter((p) => p.last).length },
  ...visibleFolders.value.map(({ path, open }) => ({
    id: '/' + path,
    name: path.split('/').at(-1)!,
    icon: Folder,
    open,
  })),
  { id: 'trash', name: '回收站', icon: Trash2, count: db.profiles.filter((p) => p.deleted).length },
])
function selectGroup(id: string) {
  group.value = id
  selected.value = []
  if (!id.startsWith('/')) return
  const path = id.slice(1)
  if (folderChildren.value.has(path)) toggle(path)
}
const selection = computed(() => new Set(selected.value))
const checked = computed(() => all.value.filter((p) => selection.value.has(p.id)))
const treeRows = computed(() => {
  const rows: { folder: string; profile?: Profile; open?: boolean }[] = []
  function appendProfiles(folder: string) {
    for (const profile of byFolder.value.get(folder) || []) rows.push({ folder, profile })
  }
  for (const { path, open } of visibleFolders.value) {
    rows.push({ folder: path, open })
    if (open) appendProfiles(path)
  }
  appendProfiles('')
  return rows
})
const { viewport: side, window: tree } = virtualRows(treeRows, 32)
const { viewport: table, window: page } = virtualRows(all, 52)
watch([group, query, field], () => {
  if (side.value) side.value.scrollTop = 0
  if (table.value) table.value.scrollTop = 0
})
function add(folder = '') {
  ui.draft = { ...fresh(), folder }
}
function duplicate(p: Profile) {
  ui.draft = { ...clone(p), id: uid(), name: p.name + ' 副本', last: 0, secretRef: '' }
}
function star(p: Profile) {
  p.favorite = !p.favorite
  saveLater()
}
async function remove(items: Profile[], permanent = false) {
  if (!items.length) return
  if (
    !(await confirm(
      permanent ? '永久删除连接？' : '将连接移至回收站？',
      items
        .map((p) => p.name)
        .slice(0, 8)
        .join('、') + (items.length > 8 ? ' 等 ' + items.length + ' 项' : ''),
      permanent ? '永久删除' : '移入回收站',
      true,
    ))
  )
    return
  if (permanent) db.profiles = db.profiles.filter((p) => !items.some((x) => x.id === p.id))
  else items.forEach((p) => (p.deleted = Date.now()))
  selected.value = []
  await save()
}
function restore(items: Profile[]) {
  items.forEach((p) => (p.deleted = 0))
  selected.value = []
  saveLater()
}
function exportMenu(e: MouseEvent) {
  menu(e, [
    {
      name: '导出选中的 SSH 配置…',
      disabled: !checked.value.length || group.value === 'trash',
      run: () => exportSSH(checked.value),
    },
    {
      name: '导出全部 SSH 配置…',
      disabled: !profiles.value.length,
      run: () => exportSSH(profiles.value),
    },
    null,
    { name: 'BQShell 备份与同步…', run: () => (ui.importing = true) },
  ])
}
async function exportSSH(list: Profile[]) {
  const items = list.filter(
    (p) => p.protocol === 'ssh' && !p.proxyId && !p.jumpId && p.auth !== 'agent' && !p.deleted,
  )
  if (!items.length) return fail('请选择使用密码、私钥或交互认证的直连 SSH 配置')
  const note =
    '每个连接生成一个明文 JSON，包含主机、端口、用户名、备注和终端设置，不含密码、密钥、分组、启动命令或隧道。请检查备注中的敏感信息。'
  const skipped = list.length - items.length
  if (
    !(await confirm(
      '导出 ' + items.length + ' 个直连 SSH 配置？',
      note + (skipped ? '\n\n跳过 ' + skipped + ' 个不兼容的连接（代理、跳板、Agent 或其他协议）。' : ''),
      '选择目录',
    ))
  )
    return
  const [path] = await pick({ directory: true, title: '选择保存位置，将创建独立的 BQShell-SSH 子目录' })
  if (!path) return
  await save()
  const dir = await api<string>('export.ssh', { path, ids: items.map((p) => p.id) })
  if (await confirm('已导出 ' + items.length + ' 个连接', dir, '在访达中显示')) await reveal(dir)
}
function actions(e: MouseEvent, p: Profile) {
  if (p.deleted)
    return menu(e, [
      { name: '恢复', run: () => restore([p]) },
      { name: '永久删除', run: () => remove([p], true), danger: true },
    ])
  const host = p.host.trim()
  menu(e, [
    { name: '连接', run: () => connect(p) },
    { name: '在 SFTP 中打开', run: () => connect(fileOnlyProfile(p)), disabled: p.protocol !== 'ssh' },
    {
      name: '复制主机',
      disabled: !host || p.protocol === 'local' || p.protocol === 'serial',
      run: async () => {
        await copy(host)
        toast('已复制主机地址')
      },
    },
    null,
    { name: '编辑连接', run: () => (ui.draft = clone(p)) },
    { name: '创建副本', run: () => duplicate(p) },
    { name: p.favorite ? '取消收藏' : '加入收藏', run: () => star(p) },
    null,
    { name: '移入回收站', run: () => remove([p]), danger: true },
  ])
}
async function folder(old = '', parent = '') {
  const name = await ask(
    old ? '重命名分组' : '新建分组',
    parent ? '父分组 · ' + parent : '',
    old.split('/').at(-1) || '',
  )
  if (name === null) return
  if (!validName(name.trim())) return fail('请输入有效名称，不能含有斜杠')
  const path = (parent ? parent + '/' : '') + name.trim()
  if (db.folders.includes(path)) return fail('该分组已存在')
  let open = db.settings.expandedFolders
  if (old) {
    const replace = (f: string) => (f === old || f.startsWith(old + '/') ? path + f.slice(old.length) : f)
    db.folders = db.folders.map(replace)
    db.profiles.forEach((p) => (p.folder = replace(p.folder)))
    open = open.map(replace)
  } else db.folders.push(path)
  const paths = new Set(open)
  for (let p = parent; p; p = parentFolder(p)) paths.add(p)
  db.settings.expandedFolders = [...paths]
  if (!props.compact) group.value = '/' + path
  saveLater()
}
function editFolder(e: MouseEvent, f: string) {
  menu(e, [
    { name: '新建连接', run: () => add(f) },
    { name: '新建子分组', run: () => folder('', f) },
    { name: '重命名分组', run: () => folder(f, f.split('/').slice(0, -1).join('/')) },
    null,
    {
      name: '解散分组',
      danger: true,
      run: async () => {
        if (
          !(await confirm(
            '解散「' + f + '」及子分组？',
            '这些分组下的连接将保留在未分组列表中。',
            '解散',
            true,
          ))
        )
          return
        const includes = (v: string) => v === f || v.startsWith(f + '/')
        db.folders = db.folders.filter((n) => !includes(n))
        db.settings.expandedFolders = db.settings.expandedFolders.filter((path) => !includes(path))
        db.profiles.forEach((p) => {
          if (includes(p.folder)) p.folder = ''
        })
        group.value = '*'
        saveLater()
      },
    },
  ])
}
async function multiConnect() {
  const items = checked.value
  if (
    items.length > 1 &&
    !(await confirm('打开 ' + items.length + ' 个连接？', items.map((p) => p.name).join('、'), '连接'))
  )
    return
  for (const p of items) void connect(p)
}
function move(target: string) {
  checked.value.forEach((p) => (p.folder = target))
  selected.value = []
  saveLater()
}
</script>
<template>
  <div v-if="compact" class="stack compact-tree">
    <div class="row">
      <div class="inline-field grow"><Search /><input v-model="search" placeholder="搜索连接" /></div>
      <button class="icon" @click="folder()" title="新建分组"><FolderPlus /></button>
      <button class="icon" @click="add()" title="新建连接"><Plus /></button>
    </div>
    <div ref="side" class="grow scroll">
      <button class="tree-item" @click="connect(fresh('local'))"><Monitor />本地终端</button>
      <div :style="{ minHeight: tree.total, paddingTop: tree.before }">
        <template v-for="{ folder: f, profile: p, open } in tree.rows" :key="p ? p.id : '/' + f">
          <button
            v-if="!p"
            class="tree-item muted"
            v-bind="dragFolder(f)"
            :aria-expanded="open"
            :style="{ paddingLeft: (f.split('/').length - 1) * 10 + 'px' }"
            @click="toggle(f)"
            @contextmenu="editFolder($event, f)"
          >
            <ChevronDown v-if="open" /><ChevronRight v-else /><Folder class="blue" /><span
              class="ellipsis"
              >{{ f.split('/').at(-1) }}</span
            >
          </button>
          <button
            v-else
            class="tree-item"
            v-bind="dragProfile(p)"
            :title="p.name + ' · ' + p.host"
            :style="{ paddingLeft: f ? 12 + 10 * f.split('/').length + 'px' : '6px' }"
            @click="connect(p)"
            @contextmenu="actions($event, p)"
          >
            <Server /><span class="ellipsis grow">{{ p.name }}</span
            ><Star v-if="p.favorite" class="starred" />
          </button>
        </template>
      </div>
      <div class="empty mini" v-if="!all.length">{{ search ? '没有匹配的连接' : '还没有保存的连接' }}</div>
    </div>
    <button @click="ui.manager = true">管理连接</button>
  </div>
  <Modal v-else title="连接管理器" :width="945" @close="ui.manager = false">
    <template #icon><Network /></template>
    <div class="split-dialog manager">
      <nav class="rail">
        <div class="row">
          <b class="small grow">连接分组</b
          ><button class="icon" title="新建分组" @click="folder()"><FolderPlus /></button>
        </div>
        <button
          v-for="g in groups"
          :key="g.id"
          v-bind="g.id.startsWith('/') ? dragFolder(g.id.slice(1)) : {}"
          :class="{ chosen: group === g.id }"
          :aria-expanded="'open' in g ? g.open : undefined"
          @click="selectGroup(g.id)"
          @contextmenu.prevent="g.id.startsWith('/') && editFolder($event, g.id.slice(1))"
          :style="{
            paddingLeft: (g.id.startsWith('/') ? 10 + (g.id.split('/').length - 2) * 12 : 10) + 'px',
          }"
        >
          <component v-if="'open' in g && g.open !== undefined" :is="g.open ? ChevronDown : ChevronRight" />
          <component :is="g.icon" /><span class="ellipsis grow" :title="g.id">{{ g.name }}</span>
          <MoreHorizontal v-if="g.id.startsWith('/')" @click.stop="editFolder($event, g.id.slice(1))" /><small
            v-else
            >{{ 'count' in g ? g.count : '' }}</small
          >
        </button>
      </nav>
      <div class="stack flex-pane" style="gap: 0">
        <div class="toolbar">
          <button class="primary" @click="add(group.startsWith('/') ? group.slice(1) : '')">
            <Plus />新建连接
          </button>
          <button @click="ui.importing = true"><ArrowUpFromLine />导入</button>
          <button @click="exportMenu">导出<ChevronDown /></button>
          <span class="grow" />
          <select v-model="field">
            <option value="">全部</option>
            <option v-for="(n, id) in fields" :key="id" :value="id">{{ n }}</option>
          </select>
          <div class="inline-field" style="width: 196px">
            <Search /><input
              autofocus
              v-model="search"
              placeholder="搜索连接"
              @keydown.enter="all[0] && !all[0].deleted && connect(all[0])"
            />
          </div>
        </div>
        <div ref="table" class="scroll grow">
          <div :style="{ minHeight: page.total }">
            <table class="data-table profiles">
              <thead>
                <tr>
                  <th style="width: 38px">
                    <input
                      type="checkbox"
                      :checked="!!all.length && checked.length === all.length"
                      @change="selected = checked.length === all.length ? [] : all.map((x) => x.id)"
                    />
                  </th>
                  <th>名称</th>
                  <th style="width: 27%">主机</th>
                  <th style="width: 16%">用户名</th>
                  <th style="width: 88px">协议</th>
                  <th style="width: 86px"></th>
                </tr>
              </thead>
              <tbody>
                <tr aria-hidden="true" :style="{ height: page.before }" />
                <tr
                  v-for="p in page.rows"
                  :key="p.id"
                  v-bind="group === 'recent' || p.deleted ? {} : dragProfile(p)"
                  :class="{ selected: selection.has(p.id) }"
                  @click="selected = [p.id]"
                  @dblclick="!p.deleted && connect(p)"
                  @contextmenu="actions($event, p)"
                >
                  <td @click.stop><input type="checkbox" v-model="selected" :value="p.id" /></td>
                  <td :title="p.note || p.name">
                    <div class="row">
                      <Star v-if="p.favorite" class="starred" /><span class="ellipsis">{{ p.name }}</span>
                    </div>
                    <small class="ellipsis">{{ p.note || p.folder || date(p.last) }}</small>
                  </td>
                  <td :title="p.host || p.device">
                    {{ p.host || p.device || '本机' }}{{ p.host ? ':' + p.port : '' }}
                  </td>
                  <td>{{ p.user || '—' }}</td>
                  <td>{{ protocols[p.protocol] }}</td>
                  <td>
                    <div class="row tight">
                      <button class="icon" v-if="!p.deleted" @click.stop="ui.draft = clone(p)" title="编辑">
                        <Pencil />
                      </button>
                      <button v-else class="icon" @click.stop="restore([p])" title="恢复"><Undo2 /></button>
                      <button class="icon" @click.stop="actions($event, p)" title="更多">
                        <MoreHorizontal />
                      </button>
                    </div>
                  </td>
                </tr>
                <tr aria-hidden="true" :style="{ height: page.after }" />
              </tbody>
            </table>
          </div>
          <div class="empty" v-if="!all.length">
            <Folder /><b>{{ search ? '没有匹配的连接' : group === 'trash' ? '回收站为空' : '还没有连接' }}</b>
            <span v-if="!search && group !== 'trash'">新建连接，或导入已有配置</span>
          </div>
        </div>
      </div>
    </div>
    <template #footer>
      <label class="check"
        ><input type="checkbox" v-model="db.settings.closeManager" @change="saveLater" />连接后关闭窗口</label
      >
      <span class="muted grow">{{ all.length }} 个连接 · 已选 {{ checked.length }}</span>
      <template v-if="checked.length">
        <button class="danger" @click="remove(checked, group === 'trash')">
          <Trash2 />{{ group === 'trash' ? '永久删除' : '移入回收站' }}
        </button>
        <button v-if="group === 'trash'" @click="restore(checked)"><Undo2 />恢复</button>
        <template v-else>
          <select :value="'*'" @change="move(($event.target as HTMLSelectElement).value)">
            <option value="*" disabled>移动到…</option>
            <option value="">未分组</option>
            <option v-for="f in folders" :key="f">{{ f }}</option>
          </select>
          <button v-if="checked.length === 1" @click="duplicate(checked[0])"><Copy />复制</button>
          <button class="primary" @click="multiConnect">
            连接{{ checked.length > 1 ? ' (' + checked.length + ')' : '' }}
          </button>
        </template>
      </template>
      <button v-else @click="ui.manager = false">关闭</button>
    </template>
  </Modal>
</template>
