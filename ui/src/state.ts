import { computed, nextTick, reactive, ref, shallowRef, toRaw, watch } from 'vue'
import { api, clone, on, uid } from './bridge'
import { builtins, defaultShortcuts } from './palettes'
import type {
  FileTarget,
  HostChange,
  Info,
  Job,
  Preferences,
  Profile,
  Prompt,
  Protocol,
  State,
  Tab,
  Transfer,
} from './types'

const defaults: Preferences = {
  appearance: 'system',
  tray: false,
  confirmClose: true,
  autoSelect: false,
  sideWidth: 232,
  bottomHeight: 250,
  sideVisible: true,
  bottomVisible: true,
  download: '',
  showHidden: false,
  dualPane: false,
  verify: false,
  resume: true,
  font: 'Menlo',
  cnFont: 'PingFang SC',
  fontSize: 14,
  scrollback: 10000,
  lineHeight: 1.22,
  cursor: 'block',
  blink: true,
  theme: '深海',
  palettes: [],
  image: '',
  imageOpacity: 24,
  imageBlur: 2,
  editorApp: '',
  library: { path: '', images: [], fonts: [] },
  libraryImage: '',
  mappings: [],
  rightClick: 'menu',
  middleClick: 'paste',
  copySelect: false,
  warnPaste: true,
  rememberHistory: false,
  clearSend: true,
  appendCR: true,
  ignoreBlank: true,
  completion: true,
  autoCD: false,
  completionSeconds: 3,
  completionHidden: false,
  expandedFolders: [],
  closeManager: true,
  encoding: 'UTF-8',
  backspace: 'bs',
  deleteKey: 'vt',
  sampleRate: 3,
  shortcuts: { ...defaultShortcuts },
}
export const db = reactive<State>({
  version: 1,
  profiles: [],
  folders: [],
  proxies: [],
  keys: [],
  commands: [],
  commandGroups: [],
  history: [],
  localBookmarks: [],
  settings: clone(defaults),
})
export const pref = computed(() => db.settings)
export const palettes = computed(() => [...builtins, ...db.settings.palettes])
export const palette = computed(() => palettes.value.find((t) => t.name === db.settings.theme) || builtins[0])
export const background = ref(''),
  terminalFont = ref('Menlo')
function watchResources() {
  // All terminal tabs share a single decoded resource and a single font face.
  let face: FontFace | undefined,
    serial = 0
  watch(
    () => [db.settings.font, db.settings.library.path],
    async ([font, path], _, cleanup) => {
      let expired = false
      cleanup(() => (expired = true))
      if (face) {
        document.fonts.delete(face)
        face = undefined
      }
      if (!path || !db.settings.library.fonts.includes(font)) {
        terminalFont.value = font
        return
      }
      terminalFont.value = 'Menlo'
      try {
        const base64 = await api<string>('library.asset', { path, id: font, text: 'font' })
        if (expired) return
        const data = Uint8Array.from(atob(base64), (c) => c.charCodeAt(0))
        const loaded = await new FontFace('BQShellMono' + ++serial, data.buffer).load()
        if (expired) return
        document.fonts.add(loaded)
        face = loaded
        terminalFont.value = loaded.family
      } catch (e) {
        if (!expired) fail(e)
      }
    },
    { immediate: true },
  )
  watch(
    () => [db.settings.image, db.settings.libraryImage, db.settings.library.path],
    async ([path, wall, source], _, cleanup) => {
      let expired = false
      cleanup(() => (expired = true))
      background.value = ''
      if (!path && !wall) return
      try {
        const url = wall
          ? await api<string>('library.asset', { path: source, text: 'image', id: wall })
          : await api<string>('file.image', { path, session: 'local' })
        if (!expired) background.value = url
      } catch (e) {
        if (!expired) fail(e)
      }
    },
    { immediate: true },
  )
}
export const info = reactive<Info>({ home: '', config: '', user: '', shell: '' })
export const ready = ref(false),
  fatal = ref('')
