<script setup lang="ts">
import { computed, onUnmounted, ref, shallowRef, watch } from 'vue'
import {
  Activity,
  ArrowDown,
  ArrowUp,
  ChevronRight,
  Clock,
  Copy,
  Cpu,
  Ellipsis,
  HardDrive,
  Info,
  LoaderCircle,
  Monitor,
  RefreshCw,
  Search,
  Server,
  Wifi,
} from '@lucide/vue'
import { api, bytes, copy, duration, pct } from '../bridge'
import { confirm, current, db, menu, ssh, toast, ui } from '../state'
import type { Metrics, ProcessItem, SocketItem } from '../types'
import Sparkline from './Sparkline.vue'
import Modal from './Modal.vue'
const t = current
const m = shallowRef<Metrics>()
const home = computed(() => t.value.status === 'new')
const local = computed(() => home.value || t.value.profile.protocol === 'local')
const peer = computed(() => (local.value ? '本机' : t.value.profile.host))
const available = computed(() => home.value || (t.value.status === 'online' && t.value.monitor))
const activeSample = computed(
  () => available.value && ((db.settings.sideVisible && !ui.zoom && ui.side === 'monitor') || !!ui.system),
)
const sort = ref<'cpu' | 'memory' | 'pid'>('cpu'),
  filter = ref(''),
  err = ref(''),
  work = ref(false),
  toolError = ref('')
const series = ref<{ up: number; down: number; cpu: number; ping: number }[]>([])
const sockets = shallowRef<SocketItem[]>([]),
  trace = ref('')
const speed = ref<{ download: number; upload: number; uploadMs: number; downloadMs: number }>()
const processes = computed(() =>
  [...(m.value?.processes || [])].sort((a, b) => b[sort.value] - a[sort.value]),
)
const procList = computed(() =>
  processes.value.filter((x) =>
    (x.pid + ' ' + x.name + ' ' + x.user).toLowerCase().includes(filter.value.toLowerCase()),
  ),
)
const socketList = computed(() =>
  sockets.value.filter((x) => Object.values(x).join(' ').toLowerCase().includes(filter.value.toLowerCase())),
)
const net = computed(() => m.value?.network.filter((v) => v.name !== 'lo' && v.name !== 'lo0') || [])
const incoming = computed(() => net.value.reduce((a, b) => a + b.rxRate, 0))
const outgoing = computed(() => net.value.reduce((a, b) => a + b.txRate, 0))
const sections: Record<string, string> = {
  overview: '系统信息',
  process: '进程管理',
  network: '网络监控',
  disks: '磁盘与 I/O',
  sockets: '网络连接',
  test: '速度与路由',
}
const meters = computed(() => {
  const v = m.value!
  return [
    { name: 'CPU', n: Math.round(v.cpu), value: v.cores + ' 核', c: 'var(--accent)' },
    {
      name: '内存',
      n: pct(v.memory.used, v.memory.total),
      value: bytes(v.memory.used) + ' / ' + bytes(v.memory.total),
      c: 'var(--teal)',
    },
    {
      name: '交换',
      n: pct(v.swap.used, v.swap.total),
      value: bytes(v.swap.used) + ' / ' + bytes(v.swap.total),
      c: '#a487ec',
    },
  ]
})
let timer = 0,
  generation = 0,
  fetching = false
