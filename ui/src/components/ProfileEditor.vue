<script setup lang="ts">
import { computed, ref, reactive, watch, onMounted } from 'vue'
import {
  Cable,
  Network,
  ShieldCheck,
  SquareTerminal,
  FolderOpen,
  Trash2,
  Plus,
  Eye,
  EyeOff,
  RefreshCw,
  Pencil,
  ArrowRight,
  FileKey,
} from '@lucide/vue'
import { api, clone, pick, sshEndpoint } from '../bridge'
import { connect, db, fail, fresh, info, normalize, profiles, save, ssh, terminal, ui } from '../state'
import { protocols, type HostChange, type Profile, type Protocol, type Rule } from '../types'
import { encodings, keySeq } from '../palettes'
import Modal from './Modal.vue'
import RuleEditor from './RuleEditor.vue'
const props = defineProps<{ profile: Profile }>()
const p = reactive(normalize(clone(props.profile)))
const page = ref('general'),
  password = ref(''),
  show = ref(false),
  busy = ref(false),
  error = ref('')
const editing = computed(() => db.profiles.some((item) => item.id === p.id))
const pending = ref<HostChange | null>(null)
const checking = ref(editing.value && ssh(p))
const hostChange = computed(() => {
  const change = pending.value
  if (
    change &&
    editing.value &&
    ssh(p) &&
    change.profileId === p.id &&
    change.jumpId === p.jumpId &&
    change.proxyId === p.proxyId &&
    change.new.address === sshEndpoint(p.host.trim(), p.port).toLowerCase()
  ) {
    return change
  }
})
const remember = ref(!!p.secretRef)
const editor = ref<Rule | null | undefined>()
const serials = ref<string[]>([])
const sshLike = computed(() => ssh(p)),
  remote = computed(() => !['serial', 'local'].includes(p.protocol))
