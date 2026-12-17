<script setup lang="ts">
import { Terminal, type ITheme } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import { Unicode11Addon } from '@xterm/addon-unicode11'
import { SearchAddon } from '@xterm/addon-search'
import { SerializeAddon } from '@xterm/addon-serialize'
import '@xterm/xterm/css/xterm.css'
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { ArrowDown, ArrowUp, FileText, LoaderCircle, RefreshCw, Search, X } from '@lucide/vue'
import { api, copy, paste, savePath, clone } from '../bridge'
import {
  active,
  confirm,
  db,
  disconnect,
  ended,
  events,
  fail,
  menu,
  modal,
  offline,
  palette,
  reconnect,
  savedProfile,
  send,
  signal,
  toast,
  ui,
} from '../state'
import type { Tab } from '../types'
import { background as bg, terminalFont } from '../state'
const props = defineProps<{ tab: Tab }>()
const tab = props.tab
const el = ref<HTMLElement>(),
  input = ref<HTMLInputElement>()
let term: Terminal, fit: FitAddon, find: SearchAddon, serialize: SerializeAddon, ro: ResizeObserver
let disposed = false,
  reading = '',
  frame = 0
const search = ref(false),
  text = ref(''),
  match = ref(''),
  regex = ref(false),
  sensitive = ref(false)
