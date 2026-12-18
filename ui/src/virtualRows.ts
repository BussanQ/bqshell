import { computed, ref, watch, type Ref } from 'vue'

// Fixed-height rows with a small overscan on both sides of the viewport.
export function virtualRows<T>(items: Readonly<Ref<T[]>>, rowHeight: number) {
  const viewport = ref<HTMLElement>()
  const offset = ref(0)
  const height = ref(0)
  watch(
    viewport,
    (el, _, cleanup) => {
      if (!el) return
      const measure = () => {
        height.value = el.clientHeight
        offset.value = el.scrollTop
      }
      const observer = new ResizeObserver(measure)
      observer.observe(el)
      el.addEventListener('scroll', measure, { passive: true })
      measure()
      cleanup(() => {
        observer.disconnect()
        el.removeEventListener('scroll', measure)
      })
    },
    { flush: 'post' },
  )

  const window = computed(() => {
    const count = height.value ? Math.ceil(height.value / rowHeight) + 12 : 0
    const start = Math.max(0, Math.min(items.value.length - count, Math.floor(offset.value / rowHeight) - 6))
    const end = Math.min(items.value.length, start + count)
    return {
      rows: items.value.slice(start, end),
      before: start * rowHeight + 'px',
      after: (items.value.length - end) * rowHeight + 'px',
      total: items.value.length * rowHeight + 'px',
    }
  })
  return { viewport, window }
}