export const tabs = reactive<Tab[]>([])
export const active = ref('')
export const current = computed(() => tabs.find((t) => t.id === active.value) || tabs[0])
export const profiles = computed(() => db.profiles.filter((p) => !p.deleted))
export const ui = reactive({
  manager: false,
  preferences: '',
  system: '',
  about: false,
  importing: false,
  sync: false,
  mappingCount: 0,
  side: 'monitor',
  zoom: false,
  split: '',
  menu: '',
  draft: null as Profile | null,
  editor: null as FileTarget | null,
  preview: null as FileTarget | null,
  focusSettings: false,
})
export const offline = (t: Tab) => t.status === 'error' || t.status === 'closed'
export const terminal = (p: Profile) => !['ftp', 'sftp'].includes(p.protocol)
export const ssh = (p: Profile) => p.protocol === 'ssh' || p.protocol === 'sftp'
export const modal = computed(
  () =>
    !!(
      ui.manager ||
      ui.draft ||
      ui.preferences ||
      ui.system ||
      ui.about ||
      ui.importing ||
      ui.editor ||
      ui.preview ||
      questions.length ||
      dialog.value
    ),
)
export const toasts = reactive<{ id: string; message: string; type: string }[]>([])
export function toast(message: string, type = 'info') {
  const id = uid()
  toasts.push({ id, message, type })
  if (toasts.length > 4) toasts.shift()
  window.setTimeout(
    () => {
      const i = toasts.findIndex((t) => t.id === id)
      if (i >= 0) toasts.splice(i, 1)
    },
    type === 'error' ? 7000 : 3000,
  )
}
export function fail(error: unknown) {
  toast(error instanceof Error ? error.message : String(error), 'error')
}
export const questions = reactive<Prompt[]>([])
const pendingSecrets = new Map<string, string>()
const binding = (p: Profile) =>
  JSON.stringify([p.id, p.protocol, p.host, p.port, p.user, p.auth, p.keyPath, p.tls])
export function savedLogin(session: string) {
  const profile = tabs.find((t) => t.session === session && t.status === 'connecting' && !t.once)?.profile
  return profile && profiles.value.find((x) => binding(x) === binding(profile))
}
export function rememberLogin(prompt: Prompt, value: string) {
  if (prompt.canStore && value && savedLogin(prompt.session)) pendingSecrets.set(prompt.session, value)
}
export const dialog = shallowRef<{
  title: string
  body: string
  initial?: string
  ok: string
  danger: boolean
  resolve: (value: string | null) => void
} | null>(null)
export function ask(title: string, body = '', initial?: string, ok = '确定', danger = false) {
  return new Promise<string | null>((resolve) => {
    if (dialog.value) {
      resolve(null)
      return
    }
    dialog.value = { title, body, initial, ok, danger, resolve }
  })
}
export async function confirm(title: string, body = '', ok = '确定', danger = false) {
  return (await ask(title, body, undefined, ok, danger)) !== null
}
export type MenuAction = { name: string; run: () => unknown; danger?: boolean; disabled?: boolean } | null
export const popup = shallowRef<{ x: number; y: number; actions: MenuAction[] } | null>(null)
export function menu(event: MouseEvent, actions: MenuAction[]) {
  event.preventDefault()
  event.stopPropagation()
  ui.menu = ''
  popup.value = { x: event.clientX, y: event.clientY, actions }
}
export const events = new EventTarget()
export function signal(action: string, id = active.value) {
  events.dispatchEvent(new CustomEvent(action, { detail: id }))
}
export const isOnline = (session: string) =>
  session === 'local' || tabs.some((t) => t.session === session && t.status === 'online')
export function fresh(protocol: Protocol = 'ssh'): Profile {
  return {
    id: uid(),
    protocol,
    name: '',
    host: '',
    port: { ssh: 22, sftp: 22, ftp: 21, telnet: 23, serial: 0, local: 0 }[protocol],
    user: '',
    folder: '',
    auth: 'password',
    keyPath: '',
    agentForward: false,
    encoding: db.settings.encoding,
    term: 'xterm-256color',
    locale: '',
    note: '',
    favorite: false,
    deleted: 0,
    last: 0,
    proxyId: '',
    jumpId: '',
    timeout: 90,
    keepAlive: 30,
    noExec: true,
    tls: '',
    backspace: db.settings.backspace,
    deleteKey: db.settings.deleteKey,
    remoteDir: '',
    startup: '',
    reconnect: false,
    log: false,
    rules: [],
    bookmarks: [],
    shell: '',
    dir: '',
    device: '',
    baudRate: 115200,
    dataBits: 8,
    stopBits: 1,
    parity: 'none',
  }
}
export function normalize(p: Profile): Profile {
  return { ...fresh(p.protocol), ...p, rules: p.rules || [], bookmarks: p.bookmarks || [] }
}

