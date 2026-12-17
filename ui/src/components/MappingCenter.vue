<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { Cable, Copy, Pencil, Play, Plus, Square, Trash2 } from '@lucide/vue'
import { api, clone, copy, uid, sshEndpoint } from '../bridge'
import { confirm, db, fail, save, toast, ui } from '../state'
import type { Mapping, MappingStatus } from '../types'
import Modal from './Modal.vue'

const list = computed(() => db.settings.mappings)
const live = ref<Record<string, MappingStatus>>({})
const edit = ref<Mapping>(),
  login = ref<Mapping>()
const password = ref(''),
  error = ref(''),
  busy = ref(false)
const proxyFor = (r: Mapping) => db.proxies.find((p) => p.id === r.proxyId)
let generation = 0,
  timer = 0
async function refresh() {
  const request = ++generation
  const statuses = await api<MappingStatus[]>('mapping.list')
  if (request !== generation) return
  ui.mappingCount = statuses.length
  live.value = Object.fromEntries(statuses.map((v) => [v.id, v]))
}
onMounted(() => {
  void refresh().catch(fail)
  timer = window.setInterval(() => {
    if (ui.mappingCount && !busy.value) void refresh().catch(fail)
  }, 1800)
})
onUnmounted(() => clearInterval(timer))
function draft(r?: Mapping) {
  edit.value = r ? clone(r) : { id: uid(), name: '', localPort: 0, host: '127.0.0.1', port: 22, proxyId: '' }
  error.value = ''
}
async function update(items: Mapping[]) {
  const previous = db.settings.mappings
  busy.value = true
  try {
    db.settings.mappings = items
    await save()
    edit.value = undefined
  } catch (e) {
    db.settings.mappings = previous
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
function submit() {
  const item = edit.value
  if (!item || busy.value) return
  if (
    !item.host ||
    !Number.isInteger(item.localPort) ||
    !Number.isInteger(item.port) ||
    item.localPort < 0 ||
    item.localPort > 65535 ||
    item.port < 1 ||
    item.port > 65535
  ) {
    error.value = '请输入有效的目标地址和端口'
    return
  }
  if (!item.name) item.name = sshEndpoint(item.host, item.port)
  const items = list.value.slice()
  const i = items.findIndex((x) => x.id === item.id)
  if (i < 0) items.push(item)
  else items[i] = item
  void update(items)
}
async function remove(r: Mapping) {
  if (await confirm('删除映射「' + r.name + '」？', '', '删除', true))
    await update(list.value.filter((x) => x.id !== r.id))
}
async function start(r: Mapping) {
  const proxy = proxyFor(r)
  if (r.proxyId && !proxy) return fail('代理不存在，请先修改映射设置')
  if (proxy?.user && !proxy.secretRef && !password.value) {
    login.value = r
    return
  }
  if (busy.value) return
  busy.value = true
  try {
    const v = await api<MappingStatus>('mapping.start', { mapping: r, password: password.value })
    login.value = undefined
    live.value[r.id] = v
    ui.mappingCount = Object.keys(live.value).length
    toast('已监听 ' + v.listen)
    await refresh()
  } catch (e) {
    fail(e)
  } finally {
    busy.value = false
    password.value = ''
  }
}
async function stop(r: Mapping) {
  if (live.value[r.id]?.active && !(await confirm('停止映射？', '将断开此映射的所有客户端。', '停止', true)))
    return
  busy.value = true
  try {
    await api('mapping.stop', { id: r.id })
  } catch (e) {
    fail(e)
  } finally {
    busy.value = false
    await refresh()
  }
}
</script>
<template>
  <div class="row">
    <h3 class="grow">自定义端口映射</h3>
    <button class="primary" @click="draft()"><Plus />添加映射</button>
  </div>
  <p class="muted">
    映射在本机 127.0.0.1 监听
    TCP，可直连或使用自己的代理。无需保持终端会话，退出应用后停止。这里不接入厂商加速网络。
  </p>
  <div v-if="!list.length" class="empty"><Cable />还没有添加端口映射</div>
  <div v-for="r in list" :key="r.id" class="item-row port-mapping">
    <i class="led" :class="{ online: live[r.id] }" />
    <div class="grow">
      <strong>{{ r.name }}</strong>
      <small class="code selectable wrap"
        >{{ live[r.id]?.listen || '127.0.0.1:' + (r.localPort || '自动') }} →
        {{ sshEndpoint(r.host, r.port) }}</small
      >
      <small
        >{{ r.proxyId ? proxyFor(r)?.name || '代理缺失' : '直连' }} ·
        {{ live[r.id] ? live[r.id].active + ' 个连接' : '未启动' }}</small
      >
      <small class="danger wrap" v-if="live[r.id]?.error">{{ live[r.id].error }}</small>
    </div>
    <template v-if="live[r.id]">
      <button
        class="icon"
        title="复制监听地址"
        @click="
          () => {
            copy(live[r.id].listen)
            toast('已复制监听地址')
          }
        "
      >
        <Copy />
      </button>
      <button :disabled="busy" @click="stop(r)"><Square />停止</button>
    </template>
    <template v-else>
      <button :disabled="busy" class="icon" title="修改" @click="draft(r)"><Pencil /></button>
      <button :disabled="busy" class="icon" title="删除" @click="remove(r)"><Trash2 /></button>
      <button :disabled="busy" @click="start(r)"><Play />启动</button>
    </template>
  </div>
  <Modal v-if="edit" title="编辑端口映射" :width="450" :layer="63" @close="!busy && (edit = undefined)">
    <form class="padded stack" @submit.prevent="submit">
      <div class="fields-row">
        <label class="field grow">名称<input v-model.trim="edit.name" autofocus placeholder="选填" /></label>
        <label class="field"
          >本地端口<input type="number" v-model.number="edit.localPort" min="0" max="65535"
        /></label>
      </div>
      <div class="fields-row">
        <label class="field grow">目标地址<input v-model.trim="edit.host" spellcheck="false" /></label>
        <label class="field"
          >目标端口<input type="number" v-model.number="edit.port" min="1" max="65535"
        /></label>
      </div>
      <label class="field"
        >代理服务器<select v-model="edit.proxyId">
          <option value="">直连</option>
          <option v-for="p in db.proxies" :key="p.id" :value="p.id">{{ p.name }}</option>
        </select></label
      >
      <small>本地端口为 0 时自动分配。保存后需手动启动，启动后本机其他进程也可使用此映射。</small>
      <p v-if="error" class="danger">{{ error }}</p>
    </form>
    <template #footer
      ><button :disabled="busy" @click="edit = undefined">取消</button
      ><button class="primary" :disabled="busy" @click="submit">保存</button></template
    >
  </Modal>
  <Modal
    v-if="login"
    title="代理认证"
    :layer="63"
    :width="380"
    @close="
      () => {
        login = undefined
        password = ''
      }
    "
  >
    <label class="padded field"
      >{{ proxyFor(login)?.user }} · {{ proxyFor(login)?.name
      }}<input
        v-model="password"
        type="password"
        autofocus
        autocomplete="off"
        @keydown.enter="start(login)"
        placeholder="代理密码"
    /></label>
    <template #footer
      ><button
        @click="
          () => {
            login = undefined
            password = ''
          }
        "
      >
        取消</button
      ><button :disabled="!password || busy" class="primary" @click="start(login)">启动</button></template
    >
  </Modal>
</template>
