<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  Activity,
  ArrowDownUp,
  CircleHelp,
  Columns2,
  FolderOpen,
  LayoutGrid,
  LoaderCircle,
  Maximize2,
  Menu,
  Minimize2,
  PanelLeft,
  Plus,
  Search,
  Server,
  Settings2,
  SquareTerminal,
  X,
} from '@lucide/vue'
import { api, basename, clone, copy, on } from './bridge'
import { actionNames, readable } from './palettes'
import { shortcut, tabShortcut } from './shortcuts'
import {
  active,
  ask,
  closeTab,
  confirm,
  connect,
  current as t,
  db,
  disconnect,
  fail,
  fatal,
  focusTab,
  fresh,
  info,
  menu,
  modal,
  newTab,
  offline,
  popup,
  ready,
  reconnect,
  running,
  saveLater,
  signal,
  ssh,
  tabs,
  terminal,
  toast,
  savedProfile,
  ui,
} from './state'
import { protocols, type Tab } from './types'
import Overlay from './components/Overlay.vue'
import Modal from './components/Modal.vue'
import SessionView from './components/SessionView.vue'
import SideMonitor from './components/Monitor.vue'
import Connections from './components/Connections.vue'
import ConnectionTime from './components/ConnectionTime.vue'
const ProfileEditor = defineAsyncComponent(() => import('./components/ProfileEditor.vue'))
const ImportDialog = defineAsyncComponent(() => import('./components/ImportDialog.vue'))
const Preferences = defineAsyncComponent(() => import('./components/Preferences.vue'))
const Editor = defineAsyncComponent(() => import('./components/Editor.vue'))
const tabStrip = ref<HTMLElement>(),
  image = ref('')
