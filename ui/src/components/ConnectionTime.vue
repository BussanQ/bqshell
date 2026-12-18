<script setup lang="ts">
import { computed, onUnmounted, ref } from 'vue'
import { duration } from '../bridge'

const props = defineProps<{ since: number }>()
const now = ref(Date.now())
const label = computed(() => duration((now.value - props.since) / 1000))
const lineHeight = 16
const digits = '0\n1\n2\n3\n4\n5\n6\n7\n8\n9'
const timer = window.setInterval(() => (now.value = Date.now()), 1000)
onUnmounted(() => clearInterval(timer))
</script>
<template>
  <!-- Move prepainted digits so a timer tick doesn't repaint the window. -->
  <span
    class="elapsed"
    :style="{ height: lineHeight + 'px', lineHeight: lineHeight + 'px' }"
    role="timer"
    :aria-label="label"
  >
    {{ label.slice(0, -2)
    }}<span
      v-for="i in [2, 1]"
      :key="i"
      aria-hidden="true"
      :style="{ transform: 'translateY(-' + Number(label.at(-i)) * lineHeight + 'px)' }"
      >{{ digits }}</span
    >
  </span>
</template>
<style scoped>
.elapsed {
  display: inline-flex;
  overflow: hidden;
}
.elapsed > span {
  white-space: pre;
  will-change: transform;
}
</style>
