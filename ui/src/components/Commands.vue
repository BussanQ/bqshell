<script setup lang="ts">
import { computed, ref } from 'vue'
import { Copy, History, FolderPlus, Pencil, Play, Plus, Search, Trash2 } from '@lucide/vue'
import {
  addHistory,
  ask,
  clearHistory,
  confirm,
  db,
  events,
  fail,
  history,
  menu,
  saveLater,
  send,
  signal,
  terminal,
  toast,
} from '../state'
import { clone, copy, uid, shellQuote } from '../bridge'
import type { Snippet, Tab } from '../types'
import Modal from './Modal.vue'
const props = defineProps<{ tab: Tab }>()
const t = props.tab
const filter = ref(''),
  group = ref(''),
  draft = ref<Snippet>()
const groups = computed(() => [
  ...new Set(['默认分类', ...db.commandGroups, ...db.commands.map((c) => c.group)]),
])
const editor = ref<HTMLTextAreaElement>()
const parameterized = ref<Snippet>()
const values = ref<Record<string, string>>({})
const pattern = /\[p#([1-5])(?:[ \t]+([^\]\r\n]*))?\]/g
const fields = computed(() => {
  const result = new Map<string, string>()
  for (const m of (parameterized.value?.text || '').matchAll(pattern)) {
    if (!result.has(m[1])) result.set(m[1], m[2]?.trim() || '参数 ' + m[1])
  }
  return [...result].sort(([a], [b]) => a.localeCompare(b))
})
const rendered = computed(
  () => parameterized.value?.text.replace(pattern, (_, id) => values.value[id] || '') || '',
)
const quote = ref(false)
const expanded = computed(() =>
  quote.value
    ? parameterized.value?.text.replace(pattern, (_, id) => shellQuote(values.value[id] || '')) || ''
    : rendered.value,
)
function insert(index: number) {
  const el = editor.value
  if (!el || !draft.value) return
  const start = el.selectionStart
  el.setRangeText('[p#' + index + ' 参数名]', start, el.selectionEnd, 'end')
  draft.value.text = el.value
  el.focus()
  el.setSelectionRange(start + 5, start + 8)
}
async function category(rename = false) {
  const old = group.value
  const name = (await ask(rename ? '重命名分类' : '新建分类', '', rename ? old : ''))?.trim()
  if (!name || (rename && name === old)) return
  if (groups.value.includes(name)) return fail('分类名称已存在')
  if (rename) {
    for (const c of db.commands) if (c.group === old) c.group = name
    db.commandGroups = db.commandGroups.filter((x) => x !== old)
  }
  db.commandGroups.push(name)
  group.value = name
  saveLater()
}
async function removeCategory() {
  const old = group.value
  if (
    !old ||
    old === '默认分类' ||
    !(await confirm('删除分类「' + old + '」？', '其中的快捷命令将移入默认分类。', '删除', true))
  )
    return
  for (const c of db.commands) if (c.group === old) c.group = '默认分类'
  db.commandGroups = db.commandGroups.filter((x) => x !== old)
  group.value = ''
  saveLater()
}
const snippets = computed(() =>
  db.commands.filter((c) => (!group.value || c.group === group.value) && matches(c.name + ' ' + c.text)),
)
const canSend = computed(() => terminal(t.profile) && t.status === 'online')
const matches = (s: string) => s.toLowerCase().includes(filter.value.trim().toLowerCase())
function edit(c?: Snippet, text = '') {
  draft.value = c ? clone(c) : { id: uid(), name: '', text, group: group.value || '默认分类', enter: false }
}
function apply() {
  const c = draft.value!
  if (!c.text.trim()) return
  c.name = c.name.trim() || c.text.split('\n')[0].slice(0, 64)
  c.group = c.group.trim() || '默认分类'
  if (!groups.value.includes(c.group)) db.commandGroups.push(c.group)
  const i = db.commands.findIndex((x) => x.id === c.id)
  if (i < 0) db.commands.push(c)
  else db.commands[i] = c
  draft.value = undefined
  group.value = ''
  saveLater()
}
async function remove(c: Snippet) {
  if (await confirm('删除快捷命令「' + c.name + '」？', '', '删除', true)) {
    db.commands = db.commands.filter((x) => x.id !== c.id)
    saveLater()
  }
}
function fill(text: string, privateInput = false) {
  if (!canSend.value) {
    void copy(text)
    toast('已复制到剪贴板')
    return
  }
  t.command = true
  events.dispatchEvent(new CustomEvent('fill', { detail: { id: t.id, text, privateInput } }))
}
function prepare(c: Snippet, enter = c.enter) {
  if (!c.text.match(pattern)) {
    void run(c.text, enter)
    return
  }
  values.value = {}
  quote.value = false
  parameterized.value = { ...c, enter }
}
function applyParameters() {
  const text = expanded.value,
    enter = !!parameterized.value?.enter
  parameterized.value = undefined
  values.value = {}
  void run(text, enter, true)
}
async function run(text: string, enter: boolean, privateInput = false) {
  if (!enter || !canSend.value) {
    fill(text, privateInput)
    return
  }
  const session = t.session
  if (!(await confirm('在「' + t.title + '」执行命令？', text, '执行'))) return
  if (!canSend.value || session !== t.session) return fail('会话已变化，请重新执行')
  try {
    await send(t, text.replace(/\r?\n/g, '\r') + '\r')
    if (!privateInput) addHistory(text)
    signal('focus', t.id)
  } catch (e) {
    fail(e)
  }
}
async function clear() {
  if (await confirm('清空命令历史？', '', '清空', true)) clearHistory()
}
</script>
<template>
  <div class="flex-pane">
    <div class="toolbar slim">
      <div class="inline-field" style="width: 210px">
        <Search /><input v-model="filter" placeholder="搜索命令" />
      </div>
      <template v-if="t.pane === 'commands'">
        <select v-model="group" style="max-width: 160px">
          <option value="">所有分类</option>
          <option v-for="g in groups" :key="g">{{ g }}</option>
        </select>
        <button class="icon" @click="category()" title="新建分类"><FolderPlus /></button>
        <template v-if="group && group !== '默认分类'">
          <button class="icon" @click="category(true)" title="重命名分类"><Pencil /></button>
          <button class="icon" @click="removeCategory" title="删除分类"><Trash2 /></button>
        </template>
        <span class="grow" /><button @click="edit()"><Plus />添加命令</button>
      </template>
      <template v-else
        ><small>仅记录命令输入框和快捷命令</small><span class="grow" /><button
          @click="clear"
          :disabled="!history.length"
        >
          <Trash2 />清空
        </button></template
      >
    </div>
    <div class="scroll grow">
      <template v-if="t.pane === 'commands'">
        <div
          class="item-row command-item"
          v-for="c in snippets"
          :key="c.id"
          @dblclick="prepare(c, false)"
          @contextmenu="
            menu($event, [
              { name: '填入命令栏', run: () => prepare(c, false) },
              { name: '复制', run: () => copy(c.text) },
              { name: '编辑', run: () => edit(c) },
              { name: '删除', run: () => remove(c), danger: true },
            ])
          "
        >
          <small class="ellipsis" style="width: 105px">{{ c.group }}</small
          ><b class="ellipsis" style="width: 134px">{{ c.name }}</b
          ><code class="ellipsis grow" :title="c.text">{{ c.text }}</code>
          <button class="icon" title="编辑" @click="edit(c)"><Pencil /></button
          ><button class="icon" title="删除" @click="remove(c)"><Trash2 /></button>
          <button class="text-btn blue" @click="prepare(c)">
            <Play />{{ !canSend ? '复制' : c.enter ? '执行' : '填入' }}
          </button>
        </div>
        <div class="empty mini" v-if="!snippets.length">
          {{ filter ? '没有匹配的命令' : '把常用命令保存在这里，按分类调用'
          }}<button v-if="!filter" @click="edit()"><Plus />添加快捷命令</button>
        </div>
      </template>
      <template v-else>
        <div
          class="item-row command-item"
          v-for="line in history.filter(matches)"
          :key="line"
          @dblclick="fill(line)"
        >
          <History /><code class="grow ellipsis">{{ line }}</code>
          <button class="icon" @click="copy(line)" title="复制"><Copy /></button>
          <button class="icon" @click="edit(undefined, line)" title="保存为快捷命令"><Plus /></button>
          <button class="text-btn blue" @click="fill(line)">填入</button>
        </div>
        <div class="empty mini" v-if="!history.length">还没有发送过命令</div>
      </template>
    </div>
  </div>
  <Modal v-if="draft" title="快捷命令" :width="500" @close="draft = undefined">
    <div class="padded stack">
      <div class="fields-row">
        <label class="field">名称<input v-model="draft.name" autofocus /></label>
        <label class="field"
          >分类<input v-model="draft.group" list="commandGroups" /><datalist id="commandGroups">
            <option v-for="g in groups" :key="g">{{ g }}</option>
          </datalist></label
        >
      </div>
      <label class="field"
        >命令<textarea
          ref="editor"
          class="code"
          v-model="draft.text"
          rows="6"
          placeholder="支持多行，明文保存，请勿输入敏感信息"
        />
      </label>
      <div class="row">
        <small>插入参数</small><button v-for="n in 5" :key="n" @click="insert(n)">参数 {{ n }}</button>
      </div>
      <label class="check"><input type="checkbox" v-model="draft.enter" />确认后直接执行</label>
    </div>
    <template #footer
      ><button @click="draft = undefined">取消</button
      ><button class="primary" :disabled="!draft.text.trim()" @click="apply">保存</button></template
    >
  </Modal>
  <Modal
    v-if="parameterized"
    :title="parameterized.name + ' · 命令参数'"
    :width="510"
    @close="
      () => {
        parameterized = undefined
        values = {}
      }
    "
  >
    <div class="padded stack scroll">
      <label v-for="([id, name], i) in fields" :key="id" class="field"
        >{{ name }}
        <input v-model="values[id]" :autofocus="i === 0" autocomplete="off" spellcheck="false" />
      </label>
      <label class="check"><input type="checkbox" v-model="quote" />将每个参数用 Shell 单引号包裹</label>
      <small>预览 · 参数值不会记入快捷命令历史，执行前请核对展开结果。</small>
      <pre class="codebox wrap selectable">{{ expanded }}</pre>
    </div>
    <template #footer
      ><button
        @click="
          () => {
            parameterized = undefined
            values = {}
          }
        "
      >
        取消</button
      ><button
        v-if="canSend && parameterized.enter"
        @click="
          () => {
            if (parameterized) parameterized.enter = false
            applyParameters()
          }
        "
      >
        填入命令栏</button
      ><button class="primary" @click="applyParameters" :disabled="!expanded.trim()">
        {{ !canSend ? '复制' : parameterized.enter ? '继续确认' : '填入命令栏' }}
      </button></template
    >
  </Modal>
</template>
