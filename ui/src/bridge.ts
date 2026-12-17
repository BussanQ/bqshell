type Listener = (value: any) => void
const listeners = new Map<string, Set<Listener>>()
const inflight = new Map<number, { resolve: Listener; reject: Listener }>()
let sequence = 0
declare global {
  interface Window {
    webkit?: { messageHandlers: { bq: { postMessage: (line: string) => void } } }
    __bqReceive: (message: any) => void
  }
}

window.__bqReceive = (message) => {
  if (message.event) {
    listeners.get(message.event)?.forEach((handler) => handler(message.data))
    return
  }
  const call = inflight.get(message.id)
  if (!call) return
  inflight.delete(message.id)
  if (message.error) call.reject(new Error(message.error))
  else call.resolve(message.result)
}

export function on(event: string, cb: Listener) {
  if (!listeners.has(event)) listeners.set(event, new Set())
  listeners.get(event)!.add(cb)
  return () => {
    listeners.get(event)?.delete(cb)
  }
}

export function api<T = void>(method: string, params: object = {}): Promise<T> {
  const id = ++sequence
  return new Promise((resolve, reject) => {
    const bridge = window.webkit?.messageHandlers.bq
    if (!bridge) return reject(new Error('请通过桌面端 BQShell 打开此界面'))
    inflight.set(id, { resolve, reject })
    try {
      bridge.postMessage(JSON.stringify({ id, method, params }))
    } catch (err) {
      inflight.delete(id)
      reject(err)
    }
  })
}
export function copy(text: string) {
  return api('native.copy', { text })
}
export function paste() {
  return api<string>('native.paste')
}
export function pick(
  options: {
    directory?: boolean
    files?: boolean
    multiple?: boolean
    hidden?: boolean
    title?: string
    path?: string
  } = {},
) {
  return api<string[]>('native.open', options)
}
export function savePath(name: string, path?: string, title?: string) {
  return api<string>('native.save', { name, path, title })
}
export const reveal = (path: string) => api('native.reveal', { path })
export const uid = () =>
  Array.from(crypto.getRandomValues(new Uint32Array(4)), (x) => x.toString(36)).join('')
export const clone = <T>(obj: T): T => JSON.parse(JSON.stringify(obj))
export const basename = (path: string) => path.split('/').pop() || '/'
export const dirname = (path: string) => path.slice(0, path.lastIndexOf('/')) || '/'
export const join = (dir: string, name: string) => (dir === '/' ? '' : dir) + '/' + name
export const validName = (name: string) => !!name && name !== '.' && name !== '..' && !/[/\0]/.test(name)
export const bytes = (value: number, digits = 1) => {
  if (!value) return '0 B'
  let i = 0
  while (value >= 1024 && i < 5) {
    value /= 1024
    i++
  }
  return (
    (i ? Number(value.toFixed(digits)) : Math.round(value)) + ' ' + ['B', 'KB', 'MB', 'GB', 'TB', 'PB'][i]
  )
}
export const date = (ms: number) =>
  ms
    ? new Date(ms).toLocaleString('zh-CN', {
        month: '2-digit',
        day: '2-digit',
        hour: '2-digit',
        minute: '2-digit',
        hour12: false,
      })
    : '—'
export const duration = (seconds: number) => {
  const s = Math.max(0, seconds)
  return (
    (s >= 86400 ? Math.floor(s / 86400) + ' 天 ' : '') +
    [Math.floor(s / 3600) % 24, Math.floor(s / 60) % 60, Math.floor(s) % 60]
      .map((v) => ('0' + v).slice(-2))
      .join(':')
  )
}
export const pct = (used: number, total: number) =>
  Math.min(100, Math.max(0, total ? Math.round((used / total) * 100) : 0))
export const sshEndpoint = (host: string, port: number) =>
  (host.includes(':') && !host.startsWith('[') ? '[' + host + ']' : host) + ':' + port
export const shellQuote = (value: string) => "'" + value.replaceAll("'", "'\\''") + "'"
