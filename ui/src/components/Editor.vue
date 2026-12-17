<script setup lang="ts">
import { nextTick, onMounted, onUnmounted, ref } from 'vue'
import { EditorView, keymap, lineNumbers, highlightActiveLine, drawSelection } from '@codemirror/view'
import { EditorState } from '@codemirror/state'
import { defaultKeymap, history, historyKeymap, indentWithTab } from '@codemirror/commands'
import { searchKeymap, openSearchPanel, search } from '@codemirror/search'
import { StreamLanguage, type StreamParser } from '@codemirror/language'
import { oneDark } from '@codemirror/theme-one-dark'
import { go } from '@codemirror/legacy-modes/mode/go'
import { json, javascript, typescript } from '@codemirror/legacy-modes/mode/javascript'
import { properties } from '@codemirror/legacy-modes/mode/properties'
import { python } from '@codemirror/legacy-modes/mode/python'
import { yaml } from '@codemirror/legacy-modes/mode/yaml'
import { toml } from '@codemirror/legacy-modes/mode/toml'
import { shell } from '@codemirror/legacy-modes/mode/shell'
import {
  Copy,
  Download,
  ExternalLink,
  FileText,
  LoaderCircle,
  RefreshCw,
  Save,
  Search,
} from '@lucide/vue'
import Modal from './Modal.vue'
import { api, basename, copy, savePath } from '../bridge'
import { confirm, db, events, fail, tabs, toast, ui } from '../state'
import type { DocumentData, FileTarget } from '../types'

const props = defineProps<{ target: FileTarget }>()
const target = props.target
const name = basename(target.path)
const ext = name.split('.').pop()!.toLowerCase()
const langs: Record<string, StreamParser<unknown>> = {
  js: javascript,
  ts: typescript,
  go,
  json,
  yaml,
  yml: yaml,
  sh: shell,
  bash: shell,
  zsh: shell,
  py: python,
  ini: properties,
  conf: properties,
  toml,
  properties,
}
const encodings = ['utf-8', 'gbk', 'gb18030', 'big5', 'shift-jis', 'iso-8859-1', 'utf-16le', 'utf-16be']
const doc = ref<DocumentData>(),
  encoding = ref('utf-8'),
  dirty = ref(false),
  busy = ref(false),
  error = ref(''),
  line = ref(1),
  col = ref(1)
const el = ref<HTMLElement>()
const external = ref<{ id: string; path: string; original: string }>()
let view: EditorView | undefined,
  closed = false