let saving: Promise<unknown> = Promise.resolve()
export function save(secrets: Record<string, string> = {}, hostChange?: HostChange): Promise<void> {
  const bind = () =>
    Object.keys(secrets)
      .map((id) => {
        const p = db.profiles.find((x) => x.id === id)
        if (p) return binding(p)
        const proxy = db.proxies.find((x) => x.id === id)
        return proxy ? JSON.stringify([id, proxy.host, proxy.port, proxy.user, proxy.type]) : ''
      })
      .join('\n')
  const destinations = bind()
  const task = saving.then(async () => {
    if (destinations !== bind()) throw new Error('连接配置已变化，凭据未保存，请重新输入')
    const refs = await api<Record<string, string>>('save', { state: toRaw(db), secrets, hostChange })
    for (const item of [...db.profiles, ...db.proxies]) {
      if (Object.hasOwn(refs, item.id)) item.secretRef = refs[item.id] || undefined
    }
  })
  saving = task.catch(fail)
  return task
}

let later = 0
export function saveLater() {
  clearTimeout(later)
  later = window.setTimeout(() => save().catch(() => {}), 400)
}
export const recent = computed(() =>
  profiles.value
    .filter((v) => v.last)
    .sort((a, b) => b.last - a.last)
    .slice(0, 10),
)
export const history = ref<string[]>([])
export function addHistory(command: string) {
  const line = command.trim()
  if (!line || line.length > 4096) return
  history.value = [line, ...history.value.filter((c) => c !== line)].slice(0, 300)
  if (db.settings.rememberHistory) {
    db.history = [...history.value]
    saveLater()
  }
}
export function clearHistory() {
  history.value = []
  db.history = []
  saveLater()
}

export function newTab() {
  ui.zoom = false
  const t: Tab = {
    id: uid(),
    once: false,
    profile: fresh(),
    session: '',
    title: '新标签页',
    status: 'new',
    error: '',
    monitor: false,
    pane: 'files',
    bottom: false,
    command: false,
    cols: 100,
    rows: 28,
    connectedAt: 0,
    ping: -1,
    log: false,
    unread: false,
    localPath: '',
    remotePath: '',
    hasFiles: false,
    pathTick: 0,
    attempts: 0,
    packed: false,
  }
  tabs.push(t)
  active.value = t.id
  return current.value
}

export function focusTab(id: string, restoreFocus = true) {
  if (!tabs.some((t) => t.id === id)) return
  if (ui.split === id) ui.split = active.value
  active.value = id
  current.value.unread = false
  if (restoreFocus) nextTick(() => signal('focus', id))
}

const timers = new Map<string, number>()
function stopRetry(tab: Tab) {
  if (timers.has(tab.id)) clearTimeout(timers.get(tab.id))
  timers.delete(tab.id)
}

export async function disconnect(tab: Tab, closed = true) {
  stopRetry(tab)
  const session = tab.session
  pendingSecrets.delete(session)
  tab.session = ''
  tab.monitor = false
  tab.packed = false
  tab.log = false
  if (closed) tab.status = 'closed'
  if (session) await api('close', { session }).catch(fail)
}

export async function closeTab(t: Tab, force = false) {
  if (ui.editor?.tabId === t.id) {
    toast('请先关闭文件编辑器')
    return
  }
  const busy = running.value.some((j) => j.source === t.session || j.destination === t.session)
  if (!force && (busy || (db.settings.confirmClose && ['online', 'connecting'].includes(t.status)))) {
    if (
      !(await confirm(
        '关闭「' + t.title + '」？',
        busy ? '本会话的传输任务将被中止。' : '会话和相关隧道将断开。',
        '关闭',
        true,
      ))
    )
      return
  }
  const i = tabs.findIndex((x) => x.id === t.id)
  if (i < 0) return
  void disconnect(t)
  tabs.splice(i, 1)
  if (ui.split === t.id || (active.value === t.id && ui.split)) ui.split = ''
  if (!tabs.length) newTab()
  else if (active.value === t.id) focusTab(tabs[Math.min(i, tabs.length - 1)].id)
  if (current.value.status === 'new') ui.zoom = false
}

