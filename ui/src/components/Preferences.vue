<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  Archive,
  ArrowUpFromLine,
  Check,
  Copy,
  FileKey,
  FolderOpen,
  Keyboard,
  KeyRound,
  Network,
  Palette,
  Pencil,
  Plus,
  RefreshCw,
  Settings2,
  ShieldCheck,
  SquareTerminal,
  Trash2,
} from '@lucide/vue'
import { api, clone, copy, pick, reveal, savePath, uid } from '../bridge'
import { actionNames, defaultShortcuts, encodings, keySeq, readable } from '../palettes'
import { shortcut, tabShortcut } from '../shortcuts'
import { confirm, db, fail, info, palette, palettes, profiles, save, saveLater, toast, ui } from '../state'
import type { Host, Key, ProxyDef, Theme, Library } from '../types'
import { terminalFont, background } from '../state'
import Modal from './Modal.vue'
import MappingCenter from './MappingCenter.vue'
import { Cable } from '@lucide/vue'
const s = computed(() => db.settings)
const nav = [
  ['general', '通用', Settings2],
  ['terminal', '终端', SquareTerminal],
  ['themes', '配色与背景', Palette],
  ['shortcuts', '快捷键', Keyboard],
  ['keys', '密钥管理器', KeyRound],
  ['proxies', '代理服务器', Network],
  ['mappings', '端口映射', Cable],
  ['hosts', '主机指纹', ShieldCheck],
  ['backup', '导入与导出', Archive],
] as const
const fonts = ref<string[]>([]),
  hosts = ref<Host[]>([])
const proxy = ref<ProxyDef>(),
  secret = ref(''),
  persist = ref(false),
  editingKey = ref(''),
  keyFile = ref(''),
  keyKind = ref('ed25519'),
  busy = ref(false)
const editTheme = ref<Theme>(),
  capturing = ref(''),
  error = ref('')