async function load() {
  if (busy.value) return
  if (dirty.value && !(await confirm('重新读取文件？', '尚未保存的更改将丢失。', '重新读取', true))) {
    encoding.value = doc.value?.encoding || 'utf-8'
    return
  }
  busy.value = true
  error.value = ''
  try {
    const d = await api<DocumentData>('file.read', { ...target, encoding: encoding.value })
    if (closed) return
    doc.value = d
    encoding.value = d.encoding
    await nextTick()
    view?.destroy()
    const lang = langs[ext]
    view = new EditorView({
      parent: el.value,
      state: EditorState.create({
        doc: d.text,
        extensions: [
          lineNumbers(),
          history(),
          drawSelection(),
          highlightActiveLine(),
          oneDark,
          search({ top: true }),
          ...(lang ? [StreamLanguage.define(lang)] : []),
          keymap.of([
            {
              key: 'Mod-s',
              run: () => {
                void save()
                return true
              },
            },
            indentWithTab,
            ...defaultKeymap,
            ...historyKeymap,
            ...searchKeymap,
          ]),
          EditorView.updateListener.of((update) => {
            const pos = update.state.selection.main.head,
              ln = update.state.doc.lineAt(pos)
            line.value = ln.number
            col.value = pos - ln.from + 1
            if (update.docChanged) dirty.value = true
          }),
        ],
      }),
    })
    dirty.value = false
    view.focus()
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
async function save() {
  if (!doc.value || !view || busy.value || !dirty.value) return
  if (
    doc.value.lineEnding === 'mixed' &&
    !(await confirm('统一换行格式？', '原文件包含多种换行符，保存后将使用 LF。', '保存'))
  )
    return
  const text = view.state.doc.toString()
  busy.value = true
  error.value = ''
  try {
    const result = await api<DocumentData>('file.write', { ...target, document: { ...doc.value, text } })
    doc.value = result
    dirty.value = view.state.doc.toString() !== text
    const t = tabs.find((v) => v.id === target.tabId)
    if (t) t.pathTick++
    toast('已保存 ' + name)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
async function download() {
  const path = await savePath(name + '.txt')
  if (path) await api('export.text', { path, text: view?.state.doc.toString() || '' })
}
async function launch() {
  if (!view || busy.value) return
  if (!external.value) {
    const app = basename(db.settings.editorApp || '文本编辑')
    if (
      !(await confirm(
        '使用「' + app + '」编辑副本？',
        '将在本机创建 UTF-8 文本副本。请在外部应用保存后回到这里，点“读回修改”检查内容，确认无误后再保存到原文件。',
        '打开副本',
      ))
    )
      return
  }
  busy.value = true
  try {
    if (!external.value) {
      const original = view.state.doc.toString()
      const temp = await api<{ id: string; path: string }>('draft.create', {
        path: target.path,
        text: original,
      })
      external.value = { ...temp, original }
    }
    await api('native.editor', { path: external.value.path, editor: db.settings.editorApp })
  } finally {
    busy.value = false
  }
}
async function readBack() {
  if (!external.value || !view || busy.value) return
  busy.value = true
  try {
    const text = await api<string>('draft.read', { id: external.value.id })
    const existing = view.state.doc.toString()
    if (text === existing) {
      external.value.original = text
      toast('副本和当前文本一致')
      return
    }
    if (
      existing !== external.value.original &&
      !(await confirm('用外部修改替换当前文本？', '内置编辑器中也有改动，替换后可用 ⌘Z 撤销。', '替换'))
    )
      return
    view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: text } })
    external.value.original = text
    view.focus()
    toast('修改已读回，确认后可保存到原文件')
  } finally {
    busy.value = false
  }
}
async function close() {
  if (busy.value) return
  if (external.value) {
    if (
      !(await confirm(
        '关闭编辑器并删除本机副本？',
        '外部编辑器尚未读回的修改' +
          (dirty.value ? '和当前未保存的更改' : '') +
          '将丢失。请先在外部应用关闭此副本。',
        '关闭并删除副本',
        true,
      ))
    )
      return
    await api('draft.close', { id: external.value.id }).catch(fail)
  } else if (
    dirty.value &&
    !(await confirm('放弃对「' + name + '」的修改？', '尚未保存的更改将丢失。', '放弃', true))
  )
    return
  ui.editor = null
}
function find() {
  if (view) openSearchPanel(view)
}
onMounted(() => {
  void load()
  events.addEventListener('find', find)
})
onUnmounted(() => {
  closed = true
  view?.destroy()
  events.removeEventListener('find', find)
})
</script>
<template>
  <Modal :title="name + (dirty ? ' •' : '')" :width="1050" :layer="65" locked @close="close">
    <template #icon><FileText /></template>
    <template #actions>
      <button :disabled="!doc || busy" @click="launch" :title="db.settings.editorApp || '文本编辑'">
        <ExternalLink />{{ external ? '打开副本' : '外部编辑' }}
      </button>
      <button v-if="external" :disabled="busy" @click="readBack">读回修改</button>
      <button class="icon" title="查找与替换" @click="find"><Search /></button>
      <button class="icon" title="重新读取" @click="load"><RefreshCw /></button>
      <button class="icon" title="导出本地 UTF-8 文本" :disabled="!doc" @click="download">
        <Download />
      </button>
      <button class="primary" :disabled="!dirty || busy" @click="save"><Save />保存 ⌘S</button>
    </template>
    <div class="toolbar slim">
      <span class="ellipsis selectable grow" :title="target.path">{{ target.path }}</span
      ><button class="icon" @click="copy(target.path)" title="复制路径"><Copy /></button>
      <select v-model="encoding" @change="load" :disabled="busy">
        <option v-for="x in encodings" :key="x">{{ x }}</option>
      </select>
    </div>
    <div v-if="error" class="warning wrap selectable" style="margin: 8px">{{ error }}</div>
    <div ref="el" class="code-editor"></div>
    <template #footer>
      <span class="muted grow"
        >第 {{ line }} 行，第 {{ col }} 列 · {{ doc?.lineEnding.toUpperCase() }}
        {{ doc?.bom ? ' · BOM' : '' }}</span
      >
      <LoaderCircle class="spin" v-if="busy" /><button @click="close">关闭</button>
    </template>
  </Modal>
</template>