export async function connect(
  profile: Profile,
  password = '',
  target?: Tab,
  { auto = false, once = false } = {},
) {
  const p = normalize(clone(profile))
  const t = target || (current.value.status === 'new' ? current.value : newTab())
  if (t.session) {
    await disconnect(t, false)
    if (t.session || !tabs.includes(t)) return
  }
  stopRetry(t)
  const session = uid()
  const fileOnly = !terminal(p)
  Object.assign(t, {
    session,
    profile: p,
    once,
    status: 'connecting',
    title: p.name || p.host || p.device || '本地终端',
    error: '',
    monitor: false,
    unread: false,
    ping: -1,
    log: false,
    packed: false,
    bottom: fileOnly || db.settings.bottomVisible,
    pane: 'files',
    hasFiles: fileOnly || ssh(p) || p.protocol === 'local',
    localPath: p.protocol === 'local' ? p.dir || '~' : db.settings.download || '~',
    remotePath: p.remoteDir || '~',
    connectedAt: 0,
  })
  if (!auto) {
    t.attempts = 0
    focusTab(t.id)
    ui.zoom = false
  }
  if (db.settings.closeManager) ui.manager = false
  const saved = db.profiles.find((v) => v.id === p.id)
  await nextTick()
  if (t.session !== session) return
  try {
    const result = await api<{ monitor: boolean; log: boolean; warnings: string[] }>('open', {
      session,
      profile: p,
      password,
      cols: t.cols,
      rows: t.rows,
    })
    if (t.session !== session) {
      await api('close', { session })
      return
    }
    const login = savedLogin(session),
      secret = pendingSecrets.get(session)
    pendingSecrets.delete(session)
    t.status = 'online'
    t.monitor = result.monitor
    t.log = result.log
    t.connectedAt = Date.now()
    if (login && secret)
      void save({ [login.id]: secret })
        .then(() => {
          if (t.session !== session) return
          t.profile.secretRef = login.secretRef
          toast('登录凭据已在本机加密保存')
        })
        .catch(() => {})
    if (saved && !once) {
      saved.last = Date.now()
      saveLater()
    }
    if (active.value === t.id) ui.side = t.monitor ? 'monitor' : 'connections'
    for (const warning of result.warnings || []) toast(warning, 'error')
    if (p.startup && terminal(p) && !auto) await send(t, p.startup.replace(/\r?\n/g, '\r') + '\r')
    if (t.session !== session) return
    if (p.protocol === 'sftp')
      void api('read', { session })
        .then(() => ended(t, session))
        .catch((e) => ended(t, session, e.message))
    await nextTick()
    if (active.value === t.id) signal('focus', t.id)
  } catch (e) {
    if (t.session !== session) return
    t.status = 'error'
    t.error = (e as Error).message
    await disconnect(t, false)
    if (auto && !t.session && tabs.includes(t)) retry(t)
  }
}

export function savedProfile(t: Tab) {
  if (t.once) return t.profile
  return profiles.value.find((x) => x.id === t.profile.id) || t.profile
}
export function fileOnlyProfile(p: Profile): Profile {
  return { ...p, protocol: 'sftp', startup: '', rules: [] }
}
export async function reconnect(t: Tab) {
  if (t.status === 'connecting') return
  if (
    t.status === 'online' &&
    !(await confirm('重新连接「' + t.title + '」？', '当前会话、隧道及其传输任务将停止。', '重新连接', true))
  )
    return
  const p = savedProfile(t)
  return connect(t.profile.protocol === 'sftp' && p.protocol === 'ssh' ? fileOnlyProfile(p) : p, '', t, {
    once: t.once,
  })
}
export function ended(tab: Tab, session: string, error = '') {
  if (!session || tab.session !== session) return
  tab.error = error
  tab.status = error ? 'error' : 'closed'
  if (Date.now() - tab.connectedAt > 60000) tab.attempts = 0
  void disconnect(tab, false)
  retry(tab)
}
function retry(t: Tab) {
  if (!t.profile.reconnect || t.attempts >= 3 || t.profile.protocol !== 'ssh') return
  if (t.status === 'error' && /认证|指纹|auth|password|已取消|密钥|口令/i.test(t.error)) return
  const delay = 3 * 2 ** t.attempts++
  t.error += (t.error ? ' · ' : '') + delay + ' 秒后尝试重连'
  timers.set(
    t.id,
    window.setTimeout(() => {
      if (offline(t)) void connect(t.profile, '', t, { auto: true, once: t.once })
    }, delay * 1000),
  )
}