const online = computed(() => tabs.filter((t) => t.status === 'online').length)
const labels = { new: '就绪', connecting: '正在连接', online: '已连接', closed: '已断开', error: '连接失败' }
const shortcuts = computed(() => db.settings.shortcuts)
const side = computed(() => db.settings.sideVisible && !ui.zoom)
const visible = (tab: Tab) => tab.id === active.value || tab.id === ui.split
const hasTerm = computed(() => t.value?.status !== 'new' && terminal(t.value.profile))
const tools: Record<string, string> = {
  overview: '系统信息',
  process: '进程管理',
  network: '网络监控',
  disks: '磁盘与 I/O',
  sockets: '网络连接',
  test: '速度与路由',
}
function revealActiveTab() {
  tabStrip.value?.querySelector('.tab.active')?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
}
watch([active, () => t.value?.title], revealActiveTab, { flush: 'post' })
watch(tabStrip, (el, _, cleanup) => {
  if (!el) return
  const observer = new ResizeObserver(revealActiveTab)
  observer.observe(el)
  cleanup(() => observer.disconnect())
})
watch(
  () => ui.preview,
  async (item) => {
    image.value = ''
    if (item) {
      try {
        const url = await api<string>('file.image', item)
        if (ui.preview === item) image.value = url
      } catch (e) {
        if (ui.preview !== item) return
        ui.preview = null
        fail(e)
      }
    }
  },
)
function resizeSide() {
  const move = (ev: PointerEvent) =>
    (db.settings.sideWidth = Math.min(innerWidth * 0.42, Math.min(430, Math.max(190, ev.clientX))))
  function end() {
    window.removeEventListener('pointermove', move)
    window.removeEventListener('pointerup', end)
    saveLater()
  }
  window.addEventListener('pointermove', move)
  window.addEventListener('pointerup', end)
}
function toggleMenu(name: string) {
  ui.menu = ui.menu === name ? '' : name
}
function hide(e: MouseEvent) {
  if (!(e.target as HTMLElement)?.closest('.menu-wrap')) ui.menu = ''
}
function toggleSplit() {
  if (ui.split) {
    ui.split = ''
    return
  }
  const other = tabs.find((v) => v !== t.value && v.status !== 'new')
  if (!other) {
    const current = t.value
    newTab()
    ui.split = current.id
  } else ui.split = other.id
  ui.zoom = false
}
function queue() {
  if (t.value.status === 'new') {
    const session =
      running.value[0]?.source === 'local' ? running.value[0]?.destination : running.value[0]?.source
    const target = tabs.find((t) => t.session === session) || tabs.find((t) => t.status !== 'new')
    if (target) focusTab(target.id)
  }
  if (t.value.status !== 'new') {
    t.value.bottom = true
    t.value.pane = 'queue'
    ui.zoom = false
  }
}
function action(name: string) {
  ui.menu = ''
  popup.value = null
  if (modal.value || document.querySelector('.veil')) {
    if (name === 'find' && ui.editor) signal('find')
    return
  }
  switch (name) {
    case 'tab':
      newTab()
      break
    case 'local':
      void connect(fresh('local'))
      break
    case 'new':
      ui.draft = fresh()
      break
    case 'manager':
      ui.manager = true
      break
    case 'close':
      void closeTab(t.value)
      break
    case 'side':
      db.settings.sideVisible = !db.settings.sideVisible
      saveLater()
      break
    case 'settings':
      ui.preferences = 'general'
      break
    case 'about':
      ui.about = true
      break
    case 'import':
      ui.importing = true
      break
    case 'sync':
      ui.sync = true
      ui.importing = true
      break
    case 'recent':
      ui.manager = true
      break
    case 'prev':
    case 'next': {
      const i = tabs.indexOf(t.value)
      focusTab(tabs[(i + (name === 'next' ? 1 : -1) + tabs.length) % tabs.length].id)
      break
    }
    case 'zoom':
      if (hasTerm.value) {
        ui.split = ''
        ui.zoom = !ui.zoom
        nextTick(() => signal('focus'))
      }
      break
    case 'reconnect':
      if (t.value.status !== 'new') void reconnect(t.value)
      break
    case 'bottom':
    case 'commands':
    case 'find':
    case 'clear':
    case 'export':
    case 'record':
      if (hasTerm.value) signal(name)
      else if (name === 'find') ui.manager = true
      break
  }
}
function key(e: KeyboardEvent) {
  if (e.isComposing || !ready.value || !t.value) return
  if (e.key === 'Escape') {
    ui.menu = ''
    if (!modal.value && ui.zoom) action('zoom')
    return
  }
  if (modal.value || document.querySelector('.veil')) return
  if (tabShortcut(e)) {
    e.preventDefault()
    e.stopPropagation()
    const tab = tabs[Number(e.code.at(-1)) - 1]
    if (tab) focusTab(tab.id)
    return
  }
  if (e.metaKey && ['=', '-', '0', '+'].includes(e.key) && hasTerm.value) {
    db.settings.fontSize =
      e.key === '0' ? 14 : Math.max(8, Math.min(42, db.settings.fontSize + (e.key === '-' ? -1 : 1)))
    saveLater()
    e.preventDefault()
    e.stopPropagation()
    return
  }
  if (!e.metaKey && !e.altKey && !(e.ctrlKey && e.shiftKey)) return
  const binding = shortcut(e)
  const name = Object.keys(shortcuts.value).find((k) => binding.matches(shortcuts.value[k]))
  if (name) {
    e.preventDefault()
    e.stopPropagation()
    action(name)
  }
}
function tabHost(tab: Tab) {
  const { protocol, host } = tab.profile
  if (tab.status === 'new' || protocol === 'local' || protocol === 'serial') return ''
  const address = host.trim()
  // Failed connections may still contain a pasted URL, credentials or port.
  if (/[\s@/?#\\]/.test(address)) return ''
  if (address.includes(':') && !/^\[?[\da-f.]*:[\da-f.]*:[\da-f:.]*(%[\w.-]+)?\]?$/i.test(address)) return ''
  return address
}
function tabMenu(e: MouseEvent, tab: Tab) {
  const blank = tab.status === 'new'
  const host = tabHost(tab)
  const disconnected = tabs.filter(offline)
  menu(e, [
    {
      name: '复制主机',
      disabled: !host,
      run: async () => {
        await copy(host)
        toast('已复制主机地址')
      },
    },
    { name: '克隆会话', run: () => connect(tab.profile, '', undefined, { once: tab.once }), disabled: blank },
    {
      name: '重命名标签',
      run: async () => {
        const v = await ask('重命名标签', '', tab.title)
        if (v?.trim()) tab.title = v.trim()
      },
    },
    { name: '编辑连接', run: () => (ui.draft = clone(savedProfile(tab))), disabled: blank },
    {
      name: offline(tab) ? '重连' : '断开',
      run: () => (offline(tab) ? reconnect(tab) : disconnect(tab)),
      disabled: blank,
    },
    {
      name: '连接全部已断开的会话',
      disabled: !disconnected.length,
      run: async () => {
        if (
          !(await confirm(
            '连接 ' + disconnected.length + ' 个会话？',
            disconnected.map((x) => x.title).join('、') + '\n将应用各连接的启动命令和自动隧道。',
            '连接',
          ))
        )
          return
        for (const x of disconnected) if (offline(x) && tabs.includes(x)) await reconnect(x)
      },
    },
    null,
    {
      name: '关闭其他标签页',
      run: async () => {
        if (!(await confirm('关闭所有其他标签页？', '相关会话、隧道和传输将中断。', '关闭', true))) return
        for (const x of [...tabs]) if (x.id !== tab.id) await closeTab(x, true)
      },
      disabled: tabs.length === 1,
    },
    {
      name: '关闭全部标签页',
      run: async () => {
        if (!(await confirm('关闭全部标签页？', '会话、隧道及传输任务将停止。', '关闭全部', true))) return
        for (const x of [...tabs]) await closeTab(x, true)
      },
      disabled: tabs.length === 1 && blank,
    },
    { name: '关闭', run: () => closeTab(tab), danger: true },
  ])
}
let dragged = ''
function reorder(tab: Tab) {
  if (dragged && dragged !== tab.id) {
    const from = tabs.findIndex((t) => t.id === dragged),
      to = tabs.indexOf(tab)
    if (from !== -1) tabs.splice(to, 0, ...tabs.splice(from, 1))
  }
  dragged = ''
}
function dragstart(e: DragEvent, tab: Tab) {
  dragged = tab.id
  e.dataTransfer?.setData('application/x-bqtab', tab.id)
}
function system(section: string) {
  ui.menu = ''
  ui.system = section
}
function pref(section: string) {
  ui.menu = ''
  ui.preferences = section
}
function hoverTab(tab: Tab) {
  if (db.settings.autoSelect && !dragged && !modal.value && tab.id !== active.value) focusTab(tab.id)
}
const off = on('menu', action)
onMounted(() => {
  window.addEventListener('keydown', key, true)
  window.addEventListener('mousedown', hide, true)
})
onUnmounted(() => {
  off()
  window.removeEventListener('keydown', key, true)
  window.removeEventListener('mousedown', hide, true)
})
</script>
<template>
  <div v-if="!ready" class="empty boot">
    <LoaderCircle v-if="!fatal" class="spin" />
    <p class="wrap selectable">{{ fatal || '正在打开工作区…' }}</p>
  </div>
  <main class="workbench" v-else>
    <aside class="sidebar" v-show="side" :style="{ width: db.settings.sideWidth + 'px' }">
      <div class="side-title">
        <div class="brand">
          <div class="mark">
            <svg viewBox="0 0 24 24">
              <path
                d="m5 6 6 6-6 6M13 18h7"
                stroke="white"
                fill="none"
                stroke-width="2.4"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
          </div>
          BQShell
        </div>
        <button class="icon" title="收起侧栏" @click="action('side')"><PanelLeft /></button>
      </div>
      <div class="side-tabs">
        <button :class="{ chosen: ui.side === 'monitor' }" @click="ui.side = 'monitor'">
          <Activity />监控
        </button>
        <button :class="{ chosen: ui.side === 'connections' }" @click="ui.side = 'connections'">
          <Server />连接
        </button>
      </div>
      <SideMonitor />
      <Connections v-if="ui.side === 'connections'" compact />
      <div class="side-bottom">
        <button class="text-btn" @click="pref('general')"><Settings2 />设置</button
        ><span class="grow" /><button class="icon" title="使用帮助" @click="action('about')">
          <CircleHelp />
        </button>
      </div>
      <div class="resize-side" @pointerdown.prevent="resizeSide" />
    </aside>
    <section class="workspace flex-pane">
      <header class="topbar">
        <button class="icon" v-if="!side" @click="ui.zoom ? action('zoom') : action('side')" title="显示侧栏">
          <PanelLeft />
        </button>
        <button
          class="icon blue folder-tool"
          @click="action('manager')"
          :title="'连接管理器 ' + readable(shortcuts.manager)"
        >
          <FolderOpen />
        </button>
        <div ref="tabStrip" class="tabs">
          <div
            v-for="(tab, index) in tabs"
            :key="tab.id"
            class="tab"
            :class="{ active: tab.id === active, unread: tab.unread }"
            @click="focusTab(tab.id)"
            @mouseenter="hoverTab(tab)"
            @auxclick.middle="closeTab(tab)"
            @contextmenu="tabMenu($event, tab)"
            draggable="true"
            @dragstart="dragstart($event, tab)"
            @dragend="dragged = ''"
            @dragover.prevent
            @drop.prevent="reorder(tab)"
            :title="tab.title + (tab.profile.host ? ' · ' + tab.profile.host : '')"
          >
            <SquareTerminal v-if="tab.status === 'new'" /><LoaderCircle
              v-else-if="tab.status === 'connecting'"
              class="spin"
            /><i v-else class="led" :class="tab.status" />
            <small v-if="tabs.length > 1">{{ index + 1 }}</small>
            <span>{{ tab.title }}</span>
            <button class="icon close" @click.stop="closeTab(tab)" title="关闭标签页"><X /></button>
          </div>
        </div>
        <button class="icon" @click="action('tab')" title="新建标签页"><Plus /></button>
        <div class="grow" />
        <button class="icon" @click="action('local')" title="本地终端"><SquareTerminal /></button>
        <button class="icon" v-if="hasTerm" @click="action('find')" title="查找"><Search /></button>
        <button class="icon optional" :class="{ on: !!ui.split }" @click="toggleSplit" title="拆分窗口">
          <Columns2 />
        </button>
        <button class="icon" v-if="hasTerm" @click="action('zoom')" title="终端全屏">
          <Minimize2 v-if="ui.zoom" /><Maximize2 v-else />
        </button>
        <div class="menu-wrap">
          <button class="icon" title="系统工具" @click="toggleMenu('tools')"><LayoutGrid /></button>
          <div class="popup top-menu" v-if="ui.menu === 'tools'">
            <button
              v-for="(name, k) in tools"
              :key="k"
              :disabled="
                (!t.monitor && t.status !== 'new') ||
                (k === 'test' && (t.status === 'new' || !ssh(t.profile)))
              "
              @click="system(k)"
            >
              {{ name }}
            </button>
            <hr />
            <button @click="pref('keys')">密钥管理器</button
            ><button @click="pref('proxies')">代理服务器</button>
            <button @click="pref('mappings')">自定义端口映射</button>
            <button @click="action('sync')">SFTP 加密同步…</button>
          </div>
        </div>
        <div class="menu-wrap">
          <button class="icon" title="应用菜单" @click="toggleMenu('main')"><Menu /></button>
          <div v-if="ui.menu === 'main'" class="popup top-menu">
            <button v-for="name in ['new', 'manager', 'local', 'import']" :key="name" @click="action(name)">
              {{ actionNames[name] || '导入与导出' }}<kbd>{{ readable(shortcuts[name]) }}</kbd>
            </button>
            <button @click="action('sync')">SFTP 加密同步…</button>
            <hr />
            <template v-if="hasTerm">
              <button @click="action('record')" :disabled="t.status !== 'online'">
                {{ t.log ? '停止记录' : '记录终端输出' }}
              </button>
              <button @click="action('export')">导出终端文本…</button>
              <button @click="action('reconnect')">重新连接</button>
              <hr />
            </template>
            <button @click="action('settings')">
              设置<kbd>{{ readable(shortcuts.settings) }}</kbd>
            </button>
            <button @click="action('about')">使用帮助与快捷键</button>
          </div>
        </div>
      </header>
      <div class="session-area">
        <SessionView v-for="tab in tabs" :key="tab.id" v-show="visible(tab)" :tab="tab" />
      </div>
      <footer class="status">
        <span class="row tight"
          ><i class="led" :class="t.status === 'new' ? 'online' : t.status"></i>{{ labels[t.status] }}</span
        >
        <template v-if="t.status !== 'new'">
          <span class="code ellipsis"
            >{{ protocols[t.profile.protocol] }} {{ t.profile.user ? t.profile.user + '@' : ''
            }}{{ t.profile.host || t.profile.device || info.shell }}</span
          >
          <ConnectionTime v-if="t.status === 'online'" :key="t.session" :since="t.connectedAt" />
          <span v-if="t.log" class="danger">● 日志</span>
        </template>
        <span v-else>{{ online }} 个活动会话</span>
        <span class="grow" />
        <button v-if="ui.mappingCount" class="text-btn blue" @click="pref('mappings')">
          映射 {{ ui.mappingCount }}
        </button>
        <button v-if="running.length" class="text-btn blue" @click="queue">
          <ArrowDownUp />传输 {{ running.length }}
        </button>
        <template v-if="hasTerm"
          ><span>{{ t.cols }} × {{ t.rows }}</span
          ><span>{{ t.profile.encoding }}</span></template
        >
        <button class="text-btn" @click="pref('terminal')"><SquareTerminal />{{ db.settings.theme }}</button>
      </footer>
    </section>
    <Connections v-if="ui.manager" />
    <ProfileEditor v-if="ui.draft" :profile="ui.draft" />
    <ImportDialog v-if="ui.importing" />
    <Preferences v-if="ui.preferences" />
    <Editor v-if="ui.editor" :target="ui.editor" />
    <Modal v-if="ui.preview" :title="basename(ui.preview.path)" :width="860" @close="ui.preview = null">
      <div class="preview">
        <img v-if="image" :src="image" alt="图片预览" /><LoaderCircle class="spin" v-else />
      </div>
    </Modal>
    <Modal v-if="ui.about" title="BQShell · 使用帮助" :width="620" @close="ui.about = false">
      <div class="padded stack scroll selectable">
        <h3>BQShell 0.1.0</h3>
        <p>
          独立实现的 macOS 终端和文件传输工具。快速连接支持 user@host:port。右键标签可克隆、重命名和编辑连接。
        </p>
        <h3>终端与命令输入</h3>
        <p>
          单按 Ctrl 在终端与命令框间切换，单按 Alt（⌥）调出历史。命令框中 Tab 补全路径，Shift + Enter 换行。⌘ +
          数字切换标签，⌘ + / − 调整终端字号。
        </p>
        <div class="shortcut-list">
          <div class="row spaced" v-for="(name, id) in actionNames" :key="id">
            <span>{{ name }}</span
            ><kbd>{{ readable(shortcuts[id]) }}</kbd>
          </div>
        </div>
        <h3>文件操作</h3>
        <p>
          双击打开目录、文本或图片。按 ⌘ 或 Shift
          多选，右键管理文件。在双栏之间拖放以传输。点文件路径旁的书签图标可收藏目录。
        </p>
        <p class="muted wrap">数据目录 {{ info.config }}</p>
      </div>
    </Modal>
  </main>
  <Overlay />
</template>