const hasPassword = computed(
  () => p.protocol === 'ftp' || (sshLike.value && ['password', 'key'].includes(p.auth)),
)
const nav = computed(() =>
  [
    { id: 'general', label: '连接', icon: ShieldCheck, show: true },
    { id: 'term', label: '终端', icon: SquareTerminal, show: terminal(p) },
    { id: 'proxy', label: '代理与跳板机', icon: Network, show: remote.value },
    { id: 'forward', label: '隧道', icon: Cable, show: sshLike.value },
  ].filter((n) => n.show),
)
function proto(value: Protocol) {
  if (value === p.protocol) return
  const next = fresh(value)
  Object.assign(p, {
    protocol: value,
    port: next.port,
    auth: next.auth,
    proxyId: '',
    jumpId: '',
    rules: [],
    keyPath: '',
    agentForward: false,
    secretRef: '',
    startup: '',
    tls: '',
    reconnect: false,
  })
  page.value = 'general'
}
async function devices() {
  serials.value = (await api<string[]>('serial')) || []
}
watch(
  () => p.protocol,
  (v) => {
    if (v === 'serial') void devices().catch(fail)
  },
)
onMounted(async () => {
  if (p.protocol === 'serial') void devices().catch(fail)
  if (!checking.value) return
  try {
    pending.value = await api<HostChange | null>('host.change', { id: p.id })
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    checking.value = false
  }
})
watch(
  () => [p.host, p.port, p.user, p.auth, p.keyPath, p.tls, p.protocol],
  () => {
    if (p.secretRef) {
      p.secretRef = ''
      remember.value = false
    }
    password.value = ''
  },
)
async function browse(field: 'keyPath' | 'dir' | 'shell') {
  const [path] = await pick({
    directory: field === 'dir',
    hidden: true,
    path: field === 'keyPath' ? info.home + '/.ssh' : undefined,
  })
  if (path) p[field] = path
}
function ruleDone(rule: Rule) {
  const index = p.rules.findIndex((x) => x.id === rule.id)
  if (index < 0) p.rules.push(rule)
  else p.rules[index] = rule
  editor.value = undefined
}
async function submit(mode: 'save' | 'once' | 'both') {
  if (busy.value || checking.value) return
  error.value = ''
  if (remote.value && (!p.host.trim() || !Number.isInteger(p.port) || p.port < 1 || p.port > 65535))
    error.value = '请输入主机和有效端口'
  else if (sshLike.value && !p.user) error.value = '请输入 SSH 用户名'
  else if (sshLike.value && p.auth === 'key' && !p.keyPath) error.value = '请选择私钥文件'
  else if (p.protocol === 'serial' && !p.device) error.value = '请选择串口设备'
  if (error.value) {
    page.value = 'general'
    return
  }
  p.name = p.name.trim() || p.host || p.device || protocols[p.protocol]
  const old = clone(db.profiles)
  busy.value = true
  try {
    if (mode !== 'once') {
      const value = clone(p)
      const i = db.profiles.findIndex((x) => x.id === p.id)
      if (i < 0) db.profiles.push(value)
      else db.profiles[i] = value
      const secrets: Record<string, string> = {}
      if (!remember.value || !hasPassword.value) secrets[p.id] = ''
      else if (password.value) secrets[p.id] = password.value
      await save(secrets, hostChange.value)
      p.secretRef = db.profiles.find((x) => x.id === p.id)?.secretRef
    }
    ui.draft = null
    if (mode !== 'save') void connect(p, password.value, undefined, { once: mode === 'once' })
    password.value = ''
  } catch (e) {
    db.profiles = old
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>
<template>
  <Modal
    :title="editing ? '编辑连接' : '新建连接'"
    :width="734"
    :layer="40"
    locked
    @close="!busy && (ui.draft = null)"
  >
    <template #icon><SquareTerminal /></template>
    <div v-if="hostChange" class="warning wrap" role="alert">
      <strong>{{ hostChange.new.address }} 的 SSH 主机指纹已变更</strong>
      <div class="code">原指纹　{{ hostChange.old.algorithm }}　{{ hostChange.old.fingerprint }}</div>
      <div class="code">新指纹　{{ hostChange.new.algorithm }}　{{ hostChange.new.fingerprint }}</div>
      请先与管理员核对新指纹。保存将覆盖旧指纹，影响本机使用该地址和端口的所有连接。
    </div>
    <div class="split-dialog profile-editor" :inert="busy || undefined">
      <nav class="rail">
        <button v-for="n in nav" :key="n.id" :class="{ chosen: page === n.id }" @click="page = n.id">
          <component :is="n.icon" />{{ n.label }}
        </button>
      </nav>
      <div class="padded stack scroll">
        <template v-if="page === 'general'">
          <div class="fields-row">
            <label class="field"
              >协议<select
                :value="p.protocol"
                @change="proto(($event.target as HTMLSelectElement).value as Protocol)"
              >
                <option v-for="(label, id) in protocols" :key="id" :value="id">{{ label }}</option>
              </select></label
            >
            <label class="field grow"
              >名称<input v-model="p.name" placeholder="默认使用主机名" autofocus
            /></label>
            <label class="field"
              >分组<select v-model="p.folder">
                <option value="">未分组</option>
                <option v-for="f in db.folders" :key="f">{{ f }}</option>
              </select></label
            >
          </div>
          <div v-if="remote" class="fields-row">
            <label class="field grow"
              >主机<input v-model.trim="p.host" placeholder="IP 地址或主机名" spellcheck="false"
            /></label>
            <label class="field" style="max-width: 104px"
              >端口<input v-model.number="p.port" type="number" min="1" max="65535"
            /></label>
          </div>
          <template v-if="sshLike || p.protocol === 'ftp'">
            <div class="fields-row">
              <label class="field grow"
                >用户名<input
                  v-model.trim="p.user"
                  :placeholder="p.protocol === 'ftp' ? 'anonymous' : '登录用户名'"
                  autocomplete="off"
              /></label>
              <label class="field grow" v-if="sshLike"
                >认证方式<select v-model="p.auth">
                  <option value="password">密码</option>
                  <option value="key">公钥 / 私钥文件</option>
                  <option value="agent">SSH Agent</option>
                  <option value="interactive">Keyboard Interactive</option>
                </select></label
              >
              <label class="field grow" v-else
                >传输加密<select v-model="p.tls" @change="p.port = p.tls === 'implicit' ? 990 : 21">
                  <option value="">FTP · 明文</option>
                  <option value="explicit">显式 FTPS</option>
                  <option value="implicit">隐式 FTPS</option>
                </select></label
              >
            </div>
            <template v-if="p.auth === 'key' && sshLike">
              <label class="field"
                >私钥文件
                <div class="row">
                  <input
                    v-model="p.keyPath"
                    class="grow"
                    list="knownKeys"
                    placeholder="~/.ssh/id_ed25519"
                  /><datalist id="knownKeys">
                    <option v-for="k in db.keys" :key="k.path" :value="k.path">{{ k.name }}</option>
                  </datalist>
                  <button title="选择文件" @click="browse('keyPath')"><FolderOpen /></button>
                  <button title="密钥管理器" @click="ui.preferences = 'keys'"><FileKey /></button></div
              ></label>
            </template>
            <div v-if="hasPassword" class="fields-row">
              <label class="field grow"
                >{{ p.auth === 'key' ? '私钥口令' : '密码' }}
                <div class="inline-field">
                  <input
                    v-model="password"
                    :type="show ? 'text' : 'password'"
                    :placeholder="p.secretRef ? '已在本机保存，留空沿用' : '留空时连接前询问'"
                    autocomplete="new-password"
                    @keydown.enter="!hostChange && submit('both')"
                  />
                  <button class="icon" title="显示或隐藏" @click.prevent="show = !show">
                    <EyeOff v-if="show" /><Eye v-else />
                  </button></div
              ></label>
              <label class="check" style="padding-top: 18px"
                ><input type="checkbox" v-model="remember" />在本机加密保存</label
              >
            </div>
            <label class="field"
              >初始远程目录<input v-model="p.remoteDir" placeholder="默认使用远程用户主目录"
            /></label>
          </template>
          <template v-if="p.protocol === 'local'">
            <label v-for="field in ['shell', 'dir'] as const" class="field" :key="field"
              >{{ field === 'dir' ? '起始目录' : 'Shell 程序' }}
              <div class="row">
                <input
                  class="grow"
                  v-model="p[field]"
                  :placeholder="field === 'dir' ? info.home : info.shell || '/bin/zsh'"
                /><button @click="browse(field)"><FolderOpen />浏览</button>
              </div>
            </label>
          </template>
          <template v-if="p.protocol === 'serial'">
            <div class="fields-row">
              <label class="field grow"
                >设备
                <div class="row">
                  <input class="grow" list="devices" v-model="p.device" placeholder="/dev/cu.*" /><datalist
                    id="devices"
                  >
                    <option v-for="d in serials" :key="d">{{ d }}</option></datalist
                  ><button @click="devices"><RefreshCw /></button></div
              ></label>
              <label class="field">波特率<input v-model.number="p.baudRate" type="number" /></label>
            </div>
            <div class="fields-row">
              <label class="field"
                >数据位<select v-model.number="p.dataBits">
                  <option v-for="n in [5, 6, 7, 8]" :key="n">{{ n }}</option>
                </select></label
              >
              <label class="field"
                >停止位<select v-model.number="p.stopBits">
                  <option>1</option>
                  <option>2</option>
                </select></label
              >
              <label class="field"
                >校验<select v-model="p.parity">
                  <option value="none">无</option>
                  <option value="odd">奇</option>
                  <option value="even">偶</option>
                </select></label
              >
            </div>
          </template>
          <label class="field">备注<textarea v-model="p.note" rows="2" placeholder="用途、环境等" /></label>
          <div class="row wrap" v-if="sshLike">
            <label class="check"
              ><input type="checkbox" :checked="!p.noExec" @change="p.noExec = !p.noExec" />启用 Exec Channel
              监控</label
            >
            <label class="check" v-if="p.protocol === 'ssh'"
              ><input type="checkbox" v-model="p.reconnect" />意外断线后重连</label
            >
          </div>
          <p v-if="p.protocol === 'telnet' || (p.protocol === 'ftp' && !p.tls)" class="warning">
            此协议会以明文传输内容，仅适用于可信网络。
          </p>
          <div v-if="remote" class="fields-row">
            <label class="field"
              >连接超时（秒）<input type="number" min="1" max="86400" v-model.number="p.timeout"
            /></label>
            <label class="field" v-if="sshLike"
              >保活间隔（0 为禁用）<input type="number" min="0" max="86400" v-model.number="p.keepAlive"
            /></label>
          </div>
        </template>
        <template v-if="page === 'term'">
          <h3>终端选项</h3>
          <div class="fields-row">
            <label class="field"
              >字符编码<select v-model="p.encoding">
                <option v-for="e in encodings" :key="e">{{ e }}</option>
              </select></label
            >
            <label class="field">终端类型<input v-model="p.term" /></label>
          </div>
          <label v-if="p.protocol === 'ssh'" class="field"
            >远程字符环境 LC_CTYPE（需要服务器允许）<select v-model="p.locale">
              <option value="">沿用服务器设置</option>
              <option>C.UTF-8</option>
              <option>zh_CN.UTF-8</option>
              <option>en_US.UTF-8</option>
            </select></label
          >
          <div class="fields-row">
            <label class="field" v-for="k in ['backspace', 'deleteKey'] as const" :key="k"
              >{{ k === 'backspace' ? 'Backspace 退格键' : 'Delete 删除键' }}
              <select v-model="p[k]">
                <option v-for="(n, id) in keySeq" :value="id" :key="id">{{ n }}</option>
              </select></label
            >
          </div>
          <label class="field"
            >连接后执行的命令<textarea
              v-model="p.startup"
              rows="4"
              placeholder="留空则不发送。命令以明文保存在本机，请勿填写密码。"
            />
          </label>
          <label class="check"
            ><input type="checkbox" v-model="p.log" />自动记录终端输出（可能包含敏感信息）</label
          >
          <template v-if="p.protocol === 'ssh'"
            ><label class="check"><input type="checkbox" v-model="p.agentForward" />转发 SSH Agent</label>
            <span v-if="p.agentForward" class="warning"
              >仅向信任的服务器转发。服务器可在本次连接期间使用你的 Agent 完成身份验证。</span
            ></template
          >
        </template>
        <template v-if="page === 'proxy'">
          <div class="row">
            <h3>代理服务器</h3>
            <span class="grow" /><button @click="ui.preferences = 'proxies'"><Plus />管理代理</button>
          </div>
          <label class="field"
            >代理方式<select v-model="p.proxyId" @change="p.jumpId = ''">
              <option value="">不使用代理</option>
              <option v-for="v in db.proxies" :key="v.id" :value="v.id">
                {{ v.name }} · {{ v.type.toUpperCase() }} · {{ v.host }}:{{ v.port }}
              </option>
            </select></label
          >
          <label v-if="sshLike || p.protocol === 'telnet'" class="field"
            >SSH 跳板机<select v-model="p.jumpId" @change="p.proxyId = ''">
              <option value="">不使用跳板机</option>
              <option
                v-for="v in profiles.filter((v) => v.protocol === 'ssh' && v.id !== p.id)"
                :key="v.id"
                :value="v.id"
              >
                {{ v.name }} · {{ v.user }}@{{ v.host }}
              </option>
            </select></label
          >
          <p class="muted">跳板机可使用自己的代理和认证方式。连接失败时不会绕过代理自动直连。</p>
        </template>
        <template v-if="page === 'forward'">
          <div class="row">
            <h3>端口转发</h3>
            <span class="grow" /><button @click="editor = null"><Plus />添加隧道</button>
          </div>
          <p class="muted" v-if="!p.rules.length">可为此连接配置本地、远程或动态 SOCKS5 转发。</p>
          <div v-for="(rule, i) in p.rules" :key="rule.id" class="item-row">
            <input type="checkbox" v-model="rule.enabled" title="连接时自动启动" />
            <div class="grow">
              <strong>{{ rule.name }}</strong
              ><small>{{ rule.type }} · {{ rule.listen }} {{ rule.target ? ' → ' + rule.target : '' }}</small>
            </div>
            <button class="icon" @click="editor = rule"><Pencil /></button
            ><button class="icon danger" @click="p.rules.splice(i, 1)"><Trash2 /></button>
          </div>
        </template>
      </div>
    </div>
    <template #footer>
      <span v-if="error" class="danger grow ellipsis" :title="error">{{ error }}</span>
      <button :disabled="busy" @click="ui.draft = null">取消</button>
      <button :disabled="busy" @click="submit('once')">仅连接</button>
      <button :disabled="busy || checking" @click="submit('save')">
        {{ hostChange ? '保存并覆盖指纹' : '保存' }}
      </button>
      <button class="primary" :disabled="busy || checking" @click="submit('both')">
        {{ hostChange ? '保存、覆盖指纹并连接' : '保存并连接' }} <ArrowRight />
      </button>
    </template>
  </Modal>
  <RuleEditor
    v-if="editor !== undefined"
    :rule="editor || undefined"
    @close="editor = undefined"
    @done="ruleDone"
  />
</template>