const opts = computed(() => db.settings)
const theme = computed(() => {
  const p = palette.value,
    a = p.ansi_color
  return {
    background: bg.value ? '#00000000' : p.background_color,
    foreground: p.foreground_color,
    cursor: p.cursor_color,
    selectionBackground: p.selected_color,
    black: a[0],
    red: a[1],
    green: a[2],
    yellow: a[3],
    blue: a[4],
    magenta: a[5],
    cyan: a[6],
    white: a[7],
    brightBlack: a[8],
    brightRed: a[9],
    brightGreen: a[10],
    brightYellow: a[11],
    brightBlue: a[12],
    brightMagenta: a[13],
    brightCyan: a[14],
    brightWhite: a[15],
  } satisfies ITheme
})
function settings() {
  return {
    fontSize: Math.max(8, Math.min(44, opts.value.fontSize)),
    fontFamily: `"${terminalFont.value}", "${opts.value.cnFont}", monospace`,
    lineHeight: opts.value.lineHeight,
    scrollback: opts.value.scrollback,
    cursorStyle: opts.value.cursor,
    cursorBlink: opts.value.blink,
    theme: theme.value,
  }
}
function resize() {
  cancelAnimationFrame(frame)
  const measure = () => {
    if (disposed || !el.value?.offsetWidth || !el.value.offsetHeight) return
    try {
      fit.fit()
    } catch {
      return
    }
    tab.cols = term.cols
    tab.rows = term.rows
  }
  // WebKit can suspend animation frames while the window is occluded.
  if (document.hidden) measure()
  else frame = requestAnimationFrame(measure)
}
function focus() {
  if (!disposed && active.value === tab.id && !modal.value && el.value?.offsetWidth) {
    if (search.value) input.value?.focus()
    else term?.focus()
  }
}
function matchEvent(e: Event) {
  return (e as CustomEvent).detail === tab.id
}
function repaint() {
  if (!disposed && !document.hidden && el.value?.offsetWidth) {
    resize()
    term.refresh(0, term.rows - 1)
  }
}
function focusEvent(e: Event) {
  if (matchEvent(e)) {
    resize()
    focus()
  }
}
function openSearch(e?: Event) {
  if (e && !matchEvent(e)) return
  if (term.hasSelection()) text.value = term.getSelection().slice(0, 300)
  search.value = true
  nextTick(() => {
    input.value?.focus()
    input.value?.select()
    lookup()
  })
}
function closeSearch() {
  search.value = false
  find.clearDecorations()
  focus()
}
function lookup(prev = false) {
  if (!text.value) {
    match.value = ''
    find.clearDecorations()
    return
  }
  const cfg = {
    caseSensitive: sensitive.value,
    regex: regex.value,
    decorations: {
      matchBackground: '#9c7427',
      matchOverviewRuler: '#f3bc52',
      activeMatchBackground: '#336bf3',
      activeMatchColorOverviewRuler: '#336bf3',
    },
  }
  try {
    if (!(prev ? find.findPrevious(text.value, cfg) : find.findNext(text.value, cfg))) match.value = '0/0'
  } catch {
    match.value = '表达式无效'
  }
}
function sendData(text: string, binary = false) {
  if (tab.status !== 'online') return
  void send(tab, text, binary).catch(fail)
}
function onData(data: string) {
  if (tab.profile.protocol !== 'local') {
    const seq: Record<string, string> = { vt: '\x1b[3~', del: '\x7f', bs: '\x08' }
    if (data === '\x7f') data = seq[tab.profile.backspace] || data
    else if (data === '\x1b[3~') data = seq[tab.profile.deleteKey] || data
  }
  sendData(data)
}
async function pasteText(value?: string) {
  const session = tab.session
  const data = value ?? (await paste())
  if (!data || tab.status !== 'online') return
  if (
    db.settings.warnPaste &&
    (/[\r\n]/.test(data) || data.length > 2048) &&
    !(await confirm(
      '确认粘贴到「' + tab.title + '」？',
      data,
      '粘贴',
    ))
  )
    return
  if (session !== tab.session || tab.status !== 'online') return fail('会话已变化，已取消粘贴')
  term.paste(data)
  focus()
}
function pasteEvent(e: ClipboardEvent) {
  e.preventDefault()
  e.stopPropagation()
  void pasteText(e.clipboardData?.getData('text/plain')).catch(fail)
}
function doCopy() {
  const s = term.getSelection()
  if (s) void copy(s).catch(fail)
}
function copyEvent(e: ClipboardEvent) {
  if (term.hasSelection()) {
    e.preventDefault()
    e.stopPropagation()
    doCopy()
  }
}
async function record() {
  const path = await api<string>('record', { session: tab.session, flag: !tab.log })
  tab.log = !tab.log
  toast((tab.log ? '开始记录到 ' : '日志已保存到 ') + path)
}
async function exportScreen(ansi = false) {
  const path = await savePath('terminal-' + Date.now() + (ansi ? '.ansi' : '.txt'))
  if (!path) return
  const b = term.buffer.active,
    lines: string[] = []
  if (!ansi) {
    for (let i = 0; i < b.length; i++) {
      const ln = b.getLine(i)
      if (ln?.isWrapped && lines.length) lines[lines.length - 1] += ln.translateToString(true)
      else lines.push(ln?.translateToString(true) || '')
    }
  }
  await api('export.text', { path, text: ansi ? serialize.serialize() : lines.join('\n') })
  toast('已导出终端记录')
}
function mouse(e: MouseEvent, action: string) {
  if (e.shiftKey) action = 'menu'
  if (action === 'paste') {
    void pasteText().catch(fail)
    return
  }
  if (action === 'copy') {
    doCopy()
    return
  }
  menu(e, [
    { name: '复制', run: doCopy, disabled: !term.hasSelection() },
    { name: '粘贴', run: () => pasteText(), disabled: tab.status !== 'online' },
    {
      name: '粘贴选中文本',
      run: () => pasteText(term.getSelection()),
      disabled: tab.status !== 'online' || !term.hasSelection(),
    },
    { name: '全选', run: () => term.selectAll() },
    { name: '查找…', run: () => openSearch() },
    {
      name: '清屏',
      run: () => {
        term.clear()
        focus()
      },
    },
    null,
    { name: tab.log ? '停止日志' : '记录终端输出', run: record, disabled: tab.status !== 'online' },
    { name: '导出为文本…', run: () => exportScreen() },
    { name: '导出为 ANSI…', run: () => exportScreen(true) },
    null,
    { name: '配色与背景…', run: () => (ui.preferences = 'themes') },
    { name: '连接设置', run: () => (ui.draft = clone(savedProfile(tab))) },
    {
      name: offline(tab) ? '重新连接' : '断开连接',
      run: () => (offline(tab) ? reconnect(tab) : disconnect(tab)),
    },
  ])
}
function context(e: MouseEvent) {
  e.preventDefault()
  mouse(e, opts.value.rightClick)
}
function middle(e: MouseEvent) {
  if (e.button === 1) {
    e.preventDefault()
    e.stopPropagation()
    mouse(e, opts.value.middleClick)
  }
}
let modifier = ''
function customKeys(e: KeyboardEvent) {
  if (e.type === 'keydown') {
    modifier = e.key === 'Alt' || e.key === 'Control' ? e.key : ''
    if (e.metaKey) {
      if (e.key === 'c' && term.hasSelection()) {
        e.preventDefault()
        doCopy()
        return false
      }
      if (e.key === 'v') {
        e.preventDefault()
        void pasteText().catch(fail)
        return false
      }
      if (e.key === 'a') {
        e.preventDefault()
        term.selectAll()
        return false
      }
      return false
    }
    if (e.key === 'Enter' && offline(tab)) {
      void reconnect(tab)
      return false
    }
  } else if (e.type === 'keyup' && e.key === modifier) {
    if (modifier === 'Control') signal('command', tab.id)
    else if (modifier === 'Alt') signal('history', tab.id)
    modifier = ''
  }
  return true
}
async function pump(session: string) {
  if (!session || reading === session || disposed) return
  reading = session
  try {
    await nextTick()
    if (disposed || session !== tab.session) return
    resize()
    focus()
    await api('resize', { session, cols: term.cols, rows: term.rows })
    while (!disposed && tab.session === session) {
      const r = await api<{ bytes: string; eof?: boolean; warning?: string }>('read', { session })
      if (r.eof) break
      if (disposed || session !== tab.session) return
      if (r.warning) {
        tab.log = false
        toast(r.warning, 'error')
      }
      if (!r.bytes) continue
      if (active.value !== tab.id) tab.unread = true
      const raw = atob(r.bytes),
        buf = new Uint8Array(raw.length)
      for (let i = 0; i < buf.length; i++) buf[i] = raw.charCodeAt(i)
      await new Promise<void>((resolve) => term.write(buf, () => resolve()))
    }
    if (!disposed) ended(tab, session)
  } catch (err) {
    if (!disposed) ended(tab, session, (err as Error).message)
  } finally {
    if (reading === session) reading = ''
  }
}
function terminalAction(e: Event) {
  if (!matchEvent(e)) return
  if (e.type === 'record') void record().catch(fail)
  if (e.type === 'export') void exportScreen().catch(fail)
  if (e.type === 'clear') term.clear()
}
onMounted(() => {
  term = new Terminal({
    ...settings(),
    allowProposedApi: true,
    allowTransparency: true,
    macOptionClickForcesSelection: true,
    macOptionIsMeta: false,
    convertEol: false,
    scrollOnUserInput: true,
    linkHandler: { activate() {}, allowNonHttpProtocols: false },
    screenReaderMode: false,
  })
  fit = new FitAddon()
  find = new SearchAddon()
  serialize = new SerializeAddon()
  term.loadAddon(fit)
  term.loadAddon(find)
  term.loadAddon(serialize)
  term.loadAddon(new Unicode11Addon())
  term.unicode.activeVersion = '11'
  term.open(el.value!)
  term.onData(onData)
  term.onBinary((b) => sendData(b, true))
  term.onResize(({ cols, rows }) => {
    tab.cols = cols
    tab.rows = rows
    if (tab.status === 'online') void api('resize', { session: tab.session, cols, rows }).catch(() => {})
  })
  term.onSelectionChange(() => {
    if (db.settings.copySelect && term.hasSelection()) doCopy()
  })
  term.parser.registerOscHandler(52, () => true)
  term.parser.registerOscHandler(7, (value) => {
    if (db.settings.autoCD && tab.profile.protocol === 'ssh') {
      try {
        const u = new URL(value)
        if (u.protocol === 'file:' && u.pathname.startsWith('/'))
          tab.remotePath = decodeURIComponent(u.pathname)
      } catch {}
    }
    return true
  })
  term.attachCustomKeyEventHandler(customKeys)
  find.onDidChangeResults((e) => {
    match.value = e.resultIndex + 1 + '/' + e.resultCount
  })
  ro = new ResizeObserver(resize)
  ro.observe(el.value!)
  resize()
  el.value!.addEventListener('paste', pasteEvent, true)
  el.value!.addEventListener('copy', copyEvent, true)
  el.value!.addEventListener('mousedown', middle, true)
  events.addEventListener('focus', focusEvent)
  document.addEventListener('visibilitychange', repaint)
  events.addEventListener('find', openSearch)
  for (const name of ['record', 'export', 'clear']) events.addEventListener(name, terminalAction)
  watch(
    settings,
    () => {
      term.options = settings()
      resize()
    },
    { deep: true },
  )
  watch(
    () => tab.status,
    (v, old) => {
      if (v === 'connecting' && old !== 'new') term.reset()
      if (v === 'online') void pump(tab.session)
    },
    { immediate: true },
  )
})
onUnmounted(() => {
  disposed = true
  ro?.disconnect()
  cancelAnimationFrame(frame)
  events.removeEventListener('focus', focusEvent)
  document.removeEventListener('visibilitychange', repaint)
  events.removeEventListener('find', openSearch)
  for (const name of ['record', 'export', 'clear']) events.removeEventListener(name, terminalAction)
  term?.dispose()
})
</script>
<template>
  <div class="term-pane" :style="{ background: palette.background_color }" @contextmenu="context">
    <div
      v-if="bg"
      class="term-wall"
      :style="{
        backgroundImage: 'url(' + bg + ')',
        opacity: opts.imageOpacity / 100,
        filter: 'blur(' + opts.imageBlur + 'px)',
      }"
    />
    <div ref="el" class="xterm-host" />
    <div class="term-search row" v-show="search">
      <Search /><input
        ref="input"
        v-model="text"
        @input="lookup()"
        placeholder="查找"
        @keydown.enter.prevent="lookup($event.shiftKey)"
        @keydown.esc="closeSearch"
      />
      <small>{{ match }}</small>
      <button
        class="icon"
        title="区分大小写"
        :class="{ chosen: sensitive }"
        @click="
          () => {
            sensitive = !sensitive
            lookup()
          }
        "
      >
        Aa
      </button>
      <button
        class="icon"
        title="正则表达式"
        :class="{ chosen: regex }"
        @click="
          () => {
            regex = !regex
            lookup()
          }
        "
      >
        .*
      </button>
      <button class="icon" @click="lookup(true)" title="上一个"><ArrowUp /></button
      ><button class="icon" @click="lookup()" title="下一个"><ArrowDown /></button
      ><button class="icon" @click="closeSearch"><X /></button>
    </div>
    <div v-if="tab.status === 'connecting'" class="terminal-message">
      <LoaderCircle class="spin" />正在连接 {{ tab.title }}<button @click="disconnect(tab)">取消</button>
    </div>
    <div v-else-if="offline(tab)" class="terminal-message offline">
      <div class="grow selectable wrap">
        <b>{{ tab.status === 'closed' ? '会话已断开' : '连接失败' }}</b> {{ tab.error }}
      </div>
      <button title="编辑连接" @click="ui.draft = clone(savedProfile(tab))"><FileText />设置</button>
      <button class="primary" @click="reconnect(tab)"><RefreshCw />重连 ↵</button>
    </div>
  </div>
</template>
