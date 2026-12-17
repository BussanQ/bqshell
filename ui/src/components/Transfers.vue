<script setup lang="ts">
import { computed } from 'vue'
import { ArrowDown, ArrowUp, Check, FolderOpen, Pause, Play, RefreshCw, Trash2, X } from '@lucide/vue'
import { api, basename, bytes, pct, reveal } from '../bridge'
import { confirm, fail, isOnline, jobs, refreshJobs, running } from '../state'
import type { Job } from '../types'
const titles: Record<string, string> = {
  done: '完成',
  canceled: '已取消',
  waiting: '排队中',
  paused: '已暂停',
  error: '失败',
}
const directions = { upload: '上传', download: '下载', copy: '复制' }
const speeds = computed(() => {
  const totals = { upload: 0, download: 0 }
  for (const j of running.value) {
    if (j.state === 'active' && j.direction !== 'copy') totals[j.direction] += j.bytesPerSecond
  }
  return totals
})
const finished = computed(() => jobs.value.filter((j) => j.ended))
async function control(text: string, id = '') {
  await api('queue.control', { id, text })
  await refreshJobs()
}
async function retry(j: Job) {
  if (!isOnline(j.source) || !isOnline(j.destination))
    return fail('原会话已断开，请在新会话中重新选择文件进行续传。')
  if (
    j.conflict &&
    !(await confirm('覆盖同名文件？', j.to + '\n目录将合并，目标中其他文件会保留。', '确认覆盖', true))
  )
    return
  await api('queue.add', {
    transfer: {
      ...j,
      options: { ...j.options, packed: false, overwrite: j.conflict || j.options.overwrite },
    },
  })
  void control('clear', j.id)
}
</script>
<template>
  <div class="flex-pane">
    <div class="toolbar slim transfer-summary">
      <strong>传输队列</strong>
      <span class="muted">{{ running.length }} 项进行中 · {{ finished.length }} 项已结束</span>
      <span class="row tight"><ArrowUp class="success" />上传 {{ bytes(speeds.upload) }}/s</span>
      <span class="row tight"><ArrowDown class="blue" />下载 {{ bytes(speeds.download) }}/s</span>
      <button :disabled="!finished.length" @click="control('clear')"><Trash2 />清理已结束任务</button>
    </div>
    <div class="scroll grow">
      <div v-if="!jobs.length" class="empty mini">上传、下载和复制任务会显示在这里</div>
      <div class="item-row transfer" v-for="j in jobs" :key="j.id">
        <div class="grow" :title="j.from + ' → ' + j.to">
          <b class="ellipsis">{{ basename(j.from) }}</b>
          <small class="ellipsis"
            >{{ j.options.packed ? '打包传输 · ' : '' }}{{ j.source === 'local' ? '本机' : '会话' }} ·
            {{ j.from }} → {{ j.to }}</small
          >
          <small v-if="j.error" class="danger wrap selectable">{{ j.error }}</small>
        </div>
        <div class="progress-col">
          <div class="meter">
            <i
              :style="{ width: (j.state === 'done' ? 100 : pct(j.progress.bytes, j.progress.total)) + '%' }"
            />
          </div>
          <small
            >{{ bytes(j.progress.bytes) }} / {{ bytes(j.progress.total) }} · {{ j.progress.files }}/{{
              j.progress.fileCount
            }}
            文件</small
          >
        </div>
        <div class="transfer-status">
          <span :class="{ danger: !!j.error, success: j.state === 'done' }">
            {{ directions[j.direction] }}{{ j.state === 'active' ? '中' : titles[j.state] }}
          </span>
          <small v-if="j.state === 'active' || j.state === 'done'">
            {{ j.state === 'done' ? '平均 ' : '' }}{{ bytes(j.bytesPerSecond) }}/s
          </small>
        </div>
        <div class="row tight">
          <template v-if="!j.ended">
            <button
              class="icon"
              :title="j.state === 'paused' ? '继续' : '暂停'"
              @click="control(j.state === 'paused' ? 'resume' : 'pause', j.id)"
            >
              <Play v-if="j.state === 'paused'" /><Pause v-else />
            </button>
            <button class="icon danger" title="取消传输" @click="control('cancel', j.id)"><X /></button>
          </template>
          <button class="text-btn" v-else-if="j.state !== 'done'" @click="retry(j)">
            <RefreshCw />{{ j.conflict ? '覆盖…' : j.options.packed ? '普通重试' : '重试' }}
          </button>
          <template v-else>
            <button class="icon" v-if="j.destination === 'local'" title="在访达中显示" @click="reveal(j.to)">
              <FolderOpen />
            </button>
            <button class="icon" @click="control('clear', j.id)" title="移除记录"><Check /></button>
          </template>
        </div>
      </div>
    </div>
  </div>
</template>