async function sample() {
  if (!activeSample.value || fetching) return
  const id = generation
  fetching = true
  const tab = t.value,
    session = tab.session
  try {
    const next = await api<Metrics>(home.value ? 'preview.sample' : 'system.sample', { session })
    if (generation !== id) return
    m.value = next
    err.value = ''
    const row = { up: outgoing.value, down: incoming.value, cpu: next.cpu, ping: tab.ping }
    series.value = [...series.value.slice(-59), row]
    if (!local.value && ssh(tab.profile)) {
      void api<number>('ping', { session })
        .then((ms) => {
          if (generation === id && tab.session === session) {
            tab.ping = ms
            row.ping = ms
          }
        })
        .catch(() => {
          if (generation === id && tab.session === session) tab.ping = -1
        })
    }
  } catch (e) {
    if (id === generation) err.value = (e as Error).message
  } finally {
    if (id === generation) fetching = false
  }
}
watch(
  [() => t.value.id, () => t.value.session, activeSample, () => db.settings.sampleRate],
  () => {
    clearInterval(timer)
    generation++
    fetching = false
    work.value = false
    series.value = []
    m.value = undefined
    err.value = ''
    sockets.value = []
    trace.value = ''
    speed.value = undefined
    if (activeSample.value) {
      void sample()
      timer = window.setInterval(sample, Math.max(2, db.settings.sampleRate) * 1000)
    }
  },
  { immediate: true },
)
onUnmounted(() => {
  generation++
  clearInterval(timer)
})
async function tool(op: string) {
  if (work.value) return
  const id = generation
  work.value = true
  toolError.value = ''
  try {
    const session = t.value.session
    if (op === 'sockets') {
      const result = await api<SocketItem[]>(home.value ? 'preview.sockets' : 'system.sockets', { session })
      if (id === generation) sockets.value = result || []
    }
    if (op === 'speed') {
      const result = await api<typeof speed.value>('system.speed', { session })
      if (id === generation) speed.value = result
    }
    if (op === 'route') {
      const result = await api<string>('route', { session })
      if (id === generation) trace.value = result
    }
  } catch (e) {
    if (id === generation) toolError.value = (e as Error).message
  } finally {
    if (id === generation) work.value = false
  }
}
watch(
  () => ui.system,
  (v) => {
    filter.value = ''
    toolError.value = ''
    if (v === 'sockets') void tool('sockets')
  },
)
function actions(e: MouseEvent, p: ProcessItem) {
  const session = t.value.session
  menu(e, [
    { name: '复制进程名称', run: () => copy(p.name) },
    null,
    ...['TERM', 'KILL', 'STOP', 'CONT'].map((sig, i) => {
      const name = ['终止', '强制终止', '暂停', '继续'][i]
      return {
        name: name + ' · ' + sig,
        danger: i < 2,
        disabled: !p.startId || home.value,
        run: async () => {
          if (
            !(await confirm(
              name + '进程 ' + p.name + '？',
              peer.value + ' · PID ' + p.pid + ' · ' + p.user + '\n将发送 ' + sig + ' 信号。',
              name,
              i < 2,
            ))
          )
            return
          await api('system.signal', { session, pid: p.pid, id: p.startId, text: sig })
          toast('已发送 ' + sig)
          void sample()
        },
      }
    }),
  ])
}
function infoCopy() {
  void copy(peer.value).then(() => toast('已复制主机地址'))
}
</script>
<template>
  <div class="monitor scroll" v-if="available" v-show="ui.side === 'monitor'">
    <div class="stat-group host">
      <div class="row">
        <div class="host-icon"><Monitor v-if="local" /><Server v-else /></div>
        <div class="grow">
          <strong class="ellipsis" :title="m?.host">{{ local ? '本机' : t.title }}</strong>
          <small class="ellipsis">{{ local ? m?.host || 'macOS' : peer }}</small>
        </div>
        <button v-if="!local" class="icon" title="复制主机地址" @click="infoCopy"><Copy /></button>
        <button class="icon" title="系统信息" @click="ui.system = 'overview'"><Info /></button>
      </div>
      <div class="row spaced muted" v-if="m">
        <span class="row tight"><Clock />运行时间</span><span>{{ duration(m.uptime) }}</span>
      </div>
      <div class="row spaced muted" v-if="m">
        <span class="row tight"><Activity />负载</span
        ><span>{{ m.load.map((x) => x.toFixed(2)).join('  ') }}</span>
      </div>
    </div>
    <div v-if="err" class="warning wrap">{{ err }}<button @click="sample">重试</button></div>
    <template v-if="m">
      <div class="stat-group">
        <button class="section-btn" @click="ui.system = 'overview'"><Cpu />资源使用<ChevronRight /></button>
        <div v-for="meter in meters" :key="meter.name" class="stat-line">
          <div class="row">
            <b>{{ meter.name }}</b
            ><small class="grow">{{ meter.value }}</small
            ><b>{{ meter.n }}%</b>
          </div>
          <div class="meter"><i :style="{ width: meter.n + '%', background: meter.c }" /></div>
        </div>
      </div>
      <div class="stat-group">
        <button class="section-btn" @click="ui.system = 'process'">
          <Activity />进程排行<ChevronRight />
        </button>
        <div class="proc-row muted">
          <span class="grow">进程</span
          ><button :class="{ blue: sort === 'cpu' }" @click="sort = 'cpu'">CPU</button
          ><button :class="{ blue: sort === 'memory' }" @click="sort = 'memory'">内存</button>
        </div>
        <div
          v-for="p in processes.slice(0, 5)"
          :key="p.pid"
          class="proc-row"
          @contextmenu="actions($event, p)"
          @dblclick="ui.system = 'process'"
        >
          <span class="ellipsis grow" :title="p.name + ' · ' + p.pid">{{ p.name }}</span
          ><span>{{ p.cpu.toFixed(1) }}%</span><span>{{ bytes(p.memory, 0) }}</span>
        </div>
      </div>
      <div class="stat-group">
        <button class="section-btn" @click="ui.system = 'network'"><Wifi />网络流量<ChevronRight /></button>
        <div class="row spaced rates">
          <span class="row tight"><ArrowDown class="blue" />{{ bytes(incoming) }}/s</span
          ><span class="row tight"><ArrowUp class="success" />{{ bytes(outgoing) }}/s</span>
        </div>
        <Sparkline :values="series.map((v) => v.down)" :other="series.map((v) => v.up)" />
        <div class="row spaced" v-if="!local">
          <small>SSH 往返延迟</small><strong>{{ t.ping < 0 ? '—' : t.ping.toFixed(1) + ' ms' }}</strong>
        </div>
        <Sparkline v-if="!local" color="#9c83de" :values="series.map((v) => Math.max(0, v.ping))" />
      </div>
      <div class="stat-group">
        <button class="section-btn" @click="ui.system = 'disks'">
          <HardDrive />磁盘空间<ChevronRight />
        </button>
        <div class="stat-line" v-for="d in m.disks.slice(0, 5)" :key="d.mount">
          <div class="row">
            <b class="grow ellipsis" :title="d.mount">{{ d.mount }}</b
            ><small>{{ bytes(d.available, 0) }} 可用 / {{ bytes(d.total, 0) }}</small>
          </div>
          <div class="meter"><i :style="{ width: pct(d.used, d.total) + '%' }" /></div>
        </div>
      </div>
    </template>
    <div v-else-if="!err" class="empty mini"><LoaderCircle class="spin" />正在采集</div>
  </div>
  <div class="empty mini" v-else-if="ui.side === 'monitor'">
    {{
      t.status !== 'online'
        ? '等待连接'
        : ssh(t.profile) && t.profile.noExec
          ? '此连接已禁用 Exec Channel'
          : '当前协议不支持监控'
    }}
  </div>
  <Modal
    v-if="ui.system"
    :title="(local ? '本机' : t.title) + ' · 系统工具'"
    :width="940"
    @close="ui.system = ''"
  >
    <template #icon><Activity /></template>
    <div class="split-dialog system-dialog">
      <nav class="rail">
        <template v-for="(v, k) in sections" :key="k"
          ><button
            v-if="k !== 'test' || !local"
            :class="{ chosen: ui.system === k }"
            @click="ui.system = String(k)"
          >
            {{ v }}
          </button></template
        >
      </nav>
      <div class="flex-pane">
        <div class="toolbar">
          <b>{{ sections[ui.system] }}</b
          ><span class="grow" />
          <div class="inline-field" v-if="['process', 'sockets'].includes(ui.system)">
            <Search /><input v-model="filter" placeholder="筛选…" />
          </div>
          <button
            v-if="ui.system !== 'test'"
            :disabled="work"
            @click="ui.system === 'sockets' ? tool('sockets') : sample()"
          >
            <RefreshCw :class="{ spin: work }" />刷新
          </button>
        </div>
        <div v-if="err || toolError" class="warning wrap selectable">{{ toolError || err }}</div>
        <div class="scroll grow selectable" v-if="m">
          <div class="padded stack" v-if="ui.system === 'overview'">
            <h2>{{ m.host }} · {{ m.os }}</h2>
            <p>{{ m.kernel }} · {{ m.arch }}</p>
            <p>
              {{ m.cpuModel }} · {{ m.cores }} 核 · {{ m.processCount }} 个进程 · 已运行
              {{ duration(m.uptime) }}
            </p>
            <div class="cpu-grid">
              <div v-for="(v, i) in m.cpuByCore" :key="i" class="stat-line">
                <div class="row spaced">
                  <small>CPU {{ i + 1 }}</small
                  >{{ v.toFixed(1) }}%
                </div>
                <div class="meter"><i :style="{ width: v + '%' }" /></div>
              </div>
            </div>
            <div class="stat-line" v-for="v in meters" :key="v.name">
              <div class="row spaced">
                {{ v.name }} {{ v.n }}% <small>{{ v.value }}</small>
              </div>
              <div class="meter"><i :style="{ width: v.n + '%', background: v.c }" /></div>
            </div>
            <p class="muted wrap" v-for="w in m.warnings" :key="w">{{ w }}</p>
          </div>
          <table v-if="ui.system === 'process'" class="data-table system-table">
            <thead>
              <tr>
                <th @click="sort = 'pid'">PID</th>
                <th>进程</th>
                <th>用户</th>
                <th>状态</th>
                <th @click="sort = 'cpu'">CPU %</th>
                <th @click="sort = 'memory'">内存</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="p in procList" :key="p.pid" @contextmenu="actions($event, p)">
                <td>{{ p.pid }}</td>
                <td :title="p.name">{{ p.name }}</td>
                <td>{{ p.user }}</td>
                <td>{{ p.state }}</td>
                <td>{{ p.cpu.toFixed(1) }}</td>
                <td>{{ bytes(p.memory) }}</td>
                <td>
                  <button class="icon" @click="actions($event, p)"><Ellipsis /></button>
                </td>
              </tr>
            </tbody>
          </table>
          <table v-if="ui.system === 'network'" class="data-table system-table">
            <thead>
              <tr>
                <th>网络接口</th>
                <th>接收速率</th>
                <th>发送速率</th>
                <th>累计接收</th>
                <th>累计发送</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="v in m.network" :key="v.name">
                <td>{{ v.name }}</td>
                <td>{{ bytes(v.rxRate) }}/s</td>
                <td>{{ bytes(v.txRate) }}/s</td>
                <td>{{ bytes(v.rx) }}</td>
                <td>{{ bytes(v.tx) }}</td>
              </tr>
            </tbody>
          </table>
          <template v-if="ui.system === 'disks'">
            <table class="data-table system-table">
              <thead>
                <tr>
                  <th>挂载点</th>
                  <th>设备</th>
                  <th>类型</th>
                  <th>容量</th>
                  <th>已用</th>
                  <th>可用</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="v in m.disks" :key="v.mount">
                  <td :title="v.mount">{{ v.mount }}</td>
                  <td :title="v.device">{{ v.device }}</td>
                  <td>{{ v.fs }}</td>
                  <td>{{ bytes(v.total) }}</td>
                  <td>{{ bytes(v.used) }}</td>
                  <td>{{ bytes(v.available) }}</td>
                </tr>
              </tbody>
            </table>
            <table class="data-table system-table">
              <thead>
                <tr>
                  <th>块设备</th>
                  <th>读取速率</th>
                  <th>写入速率</th>
                  <th>已读</th>
                  <th>已写</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="v in m.io" :key="v.name">
                  <td>{{ v.name }}</td>
                  <td>{{ bytes(v.readRate) }}/s</td>
                  <td>{{ bytes(v.writeRate) }}/s</td>
                  <td>{{ bytes(v.read) }}</td>
                  <td>{{ bytes(v.write) }}</td>
                </tr>
              </tbody>
            </table>
          </template>
          <table v-if="ui.system === 'sockets'" class="data-table system-table">
            <thead>
              <tr>
                <th>协议</th>
                <th>本地地址</th>
                <th>对端地址</th>
                <th>状态</th>
                <th>进程</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="(v, i) in socketList" :key="i">
                <td>{{ v.protocol }}</td>
                <td :title="v.local">{{ v.local }}</td>
                <td :title="v.remote">{{ v.remote }}</td>
                <td>{{ v.state }}</td>
                <td>{{ v.process }} {{ v.pid || '' }}</td>
              </tr>
            </tbody>
          </table>
          <div class="padded stack" v-if="ui.system === 'test'">
            <h3>SSH 传输速度</h3>
            <p>在当前 SSH 通道上传和下载各 4 MiB 数据，不保存测试文件。</p>
            <div class="row">
              <button :disabled="work" @click="tool('speed')">开始测速</button
              ><span v-if="speed">上传 {{ bytes(speed.upload) }}/s · 下载 {{ bytes(speed.download) }}/s</span>
            </div>
            <hr />
            <h3>路由追踪</h3>
            <p>从本机追踪到已连接的对端 IP，最多 24 跳。通过代理或跳板机的连接无法反映完整路径。</p>
            <div>
              <button :disabled="work || !!t.profile.jumpId || !!t.profile.proxyId" @click="tool('route')">
                开始追踪
              </button>
            </div>
            <LoaderCircle v-if="work" class="spin" />
            <pre v-if="trace" class="codebox">{{ trace }}</pre>
          </div>
        </div>
      </div>
    </div>
  </Modal>
</template>
