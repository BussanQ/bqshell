// macOS Option can turn a letter into a symbol or a dead key. Record and
// match the base key, while keeping the modifier in the shortcut.
const punctuation: Record<string, string> = {
  Backquote: '`',
  Minus: '-',
  Equal: '=',
  BracketLeft: '[',
  BracketRight: ']',
  Backslash: '\\',
  Semicolon: ';',
  Quote: "'",
  Comma: ',',
  Period: '.',
  Slash: '/',
  Space: ' ',
}
function optionKey(e: KeyboardEvent) {
  if (/^Key[A-Z]$/.test(e.code)) return e.code.slice(3)
  if (/^Digit[0-9]$/.test(e.code)) return e.code.slice(5)
  return punctuation[e.code] ?? e.key
}

export function tabShortcut(e: KeyboardEvent) {
  return (e.metaKey || e.altKey) && /^Digit[1-9]$/.test(e.code)
}

export function shortcut(e: KeyboardEvent) {
  const prefix = [
    e.metaKey ? 'Meta' : '',
    e.ctrlKey ? 'Control' : '',
    e.altKey ? 'Alt' : '',
    e.shiftKey ? 'Shift' : '',
  ].filter(Boolean)
  const format = (key: string) => [...prefix, key.length === 1 ? key.toLowerCase() : key].join('+')
  const value = format(e.altKey ? optionKey(e) : e.key)
  // Older combinations with Option may have been saved as the resulting character.
  const previous = e.altKey ? format(e.key) : value
  return { value, matches: (saved: string) => saved === value || saved === previous }
}

// A global shortcut may consume the next key before it reaches the terminal
// or command bar. Cancel a pending tap in the capture phase in that case.
export function onModifierTap(e: KeyboardEvent, run: () => void) {
  if (e.repeat || e.isComposing || e.metaKey || e.shiftKey) return
  if (e.ctrlKey && e.altKey) return
  const controller = new AbortController()
  const options = { capture: true, signal: controller.signal }
  const cancel = () => controller.abort()
  window.addEventListener('keydown', cancel, options)
  window.addEventListener('pointerdown', cancel, options)
  window.addEventListener('blur', cancel, options)
  window.addEventListener(
    'keyup',
    (up) => {
      cancel()
      if (up.key === e.key && up.target === e.target) run()
    },
    options,
  )
}
