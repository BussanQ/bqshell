import type { Theme } from './types'

function colors(
  name: string,
  bg: string,
  fg: string,
  cursor: string,
  selection: string,
  ansi: string,
): Theme {
  return {
    name,
    background_color: '#' + bg,
    foreground_color: '#' + fg,
    cursor_color: '#' + cursor,
    selected_color: '#' + selection,
    ansi_color: ansi.split(' ').map((x) => '#' + x),
  }
}
export const builtins = [
  colors(
    '深海',
    '09243a',
    'e3eef8',
    '5ee9bf',
    '285983',
    '2c4256 ff767c 51d99d ffc774 69b8ff cc9fff 5ddaeb d1deef 7091ad ff9795 7ff0b4 ffe08b 97cfff d9b5ff 88edf6 f3f8ff',
  ),
  colors(
    '石墨',
    '191c22',
    'dce2ec',
    'abc6ff',
    '435674',
    '303642 f5757c a8d474 f1c476 85b4ff c799ff 74d7dc d0d7e2 757f91 f89ca0 c2e889 ffe099 a0c9ff e3b7ff a1eff1 f8faff',
  ),
  colors(
    '夜航',
    '191a2c',
    'e4e4fa',
    'd6a2ff',
    '424473',
    '323553 ff829a a7e283 ffc577 83b2ff d3a4ff 59dede c6d5fa 727d9d ffa7ad ccfea0 ffe5a7 9ac9ff e9c9ff 92efff f5fbff',
  ),
  colors(
    '松林',
    '102e2e',
    'd3ebe6',
    'fdf4a0',
    '316764',
    '385958 f08077 84dd96 ebd879 7db4da d4a6ea 54d3c9 d8e4dc 72988d f6988e a0f1b3 fde59a a3d7ff e5bcf8 88eadd f4ffe9',
  ),
  colors(
    '纸白',
    'f9fafc',
    '29374f',
    '1b63de',
    'cadffa',
    '162236 bd3434 20713c 976a12 235fc4 8735a3 007780 9eabbf 617189 dc454c 048644 c37500 1075e6 9048ce 007f93 c6cddb',
  ),
]
export const encodings = [
  'UTF-8',
  'GB18030',
  'GBK',
  'GB2312',
  'Big5',
  'Shift-JIS',
  'EUC-KR',
  'ISO-8859-1',
  'Windows-1252',
]
export const keySeq: Record<string, string> = {
  vt: 'VT220 · Delete',
  del: 'ASCII · Delete',
  bs: 'ASCII · Backspace',
}
export const defaultShortcuts: Record<string, string> = {
  manager: 'Meta+o',
  new: 'Meta+n',
  tab: 'Meta+t',
  local: 'Meta+l',
  close: 'Meta+w',
  prev: 'Meta+[',
  next: 'Meta+]',
  find: 'Meta+f',
  zoom: 'Meta+Enter',
  side: 'Meta+b',
  bottom: 'Meta+j',
  reconnect: 'Meta+r',
  commands: 'Meta+k',
  settings: 'Meta+,',
}
export const actionNames: Record<string, string> = {
  manager: '连接管理器',
  new: '新建连接',
  tab: '新建标签页',
  local: '本地终端',
  close: '关闭标签页',
  prev: '上一个标签页',
  next: '下一个标签页',
  find: '查找',
  zoom: '终端全屏',
  side: '显示侧栏',
  bottom: '显示底栏',
  reconnect: '重新连接',
  commands: '快捷命令',
  settings: '设置',
}
export function shortcut(e: KeyboardEvent) {
  return [
    e.metaKey ? 'Meta' : '',
    e.ctrlKey ? 'Control' : '',
    e.altKey ? 'Alt' : '',
    e.shiftKey ? 'Shift' : '',
    e.key.length === 1 ? e.key.toLowerCase() : e.key,
  ]
    .filter(Boolean)
    .join('+')
}
export const readable = (s: string) =>
  s
    ?.replace('Meta+', '⌘ ')
    .replace('Control+', '⌃ ')
    .replace('Shift+', '⇧ ')
    .replace('Alt+', '⌥ ')
    .replace('Enter', '↩')
    .toUpperCase()