const writers = new Map<string, Promise<void>>()
export function send(t: Tab, text: string, binary = false) {
  if (!t.session || t.status !== 'online' || !terminal(t.profile)) return Promise.resolve()
  const session = t.session
  const work = (writers.get(session) || Promise.resolve())
    .catch(() => {})
    .then(() => {
      if (t.session === session)
        return api('write', binary ? { session, bytes: btoa(text) } : { session, text })
    })
  writers.set(session, work)
  return work.finally(() => {
    if (writers.get(session) === work) writers.delete(session)
  })
}

export const jobs = shallowRef<Job[]>([])
export const running = computed(() => jobs.value.filter((j) => !j.ended))
let polling = false,
  refreshPending = false
export async function refreshJobs() {
  if (polling) {
    refreshPending = true
    return
  }
  polling = true
  try {
    do {
      refreshPending = false
      const list = await api<Job[]>('queue.list')
      for (const job of list) {
        if (job.ended && !jobs.value.find((j) => j.id === job.id)?.ended) {
          if (job.state === 'error') toast('传输失败 · ' + job.error, 'error')
          if (job.state === 'done')
            for (const t of tabs)
              if (job.destination === 'local' || job.destination === t.session) t.pathTick++
        }
      }
      jobs.value = list
      if (running.value.length) await new Promise((r) => setTimeout(r, 450))
    } while (running.value.length || refreshPending)
  } catch (e) {
    fail(e)
  } finally {
    polling = false
  }
}
export async function enqueue(
  from: string,
  to: string,
  source: string,
  destination: string,
  overwrite = false,
) {
  const peer = source === 'local' ? destination : destination === 'local' ? source : ''
  const packed =
    !!peer && tabs.some((t) => t.session === peer && t.packed && t.profile.protocol === 'ssh' && t.monitor)
  const transfer: Transfer = {
    from,
    to,
    source,
    destination,
    options: {
      overwrite,
      resume: db.settings.resume && !packed,
      verify: db.settings.verify,
      preserveTime: true,
      packed,
    },
  }
  await api('queue.add', { transfer })
  void refreshJobs()
}

export async function init() {
  try {
    const { state, ...metadata } = await api<Info & { state: State }>('init')
    Object.assign(info, metadata)
    Object.assign(db, state)
    db.settings = {
      ...clone(defaults),
      ...state.settings,
      shortcuts: { ...defaultShortcuts, ...state.settings.shortcuts },
    }
    db.profiles = (db.profiles || []).map(normalize)
    db.commandGroups = db.commandGroups || []
    watchResources()
    history.value = [...(db.history || [])]
    newTab()
    ready.value = true
    const system = matchMedia('(prefers-color-scheme: dark)')
    const syncTheme = () => {
      document.documentElement.dataset.theme =
        db.settings.appearance === 'system' ? (system.matches ? 'dark' : 'light') : db.settings.appearance
    }
    system.addEventListener('change', syncTheme)
    watch(
      () => [db.settings.appearance, db.settings.tray, JSON.stringify(db.settings.shortcuts)],
      () => {
        syncTheme()
        void api('native.appearance', {
          theme: db.settings.appearance,
          tray: db.settings.tray,
          shortcuts: db.settings.shortcuts,
        })
      },
      { immediate: true },
    )
    watch(
      () => current.value?.title,
      (title) => {
        void api('native.title', {
          title: title && title !== '新标签页' ? title + '  —  BQShell' : 'BQShell',
        })
      },
    )
  } catch (e) {
    fatal.value = (e as Error).message
  }
}
on('prompt', (p) => {
  if (p.type === 'auth' && !p.canStore) pendingSecrets.delete(p.session)
  questions.push(p)
})
on('dismiss', (id) => {
  const i = questions.findIndex((p) => p.id === id)
  if (i >= 0) questions.splice(i, 1)
})
on('banner', (b) => {
  if (b.text.trim()) toast(b.text.slice(0, 512))
})
on('editor-error', fail)
on('quit', async () => {
  if (ui.editor) {
    toast('文件正在编辑，请先保存或关闭编辑器')
    return
  }
  if (
    (running.value.length || ui.mappingCount || (db.settings.confirmClose && tabs.some((t) => t.session))) &&
    !(await confirm('退出 BQShell？', '所有会话、映射、隧道及传输任务将停止。', '退出', true))
  )
    return
  if (ready.value)
    try {
      await save()
    } catch {
      if (!(await confirm('保存工作区失败', '退出会丢失本次未保存的配置。', '仍然退出', true))) return
    }
  await api('native.quit')
})
