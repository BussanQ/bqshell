<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { ChevronDown, History, ListChecks, Send, Settings2, TerminalSquare, X } from '@lucide/vue'
import { cacheDirectory, listDirectory } from '../directories'
import { sshEndpoint } from '../bridge'
import { onModifierTap } from '../shortcuts'
import {
  addHistory,
  confirm,
  db,
  events,
  fail,
  history,
  menu,
  saveLater,
  send,
  signal,
  tabs,
  terminal,
  toast,
} from '../state'
import type { Tab, Entry } from '../types'
const props = defineProps<{ tab: Tab; visible: boolean }>()
const t = props.tab
const value = ref(''),
  field = ref<HTMLTextAreaElement>(),
  show = ref(''),
  pos = ref(0),
  names = ref<string[]>([]),
  prefix = ref('')
const others = computed(() =>
  tabs.filter((x) => x.status === 'online' && x.id !== t.id && terminal(x.profile)),
)
const targets = ref<string[]>([])
function targetLabel(tab: Tab) {
  const { user, host, port } = tab.profile
  const addr = host ? (user ? user + '@' : '') + sshEndpoint(host, port) : tab.profile.device
  return tabs.indexOf(tab) + 1 + ' · ' + tab.title + (addr ? '  ' + addr : '')
}
let privateInput = false
let completionRequest = 0
const cache = new Map<string, { when: number; entries: Pick<Entry, 'name' | 'dir'>[] }>()
const suffix = ref('')
function invalidate() {
  completionRequest++
  cache.clear()
}
watch(() => t.pathTick, invalidate)
watch(
  () => props.visible,
  (visible) => {
    if (!visible) invalidate()
  },
)
onUnmounted(invalidate)
watch(
  () => t.session,
  () => {
    invalidate()
    show.value = ''
    targets.value = []
    value.value = ''
    privateInput = false
  },
)
function options(e: MouseEvent) {
  const s = db.settings
  const toggle = (k: 'clearSend' | 'appendCR' | 'completionHidden' | 'ignoreBlank', text: string) => ({
    name: (s[k] ? '✓ ' : '') + text,
    run: () => {
      s[k] = !s[k]
      saveLater()
    },
  })
  menu(e, [
    toggle('clearSend', '发送后清空'),
    toggle('appendCR', '末尾添加回车'),
    toggle('ignoreBlank', '忽略空行'),
    null,
    toggle('completionHidden', '补全隐藏文件和目录'),
    {
      name: '清空路径缓存',
      run: () => {
        invalidate()
        toast('已清空本会话的路径缓存')
      },
    },
    ...[0, 3, 10, 30, 60].map((n) => ({
      name: (s.completionSeconds === n ? '✓ ' : '') + (n ? '路径缓存 ' + n + ' 秒' : '不缓存路径'),
      run: () => {
        s.completionSeconds = n
        invalidate()
        saveLater()
      },
    })),
  ])
}
const selected = computed(() => others.value.filter((x) => targets.value.includes(x.session)))
const completions = computed(() => {
  if (show.value === 'path') return names.value
  if (show.value === 'history') return history.value.filter((v) => v.includes(value.value)).slice(0, 40)
  if (show.value !== 'hint' || !value.value) return []
  return [...new Set([...history.value, ...db.commands.map((x) => x.text)])]
    .filter((v) => v.startsWith(value.value) && v !== value.value)
    .slice(0, 7)
})
function focus() {
  nextTick(() => field.value?.focus())
}
function hide() {
  show.value = ''
  signal('focus', t.id)
}
function event(e: Event) {
  const evt = e as CustomEvent
  if (evt.type === 'fill') {
    if (evt.detail.id !== t.id) return
    show.value = ''
    if (evt.detail.insert && field.value) {
      const f = field.value
      const before = value.value.slice(0, f.selectionStart)
      const after = value.value.slice(f.selectionEnd)
      const part = before + (/\S$/.test(before) ? ' ' : '') + evt.detail.text
      value.value = part + (/^\S/.test(after) ? ' ' : '') + after
      t.command = true
      focus()
      nextTick(() => f.setSelectionRange(part.length, part.length))
      return
    }
    privateInput = !!evt.detail.privateInput
    value.value = evt.detail.text
    t.command = true
    focus()
    nextTick(() => field.value?.setSelectionRange(value.value.length, value.value.length))
    return
  }
  if (evt.detail !== t.id) return
  t.command = true
  show.value = evt.type === 'history' ? 'history' : ''
  pos.value = 0
  focus()
}
async function submit() {
  let data = value.value.replaceAll('\r\n', '\n')
  if (!data.trim()) return
  if (db.settings.ignoreBlank)
    data = data
      .split('\n')
      .filter((v) => v.trim())
      .join('\n')
  const recipients = [t, ...selected.value]
  const sessions = recipients.map((x) => x.session)
  if (
    (recipients.length > 1 || data.includes('\n')) &&
    !(await confirm(
      '发送到 ' + recipients.length + ' 个会话？',
      recipients.map(targetLabel).join('\n') + '\n\n' + data,
      '发送',
    ))
  )
    return
  if (recipients.some((x, i) => x.status !== 'online' || x.session !== sessions[i])) {
    return fail('目标会话已变化，命令未发送，请重新选择')
  }
  try {
    const text = data.replaceAll('\n', '\r') + (db.settings.appendCR ? '\r' : '')
    await Promise.all(recipients.map((x) => send(x, text)))
    if (!privateInput) addHistory(data)
    show.value = ''
    if (db.settings.clearSend || privateInput) {
      value.value = ''
      privateInput = false
    }
    focus()
  } catch (e) {
    fail(e)
  }
}
function choose(i: number) {
  if (!completions.value[i]) return
  const path = show.value === 'path'
  if (!path) privateInput = false
  const part = (path ? prefix.value : '') + completions.value[i]
  const tail = path ? suffix.value : ''
  value.value = part + (part.endsWith('/') && tail.startsWith('/') ? tail.slice(1) : tail)
  show.value = ''
  focus()
  nextTick(() => field.value?.setSelectionRange(part.length, part.length))
}
async function complete() {
  if (completions.value.length) {
    choose(pos.value)
    return
  }
  if (!t.hasFiles) return
  const point = field.value?.selectionStart || 0
  const initial = value.value
  const before = initial.slice(0, point)
  const token = before.match(/(?:\\.|[^\s\\])*$/)?.[0] || ''
  const slash = token.lastIndexOf('/')
  const dir = token.slice(0, slash + 1)
  const raw = token.slice(slash + 1)
  const name = raw.replace(/\\(.)/g, '$1')
  const cwd = t.profile.protocol === 'local' ? t.localPath : t.remotePath
  const path = (dir.startsWith('/') || dir.startsWith('~') ? dir : (cwd || '~') + '/' + dir).replace(
    /\\(.)/g,
    '$1',
  )
  const request = ++completionRequest
  try {
    let list = cache.get(path)
    if (!list || Date.now() - list.when >= 1000 * db.settings.completionSeconds) {
      const data = await listDirectory(t.profile.protocol === 'local' ? 'local' : t.session, path)
      if (request !== completionRequest) return
      list = { when: Date.now(), entries: data.entries.map(({ name, dir }) => ({ name, dir })) }
      if (db.settings.completionSeconds && list.entries.length < 10000) {
        cacheDirectory(cache, path, list, (v) => v.entries.length, 24)
      }
    }
    if (value.value !== initial || point !== field.value?.selectionStart) return
    names.value = list.entries
      .filter(
        (f) =>
          f.name.startsWith(name) &&
          !/[\r\n]/.test(f.name) &&
          (db.settings.completionHidden || name.startsWith('.') || !f.name.startsWith('.')),
      )
      .slice(0, 60)
      .map((f) => f.name.replace(/([^a-zA-Z0-9_./\-\u4e00-\u9fff])/g, '\\$1') + (f.dir ? '/' : ''))
    prefix.value = before.slice(0, before.length - raw.length)
    suffix.value = initial.slice(field.value.selectionEnd)
    pos.value = 0
    show.value = 'path'
    if (names.value.length === 1) choose(0)
  } catch (e) {
    if (request === completionRequest) fail(e)
  }
}
function key(e: KeyboardEvent) {
  if (e.isComposing) return
  if (e.key === 'Escape') {
    show.value ? (show.value = '') : hide()
    return
  }
  if (e.key === 'Control') {
    onModifierTap(e, hide)
    return
  }
  if (e.key === 'Alt') {
    onModifierTap(e, () => {
      show.value = show.value === 'history' ? '' : 'history'
      pos.value = 0
    })
    return
  }
  if (e.key === 'Tab') {
    e.preventDefault()
    void complete()
    return
  }
  if (['ArrowUp', 'ArrowDown'].includes(e.key) && (!value.value.includes('\n') || show.value)) {
    e.preventDefault()
    if (!completions.value.length) {
      show.value = 'history'
      pos.value = 0
    } else
      pos.value =
        (pos.value + (e.key === 'ArrowDown' ? 1 : -1) + completions.value.length) % completions.value.length
    nextTick(() =>
      field.value?.parentElement?.querySelector('.suggest .chosen')?.scrollIntoView({ block: 'nearest' }),
    )
    return
  }
  if (e.key === 'Enter' && !e.shiftKey) {
    e.preventDefault()
    if (completions.value.length && ['history', 'path'].includes(show.value)) choose(pos.value)
    else void submit()
  }
}
onMounted(() => ['command', 'history', 'fill'].forEach((name) => events.addEventListener(name, event)))
onUnmounted(() => ['command', 'history', 'fill'].forEach((name) => events.removeEventListener(name, event)))
</script>
<template>
  <div class="command-bar" v-show="t.command">
    <TerminalSquare />
    <div class="grow" style="position: relative">
      <textarea
        ref="field"
        wrap="off"
        v-model="value"
        :rows="Math.min(5, value.split('\n').length)"
        placeholder="输入命令 · Enter 发送，Shift + Enter 换行，Tab 补全"
        spellcheck="false"
        @input="
          () => {
            show = db.settings.completion ? 'hint' : ''
            pos = 0
          }
        "
        @keydown="key"
        @blur="show !== 'targets' && (show = '')"
      />
      <div
        class="popup suggest"
        v-if="completions.length || show === 'history' || show === 'path'"
        @mousedown.prevent
      >
        <button v-for="(item, i) in completions" :key="i" :class="{ chosen: pos === i }" @click="choose(i)">
          {{ item }}
        </button>
        <span class="muted" v-if="!completions.length">暂无匹配项</span>
      </div>
    </div>
    <button
      class="icon"
      title="命令历史 (Alt)"
      @mousedown.prevent
      @click="
        () => {
          show = 'history'
          pos = 0
          focus()
        }
      "
    >
      <History />
    </button>
    <button class="icon" title="命令选项与路径缓存" @click="options"><Settings2 /></button>
    <div class="target-wrap" v-if="others.length">
      <button
        class="text-btn"
        title="选择同时发送的会话"
        :class="{ chosen: selected.length }"
        @click="show = show === 'targets' ? '' : 'targets'"
      >
        <ListChecks /><span v-if="selected.length" class="count">{{ selected.length + 1 }}</span
        ><span class="full-label">{{ selected.length ? '个会话' : '当前会话' }}</span
        ><ChevronDown class="full-label" />
      </button>
      <div v-if="show === 'targets'" class="popup targets">
        <div class="row">
          <strong class="grow">同时发送给</strong><button class="icon" @click="show = ''"><X /></button>
        </div>
        <label class="check"
          ><input type="checkbox" checked disabled /><span class="wrap"
            >{{ targetLabel(t) }}（当前）</span
          ></label
        >
        <label class="check" v-for="x in others" :key="x.session"
          ><input type="checkbox" :value="x.session" v-model="targets" /><span class="wrap">{{
            targetLabel(x)
          }}</span></label
        >
        <hr />
        <button @click="targets = selected.length ? [] : others.map((x) => x.session)">
          {{ selected.length ? '仅当前会话' : '选择全部' }}
        </button>
      </div>
    </div>
    <button
      class="primary"
      title="发送命令 (Enter)"
      :disabled="t.status !== 'online' || !value.trim()"
      @click="submit"
    >
      <Send /><span class="full-label">发送</span>
    </button>
    <button
      class="icon"
      title="隐藏命令输入框"
      @click="
        () => {
          t.command = false
          hide()
        }
      "
    >
      <X />
    </button>
  </div>
</template>
