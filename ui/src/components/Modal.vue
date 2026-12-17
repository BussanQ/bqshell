<script setup lang="ts">
import { X } from '@lucide/vue'
import { onMounted, onUnmounted, ref, nextTick } from 'vue'
const props = withDefaults(
  defineProps<{ title: string; width?: number; layer?: number; locked?: boolean }>(),
  { width: 560, layer: 20 },
)
const emit = defineEmits<{ close: [] }>()
const box = ref<HTMLElement>()
let old: HTMLElement | null = null
function top() {
  const all = [...document.querySelectorAll<HTMLElement>('.veil')].sort(
    (a, b) => Number(a.style.zIndex) - Number(b.style.zIndex),
  )
  return all.at(-1) === box.value
}
function key(e: KeyboardEvent) {
  if (!top()) return
  if (e.key === 'Escape' && !props.locked) {
    e.preventDefault()
    e.stopImmediatePropagation()
    emit('close')
  }
  if (e.key === 'Tab') {
    const items = [
      ...box.value!.querySelectorAll<HTMLElement>(
        'input,select,button,textarea,[tabindex="0"],[contenteditable=true]',
      ),
    ].filter((x) => !x.matches(':disabled') && x.offsetParent !== null)
    if (!items.length) return
    if (
      (document.activeElement === items.at(-1) && !e.shiftKey) ||
      (document.activeElement === items[0] && e.shiftKey) ||
      !box.value?.contains(document.activeElement)
    ) {
      e.preventDefault()
      ;(e.shiftKey ? items.at(-1) : items[0])?.focus()
    }
  }
}
onMounted(() => {
  old = document.activeElement as HTMLElement
  window.addEventListener('keydown', key, true)
  nextTick(() => {
    if (top()) (box.value?.querySelector<HTMLElement>('[autofocus]') || box.value)?.focus()
  })
})
onUnmounted(() => {
  window.removeEventListener('keydown', key, true)
  if (old?.isConnected) old.focus()
})
</script>
<template>
  <Teleport to="body">
    <div
      ref="box"
      class="veil"
      :style="{ zIndex: layer }"
      tabindex="-1"
      @mousedown.self="!locked && emit('close')"
    >
      <section
        role="dialog"
        aria-modal="true"
        :aria-label="title"
        class="modal"
        :style="{ width: width + 'px' }"
      >
        <header class="modal-head">
          <slot name="icon" />
          <h2>{{ title }}</h2>
          <slot name="actions" /><button class="icon" title="关闭" @click="emit('close')"><X /></button>
        </header>
        <slot />
        <footer v-if="$slots.footer" class="modal-foot"><slot name="footer" /></footer>
      </section>
    </div>
  </Teleport>
</template>
