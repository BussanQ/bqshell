<script setup lang="ts">
import { ref, computed, watch } from 'vue'
import { ArrowUpFromLine, Archive, Cloud, FolderOpen, LockKeyhole } from '@lucide/vue'
import Modal from './Modal.vue'
import { api, pick, savePath, clone } from '../bridge'
import { db, save, toast, ui, info, normalize, tabs, current, ssh, confirm } from '../state'
import type { Preview, Profile, ProxyDef, Snippet } from '../types'
const preview = ref<Preview | null>(null),
  path = ref(''),
  error = ref(''),
  skip = ref(true),
  busy = ref(false)
const withCommands = ref(false),
  secure = ref(true)
const password = ref(''),
  again = ref(''),
  mode = ref<'read' | 'write' | ''>('')
const remote = ref(ui.sync)
ui.sync = false
const available = computed(() => tabs.filter((t) => ssh(t.profile) && t.status === 'online'))
const server = ref((available.value.find((t) => t === current.value) || available.value[0])?.session || '')
const connection = computed(() => available.value.find((t) => t.session === server.value))
const remoteFile = ref('~/.bqshell.bqf'),
  pass = ref(''),
  repeat = ref(''),
  revision = ref(''),
  missing = ref(false)
function clearPreview() {
  preview.value = null
  error.value = ''
  revision.value = ''
  missing.value = false
  repeat.value = ''
}
watch([remote, remoteFile, server, pass], clearPreview)
async function inspect() {
  if (!connection.value || busy.value || !pass.value) return
  clearPreview()
  busy.value = true
  try {
    const res = await api<{ missing?: boolean; revision: string; preview: Preview }>('sync.read', {
      session: server.value,
      path: remoteFile.value,
      password: pass.value,
    })
    if (res.missing) {
      missing.value = true
      return
    }
    withCommands.value = true
    path.value = connection.value.title + ' · ' + remoteFile.value
    preview.value = res.preview
    revision.value = res.revision
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
async function push() {
  if (!connection.value || busy.value || (!revision.value && !missing.value)) return
  if ([...pass.value].length < 8 || (missing.value && repeat.value !== pass.value)) {
    error.value = '请确认口令一致且至少为 8 个字符'
    return
  }
  const target = connection.value
  const where = target.title + ' · ' + target.profile.host + '\n' + remoteFile.value
  const notice = '连接、代理、分组、备注和全部快捷命令将加密后发送到此主机。'
  if (
    !(await confirm(
      missing.value ? '创建远端备份？' : '用本机版本替换远端备份？',
      where + '\n\n' + notice + (missing.value ? '' : '\n只在远端存在的记录将被移除，建议先合并。'),
      missing.value ? '上传' : '替换',
      !missing.value,
    ))
  )
    return
  busy.value = true
  error.value = ''
  try {
    await save()
    await api('sync.write', {
      session: server.value,
      path: remoteFile.value,
      password: pass.value,
      id: revision.value,
    })
    target.pathTick++
    toast('加密备份已上传至 ' + target.title)
    pass.value = ''
    clearPreview()
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
const signature = (p: Profile) =>
  JSON.stringify([p.protocol, p.user || '', p.host || '', p.port || 0, p.folder, p.name, p.device || ''])
const proxyKey = (p: ProxyDef) => JSON.stringify([p.type, p.host, p.port, p.user || '', p.name])
const cmdKey = (c: Snippet) => JSON.stringify([c.group, c.name, c.text, c.enter])
function merge<T extends { id: string }>(current: T[], items: T[], key: (item: T) => string) {
  const seen = new Map(current.map((v) => [key(v), v.id]))
  const aliases = new Map<string, string>()
  const fresh: T[] = []
  for (const item of items) {
    const id = seen.get(key(item))
    if (skip.value && id) {
      aliases.set(item.id, id)
      continue
    }
    seen.set(key(item), item.id)
    fresh.push(item)
  }
  return { fresh, aliases }
}
const incoming = computed(() =>
  merge(
    db.profiles.filter((p) => !p.deleted),
    preview.value?.data.profiles || [],
    signature,
  ),
)
const proxies = computed(() => merge(db.proxies, preview.value?.data.proxies || [], proxyKey))
const commands = computed(() =>
  merge(db.commands, withCommands.value ? preview.value?.data.commands || [] : [], cmdKey),
)
const skipped = computed(
  () =>
    (preview.value?.skipped || 0) +
    incoming.value.aliases.size +
    proxies.value.aliases.size +
    commands.value.aliases.size,
)
function resetSecret() {
  password.value = ''
  again.value = ''
  mode.value = ''
  error.value = ''
}
async function load(backup = false) {
  if (busy.value) return
  const [file] = await pick(
    backup
      ? { title: '选择 BQShell 备份' }
      : {
          directory: true,
          files: true,
          title: '选择 FinalShell、conn 目录或导出的连接文件',
          path: info.home + '/Library',
        },
  )
  if (!file) return
  resetSecret()
  path.value = file
  preview.value = null
  withCommands.value = backup
  if (backup && file.toLowerCase().endsWith('.bqf')) {
    mode.value = 'read'
    return
  }
  await read(backup)
}
async function read(backup: boolean) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    preview.value = await api<Preview>(backup ? 'backup.read' : 'import', {
      path: path.value,
      password: password.value,
    })
    resetSecret()
  } catch (e) {
    if ((e as Error).message === '请输入备份口令') mode.value = 'read'
    else error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
async function backup() {
  if (busy.value) return
  if (secure.value && !mode.value) {
    resetSecret()
    mode.value = 'write'
    return
  }
  if (secure.value && (password.value !== again.value || [...password.value].length < 8)) {
    error.value = '请确认两次口令一致且至少为 8 个字符'
    return
  }
  const dest = await savePath(
    'BQShell-' + new Date().toISOString().slice(0, 10) + (secure.value ? '.bqf' : '.json'),
  )
  if (!dest) return
  busy.value = true
  error.value = ''
  try {
    await save()
    await api('backup.write', { path: dest, password: secure.value ? password.value : '' })
    toast(secure.value ? '已导出加密备份' : '已导出 JSON 备份')
    resetSecret()
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
async function apply() {
  if (!preview.value || busy.value) return
  busy.value = true
  const original = clone(db)
  try {
    const d = preview.value.data
    const additions = incoming.value.fresh.map(normalize)
    const proxyAdd = proxies.value.fresh,
      cmdAdd = commands.value.fresh
    for (const p of additions) {
      if (p.jumpId) p.jumpId = incoming.value.aliases.get(p.jumpId) || p.jumpId
      if (p.proxyId) p.proxyId = proxies.value.aliases.get(p.proxyId) || p.proxyId
    }
    db.folders = [...new Set([...db.folders, ...d.folders])]
    db.profiles.push(...additions)
    db.proxies.push(...proxyAdd)
    if (withCommands.value) {
      db.commands.push(...cmdAdd)
      db.commandGroups = [...new Set([...db.commandGroups, ...(d.commandGroups || [])])]
    }
    await save()
    toast(
      '已导入 ' + additions.length + ' 个连接、' + proxyAdd.length + ' 个代理、' + cmdAdd.length + ' 条命令',
    )
    ui.importing = false
    ui.manager = true
  } catch (e) {
    Object.assign(db, original)
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>
<template>
  <Modal
    :title="remote ? 'SFTP 加密同步' : '导入与导出'"
    :width="630"
    :layer="70"
    @close="!busy && (ui.importing = false)"
  >
    <template #icon><ArrowUpFromLine /></template>
    <div class="padded stack scroll">
      <div class="row">
        <button
          :class="{ chosen: !remote }"
          :disabled="busy"
          @click="
            () => {
              remote = false
              pass = ''
            }
          "
        >
          <FolderOpen />本地文件
        </button>
        <button :class="{ chosen: remote }" :disabled="busy" @click="remote = true">
          <Cloud />SFTP 加密同步
        </button>
      </div>
      <template v-if="remote">
        <p class="muted">
          使用你自己的服务器手动同步，口令只用于本机加解密。同步不包含密码、私钥、启动命令或历史记录。
        </p>
        <p class="warning" v-if="!available.length">请先打开一个可信的 SSH 或 SFTP 会话，然后回到这里。</p>
        <template v-else>
          <div class="fields-row">
            <label class="field"
              >已连接的服务器<select v-model="server" :disabled="busy">
                <option v-for="v in available" :key="v.session" :value="v.session">
                  {{ v.title }} · {{ v.profile.host }}
                </option>
              </select></label
            >
            <label class="field">远端备份文件<input v-model.trim="remoteFile" :disabled="busy" /></label>
          </div>
          <div class="row">
            <input
              type="password"
              v-model="pass"
              :disabled="busy"
              class="grow"
              placeholder="备份口令，至少 8 个字符"
              autocomplete="off"
              @keydown.enter="inspect"
            />
            <button @click="inspect" :disabled="busy || !pass || !connection">读取并比较</button>
          </div>
          <template v-if="missing">
            <p class="muted">该位置尚无备份。再次输入口令后可上传本机数据，请妥善保存口令。</p>
            <input
              type="password"
              v-model="repeat"
              autocomplete="new-password"
              :disabled="busy"
              placeholder="再次输入备份口令"
            />
          </template>
        </template>
      </template>
      <template v-else>
        <h3>导入连接</h3>
        <div class="row">
          <button :disabled="busy" @click="load(false)"><FolderOpen />选择 FinalShell 目录或文件</button
          ><button :disabled="busy" @click="load(true)"><Archive />读取 BQShell 备份</button>
        </div>
        <p class="muted selectable">
          FinalShell 通常保存在 ~/Library/FinalShell。可迁移 SSH
          连接、分组、代理和快捷命令。密码、私钥及参数历史不会迁移，导入的隧道默认停用。
        </p>
      </template>
      <template v-if="preview">
        <div class="codebox ellipsis" :title="path">{{ path }}</div>
        <div class="row wrap">
          <strong
            >{{ incoming.fresh.length }} 个连接 · {{ preview.data.folders.length }} 个分组 ·
            {{ proxies.fresh.length }} 个代理 · {{ commands.fresh.length }} 条命令</strong
          ><span class="muted">跳过 {{ skipped }} 项</span>
        </div>
        <label class="check"
          ><input type="checkbox" v-model="skip" />跳过相同连接、代理和命令，保留已有配置</label
        >
        <label class="check" v-if="preview.data.commands.length || preview.data.commandGroups?.length"
          ><input type="checkbox" v-model="withCommands" />导入命令分类和
          {{ preview.data.commands.length }} 条快捷命令（在本机明文保存）</label
        >
        <div class="scroll" style="max-height: 154px">
          <div v-for="p in incoming.fresh" :key="p.id" class="item-row">
            <span class="grow ellipsis">{{ p.folder ? p.folder + ' / ' : '' }}{{ p.name }}</span
            ><span
              >{{ p.user ? p.user + '@' : '' }}{{ p.host || p.device || p.protocol
              }}{{ p.port ? ':' + p.port : '' }}</span
            >
          </div>
          <div v-for="c in commands.fresh" :key="c.id" class="item-row">
            <b class="ellipsis">{{ c.group }} / {{ c.name }}</b
            ><code class="grow ellipsis" :title="c.text">{{ c.text }}</code>
          </div>
          <p v-for="s in preview.warnings" :key="s" class="warning">{{ s }}</p>
        </div>
      </template>
      <template v-if="!remote">
        <hr />
        <h3>备份与迁移</h3>
        <p class="muted">
          可将备份保存到本地或自己的同步目录，再在其他设备上读取并合并。包含连接、代理、备注和快捷命令，不含钥匙串凭据、私钥、启动命令和命令历史。
        </p>
        <div class="row spaced">
          <label class="check"><input type="checkbox" v-model="secure" />使用口令加密备份</label>
          <button @click="backup" :disabled="busy">
            <LockKeyhole v-if="secure" /><Archive v-else />{{ secure ? '导出加密备份…' : '导出明文 JSON…' }}
          </button>
        </div>
      </template>
      <p v-if="error && !mode" class="danger wrap">{{ error }}</p>
    </div>
    <template #footer>
      <button :disabled="busy" @click="ui.importing = false">关闭</button>
      <button v-if="remote && (revision || missing)" @click="push" :disabled="busy || !connection">
        {{ missing ? '创建远端备份' : '上传本机版本' }}
      </button>
      <button v-if="preview" class="primary" :disabled="busy" @click="apply">
        {{ remote ? '合并到本机' : '确认导入' }}
      </button>
    </template>
  </Modal>
  <Modal
    v-if="mode"
    :title="mode === 'read' ? '解锁备份' : '设置备份口令'"
    :layer="80"
    :width="440"
    @close="!busy && resetSecret()"
  >
    <div class="padded stack">
      <p v-if="mode === 'write'" class="muted">
        使用至少 8 个字符，推荐长且唯一的口令。口令不会保存，遗失后无法恢复备份。
      </p>
      <p v-else class="wrap selectable">{{ path }}</p>
      <label class="field"
        >口令<input
          type="password"
          autofocus
          autocomplete="off"
          v-model="password"
          @keydown.enter.prevent="mode === 'read' && read(true)"
      /></label>
      <label class="field" v-if="mode === 'write'"
        >再次输入<input
          type="password"
          autocomplete="new-password"
          v-model="again"
          @keydown.enter.prevent="backup"
      /></label>
      <p v-if="error" class="danger wrap">{{ error }}</p>
    </div>
    <template #footer
      ><button :disabled="busy" @click="resetSecret">取消</button
      ><button class="primary" :disabled="!password || busy" @click="mode === 'read' ? read(true) : backup()">
        {{ mode === 'read' ? '解锁并预览' : '选择保存位置…' }}
      </button></template
    >
  </Modal>
</template>
