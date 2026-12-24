export const protocols = {
  ssh: 'SSH',
  local: '本地终端',
  sftp: 'SFTP',
  ftp: 'FTP / FTPS',
  telnet: 'Telnet',
  serial: '串口',
} as const
export type Protocol = keyof typeof protocols
export type Rule = {
  id: string
  type: string
  listen: string
  target: string
  name: string
  enabled: boolean
}
export type Profile = {
  id: string
  name: string
  protocol: Protocol
  folder: string
  host: string
  port: number
  user: string
  auth: string
  keyPath: string
  agentForward: boolean
  encoding: string
  term: string
  locale: string
  note: string
  favorite: boolean
  deleted: number
  last: number
  proxyId: string
  jumpId: string
  secretRef?: string
  timeout: number
  keepAlive: number
  noExec: boolean
  tls: string
  backspace: string
  deleteKey: string
  remoteDir: string
  startup: string
  reconnect: boolean
  log: boolean
  rules: Rule[]
  bookmarks: string[]
  shell: string
  dir: string
  device: string
  baudRate: number
  dataBits: number
  stopBits: number
  parity: string
}
export type ProxyDef = {
  id: string
  name: string
  host: string
  port: number
  user: string
  type: string
  secretRef?: string
}
export type Key = { name: string; path: string; fingerprint: string; publicKey: string }
export type Host = { address: string; algorithm: string; fingerprint: string; added: number }
export type HostChange = {
  profileId: string
  jumpId: string
  proxyId: string
  token: string
  old: Host
  new: Host
}
export type Snippet = { id: string; group: string; name: string; text: string; enter: boolean }
export type Library = { path: string; fonts: string[]; images: string[] }
export type Mapping = {
  id: string
  name: string
  localPort: number
  host: string
  port: number
  proxyId: string
}
export type MappingStatus = Omit<Mapping, 'name'> & { listen: string; active: number; error: string }
export type Theme = {
  name: string
  background_color: string
  foreground_color: string
  cursor_color: string
  selected_color: string
  ansi_color: string[]
}
export type Preferences = {
  appearance: string
  tray: boolean
  confirmClose: boolean
  autoSelect: boolean
  sideWidth: number
  bottomHeight: number
  sideVisible: boolean
  bottomVisible: boolean
  download: string
  showHidden: boolean
  dualPane: boolean
  verify: boolean
  resume: boolean
  font: string
  cnFont: string
  fontSize: number
  scrollback: number
  lineHeight: number
  cursor: 'block' | 'bar' | 'underline'
  blink: boolean
  theme: string
  palettes: Theme[]
  image: string
  imageOpacity: number
  imageBlur: number
  editorApp: string
  library: Library
  libraryImage: string
  mappings: Mapping[]
  rightClick: string
  middleClick: string
  copySelect: boolean
  warnPaste: boolean
  rememberHistory: boolean
  clearSend: boolean
  appendCR: boolean
  ignoreBlank: boolean
  completion: boolean
  autoCD: boolean
  completionSeconds: number
  completionHidden: boolean
  expandedFolders: string[]
  manualFolderOrder?: boolean
  manualProfileOrder?: boolean
  closeManager: boolean
  encoding: string
  backspace: string
  deleteKey: string
  sampleRate: number
  shortcuts: Record<string, string>
}
export type State = {
  version: number
  folders: string[]
  profiles: Profile[]
  proxies: ProxyDef[]
  commands: Snippet[]
  commandGroups: string[]
  keys: Key[]
  history: string[]
  localBookmarks: string[]
  settings: Preferences
}
export type Info = { user: string; home: string; config: string; shell: string }
export type Preview = { data: State; skipped: number; warnings: string[] }
export type Prompt = {
  id: string
  session: string
  type: 'auth' | 'host'
  host?: Host
  user?: string
  instruction?: string
  prompts?: string[]
  echo?: boolean[]
  canStore?: boolean
}
export type Pane = 'files' | 'commands' | 'queue' | 'history' | 'forward'
export type Tab = {
  once: boolean
  id: string
  profile: Profile
  session: string
  status: 'new' | 'connecting' | 'online' | 'closed' | 'error'
  title: string
  error: string
  monitor: boolean
  pane: Pane
  bottom: boolean
  command: boolean
  cols: number
  rows: number
  connectedAt: number
  ping: number
  log: boolean
  unread: boolean
  localPath: string
  remotePath: string
  hasFiles: boolean
  pathTick: number
  attempts: number
  packed: boolean
}
export type Entry = {
  name: string
  path: string
  dir: boolean
  link: boolean
  target: string
  special: boolean
  size: number
  modified: number
  mode: number
  owner: string
  group: string
}
export type DocumentData = {
  text: string
  encoding: string
  revision: string
  bom: boolean
  lineEnding: string
}
export type FileTarget = { session: string; path: string; tabId: string }
export type Transfer = {
  from: string
  to: string
  source: string
  destination: string
  options: { overwrite: boolean; resume: boolean; verify: boolean; preserveTime: boolean; packed: boolean }
}
export type Job = Transfer & {
  id: string
  state: string
  error: string
  conflict: boolean
  direction: 'upload' | 'download' | 'copy'
  bytesPerSecond: number
  progress: { bytes: number; total: number; path: string; files: number; fileCount: number }
  started: number
  ended: number
}
export type ProcessItem = {
  pid: number
  ppid: number
  name: string
  user: string
  state: string
  cpu: number
  memory: number
  startId: string
}
export type Capacity = { total: number; used: number; available: number }
export type SocketItem = {
  protocol: string
  state: string
  local: string
  remote: string
  pid: number
  process: string
}
export type Metrics = {
  timestamp: number
  host: string
  os: string
  kernel: string
  arch: string
  uptime: number
  cpuModel: string
  cores: number
  cpu: number
  cpuByCore: number[]
  load: number[]
  memory: Capacity
  swap: Capacity
  processes: ProcessItem[]
  processCount: number
  disks: (Capacity & { device: string; mount: string; fs: string })[]
  network: { name: string; rx: number; tx: number; rxRate: number; txRate: number }[]
  io: { name: string; read: number; write: number; readRate: number; writeRate: number }[]
  warnings: string[]
}
