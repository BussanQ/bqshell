<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  ArrowDownUp,
  Cable,
  ChevronDown,
  ChevronUp,
  Command,
  Columns2,
  FolderOpen,
  History,
  LoaderCircle,
  RefreshCw,
  SquareTerminal,
  Unplug,
} from '@lucide/vue'
import {
  active,
  db,
  events,
  focusTab,
  savedProfile,
  reconnect,
  running,
  saveLater,
  signal,
  ssh,
  terminal,
  ui,
  disconnect,
} from '../state'
import type { Pane, Tab } from '../types'
import Welcome from './Welcome.vue'
import TerminalPane from './TerminalPane.vue'
import CommandBar from './CommandBar.vue'
import FilePane from './FilePane.vue'
const Transfers = defineAsyncComponent(() => import('./Transfers.vue'))
const Commands = defineAsyncComponent(() => import('./Commands.vue'))
const Forwards = defineAsyncComponent(() => import('./Forwards.vue'))
const props = defineProps<{ tab: Tab }>()
const t = props.tab
const visible = computed(() => t.id === active.value || t.id === ui.split)
const hasTerm = computed(() => terminal(t.profile))
const zoom = computed(() => ui.zoom && t.id === active.value && hasTerm.value)
const filesVisible = computed(() => visible.value && !zoom.value && t.bottom && t.pane === 'files')
const fileSession = ref('')
watch(
  () => [t.session, t.status, filesVisible.value],
  () => {
    if (t.status !== 'online' || !t.hasFiles) fileSession.value = ''
    else if (filesVisible.value) fileSession.value = t.session
  },
  { immediate: true },
)
const available = computed(() =>
  [
    { id: 'files', label: '文件', icon: FolderOpen, show: t.hasFiles },
    { id: 'commands', label: '快捷命令', icon: Command, show: hasTerm.value },
    { id: 'history', label: '历史', icon: History, show: hasTerm.value },
    { id: 'queue', label: '传输', icon: ArrowDownUp, show: true },
    { id: 'forward', label: '隧道', icon: Cable, show: ssh(t.profile) },
  ].filter((item) => item.show),
)
function setPane(id: string) {
  if (t.pane === id && hasTerm.value) t.bottom = !t.bottom
  else t.bottom = true
  t.pane = id as Pane
}
function toggle() {
  t.bottom = !t.bottom
  db.settings.bottomVisible = t.bottom
  saveLater()
}
watch(
  [() => t.hasFiles, () => t.pane, () => t.profile.protocol],
  () => {
    if (!available.value.some((item) => item.id === t.pane)) t.pane = available.value[0]?.id as Pane
  },
  { immediate: true },
)
function drag(e: PointerEvent) {
  const y = e.clientY,
    h = db.settings.bottomHeight
  const move = (ev: PointerEvent) =>
    (db.settings.bottomHeight = Math.min(innerHeight - 275, Math.max(136, h + y - ev.clientY)))
  function end() {
    window.removeEventListener('pointermove', move)
    window.removeEventListener('pointerup', end)
    saveLater()
  }
  window.addEventListener('pointermove', move)
  window.addEventListener('pointerup', end)
}
function cmd(e: Event) {
  if ((e as CustomEvent).detail !== t.id) return
  if (e.type === 'commands') {
    t.bottom = true
    t.pane = 'commands'
  }
  if (e.type === 'bottom' && hasTerm.value) toggle()
}
onMounted(() => {
  events.addEventListener('bottom', cmd)
  events.addEventListener('commands', cmd)
})
onUnmounted(() => {
  events.removeEventListener('bottom', cmd)
  events.removeEventListener('commands', cmd)
})
</script>
<template>
  <div
    class="session-view flex-pane"
    :class="{ focused: t.id === active, paired: !!ui.split }"
    @mousedown.capture="t.id !== active && focusTab(t.id, false)"
  >
    <Welcome v-if="t.status === 'new'" />
    <template v-else>
      <TerminalPane v-if="hasTerm" :visible="visible" :tab="t" />
      <div v-else-if="t.status !== 'online'" class="empty grow">
        <template v-if="t.status === 'connecting'"
          ><LoaderCircle class="spin" />正在连接 {{ t.title
          }}<button @click="disconnect(t)">取消</button></template
        >
        <template v-else
          ><Unplug />{{ t.error || '会话已断开' }}
          <div class="row">
            <button @click="ui.draft = savedProfile(t)">编辑</button
            ><button @click="reconnect(t)"><RefreshCw />重连</button>
          </div></template
        >
      </div>
      <CommandBar v-if="hasTerm" :visible="visible" :tab="t" />
      <div class="resize-row" v-if="!zoom && hasTerm && t.bottom" @pointerdown.prevent="drag" />
      <div class="pane-tabs" v-show="!zoom">
        <button
          v-for="item in available"
          :key="item.id"
          :title="item.label"
          :aria-label="item.label"
          :class="{ chosen: t.bottom && t.pane === item.id }"
          @click="setPane(item.id)"
        >
          <component :is="item.icon" /><span>{{ item.label }}</span
          ><em v-if="item.id === 'queue' && running.length" class="count">{{ running.length }}</em>
        </button>
        <div class="grow" />
        <button
          v-if="t.pane === 'files' && t.bottom && t.profile.protocol !== 'local'"
          class="icon"
          :class="{ on: db.settings.dualPane }"
          @click="
            () => {
              db.settings.dualPane = !db.settings.dualPane
              saveLater()
            }
          "
          title="本地与远程双栏"
        >
          <Columns2 />
        </button>
        <button
          class="icon"
          v-if="hasTerm"
          :class="{ on: t.command }"
          @click="t.command ? ((t.command = false), signal('focus', t.id)) : signal('command', t.id)"
          title="命令输入框 (Ctrl)"
        >
          <SquareTerminal />
        </button>
        <button v-if="hasTerm" class="icon" title="折叠或展开底栏" @click="toggle">
          <ChevronDown v-if="t.bottom" /><ChevronUp v-else />
        </button>
      </div>
      <div
        v-show="!zoom && t.bottom"
        class="bottom-pane flex-pane"
        :class="{ grow: !hasTerm }"
        :style="hasTerm ? { height: db.settings.bottomHeight + 'px' } : {}"
      >
        <div
          v-if="fileSession && fileSession === t.session"
          v-show="t.pane === 'files'"
          class="panes"
          :key="'file' + fileSession"
        >
          <FilePane
            v-if="t.profile.protocol === 'local' || db.settings.dualPane"
            :tab="t"
            local
            :dual="db.settings.dualPane"
            :visible="filesVisible"
          />
          <FilePane
            v-if="t.profile.protocol !== 'local'"
            :tab="t"
            :local="false"
            :dual="db.settings.dualPane"
            :visible="filesVisible"
          />
        </div>
        <Transfers v-if="t.pane === 'queue'" />
        <Commands v-else-if="t.pane === 'history' || t.pane === 'commands'" :tab="t" />
        <template v-else-if="t.status === 'online'">
          <Forwards v-if="t.pane === 'forward'" :key="t.session" :tab="t" />
        </template>
        <div class="empty mini grow" v-else-if="hasTerm">
          {{ t.status === 'connecting' ? '正在建立会话…' : '连接后可用' }}
        </div>
      </div>
    </template>
  </div>
</template>