const fontOptions = computed(() => [
  ...new Set(['Menlo', 'Monaco', 'SF Mono', 'PingFang SC', ...fonts.value]),
])
const paletteFilter = ref('')
const schemes = computed(() =>
  palettes.value.filter((p) => p.name.toLowerCase().includes(paletteFilter.value.toLowerCase())),
)
const controls = [
  { id: 'confirmClose', name: '关闭会话或退出前确认' },
  { id: 'tray', name: '关闭窗口后保留在菜单栏' },
  { id: 'autoSelect', name: '鼠标移入标签时自动切换' },
  { id: 'dualPane', name: '同时显示本地和远程文件' },
  { id: 'showHidden', name: '显示隐藏文件' },
  { id: 'resume', name: '保留中断传输的临时文件，重试时校验并续传' },
  { id: 'verify', name: '传输完成后比对完整文件内容' },
] as const
const options = [
  { id: 'blink', name: '光标闪烁' },
  { id: 'copySelect', name: '选择文本后自动复制' },
  { id: 'warnPaste', name: '粘贴多行或长文本前确认' },
  { id: 'autoCD', name: '使用远端 OSC 7 目录通知跟随 SSH 终端路径' },
  { id: 'completion', name: '在命令输入框提示历史和快捷命令' },
  { id: 'clearSend', name: '发送后清空命令输入框' },
  { id: 'appendCR', name: '发送命令时追加回车' },
  { id: 'ignoreBlank', name: '忽略命令中的空行' },
  { id: 'rememberHistory', name: '在本机明文保存命令输入框历史（最多 300 条）' },
] as const
function change() {
  if (!s.value.rememberHistory) db.history = []
  saveLater()
}
async function getHosts() {
  hosts.value = (await api<Host[]>('hosts')) || []
}
async function forget(h: Host) {
  if (
    !(await confirm(
      '移除已信任的指纹？',
      h.address + '\n' + h.fingerprint + '\n下次连接需要重新核对。',
      '移除',
      true,
    ))
  )
    return
  await api('host.forget', { host: h })
  await getHosts()
}
async function choose(field: 'image' | 'download') {
  const [path] = await pick({
    directory: field === 'download',
    title: field === 'download' ? '选择下载目录' : '选择本机背景图片',
  })
  if (path) {
    if (field === 'image') {
      await api('file.image', { session: 'local', path })
      s.value.libraryImage = ''
    }
    s.value[field] = path
    change()
  }
}
async function loadThemes() {
  const [path] = await pick({
    title: '选择配色 JSON、资源 JAR 或应用包',
  })
  if (!path) return
  const list = await api<Theme[]>('themes', { path })
  if (/\.(app|jar)$/.test(path)) {
    db.settings.library = await api<Library>('library.list', { path })
    db.settings.libraryImage = ''
  }
  db.settings.palettes = [
    ...db.settings.palettes.filter((p) => !list.find((v) => v.name === p.name)),
    ...list,
  ]
  toast('已读取 ' + list.length + ' 套终端配色')
  change()
}
function unlink() {
  if (s.value.library.fonts.includes(s.value.font)) s.value.font = 'Menlo'
  s.value.library = { path: '', fonts: [], images: [] }
  s.value.libraryImage = ''
  change()
}
async function chooseEditor() {
  const [path] = await pick({ title: '选择文本编辑器应用', path: '/Applications' })
  if (!path) return
  if (!path.toLowerCase().endsWith('.app')) return fail('请选择 .app 应用程序')
  s.value.editorApp = path
  change()
}
function saveTheme() {
  const item = editTheme.value!
  if (!item.name.trim()) return
  if (palettes.value.some((t) => t.name === item.name && !s.value.palettes.includes(t)))
    return fail('请为自定义配色使用新名称')
  s.value.palettes = [...s.value.palettes.filter((t) => t.name !== item.name), item]
  s.value.theme = item.name
  editTheme.value = undefined
  change()
}
async function delTheme() {
  if (!(await confirm('删除配色「' + s.value.theme + '」？', '', '删除', true))) return
  s.value.palettes = s.value.palettes.filter((x) => x.name !== s.value.theme)
  s.value.theme = '深海'
  change()
}
function editProxy(v?: ProxyDef) {
  proxy.value = v ? clone(v) : { id: uid(), name: '', type: 'socks5', host: '', port: 1080, user: '' }
  persist.value = !!v?.secretRef
  secret.value = ''
  error.value = ''
}
async function saveProxy() {
  if (!proxy.value || !proxy.value.host) return
  const v = proxy.value
  const old = clone(db.proxies)
  if (!v.name) v.name = v.host + ':' + v.port
  if (!v.port || v.port < 1 || v.port > 65535) {
    error.value = '无效的代理端口'
    return
  }
  const prior = old.find((x) => x.id === v.id)
  const same =
    prior && prior.host === v.host && prior.port === v.port && prior.type === v.type && prior.user === v.user
  if (v.user && persist.value && !secret.value && (!same || !v.secretRef)) {
    error.value = '请填写该代理的密码'
    return
  }
  const updates: Record<string, string> = {}
  if (!v.user || !persist.value) updates[v.id] = ''
  else if (secret.value) updates[v.id] = secret.value
  db.proxies = [...db.proxies.filter((x) => x.id !== v.id), clone(v)]
  busy.value = true
  try {
    await save(updates)
    proxy.value = undefined
    secret.value = ''
  } catch (e) {
    db.proxies = old
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
async function deleteProxy(v: ProxyDef) {
  if (s.value.mappings.some((r) => r.proxyId === v.id))
    return fail('有端口映射正在使用此代理，请先修改映射设置')
  if (profiles.value.some((p) => p.proxyId === v.id)) return fail('有连接正在使用此代理，请先修改连接设置')
  if (!(await confirm('删除代理「' + v.name + '」？', '', '删除', true))) return
  db.proxies = db.proxies.filter((p) => p.id !== v.id)
  await save()
}
async function key(mode: 'add' | 'new') {
  secret.value = ''
  error.value = ''
  const path =
    mode === 'new'
      ? await savePath('id_bqshell', info.home + '/.ssh', '为新密钥选择不重名的文件')
      : (await pick({ title: '选择 SSH 私钥', hidden: true, path: info.home + '/.ssh' }))[0]
  if (!path) return
  keyFile.value = path
  editingKey.value = mode
}
async function saveKey() {
  busy.value = true
  error.value = ''
  try {
    const k = await api<Key>(editingKey.value === 'new' ? 'key.generate' : 'key.info', {
      path: keyFile.value,
      password: secret.value,
      text: keyKind.value,
    })
    db.keys = [...db.keys.filter((v) => v.path !== k.path), k]
    await save()
    secret.value = ''
    editingKey.value = ''
    toast('已添加 ' + k.name)
    if (ui.draft && ui.draft.auth === 'key') toast('可在私钥文件下拉列表中选择此密钥')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
async function forgetKey(k: Key) {
  if (!(await confirm('从列表移除「' + k.name + '」？', '本机密钥文件和连接中的引用会保留。', '移除', true)))
    return
  db.keys = db.keys.filter((v) => v.path !== k.path)
  await save()
}
function startCapture(e: MouseEvent, id: string) {
  // WKWebView doesn't focus a button on mouse click, so keydown would stay on the dialog.
  const button = e.currentTarget as HTMLButtonElement
  button.focus({ preventScroll: true })
  capturing.value = id
}
function capture(e: KeyboardEvent, k: string) {
  if (!capturing.value || capturing.value !== k) return
  e.preventDefault()
  e.stopPropagation()
  if (['Alt', 'Control', 'Shift', 'Meta'].includes(e.key)) return
  if (!e.metaKey && !e.altKey && !(e.ctrlKey && e.shiftKey))
    return fail('请选择含 ⌘、Alt（⌥）或 Ctrl + Shift 的组合')
  const { value, matches } = shortcut(e)
  if (
    [
      'Meta+q',
      'Meta+c',
      'Meta+v',
      'Meta+x',
      'Meta+s',
      'Meta+a',
      'Meta+h',
      'Meta+m',
      'Meta+z',
      'Meta+Shift+z',
      'Meta+=',
      'Meta+-',
      'Meta+Shift++',
    ].includes(value) ||
    tabShortcut(e) ||
    (e.metaKey && e.code === 'Digit0') ||
    Object.entries(s.value.shortcuts).some(([name, b]) => name !== k && matches(b))
  )
    return fail('此组合已被占用')
  s.value.shortcuts[k] = value
  capturing.value = ''
  change()
}
watch(
  () => ui.preferences,
  () => {
    error.value = ''
    paletteFilter.value = ''
    capturing.value = ''
  },
)
onMounted(async () => {
  await getHosts()
  fonts.value = (await api<string[]>('native.fonts')) || []
})
</script>
<template>
  <Modal
    title="设置"
    :width="804"
    :layer="50"
    @close="
      () => {
        ui.preferences = ''
        change()
      }
    "
  >
    <template #icon><Settings2 /></template>
    <div class="split-dialog prefs">
      <nav class="rail">
        <button
          v-for="[id, label, icon] in nav"
          :key="id"
          :class="{ chosen: ui.preferences === id }"
          @click="ui.preferences = id"
        >
          <component :is="icon" />{{ label }}
        </button>
      </nav>
      <div class="padded scroll stack" @change="change">
        <template v-if="ui.preferences === 'general'">
          <h3>外观与窗口</h3>
          <div class="fields-row">
            <label class="field"
              >界面主题<select v-model="s.appearance">
                <option value="system">跟随系统</option>
                <option value="light">浅色</option>
                <option value="dark">深色</option>
              </select></label
            >
            <label class="field"
              >监控刷新间隔<select v-model.number="s.sampleRate">
                <option v-for="n in [2, 3, 5, 10, 30]" :value="n" :key="n">{{ n }} 秒</option>
              </select></label
            >
          </div>
          <label class="check" v-for="c in controls.slice(0, 3)" :key="c.id"
            ><input type="checkbox" v-model="s[c.id]" />{{ c.name }}</label
          >
          <hr />
          <h3>文件传输</h3>
          <label class="field"
            >下载目录
            <div class="row">
              <input v-model="s.download" :placeholder="info.home + '/Downloads'" class="grow" /><button
                @click="choose('download')"
              >
                <FolderOpen />浏览
              </button>
            </div></label
          >
          <label class="check" v-for="c in controls.slice(3)" :key="c.id"
            ><input type="checkbox" v-model="s[c.id]" />{{ c.name }}</label
          >
          <label class="field"
            >外部文本编辑器
            <div class="row">
              <input
                class="grow"
                readonly
                :value="s.editorApp"
                placeholder="系统文本编辑（TextEdit）"
              /><button @click="chooseEditor">选择应用</button
              ><button
                :disabled="!s.editorApp"
                @click="
                  () => {
                    s.editorApp = ''
                    change()
                  }
                "
              >
                重置
              </button>
            </div></label
          >
        </template>
        <template v-if="ui.preferences === 'terminal'">
          <h3>字体与缓冲区</h3>
          <div class="fields-row">
            <label class="field"
              >英文字体<select v-model="s.font">
                <optgroup v-if="s.library.fonts.length" label="本机资源库字体">
                  <option v-for="f in s.library.fonts" :key="f">{{ f }}</option>
                </optgroup>
                <option v-for="f in fontOptions" :key="f">{{ f }}</option>
              </select></label
            >
            <label class="field"
              >中文字体<select v-model="s.cnFont">
                <option v-for="f in fontOptions" :key="f">{{ f }}</option>
              </select></label
            >
            <label class="field"
              >字号<select v-model.number="s.fontSize">
                <option v-for="v in 35" :key="v">{{ v + 7 }}</option>
              </select></label
            >
          </div>
          <div
            class="codebox"
            :style="{
              fontFamily: terminalFont + ',' + s.cnFont,
              fontSize: s.fontSize + 'px',
              background: palette.background_color,
              color: palette.foreground_color,
            }"
          >
            终端预览 $ echo "Hello, world!"
          </div>
          <div class="fields-row">
            <label class="field"
              >行高<select v-model.number="s.lineHeight">
                <option v-for="v in [1, 1.1, 1.22, 1.3, 1.5, 1.8]" :key="v">{{ v }}</option>
              </select></label
            >
            <label class="field"
              >回滚行数<select v-model.number="s.scrollback">
                <option v-for="v in [1000, 5000, 10000, 50000, 100000]" :key="v">{{ v }}</option>
              </select></label
            >
            <label class="field"
              >光标<select v-model="s.cursor">
                <option value="block">方块</option>
                <option value="bar">竖线</option>
                <option value="underline">下划线</option>
              </select></label
            >
          </div>
          <hr />
          <h3>新连接默认设置</h3>
          <div class="fields-row">
            <label class="field"
              >编码<select v-model="s.encoding">
                <option v-for="x in encodings" :key="x">{{ x }}</option>
              </select></label
            >
            <label class="field" v-for="k in ['backspace', 'deleteKey'] as const" :key="k"
              >{{ k === 'backspace' ? 'Backspace' : 'Delete'
              }}<select v-model="s[k]">
                <option v-for="(n, id) in keySeq" :value="id" :key="id">{{ n }}</option>
              </select></label
            >
          </div>
          <div class="fields-row">
            <label v-for="k in ['middleClick', 'rightClick'] as const" :key="k" class="field"
              >{{ k === 'middleClick' ? '鼠标中键' : '鼠标右键'
              }}<select v-model="s[k]">
                <option value="menu">弹出菜单</option>
                <option value="paste">粘贴</option>
                <option value="copy">复制</option>
              </select></label
            >
          </div>
          <label class="check" v-for="c in options" :key="c.id"
            ><input type="checkbox" v-model="s[c.id]" />{{ c.name }}</label
          >
        </template>
        <template v-if="ui.preferences === 'themes'">
          <div class="row">
            <h3 class="grow">终端配色 · {{ palettes.length }}</h3>
            <button @click="loadThemes"><ArrowUpFromLine />读取配色与资源</button>
          </div>
          <div class="row" v-if="s.library.path">
            <small class="ellipsis grow" :title="s.library.path"
              >已关联 {{ s.library.fonts.length }} 款字体和
              {{ s.library.images.length }} 张背景，使用时从本机资源库读取</small
            ><button class="text-btn" @click="unlink">解除关联</button>
          </div>
          <div
            class="theme-sample"
            :style="{ background: palette.background_color, color: palette.foreground_color }"
          >
            <span :style="{ color: palette.ansi_color[2] }">user@server</span>
            <span :style="{ color: palette.ansi_color[4] }">~</span> $ ls -la
            <b :style="{ background: palette.cursor_color }">&nbsp;</b>
            <div><i v-for="(c, i) in palette.ansi_color" :key="i" :style="{ background: c }" /></div>
          </div>
          <div class="row">
            <input class="grow" placeholder="筛选配色" v-model="paletteFilter" /><button
              @click="
                editTheme = {
                  ...clone(palette),
                  name: s.palettes.some((t) => t.name === s.theme) ? s.theme : s.theme + ' 副本',
                }
              "
            >
              <Pencil />编辑
            </button>
            <button v-if="s.palettes.some((t) => t.name === s.theme)" @click="delTheme"><Trash2 /></button>
          </div>
          <div class="theme-grid scroll">
            <button
              v-for="p in schemes"
              :key="p.name"
              @click="
                () => {
                  s.theme = p.name
                  change()
                }
              "
              :class="{ chosen: s.theme === p.name }"
            >
              <i :style="{ background: p.background_color, color: p.foreground_color }">Aa</i
              ><span class="grow ellipsis">{{ p.name }}</span
              ><Check v-if="s.theme === p.name" />
            </button>
          </div>
          <hr />
          <h3>背景图片</h3>
          <div class="row">
            <img
              v-if="background"
              :src="background"
              style="width: 50px; height: 30px; border-radius: 5px; object-fit: cover"
              alt="当前背景"
            /><input
              class="grow"
              readonly
              :value="s.libraryImage || s.image"
              placeholder="未启用背景图片"
            /><button @click="choose('image')">选择图片</button
            ><button
              @click="
                () => {
                  s.image = ''
                  s.libraryImage = ''
                  change()
                }
              "
            >
              清除
            </button>
          </div>
          <div class="row" v-if="s.library.images.length">
            <button
              v-for="name in s.library.images"
              :key="name"
              :class="{ chosen: name === s.libraryImage }"
              @click="
                () => {
                  s.image = ''
                  s.libraryImage = name
                  change()
                }
              "
            >
              {{ name }}
            </button>
          </div>
          <div class="fields-row">
            <label class="field"
              >不透明度 {{ s.imageOpacity }}%<input
                type="range"
                min="0"
                max="100"
                v-model.number="s.imageOpacity"
            /></label>
            <label class="field"
              >模糊 {{ s.imageBlur }} px<input type="range" min="0" max="24" v-model.number="s.imageBlur"
            /></label>
          </div>
        </template>
        <template v-if="ui.preferences === 'shortcuts'">
          <div class="row">
            <h3 class="grow">快捷键</h3>
            <button
              @click="
                () => {
                  s.shortcuts = { ...defaultShortcuts }
                  change()
                }
              "
            >
              恢复默认
            </button>
          </div>
          <p class="muted">单击右侧按键后，按下包含 ⌘、Alt（⌥）或 Ctrl + Shift 的组合键。</p>
          <div class="item-row" v-for="(name, id) in actionNames" :key="id">
            <span class="grow">{{ name }}</span>
            <button @click="startCapture($event, id)" @blur="capturing = ''" @keydown="capture($event, id)">
              {{ capturing === id ? '请输入组合键' : readable(s.shortcuts[id]) }}
            </button>
          </div>
        </template>
        <template v-if="ui.preferences === 'keys'">
          <div class="row">
            <h3 class="grow">SSH 密钥</h3>
            <button @click="key('add')"><FolderOpen />添加已有私钥</button
            ><button class="primary" @click="key('new')"><Plus />生成密钥</button>
          </div>
          <p class="muted">仅记录密钥文件路径、公钥及指纹，私钥内容保留在原文件中。</p>
          <div v-if="!db.keys.length" class="empty"><FileKey />还没有添加密钥</div>
          <div v-for="k in db.keys" :key="k.path" class="item-row">
            <div class="grow selectable">
              <b>{{ k.name }}</b
              ><small class="wrap">{{ k.path }}</small
              ><small class="wrap code">{{ k.fingerprint }}</small>
            </div>
            <button
              class="icon"
              title="复制公钥"
              @click="
                () => {
                  copy(k.publicKey)
                  toast('已复制公钥')
                }
              "
            >
              <Copy /></button
            ><button class="icon" @click="reveal(k.path)" title="在访达中显示"><FolderOpen /></button
            ><button class="icon" title="移除" @click="forgetKey(k)"><Trash2 /></button>
          </div>
        </template>
        <template v-if="ui.preferences === 'proxies'">
          <div class="row">
            <h3 class="grow">代理服务器</h3>
            <button class="primary" @click="editProxy()"><Plus />添加代理</button>
          </div>
          <p class="muted">连接时从“代理与跳板机”选择。每个代理都可以被多个连接复用。</p>
          <div v-if="!db.proxies.length" class="empty"><Network />还没有添加代理</div>
          <div v-for="v in db.proxies" :key="v.id" class="item-row">
            <div class="grow">
              <strong>{{ v.name }}</strong
              ><small>{{ v.type.toUpperCase() }} · {{ v.host }}:{{ v.port }}</small>
            </div>
            <button @click="editProxy(v)"><Pencil />编辑</button
            ><button class="icon" @click="deleteProxy(v)"><Trash2 /></button>
          </div>
        </template>
        <MappingCenter v-if="ui.preferences === 'mappings'" />
        <template v-if="ui.preferences === 'hosts'">
          <div class="row">
            <h3 class="grow">已信任的 SSH 主机</h3>
            <button @click="getHosts"><RefreshCw />刷新</button>
          </div>
          <p class="muted">指纹变更时会拒绝连接。与管理员核对后，可编辑并保存对应连接以覆盖旧指纹，也可在此移除旧记录。</p>
          <div v-if="!hosts.length" class="empty"><ShieldCheck />暂无已信任的主机</div>
          <div v-for="h in hosts" :key="h.address" class="item-row">
            <div class="grow selectable">
              <strong>{{ h.address }}</strong
              ><small>{{ h.algorithm }}</small
              ><small class="wrap code">{{ h.fingerprint }}</small>
            </div>
            <button class="icon" @click="forget(h)" title="移除"><Trash2 /></button>
          </div>
        </template>
        <template v-if="ui.preferences === 'backup'">
          <h3>工作区数据</h3>
          <div class="codebox selectable">{{ info.config }}</div>
          <div class="row">
            <button @click="reveal(info.config)"><FolderOpen />在访达中显示</button
            ><button
              @click="
                () => {
                  ui.importing = true
                  ui.preferences = ''
                }
              "
            >
              <Archive />导入与导出…
            </button>
          </div>
        </template>
      </div>
    </div>
  </Modal>
  <Modal
    v-if="proxy"
    :title="proxy.name ? '编辑代理' : '新建代理'"
    :width="456"
    :layer="60"
    @close="proxy = undefined"
  >
    <div class="padded stack">
      <div class="fields-row">
        <label class="field">名称<input v-model="proxy.name" autofocus /></label
        ><label class="field"
          >类型<select v-model="proxy.type">
            <option value="socks5">SOCKS5</option>
            <option value="http">HTTP CONNECT</option>
          </select></label
        >
      </div>
      <div class="fields-row">
        <label class="field grow">主机<input v-model.trim="proxy.host" /></label
        ><label class="field">端口<input type="number" v-model.number="proxy.port" /></label>
      </div>
      <div class="fields-row">
        <label class="field">用户名<input v-model="proxy.user" /></label
        ><label class="field"
          >密码<input
            type="password"
            v-model="secret"
            @input="persist = true"
            :placeholder="proxy.secretRef ? '已保存，留空沿用' : '可选'"
        /></label>
      </div>
      <label class="check"><input type="checkbox" v-model="persist" />在本机加密保存代理密码</label>
      <p class="muted" v-if="proxy.user && !persist">未保存密码时，连接前会询问代理密码。</p>
      <p v-if="error" class="danger">{{ error }}</p>
    </div>
    <template #footer
      ><button @click="proxy = undefined">取消</button
      ><button class="primary" :disabled="busy || !proxy.host" @click="saveProxy">保存</button></template
    >
  </Modal>
  <Modal
    v-if="editingKey"
    :title="editingKey === 'new' ? '生成 SSH 密钥' : '添加私钥'"
    :width="464"
    :layer="60"
    @close="editingKey = ''"
  >
    <div class="padded stack">
      <span class="wrap selectable">{{ keyFile }}</span>
      <label class="field" v-if="editingKey === 'new'"
        >密钥类型<select v-model="keyKind">
          <option value="ed25519">Ed25519</option>
          <option value="rsa">RSA 4096</option>
        </select></label
      >
      <label class="field"
        >私钥口令<input v-model="secret" type="password" autocomplete="new-password" placeholder="可选"
      /></label>
      <p v-if="editingKey === 'new' && !secret" class="warning">
        留空时，私钥将以未加密的形式保存在所选位置。
      </p>
      <p class="danger wrap" v-if="error">{{ error }}</p>
    </div>
    <template #footer
      ><button @click="editingKey = ''">取消</button
      ><button class="primary" :disabled="busy" @click="saveKey">确定</button></template
    >
  </Modal>
  <Modal v-if="editTheme" title="编辑配色" :width="550" :layer="60" @close="editTheme = undefined">
    <div class="padded stack">
      <label class="field">名称<input v-model="editTheme.name" /></label>
      <div
        class="row"
        v-for="(label, key) in {
          background_color: '背景',
          foreground_color: '文字',
          cursor_color: '光标',
          selected_color: '选区',
        }"
        :key="key"
      >
        <span class="grow">{{ label }}</span
        ><input type="color" v-model="editTheme[key]" />
      </div>
      <div class="row" v-for="start in [0, 8]" :key="start">
        <span class="grow">ANSI {{ start }}–{{ start + 7 }}</span
        ><input type="color" v-for="n in 8" :key="n" v-model="editTheme.ansi_color[start + n - 1]" />
      </div>
    </div>
    <template #footer
      ><button @click="editTheme = undefined">取消</button
      ><button class="primary" @click="saveTheme">保存</button></template
    >
  </Modal>
</template>
