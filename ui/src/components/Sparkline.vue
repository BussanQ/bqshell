<script setup lang="ts">
import { computed } from 'vue'
import { uid } from '../bridge'
const p = defineProps<{ values: number[]; other?: number[]; color?: string }>()
const id = 'area-' + uid(),
  color = computed(() => p.color || '#337cf5')
const peak = computed(() => Math.max(...p.values, ...(p.other || []), 1) * 1.15)
function points(data: number[]) {
  const values = data.length === 1 ? [data[0], data[0]] : data
  return values
    .map((v, i) =>
      [((i * 204) / (values.length - 1)).toFixed(1), (48 - (46 * v) / peak.value).toFixed(1)].join(','),
    )
    .join(' ')
}
</script>
<template>
  <svg viewBox="0 0 204 50" class="sparkline" preserveAspectRatio="none">
    <defs>
      <linearGradient :id="id" x1="0" x2="0" y1="0" y2="1" gradientUnits="objectBoundingBox">
        <stop offset="0%" :stop-color="color" stop-opacity=".24" />
        <stop offset="100%" :stop-color="color" stop-opacity=".02" />
      </linearGradient>
    </defs>
    <path
      d="M0 10h204M0 28h204M0 47h204"
      stroke="currentColor"
      stroke-width=".55"
      stroke-dasharray="3 3"
      fill="none"
    />
    <polygon v-if="values.length" :points="'0,50 ' + points(values) + ' 204,50'" :fill="'url(#' + id + ')'" />
    <polyline
      :points="points(values)"
      :stroke="color"
      fill="none"
      stroke-width="1.7"
      stroke-linejoin="round"
      vector-effect="non-scaling-stroke"
    />
    <polyline
      v-if="other"
      :points="points(other)"
      stroke="#1dae92"
      fill="none"
      stroke-width="1.5"
      stroke-linejoin="round"
      vector-effect="non-scaling-stroke"
    />
  </svg>
</template>
